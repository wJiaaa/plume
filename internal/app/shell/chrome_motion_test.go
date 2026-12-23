// chrome_motion_test.go 验证主窗口顶行与侧栏在动画逐帧过程中的单调性、连续性、无重影与无跳变。
package shell

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	panelframe "plume/internal/app/panel/frame"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func pumpHarnessUpdates(h *harness) {
	for {
		select {
		case fn := <-h.updates:
			fn()
		default:
			return
		}
	}
}

func saveMotionStrip(t *testing.T, name string, frames []image.Image) {
	t.Helper()
	if os.Getenv("PLUME_CHROME3_SHOTS") != "1" || len(frames) == 0 {
		return
	}
	dir := filepath.Join("..", "..", "..", "notes", "agy", "shots", "chrome-3")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const gap = 6
	maxW, totalH := 0, 0
	for i, img := range frames {
		b := img.Bounds()
		if b.Dx() > maxW {
			maxW = b.Dx()
		}
		totalH += b.Dy()
		if i > 0 {
			totalH += gap
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, maxW, totalH))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.RGBA{226, 232, 240, 255}}, image.Point{}, draw.Src)
	y := 0
	for _, img := range frames {
		b := img.Bounds()
		draw.Draw(dst, image.Rect(0, y, b.Dx(), y+b.Dy()), img, b.Min, draw.Src)
		y += b.Dy() + gap
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(f, dst); err != nil {
		t.Fatal(err)
	}
}

func cropTopStrip(img image.Image, h int) image.Image {
	b := img.Bounds()
	rect := image.Rect(b.Min.X, b.Min.Y, b.Max.X, min(b.Max.Y, b.Min.Y+h))
	out := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	draw.Draw(out, out.Bounds(), img, rect.Min, draw.Src)
	return out
}

func findBtnUnclippedX(tt *ui.Tester, name string) (float32, bool) {
	info, ok := tt.AccessByRole(ui.RoleButton, name)
	if !ok {
		return 0, false
	}
	return info.UnclippedBounds.X, true
}

func assertMonotonicSeries(t *testing.T, label string, xs []float32, eps float32) {
	t.Helper()
	if len(xs) < 2 {
		return
	}
	net := xs[len(xs)-1] - xs[0]
	if math.Abs(float64(net)) < 1 {
		return
	}
	dir := float32(1)
	if net < 0 {
		dir = -1
	}
	for i := 1; i < len(xs); i++ {
		delta := xs[i] - xs[i-1]
		if delta*dir < -eps {
			t.Errorf("%s 第 %d 帧方向反转: prev=%.3f cur=%.3f delta=%.3f net=%.3f", label, i, xs[i-1], xs[i], delta, net)
		}
	}
}

