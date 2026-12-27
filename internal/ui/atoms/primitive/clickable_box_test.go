// clickable_box_test.go 覆盖 ClickableBox 的 ToneBare 纯透明热区与 HostElement 外部宿主复用契约（含双主题与 ToastViewportBase 集成）。
package primitive

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

func countAccessByRole(tt *ui.Tester, role ui.AccessRole) int {
	n := 0
	for _, info := range tt.AccessAll() {
		if info.Role == role {
			n++
		}
	}
	return n
}

func TestResolveBoxColorsToneBareLightAndDark(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, theme.AccentBlue, 0.5)
		for _, active := range []bool{false, true} {
			for _, selected := range []bool{false, true} {
				col := ResolveBoxColors(p, ToneBare, active, selected, false)
				if col.Bg != s.Transparent || col.Bg.A != 0 {
					t.Fatalf("dark=%v active=%v selected=%v ToneBare Bg 应全透明, got=%+v", dark, active, selected, col.Bg)
				}
				if col.Fg != p.Ink {
					t.Fatalf("dark=%v ToneBare Fg 应等于 Ink, got=%+v want=%+v", dark, col.Fg, p.Ink)
				}
				if col.HasBorder || col.Border.IsSet() || col.HoverBorder.IsSet() || col.PressBorder.IsSet() {
					t.Fatalf("dark=%v ToneBare 不应带任何描边, got=%+v", dark, col)
				}
				if col.HoverBg.IsSet() || col.PressBg.IsSet() || col.HoverFg.IsSet() || col.PressFg.IsSet() {
					t.Fatalf("dark=%v ToneBare 不应附加悬停或按压填充色, got=%+v", dark, col)
				}
			}
		}

		dis := ResolveBoxColors(p, ToneBare, true, true, true)
		if dis.Bg != s.Transparent || dis.Bg.A != 0 {
			t.Fatalf("dark=%v 禁用态 ToneBare Bg 应全透明, got=%+v", dark, dis.Bg)
		}
		if dis.Fg != p.InkFaint {
			t.Fatalf("dark=%v 禁用态 ToneBare Fg 应等于 InkFaint, got=%+v want=%+v", dark, dis.Fg, p.InkFaint)
		}
		if dis.HasBorder || dis.HoverBg.IsSet() || dis.PressBg.IsSet() || dis.Border.IsSet() {
			t.Fatalf("dark=%v 禁用态 ToneBare 不应带描边或悬停/按压底色, got=%+v", dark, dis)
		}
	}
}

