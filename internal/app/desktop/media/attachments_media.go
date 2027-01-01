// attachments_media.go 实现托管媒体缩略图生成（800px / 128px，跳过 GIF）、原子文件写入与媒体/临时目录孤儿 GC。
package media

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/storage/atomicfile"
)

const (
	MediaThumbLargeMax = 800
	MediaThumbSmallMax = 128
)

// MediaThumbPath 返回 <mediaRoot>/thumbs/<stem>.<maxSide>.jpg 的缩略图路径（800 / 256 / 128 三档）。
func MediaThumbPath(mediaDir, filename string, maxSide int) string {
	base := filepath.Base(filename)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	if stem == "" {
		return ""
	}
	ext := ".800.jpg"
	switch {
	case maxSide <= MediaThumbSmallMax:
		ext = ".128.jpg"
	case maxSide <= MediaThumbCardMax:
		ext = ".256.jpg"
	}
	return filepath.Join(llm.MediaThumbsDir(mediaDir), stem+ext)
}

// WriteFileAtomic 将 data 写入同目录临时文件并 fsync 后原子 rename 覆盖 dst，写入失败绝不破坏原文件。
func WriteFileAtomic(dst string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if perm == 0o600 {
		return atomicfile.WritePrivate(dst, data)
	}
	tmp, err := os.CreateTemp(dir, ".plume-tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Chmod(tmpPath, perm); err != nil {
		log.Printf("plume: writeFileAtomic chmod %s: %v", tmpPath, err)
	}
	if err := atomicfile.RenameWithRetry(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath) // 覆盖失败后尽力回收临时文件
		return err
	}
	return nil
}

// buildThumbBitmapsInMemory 在后台一次性生成 800px/128px 磁盘缩略图并返回已降采样的内存位图（跳过 GIF 保动图）。
func buildThumbBitmapsInMemory(mediaDir, filename string, raw []byte, mediaType string) map[string]*ui.Bitmap {
	out := map[string]*ui.Bitmap{}
	if mediaDir == "" || filename == "" || len(raw) == 0 || !llm.IsImageDimensionsSafe(raw) {
		return out
	}
	if strings.EqualFold(mediaType, "image/gif") || strings.EqualFold(filepath.Ext(filename), ".gif") {
		if bmp, err := ui.DecodeBitmapScaled(raw, MediaThumbLargeMax); err == nil && bmp != nil {
			out[filepath.Base(filename)] = bmp
		}
		return out
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		if bmp, decErr := ui.DecodeBitmapScaled(raw, MediaThumbLargeMax); decErr == nil && bmp != nil {
			out[filepath.Base(filename)] = bmp
		}
		return out
	}
	thumbsDir := filepath.Join(mediaDir, "thumbs")
	if err := os.MkdirAll(thumbsDir, 0o700); err != nil {
		return out
	}
	for _, maxSide := range []int{MediaThumbLargeMax, MediaThumbSmallMax} {
		dst := MediaThumbPath(mediaDir, filename, maxSide)
		if dst == "" {
			continue
		}
		resized := scaleImageMaxSide(src, maxSide)
		out[dst] = ui.NewBitmap(resized)
		if _, statErr := os.Stat(dst); statErr != nil {
			var buf bytes.Buffer
			if encErr := jpeg.Encode(&buf, resized, &jpeg.Options{Quality: 85}); encErr == nil {
				if wErr := WriteFileAtomic(dst, buf.Bytes(), 0o600); wErr != nil {
					log.Printf("plume: buildThumbBitmapsInMemory write %s: %v", dst, wErr)
				}
			}
		}
	}
	return out
}

func scaleImageMaxSide(src image.Image, maxSide int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || (w <= maxSide && h <= maxSide) {
		return src
	}
	var dstW, dstH int
	if w >= h {
		dstW = maxSide
		dstH = max(1, h*maxSide/w)
	} else {
		dstH = maxSide
		dstW = max(1, w*maxSide/h)
	}
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	return dst
}

// activeDraftMediaKeepSet 收集当前与各会话未发草稿、内存队列、待重发及草稿视图中的图片文件名，避免并发 GC 误删。
func (a *view) activeDraftMediaKeepSet() map[string]bool {
	mediaRoot := a.mediaDir()
	keep := map[string]bool{}
	addPath := func(p string) {
		if id, ok := llm.ExtractManagedMediaObjectID(mediaRoot, p); ok {
			keep[id] = true
		}
	}
	addBlocks := func(blocks []llm.Content) {
		for _, blk := range blocks {
			if blk.Type == "image" {
				addPath(blk.Path)
			}
		}
	}
	addFileRefs := func(refs []llm.FileAttachment) {
		for _, ref := range refs {
			addPath(ref.Path)
		}
	}
	addView := func(v *state.SessionView) {
		if v == nil {
			return
		}
		for _, q := range v.Queue {
			addBlocks(q.Attachments)
			addFileRefs(q.FileRefs)
		}
		if v.PendingSendNow != nil {
			addBlocks(v.PendingSendNow.Attachments)
			addFileRefs(v.PendingSendNow.FileRefs)
		}
		if v.PendingResend != nil {
			addBlocks(v.PendingResend.Images)
		}
		for _, msg := range v.Messages {
			if v.Id == "" || msg.Seq < 0 {
				addBlocks(msg.Images)
			}
		}
	}
	a.app.VisitDraftMediaPaths(addPath)
	addView(a.app.DraftView())
	for _, v := range a.app.Views {
		addView(v)
	}
	return keep
}

// garbageCollectMediaAsync 在后台按 media_refs 经 Runtime.MediaGC 防抖清理孤儿原图与 thumbs/ 缩略图。
func (a *view) garbageCollectMediaAsync() {
	if a.app.RT == nil || a.app.RT.Data == nil || a.app.RT.Data.MediaGC == nil {
		return
	}
	a.app.RT.TriggerMediaGC(a.activeDraftMediaKeepSet())
}

// pruneOrphanScratchAsync 在受 Runtime 生命周期管理的后台任务中调用 scratch.PruneOrphans，
// 先防根软链并快照既有目录名，再经主键覆盖索引 store.ExistingIDs 核验存活会话并安全清理孤儿目录。
func (a *view) pruneOrphanScratchAsync() {
	if a.app == nil || a.app.RT == nil || a.app.RT.Data == nil || a.app.RT.Data.Store == nil || a.app.DataDir == "" {
		return
	}
	rt := a.app.RT
	store, dataDir := rt.Data.Store, a.app.DataDir
	baseCtx := rt.LifeCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	rt.Spawn(func() {
		mgr := scratch.NewManager(dataDir)
		if _, err := mgr.PruneOrphans(func(ids []string) (map[string]struct{}, error) {
			return store.ExistingIDs(baseCtx, ids)
		}); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("plume: scratch orphan prune failed: %v", err)
		}
	})
}

// forgetSessionScratchAsync 在永久删除会话后异步移除其 scratch 目录与大输出 artifacts。
func (a *view) forgetSessionScratchAsync(ids ...string) {
	if a.app.DataDir == "" || len(ids) == 0 {
		return
	}
	dataDir := a.app.DataDir
	copied := append([]string(nil), ids...)
	runMediaDecodeJob(a.app.RT, func() {
		mgr := scratch.NewManager(dataDir)
		for _, id := range copied {
			if strings.TrimSpace(id) == "" {
				continue
			}
			if err := mgr.ForgetSession(id); err != nil {
				log.Printf("plume: forget scratch %s failed: %v", id, err)
			}
		}
	})
}