func TestSidebarToggleTitleAndTabMonotonic(t *testing.T) {
	m := locales.In("zh-Hans")
	h := newHarness(t)
	h.app.platformOS = "darwin"
	h.app.Prefs.ReduceMotion = "off"
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(mainChromeProfiles[0].bar)
	h.tester.Resize(1240, 760)
	now := time.Now().UnixMilli()
	s1 := seedTestSession(t, h, "整理季度报告的数据口径", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "帮我对齐三张表"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "已经对齐。"}}, Timestamp: now - 1000},
	})
	h.app.sessions.OpenSession(s1.ID)
	h.notifyAll()
	h.applyUntil("会话加载", func() bool { v := h.app.Views[s1.ID]; return v != nil && !v.Loading })
	h.app.SidebarOpen = true
	h.setPanelOpen(false)
	h.settle()

	collect := func(dirLabel string, readX func() (float32, bool), capture bool) []float32 {
		btn, ok := h.tester.AccessByRole(ui.RoleButton, m.ToolbarCollapseSidebar(kit.ShortcutLabel("B")))
		if !ok {
			btn, ok = h.tester.AccessByRole(ui.RoleButton, m.ToolbarExpandSidebar(kit.ShortcutLabel("B")))
		}
		if !ok {
			t.Fatalf("%s: 找不到侧栏开关按钮", dirLabel)
		}
		var xs []float32
		var shots []image.Image
		record := func(i int) {
			if x, ok := readX(); ok {
				xs = append(xs, x)
			}
			if capture && (i == 0 || i == 2 || i == 5 || i == 9 || i == 14 || i == 22) {
				shots = append(shots, cropTopStrip(h.tester.Image(), 56))
			}
		}
		record(0)
		h.tester.ClickAt(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
		pumpHarnessUpdates(h)
		record(1)
		for i := 2; i <= 35; i++ {
			pumpHarnessUpdates(h)
			h.tester.Frame()
			record(i)
		}
		pumpHarnessUpdates(h)
		h.settle()
		record(36)
		if capture {
			saveMotionStrip(t, "1.1-sidebar-title-"+dirLabel+".png", shots)
		}
		return xs
	}

	readTitle := func() (float32, bool) {
		r, ok := findTopRowText(h, "整理季度报告的数据口径")
		return r.X, ok
	}
	assertMonotonicSeries(t, "对话页-收起侧栏-标题", collect("collapse", readTitle, true), 0.05)
	assertMonotonicSeries(t, "对话页-展开侧栏-标题", collect("expand", readTitle, true), 0.05)

	h.setPanelOpen(true)
	panelframe.SetPanelMaximized(&h.app.panels.frame, true)
	h.app.Signals.Notify(kit.DomainPanel, kit.DomainLayout)
	h.settle()
	readTabPlus := func() (float32, bool) {
		return findBtnUnclippedX(h.tester, m.PanelAddLabel())
	}
	assertMonotonicSeries(t, "面板最大化-收起侧栏-加号", collect("max-collapse", readTabPlus, false), 0.05)
	assertMonotonicSeries(t, "面板最大化-展开侧栏-加号", collect("max-expand", readTabPlus, false), 0.05)
}

func assertMaxStepRatio(t *testing.T, label string, xs []float32, maxRatio float32, minSpan float32) {
	t.Helper()
	if len(xs) < 2 {
		return
	}
	lo, hi := xs[0], xs[0]
	for _, x := range xs[1:] {
		lo, hi = min(lo, x), max(hi, x)
	}
	span := hi - lo
	if span < minSpan {
		return
	}
	for i := 1; i < len(xs); i++ {
		step := float32(math.Abs(float64(xs[i] - xs[i-1])))
		if step > span*maxRatio+0.5 {
			t.Errorf("%s 第 %d 帧跳变过大: prev=%.2f cur=%.2f step=%.2f span=%.2f (%.0f%%)", label, i, xs[i-1], xs[i], step, span, step/span*100)
		}
	}
}

func findUpdatePillBounds(tt *ui.Tester) (ui.Rect, bool) {
	for _, in := range tt.AccessAll() {
		if in.Role != ui.RoleButton || in.Bounds.Y >= kit.MainToolbarHeight-0.5 || in.Bounds.W <= 0.5 {
			continue
		}
		n := in.Name
		if len(n) > 0 && (hasPrefixAny(n, "更新 v", "下载中", "已暂停") || n == "重启后更新" || n == "更新失败") {
			return in.UnclippedBounds, true
		}
	}
	return ui.Rect{}, false
}

func hasPrefixAny(s string, prefixes ...string) bool {
	for _, p := range prefixes {
		if len(s) >= len(p) && s[:len(p)] == p {
			return true
		}
	}
	return false
}

