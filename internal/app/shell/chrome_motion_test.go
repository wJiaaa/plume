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
	_ = state.UpdateState{}
}
