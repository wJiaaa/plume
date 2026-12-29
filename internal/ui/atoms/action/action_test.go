package action

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在静态无效 Effect/Watch：%v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("存在视图/绑定内非法信号写：%v", ow)
	}
}

func TestActionComponentsLightDarkAndInteractions(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, s.Hex("#339cff"), 0.5)
		iconClicks := 0
		rightClicks := 0
		disabledClicks := 0
		primaryClicks := 0
		chipSelected := ui.NewSignal(false)
		written := ""
		pillWritten := ""
		var copiedSig, pillCopiedSig *ui.Signal[bool]
		var capturedRef ui.Element

		tester := ui.NewTester(func() {
			c := ui.Current()
			c.Root().Style(s.Background(p.Shell))
			ui.Column().Style(s.Padding(16), s.Gap(10)).Children(func() {
				IconButton(IconSpec{
					Key:          "ic-ok",
					Icon:         icons.Settings,
					Label:        func() string { return "设置图标" },
					Tone:         IconToneMuted,
					Emphasis:     true,
					Badge:        func() int { return 3 },
					Ref:          &capturedRef,
					OnClick:      func() { iconClicks++ },
					OnRightClick: func(ui.Element) { rightClicks++ },
				})
				IconButton(IconSpec{
					Key:     "ic-accent",
					Icon:    icons.Paintbrush,
					Label:   func() string { return "强调圆钮" },
					Tone:    IconToneAccent,
					Size:    theme.HeightMD,
					Radius:  p.RCard,
					OnClick: func() { iconClicks++ },
				})
				IconButton(IconSpec{
					Key:      "ic-subtle",
					Icon:     icons.Copy,
					Label:    func() string { return "浅底迷你钮" },
					Tone:     IconToneSubtle,
					Size:     20,
					IconSize: 11,
					Radius:   10,
					OnClick:  func() { iconClicks++ },
				})
				IconButton(IconSpec{
					Key:      "ic-dis",
					Icon:     icons.Trash2,
					Label:    func() string { return "禁用图标" },
					Disabled: func() bool { return true },
					OnClick:  func() { disabledClicks++ },
				})
				Button(ButtonSpec{
					Key:     "btn-primary",
					Label:   func() string { return "保存改动" },
					Icon:    icons.Check,
					Tone:    TonePrimary,
					Size:    SizeMD,
					OnClick: func() { primaryClicks++ },
				})
				_, copiedSig = CopyButton(CopySpec{
					Key:     "btn-copy",
					Label:   func() string { return "复制文本" },
					Text:    func() string { return "hello plume" },
					OnWrite: func(text string) { written = text },
				})
				_, pillCopiedSig = CopyPillButton(CopyPillSpec{
					Key:        "btn-pill-copy",
					Label:      func() string { return "复制代码" },
					CopyText:   func() string { return "Copy" },
					CopiedText: func() string { return "Copied" },
					Text:       func() string { return "code snippet" },
					OnWrite:    func(text string) { pillWritten = text },
				})
				Chip(ChipSpec{
					Key:      "chip-a",
					Label:    func() string { return "Tokyo Night" },
					Selected: chipSelected.Get,
					Accent:   true,
					OnClick:  func() { chipSelected.Set(!chipSelected.Peek()) },
				})
			})
		}, 480, 400)
		tester.SetDark(dark)
		tester.Frame()

		if !capturedRef.Valid() {
			t.Fatalf("dark=%v IconSpec.Ref 未捕获有效 Element", dark)
		}
		if err := tester.Click("设置图标"); err != nil {
			t.Fatalf("dark=%v 点击 IconButton 失败：%v", dark, err)
		}
		if err := tester.RightClick("设置图标"); err != nil {
			t.Fatalf("dark=%v 右键 IconButton 失败：%v", dark, err)
		}
		if err := tester.Click("强调圆钮"); err != nil {
			t.Fatalf("dark=%v 点击 IconToneAccent 失败：%v", dark, err)
		}
		if err := tester.Click("浅底迷你钮"); err != nil {
			t.Fatalf("dark=%v 点击 IconToneSubtle 失败：%v", dark, err)
		}
		_ = tester.Click("禁用图标")
		if err := tester.Click("保存改动"); err != nil {
			t.Fatalf("dark=%v 点击 ActionButton 失败：%v", dark, err)
		}
		if err := tester.Click("复制文本"); err != nil {
			t.Fatalf("dark=%v 点击 CopyButton 失败：%v", dark, err)
		}
		if err := tester.Click("复制代码"); err != nil {
			t.Fatalf("dark=%v 点击 CopyPillButton 失败：%v", dark, err)
		}
		if err := tester.Click("Tokyo Night"); err != nil {
			t.Fatalf("dark=%v 点击 Chip 失败：%v", dark, err)
		}
		tester.Frame()

		if iconClicks != 3 || rightClicks != 1 || primaryClicks != 1 || disabledClicks != 0 {
			t.Fatalf("dark=%v 按钮计数异常：icon=%d right=%d primary=%d disabled=%d", dark, iconClicks, rightClicks, primaryClicks, disabledClicks)
		}
		if written != "hello plume" || !copiedSig.Peek() {
			t.Fatalf("dark=%v 复制按钮状态异常：written=%q copied=%v", dark, written, copiedSig.Peek())
		}
		if pillWritten != "code snippet" || !pillCopiedSig.Peek() || !tester.HasText("Copied") {
			t.Fatalf("dark=%v CopyPillButton 状态异常：written=%q copied=%v texts=%q", dark, pillWritten, pillCopiedSig.Peek(), tester.Texts())
		}
		if !chipSelected.Peek() || !tester.Checked("Tokyo Night") {
			t.Fatalf("dark=%v Chip 选中态未切换", dark)
		}

		// 超过 CopyFeedbackDuration 后应自动退出已复制对勾态。
		tester.Advance(CopyFeedbackDuration + 50*time.Millisecond)
		tester.Frame()
		if copiedSig.Peek() || pillCopiedSig.Peek() {
			t.Fatalf("dark=%v 复制反馈超时后未恢复默认态：copy=%v pill=%v", dark, copiedSig.Peek(), pillCopiedSig.Peek())
		}
		assertCleanReactive(t, tester)
	}
}

