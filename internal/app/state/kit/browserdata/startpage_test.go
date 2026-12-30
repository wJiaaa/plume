// startpage_test.go 验证起始页默认背景归一化、Safari 丝绸波浪明度、安全资产读写以及 HTML/ICO Favicon 提取与解码。
package browserdata

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStartPageDefaultsSilkWallpaperAndAssets(t *testing.T) {
	cfg := DefaultStartPageConfig().Normalize()
	if cfg.Background.BlurEnabled() || cfg.Background.Mode != StartPageBgModeNone || cfg.Background.Preset != StartPageBgPresetMist {
		t.Fatalf("默认背景应为干净无背景纯色模式（保留 mist 预设），got=%+v", cfg.Background)
	}
	if normEmpty := (StartPageBackground{}).Normalize(); normEmpty.Mode != StartPageBgModeNone {
		t.Fatalf("空背景配置 Normalize 应回退 StartPageBgModeNone，got=%+v", normEmpty)
	}
	if normMissingCustom := (StartPageBackground{Mode: StartPageBgModeCustom}).Normalize(); normMissingCustom.Mode != StartPageBgModeNone {
		t.Fatalf("缺少自定义文件名的背景配置应回退 StartPageBgModeNone，got=%+v", normMissingCustom)
	}
	if len(cfg.Apps) != 2 || cfg.Apps[0].Name != "GitHub" || cfg.Apps[1].Name != "GitLab" {
		t.Fatalf("默认预置应用应为 GitHub 与 GitLab，got=%+v", cfg.Apps)
	}

	lightWall := BakeStartPageSilkWallpaper(StartPageBgPresetMist, false, false, StartPageBlurLevelMedium, 160, 100)
	var lumaSum int64
	for i := 0; i < len(lightWall.Pix); i += 4 {
		lumaSum += (int64(lightWall.Pix[i]) + int64(lightWall.Pix[i+1]) + int64(lightWall.Pix[i+2])) / 3
	}
	if avgLuma := lumaSum / int64(160*100); avgLuma < 200 {
		t.Fatalf("浅色 Safari 云缎波浪平均明度过低（发灰脏暗）：avgLuma=%d 期望 >= 200", avgLuma)
	}

	dir := t.TempDir()
	var pngBuf bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	img.SetNRGBA(0, 0, color.NRGBA{R: 40, G: 120, B: 220, A: 255})
	_ = png.Encode(&pngBuf, img)

	bgFile, err := SaveStartPageAssetToDir(dir, "bg", "png", pngBuf.Bytes())
	if err != nil {
		t.Fatalf("SaveStartPageAssetToDir(bg): %v", err)
	}
	gotBytes, err := ReadStartPageAssetFromDir(dir, "bg", bgFile)
	if err != nil || !bytes.Equal(gotBytes, pngBuf.Bytes()) {
		t.Fatalf("ReadStartPageAssetFromDir failed: err=%v len=%d", err, len(gotBytes))
	}
	if _, err := ReadStartPageAssetFromDir(dir, "bg", "../browser.json"); err == nil {
		t.Fatal("路径穿越必须被拒绝")
	}

	target := filepath.Join(dir, "secret.txt")
	_ = os.WriteFile(target, []byte("secret"), 0o600)
	symPath := filepath.Join(dir, "evil.png")
	_ = os.Symlink(target, symPath)
	if _, err := ReadStartPageAssetFromDir(dir, "bg", "evil.png"); err == nil {
		t.Fatal("软链资产必须被拒绝")
	}

	base, _ := url.Parse("https://example.com/docs/page")
	urls := extractIconURLsFromHTML(base, `<link rel="icon" href="/assets/f.png"><link rel="apple-touch-icon" href="https://cdn.example.com/a.png">`)
	if len(urls) != 2 || !strings.Contains(urls[0], "cdn.example.com/a.png") {
		t.Fatalf("HTML 图标优先级提取异常：%v", urls)
	}
	ico := make([]byte, 22+pngBuf.Len())
	binary.LittleEndian.PutUint16(ico[2:4], 1)
	binary.LittleEndian.PutUint16(ico[4:6], 1)
	binary.LittleEndian.PutUint32(ico[14:18], uint32(pngBuf.Len()))
	binary.LittleEndian.PutUint32(ico[18:22], 22)
	copy(ico[22:], pngBuf.Bytes())
	if decoded, ok := decodeAndNormalizeFavicon(ico); !ok || len(decoded) == 0 {
		t.Fatal("应成功解码内嵌 PNG 的 ICO 图标")
	}
}

