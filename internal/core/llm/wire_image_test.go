// wire_image_test.go 覆盖图片尺寸安全拦截、本地无损压缩/超大图降采样、发模型动态预算压缩与磁盘缓存（ISS-03）。
package llm

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func makeNoisyImage(w, h int, withAlpha bool) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := uint8((x*7 + y*13 + (x^y)*3) & 0xff)
			g := uint8((x*11 + y*5 + (x*y)&0x7f) & 0xff)
			b := uint8((x*3 + y*17 + ((x + y) * 5)) & 0xff)
			a := uint8(255)
			if withAlpha && x < w/4 && y < h/4 {
				a = 128
			}
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: a})
		}
	}
	return img
}

func encodePNGWithLevel(t *testing.T, img image.Image, level png.CompressionLevel) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: level}
	if err := enc.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeFakeBombPNGHeader(w, h uint32) []byte {
	// 合法 PNG 签名 + 含正确 CRC32 的 IHDR 块声明超大分辨率（仅 33 字节即可触发 DecodeConfig）。
	raw := make([]byte, 33)
	copy(raw[0:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	binary.BigEndian.PutUint32(raw[8:12], 13)
	copy(raw[12:16], []byte("IHDR"))
	binary.BigEndian.PutUint32(raw[16:20], w)
	binary.BigEndian.PutUint32(raw[20:24], h)
	raw[24] = 8 // bit depth
	raw[25] = 6 // RGBA
	binary.BigEndian.PutUint32(raw[29:33], crc32.ChecksumIEEE(raw[12:29]))
	return raw
}

func TestIsImageDimensionsSafeRejectsPixelBombs(t *testing.T) {
	small := encodePNGWithLevel(t, makeNoisyImage(64, 48, false), png.DefaultCompression)
	if !IsImageDimensionsSafe(small) {
		t.Fatal("正常 64x48 PNG 应通过尺寸安全校验")
	}
	bomb := makeFakeBombPNGHeader(10000, 10000) // 100MP > 64MP
	if IsImageDimensionsSafe(bomb) {
		t.Fatal("10000x10000 像素炸弹 PNG 必须被安全校验拦截")
	}
	wide := makeFakeBombPNGHeader(20000, 100) // 宽超 16384
	if IsImageDimensionsSafe(wide) {
		t.Fatal("单边超过 16384 的图片必须被安全校验拦截")
	}
}

func TestOptimizeLocalImageLosslessPreservesGIFAndShrinksPNG(t *testing.T) {
	// 1. 未压缩大 PNG 经 BestCompression 无损优化应显著变小，且像素完全无损。
	rawPNG := encodePNGWithLevel(t, makeNoisyImage(320, 200, false), png.NoCompression)
	opt, mt, downsampled, err := OptimizeLocalImageLossless(rawPNG, "image/png")
	if err != nil {
		t.Fatalf("OptimizeLocalImageLossless 失败: %v", err)
	}
	if downsampled || mt != "image/png" {
		t.Fatalf("正常尺寸 PNG 不应降采样且应保持 image/png，downsampled=%v mt=%q", downsampled, mt)
	}
	if len(opt) >= len(rawPNG) {
		t.Fatalf("未压缩 PNG 应被无损压小：raw=%d opt=%d", len(rawPNG), len(opt))
	}
	if _, _, err := image.Decode(bytes.NewReader(opt)); err != nil {
		t.Fatalf("优化后的 PNG 应可正常解码: %v", err)
	}

	// 2. GIF 动图直接原样保留，绝不转静帧。
	var gifBuf bytes.Buffer
	pal := color.Palette{color.Black, color.White}
	_ = gif.EncodeAll(&gifBuf, &gif.GIF{
		Image: []*image.Paletted{image.NewPaletted(image.Rect(0, 0, 8, 8), pal)},
		Delay: []int{10},
	})
	rawGIF := gifBuf.Bytes()
	optGIF, mtGIF, dsGIF, err := OptimizeLocalImageLossless(rawGIF, "image/gif")
	if err != nil || dsGIF || mtGIF != "image/gif" || !bytes.Equal(optGIF, rawGIF) {
		t.Fatalf("GIF 应原样保留不破坏动图：err=%v ds=%v mt=%q equal=%v", err, dsGIF, mtGIF, bytes.Equal(optGIF, rawGIF))
	}
}

func TestResolveWireImageBase64BudgetCompressesMultiFrameAndCaches(t *testing.T) {
	mediaDir := MediaRoot(t.TempDir())
	// 构造 2K（2048x1152）高熵视频抽帧，模拟 9 张并行 read 抽帧同消息发送。
	bigPNG := encodePNGWithLevel(t, makeNoisyImage(2048, 1152, false), png.NoCompression)
	relPath, _, _, err := SaveMediaAsset(mediaDir, "frame_01.png", bigPNG, "image/png")
	if err != nil {
		t.Fatalf("SaveMediaAsset 失败: %v", err)
	}
	if relPath == "" {
		t.Fatal("SaveMediaAsset 应返回相对路径")
	}

	mt, b64, err := ResolveWireImageBase64Budget(Content{Type: "image", Path: relPath, MediaType: "image/png"}, mediaDir, 9)
	if err != nil {
		t.Fatalf("ResolveWireImageBase64Budget 失败: %v", err)
	}
	decoded, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatalf("输出应为合法 base64: %v", err)
	}
	if _, _, err := image.Decode(bytes.NewReader(decoded)); err != nil {
		t.Fatalf("发模型压缩结果应为合法图像: %v", err)
	}
	// 9 张均摊预算下，单张目标约 360 KiB，远低于原始未压缩数 MB PNG。
	if len(decoded) >= len(bigPNG)/3 || len(decoded) > 512*1024 {
		t.Fatalf("多图预算压缩幅度不足：orig=%d compressed=%d mt=%q", len(bigPNG), len(decoded), mt)
	}

	// 检查 <mediaDir>/wire/ 磁盘缓存落盘并可二次直接命中。
	wireDir := MediaWireDir(mediaDir)
	entries, err := os.ReadDir(wireDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("应在 media/wire/ 写入缓存文件：err=%v count=%d", err, len(entries))
	}
	mtAgain, b64Again, err := ResolveWireImageBase64Budget(Content{Type: "image", Path: relPath, MediaType: "image/png"}, mediaDir, 9)
	if err != nil || b64Again != b64 || mtAgain != mt {
		t.Fatalf("二次调用应命中 wire 缓存返回一致结果：err=%v same=%v mt=%q/%q", err, b64Again == b64, mtAgain, mt)
	}

	// 像素炸弹必须明确报错，绝不静默返回空串。
	if err := os.MkdirAll(MediaBlobsDir(mediaDir), 0o700); err != nil {
		t.Fatal(err)
	}
	bombPath := filepath.Join(MediaBlobsDir(mediaDir), "bomb.png")
	if err := os.WriteFile(bombPath, makeFakeBombPNGHeader(12000, 12000), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ResolveWireImageBase64Budget(Content{Type: "image", Path: "bomb.png", MediaType: "image/png"}, mediaDir, 1); err == nil {
		t.Fatal("超安全尺寸的像素炸弹图片应明确返回错误而非静默跳过")
	}
}

func TestWireImageMemoryLRUInvalidatesOnFileRemovalAndEvicts(t *testing.T) {
	mediaDir := MediaRoot(t.TempDir())
	rawPNG := encodePNGWithLevel(t, makeNoisyImage(64, 64, false), png.DefaultCompression)
	relPath, _, _, err := SaveMediaAsset(mediaDir, "small.png", rawPNG, "image/png")
	if err != nil {
		t.Fatalf("SaveMediaAsset 失败: %v", err)
	}
	mt1, b641, err := ResolveWireImageBase64Budget(Content{Type: "image", Path: relPath, MediaType: "image/png"}, mediaDir, 1)
	if err != nil || b641 == "" {
		t.Fatalf("首次解析失败: mt=%q len=%d err=%v", mt1, len(b641), err)
	}
	// 删除磁盘 wire 缓存后仍能命中内存 LRU 返回一致结果。
	_ = os.RemoveAll(MediaWireDir(mediaDir))
	mt2, b642, err := ResolveWireImageBase64Budget(Content{Type: "image", Path: relPath, MediaType: "image/png"}, mediaDir, 1)
	if err != nil || mt2 != mt1 || b642 != b641 {
		t.Fatalf("内存 LRU 命中结果不一致: err=%v mt=%q/%q same=%v", err, mt2, mt1, b642 == b641)
	}
	// 源文件删除后 Stat 先行拦断，不得返回过期的内存缓存。
	if err := os.Remove(filepath.Join(MediaBlobsDir(mediaDir), relPath)); err != nil {
		t.Fatal(err)
	}
	mt3, b643, err := ResolveWireImageBase64Budget(Content{Type: "image", Path: relPath, MediaType: "image/png"}, mediaDir, 1)
	if err != nil || mt3 != "" || b643 != "" {
		t.Fatalf("删除源文件后不应命中过期内存缓存: mt=%q len=%d err=%v", mt3, len(b643), err)
	}

	// 验证 LRU 条目与字节数双上限淘汰。
	cache := newWireImageLRU(2, 10)
	k1 := wireImageCacheKey{imgPath: "a"}
	k2 := wireImageCacheKey{imgPath: "b"}
	k3 := wireImageCacheKey{imgPath: "c"}
	cache.put(k1, "image/png", "1234")
	cache.put(k2, "image/png", "5678")
	if _, _, ok := cache.get(k1); !ok {
		t.Fatal("k1 应存在")
	}
	cache.put(k3, "image/png", "9012")
	if _, _, ok := cache.get(k2); ok {
		t.Fatal("最久未访问的 k2 应被 LRU 淘汰")
	}
	if _, _, ok := cache.get(k1); !ok {
		t.Fatal("刚访问的 k1 应保留")
	}
}
