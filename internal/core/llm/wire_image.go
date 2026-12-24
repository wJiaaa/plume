// wire_image.go 提供零 GUI 依赖的图片安全尺寸校验、本地无损优化落盘（<DataDir>/media/blobs/）与面向大模型的动态无损/预算高保真压缩及磁盘缓存。
package llm

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	// MaxSafeImagePixels 限制标准图片像素总数上限（64M，防御 PNG/WebP 解压炸弹 OOM）。
	MaxSafeImagePixels = 64 * 1000 * 1000
	// MaxLocalStoreImageSide 限制本地落盘单边最大像素（4096px），兼顾高分屏锐度与内存安全。
	MaxLocalStoreImageSide = 4096
	// MaxLocalStoreImagePixels 超过 25MP 的超大原图落盘时安全等比降采样。
	MaxLocalStoreImagePixels = 25 * 1000 * 1000

	// WireImageDefaultMaxSide 模型视觉编码器甜点区长边上限（1568px）。
	WireImageDefaultMaxSide = 1568
	// WireImageSingleTargetBytes 单图传输目标预算（900 KiB）。
	WireImageSingleTargetBytes = 900 * 1024
	// WireImageBatchTotalBudget 多图单次请求总目标体积预算（3.2 MiB，动态均摊至单张）。
	WireImageBatchTotalBudget = 3200 * 1024
	// WireImageMinPerImageBudget 多图均摊时的单图保底目标预算（220 KiB），避免过度压缩糊字。
	WireImageMinPerImageBudget = 220 * 1024
	// WireImageHardMaxBytes 发往模型的单图绝对字节上限（4.5 MiB，兼容主流模型 5MB 上限）。
	WireImageHardMaxBytes = 4500 * 1024
	// WireImageMaxSourceBytes 允许读取并尝试压缩的本地源图最大体积（50 MiB）。
	WireImageMaxSourceBytes = 50 << 20
)

// WireImageProfile 描述发往大模型时的单图分辨率与体积预算档位。
type WireImageProfile struct {
	MaxSide      int
	TargetBytes  int
	HardMaxBytes int
}

// DefaultWireImageProfile 按单次消息/工具结果的图片批次数量计算发包压缩预算。
func DefaultWireImageProfile(batchCount int) WireImageProfile {
	target := WireImageSingleTargetBytes
	if batchCount > 1 {
		per := WireImageBatchTotalBudget / batchCount
		if per < WireImageMinPerImageBudget {
			per = WireImageMinPerImageBudget
		}
		if per < target {
			target = per
		}
	}
	return WireImageProfile{
		MaxSide:      WireImageDefaultMaxSide,
		TargetBytes:  target,
		HardMaxBytes: WireImageHardMaxBytes,
	}
}

// IsImageDimensionsSafe 通过 image.DecodeConfig（覆盖 PNG/JPEG/GIF/WebP）校验单边与总像素是否处于安全阈值内。
func IsImageDimensionsSafe(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return true
	}
	const maxSafeSide = 16384
	return cfg.Width > 0 && cfg.Height > 0 &&
		cfg.Width <= maxSafeSide && cfg.Height <= maxSafeSide &&
		int64(cfg.Width)*int64(cfg.Height) <= MaxSafeImagePixels
}