func TestUpdatePillTransitionAndFixedDownloadingWidth(t *testing.T) {
	m := locales.In("zh-Hans")
	h := newHarness(t)
	h.app.platformOS = "darwin"
	h.app.Prefs.ReduceMotion = "off"
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(mainChromeProfiles[0].bar)
	h.tester.Resize(1240, 760)
	now := time.Now().UnixMilli()
	s1 := seedTestSession(t, h, "更新按钮过渡验证", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "检查更新按钮"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "好的。"}}, Timestamp: now - 1000},
	})
	h.app.sessions.OpenSession(s1.ID)
	h.notifyAll()
	h.applyUntil("会话加载", func() bool { v := h.app.Views[s1.ID]; return v != nil && !v.Loading })
	h.app.SidebarOpen = true
	h.setPanelOpen(false)
	h.app.HostRuntime.Upd = state.UpdateState{}
	h.app.Signals.Notify(kit.DomainOverlays)
	h.settle()

	stepUpd := func(label string, u state.UpdateState, capture bool) (envXs, pillXs []float32) {
		var shots []image.Image
		rec := func(i int) {
			if r, ok := h.tester.AccessByRole(ui.RoleButton, m.EnvToggleLabel()); ok {
				envXs = append(envXs, r.UnclippedBounds.X)
			}
			if r, ok := findUpdatePillBounds(h.tester); ok {
				pillXs = append(pillXs, r.X)
			}
			if capture && (i == 0 || i == 2 || i == 5 || i == 8 || i == 12 || i == 20) {
				shots = append(shots, cropTopStrip(h.tester.Image(), 56))
			}
		}
		rec(0)
		h.app.HostRuntime.Upd = u
		h.app.Signals.Notify(kit.DomainOverlays)
		pumpHarnessUpdates(h)
		h.tester.Frame()
		rec(1)
		for i := 2; i <= 25; i++ {
			pumpHarnessUpdates(h)
			h.tester.Frame()
			rec(i)
		}
		pumpHarnessUpdates(h)
		h.settle()
		rec(26)
		if capture {
			saveMotionStrip(t, "1.2-pill-"+label+".png", shots)
		}
		return envXs, pillXs
	}

	avail := state.UpdateState{Status: state.UpdateAvailable, Version: "0.3.15", FullSize: 30 << 20}
	envAppear, pillAppear := stepUpd("appear", avail, true)
	assertMaxStepRatio(t, "更新出现-环境", envAppear, 0.24, 10)
	assertMaxStepRatio(t, "更新出现-胶囊", pillAppear, 0.24, 10)

	dl := avail
	dl.Status, dl.Total, dl.Downloaded = state.UpdateDownloading, 100<<20, 1<<20
	envDL, pillDL := stepUpd("to-downloading", dl, true)
	assertMaxStepRatio(t, "变下载中-环境", envDL, 0.24, 4)
	assertMaxStepRatio(t, "变下载中-胶囊", pillDL, 0.24, 4)

	baseRect, ok := findUpdatePillBounds(h.tester)
	if !ok {
		t.Fatal("下载中找不到更新胶囊")
	}
	for pct := 1; pct <= 100; pct += 7 {
		d := dl
		d.Downloaded = int64(pct) << 20
		h.app.HostRuntime.Upd = d
		h.app.Signals.Notify(kit.DomainOverlays)
		pumpHarnessUpdates(h)
		h.tester.Frame()
		r, ok := findUpdatePillBounds(h.tester)
		if !ok {
			t.Fatalf("进度 %d%% 找不到更新胶囊", pct)
		}
		if math.Abs(float64(r.X-baseRect.X)) > 0.5 || math.Abs(float64((r.X+r.W)-(baseRect.X+baseRect.W))) > 0.5 {
			t.Fatalf("进度 %d%% 胶囊左右边发生移动: base=[%.2f,%.2f] got=[%.2f,%.2f]", pct, baseRect.X, baseRect.X+baseRect.W, r.X, r.X+r.W)
		}
	}
	d100 := dl
	d100.Downloaded = 100 << 20
	h.app.HostRuntime.Upd = d100
	h.app.Signals.Notify(kit.DomainOverlays)
	pumpHarnessUpdates(h)
	h.tester.Frame()
	if r, ok := findUpdatePillBounds(h.tester); !ok || math.Abs(float64(r.X-baseRect.X)) > 0.5 || math.Abs(float64(r.W-baseRect.W)) > 0.5 {
		t.Fatalf("进度 100%% 胶囊左右边发生移动: base=%+v got=%+v", baseRect, r)
	}

	rd := avail
	rd.Status = state.UpdateReady
	envReady, pillReady := stepUpd("to-ready", rd, true)
	assertMaxStepRatio(t, "变重启-环境", envReady, 0.24, 4)
	assertMaxStepRatio(t, "变重启-胶囊", pillReady, 0.24, 4)

	envDisappear, pillDisappear := stepUpd("disappear", state.UpdateState{}, true)
	assertMaxStepRatio(t, "更新消失-环境", envDisappear, 0.24, 10)
	assertMaxStepRatio(t, "更新消失-胶囊", pillDisappear, 0.24, 10)

	// 从「重启后更新」消失时，淡出收缩期间胶囊文案必须保持「重启后更新」，不得闪回默认「更新 v」。
	h.app.HostRuntime.Upd = rd
	h.app.Signals.Notify(kit.DomainOverlays)
	h.settle()
	h.app.HostRuntime.Upd = state.UpdateState{}
	h.app.Signals.Notify(kit.DomainOverlays)
	for i := 1; i <= 15; i++ {
		pumpHarnessUpdates(h)
		h.tester.Frame()
		for _, in := range h.tester.AccessAll() {
			if in.Role != ui.RoleButton || in.Bounds.Y >= kit.MainToolbarHeight-0.5 || in.Bounds.W <= 0.5 {
				continue
			}
			if hasPrefixAny(in.Name, "更新 v", "下载中", "已暂停") || in.Name == "更新失败" {
				t.Errorf("更新消失第 %d 帧文案闪回异常态: %q", i, in.Name)
			}
		}
	}
	h.settle()

	// 切换页面和开合面板时不得重播更新按钮宽度过渡。
	h.app.HostRuntime.Upd = avail
	h.app.Signals.Notify(kit.DomainOverlays)
	h.settle()
	steadyRect, ok := findUpdatePillBounds(h.tester)
	if !ok {
		t.Fatal("稳态找不到更新胶囊")
	}
	h.app.sessions.OpenSession("")
	h.notifyAll()
	pumpHarnessUpdates(h)
	h.tester.Frame()
	if r, ok := findUpdatePillBounds(h.tester); !ok || math.Abs(float64(r.W-steadyRect.W)) > 0.5 {
		t.Fatalf("切页时更新胶囊不应重播过渡: steady=%+v got=%+v ok=%v", steadyRect, r, ok)
	}
	h.setPanelOpen(true)
	pumpHarnessUpdates(h)
	h.tester.Frame()
	if r, ok := findUpdatePillBounds(h.tester); !ok || math.Abs(float64(r.W-steadyRect.W)) > 0.5 {
		t.Fatalf("开面板时更新胶囊不应重播过渡: steady=%+v got=%+v ok=%v", steadyRect, r, ok)
	}
	h.setPanelOpen(false)
	h.settle()

	// 关闭动效时更新按钮出现、消失直接到位。
	h.app.Prefs.ReduceMotion = "on"
	h.app.HostRuntime.Upd = state.UpdateState{}
	h.app.Signals.Notify(kit.DomainOverlays)
	pumpHarnessUpdates(h)
	h.tester.Frame()
	if _, ok := findUpdatePillBounds(h.tester); ok {
		t.Fatal("关闭动效时更新胶囊消失应直接到位")
	}
	h.app.HostRuntime.Upd = avail
	h.app.Signals.Notify(kit.DomainOverlays)
	pumpHarnessUpdates(h)
	h.tester.Frame()
	if r, ok := findUpdatePillBounds(h.tester); !ok || math.Abs(float64(r.W-steadyRect.W)) > 0.5 {
		t.Fatalf("关闭动效时更新胶囊出现应直接到位: steady=%+v got=%+v ok=%v", steadyRect, r, ok)
	}
}

