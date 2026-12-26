// lightbox_test.go 验证图片灯箱自然尺寸与退场放行、合批通知主图刷新、剪贴板失败降级另存、安全路径导出与右上角工具条渲染。
package overlays

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	deskmedia "plume/internal/app/desktop/media"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
)

func assertReactiveClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if st := tt.StaticEffects(); len(st) > 0 {
		t.Fatalf("static effects: %v", st)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func encodeSolidPNGBase64(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 50, G: 130, B: 230, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestComputeLightboxDisplaySizeNaturalAndClamp(t *testing.T) {
	// 1. Retina 2x 局部小截图（物理 654x494 -> 逻辑 327x247）：1:1 清晰居中不拉伸。
	w, h, fit := ComputeLightboxDisplaySize(654, 494, false, 2.0, 1160, 660)
	if math.Abs(float64(w-327)) > 0.5 || math.Abs(float64(h-247)) > 0.5 || math.Abs(float64(fit-1.0)) > 0.001 {
		t.Fatalf("2x 小截图应 1:1 呈现 327x247 (100%%)，got=%.1fx%.1f fit=%.3f", w, h, fit)
	}

	// 2. 1x 普通屏小截图（327x247）：同样严禁放大。
	w, h, fit = ComputeLightboxDisplaySize(327, 247, false, 1.0, 1160, 660)
	if math.Abs(float64(w-327)) > 0.5 || math.Abs(float64(h-247)) > 0.5 || math.Abs(float64(fit-1.0)) > 0.001 {
		t.Fatalf("1x 小截图应 1:1 呈现 327x247 (100%%)，got=%.1fx%.1f fit=%.3f", w, h, fit)
	}

	// 3. 2K 抽帧（2588x1470 @ 2x -> 逻辑 1294x735）在 1160x660 视口内应等比缩小并报告真实比例 (~90%)。
	w, h, fit = ComputeLightboxDisplaySize(2588, 1470, false, 2.0, 1160, 660)
	if w > 1160.5 || h > 660.5 || fit >= 0.99 || fit <= 0.80 {
		t.Fatalf("2K 大图应等比缩进视口并反映真实比例，got=%.1fx%.1f fit=%.3f", w, h, fit)
	}

	// 4. 极小图标（24x24 @ 2x -> 12x12）保底放大至长边 64px 便于辨认。
	w, h, fit = ComputeLightboxDisplaySize(24, 24, false, 2.0, 1160, 660)
	if math.Abs(float64(w-64)) > 0.5 || math.Abs(float64(h-64)) > 0.5 || fit < 5.0 {
		t.Fatalf("极小图标应保底到 64x64，got=%.1fx%.1f fit=%.3f", w, h, fit)
	}

	// 5. SVG 矢量按逻辑尺寸计算，不除以 DPR。
	w, h, fit = ComputeLightboxDisplaySize(400, 300, true, 2.0, 1160, 660)
	if math.Abs(float64(w-400)) > 0.5 || math.Abs(float64(h-300)) > 0.5 || math.Abs(float64(fit-1.0)) > 0.001 {
		t.Fatalf("SVG 应按逻辑尺寸 400x300 渲染，got=%.1fx%.1f fit=%.3f", w, h, fit)
	}
}

func TestLightboxNaturalSizeAndSmoothCloseReleasesInputImmediately(t *testing.T) {
	a := &state.App{CurrentID: "s1"}
	h := &Host{}
	underlyingClicks := 0

	tester := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Start), s.Justify(s.Start)).Children(func() {
			btn := ui.ButtonBase().Key("bg-action").Style(s.Width(120), s.Height(36)).Label("底层按钮")
			btn.Children(func() { ui.Text("底层按钮") })
			btn.OnClick(func() { underlyingClicks++ })
		})
		newView(a, h).buildImageLightbox()
	}, 1200, 800)
	tester.SetLocale("zh-Hans")

	// 打开一张 327x247 小图，验证真像素渲染尺寸绝不暴拉到 800px 窗口高度，且左下显示 100%。
	a.OpenImageLightbox([]state.LightboxImage{{Title: "small.png", Data: encodeSolidPNGBase64(t, 327, 247)}}, 0)
	a.Signals.Notify(kit.DomainOverlays)
	tester.Frame()
	tester.Advance(250 * time.Millisecond)
	tester.Frame()

	frame := tester.Image()
	minX, minY, maxX, maxY := frame.Bounds().Max.X, frame.Bounds().Max.Y, -1, -1
	for y := frame.Bounds().Min.Y; y < frame.Bounds().Max.Y; y++ {
		for x := frame.Bounds().Min.X; x < frame.Bounds().Max.X; x++ {
			c := frame.RGBAAt(x, y)
			// 检测蓝色图块 (50,130,230) 实际绘制区域（容忍圆角抗锯齿误差）
			if c.B > 180 && c.R < 90 && c.G > 90 && c.G < 170 {
				minX, minY = min(minX, x), min(minY, y)
				maxX, maxY = max(maxX, x), max(maxY, y)
			}
		}
	}
	if maxX < minX || maxY < minY {
		t.Fatal("打开看图器后画面中未绘制出目标蓝色小图")
	}
	drawnW, drawnH := maxX-minX+1, maxY-minY+1
	if drawnW < 300 || drawnW > 340 || drawnH < 220 || drawnH > 260 {
		t.Fatalf("327x247 小图在 1200x800 窗口内必须 1:1 自然居中呈现、严禁暴拉：drawn=%dx%d", drawnW, drawnH)
	}
	if !tester.HasText("100%") {
		t.Fatalf("小图 1:1 自然呈现时左下角应显示 100%%，texts=%q", tester.Texts())
	}

	// 关闭灯箱进入平滑退场动画期（未推进完动画）：底层按钮必须立即恢复可点击，无残留 Modal 阻断！
	a.CloseImageLightbox()
	tester.Frame()
	tester.Advance(30 * time.Millisecond)
	tester.Frame()
	if err := tester.Click("底层按钮"); err != nil {
		r, ok := tester.Find("底层按钮")
		t.Fatalf("退场动画期间底层按钮必须可立即点击（不得残留 Modal 阻断）: %v | find=(%+v,%v) access=%+v", err, r, ok, tester.AccessAll())
	}
	tester.Frame()
	if underlyingClicks != 1 {
		t.Fatalf("退场动画期间点击底层按钮应立即生效，got clicks=%d", underlyingClicks)
	}

	// 推进完退场动画后，灯箱节点应彻底卸载。
	tester.Advance(300 * time.Millisecond)
	tester.Frame()
	if tester.HasText("100%") {
		t.Fatalf("退场动画结束后灯箱控制条应彻底卸载，texts=%q", tester.Texts())
	}
}