func TestIconButtonTooltipBelow(t *testing.T) {
	p := theme.Compute(true, s.Hex("#339cff"), 1)
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(60, 40)).Children(func() {
			IconButton(IconSpec{
				Key:          "ic-below",
				Icon:         icons.ExternalLink,
				Label:        func() string { return "外部打开" },
				TooltipBelow: true,
			})
		})
	}, 280, 180)
	btn, ok := tt.AccessNamed("外部打开")
	if !ok {
		t.Fatal("未找到图标按钮")
	}
	tt.MoveTo(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
	for range 8 {
		tt.Advance(100 * time.Millisecond)
	}
	tip, ok := tt.AccessByRole(ui.RoleTooltip, "")
	if !ok {
		t.Fatalf("悬停后未显示底部提示，当前文本=%q", tt.Texts())
	}
	if tip.Bounds.Y < btn.Bounds.Y+btn.Bounds.H {
		t.Fatalf("TooltipBelow=true 时提示应位于按钮下方：btn=%+v tip=%+v", btn.Bounds, tip.Bounds)
	}
	assertCleanReactive(t, tt)
}

func TestIconButtonTooltipPlacements(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	cases := []struct {
		name      string
		placement theme.TooltipPlacement
		check     func(btn, tip ui.Rect) bool
	}{
		{
			name:      "right",
			placement: theme.TooltipRight,
			check:     func(btn, tip ui.Rect) bool { return tip.X >= btn.X+btn.W },
		},
		{
			name:      "left",
			placement: theme.TooltipLeft,
			check:     func(btn, tip ui.Rect) bool { return tip.X+tip.W <= btn.X },
		},
		{
			name:      "bottom",
			placement: theme.TooltipBottom,
			check:     func(btn, tip ui.Rect) bool { return tip.Y >= btn.Y+btn.H },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.Root().Style(s.Background(p.Shell))
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					IconButton(IconSpec{
						Key:              "ic-" + tc.name,
						Icon:             icons.Settings,
						Label:            func() string { return "方向按钮" },
						Tooltip:          func() string { return "方向提示" },
						TooltipPlacement: tc.placement,
					})
				})
			}, 320, 200)
			btn, ok := tt.AccessNamed("方向按钮")
			if !ok {
				t.Fatal("未找到方向按钮")
			}
			tt.MoveTo(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
			for range 8 {
				tt.Advance(100 * time.Millisecond)
			}
			tip, ok := tt.AccessByRole(ui.RoleTooltip, "")
			if !ok {
				t.Fatalf("placement=%s 悬停后未显示 Tooltip", tc.name)
			}
			if !tc.check(btn.Bounds, tip.Bounds) {
				t.Fatalf("placement=%s 方向不符合预期：btn=%+v tip=%+v", tc.name, btn.Bounds, tip.Bounds)
			}
			assertCleanReactive(t, tt)
		})
	}
}