// OptimizeLocalImageLossless 对本地待存档图片做安全尺寸护栏与动态无损优化：
// - GIF 直接原样保留动图；
// - 超大分辨率（>4096px 或 >25MP）安全高质量等比降采样防客户端爆内存；
// - PNG 执行去冗余元数据 + BestCompression 无损重编码，仅在确实变小时才替换原字节。
func OptimizeLocalImageLossless(raw []byte, mediaType string) (out []byte, outMediaType string, downsampled bool, err error) {
	if len(raw) == 0 {
		return nil, "", false, errors.New("image data is empty")
	}
	mt := normalizeImageMIME(mediaType, raw)
	if mt == "image/gif" {
		if !IsImageDimensionsSafe(raw) {
			return nil, "", false, errors.New("image dimensions exceed safe decoding limit")
		}
		return raw, mt, false, nil
	}
	cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(raw))
	if cfgErr == nil {
		if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > MaxSafeImagePixels {
			return nil, "", false, fmt.Errorf("image dimensions %dx%d exceed safe decoding limit", cfg.Width, cfg.Height)
		}
	}
	needDownsample := cfgErr == nil && (cfg.Width > MaxLocalStoreImageSide || cfg.Height > MaxLocalStoreImageSide || int64(cfg.Width)*int64(cfg.Height) > MaxLocalStoreImagePixels)
	if !needDownsample && mt != "image/png" {
		return raw, mt, false, nil
	}
	img, _, decErr := image.Decode(bytes.NewReader(raw))
	if decErr != nil {
		if needDownsample {
			return nil, "", false, decErr
		}
		return raw, mt, false, nil
	}
	if needDownsample {
		img = scaleImageToMaxSide(img, MaxLocalStoreImageSide)
		if mt == "image/jpeg" {
			if encoded, ok := encodeJPEGBytes(img, 90); ok {
				return encoded, "image/jpeg", true, nil
			}
		}
		if encoded, ok := encodeBestPNGBytes(img); ok {
			return encoded, "image/png", true, nil
		}
		return raw, mt, false, nil
	}
	// 同分辨率 PNG：无损去元数据 + BestCompression，仅真变小才替换。
	if encoded, ok := encodeBestPNGBytes(img); ok && len(encoded) < len(raw) {
		return encoded, "image/png", false, nil
	}
	return raw, mt, false, nil
}

// OptimizeWireImageBytes 执行发往大模型前的三档动态无损/高保真压缩，保证文字锐利同时严格收敛体积，绝不静默丢图。
func OptimizeWireImageBytes(raw []byte, mediaType string, prof WireImageProfile) (out []byte, outMediaType string, err error) {
	if len(raw) == 0 {
		return nil, "", errors.New("empty image payload")
	}
	if prof.MaxSide <= 0 {
		prof.MaxSide = WireImageDefaultMaxSide
	}
	if prof.TargetBytes <= 0 {
		prof.TargetBytes = WireImageSingleTargetBytes
	}
	if prof.HardMaxBytes <= 0 {
		prof.HardMaxBytes = WireImageHardMaxBytes
	}
	mt := normalizeImageMIME(mediaType, raw)
	cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(raw))
	if cfgErr == nil && (cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > MaxSafeImagePixels) {
		return nil, "", fmt.Errorf("image dimensions %dx%d exceed safe decoding limit", cfg.Width, cfg.Height)
	}
	withinDim := cfgErr == nil && cfg.Width <= prof.MaxSide && cfg.Height <= prof.MaxSide

	// GIF 在预算内原样透传保留动图。
	if mt == "image/gif" && withinDim && len(raw) <= prof.TargetBytes {
		return raw, mt, nil
	}
	// 档位 1：尺寸与体积已满足目标预算时优先纯无损直通或无损重压 PNG（极适合代码/UI 截图）。
	if withinDim && len(raw) <= prof.TargetBytes {
		if mt == "image/png" && len(raw) > 128*1024 {
			if img, _, decErr := image.Decode(bytes.NewReader(raw)); decErr == nil {
				if best, ok := encodeBestPNGBytes(img); ok && len(best) < len(raw) {
					return best, "image/png", nil
				}
			}
		}
		return raw, mt, nil
	}

	img, _, decErr := image.Decode(bytes.NewReader(raw))
	if decErr != nil {
		if len(raw) <= prof.HardMaxBytes {
			return raw, mt, nil
		}
		return nil, "", fmt.Errorf("decode oversized image failed: %w", decErr)
	}

	// 档位 2：超长边先高质量等比缩放到模型视觉甜点区，再尝试纯无损 PNG。
	cur := scaleImageToMaxSide(img, prof.MaxSide)
	hasAlpha := imageHasRealAlpha(cur)
	if mt == "image/png" || hasAlpha {
		if bestPNG, ok := encodeBestPNGBytes(cur); ok && len(bestPNG) <= prof.TargetBytes {
			return bestPNG, "image/png", nil
		}
	}

	// 档位 3：超出传输预算时动态收敛——无透明通道的自然图/全屏截图/视频帧采用高保真 JPEG 阶梯收敛。
	if !hasAlpha {
		if data, ok := compressToBudgetJPEG(cur, prof.TargetBytes, prof.HardMaxBytes); ok {
			return data, "image/jpeg", nil
		}
	} else {
		// 含透明通道的 UI 图优先缩边保持无损 PNG，仅在仍超硬上限时白底合成高保真 JPEG 防止丢图。
		for _, side := range []int{1280, 1024, 768} {
			scaled := scaleImageToMaxSide(cur, side)
			if bestPNG, ok := encodeBestPNGBytes(scaled); ok && len(bestPNG) <= prof.TargetBytes {
				return bestPNG, "image/png", nil
			}
		}
		if bestPNG, ok := encodeBestPNGBytes(cur); ok && len(bestPNG) <= prof.HardMaxBytes {
			return bestPNG, "image/png", nil
		}
		flat := flattenImageOnWhite(cur)
		if data, ok := compressToBudgetJPEG(flat, prof.TargetBytes, prof.HardMaxBytes); ok {
			return data, "image/jpeg", nil
		}
	}

	if len(raw) <= prof.HardMaxBytes {
		return raw, mt, nil
	}
	return nil, "", fmt.Errorf("image exceeds maximum wire transfer limit (%d bytes)", prof.HardMaxBytes)
}