func TestLightboxKeepsBatchedDomainAndBitmapVersions(t *testing.T) {
	a := &state.App{Prefs: state.NewPrefsStore(state.DefaultPreferences()), DataDir: t.TempDir()}
	a.Prefs.SetReduceMotion("on")
	a.Composer.MediaBitmaps.Init()
	a.Composer.MediaBitmaps.Loading["ready.png"] = true
	// 缩略图先可用，主图稍后完成，沿生产完成入口写入缓存。
	raw, err := base64.StdEncoding.DecodeString(encodeSolidPNGBase64(t, 327, 247))
	if err != nil {
		t.Fatal(err)
	}
	bmp, err := ui.DecodeBitmap(raw)
	if err != nil {
		t.Fatal(err)
	}
	a.Composer.MediaBitmaps.Put(deskmedia.MediaThumbPath(deskmedia.MediaDir(a), "ready.png", 800), bmp, 8)
	var c *ui.Context
	tester := ui.NewTester(func() {
		c = ui.Current()
		a.BindWindowMotion(c)
		newView(a, nil).buildImageLightbox()
	}, 1000, 700)
	t.Cleanup(tester.Close)
	a.OpenImageLightbox([]state.LightboxImage{{Path: "ready.png", Title: "Loading image"}}, 0)
	a.Signals.Notify(kit.DomainOverlays, kit.DomainOverlays)
	tester.Frame()
	// 使用明确缓存中的另一张主图，蓝色色块由 327×247 变成 180×120。
	raw, err = base64.StdEncoding.DecodeString(encodeSolidPNGBase64(t, 180, 120))
	if err != nil {
		t.Fatal(err)
	}
	full, err := ui.DecodeBitmap(raw)
	if err != nil {
		t.Fatal(err)
	}
	c.Post(func() {
		deskmedia.FinishMediaBitmapLoad(a, "ready.png", full, nil)
		a.Signals.Notify(kit.DomainOverlays, kit.DomainOverlays)
	})
	tester.Frame()
	frame := tester.Image()
	minX, maxX := frame.Bounds().Max.X, -1
	for y := frame.Bounds().Min.Y; y < frame.Bounds().Max.Y; y++ {
		for x := frame.Bounds().Min.X; x < frame.Bounds().Max.X; x++ {
			pixel := frame.RGBAAt(x, y)
			if pixel.B > 180 && pixel.R < 90 && pixel.G > 90 && pixel.G < 170 {
				minX, maxX = min(minX, x), max(maxX, x)
			}
		}
	}
	if width := maxX - minX + 1; width < 170 || width > 190 {
		t.Fatalf("原图完成与浮层通知合批后应展示 180px 原图，实际蓝色色块宽=%d", width)
	}
	assertReactiveClean(t, tester)
}