func TestButtonSoftToneAndKeycaps(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, s.Hex("#339cff"), 0.5)
		softClicks := 0
		primaryClicks := 0
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.Root().Style(s.Background(p.Shell))
			ui.Row().Style(s.Padding(16), s.Gap(8)).Children(func() {
				Button(ButtonSpec{
					Key:        "btn-soft",
					Label:      func() string { return "修改…" },
					Tone:       ToneSoft,
					Size:       SizeLG,
					FontWeight: theme.WeightRegular,
					Keycaps:    []string{"Esc"},
					OnClick:    func() { softClicks++ },
				})
				Button(ButtonSpec{
					Key:     "btn-pri-key",
					Label:   func() string { return "接受" },
					Tone:    TonePrimary,
					Size:    SizeLG,
					Keycaps: []string{"⌘", "↩\uFE0E"},
					OnClick: func() { primaryClicks++ },
				})
			})
		}, 360, 120)
		tt.SetDark(dark)
		tt.Frame()

		for _, want := range []string{"修改…", "Esc", "接受", "⌘"} {
			if !tt.HasText(want) {
				t.Fatalf("dark=%v 柔和/主按钮缺少预期文案或键帽 %q，画面=%q", dark, want, tt.Texts())
			}
		}
		if err := tt.Click("修改…"); err != nil {
			t.Fatalf("dark=%v 点击 ToneSoft 按钮失败: %v", dark, err)
		}
		if err := tt.Click("接受"); err != nil {
			t.Fatalf("dark=%v 点击带键帽 TonePrimary 按钮失败: %v", dark, err)
		}
		tt.Frame()
		if softClicks != 1 || primaryClicks != 1 {
			t.Fatalf("dark=%v 点击计数异常: soft=%d primary=%d", dark, softClicks, primaryClicks)
		}
		assertCleanReactive(t, tt)
	}
}

func TestActionReactiveLabelAndTooltipFuncs(t *testing.T) {
	lang := ui.NewSignal("zh")
	runs := 0
	tt := ui.NewTester(func() {
		runs++
		ui.Row().Style(s.Padding(12), s.Gap(8)).Children(func() {
			Button(ButtonSpec{
				Key: "btn-dyn-tip",
				Label: func() string {
					if lang.Get() == "en" {
						return "Allow"
					}
					return "允许"
				},
				Tooltip: func() string {
					if lang.Get() == "en" {
						return "Always allow"
					}
					return "始终允许"
				},
				Tone: ToneOutline,
			})
			CopyPillButton(CopyPillSpec{
				Key: "pill-dyn-lbl",
				Label: func() string {
					if lang.Get() == "en" {
						return "Copy output"
					}
					return "复制输出"
				},
				CopyText: func() string {
					if lang.Get() == "en" {
						return "Copy"
					}
					return "复制"
				},
				Text: func() string { return "hello" },
			})
		})
	}, 420, 120)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, "复制输出"); !ok {
		t.Fatalf("初始 CopyPillButton 无障碍标签未生效")
	}
	before := runs
	lang.Set("en")
	tt.Frame()
	if runs != before {
		t.Fatalf("响应式标签切换不应重建视图：%d -> %d", before, runs)
	}
	if !tt.HasText("Allow") || !tt.HasText("Copy") {
		t.Fatalf("切换后按钮文字未原地更新：%q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Copy output"); !ok {
		t.Fatalf("切换后 CopyPillButton 无障碍标签未原地更新")
	}
	assertCleanReactive(t, tt)
}

