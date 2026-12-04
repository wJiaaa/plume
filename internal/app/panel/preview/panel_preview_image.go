// panel_preview_image.go 负责图片头探测、防解压炸弹校验、跨平台降采样及 macOS 超大图 sips 缩放通道。
package preview

import (
	"bytes"
	"context"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"

	"plume/internal/app/state"
)

const (
	previewImageMaxSide         = 2400              // 预览位图最大边长（Retina 2x 屏对应 1200 pt，显著压低驻留内存与显存）
	previewImageHeaderMaxBytes  = 1 * 1024 * 1024   // 头部宽高探测最大读取字节数（防超长元数据扫完整文件）
	previewImageDirectMaxBytes  = 16 * 1024 * 1024  // 常规图免子进程直走 Go 降采样的体积阈值（16 MiB）
	previewImageDirectMaxPixels = 16 * 1000 * 1000  // 常规图免子进程直走 Go 降采样的像素阈值（16M）
	previewImageGoMaxBytes      = 64 * 1024 * 1024  // 跨平台纯 Go 解码的硬体积上限（64 MiB）
	maxPreviewImagePixel        = 64 * 1000 * 1000  // 纯 Go 解码像素总数上限（64M，防高压缩比解压炸弹 OOM）
	previewImageMacOSMaxBytes   = 256 * 1024 * 1024 // macOS sips 缩放通道硬体积上限（256 MiB）
	previewImageSIPSTimeout     = 8 * time.Second   // macOS sips 缩放单次执行超时
)

type imagePreviewResult struct {
	Bitmap         *ui.Bitmap
	ImgW           int
	ImgH           int
	ImgScaled      bool
	FallbackReason state.PreviewFallbackReason
	Canceled       bool
}

// IsImageDimensionsSafe 检查已知图片格式头部的像素总数是否处于纯 Go 安全解码阈值内。
func IsImageDimensionsSafe(raw []byte) bool {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		// 仅拦截解码器可识别但尺寸超限的解压炸弹；无法识别头部交由下游解码器判定失败。
		return true
	}
	return cfg.Width > 0 && cfg.Height > 0 && int64(cfg.Width)*int64(cfg.Height) <= maxPreviewImagePixel
}

func probeImageHeader(filePath string) (w, h int, format string, ok bool) {
	f, err := os.Open(filePath)
	if err != nil {
		return 0, 0, "", false
	}
	defer f.Close()
	cfg, fmtName, err := image.DecodeConfig(io.LimitReader(f, previewImageHeaderMaxBytes))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, "", false
	}
	return cfg.Width, cfg.Height, fmtName, true
}

func loadImagePreview(ctx context.Context, filePath string, size int64) imagePreviewResult {
	return loadImagePreviewWith(ctx, filePath, size, runtime.GOOS == "darwin", rasterizeScaledImageSIPS)
}