func TestClickableBoxToneBareTransparentInteractionFocusAndChecked(t *testing.T) {
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	selectedSig := ui.NewSignal(false)
	disabledSig := ui.NewSignal(false)
	var refEl ui.Element
	var retEl ui.Element
	var lastFg func() s.Color
	clicks := 0
	rootBuilds := 0

	tt := ui.NewTester(func() {
		rootBuilds++
		theme.Bind(palSig)
		ui.Box().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Padding(20),
			theme.StyleOf(theme.Reader(), func(cur theme.Palette) s.Attr {
				return s.Background(cur.AccentDim)
			}),
		).Children(func() {
			retEl = ClickableBox(ClickableBoxSpec{
				Key:      "bare-hotspot",
				Label:    func() string { return "缩略图热区" },
				Tone:     ToneBare,
				Radius:   RadiusCard,
				Width:    140,
				Height:   64,
				Role:     ui.RoleButton,
				Selected: selectedSig.Get,
				Disabled: disabledSig.Get,
				Ref:      &refEl,
				OnClick:  func() { clicks++ },
				Children: func(st InteractiveState) {
					lastFg = st.Fg
				},
			})
		})
	}, 260, 140)
	defer tt.Close()
	tt.Frame()

	if rootBuilds != 1 {
		t.Fatalf("初始根构建次数应为 1, got=%d", rootBuilds)
	}
	if !refEl.Valid() || refEl.ID() != retEl.ID() {
		t.Fatalf("ToneBare Ref 与返回值应指向同一有效元素: valid=%v refID=%d retID=%d", refEl.Valid(), refEl.ID(), retEl.ID())
	}

	b := refEl.Bounds()
	if math.Abs(float64(b.W-140)) > 1 || math.Abs(float64(b.H-64)) > 1 {
		t.Fatalf("ToneBare 尺寸异常: bounds=%+v", b)
	}
	bgSample := tt.Image().RGBAAt(6, 6)
	innerPt := ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	innerX, innerY := int(innerPt.X), int(innerPt.Y)
	if gotPx := tt.Image().RGBAAt(innerX, innerY); gotPx != bgSample {
		t.Fatalf("常态 ToneBare 应完全透明不遮挡底层色: got=%v want=%v", gotPx, bgSample)
	}

	// 悬停与按压期间：保持 CursorPointer、纯透明零底色变化、无多余动画且无 Tooltip。
	tt.MoveTo(innerPt)
	tt.Frame()
	if got := tt.Cursor(); got != s.CursorPointer {
		t.Fatalf("悬停 ToneBare 光标应为 CursorPointer, got=%v", got)
	}
	if gotPx := tt.Image().RGBAAt(innerX, innerY); gotPx != bgSample {
		t.Fatalf("悬停 ToneBare 不应绘制悬停灰底: got=%v want=%v", gotPx, bgSample)
	}
	if tt.Animating() {
		t.Fatal("未配置 PressScale 的 ToneBare 悬停时不应启动无意义过渡动画")
	}

	tt.Press(innerPt, 0)
	tt.Frame()
	if gotPx := tt.Image().RGBAAt(innerX, innerY); gotPx != bgSample {
		t.Fatalf("按压 ToneBare 不应绘制压暗底色: got=%v want=%v", gotPx, bgSample)
	}
	tt.Release(innerPt)
	tt.Frame()
	if clicks != 1 {
		t.Fatalf("点击 ToneBare 应触发 OnClick, clicks=%d", clicks)
	}

	// 选中态仅走无障碍 Checked，绝不覆写为 Accent 蓝底。
	selectedSig.Set(true)
	tt.Frame()
	info, ok := tt.AccessNamed("缩略图热区")
	if !ok {
		t.Fatal("无障碍树中应找到 ToneBare 热区")
	}
	if info.Role != ui.RoleButton || !info.Focusable || !info.Checked || info.Description != "" {
		t.Fatalf("ToneBare 无障碍属性异常: %+v", info)
	}
	if gotPx := tt.Image().RGBAAt(innerX, innerY); gotPx != bgSample {
		t.Fatalf("选中态 ToneBare 仍应保持纯透明，绝不触发 Element.Selected 蓝底: got=%v want=%v", gotPx, bgSample)
	}

	// 键盘 Tab 聚焦 + Space 激活交互。
	tt.KeyPress(0, ui.KeyTab)
	tt.Frame()
	focusedInfo, ok := tt.AccessNamed("缩略图热区")
	if !ok || !focusedInfo.Focused {
		t.Fatalf("Tab 后 ToneBare 应获得键盘焦点: ok=%v info=%+v", ok, focusedInfo)
	}
	tt.KeyPress(0, ui.KeySpace)
	tt.KeyRelease(0, ui.KeySpace)
	tt.Frame()
	if clicks != 2 {
		t.Fatalf("聚焦后按 Space 应激活 ToneBare, clicks=%d", clicks)
	}

	// 切深色主题零根重建，且底色透传同步更新。
	palSig.Set(theme.Compute(true, theme.AccentBlue, 0.5))
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切深色主题不应触发根重建, rootBuilds=%d", rootBuilds)
	}
	darkBg := tt.Image().RGBAAt(6, 6)
	if darkBg == bgSample {
		t.Fatalf("切深色主题后底层参考色应变化: light=%v dark=%v", bgSample, darkBg)
	}
	if gotPx := tt.Image().RGBAAt(innerX, innerY); gotPx != darkBg {
		t.Fatalf("深色主题下 ToneBare 仍应保持纯透明: got=%v want=%v", gotPx, darkBg)
	}
	if lastFg == nil || ui.Untrack(lastFg) != palSig.Peek().Ink {
		t.Fatalf("深色主题非禁用态 Fg 应为 Ink, got=%+v", ui.Untrack(lastFg))
	}

	// 禁用态阻断点击、切回默认光标且 Fg 切为 InkFaint。
	disabledSig.Set(true)
	tt.Frame()
	tt.MoveTo(ui.Point{X: 2, Y: 2})
	tt.MoveTo(innerPt)
	tt.Frame()
	if got := tt.Cursor(); got != s.CursorDefault {
		t.Fatalf("禁用态 ToneBare 光标应为 CursorDefault, got=%v", got)
	}
	if ui.Untrack(lastFg) != palSig.Peek().InkFaint {
		t.Fatalf("禁用态 ToneBare Fg 应为 InkFaint, got=%+v", ui.Untrack(lastFg))
	}
	_ = tt.Click("缩略图热区")
	tt.Frame()
	if clicks != 2 {
		t.Fatalf("禁用态 ToneBare 不应再触发点击, clicks=%d", clicks)
	}
	assertCleanDiagnostics(t, tt)
}

