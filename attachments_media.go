// attachments_media.go 实现 session-media 缩略图生成（800px / 128px，跳过 GIF）、原子文件写入、媒体孤儿 GC 与回复正文多图灯箱采集。
package main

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

	"plume/internal/llm"
	"plume/internal/scratch"
)

const (
	mediaThumbLargeMax = 800
	mediaThumbSmallMax = 128
)

// mediaThumbPath 返回 session-media/thumbs/<stem>.<maxSide>.jpg 的缩略图路径。
func mediaThumbPath(mediaDir, filename string, maxSide int) string {
	base := filepath.Base(filename)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	if stem == "" {
		return ""
	}
	ext := ".800.jpg"
	if maxSide <= mediaThumbSmallMax {
		ext = ".128.jpg"
	}
	return filepath.Join(mediaDir, "thumbs", stem+ext)
}

// writeFileAtomic 将 data 写入同目录临时文件并 fsync 后原子 rename 覆盖 dst，写入失败绝不破坏原文件。
func writeFileAtomic(dst string, data []byte, perm os.FileMode) error {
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
	if !isImageDimensionsSafe(raw) {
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
	for _, maxSide := range []int{mediaThumbLargeMax, mediaThumbSmallMax} {
		dst := mediaThumbPath(mediaDir, filename, maxSide)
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
		if err := writeFileAtomic(dst, out.Bytes(), 0o600); err != nil {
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
func (a *app) activeDraftMediaKeepSet() map[string]bool {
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
	addView := func(v *sessionView) {
		if v == nil {
			return
		}
		for _, q := range v.queue {
			addBlocks(q.Attachments)
		}
		if v.pendingSendNow != nil {
			addBlocks(v.pendingSendNow.Attachments)
		}
		if v.pendingResend != nil {
			addBlocks(v.pendingResend.images)
		}
		for _, msg := range v.messages {
			if v.id == "" || msg.seq < 0 {
				addBlocks(msg.images)
			}
		}
	}
	for _, att := range a.attachments {
		if att.isImage {
			addPath(att.mediaPath)
		}
	}
	for _, d := range a.drafts {
		for _, att := range d.attachments {
			if att.isImage {
				addPath(att.mediaPath)
			}
		}
	}
	addView(a.draft)
	for _, v := range a.views {
		addView(v)
	}
	return keep
}

// garbageCollectMediaAsync 在后台按 media_refs 串行防抖清理孤儿原图与 thumbs/ 缩略图，
// 使用互斥锁维护 pending 标记与最新活跃草稿 keep 快照，避免丢触发与误删新粘贴的草稿图。
func (a *app) garbageCollectMediaAsync() {
	if a.store == nil || a.dataDir == "" {
		return
	}
	keep := a.activeDraftMediaKeepSet()
	a.mediaGCMu.Lock()
	a.mediaGCKeep = keep
	a.mediaGCPending = true
	if a.mediaGCRunning {
		a.mediaGCMu.Unlock()
		return
	}
	a.mediaGCRunning = true
	a.mediaGCMu.Unlock()

	store := a.store
	mediaDir := a.mediaDir()
	go func() {
		for {
			a.mediaGCMu.Lock()
			if !a.mediaGCPending {
				a.mediaGCRunning = false
				a.mediaGCMu.Unlock()
				return
			}
			a.mediaGCPending = false
			curKeep := a.mediaGCKeep
			a.mediaGCMu.Unlock()

			if _, err := store.GarbageCollectMedia(context.Background(), mediaDir, curKeep); err != nil {
				log.Printf("plume: media gc failed: %v", err)
			}
		}
	}()
}

// pruneOrphanScratchAsync 先快照当前磁盘上已有的 scratch 会话目录，再查数据库全量存活会话（含已归档），
// 仅清理「先于查询就存在且已不在数据库内」的孤儿目录，避免先查后扫的 TOCTOU 误删刚新建的会话目录。
func (a *app) pruneOrphanScratchAsync() {
	if a.store == nil || a.dataDir == "" {
		return
	}
	store, dataDir := a.store, a.dataDir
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
func (a *app) forgetSessionScratchAsync(ids ...string) {
	if a.dataDir == "" || len(ids) == 0 {
		return
	}
	dataDir := a.dataDir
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
func (a *app) openMarkdownImageLightbox(cwd string, msgID int, clickedDest, clickedAlt string) {
	resolvedClicked, ok := resolveMarkdownLocalImagePath(cwd, clickedDest)
	if !ok {
		return
	}
	var images []lightboxImage
	startIdx := 0
	if view := a.currentView(); view != nil && msgID > 0 {
		for _, msg := range view.messages {
			if msg.id == msgID {
				images = collectMessageMarkdownImages(cwd, msg.text)
				break
			}
		}
	}
	if len(images) == 0 {
		title := strings.TrimSpace(clickedAlt)
		if title == "" {
			title = filepath.Base(resolvedClicked)
		}
		images = []lightboxImage{{title: title, path: resolvedClicked, root: cwd}}
	} else {
		for i, img := range images {
			if filepath.Clean(img.path) == filepath.Clean(resolvedClicked) {
				startIdx = i
				break
			}
		}
	}
	a.openImageLightbox(images, startIdx)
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
func collectMessageMarkdownImages(cwd, mdText string) []lightboxImage {
	if cwd == "" || strings.TrimSpace(mdText) == "" {
		return nil
	}
	doc := parser.Parse(mdText)
	var out []lightboxImage
	seen := map[string]bool{}
	for i := 0; i < doc.Len(); i++ {
		if doc.Block(i).Kind != parser.Paragraph {
			continue
		}
		in := doc.Inlines(i)
		// 与 markdown.imagesOnly 保持一致：仅独立图片段落进灯箱；超链接包裹的图片仍走链接跳转。
		onlyImages := true
		hasImg := false
		for k := 0; k < len(in); k = in[k].Next {
			switch in[k].Kind {
			case parser.Image:
				hasImg = true
			case parser.SoftBreak, parser.LineBreak:
			case parser.Text:
				if strings.TrimSpace(in[k].Text) != "" {
					onlyImages = false
				}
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
			out = append(out, lightboxImage{title: title, path: abs, root: cwd})
		}
	}
	return out
}