func compressToBudgetJPEG(img image.Image, targetBytes, hardMaxBytes int) ([]byte, bool) {
	var best []byte
	for _, side := range []int{0, 1280, 1024, 768} {
		cur := img
		if side > 0 {
			cur = scaleImageToMaxSide(img, side)
		}
		for _, q := range []int{88, 82, 76} {
			if encoded, ok := encodeJPEGBytes(cur, q); ok {
				if len(best) == 0 || len(encoded) < len(best) {
					best = encoded
				}
				if len(encoded) <= targetBytes {
					return encoded, true
				}
			}
		}
	}
	if len(best) > 0 && len(best) <= hardMaxBytes {
		return best, true
	}
	return nil, false
}

func scaleImageToMaxSide(src image.Image, maxSide int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || maxSide <= 0 || (w <= maxSide && h <= maxSide) {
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

func encodeBestPNGBytes(img image.Image) ([]byte, bool) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}

func encodeJPEGBytes(img image.Image, quality int) ([]byte, bool) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}

func imageHasRealAlpha(img image.Image) bool {
	if op, ok := img.(interface{ Opaque() bool }); ok && op.Opaque() {
		return false
	}
	b := img.Bounds()
	stepX := max(1, b.Dx()/64)
	stepY := max(1, b.Dy()/64)
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			if _, _, _, a := img.At(x, y).RGBA(); a < 0xffff {
				return true
			}
		}
	}
	return false
}

func flattenImageOnWhite(src image.Image) image.Image {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Over)
	return dst
}

func normalizeImageMIME(mediaType string, raw []byte) string {
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	if mt == "image/jpg" {
		mt = "image/jpeg"
	}
	switch mt {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return mt
	}
	if len(raw) > 0 {
		sniff := strings.ToLower(http.DetectContentType(raw))
		switch sniff {
		case "image/png", "image/jpeg", "image/gif", "image/webp":
			return sniff
		}
	}
	// 显式声明了非位图/不支持的 MIME（如 image/svg+xml、image/heic）时原样保留，交由上层协议按不支持图片处理，不伪造成 image/png 触发 400。
	if mt != "" {
		return mt
	}
	return "image/png"
}

func extForImageMIME(mt, name string) string {
	switch strings.ToLower(strings.TrimSpace(mt)) {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return ".png"
	case ".jpg", ".jpeg":
		return ".jpg"
	case ".gif":
		return ".gif"
	case ".webp":
		return ".webp"
	}
	return ""
}