func TestIconButtonRightClickMutesTooltipAndFiresOnce(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	tipSig := ui.NewSignal("打开操作菜单")
	rightClicks := 0
	disabledRightClicks := 0
	var gotEl ui.Element

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(40), s.Gap(24)).Children(func() {
			IconButton(IconSpec{
				Key:     "ic-rc-ok",
				Icon:    icons.Settings,
				Label:   func() string { return "菜单图标" },
				Tooltip: tipSig.Get,
				OnRightClick: func(el ui.Element) {
					rightClicks++
					gotEl = el
				},
			})
			IconButton(IconSpec{
				Key:      "ic-rc-dis",
				Icon:     icons.Trash2,
				Label:    func() string { return "禁用右键图标" },
				Tooltip:  func() string { return "不可用" },
				Disabled: func() bool { return true },
				OnRightClick: func(ui.Element) {
					disabledRightClicks++
				},
			})
		})
	}, 320, 180)
	defer tt.Close()
	tt.Frame()

	btn, ok := tt.AccessNamed("菜单图标")
	if !ok {
		t.Fatal("未找到菜单图标按钮")
	}
	center := ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2}

	// 1. 先悬停确认 Tooltip 正常弹出。
	tt.MoveTo(center)
	for range 8 {
		tt.Advance(100 * time.Millisecond)
	}
	if _, shown := tt.AccessByRole(ui.RoleTooltip, ""); !shown {
		t.Fatalf("右键前悬停应正常显示 Tooltip，texts=%q", tt.Texts())
	}

	// 2. 右键触发原生 ContextMenu 通道：单次右键仅回调一次，且 Tooltip 立即静音隐藏。
	if err := tt.RightClick("菜单图标"); err != nil {
		t.Fatalf("右键点击菜单图标失败：%v", err)
	}
	if rightClicks != 1 || !gotEl.Valid() {
		t.Fatalf("单次右键应恰好触发 1 次有效回调：rightClicks=%d valid=%v", rightClicks, gotEl.Valid())
	}

	// 3. 指针停留在原地轻微抖动（< pressSlop=4px）并等待超过 Tooltip 延迟，确认 #4554 静音持续生效。
	tipSig.Set("刷新后的菜单提示")
	tt.MoveTo(ui.Point{X: center.X + 1, Y: center.Y})
	for range 10 {
		tt.Advance(100 * time.Millisecond)
	}
	if tip, shown := tt.AccessByRole(ui.RoleTooltip, ""); shown {
		t.Fatalf("右键打开菜单后悬停 Tooltip 应保持静音隐藏，got=%+v", tip)
	}

	// 4. 禁用按钮右键不触发回调。
	disBtn, ok := tt.AccessNamed("禁用右键图标")
	if !ok {
		t.Fatal("未找到禁用右键图标按钮")
	}
	tt.RightClickAt(ui.Point{X: disBtn.Bounds.X + disBtn.Bounds.W/2, Y: disBtn.Bounds.Y + disBtn.Bounds.H/2})
	if disabledRightClicks != 0 {
		t.Fatalf("禁用 IconButton 右键不应触发回调，got=%d", disabledRightClicks)
	}
	assertCleanReactive(t, tt)
}