func TestLightboxClipboardFailureFallsBackToSaveAs(t *testing.T) {
	dir := t.TempDir()
	updates := make(chan func(), 64)
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dir, Dispatch: func(fn func()) { updates <- fn }})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{RT: rt, DataDir: dir}
	a.Prefs.SetReduceMotion("on")

	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := buf.Bytes()

	att, err := deskmedia.SaveImageAttachment(a, "shot.png", pngBytes, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	saveDst := filepath.Join(t.TempDir(), "saved-shot.png")
	a.Host.WriteClipboardImage = func([]byte) error {
		return errors.New("clipboard unavailable")
	}
	a.Host.SaveFileDialog = func(mygo.SaveDialogOptions) (string, error) {
		return saveDst, nil
	}
	a.OpenImageLightbox([]state.LightboxImage{{Title: "shot.png", Path: att.MediaPath}}, 0)

	tester := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			newView(a, nil).buildImageLightbox()
		})
	}, 900, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	assertReactiveClean(t, tester)

	if err := tester.Click("复制图片"); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for {
		raw, err := os.ReadFile(saveDst)
		if err == nil && len(raw) == len(pngBytes) {
			assertReactiveClean(t, tester)
			return
		}
		select {
		case fn := <-updates:
			fn()
			tester.Frame()
		case <-deadline:
			t.Fatal("剪贴板失败后自动降级另存超时")
		}
	}
}