func TestClickableBoxHostElementReusesNodeAndPreservesHostBehavior(t *testing.T) {
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	var hostEl ui.Element
	var wrappedEl ui.Element
	var disabledHostEl ui.Element
	hostClicks := 0
	disabledHostClicks := 0
	hostHoverCount := 0

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Row().Style(s.Padding(16), s.Gap(12)).Children(func() {
			wrappedEl = ClickableBox(ClickableBoxSpec{
				Tone:   ToneSoft,
				Radius: RadiusSM,
				Width:  96,
				Height: 32,
				HostElement: func() ui.Element {
					hostEl = ui.ButtonBase().Label("宿主操作").OnHover(func(bool) {
						hostHoverCount++
					}).OnClick(func() {
						hostClicks++
					})
					return hostEl
				},
			})

			ClickableBox(ClickableBoxSpec{
				Tone:   ToneSoft,
				Radius: RadiusSM,
				Width:  96,
				Height: 32,
				HostElement: func() ui.Element {
					disabledHostEl = ui.ButtonBase().Label("宿主禁用").Disabled(true).OnClick(func() {
						disabledHostClicks++
					})
					return disabledHostEl
				},
			})
		})
	}, 320, 120)
	defer tt.Close()
	tt.Frame()

	if !hostEl.Valid() || wrappedEl.ID() != hostEl.ID() {
		t.Fatalf("HostElement 应复用同一节点而非新建 ButtonBase: hostID=%d wrappedID=%d", hostEl.ID(), wrappedEl.ID())
	}
	if got := countAccessByRole(tt, ui.RoleButton); got != 2 {
		t.Fatalf("树中应恰好存在 2 个按钮（零冗余 ButtonBase）, got=%d", got)
	}

	b := wrappedEl.Bounds()
	if math.Abs(float64(b.W-96)) > 1 || math.Abs(float64(b.H-32)) > 1 {
		t.Fatalf("HostElement 应正确应用 ClickableBox 尺寸样式: bounds=%+v", b)
	}

	// 悬停 800ms 确认未挂 Tooltip；MyGo beta.17（#4677）已将 Element.OnHover 改为链式叠加，
	// 无论是否附加外层悬停逻辑均保留宿主原有 OnHover。
	center := ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	tt.MoveTo(center)
	tt.Advance(800 * time.Millisecond)
	tt.Frame()
	if hostHoverCount == 0 {
		t.Fatal("悬停宿主按钮时应触发宿主原有的 OnHover 链")
	}
	info, ok := tt.AccessNamed("宿主操作")
	if !ok {
		t.Fatal("应保留宿主按钮原有 Label「宿主操作」")
	}
	if info.Description != "" {
		t.Fatalf("Tooltip 未配置时绝不应附加 Tooltip/Description, got=%q", info.Description)
	}

	// 点击复用节点：保留宿主原有 OnClick 回调。
	if err := tt.Click("宿主操作"); err != nil {
		t.Fatalf("点击宿主按钮失败: %v", err)
	}
	tt.Frame()
	if hostClicks != 1 {
		t.Fatalf("未传 spec.OnClick 时应保留宿主 OnClick, hostClicks=%d", hostClicks)
	}

	// 未传 spec.Disabled 时应保留宿主预设 Disabled(true)。
	disInfo, ok := tt.AccessNamed("宿主禁用")
	if !ok || !disInfo.Disabled {
		t.Fatalf("未传 spec.Disabled 时应保留宿主预设禁用态: ok=%v info=%+v", ok, disInfo)
	}
	_ = tt.Click("宿主禁用")
	tt.Frame()
	if disabledHostClicks != 0 {
		t.Fatalf("预设禁用的宿主按钮不应响应点击, disabledHostClicks=%d", disabledHostClicks)
	}
	assertCleanDiagnostics(t, tt)
}

