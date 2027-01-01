// attachments_lightbox_sources.go 负责灯箱原图字节读取与本地/内联位图及 SVG 异步解码缓存。
package media

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	"plume/internal/core/llm"
)

func bitmapImageSource(bmp *ui.Bitmap) ui.ImageSource {
	if bmp == nil {
		return nil
	}
	return bmp
}

func svgImageSource(svg *ui.SVG) ui.ImageSource {
	if svg == nil {
		return nil
	}
	return svg
}

func inlineCacheKey(prefix, data string) string {
	if len(data) <= 256 {
		return prefix + data
	}
	sum := sha256.Sum256([]byte(data))
	return prefix + hex.EncodeToString(sum[:16])
}

// ReadMediaImageBytes 按绝对路径或托管媒体单段对象 ID（<DataDir>/media/blobs/）读取媒体图片原始字节。
func ReadMediaImageBytes(a *state.App, relOrAbs string) ([]byte, error) {
	trimmed := strings.TrimSpace(relOrAbs)
	if trimmed == "" {
		return nil, os.ErrNotExist
	}
	if filepath.IsAbs(trimmed) {
		return os.ReadFile(filepath.Clean(trimmed))
	}
	absPath, _, err := llm.ResolveMediaBlobPath(MediaDir(a), trimmed)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(absPath)
}

// ReadLightboxImageBytes 安全复验并读取灯箱当前图片的原始字节（支持路径、安全绝对路径与内联 base64 回退）。
func ReadLightboxImageBytes(a *state.App, image stateoverlay.LightboxImage) ([]byte, error) {
	if image.Path == "" && image.Data != "" {
		return base64.StdEncoding.DecodeString(image.Data)
	}
	var raw []byte
	var err error
	if image.Root != "" || filepath.IsAbs(image.Path) {
		if validated, ok := ResolveMarkdownLocalImagePath(a, image.Root, image.Path); !ok {
			err = os.ErrPermission
		} else {
			raw, err = os.ReadFile(validated)
		}
	} else {
		raw, err = ReadMediaImageBytes(a, image.Path)
	}
	if err != nil && image.Data != "" {
		return base64.StdEncoding.DecodeString(image.Data)
	}
	return raw, err
}

// ResolveLightboxSource 解析灯箱当前图片的可渲染图像源，原图尚未就绪时自动回退 800px 缩略图避免首帧空窗。
func ResolveLightboxSource(a *state.App, cur stateoverlay.LightboxImage) (source ui.ImageSource, loading bool) {
	if cur.Path == "" && cur.Data != "" {
		source, loading = InlineImageSourceState(a, cur.Data)
	} else if cur.Root != "" || filepath.IsAbs(cur.Path) {
		source, loading = MarkdownImageSourceState(a, cur.Root, cur.Path)
	} else {
		var bmp *ui.Bitmap
		bmp, loading = MediaBitmapState(a, cur.Path)
		if bmp == nil {
			if thumb, _ := MediaThumbBitmapState(a, cur.Path, state.MediaThumbLargeMax); thumb != nil {
				bmp = thumb
			}
		}
		source = bitmapImageSource(bmp)
	}
	if source == nil && !loading && cur.Path != "" && cur.Data != "" {
		source, loading = InlineImageSourceState(a, cur.Data)
	}
	return source, loading
}

// MarkdownImageSourceState 按工作区/文档安全边界解析并异步解码本地图片（含 SVG）到有界 MarkdownImages LRU 缓存。
func MarkdownImageSourceState(a *state.App, root, path string) (source ui.ImageSource, loading bool) {
	clean, ok := ResolveMarkdownLocalImagePath(a, root, path)
	if !ok {
		return nil, false
	}
	if entry, found := a.Composer.MarkdownImages.Get(clean); found {
		return entry.Source, entry.Loading
	}
	decode := func(raw []byte) (ui.ImageSource, error) {
		if !llm.IsImageDimensionsSafe(raw) && !bytes.HasPrefix(bytes.ToLower(bytes.TrimSpace(raw)), []byte("<svg")) {
			return nil, os.ErrInvalid
		}
		src, err := ui.DecodeImage(raw)
		if err != nil {
			return nil, err
		}
		return src, nil
	}
	if !a.RT.HasDispatch() {
		var src ui.ImageSource
		if raw, err := os.ReadFile(clean); err == nil {
			src, _ = decode(raw)
		}
		entry := a.Composer.MarkdownImages.Put(clean, src, src == nil)
		return entry.Source, false
	}
	entry := a.Composer.MarkdownImages.BeginLoad(clean)
	update := a.RT.Dispatch
	runMediaDecodeJob(a.RT, func() {
		var src ui.ImageSource
		var err error
		if raw, rErr := os.ReadFile(clean); rErr == nil {
			src, err = decode(raw)
		} else {
			err = rErr
		}
		update(func() {
			a.Composer.MarkdownImages.FinishLoad(clean, entry, src, src == nil || err != nil)
			a.Composer.MarkdownImages.Bump()
		})
	})
	return nil, true
}

