// popover_remount_test.go 回归验证 Popover 正常退场保留子节点内容（规避 MyGo leaveLayer 清空子节点缺陷），
// 以及 Popover / ModalDialog 在 DynamicPalette 主题渐变全帧保持不透明、零幽灵残影、零 Enter 重播。
package overlay

import (
	"bytes"
	"image"
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func distinctColorsInRect(img *image.RGBA, r ui.Rect) int {
	if img == nil || r.W <= 4 || r.H <= 4 {
		return 0
	}
	b := img.Bounds()
	x0 := max(b.Min.X, int(r.X)+2)
	y0 := max(b.Min.Y, int(r.Y)+2)
	x1 := min(b.Max.X, int(r.X+r.W)-2)
	y1 := min(b.Max.Y, int(r.Y+r.H)-2)
	seen := make(map[color.RGBA]struct{}, 64)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			seen[img.RGBAAt(x, y)] = struct{}{}
		}
	}
	return len(seen)
}

func TestPopoverNormalClosePreservesChildrenDuringExit(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	var anchor ui.Element
	popOpen := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Box().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24)).Children(func() {
			ui.ButtonBase().Key("trigger").Style(s.Width(100), s.Height(30)).Label("触发按钮").Ref(&anchor)
		})
		ui.Show(popOpen, func() {
			Popover(PopoverSpec{
				Key:       "exit-preserve-pop",
				Anchor:    anchor,
				Placement: PlacementBottom,
				Align:     AlignStart,
				Width:     220,
				Label:     func() string { return "退场保活菜单" },
				OnClose:   func() { popOpen.Set(false) },
				Header: func() {
					ui.Row().Style(s.Width(s.Fill), s.Padding(8, 10)).Children(func() {
						ui.Text("菜单标题").Style(s.FontSize(12), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
					})
				},
				Body: func(_ ui.Element) {
					MenuItem(MenuItemSpec{
						Key:   "mi-copy",
						Title: func() string { return "复制内容" },
						Icon:  icons.Copy,
					})
					MenuItem(MenuItemSpec{
						Key:   "mi-del",
						Title: func() string { return "删除条目" },
						Icon:  icons.Trash2,
					})
				},
			})
		})
	}, 480, 340)

	tt.Frame()
	bareBg := bytes.Clone(tt.Image().Pix)

	popOpen.Set(true)
	tt.Frame()
	tt.Advance(240 * time.Millisecond)
	tt.Frame()

	itemRect, ok := tt.Find("复制内容")
	if !ok {
		t.Fatal("打开 Popover 后未找到菜单项「复制内容」")
	}
	if n := distinctColorsInRect(tt.Image(), itemRect); n < 5 {
		t.Fatalf("稳态 Popover 菜单项内容色数过低：%d", n)
	}

	// 关闭 Popover 后推进 48ms（处于 160ms Exit 退场中段）：
	// 卡片不仅应仍在淡出，且内部文字/图标子节点必须完整保留，不得因 MyGo leaveLayer 先删子节点而退化成单色空壳。
	popOpen.Set(false)
	tt.Advance(48 * time.Millisecond)
	midExitImg := tt.Image()
	if bytes.Equal(bareBg, midExitImg.Pix) {
		t.Fatal("Popover 关闭 48ms 时应处于 160ms Exit 淡出途中")
	}
	if n := distinctColorsInRect(midExitImg, itemRect); n < 5 {
		t.Fatalf("Popover Exit 退场 48ms 时子节点文字被误删成空壳：distinctColors=%d", n)
	}

	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if !bytes.Equal(bareBg, tt.Image().Pix) {
		t.Fatal("Popover Exit 结束后应彻底卸载还原底图")
	}
	assertNoReactiveIssues(t, tt)
}

func TestPopoverAndModalDialogStayOpaqueDuringThemeRemount(t *testing.T) {
	darkSig := ui.NewSignal(false)
	popOpen := ui.NewSignal(false)
	dlgOpen := ui.NewSignal(false)
	clickedMidTransition := false

	var anchor ui.Element
	tt := ui.NewTester(func() {
		c := ui.Current()
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
			}
		})
		theme.Bind(res)
		c.Root().Style(s.Background(theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Shell })))
		ui.Box().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24)).Children(func() {
			ui.ButtonBase().Key("trigger").Style(s.Width(100), s.Height(30)).Label("触发锚点").Ref(&anchor)
		})
		ui.Show(popOpen, func() {
			Popover(PopoverSpec{
				Key:       "theme-remount-pop",
				Anchor:    anchor,
				Placement: PlacementRight,
				Align:     AlignStart,
				Width:     220,
				Label:     func() string { return "切主题测试浮层" },
				OnClose:   func() { popOpen.Set(false) },
				Body: func(_ ui.Element) {
					MenuItem(MenuItemSpec{
						Key:   "mi-act",
						Title: func() string { return "过渡期点击项" },
						Icon:  icons.Palette,
						OnClick: func() {
							clickedMidTransition = true
						},
					})
				},
			})
		})
		ui.Show(dlgOpen, func() {
			ModalDialog(ModalDialogSpec{
				DialogKey: "theme-remount-dlg",
				Label:     func() string { return "切主题模态窗" },
				Width:     320,
				OnClose:   func() { dlgOpen.Set(false) },
				Body: func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(8)).Children(func() {
						ui.Text("模态弹窗主题过渡验证").Style(s.FontSize(14), s.TextColor(theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Ink })))
						ui.Box().Style(s.Width(80), s.Height(18), s.Radius(4), s.Background(theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Accent })))
					})
				},
			})
		})
	}, 640, 420)

	tt.Frame()

	// 1. Popover 打开并落定后触发浅→深主题渐变：全帧保持内容可见，且中途点击有效。
	popOpen.Set(true)
	tt.Frame()
	tt.Advance(240 * time.Millisecond)
	tt.Frame()
	itemRect, ok := tt.Find("过渡期点击项")
	if !ok {
		t.Fatal("未找到 Popover 内按钮「过渡期点击项」")
	}

	darkSig.Set(true)
	for step := range 20 {
		tt.Advance(16 * time.Millisecond)
		if n := distinctColorsInRect(tt.Image(), itemRect); n < 5 {
			t.Fatalf("Popover 浅→深过渡第 %d 帧出现白盒/隐形：distinctColors=%d", step, n)
		}
		if step == 4 {
			tt.ClickAt(itemRect.Center())
		}
	}
	if !clickedMidTransition {
		t.Fatal("主题过渡途中点击 Popover 内条目应正常响应")
	}
	popOpen.Set(false)
	tt.Advance(240 * time.Millisecond)
	tt.Frame()

	// 2. ModalDialog 打开并落定后触发深→浅主题渐变：全帧保持正文不闪隐。
	dlgOpen.Set(true)
	tt.Frame()
	tt.Advance(260 * time.Millisecond)
	tt.Frame()
	dlgRect, ok := tt.Find("模态弹窗主题过渡验证")
	if !ok {
		t.Fatal("未找到 ModalDialog 正文")
	}

	darkSig.Set(false)
	for step := range 20 {
		tt.Advance(16 * time.Millisecond)
		if n := distinctColorsInRect(tt.Image(), dlgRect); n < 5 {
			t.Fatalf("ModalDialog 深→浅过渡第 %d 帧出现白盒/隐形：distinctColors=%d", step, n)
		}
	}
	assertNoReactiveIssues(t, tt)
}
