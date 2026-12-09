// skin_studio_popover_regression_test.go 在默认开启动效（ReduceMotion=off）的完整主壳层下，
// 回归校验换肤工坊快捷浮层连续换肤零白盒/零重播/右缘悬停稳态/200ms 移出宽限期，以及设置页取色器主题过渡稳定性。
package shell

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	panelskinstudio "plume/internal/app/panel/skinstudio"
	"plume/internal/app/state"
)

func distinctColorsInBox(img *image.RGBA, r ui.Rect) int {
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

func TestSkinStudioQuickPopoverSmoothSwitchWithMotionEnabled(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.ReduceMotion = "off"
	h.app.Prefs.Theme = string(mygo.ThemeLight)
	h.tester.SetPreferences(ui.Preferences{ReduceMotion: false, TextScale: 1})
	h.tester.SetDark(false)
	h.notifyAll()
	h.settle()

	railBtn, ok := h.tester.Find("换肤工坊")
	if !ok {
		t.Fatal("未找到左侧栏底部的换肤工坊按钮")
	}
	// 1. 悬停左侧栏按钮满 120ms 弹出快捷浮层，待 220ms 入场落定。
	h.tester.MoveTo(railBtn.Center())
	h.tester.Advance(140 * time.Millisecond)
	if !h.app.SkinStudio.QuickPopoverOpen {
		t.Fatal("悬停满 120ms 后应弹出换肤工坊快捷浮层")
	}
	h.tester.Advance(240 * time.Millisecond)
	h.tester.Frame()

	skyRect, ok := h.tester.Find("应用「晴空」")
	if !ok {
		t.Fatal("快捷浮层中未找到「应用「晴空」」按钮")
	}
	darkSkinRect, ok := h.tester.Find("应用「Clawd 深色」")
	if !ok {
		t.Fatal("快捷浮层中未找到「应用「Clawd 深色」」按钮")
	}
	lightSysRect, ok := h.tester.Find("浅色")
	if !ok {
		t.Fatal("快捷浮层中未找到「浅色」系统主题按钮")
	}

	// 2. 连续点击切换「晴空」→「Clawd 深色」→「浅色」，在全 0..380ms（覆盖 190ms 主题渐变与历史 220ms Enter 重播窗）逐帧核验：
	// 浮层不得关闭，且芯片内容区每帧色数均远大于单色白盒（>5）。
	h.tester.MoveTo(skyRect.Center())
	switches := []struct {
		name  string
		click ui.Rect
		check func() bool
	}{
		{
			name:  "应用「晴空」",
			click: skyRect,
			check: func() bool {
				sk, active := panelskinstudio.ActiveStudioSkin(&h.app.App)
				return active && sk.ID == "light-tone-sky"
			},
		},
		{
			name:  "应用「Clawd 深色」",
			click: darkSkinRect,
			check: func() bool {
				sk, active := panelskinstudio.ActiveStudioSkin(&h.app.App)
				return active && sk.ID == "dark-clawd"
			},
		},
		{
			name:  "系统外观「浅色」",
			click: lightSysRect,
			check: func() bool {
				_, active := panelskinstudio.ActiveStudioSkin(&h.app.App)
				return !active && h.app.Prefs.Theme == string(mygo.ThemeLight)
			},
		},
	}

	for _, sw := range switches {
		h.tester.ClickAt(sw.click.Center())
		if !sw.check() {
			t.Fatalf("点击 %s 后皮肤/主题状态未生效", sw.name)
		}
		for frame := range 24 {
			h.tester.Advance(16 * time.Millisecond)
			if !h.app.SkinStudio.QuickPopoverOpen {
				t.Fatalf("切换 %s 后第 %d 帧快捷浮层意外关闭", sw.name, frame)
			}
			if n := distinctColorsInBox(h.tester.Image(), skyRect); n < 6 {
				t.Fatalf("切换 %s 后第 %d 帧快捷浮层出现白盒/空壳：distinctColors=%d", sw.name, frame, n)
			}
		}
	}

	// 3. 右缘 2px 悬停稳定性：切皮肤时浮层不得因重播 Enter X(-6) 导致右缘脱靶误关。
	popInfo, ok := h.tester.AccessByRole(ui.RoleDialog, "换肤工坊")
	if !ok {
		t.Fatal("未找到 RoleDialog 换肤工坊快捷浮层")
	}
	nearRightEdge := ui.Point{X: popInfo.Bounds.X + popInfo.Bounds.W - 2, Y: skyRect.Y + skyRect.H/2}
	h.tester.MoveTo(nearRightEdge)
	h.tester.ClickAt(skyRect.Center())
	h.tester.MoveTo(nearRightEdge)
	for range 18 {
		h.tester.Advance(16 * time.Millisecond)
	}
	if !h.app.SkinStudio.QuickPopoverOpen {
		t.Fatal("鼠标停在快捷浮层右缘内侧 2px 处切皮肤后不应脱靶关闭")
	}

	// 4. 主题过渡中途移出浮层：必须严格守住 200ms 宽限期（64ms/128ms 仍开，超 200ms 后关闭），不得被残留定时器提前误关。
	h.tester.ClickAt(darkSkinRect.Center())
	h.tester.Advance(48 * time.Millisecond)
	h.tester.MoveTo(ui.Point{X: 900, Y: 120})
	h.tester.Advance(64 * time.Millisecond)
	if !h.app.SkinStudio.QuickPopoverOpen {
		t.Fatal("过渡中途移出 64ms（<200ms）时快捷浮层被提前关闭")
	}
	h.tester.Advance(64 * time.Millisecond)
	if !h.app.SkinStudio.QuickPopoverOpen {
		t.Fatal("过渡中途移出 ~144ms（<200ms）时快捷浮层被提前关闭")
	}
	h.tester.Advance(120 * time.Millisecond)
	if h.app.SkinStudio.QuickPopoverOpen {
		t.Fatal("移出超过 200ms 后快捷浮层应自动关闭")
	}

	// 5. 关闭后的 Exit 退场中段（48ms 内）卡片内容区应已开始淡出并随后彻底卸载。
	h.tester.Advance(220 * time.Millisecond)
	h.tester.Frame()
	if h.tester.HasText("跟随系统") {
		t.Fatal("快捷浮层退场结束后不应残留「跟随系统」文本")
	}
	if u := h.tester.Untracked(); len(u) > 0 {
		t.Fatalf("存在 Untracked 读取: %v", u)
	}
	if w := h.tester.OwnedWrites(); len(w) > 0 {
		t.Fatalf("存在 OwnedWrites: %v", w)
	}
	for _, loc := range h.tester.StaticEffects() {
		if strings.Contains(loc, "skinstudio") || strings.Contains(loc, "overlay") || strings.Contains(loc, "tokens/theme") {
			t.Fatalf("本次改动包存在 StaticEffects: %s", loc)
		}
	}
}

func TestSettingsAppearanceColorPickerNoBlankOnThemeTransition(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.ReduceMotion = "off"
	h.app.Prefs.Theme = string(mygo.ThemeLight)
	h.tester.SetPreferences(ui.Preferences{ReduceMotion: false, TextScale: 1})
	h.tester.SetDark(false)
	h.app.Settings.SettingsOpen = true
	h.app.Settings.SettingsSection = state.SecAppearance
	h.notifyAll()
	h.settle()

	// 直接打开强调色取色器浮层并等待入场落定。
	h.app.Settings.ColorPickerKey = "set-color-accent"
	h.notifyAll()
	h.tester.Frame()
	h.tester.Advance(260 * time.Millisecond)
	h.tester.Frame()

	pickerInfo, ok := h.tester.AccessByRole(ui.RoleDialog, "强调色")
	if !ok {
		t.Fatal("未找到设置外观页「强调色」取色器浮层")
	}
	pickerRect := pickerInfo.Bounds
	if n := distinctColorsInBox(h.tester.Image(), pickerRect); n < 10 {
		t.Fatalf("取色器稳态内部色数过低：%d", n)
	}

	// 在取色器打开期间触发强调色变化（140ms 主题渐变），逐帧验证取色器浮层内容完整、无白盒闪断。
	h.app.Prefs.LightAccentColor = "#1F9D6B"
	h.notifyAll()
	for frame := range 16 {
		h.tester.Advance(16 * time.Millisecond)
		if h.app.Settings.ColorPickerKey != "set-color-accent" {
			t.Fatalf("强调色过渡第 %d 帧取色器意外关闭", frame)
		}
		if n := distinctColorsInBox(h.tester.Image(), pickerRect); n < 10 {
			t.Fatalf("强调色过渡第 %d 帧取色器出现白盒/空壳：distinctColors=%d", frame, n)
		}
	}
}