func findPanelMaxBtnBounds(tt *ui.Tester, m locales.Messages) (ui.Rect, bool) {
	if in, ok := tt.AccessByRole(ui.RoleButton, m.PanelFullScreenLabel()); ok && in.Bounds.W > 0.5 {
		return in.UnclippedBounds, true
	}
	if in, ok := tt.AccessByRole(ui.RoleButton, m.PanelExitFullScreenLabel()); ok && in.Bounds.W > 0.5 {
		return in.UnclippedBounds, true
	}
	return ui.Rect{}, false
}

func countVisibleTransitions(present []bool) (appears, disappears int) {
	for i := 1; i < len(present); i++ {
		if !present[i-1] && present[i] {
			appears++
		}
		if present[i-1] && !present[i] {
			disappears++
		}
	}
	return appears, disappears
}

func TestPanelMaximizeTopRowPillAndEnvSmooth(t *testing.T) {
	m := locales.In("zh-Hans")
	h := newHarness(t)
	h.app.platformOS = "darwin"
	h.app.Prefs.ReduceMotion = "off"
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(mainChromeProfiles[0].bar)
	h.tester.Resize(1240, 760)
	now := time.Now().UnixMilli()
	s1 := seedTestSession(t, h, "最大化顶行平滑验证", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "检查最大化动画"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "好的。"}}, Timestamp: now - 1000},
	})
	h.app.sessions.OpenSession(s1.ID)
	h.notifyAll()
	h.applyUntil("会话加载", func() bool { v := h.app.Views[s1.ID]; return v != nil && !v.Loading })
	h.app.SidebarOpen = true
	h.app.HostRuntime.Upd = state.UpdateState{Status: state.UpdateAvailable, Version: "0.3.15", FullSize: 30 << 20}
	h.setPanelOpen(true)
	h.app.Signals.Notify(kit.DomainOverlays, kit.DomainPanel, kit.DomainLayout)
	h.settle()

	runMax := func(label string, target bool, midReverse bool, capture bool) {
		var fsXs []float32
		var envPresent []bool
		var shots []image.Image
		rec := func(i int) {
			if r, ok := findPanelMaxBtnBounds(h.tester, m); ok {
				fsXs = append(fsXs, r.X)
			}
			_, hasEnv := h.tester.AccessByRole(ui.RoleButton, m.EnvToggleLabel())
			envPresent = append(envPresent, hasEnv)
			if capture && (i == 0 || i == 1 || i == 4 || i == 8 || i == 14 || i == 22) {
				shots = append(shots, cropTopStrip(h.tester.Image(), 56))
			}
		}
		setMax := func(v bool) {
			panelframe.SetPanelMaximized(&h.app.panels.frame, v)
			h.app.Signals.Notify(kit.DomainPanel, kit.DomainLayout)
		}
		rec(0)
		setMax(target)
		pumpHarnessUpdates(h)
		h.tester.Frame()
		rec(1)
		for i := 2; i <= 40; i++ {
			if midReverse && i == 8 {
				setMax(!target)
			}
			pumpHarnessUpdates(h)
			h.tester.Frame()
			rec(i)
		}
		pumpHarnessUpdates(h)
		h.settle()
		rec(41)
		if capture {
			saveMotionStrip(t, "1.3-panel-"+label+".png", shots)
		}
		assertMaxStepRatio(t, label+"-全屏按钮", fsXs, 0.24, 10)
		if !midReverse {
			assertMonotonicSeries(t, label+"-全屏按钮", fsXs, 0.5)
		}
		ap, dis := countVisibleTransitions(envPresent)
		if !midReverse && (ap > 1 || dis > 1) {
			t.Errorf("%s-环境按钮出现/消失次数异常: appears=%d disappears=%d", label, ap, dis)
		}
	}

	runMax("maximize", true, false, true)
	if b := h.app.HostRuntime.Upd.HeaderBtnHandle.Bounds(); b.X < 900 {
		t.Fatalf("最大化后更新胶囊锚点应在右上角: %+v", b)
	}
	runMax("restore", false, false, true)
	if b := h.app.HostRuntime.Upd.HeaderBtnHandle.Bounds(); b.X >= 900 {
		t.Fatalf("还原后更新胶囊锚点应在左段: %+v", b)
	}
	runMax("mid-reverse", true, true, true)
	if b := h.app.HostRuntime.Upd.HeaderBtnHandle.Bounds(); b.X >= 900 {
		t.Fatalf("半途反向还原后更新胶囊锚点应在左段: %+v", b)
	}
	for mp := float32(0); mp <= 1.0001; mp += 0.01 {
		if l, c := leftPillFade(mp), cornerPillFade(mp); l > 0.001 && c > 0.001 {
			t.Fatalf("进度 %.2f 出现左右两份更新按钮同时可见: left=%.3f corner=%.3f", mp, l, c)
		}
	}
	if leftPillFade(0.35) > 0.001 || cornerPillFade(0.35) > 0.001 {
		t.Fatalf("进度 0.35 交接点两份更新按钮都应为 0: left=%.3f corner=%.3f", leftPillFade(0.35), cornerPillFade(0.35))
	}
}