// InlineImageSourceState 支持工具结果等纯 base64 内联图片（兼顾位图与 SVG）在灯箱中展示。
func InlineImageSourceState(a *state.App, data string) (ui.ImageSource, bool) {
	if data == "" {
		return nil, false
	}
	if !isInlineSVGBase64(data) {
		bmp, loading := InlineImageBitmapState(a, data)
		return bitmapImageSource(bmp), loading
	}
	key := inlineCacheKey("inline-svg:", data)
	if entry, ok := a.Composer.MarkdownImages.Get(key); ok {
		return entry.Source, entry.Loading
	}
	parseSVG := func(rawB64 string) (ui.ImageSource, error) {
		raw, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil {
			return nil, err
		}
		parsed, err := ui.ParseSVG(raw)
		if err != nil {
			return nil, err
		}
		return svgImageSource(parsed), nil
	}
	if !a.RT.HasDispatch() {
		src, _ := parseSVG(data)
		entry := a.Composer.MarkdownImages.Put(key, src, src == nil)
		return entry.Source, false
	}
	entry := a.Composer.MarkdownImages.BeginLoad(key)
	update, payload := a.RT.Dispatch, data
	runMediaDecodeJob(a.RT, func() {
		src, err := parseSVG(payload)
		update(func() {
			a.Composer.MarkdownImages.FinishLoad(key, entry, src, src == nil || err != nil)
			a.Composer.MarkdownImages.Bump()
		})
	})
	return nil, true
}

func isInlineSVGBase64(data string) bool {
	prefix := strings.TrimSpace(data)
	if len(prefix) > 344 {
		prefix = prefix[:344]
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(prefix, "="))
	if err != nil {
		return false
	}
	head := bytes.ToLower(bytes.TrimSpace(raw))
	return bytes.HasPrefix(head, []byte("<svg")) || (bytes.HasPrefix(head, []byte("<?xml")) && bytes.Contains(head, []byte("<svg")))
}

// InlineImageBitmapState 以内容键查询或异步解码 base64 内联图片，复用 MediaBitmaps LRU 缓存且不阻塞渲染线程。
func InlineImageBitmapState(a *state.App, data string) (*ui.Bitmap, bool) {
	if data == "" {
		return nil, false
	}
	key := inlineCacheKey("inline:", data)
	if cached, ok := a.Composer.MediaBitmaps.Get(key); ok {
		return cached, false
	}
	if a.Composer.MediaBitmaps.Failed[key] {
		return nil, false
	}
	decode := func(rawB64 string) (*ui.Bitmap, error) {
		raw, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil {
			return nil, err
		}
		if !llm.IsImageDimensionsSafe(raw) {
			return nil, os.ErrInvalid
		}
		return ui.DecodeBitmap(raw)
	}
	if !a.RT.HasDispatch() {
		bmp, err := decode(data)
		FinishMediaBitmapLoad(a, key, bmp, err)
		return bmp, false
	}
	a.Composer.MediaBitmaps.Init()
	if !a.Composer.MediaBitmaps.Loading[key] {
		a.Composer.MediaBitmaps.Loading[key] = true
		update, payload := a.RT.Dispatch, data
		runMediaDecodeJob(a.RT, func() {
			bmp, err := decode(payload)
			update(func() {
				FinishMediaBitmapLoad(a, key, bmp, err)
			})
		})
	}
	return nil, true
}