func TestClickableBoxHostElementExplicitOnClickAndDisabledOverride(t *testing.T) {
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	disabledSig := ui.NewSignal(false)
	var hostEl, retEl ui.Element
	hostClicks := 0
	overrideClicks := 0

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Box().Style(s.Padding(12)).Children(func() {
			retEl = ClickableBox(ClickableBoxSpec{
				Key:      "host-override",
				Label:    func() string { return "覆写动作" },
				Tone:     ToneGhost,
				Width:    92,
				Height:   30,
				Disabled: disabledSig.Get,
				HostElement: func() ui.Element {
					hostEl = ui.ButtonBase().OnClick(func() { hostClicks++ })
					return hostEl
				},
				OnClick: func() { overrideClicks++ },
			})
		})
	}, 240, 100)
	defer tt.Close()
	tt.Frame()

	if !hostEl.Valid() || retEl.ID() != hostEl.ID() {
		t.Fatalf("应复用宿主节点: host=%d ret=%d", hostEl.ID(), retEl.ID())
	}
	if err := tt.Click("覆写动作"); err != nil {
		t.Fatalf("点击覆写动作失败: %v", err)
	}
	tt.Frame()
	if overrideClicks != 1 || hostClicks != 0 {
		t.Fatalf("显式 spec.OnClick 应接管点击回调: override=%d host=%d", overrideClicks, hostClicks)
	}

	disabledSig.Set(true)
	tt.Frame()
	_ = tt.Click("覆写动作")
	tt.Frame()
	if overrideClicks != 1 {
		t.Fatalf("Disabled=true 时应阻断显式 OnClick, override=%d", overrideClicks)
	}
	assertCleanDiagnostics(t, tt)
}