func findUnclippedTextInArea(tt *ui.Tester, text string, minY, maxY float32) (ui.Rect, bool) {
	for _, in := range tt.AccessAll() {
		if in.Name == text && in.UnclippedBounds.W > 0.5 && in.UnclippedBounds.H > 0.5 &&
			in.UnclippedBounds.Y >= minY && in.UnclippedBounds.Y < maxY {
			return in.UnclippedBounds, true
		}
	}
	return ui.Rect{}, false
}

func cropTopRegion(img image.Image, h int) image.Image {
	b := img.Bounds()
	rect := image.Rect(b.Min.X, b.Min.Y, b.Max.X, min(b.Max.Y, b.Min.Y+h))
	out := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	draw.Draw(out, out.Bounds(), img, rect.Min, draw.Src)
	return out
}

func TestGroupPagePanelMaximizeFrozenBodyAndHeader(t *testing.T) {
	m := locales.In("zh-Hans")
	h := newHarness(t)
	h.app.platformOS = "darwin"
	h.app.Prefs.ReduceMotion = "off"
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(mainChromeProfiles[0].bar)
	h.tester.Resize(1240, 760)
	h.app.HostRuntime.Upd = state.UpdateState{Status: state.UpdateAvailable, Version: "0.3.15", FullSize: 30 << 20}
	h.settle()

	_, _, groupAName, _, _, _ := seedBotsTwoGroups(t, h)
	h.app.actions.OpenRailPage(botsPageSurface)
	h.app.SidebarOpen = true
	h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar)
	h.applyUntil("群 A 出现", func() bool {
		h.tester.Frame()
		return h.tester.HasText(groupAName)
	})
	if err := h.tester.Click(groupAName); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("群 A 就绪", func() bool {
		h.tester.Frame()
		_, okGear := h.tester.AccessByRole(ui.RoleButton, m.BotsTabConfig())
		_, okToggle := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
		return okGear && okToggle && h.tester.HasText(m.BotsGroupPlaceholder(groupAName))
	})
	h.setPanelOpen(true)
	h.app.Signals.Notify(kit.DomainOverlays, kit.DomainPanel, kit.DomainLayout)
	h.settle()

	baseTopTitle, ok := findUnclippedTextInArea(h.tester, groupAName, 0, kit.MainToolbarHeight)
	if !ok {
		t.Fatal("基准帧找不到群聊顶行群名")
	}
	baseBodyTitle, ok := findUnclippedTextInArea(h.tester, groupAName, kit.MainToolbarHeight, 760)
	if !ok {
		t.Fatal("基准帧找不到群聊正文群名")
	}
	baseGearInfo, ok := h.tester.AccessByRole(ui.RoleButton, m.BotsTabConfig())
	if !ok {
		t.Fatal("基准帧找不到群聊顶行齿轮")
	}
	baseGear := baseGearInfo.UnclippedBounds

	assertFrozenRect := func(phase string, frame int, label string, got, base ui.Rect) {
		if math.Abs(float64(got.X-base.X)) > 0.5 ||
			math.Abs(float64(got.Y-base.Y)) > 0.5 ||
			math.Abs(float64(got.W-base.W)) > 0.5 ||
			math.Abs(float64(got.H-base.H)) > 0.5 {
			t.Errorf("%s 第 %d 帧 %s 几何发生变化（未冻结）: base=%+v got=%+v", phase, frame, label, base, got)
		}
	}

	run := func(phase string, target bool) {
		var fsXs []float32
		var shots []image.Image
		rec := func(i int) {
			if r, ok := findPanelMaxBtnBounds(h.tester, m); ok {
				fsXs = append(fsXs, r.X)
			}
			if r, ok := findUnclippedTextInArea(h.tester, groupAName, 0, kit.MainToolbarHeight); ok {
				assertFrozenRect(phase, i, "顶行群名", r, baseTopTitle)
			}
			if r, ok := findUnclippedTextInArea(h.tester, groupAName, kit.MainToolbarHeight, 760); ok {
				assertFrozenRect(phase, i, "正文群名", r, baseBodyTitle)
			}
			if info, ok := h.tester.AccessByRole(ui.RoleButton, m.BotsTabConfig()); ok {
				assertFrozenRect(phase, i, "顶行齿轮", info.UnclippedBounds, baseGear)
			}
			if i == 0 || i == 2 || i == 5 || i == 8 || i == 14 || i == 22 {
				shots = append(shots, cropTopRegion(h.tester.Image(), 280))
			}
		}
		rec(0)
		panelframe.SetPanelMaximized(&h.app.panels.frame, target)
		h.app.Signals.Notify(kit.DomainPanel, kit.DomainLayout)
		for i := 1; i <= 40; i++ {
			pumpHarnessUpdates(h)
			h.tester.Frame()
			rec(i)
		}
		pumpHarnessUpdates(h)
		h.settle()
		rec(41)
		saveMotionStrip(t, "1.4-group-"+phase+".png", shots)
		assertMaxStepRatio(t, phase+"-全屏按钮", fsXs, 0.24, 10)
		assertMonotonicSeries(t, phase+"-全屏按钮", fsXs, 0.5)
	}

	run("maximize", true)
	run("restore", false)
}

