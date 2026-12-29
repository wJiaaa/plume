package shell

import (
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	deskbridge "plume/internal/app/desktop/bridge"
	deskonboarding "plume/internal/app/desktop/onboarding"
)

func TestShellOnboardingReplayAndModalGuard(t *testing.T) {
	h := newHarness(t)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.tester.Frame()

	if h.app.MainWindow().IsOnboardingOpen() {
		t.Fatal("测试夹具默认构造不应阻塞主窗口")
	}

	// 经「设置 › 通用」重看引导入口改为重播 3D 新开场，关闭设置且不再弹旧玻璃开始页。
	h.app.OpenSettings("")
	h.tester.Frame()
	if h.app.settings.dialog.OpenOnboarding == nil {
		t.Fatal("settings.dialog.Host.OpenOnboarding 未装配")
	}
	replayed := false
	h.app.replayFoxIntroHook = func() bool {
		replayed = true
		return true
	}
	h.tester.Advance(400 * time.Millisecond)
	h.app.settings.dialog.OpenOnboarding()
	h.tester.Frame()
	h.drainUpdates()
	if replayed {
		t.Fatal("设置弹窗还在退场时就开播，会把弹窗截进开场画面")
	}
	h.tester.Advance(400 * time.Millisecond)
	h.tester.Frame()
	h.drainUpdates()
	if !replayed {
		t.Fatal("设置页重看引导入口应触发新 3D 开场重播")
	}
	if h.app.Settings.SettingsOpen {
		t.Fatal("重播新开场应先关闭设置弹窗")
	}
	if h.app.MainWindow().IsOnboardingOpen() {
		t.Fatal("设置页重看引导不应再弹出旧液态玻璃开始页")
	}

	// 兼容保留：直接调用旧液态玻璃开始页层仍能正确执行模态屏蔽与 Toast 暂缓。
	deskonboarding.Open(&h.app.desktop.onboarding, &h.app.onboarding, h.now())
	h.tester.Frame()

	if !h.app.MainWindow().IsOnboardingOpen() || h.app.Settings.SettingsOpen {
		t.Fatalf("直接打开旧开始页应关闭设置并激活 Onboarding: onboarding=%v settings=%v", h.app.MainWindow().IsOnboardingOpen(), h.app.Settings.SettingsOpen)
	}
	if h.app.onboarding.Phase != deskonboarding.PhaseLaunch {
		t.Fatalf("打开后应直接进入 PhaseLaunch，实际 %v", h.app.onboarding.Phase)
	}
	if !deskbridge.HasModalBackdropOpen(&h.app.App, &h.app.desktop.bridge) {
		t.Fatal("开始页打开期间 HasModalBackdropOpen 必须返回 true 以屏蔽底层快捷键")
	}
	// 开始页打开期间，后台排队的 Toast 必须暂缓展示，不得污染开始页画面。
	h.app.PushToast(ui.Toast{Title: "background-notice"})
	h.tester.Frame()
	if len(h.app.PendingToasts) != 1 {
		t.Fatalf("开始页期间 PendingToasts 应暂缓而不被立即消费，实际剩余 %d", len(h.app.PendingToasts))
	}

	// 经滑块触发全屏液态玻璃波面转场回到主工作台
	h.app.onboarding.Slide.TriggerAutoSlide(h.now())
	for range 260 {
		h.tester.Advance(25 * time.Millisecond)
		h.tester.Frame()
		if !deskonboarding.IsActive(&h.app.desktop.onboarding, &h.app.onboarding) {
			break
		}
	}
	if deskonboarding.IsActive(&h.app.desktop.onboarding, &h.app.onboarding) {
		t.Fatal("全屏液态玻璃波面转场结束后应完整关闭开始页并露出主工作台")
	}
	if !h.app.Prefs.OnboardingCompleted() {
		t.Fatal("完成开始页后应持久化 Prefs.OnboardingCompleted=true")
	}
	if deskbridge.HasModalBackdropOpen(&h.app.App, &h.app.desktop.bridge) {
		t.Fatal("关闭开始页后 HasModalBackdropOpen 应回落为 false")
	}
	h.tester.Frame()
	if len(h.app.PendingToasts) != 0 {
		t.Fatalf("进入主界面后暂缓的 PendingToasts 应正常冲出，实际剩余 %d", len(h.app.PendingToasts))
	}
}