func TestClickableBoxHostElementIntegratesWithToastViewportBase(t *testing.T) {
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	var ctx *ui.Context
	var actionHostID, actionRetID uint64
	var closeHostID, closeRetID uint64
	actionTriggered := 0

	tt := ui.NewTester(func() {
		ctx = ui.Current()
		theme.Bind(palSig)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill))
		ui.ToastViewportBase(func(vp ui.Element) {
			vp.Style(s.Position(s.Absolute), s.Top(8), s.Left(8), s.Gap(8))
		}, func(tp ui.ToastParts) {
			tp.Root.Style(s.Direction(s.Horizontal), s.Padding(8), s.Gap(8), s.Align(s.Center))
			ui.Text(tp.Title).Style(s.FontSize(theme.FontControl))
			if tp.Action != "" {
				actionRet := ClickableBox(ClickableBoxSpec{
					Key:    "toast-act-" + tp.ID,
					Tone:   ToneActiveAccent,
					Radius: RadiusSM,
					Height: theme.HeightSM,
					Active: func() bool { return true },
					HostElement: func() ui.Element {
						el := tp.ActionButton()
						actionHostID = el.ID()
						return el
					},
					Padding: s.Padding(0, theme.Space8),
					Children: func(st InteractiveState) {
						Text(TextSpec{
							Value:      func() string { return tp.Action },
							Size:       SizeCaption,
							Color:      st.Fg,
							SingleLine: true,
						})
					},
				})
				actionRetID = actionRet.ID()
			}
			closeRet := ClickableBox(ClickableBoxSpec{
				Key:    "toast-close-" + tp.ID,
				Label:  func() string { return "关闭提示" },
				Tone:   ToneSubtle,
				Radius: RadiusSM,
				Width:  theme.HeightXS,
				Height: theme.HeightXS,
				HostElement: func() ui.Element {
					el := tp.CloseButton()
					closeHostID = el.ID()
					return el
				},
				Children: func(st InteractiveState) {
					Text(TextSpec{Value: func() string { return "×" }, Size: SizeCaption, Color: st.Fg})
				},
			})
			closeRetID = closeRet.ID()
		})
	}, 420, 160)
	defer tt.Close()
	tt.Frame()

	ctx.AddToast(ui.Toast{
		ID:       "t1",
		Title:    "导出完成",
		Action:   "查看文件",
		Timeout:  1500 * time.Millisecond,
		OnAction: func() { actionTriggered++ },
	})
	tt.Frame()

	if actionHostID == 0 || actionRetID != actionHostID {
		t.Fatalf("Toast ActionButton 应原样复用宿主节点: host=%d ret=%d", actionHostID, actionRetID)
	}
	if closeHostID == 0 || closeRetID != closeHostID {
		t.Fatalf("Toast CloseButton 应原样复用宿主节点: host=%d ret=%d", closeHostID, closeRetID)
	}
	if got := countAccessByRole(tt, ui.RoleButton); got != 2 {
		t.Fatalf("单条 Toast 内应仅有 2 个按钮（Action + Close）, got=%d", got)
	}

	// 悬停 Toast 按钮超过 Tooltip 延迟：严格不产生 Tooltip（Description 均为空）。
	actRect, ok := tt.Find("查看文件")
	if !ok {
		t.Fatal("应找到 Toast 动作按钮「查看文件」")
	}
	tt.MoveTo(ui.Point{X: actRect.X + actRect.W/2, Y: actRect.Y + actRect.H/2})
	tt.Advance(800 * time.Millisecond)
	tt.Frame()
	if actInfo, ok := tt.AccessNamed("查看文件"); !ok || actInfo.Description != "" {
		t.Fatalf("Toast ActionButton 严禁挂 Tooltip: ok=%v info=%+v", ok, actInfo)
	}
	if closeInfo, ok := tt.AccessNamed("关闭提示"); !ok || closeInfo.Description != "" {
		t.Fatalf("Toast CloseButton 严禁挂 Tooltip: ok=%v info=%+v", ok, closeInfo)
	}

	// 点击动作按钮：触发宿主 OnAction 且自动关闭 Toast。
	if err := tt.Click("查看文件"); err != nil {
		t.Fatalf("点击 Toast ActionButton 失败: %v", err)
	}
	tt.Frame()
	if actionTriggered != 1 {
		t.Fatalf("宿主 Toast ActionButton OnAction 未触发, count=%d", actionTriggered)
	}
	if tt.HasText("导出完成") {
		t.Fatal("点击 Toast ActionButton 后宿主应自动关闭该 Toast")
	}

	// 再发一条验证聚焦暂停定时器（宿主 OnFocus 未被破坏）及 CloseButton 关闭。
	ctx.AddToast(ui.Toast{
		ID:      "t2",
		Title:   "已保存配置",
		Timeout: 1200 * time.Millisecond,
	})
	tt.Frame()
	tt.MoveTo(ui.Point{X: 400, Y: 140})
	tt.KeyPress(0, ui.KeyTab)
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	if !tt.HasText("已保存配置") {
		t.Fatal("聚焦到宿主 CloseButton 时应保留宿主 OnFocus 暂停定时器，Toast 不应提前消失")
	}
	if err := tt.Click("关闭提示"); err != nil {
		t.Fatalf("点击 Toast CloseButton 失败: %v", err)
	}
	tt.Frame()
	if tt.HasText("已保存配置") {
		t.Fatal("点击宿主 CloseButton 后应关闭 Toast")
	}
	assertCleanDiagnostics(t, tt)
}