func loadImagePreviewWith(
	ctx context.Context,
	filePath string,
	size int64,
	allowSIPS bool,
	sipsFn func(context.Context, string, int) *ui.Bitmap,
) imagePreviewResult {
	if ctx != nil && ctx.Err() != nil {
		return imagePreviewResult{Canceled: true}
	}

	hardMaxBytes := int64(previewImageGoMaxBytes)
	if allowSIPS && sipsFn != nil {
		hardMaxBytes = previewImageMacOSMaxBytes
	}
	if size > hardMaxBytes {
		return imagePreviewResult{FallbackReason: state.PreviewFallbackImageTooLarge}
	}

	origW, origH, format, hasDim := probeImageHeader(filePath)
	pixels := int64(origW) * int64(origH)
	pixelsTooLargeForGo := hasDim && pixels > maxPreviewImagePixel
	canDirectGo := size <= previewImageDirectMaxBytes && (!hasDim || pixels <= previewImageDirectMaxPixels)
	canFallbackGo := size <= previewImageGoMaxBytes && !pixelsTooLargeForGo

	var bmp *ui.Bitmap
	var decodeAttempted bool

	switch {
	case canDirectGo:
		decodeAttempted = true
		bmp = decodeImageFileScaled(filePath, previewImageMaxSide)
	case allowSIPS && size <= previewImageMacOSMaxBytes && sipsFn != nil:
		decodeAttempted = true
		bmp = sipsFn(ctx, filePath, previewImageMaxSide)
		if ctx != nil && ctx.Err() != nil {
			return imagePreviewResult{Canceled: true}
		}
		if bmp == nil && canFallbackGo {
			bmp = decodeImageFileScaled(filePath, previewImageMaxSide)
		}
	case canFallbackGo:
		decodeAttempted = true
		bmp = decodeImageFileScaled(filePath, previewImageMaxSide)
	default:
		return imagePreviewResult{
			ImgW:           origW,
			ImgH:           origH,
			FallbackReason: state.PreviewFallbackImageTooLarge,
		}
	}

	if ctx != nil && ctx.Err() != nil {
		return imagePreviewResult{Canceled: true}
	}
	if bmp == nil {
		reason := state.PreviewFallbackImageDecodeFailed
		if !decodeAttempted || (hasDim && (size > previewImageGoMaxBytes || pixelsTooLargeForGo)) {
			reason = state.PreviewFallbackImageTooLarge
		}
		return imagePreviewResult{
			ImgW:           origW,
			ImgH:           origH,
			FallbackReason: reason,
		}
	}

	bmpW, bmpH := bmp.Size()
	dispW, dispH, scaled := resolveImageDisplayDims(origW, origH, format, hasDim, bmpW, bmpH)
	return imagePreviewResult{
		Bitmap:    bmp,
		ImgW:      dispW,
		ImgH:      dispH,
		ImgScaled: scaled,
	}
}

func resolveImageDisplayDims(origW, origH int, format string, hasDim bool, bmpW, bmpH int) (dispW, dispH int, scaled bool) {
	if !hasDim || origW <= 0 || origH <= 0 {
		return bmpW, bmpH, false
	}
	// 仅 JPEG 存在 EXIF 90°/270° 旋转，避免 GIF 局部首帧尺寸小于逻辑画布时被误判为旋转或降采样。
	if format == "jpeg" && ((origW > origH && bmpW < bmpH) || (origW < origH && bmpW > bmpH)) {
		origW, origH = origH, origW
	}
	return origW, origH, origW > previewImageMaxSide || origH > previewImageMaxSide
}

func decodeImageFileScaled(filePath string, maxSide int) *ui.Bitmap {
	raw, err := readFileLimited(filePath, previewImageGoMaxBytes+1)
	if err != nil || int64(len(raw)) > previewImageGoMaxBytes || !IsImageDimensionsSafe(raw) {
		return nil
	}
	bmp, err := ui.DecodeBitmapScaled(raw, maxSide)
	if err != nil {
		return nil
	}
	return bmp
}

func rasterizeScaledImageSIPS(parent context.Context, imgPath string, maxSide int) *ui.Bitmap {
	absImg, err := filepath.Abs(imgPath)
	if err != nil || absImg == "" {
		return nil
	}
	tmpDir, err := os.MkdirTemp("", "plume-img-*")
	if err != nil {
		return nil
	}
	defer func() {
		if rmErr := os.RemoveAll(tmpDir); rmErr != nil {
			log.Printf("plume: preview remove temp dir %s: %v", tmpDir, rmErr)
		}
	}()
	outPNG := filepath.Join(tmpDir, "preview.png")
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, previewImageSIPSTimeout)
	defer cancel()
	args := []string{"-s", "format", "png"}
	if origW, origH, _, ok := probeImageHeader(absImg); maxSide > 0 && (!ok || origW > maxSide || origH > maxSide) {
		args = append(args, "-Z", strconv.Itoa(maxSide))
	}
	args = append(args, absImg, "--out", outPNG)
	cmd := exec.CommandContext(ctx, "sips", args...)
	if err := cmd.Run(); err != nil {
		return nil
	}
	raw, err := readFileLimited(outPNG, previewImageGoMaxBytes+1)
	if err != nil || int64(len(raw)) > previewImageGoMaxBytes || !IsImageDimensionsSafe(raw) {
		return nil
	}
	bmp, err := ui.DecodeBitmapScaled(raw, maxSide)
	if err != nil {
		return nil
	}
	return bmp
}
