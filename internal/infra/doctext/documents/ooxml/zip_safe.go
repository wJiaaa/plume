// zip_safe.go 提供防解压炸弹的 ZIP 读取预算、白名单内嵌图片降采样压缩与 DataURI 编码、安全链接过滤与自然排序辅助。
package ooxml

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
)

const (
	// MaxZipCentralDirEntries 限制单个归档最多允许的中央目录条目数（防目录炸弹）。
	MaxZipCentralDirEntries = 10000
	// MaxInlineImageReadBytes 限制待降采样压缩的单张内嵌图片读取字节上限（8 MiB）。
	MaxInlineImageReadBytes = 8 * 1024 * 1024
	// MaxInlineImageBytes 限制单张最终写入预览 HTML 的图片字节上限（2 MiB）。
	MaxInlineImageBytes = 2 * 1024 * 1024
	// MaxTotalInlineImgBytes 限制整份静态预览 HTML 允许内嵌图片的累计 DataURI 长度上限（6 MiB）。
	MaxTotalInlineImgBytes = 6 * 1024 * 1024
	// InlineImgCompressThreshold 触发内嵌 PNG/JPEG 自动重编码压缩的体积阈值（192 KiB）。
	InlineImgCompressThreshold = 192 * 1024

	maxZipUncompressedBytes = 48 * 1024 * 1024
	maxZipEntriesRead       = 400
	inlineImgMaxSide        = 1440
	inlineImgMaxPixels      = 24 * 1000 * 1000
)

// ZipArchive 封装带解压总字节预算、条目读取上限与上下文取消校验的只读 ZIP 容器。
type ZipArchive struct {
	ctx    context.Context
	reader *zip.Reader
	byName map[string]*zip.File
	budget *zipBudget
}

type zipBudget struct {
	remainBytes int64
	remainFiles int
}

// OpenZipSafe 从内存字节打开受预算保护的只读 ZIP 归档。
func OpenZipSafe(ctx context.Context, raw []byte) (*ZipArchive, error) {
	if err := CheckCtx(ctx); err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, fmt.Errorf("文件格式损坏或不是有效的压缩文档：%v", err)
	}
	if len(zr.File) > MaxZipCentralDirEntries {
		return nil, ErrOutputTooLarge
	}
	byName := make(map[string]*zip.File, len(zr.File))
	for i, f := range zr.File {
		if i&2047 == 0 {
			if err := CheckCtx(ctx); err != nil {
				return nil, err
			}
		}
		clean := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(f.Name, "\\", "/")), "/")
		byName[clean] = f
	}
	return &ZipArchive{
		ctx:    ctx,
		reader: zr,
		byName: byName,
		budget: &zipBudget{
			remainBytes: maxZipUncompressedBytes,
			remainFiles: maxZipEntriesRead,
		},
	}, nil
}

// HasEntry 报告归档中是否存在规范化路径对应的条目。
func (z *ZipArchive) HasEntry(name string) bool {
	if z == nil {
		return false
	}
	clean := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(name, "\\", "/")), "/")
	_, ok := z.byName[clean]
	return ok
}

// EntryNames 返回归档中全部规范化后的条目名称列表。
func (z *ZipArchive) EntryNames() []string {
	if z == nil {
		return nil
	}
	out := make([]string, 0, len(z.byName))
	for k := range z.byName {
		out = append(out, k)
	}
	return out
}

// ReadEntry 在单条目上限与全归档共享解压预算内读取指定条目字节。
func (z *ZipArchive) ReadEntry(name string, perEntryLimit int64) ([]byte, error) {
	if err := CheckCtx(z.ctx); err != nil {
		return nil, err
	}
	clean := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(name, "\\", "/")), "/")
	f, ok := z.byName[clean]
	if !ok || f == nil {
		return nil, errors.New("not found")
	}
	if z.budget.remainFiles <= 0 || z.budget.remainBytes <= 0 {
		return nil, ErrOutputTooLarge
	}
	z.budget.remainFiles--
	limit := perEntryLimit
	if limit <= 0 || limit > z.budget.remainBytes {
		limit = z.budget.remainBytes
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	return z.readStreamLimited(rc, limit)
}