func TestClickableBoxHostElementNilOrInvalidFallsBackToButtonBase(t *testing.T) {
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	var fallbackEl ui.Element
	clicks := 0

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Box().Style(s.Padding(12)).Children(func() {
			fallbackEl = ClickableBox(ClickableBoxSpec{
				Key:         "fallback-btn",
				Label:       func() string { return "回退按钮" },
				Tone:        TonePrimary,
				Radius:      RadiusBtn,
				Width:       104,
				Height:      32,
				HostElement: func() ui.Element { return ui.Element{} },
				OnClick:     func() { clicks++ },
				Children: func(st InteractiveState) {
					Text(TextSpec{Value: func() string { return "回退按钮" }, Size: SizeControl, Color: st.Fg})
				},
			})
		})
	}, 240, 100)
	defer tt.Close()
	tt.Frame()

	if !fallbackEl.Valid() {
		t.Fatal("HostElement 返回无效元素时应自动回退内部 ui.ButtonBase()")
	}
	b := fallbackEl.Bounds()
	if math.Abs(float64(b.W-104)) > 1 || math.Abs(float64(b.H-32)) > 1 {
		t.Fatalf("回退 ButtonBase 尺寸样式异常: bounds=%+v", b)
	}
	if err := tt.Click("回退按钮"); err != nil || clicks != 1 {
		t.Fatalf("回退按钮点击失败: err=%v clicks=%d", err, clicks)
	}
	assertCleanDiagnostics(t, tt)
}

