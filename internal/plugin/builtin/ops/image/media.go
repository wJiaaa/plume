// media.go 实现生图结果的内容寻址写入 session-media/ 与 800px/128px 缩略图生成（严格跳过 GIF 保留动图）。
package image

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"plume/internal/infra/storage/atomicfile"
)

const (
	thumbLargeMax = 800
	thumbSmallMax = 128
)

// MediaDir 返回 session-media 根目录路径。
func MediaDir(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		return ""
	}
	return filepath.Join(dataDir, "session-media")
}

// ThumbPath 返回 session-media/thumbs/<stem>.<800|128>.jpg 的缩略图路径。
func ThumbPath(dataDir, filename string, maxSide int) string {
	base := filepath.Base(filename)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	if stem == "" || MediaDir(dataDir) == "" {
		return ""
	}
	ext := ".800.jpg"
	if maxSide <= thumbSmallMax {
		ext = ".128.jpg"
	}
	return filepath.Join(MediaDir(dataDir), "thumbs", stem+ext)
}

// SaveContentAddressed 将生图字节按 sha256[:16]+ext 内容寻址写入 session-media/，
// 并为非 GIF 图片同步生成 800px / 128px JPEG 缩略图。
func SaveContentAddressed(dataDir string, raw []byte, mediaType string) (filename string, width, height int, resolvedMIME string, err error) {
	if len(raw) == 0 {
		return "", 0, 0, "", errors.New("image: empty payload")
	}
	dir := MediaDir(dataDir)
	if dir == "" {
		return "", 0, 0, "", errors.New("image: empty dataDir")
	}
	resolvedMIME, ext := normalizeMediaTypeAndExt(raw, mediaType)
	sum := sha256.Sum256(raw)
	filename = hex.EncodeToString(sum[:16]) + ext
	dst := filepath.Join(dir, filename)
	if _, statErr := os.Stat(dst); statErr != nil {
		if err := writeFileAtomic(dst, raw, 0o600); err != nil {
			return "", 0, 0, "", err
		}
	}

	if cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(raw)); cfgErr == nil {
		width, height = cfg.Width, cfg.Height
	}
	// GIF 跳过缩略图烘焙，保留完整动图帧。
	if resolvedMIME != "image/gif" {
		generateThumbnails(dataDir, filename, raw)
	}
	return filename, width, height, resolvedMIME, nil
}

func generateThumbnails(dataDir, filename string, raw []byte) {
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return
	}
	for _, maxSide := range []int{thumbLargeMax, thumbSmallMax} {
		dst := ThumbPath(dataDir, filename, maxSide)
		if dst == "" {
			continue
		}
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		resized := scaleMaxSide(src, maxSide)
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, resized, &jpeg.Options{Quality: 85}); err != nil {
			continue
		}
		_ = writeFileAtomic(dst, buf.Bytes(), 0o600)
	}
}

func scaleMaxSide(src image.Image, maxSide int) image.Image {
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

// validateImageBytes 强制校验图片魔数（PNG/JPEG/GIF/WebP）与 image.DecodeConfig 合法尺寸，
// 非合法图片立即报错拒绝，严禁静默回落为 image/png 导致任意文件被外传。
func validateImageBytes(raw []byte) (mediaType, ext string, err error) {
	if len(raw) == 0 {
		return "", "", errors.New("empty image data")
	}
	var wantFormat string
	switch {
	case len(raw) >= 8 && bytes.Equal(raw[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		mediaType, ext, wantFormat = "image/png", ".png", "png"
	case len(raw) >= 3 && raw[0] == 0xFF && raw[1] == 0xD8 && raw[2] == 0xFF:
		mediaType, ext, wantFormat = "image/jpeg", ".jpg", "jpeg"
	case len(raw) >= 6 && (bytes.Equal(raw[:6], []byte("GIF87a")) || bytes.Equal(raw[:6], []byte("GIF89a"))):
		mediaType, ext, wantFormat = "image/gif", ".gif", "gif"
	case len(raw) >= 12 && bytes.Equal(raw[:4], []byte("RIFF")) && bytes.Equal(raw[8:12], []byte("WEBP")):
		mediaType, ext, wantFormat = "image/webp", ".webp", "webp"
	default:
		return "", "", fmt.Errorf("unsupported or non-image file format (%s)", http.DetectContentType(raw))
	}
	cfg, format, decErr := image.DecodeConfig(bytes.NewReader(raw))
	if decErr != nil {
		return "", "", fmt.Errorf("corrupted or invalid %s image: %w", wantFormat, decErr)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return "", "", errors.New("image has non-positive dimensions")
	}
	if format != wantFormat {
		return "", "", fmt.Errorf("image format mismatch: magic=%s decoded=%s", wantFormat, format)
	}
	return mediaType, ext, nil
}

func normalizeMediaTypeAndExt(raw []byte, hint string) (string, string) {
	mt := strings.ToLower(strings.TrimSpace(hint))
	if mt == "" {
		if len(raw) >= 12 && bytes.Equal(raw[0:4], []byte("RIFF")) && bytes.Equal(raw[8:12], []byte("WEBP")) {
			mt = "image/webp"
		} else {
			mt = strings.ToLower(http.DetectContentType(raw))
		}
	}
	switch mt {
	case "image/jpeg", "image/jpg":
		return "image/jpeg", ".jpg"
	case "image/gif":
		return "image/gif", ".gif"
	case "image/webp":
		return "image/webp", ".webp"
	default:
		return "image/png", ".png"
	}
}

func writeFileAtomic(path string, body []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if mode == 0o600 {
		return atomicfile.WritePrivate(path, body)
	}
	tmp, err := os.CreateTemp(dir, ".img-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := atomicfile.RenameWithRetry(tmpPath, path); err != nil {
		return err
	}
	ok = true
	return nil
}