// TestGenerateOnboardingVisualSheet 仅在设置 PLUME_WRITE_ONBOARDING_SHOTS 时输出 4 态真渲染拼图与浅/深色大图，供视觉验收核对。
func TestGenerateOnboardingVisualSheet(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("PLUME_WRITE_ONBOARDING_SHOTS"))
	if outDir == "" {
		t.Skip("仅在设置 PLUME_WRITE_ONBOARDING_SHOTS 时输出开始页视觉核验拼图")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("创建输出目录失败: %v", err)
	}

	capture := func(frames int, setup func(h *harness)) *image.RGBA {
		h := newHarness(t)
		applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
		h.tester.SetLocale("zh-Hans")
		h.tester.Frame()
		deskonboarding.Open(&h.app.desktop.onboarding, &h.app.onboarding, h.now())
		setup(h)
		for range frames {
			h.tester.Advance(45 * time.Millisecond)
			h.tester.Frame()
		}
		if frames == 0 {
			h.tester.Frame()
		}
		src := h.tester.Image()
		cp := image.NewRGBA(src.Bounds())
		draw.Draw(cp, cp.Bounds(), src, src.Bounds().Min, draw.Src)
		return cp
	}

	shots := []*image.RGBA{
		capture(22, func(h *harness) {
			// 1. 浅色静置开始页
		}),
		capture(22, func(h *harness) {
			// 2. 深色静置开始页
			h.app.Prefs.SetTheme(string(mygo.ThemeDark))
			h.tester.SetDark(true)
		}),
		capture(22, func(h *harness) {
			// 3. 深色亮蓝 ✓ 确认态
			h.app.Prefs.SetTheme(string(mygo.ThemeDark))
			h.tester.SetDark(true)
			h.app.onboarding.Slide.Phase = deskonboarding.SlideSuccess
			h.app.onboarding.Slide.PhaseStart = h.now()
			h.app.onboarding.Slide.Pos.X = 288
			h.app.onboarding.Slide.Press.X = 1
			h.app.onboarding.Slide.Collapse.X = 1
			h.app.onboarding.Slide.Dissolve.X = 1
			h.app.onboarding.Slide.Morph.X = 1
		}),
		capture(0, func(h *harness) {
			// 4. 全屏液态玻璃波面横扫中
			h.tester.Frame()
			h.app.onboarding.Phase = deskonboarding.PhaseWave
			h.app.onboarding.Wave.Start(ui.Point{X: 600, Y: 440}, h.now(), nil)
			h.tester.Advance(420 * time.Millisecond)
		}),
	}

	// 合成 2x2 总览拼图
	cellW, cellH := shots[0].Bounds().Dx()/2, shots[0].Bounds().Dy()/2
	gap := 16
	sheet := image.NewRGBA(image.Rect(0, 0, cellW*2+gap*3, cellH*2+gap*3))
	draw.Draw(sheet, sheet.Bounds(), &image.Uniform{C: color.RGBA{R: 28, G: 30, B: 36, A: 255}}, image.Point{}, draw.Src)
	for i, img := range shots {
		col, row := i%2, i/2
		ox := gap + col*(cellW+gap)
		oy := gap + row*(cellH+gap)
		for y := range cellH {
			for x := range cellW {
				sheet.Set(ox+x, oy+y, img.RGBAAt(x*2, y*2))
			}
		}
	}
	if err := writeSnapshotPNG(filepath.Join(outDir, "launch_overview.png"), sheet); err != nil {
		t.Fatalf("写出拼图失败: %v", err)
	}
	if err := writeSnapshotPNG(filepath.Join(outDir, "launch_light.png"), shots[0]); err != nil {
		t.Fatalf("写出浅色开始页大图失败: %v", err)
	}
	if err := writeSnapshotPNG(filepath.Join(outDir, "launch_dark.png"), shots[1]); err != nil {
		t.Fatalf("写出深色开始页大图失败: %v", err)
	}
}