func TestClickableBoxExpandedAnchorAndFeedbackProfileGuardPressScale(t *testing.T) {
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	openSig := ui.NewSignal(false)
	feedbackSig := ui.NewSignal(motion.FeedbackStandard)
	var plainEl, hasExpandedEl, expandedEl ui.Element
	var hasExpandedInner, expandedInner ui.Element

	tt := ui.NewTester(func() {
		theme.Bind(palSig, motion.Attach(ui.NewMemo(func() motion.Profile {
			params := motion.Preset(motion.PresetClear)
			params.Feedback = feedbackSig.Get()
			return motion.Resolve(params, false)
		})))
		ui.Row().Style(s.Padding(20), s.Gap(16)).Children(func() {
			plainEl = ClickableBox(ClickableBoxSpec{
				Key:        "plain-press",
				Label:      func() string { return "普通按钮" },
				Tone:       ToneSoft,
				Radius:     RadiusBtn,
				Width:      120,
				Height:     32,
				PressScale: theme.PressScaleDown,
				OnClick:    func() {},
			})
			hasExpandedEl = ClickableBox(ClickableBoxSpec{
				Key:         "has-expanded-anchor",
				Label:       func() string { return "浮层锚点" },
				Tone:        ToneSoft,
				Radius:      RadiusBtn,
				Width:       120,
				Height:      32,
				PressScale:  theme.PressScaleDown,
				HasExpanded: true,
				OnClick:     func() {},
				Children: func(st InteractiveState) {
					hasExpandedInner = ui.Box().Style(s.Width(80), s.Height(16))
				},
			})
			expandedEl = ClickableBox(ClickableBoxSpec{
				Key:        "expanded-anchor",
				Label:      func() string { return "受控锚点" },
				Tone:       ToneSoft,
				Radius:     RadiusBtn,
				Width:      120,
				Height:     32,
				PressScale: theme.PressScaleDown,
				Expanded:   openSig.Get,
				OnClick:    func() { openSig.Set(!openSig.Peek()) },
				Children: func(st InteractiveState) {
					expandedInner = ui.Box().Style(s.Width(80), s.Height(16))
				},
			})
		})
	}, 460, 120)
	defer tt.Close()
	tt.Frame()

	holdAndMeasure := func(outer, inner ui.Element) (outerBase, outerHeld, innerBase, innerHeld ui.Rect) {
		outerBase = outer.Bounds()
		if inner.Valid() {
			innerBase = inner.Bounds()
		}
		pt := ui.Point{X: outerBase.X + outerBase.W/2, Y: outerBase.Y + outerBase.H/2}
		tt.Press(pt, 0)
		tt.Advance(64 * time.Millisecond)
		tt.Frame()
		outerHeld = outer.Bounds()
		if inner.Valid() {
			innerHeld = inner.Bounds()
		}
		tt.Release(pt)
		tt.Advance(320 * time.Millisecond)
		tt.Frame()
		return outerBase, outerHeld, innerBase, innerHeld
	}

	// 正向对照：普通按钮在 FeedbackStandard 下按压 64ms 产生弹性缩进。
	plainBase, plainHeld, _, _ := holdAndMeasure(plainEl, ui.Element{})
	if plainHeld.W >= plainBase.W-0.5 {
		t.Fatalf("普通按钮按压 64ms 应触发 PressScale 缩进：base=%+v held=%+v", plainBase, plainHeld)
	}

	// 核心不变量：带 HasExpanded 或 Expanded 的锚点由 ClickableBox 拆分为外层静止锚点壳 + 内层弹性缩放层，
	// 按压期间外层 Bounds 零收缩（防浮层抖动），同时内层视觉内容正常缩进保留弹性按压手感。
	hasBase, hasHeld, hasInBase, hasInHeld := holdAndMeasure(hasExpandedEl, hasExpandedInner)
	if math.Abs(float64(hasHeld.W-hasBase.W)) > 0.01 || math.Abs(float64(hasHeld.X-hasBase.X)) > 0.01 {
		t.Fatalf("HasExpanded 外层锚点按压期间不应收缩变形：base=%+v held=%+v", hasBase, hasHeld)
	}
	if hasInHeld.W >= hasInBase.W-0.5 {
		t.Fatalf("HasExpanded 内层视觉内容应保留按压弹性缩进：base=%+v held=%+v", hasInBase, hasInHeld)
	}

	expBase, expHeld, expInBase, expInHeld := holdAndMeasure(expandedEl, expandedInner)
	if math.Abs(float64(expHeld.W-expBase.W)) > 0.01 || math.Abs(float64(expHeld.X-expBase.X)) > 0.01 {
		t.Fatalf("Expanded 外层锚点按压期间不应收缩变形：base=%+v held=%+v", expBase, expHeld)
	}
	if expInHeld.W >= expInBase.W-0.5 {
		t.Fatalf("Expanded 内层视觉内容应保留按压弹性缩进：base=%+v held=%+v", expInBase, expInHeld)
	}

	// 全局反馈切为 FeedbackOff 后，普通按钮与锚点内层都不再缩放。
	feedbackSig.Set(motion.FeedbackOff)
	tt.Frame()
	offBase, offHeld, _, _ := holdAndMeasure(plainEl, ui.Element{})
	if math.Abs(float64(offHeld.W-offBase.W)) > 0.01 || math.Abs(float64(offHeld.X-offBase.X)) > 0.01 {
		t.Fatalf("FeedbackOff 模式下普通按钮按压不应缩放：base=%+v held=%+v", offBase, offHeld)
	}
	_, _, offInBase, offInHeld := holdAndMeasure(hasExpandedEl, hasExpandedInner)
	if math.Abs(float64(offInHeld.W-offInBase.W)) > 0.01 {
		t.Fatalf("FeedbackOff 模式下锚点内层按压也不应缩放：base=%+v held=%+v", offInBase, offInHeld)
	}
	assertCleanDiagnostics(t, tt)
}
