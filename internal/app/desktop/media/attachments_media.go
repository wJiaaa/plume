// attachments_media.go 实现 session-media 缩略图生成（800px / 128px，跳过 GIF）、原子文件写入、媒体孤儿 GC 与回复正文多图灯箱采集。
package media

import (
	"bytes"
	"context"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"
	"golang.org/x/image/draw"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/scratch"
)

const (
	MediaThumbLargeMax = 800
	MediaThumbSmallMax = 128
)

// mediaThumbPath 返回 session-media/thumbs/<stem>.<maxSide>.jpg 的缩略图路径。
func MediaThumbPath(mediaDir, filename string, maxSide int) string {
	base := filepath.Base(filename)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	if stem == "" {
		return ""
	}
	ext := ".800.jpg"
	if maxSide <= MediaThumbSmallMax {
		ext = ".128.jpg"
	}
	return filepath.Join(mediaDir, "thumbs", stem+ext)
}

// writeFileAtomic 将 data 写入同目录临时文件并 fsync 后原子 rename 覆盖 dst，写入失败绝不破坏原文件。
func WriteFileAtomic(dst string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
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
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath) // 覆盖失败后尽力回收临时文件
		return err
	}
	return nil
}

// generateMediaThumbnails 为非 GIF 图片在 session-media/thumbs/ 生成 800px 与 128px 两档 JPEG 缩略图（跳过 GIF 保留动图）。
func generateMediaThumbnails(mediaDir, filename string, raw []byte, mediaType string) {
	if mediaDir == "" || filename == "" || len(raw) == 0 {
		return
	}
	if strings.EqualFold(mediaType, "image/gif") || strings.EqualFold(filepath.Ext(filename), ".gif") {
		return
	}
	if !kit.IsImageDimensionsSafe(raw) {
		return
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return
	}
	thumbsDir := filepath.Join(mediaDir, "thumbs")
	if err := os.MkdirAll(thumbsDir, 0o700); err != nil {
		return
	}
	for _, maxSide := range []int{MediaThumbLargeMax, MediaThumbSmallMax} {
		dst := MediaThumbPath(mediaDir, filename, maxSide)
		if dst == "" {
			continue
		}
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		resized := scaleImageMaxSide(src, maxSide)
		var out bytes.Buffer
		if err := jpeg.Encode(&out, resized, &jpeg.Options{Quality: 85}); err != nil {
			continue
		}
		if err := WriteFileAtomic(dst, out.Bytes(), 0o600); err != nil {
			log.Printf("plume: generateMediaThumbnails write %s: %v", dst, err)
		}
	}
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
	keep := map[string]bool{}
	addPath := func(p string) {
		if p != "" {
			keep[filepath.Base(p)] = true
		}
	}
	addBlocks := func(blocks []llm.Content) {
		for _, blk := range blocks {
			if blk.Type == "image" {
				addPath(blk.Path)
			}
		}
	}
	addView := func(v *state.SessionView) {
		if v == nil {
			return
		}
		for _, q := range v.Queue {
			addBlocks(q.Attachments)
		}
		if v.PendingSendNow != nil {
			addBlocks(v.PendingSendNow.Attachments)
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
	for _, att := range a.Attachments {
		if att.IsImage {
			addPath(att.MediaPath)
		}
	}
	for _, d := range a.Drafts {
		for _, att := range d.Attachments {
			if att.IsImage {
				addPath(att.MediaPath)
			}
		}
	}
	addView(a.Draft)
	for _, v := range a.Views {
		addView(v)
	}
	return keep
}

// garbageCollectMediaAsync 在后台按 media_refs 串行防抖清理孤儿原图与 thumbs/ 缩略图，
// 使用互斥锁维护 pending 标记与最新活跃草稿 keep 快照，避免丢触发与误删新粘贴的草稿图。
func (a *view) garbageCollectMediaAsync() {
	if a.Store == nil || a.DataDir == "" {
		return
	}
	keep := a.activeDraftMediaKeepSet()
	a.MediaGCMu.Lock()
	a.MediaGCKeep = keep
	a.MediaGCPending = true
	if a.MediaGCRunning {
		a.MediaGCMu.Unlock()
		return
	}
	a.MediaGCRunning = true
	a.MediaGCMu.Unlock()

	store := a.Store
	mediaDir := a.mediaDir()
	go func() {
		for {
			a.MediaGCMu.Lock()
			if !a.MediaGCPending {
				a.MediaGCRunning = false
				a.MediaGCMu.Unlock()
				return
			}
			a.MediaGCPending = false
			curKeep := a.MediaGCKeep
			a.MediaGCMu.Unlock()

			if _, err := store.GarbageCollectMedia(context.Background(), mediaDir, curKeep); err != nil {
				log.Printf("plume: media gc failed: %v", err)
			}
		}
	}()
}

// pruneOrphanScratchAsync 先快照当前磁盘上已有的 scratch 会话目录，再查数据库全量存活会话（含已归档），
// 仅清理「先于查询就存在且已不在数据库内」的孤儿目录，避免先查后扫的 TOCTOU 误删刚新建的会话目录。
func (a *view) pruneOrphanScratchAsync() {
	if a.Store == nil || a.DataDir == "" {
		return
	}
	store, dataDir := a.Store, a.DataDir
	go func() {
		mgr := scratch.NewManager(dataDir)
		entries, err := os.ReadDir(mgr.Root())
		if err != nil {
			if !os.IsNotExist(err) {
				log.Printf("plume: scratch dir scan failed: %v", err)
			}
			return
		}
		if len(entries) == 0 {
			return
		}
		list, err := store.List(context.Background())
		if err != nil {
			log.Printf("plume: scratch orphan scan failed: %v", err)
			return
		}
		alive := make(map[string]bool, len(list))
		for _, s := range list {
			alive[s.ID] = true
		}
		for _, ent := range entries {
			id := ent.Name()
			if alive[id] {
				continue
			}
			if err := mgr.ForgetSession(id); err != nil {
				log.Printf("plume: scratch orphan prune %s failed: %v", id, err)
			}
		}
	}()
}

// forgetSessionScratchAsync 在永久删除会话后异步移除其 scratch 目录与大输出 artifacts。
func (a *view) forgetSessionScratchAsync(ids ...string) {
	if a.DataDir == "" || len(ids) == 0 {
		return
	}
	dataDir := a.DataDir
	copied := append([]string(nil), ids...)
	go func() {
		mgr := scratch.NewManager(dataDir)
		for _, id := range copied {
			if strings.TrimSpace(id) == "" {
				continue
			}
			if err := mgr.ForgetSession(id); err != nil {
				log.Printf("plume: forget scratch %s failed: %v", id, err)
			}
		}
	}()
}

// openMarkdownImageLightbox 打开回复正文内点击的本地图片灯箱，并收集同一回复内全部独立本地图支持左右翻阅。
func (a *view) openMarkdownImageLightbox(cwd string, msgID int, clickedDest, clickedAlt string) {
	resolvedClicked, ok := resolveMarkdownLocalImagePath(cwd, clickedDest)
	if !ok {
		return
	}
	var images []state.LightboxImage
	startIdx := 0
	if view := a.CurrentView(); view != nil && msgID > 0 {
		for _, msg := range view.Messages {
			if msg.Id == msgID {
				images = collectMessageMarkdownImages(cwd, msg.Text)
				break
			}
		}
	}
	if len(images) == 0 {
		title := strings.TrimSpace(clickedAlt)
		if title == "" {
			title = filepath.Base(resolvedClicked)
		}
		images = []state.LightboxImage{{Title: title, Path: resolvedClicked, Root: cwd}}
	} else {
		for i, img := range images {
			if filepath.Clean(img.Path) == filepath.Clean(resolvedClicked) {
				startIdx = i
				break
			}
		}
	}
	a.OpenImageLightbox(images, startIdx)
}

func resolveMarkdownLocalImagePath(cwd, dest string) (string, bool) {
	if cwd == "" || dest == "" || strings.Contains(dest, "://") || strings.HasPrefix(dest, "data:") {
		return "", false
	}
	baseAbs, err := filepath.Abs(cwd)
	if err != nil {
		return "", false
	}
	if realBase, err := filepath.EvalSymlinks(baseAbs); err == nil {
		baseAbs = realBase
	}
	raw := filepath.FromSlash(strings.TrimPrefix(dest, "file:"))
	if filepath.IsAbs(raw) {
		return "", false
	}
	joined := filepath.Clean(filepath.Join(baseAbs, raw))
	resolved, err := filepath.EvalSymlinks(joined)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(baseAbs, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 20<<20 {
		return "", false
	}
	return resolved, true
}

// collectMessageMarkdownImages 从单条回复 Markdown 文本中按顺序采集所有非链接嵌套的独立本地图片。
func collectMessageMarkdownImages(cwd, mdText string) []state.LightboxImage {
	if cwd == "" || strings.TrimSpace(mdText) == "" {
		return nil
	}
	doc := parser.Parse(mdText)
	var out []state.LightboxImage
	seen := map[string]bool{}
	for i := 0; i < doc.Len(); i++ {
		if doc.Block(i).Kind != parser.Paragraph {
			continue
		}
		in := doc.Inlines(i)
		// 与 markdown.imagesOnly 保持一致：仅独立图片段落进灯箱；超链接包裹的图片仍走链接跳转。
		onlyImages, hasImg := true, false
		for k := 0; k < len(in); k = in[k].Next {
			switch in[k].Kind {
			case parser.Image:
				hasImg = true
			case parser.SoftBreak, parser.LineBreak:
			case parser.Text:
				onlyImages = onlyImages && strings.TrimSpace(in[k].Text) == ""
			default:
				onlyImages = false
			}
		}
		if !onlyImages || !hasImg {
			continue
		}
		for k := 0; k < len(in); k = in[k].Next {
			if in[k].Kind != parser.Image {
				continue
			}
			abs, ok := resolveMarkdownLocalImagePath(cwd, in[k].Dest)
			if !ok || seen[abs] {
				continue
			}
			seen[abs] = true
			title := strings.TrimSpace(parser.PlainText(in[k+1 : in[k].Next]))
			if title == "" {
				title = filepath.Base(abs)
			}
			out = append(out, state.LightboxImage{Title: title, Path: abs, Root: cwd})
		}
	}
	return out
}