func TestMacFullscreenNavButtonsSmooth(t *testing.T) {
	m := locales.In("zh-Hans")
	// 1. 启动第一帧即直接到位（全屏下 NavStartX = 12，不做从 82 滑入的动画）。
	hFS := newHarness(t)
	hFS.app.platformOS = "darwin"
	hFS.app.Prefs.ReduceMotion = "off"
	hFS.tester.SetLocale("zh-Hans")
	hFS.tester.SetTitleBar(ui.TitleBar{})
	hFS.tester.Resize(1240, 760)
	hFS.tester.Frame()
	if btn, ok := hFS.tester.AccessByRole(ui.RoleButton, m.ToolbarCollapseSidebar(kit.ShortcutLabel("B"))); !ok || math.Abs(float64(btn.UnclippedBounds.X-12)) > 0.5 {
		t.Fatalf("全屏启动首帧侧栏开关应直达 x=12: ok=%v bounds=%+v", ok, btn.UnclippedBounds)
	}

	// 2. 侧栏收起状态下进出全屏：左上四按钮与标题同步在 200ms 内平滑移动、无重叠、不反转。
	h := newHarness(t)
	h.app.platformOS = "darwin"
	h.app.Prefs.ReduceMotion = "off"
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(mainChromeProfiles[0].bar)
	h.tester.Resize(1240, 760)
	titleText := "全屏过渡测试会话"
	now := time.Now().UnixMilli()
	s1 := seedTestSession(t, h, titleText, []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "测全屏"}}, Timestamp: now - 1000},
	})
	h.app.sessions.OpenSession(s1.ID)
	h.notifyAll()
	h.applyUntil("会话加载", func() bool { v := h.app.Views[s1.ID]; return v != nil && !v.Loading })
	h.app.SidebarOpen = false
	h.setPanelOpen(false)
	h.settle()

	navName := func() string {
		if _, ok := h.tester.AccessByRole(ui.RoleButton, m.ToolbarExpandSidebar(kit.ShortcutLabel("B"))); ok {
			return m.ToolbarExpandSidebar(kit.ShortcutLabel("B"))
		}
		return m.ToolbarCollapseSidebar(kit.ShortcutLabel("B"))
	}
	runFS := func(phase string, targetBar ui.TitleBar, wantX float32) {
		var sideXs, titleXs []float32
		var shots []image.Image
		record := func(i int) {
			sideBtn, okS := h.tester.AccessByRole(ui.RoleButton, navName())
			searchBtn, okQ := h.tester.AccessByRole(ui.RoleButton, m.RailSearch())
			titleRect, okT := findUnclippedTextInArea(h.tester, titleText, 0, kit.MainToolbarHeight)
			if !okS || !okQ || !okT {
				t.Errorf("%s 第 %d 帧缺少顶栏元素: side=%v search=%v title=%v", phase, i, okS, okQ, okT)
				return
			}
			sideXs = append(sideXs, sideBtn.UnclippedBounds.X)
			titleXs = append(titleXs, titleRect.X)
			if titleRect.X < searchBtn.Bounds.X+searchBtn.Bounds.W-0.5 {
				t.Errorf("%s 第 %d 帧标题与搜索按钮重叠: search=%+v title=%+v", phase, i, searchBtn.Bounds, titleRect)
			}
			if i == 0 || i == 2 || i == 4 || i == 6 || i == 9 || i == 14 {
				shots = append(shots, cropTopStrip(h.tester.Image(), 52))
			}
		}
		record(0)
		h.tester.SetTitleBar(targetBar)
		for i := 1; i <= 20; i++ {
			pumpHarnessUpdates(h)
			h.tester.Frame()
			record(i)
		}
		pumpHarnessUpdates(h)
		h.settle()
		if len(sideXs) > 13 && math.Abs(float64(sideXs[13]-wantX)) > 0.5 {
			t.Errorf("%s 超过 200ms（第 13 帧≈208ms）尚未落位 %.1f: got=%.2f", phase, wantX, sideXs[13])
		}
		assertMaxStepRatio(t, phase+"-侧栏按钮", sideXs, 0.24, 10)
		assertMonotonicSeries(t, phase+"-侧栏按钮", sideXs, 0.5)
		assertMaxStepRatio(t, phase+"-标题", titleXs, 0.24, 10)
		assertMonotonicSeries(t, phase+"-标题", titleXs, 0.5)
		saveMotionStrip(t, "1.6-mac-fs-"+phase+".png", shots)
	}

	runFS("enter", ui.TitleBar{}, 12)
	runFS("exit", mainChromeProfiles[0].bar, 82)

	// 3. 关掉动效时直接到位。
	h.app.Prefs.ReduceMotion = "on"
	h.app.Signals.Notify(kit.DomainSettings, kit.DomainLayout)
	h.settle()
	h.tester.SetTitleBar(ui.TitleBar{})
	h.tester.Frame()
	if btn, ok := h.tester.AccessByRole(ui.RoleButton, navName()); !ok || math.Abs(float64(btn.UnclippedBounds.X-12)) > 0.5 {
		t.Fatalf("减弱动效进全屏应直达 x=12: ok=%v bounds=%+v", ok, btn.UnclippedBounds)
	}
}