func (z *ZipArchive) readStreamLimited(rc io.Reader, limit int64) ([]byte, error) {
	var buf bytes.Buffer
	chunk := make([]byte, 32*1024)
	var total int64
	for {
		if err := CheckCtx(z.ctx); err != nil {
			return nil, err
		}
		n, rerr := rc.Read(chunk)
		if n > 0 {
			total += int64(n)
			if total > limit {
				return nil, ErrOutputTooLarge
			}
			buf.Write(chunk[:n])
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return nil, rerr
		}
	}
	z.budget.remainBytes -= total
	if z.budget.remainBytes < 0 {
		z.budget.remainBytes = 0
	}
	return buf.Bytes(), nil
}

// SafeHyperlink 仅放行 http / https / mailto 外部链接，过滤 javascript: / file: / data: 等危险协议。
func SafeHyperlink(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto":
		return s
	default:
		return ""
	}
}

// InlineImageDataURI 校验内嵌图片属于安全位图白名单（PNG/JPEG/GIF/WebP/BMP），
// 对超大 PNG/JPEG 自动做纯 Go 双线性降采样重编码以节省预览预算，并编码为 data: URI。
func InlineImageDataURI(entryPath string, data []byte) (string, bool) {
	if len(data) == 0 || len(data) > MaxInlineImageReadBytes {
		return "", false
	}
	mime := detectAllowedImageMIME(entryPath, data)
	if mime == "" {
		return "", false
	}
	outMime, outBytes := optimizeInlineImageBytes(mime, data)
	if len(outBytes) == 0 || len(outBytes) > MaxInlineImageBytes {
		return "", false
	}
	return "data:" + outMime + ";base64," + base64.StdEncoding.EncodeToString(outBytes), true
}

func optimizeInlineImageBytes(mime string, raw []byte) (string, []byte) {
	if mime != "image/png" && mime != "image/jpeg" {
		return mime, raw
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		// 非完整像素流或轻量单测魔数样本无法解码时回落原始字节（仍受 MaxInlineImageBytes 校验）。
		return mime, raw
	}
	if int64(cfg.Width)*int64(cfg.Height) > inlineImgMaxPixels {
		return mime, raw
	}
	needsResize := cfg.Width > inlineImgMaxSide || cfg.Height > inlineImgMaxSide
	if !needsResize && len(raw) <= InlineImgCompressThreshold {
		return mime, raw
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil || src == nil {
		return mime, raw
	}
	dst := src
	if needsResize {
		dstW, dstH := fitImageDims(cfg.Width, cfg.Height, inlineImgMaxSide)
		dst = resizeImageBilinear(src, dstW, dstH)
	}
	encMime, encoded := encodeOptimizedPreviewImage(dst)
	if len(encoded) == 0 {
		return mime, raw
	}
	if len(encoded) < len(raw) || len(raw) > MaxInlineImageBytes {
		return encMime, encoded
	}
	return mime, raw
}

func fitImageDims(w, h, maxSide int) (int, int) {
	if w <= maxSide && h <= maxSide {
		return w, h
	}
	if w >= h {
		dstH := max(1, int(math.Round(float64(h)*float64(maxSide)/float64(w))))
		return maxSide, dstH
	}
	dstW := max(1, int(math.Round(float64(w)*float64(maxSide)/float64(h))))
	return dstW, maxSide
}

func resizeImageBilinear(src image.Image, dstW, dstH int) *image.NRGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if srcW <= 0 || srcH <= 0 || dstW <= 0 || dstH <= 0 {
		return dst
	}
	xScale := float64(srcW) / float64(dstW)
	yScale := float64(srcH) / float64(dstH)
	for y := 0; y < dstH; y++ {
		sy := (float64(y)+0.5)*yScale - 0.5
		y0 := max(0, min(srcH-1, int(math.Floor(sy))))
		y1 := min(srcH-1, y0+1)
		wy := max(0.0, min(1.0, sy-float64(y0)))
		for x := 0; x < dstW; x++ {
			sx := (float64(x)+0.5)*xScale - 0.5
			x0 := max(0, min(srcW-1, int(math.Floor(sx))))
			x1 := min(srcW-1, x0+1)
			wx := max(0.0, min(1.0, sx-float64(x0)))
			c00 := color.NRGBAModel.Convert(src.At(sb.Min.X+x0, sb.Min.Y+y0)).(color.NRGBA)
			c10 := color.NRGBAModel.Convert(src.At(sb.Min.X+x1, sb.Min.Y+y0)).(color.NRGBA)
			c01 := color.NRGBAModel.Convert(src.At(sb.Min.X+x0, sb.Min.Y+y1)).(color.NRGBA)
			c11 := color.NRGBAModel.Convert(src.At(sb.Min.X+x1, sb.Min.Y+y1)).(color.NRGBA)
			dst.SetNRGBA(x, y, blendNRGBA4(c00, c10, c01, c11, wx, wy))
		}
	}
	return dst
}