func TestNormalizeStartPageURLLocalAndIPHosts(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{input: "localhost:3000", want: "http://localhost:3000"},
		{input: "api.localhost:3000/v1", want: "http://api.localhost:3000/v1"},
		{input: "dev.local:5173", want: "http://dev.local:5173"},
		{input: "devbox:3000", want: "http://devbox:3000"},
		{input: "0.0.0.0:8000", want: "http://127.0.0.1:8000"},
		{input: "http://[::]:8000/ui", want: "http://[::1]:8000/ui"},
		{input: "127.0.0.1:8080/health", want: "http://127.0.0.1:8080/health"},
		{input: "192.168.1.1:8080", want: "http://192.168.1.1:8080"},
		{input: "203.0.113.10:30601/", want: "http://203.0.113.10:30601/"},
		{input: "[::1]:3000", want: "http://[::1]:3000"},
		{input: "github.com", want: "https://github.com"},
		{input: "https://localhost:8443", want: "https://localhost:8443"},
		{input: "http://203.0.113.10:30601/", want: "http://203.0.113.10:30601/"},
	}
	for _, tc := range cases {
		got, err := NormalizeStartPageURL(tc.input)
		if err != nil {
			t.Fatalf("NormalizeStartPageURL(%q) unexpected error: %v", tc.input, err)
		}
		if got != tc.want {
			t.Fatalf("NormalizeStartPageURL(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
	if _, ok := ParseBareURLHost("devbox:99999"); ok {
		t.Fatal("ParseBareURLHost must reject out-of-range port")
	}
	if _, ok := ParseBareURLHost("bad_host:3000"); ok {
		t.Fatal("ParseBareURLHost must reject invalid single-label hostname chars")
	}
}

func TestPrepareStartPageAssetDownscalesOversizedBgAndIcons(t *testing.T) {
	// 1. 超出 MaxStartPageBgBytes（如 18 MiB）或超长边的壁纸原图，落盘前必须自动缩放重编码至合规体积且可正常解码落盘。
	bigBg := image.NewNRGBA(image.Rect(0, 0, 3200, 1800))
	for y := 0; y < 1800; y++ {
		for x := 0; x < 3200; x++ {
			bigBg.SetNRGBA(x, y, color.NRGBA{R: uint8(x % 256), G: uint8(y % 256), B: 180, A: 255})
		}
	}
	fakeHugeRaw := make([]byte, 19_006_037)
	outExt, outBytes, err := PrepareStartPageAssetForSave("bg", ".png", fakeHugeRaw, bigBg)
	if err != nil {
		t.Fatalf("PrepareStartPageAssetForSave(bg oversized): %v", err)
	}
	if outExt != "jpg" || len(outBytes) == 0 || len(outBytes) > MaxStartPageBgBytes {
		t.Fatalf("不透明超大壁纸应压缩为 <=10MiB 的 jpg：ext=%q size=%d", outExt, len(outBytes))
	}
	decoded, _, err := image.Decode(bytes.NewReader(outBytes))
	if err != nil {
		t.Fatalf("压缩后的壁纸必须可重新解码：%v", err)
	}
	if b := decoded.Bounds(); b.Dx() > MaxStartPageBgDimension || b.Dy() > MaxStartPageBgDimension {
		t.Fatalf("压缩后的壁纸尺寸应不超过 %dpx，实际=%dx%d", MaxStartPageBgDimension, b.Dx(), b.Dy())
	}
	dir := t.TempDir()
	savedName, err := SaveStartPageAssetToDir(dir, "bg", outExt, outBytes)
	if err != nil || savedName == "" {
		t.Fatalf("压缩后的壁纸落盘失败：name=%q err=%v", savedName, err)
	}

	// 2. 小图且不超限时原样透传，不做多余重编码。
	small := image.NewNRGBA(image.Rect(0, 0, 120, 80))
	small.SetNRGBA(10, 10, color.NRGBA{R: 20, G: 180, B: 90, A: 255})
	var smallBuf bytes.Buffer
	_ = png.Encode(&smallBuf, small)
	sameExt, sameBytes, err := PrepareStartPageAssetForSave("bg", ".png", smallBuf.Bytes(), small)
	if err != nil || sameExt != "png" || !bytes.Equal(sameBytes, smallBuf.Bytes()) {
		t.Fatalf("尺寸和体积均合规的小图应原样透传：ext=%q same=%v err=%v", sameExt, bytes.Equal(sameBytes, smallBuf.Bytes()), err)
	}

	// 3. 含透明通道的大图优先保留 PNG 透明通道。
	alphaBg := image.NewNRGBA(image.Rect(0, 0, 3000, 1000))
	alphaBg.SetNRGBA(0, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 128})
	alphaExt, alphaBytes, err := PrepareStartPageAssetForSave("bg", ".png", fakeHugeRaw, alphaBg)
	if err != nil || alphaExt != "png" || len(alphaBytes) > MaxStartPageBgBytes {
		t.Fatalf("含透明通道大图应保留 png 且满足体积上限：ext=%q size=%d err=%v", alphaExt, len(alphaBytes), err)
	}

	// 4. 大图用作快捷方式图标时自动缩放到 <=256px PNG，满足 2 MiB 上限。
	iconExt, iconBytes, err := PrepareStartPageAssetForSave("icons", ".png", fakeHugeRaw, bigBg)
	if err != nil || iconExt != "png" || len(iconBytes) > MaxStartPageIconBytes {
		t.Fatalf("超大图标应缩放为 <=2MiB png：ext=%q size=%d err=%v", iconExt, len(iconBytes), err)
	}
	iconDecoded, _, err := image.Decode(bytes.NewReader(iconBytes))
	if err != nil || iconDecoded.Bounds().Dx() > MaxStartPageIconDimension || iconDecoded.Bounds().Dy() > MaxStartPageIconDimension {
		t.Fatalf("缩放后图标尺寸应 <=%dpx，err=%v bounds=%v", MaxStartPageIconDimension, err, iconDecoded.Bounds())
	}

	// 5. ReadStartPageUploadFile：拒绝软链与超 50 MiB 文件（返回 ErrStartPageAssetTooLarge），允许合法常规文件。
	validFile := filepath.Join(dir, "valid.png")
	if err := os.WriteFile(validFile, smallBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadStartPageUploadFile(validFile); err != nil || !bytes.Equal(got, smallBuf.Bytes()) {
		t.Fatalf("ReadStartPageUploadFile 应读取合法图片：err=%v len=%d", err, len(got))
	}
	symFile := filepath.Join(dir, "link.png")
	if err := os.Symlink(validFile, symFile); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadStartPageUploadFile(symFile); err == nil {
		t.Fatal("ReadStartPageUploadFile 必须拒绝软链")
	}
	hugeFile := filepath.Join(dir, "huge.png")
	f, err := os.Create(hugeFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxStartPageUploadBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := ReadStartPageUploadFile(hugeFile); !errors.Is(err, ErrStartPageAssetTooLarge) {
		t.Fatalf("超 50 MiB 上传文件应返回 ErrStartPageAssetTooLarge，实际=%v", err)
	}
}