func TestLightboxLoadsAndExportsAbsoluteLocalImageAndInlineDataImage(t *testing.T) {
	workDir := t.TempDir()
	extDir := t.TempDir()
	a := &state.App{DataDir: t.TempDir()}
	a.Prefs.SetReduceMotion("on")

	img := image.NewRGBA(image.Rect(0, 0, 20, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 20; x++ {
			img.Set(x, y, color.RGBA{R: 200, G: 80, B: 50, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := buf.Bytes()
	extPath := filepath.Join(extDir, "outside.png")
	if err := os.WriteFile(extPath, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	v := newView(a, nil)
	// 1. 文档/正文允许的本机绝对路径图片，在灯箱加载与导出复验中均应成功。
	if src, loading := v.markdownImageSourceState(workDir, extPath); src == nil || loading {
		t.Fatalf("工作区外安全本机绝对路径图片应在灯箱成功加载：src=%v loading=%v", src, loading)
	}
	gotRaw, err := v.readLightboxImageBytes(state.LightboxImage{Title: "outside.png", Path: extPath, Root: workDir})
	if err != nil || !bytes.Equal(gotRaw, pngBytes) {
		t.Fatalf("安全绝对路径图片导出读取失败：err=%v len=%d", err, len(gotRaw))
	}

	// 2. 导出复验仍必须拦截系统设备路径与敏感凭据路径。
	secretDir := filepath.Join(extDir, ".ssh")
	if err := os.MkdirAll(secretDir, 0o700); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(secretDir, "id_rsa")
	if err := os.WriteFile(secretFile, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, blocked := range []string{"/dev/null", secretFile} {
		if src, _ := v.markdownImageSourceState(workDir, blocked); src != nil {
			t.Fatalf("危险路径 %q 不应在灯箱加载", blocked)
		}
		if _, err := v.readLightboxImageBytes(state.LightboxImage{Title: "bad", Path: blocked, Root: workDir}); err == nil {
			t.Fatalf("危险路径 %q 导出复验必须返回错误", blocked)
		}
	}

	// 3. 仅有内联 Data（Path 为空）的工具结果 PNG 与 SVG 图片在灯箱加载与导出均应正常。
	b64PNG := base64.StdEncoding.EncodeToString(pngBytes)
	if src, loading := v.inlineImageSourceState(b64PNG); src == nil || loading {
		t.Fatalf("纯 Data PNG 应在灯箱同步解码成功：src=%v loading=%v", src, loading)
	}
	rawInline, err := v.readLightboxImageBytes(state.LightboxImage{Title: "inline.png", Data: b64PNG})
	if err != nil || !bytes.Equal(rawInline, pngBytes) {
		t.Fatalf("纯 Data PNG 导出读取失败：err=%v len=%d", err, len(rawInline))
	}
	svgBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><rect width="16" height="16"/></svg>`)
	b64SVG := base64.StdEncoding.EncodeToString(svgBytes)
	if src, loading := v.inlineImageSourceState(b64SVG); src == nil || loading {
		t.Fatalf("纯 Data SVG 应在灯箱成功解析：src=%v loading=%v", src, loading)
	}
}

func TestLightboxHidesImageTitleAndKeepsTopRightToolbar(t *testing.T) {
	dir := t.TempDir()
	a := &state.App{DataDir: dir}
	a.Prefs.SetReduceMotion("on")

	srcImg := image.NewRGBA(image.Rect(0, 0, 640, 400))
	for y := 0; y < 400; y++ {
		for x := 0; x < 640; x++ {
			srcImg.Set(x, y, color.RGBA{R: 30, G: 225, B: 60, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, srcImg); err != nil {
		t.Fatal(err)
	}
	att, err := deskmedia.SaveImageAttachment(a, "hero.png", buf.Bytes(), "image/png")
	if err != nil {
		t.Fatal(err)
	}

	tester := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(255, 255, 255))).Children(func() {
			newView(a, nil).buildImageLightbox()
		})
	}, 1000, 700)
	tester.SetLocale("zh-Hans")

	const title = "剪贴板图片.png"
	a.OpenImageLightbox([]state.LightboxImage{{Title: title, Path: att.MediaPath}}, 0)
	tester.Frame()

	if slices.Contains(tester.Texts(), title) {
		t.Fatalf("图片放大灯箱不应渲染文件名文本节点 %q，当前文本=%q", title, tester.Texts())
	}
	// 真渲染像素校验：左上角（原顶栏文件名区域 X∈[0,400), Y∈[0,60)）应仅有均匀暗幕，不得出现亮色文字像素。
	rendered := tester.Image()
	bgPx := rendered.RGBAAt(2, 2)
	brightCount := 0
	for y := 0; y < 60; y++ {
		for x := 0; x < 400; x++ {
			px := rendered.RGBAAt(x, y)
			if int(px.R) > int(bgPx.R)+20 || int(px.G) > int(bgPx.G)+20 || int(px.B) > int(bgPx.B)+20 {
				brightCount++
			}
		}
	}
	if brightCount != 0 {
		t.Fatalf("灯箱左上角应无文件名文字渲染，但检测到 %d 个亮像素（背景色=%+v）", brightCount, bgPx)
	}
	closeRect, ok := tester.Find("关闭图片预览")
	if !ok {
		t.Fatal("图片放大灯箱右上角关闭按钮未渲染")
	}
	if closeRect.X <= 800 || closeRect.Y >= 80 {
		t.Fatalf("右上角工具条位置异常，关闭按钮矩形=%+v", closeRect)
	}
	if err := tester.Click("关闭图片预览"); err != nil {
		t.Fatalf("点击关闭按钮失败: %v", err)
	}
	tester.Frame()
	if a.MainWindow().Lightbox.Active != nil {
		t.Fatal("点击关闭按钮后应关闭灯箱")
	}
}

func TestLightboxShareImageUsesNativeShareAndHandlesFailure(t *testing.T) {
	dir := t.TempDir()
	a := &state.App{DataDir: dir}
	imgPath := filepath.Join(dir, "shot.png")
	raw, err := base64.StdEncoding.DecodeString(encodeSolidPNGBase64(t, 16, 16))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	prevShare := shareLightboxFn
	t.Cleanup(func() { shareLightboxFn = prevShare })

	var gotOpts mygo.ShareOptions
	shareLightboxFn = func(opts mygo.ShareOptions) error {
		gotOpts = opts
		return nil
	}

	tester := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			newView(a, nil).buildImageLightbox()
		})
	}, 900, 600)
	defer tester.Close()
	tester.SetLocale("zh-Hans")

	a.OpenImageLightbox([]state.LightboxImage{{Title: "shot.png", Path: imgPath}}, 0)
	tester.Frame()

	if canNativeSharePlatform() {
		if err := tester.Click("分享图片"); err != nil {
			t.Fatalf("点击灯箱分享按钮失败：%v", err)
		}
		tester.Frame()
		if len(gotOpts.Files) != 1 || gotOpts.Files[0] != imgPath || gotOpts.Title != "shot.png" {
			t.Fatalf("系统分享参数异常：%+v", gotOpts)
		}
		if gotOpts.Width <= 0 || gotOpts.Height <= 0 {
			t.Fatalf("系统分享应传入锚点按钮矩形：%+v", gotOpts)
		}
	}

	// 验证内联 base64 图片也能落盘到临时文件并正确调用 shareLightboxFn，失败时弹出错误 Toast。
	shareLightboxFn = func(opts mygo.ShareOptions) error {
		gotOpts = opts
		return errors.New("picker unavailable")
	}
	a.OpenImageLightbox([]state.LightboxImage{{Title: "inline", Data: encodeSolidPNGBase64(t, 8, 8)}}, 0)
	tester.Frame()
	if canNativeSharePlatform() {
		if err := tester.Click("分享图片"); err != nil {
			t.Fatalf("再次点击灯箱分享按钮失败：%v", err)
		}
		tester.Frame()
		if len(gotOpts.Files) != 1 {
			t.Fatalf("内联图分享应生成临时文件路径：%+v", gotOpts)
		}
		if _, err := os.Stat(gotOpts.Files[0]); err != nil {
			t.Fatalf("内联图分享生成的临时文件不存在：%v", err)
		}
		_ = os.Remove(gotOpts.Files[0])
		if len(a.PendingToasts) == 0 || a.PendingToasts[len(a.PendingToasts)-1].Type != "error" {
			t.Fatalf("分享失败应弹出 error Toast，got=%+v", a.PendingToasts)
		}
	}
}

func TestLightboxRefreshesOnAsyncLocalMarkdownImageDecode(t *testing.T) {
	workDir := t.TempDir()
	imgPath := filepath.Join(workDir, "async-local.png")
	raw, err := base64.StdEncoding.DecodeString(encodeSolidPNGBase64(t, 200, 140))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	updates := make(chan func(), 16)
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir(), Dispatch: func(fn func()) { updates <- fn }})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	a := &state.App{RT: rt, DataDir: t.TempDir(), Prefs: state.NewPrefsStore(state.DefaultPreferences())}
	a.Prefs.SetReduceMotion("on")

	tester := ui.NewTester(func() {
		a.BindWindowMotion(ui.Current())
		newView(a, nil).buildImageLightbox()
	}, 900, 640)
	t.Cleanup(tester.Close)
	tester.SetLocale("zh-Hans")

	a.OpenImageLightbox([]state.LightboxImage{{Title: "async-local.png", Path: imgPath, Root: workDir}}, 0)
	tester.Frame()

	deadline := time.After(3 * time.Second)
	decoded := false
	for !decoded {
		select {
		case fn := <-updates:
			fn()
			tester.Frame()
			frame := tester.Image()
			minX, maxX := frame.Bounds().Max.X, -1
			for y := frame.Bounds().Min.Y; y < frame.Bounds().Max.Y; y++ {
				for x := frame.Bounds().Min.X; x < frame.Bounds().Max.X; x++ {
					px := frame.RGBAAt(x, y)
					if px.B > 180 && px.R < 90 && px.G > 90 && px.G < 170 {
						minX, maxX = min(minX, x), max(maxX, x)
					}
				}
			}
			if w := maxX - minX + 1; w >= 190 && w <= 210 {
				decoded = true
			}
		case <-deadline:
			t.Fatal("本地 Markdown 图片异步解码完成后灯箱未通过 MarkdownImages.EnsureVersion 刷新绘制")
		}
	}
	assertReactiveClean(t, tester)
}