func blendNRGBA4(c00, c10, c01, c11 color.NRGBA, wx, wy float64) color.NRGBA {
	w00 := (1 - wx) * (1 - wy)
	w10 := wx * (1 - wy)
	w01 := (1 - wx) * wy
	w11 := wx * wy
	mix := func(a, b, c, d uint8) uint8 {
		v := float64(a)*w00 + float64(b)*w10 + float64(c)*w01 + float64(d)*w11
		return uint8(max(0.0, min(255.0, math.Round(v))))
	}
	return color.NRGBA{
		R: mix(c00.R, c10.R, c01.R, c11.R),
		G: mix(c00.G, c10.G, c01.G, c11.G),
		B: mix(c00.B, c10.B, c01.B, c11.B),
		A: mix(c00.A, c10.A, c01.A, c11.A),
	}
}

func imageHasTransparency(img image.Image) bool {
	if op, ok := img.(interface{ Opaque() bool }); ok && op.Opaque() {
		return false
	}
	b := img.Bounds()
	stepX := max(1, b.Dx()/64)
	stepY := max(1, b.Dy()/64)
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			_, _, _, a := img.At(x, y).RGBA()
			if a < 0xFF00 {
				return true
			}
		}
	}
	return false
}

func encodeOptimizedPreviewImage(img image.Image) (string, []byte) {
	var buf bytes.Buffer
	if imageHasTransparency(img) {
		enc := png.Encoder{CompressionLevel: png.BestCompression}
		if err := enc.Encode(&buf, img); err == nil {
			return "image/png", buf.Bytes()
		}
		return "", nil
	}
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 82}); err == nil {
		return "image/jpeg", buf.Bytes()
	}
	return "", nil
}

func detectAllowedImageMIME(entryPath string, data []byte) string {
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}):
		return "image/png"
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "image/jpeg"
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return "image/gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	case len(data) >= 2 && data[0] == 'B' && data[1] == 'M':
		return "image/bmp"
	}
	// 扩展名二次兜底（仍绝不放行 SVG/HTML/XML 等可执行类型）。
	switch strings.ToLower(path.Ext(entryPath)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	default:
		return ""
	}
}

// ResolveOOXMLTarget 将 OOXML 相对或绝对目标路径规范化为 ZIP 内部条目路径。
func ResolveOOXMLTarget(baseDir, target string) string {
	t := strings.ReplaceAll(strings.TrimSpace(target), "\\", "/")
	if t == "" {
		return ""
	}
	if strings.HasPrefix(t, "/") {
		return strings.TrimPrefix(path.Clean(t), "/")
	}
	return strings.TrimPrefix(path.Clean("/"+path.Join(baseDir, t)), "/")
}

// SortNatural 按人类自然数字序就地排序条目名（确保 slide2 排在 slide10 之前）。
func SortNatural(names []string) {
	sort.Slice(names, func(i, j int) bool {
		return naturalLess(names[i], names[j])
	})
}

func naturalLess(a, b string) bool {
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		da := a[ia] >= '0' && a[ia] <= '9'
		db := b[ib] >= '0' && b[ib] <= '9'
		if da && db {
			ea, eb := scanDigitsEnd(a, ia), scanDigitsEnd(b, ib)
			na, _ := strconv.Atoi(a[ia:ea])
			nb, _ := strconv.Atoi(b[ib:eb])
			if na != nb {
				return na < nb
			}
			ia, ib = ea, eb
			continue
		}
		if a[ia] != b[ib] {
			return a[ia] < b[ib]
		}
		ia++
		ib++
	}
	return len(a) < len(b)
}

func scanDigitsEnd(s string, start int) int {
	end := start
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	return end
}
