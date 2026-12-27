// popover_layout_and_menu_test.go 回归验证：
// 1) P0-#3 列边界约束与 MYGO/ui/layer.go:429-450 真实横向钳制一致（窗宽 1000、锚点 X=920、列右界 970 零 22px 溢出）；
// 2) 列与锚点纯位移变化（尺寸不变）经 AfterFrame 自动重算约束且稳态零空转；
// 3) RTL 镜像对齐与列约束；
// 4) BindMenuItem 删除 OnHover(nil) 后恢复 MyGo MenuBase 原生导航、滚动防抢焦与同项微移语义；
// 5) CommandMenu 稳定键 ForStore 原地更新行内容与索引迁移不重建外层列表。
package overlay

import (
	"fmt"
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestPopoverColumnClampCounterexampleNo22pxOverflow(t *testing.T) {
	// 精确数学反例校验：窗宽 1000、EdgeMargin=12、锚点 X=920 W=40、弹层宽 200、AlignStart、LTR。
	// MyGo 实际做横向钳制 max(min(920, 1000-12-200), 12) = 788（而非旧版翻转预测 760）。
	if got := predictAttachAlongAxis(920, 40, AlignStart, 200, 1000, PopoverEdgeMargin, false); got != 788 {
		t.Fatalf("LTR 横向钳制预测应为 788，实际 got=%.1f", got)
	}
	// RTL 下 AlignStart 镜像为 AlignEnd：v = 40+40-200 = -120 -> 钳制到 edge=12。
	if got := predictAttachAlongAxis(40, 40, AlignStart, 200, 1000, PopoverEdgeMargin, true); got != 12 {
		t.Fatalf("RTL 镜像 AlignStart->AlignEnd 钳制预测应为 12，实际 got=%.1f", got)
	}
	// RTL 下 AlignEnd 镜像为 AlignStart：v = 920 -> 钳制到 788。
	if got := predictAttachAlongAxis(920, 40, AlignEnd, 200, 1000, PopoverEdgeMargin, true); got != 788 {
		t.Fatalf("RTL 镜像 AlignEnd->AlignStart 钳制预测应为 788，实际 got=%.1f", got)
	}

	// 真实渲染反例校验：窗宽 1000、列范围 [500, 970]（列右界 970，内缩 4px 得 966）、锚点 X=920 W=40、浮层宽 200。
	// 旧预测会误判不修正导致 MyGo 画到 [788, 988] 溢出列右界 22px；修复后必须严格落在 [766, 966]。
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	open := ui.NewSignal(false)
	var colEl, anchorEl, cardEl ui.Element

	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(p.Shell))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Style(s.Width(500), s.Height(s.Fill))
			colEl = ui.Box().Key("clamp-col").Style(s.Width(470), s.Height(s.Fill)).Children(func() {
				// 锚点位于列内左偏 420px -> 窗口 X = 500 + 420 = 920。
				ui.Box().Style(s.Position(s.Absolute), s.Left(420), s.Top(60), s.Width(40), s.Height(28)).Ref(&anchorEl)
			})
		})
		Popover(PopoverSpec{
			Key:          "clamp-counterexample",
			Open:         open.Get,
			Anchor:       anchorEl,
			Column:       colEl,
			Placement:    PlacementBottom,
			Align:        AlignStart,
			Width:        200,
			MotionPreset: MotionInstant,
			Label:        func() string { return "列约束反例" },
			OnCard:       func(card ui.Element) { cardEl = card },
			Body: func(ui.Element) {
				MenuItem(MenuItemSpec{Key: "ce-1", Title: func() string { return "示例项" }})
			},
		})
	}, 1000, 480)
	defer tt.Close()

	tt.Frame()
	if colB := colEl.Bounds(); math.Abs(float64(colB.X-500)) > 0.5 || math.Abs(float64(colB.X+colB.W-970)) > 0.5 {
		t.Fatalf("测试夹具列边界不符预期 [500, 970]：got=%+v", colB)
	}
	if ancB := anchorEl.Bounds(); math.Abs(float64(ancB.X-920)) > 0.5 {
		t.Fatalf("测试夹具锚点 X 不符预期 920：got=%+v", ancB)
	}

	open.Set(true)
	tt.Frame()
	tt.Frame()

	got := cardEl.Bounds()
	rightEdge := got.X + got.W
	if rightEdge > 966.5 {
		t.Fatalf("浮层右缘溢出列边界（回归 22px 溢出 Bug！）：card=%+v right=%.1f want<=966.0", got, rightEdge)
	}
	if math.Abs(float64(got.X-766)) > 1.0 {
		t.Fatalf("浮层左缘应精准钳制在 766（970-4-200），got=%.1f (card=%+v)", got.X, got)
	}
	if tt.FrameRequested() {
		t.Fatal("列约束落定后不应持续请求额外帧")
	}
	assertNoReactiveIssues(t, tt)
}

func TestPopoverColumnClampFollowsPurePositionShift(t *testing.T) {
	// 验证列与锚点仅发生纯 X 位移（W/H 完全不变）时，AfterFrame 追踪到矩形变化并及时重算列约束。
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	leftSpacerW := ui.NewSignal(float32(500))
	var colEl, anchorEl, cardEl ui.Element

	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(p.Shell))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Style(s.Width(func() s.Length { return s.Px(leftSpacerW.Get()) }), s.Height(s.Fill))
			colEl = ui.Box().Key("shift-col").Style(s.Width(470), s.Height(s.Fill)).Children(func() {
				ui.Box().Style(s.Position(s.Absolute), s.Left(420), s.Top(60), s.Width(40), s.Height(28)).Ref(&anchorEl)
			})
		})
		Popover(PopoverSpec{
			Key:          "clamp-pure-shift",
			Anchor:       anchorEl,
			Column:       colEl,
			Placement:    PlacementBottom,
			Align:        AlignStart,
			Width:        200,
			MotionPreset: MotionInstant,
			Label:        func() string { return "纯位移列约束" },
			OnCard:       func(card ui.Element) { cardEl = card },
			Body: func(ui.Element) {
				MenuItem(MenuItemSpec{Key: "ps-1", Title: func() string { return "条目" }})
			},
		})
	}, 1000, 480)
	defer tt.Close()

	tt.Frame()
	tt.Frame()
	before := cardEl.Bounds()
	if before.X+before.W > 966.5 {
		t.Fatalf("初始列 [500,970] 浮层右缘应 <=966，got=%+v", before)
	}

	// 将左侧占位从 500 缩至 300：列与锚点宽高均不变，仅发生 -200px 纯平移（列变为 [300,770]，右内界 766）。
	leftSpacerW.Set(300)
	tt.Frame()
	tt.Frame()

	after := cardEl.Bounds()
	if after.X+after.W > 766.5 {
		t.Fatalf("列纯左移 200px 后浮层右缘应同步钳制在 766 内，got=%+v", after)
	}
	if math.Abs(float64(after.X-566)) > 1.0 {
		t.Fatalf("列纯左移后浮层左缘应为 566（770-4-200），got=%.1f (after=%+v)", after.X, after)
	}
	if tt.FrameRequested() {
		t.Fatal("纯位移重算落定后稳态不应继续申请帧")
	}
	assertNoReactiveIssues(t, tt)
}

func TestPopoverColumnClampRTLMirroring(t *testing.T) {
	// RTL 窗口下 AlignStart 镜像为 AlignEnd：锚点在列左侧 X=90（col=[50,520]）时 MyGo 放置并钳制到左缘 12，
	// 列约束按 RTL 预测把弹层右移回列左内界 54（50+4），不得越过列左边界。
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	open := ui.NewSignal(false)
	var colEl, anchorEl, cardEl ui.Element

	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(p.Shell))
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			colEl = ui.Box().Key("rtl-col").Style(s.Position(s.Absolute), s.Left(50), s.Top(0), s.Width(470), s.Height(s.Fill)).Children(func() {
				// 物理窗口坐标 X = 50 + 40 = 90，宽 40；RTL 下 AlignStart->AlignEnd 得 v=90+40-200=-70，MyGo 钳制到 12。
				ui.Box().Style(s.Position(s.Absolute), s.Left(40), s.Top(60), s.Width(40), s.Height(28)).Ref(&anchorEl)
			})
		})
		Popover(PopoverSpec{
			Key:          "clamp-rtl",
			Open:         open.Get,
			Anchor:       anchorEl,
			Column:       colEl,
			Placement:    PlacementBottom,
			Align:        AlignStart,
			Width:        200,
			MotionPreset: MotionInstant,
			Label:        func() string { return "RTL 列约束" },
			OnCard:       func(card ui.Element) { cardEl = card },
			Body: func(ui.Element) {
				MenuItem(MenuItemSpec{Key: "rtl-1", Title: func() string { return "RTL 条目" }})
			},
		})
	}, 1000, 480)
	defer tt.Close()

	tt.SetDirection(ui.RightToLeft)
	tt.Frame()

	open.Set(true)
	tt.Frame()
	tt.Frame()

	got := cardEl.Bounds()
	if got.X < 53.5 {
		t.Fatalf("RTL 下浮层左缘应被列左内界 54（50+4）约束，不得退回窗口左缘 12：got=%+v", got)
	}
	assertNoReactiveIssues(t, tt)
}

func TestBindMenuItemNativeNavAndSameItemMicroMove(t *testing.T) {
	// 验证 BindMenuItem 删去 OnHover(nil) 补丁后：
	// 1) 原生 MenuBase 悬停移动焦点并跳过禁用项；
	// 2) 方向键移动焦点触发原生 p.rest.hold：静止鼠标与同项微移均不误抢焦点，跨项移动立即恢复鼠标跟随；
	// 3) 键盘滚动列表（End）让不同条目滑到静止鼠标下方时，静止鼠标绝不抢走焦点。
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	open := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(p.Shell))
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20)).Children(func() {
			m := ui.MenuBase(open)
			m.Trigger.Key("mb-trig").Label("原生菜单").Style(s.Width(160), s.Height(30)).Children(func() {
				ui.Text("原生菜单")
			})
			m.Popup(func(panel ui.Element) {
				RenderMenuPopup(panel, MenuPopupSpec{
					Key:       "mb-pop",
					Anchor:    m.Trigger,
					Width:     180,
					MaxHeight: 96,
				}, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						for i := range 8 {
							title := fmt.Sprintf("条目 %d", i)
							BindMenuItem(m.Item(), MenuItemSpec{
								Key:      fmt.Sprintf("mb-item-%d", i),
								Title:    func() string { return title },
								Disabled: i == 2,
							})
						}
					})
				})
			}, MenuPopupPlacement(AlignStart, false))
		})
	}, 420, 320)
	defer tt.Close()
	tt.Frame()

	// 点击触发器展开菜单。
	if err := tt.Click("原生菜单"); err != nil {
		t.Fatalf("点击原生菜单触发器失败：%v", err)
	}
	tt.Frame()

	item0, ok0 := tt.AccessByRole(ui.RoleMenuItem, "条目 0")
	item1, ok1 := tt.AccessByRole(ui.RoleMenuItem, "条目 1")
	item2, ok2 := tt.AccessByRole(ui.RoleMenuItem, "条目 2")
	if !ok0 || !ok1 || !ok2 {
		t.Fatalf("未找到菜单项：ok0=%v ok1=%v ok2=%v", ok0, ok1, ok2)
	}

	// 1. 鼠标移到条目 0 -> 原生 OnHover 聚焦条目 0；移到禁用条目 2 不得获焦。
	pt0 := item0.Bounds.Center()
	tt.MoveTo(pt0)
	tt.Frame()
	if !tt.Focused("条目 0") {
		t.Fatal("悬停条目 0 后原生 OnHover 应聚焦条目 0")
	}
	tt.MoveTo(item2.Bounds.Center())
	tt.Frame()
	if tt.Focused("条目 2") {
		t.Fatal("悬停禁用条目 2 不得获焦")
	}
	tt.MoveTo(pt0)
	tt.Frame()
	if !tt.Focused("条目 0") {
		t.Fatal("移回条目 0 后应重新聚焦条目 0")
	}

	// 2. 按 Down 键焦点移至条目 1（原生 p.rest.hold 生效），随后在条目 0 内部微移 3px：
	// MyGo 原生 moveHover 在同节点内不重发 OnHover，焦点保持在条目 1，不因微小手抖抢焦。
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if !tt.Focused("条目 1") {
		t.Fatal("按 Down 后焦点应移至条目 1")
	}
	tt.MoveTo(ui.Point{X: pt0.X + 3, Y: pt0.Y})
	tt.Frame()
	if !tt.Focused("条目 1") {
		t.Fatal("同项微移期间原生 MenuBase 不应重发 OnHover 抢回焦点，焦点应保持在条目 1")
	}

	// 3. 鼠标跨项移到条目 1 -> 再移到条目 0，原生 OnHover + p.rest.moved 立即恢复焦点跟随。
	tt.MoveTo(item1.Bounds.Center())
	tt.Frame()
	tt.MoveTo(pt0)
	tt.Frame()
	if !tt.Focused("条目 0") {
		t.Fatal("鼠标跨项回到条目 0 后应立即聚焦条目 0")
	}

	// 4. 鼠标保持在条目 0 位置不动，按 End 键滚动到底部聚焦条目 7：滚动后静止鼠标下的新条目不得抢焦。
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	if !tt.Focused("条目 7") {
		t.Fatal("按 End 键滚到底部后焦点应稳留在条目 7，不得被静止鼠标下的条目抢焦")
	}

	assertNoReactiveIssues(t, tt)
}

func TestCommandMenuForStoreInPlaceRowUpdate(t *testing.T) {
	// 验证 CommandMenu 通过 ui.ForStore 稳定键更新：变更行说明与重排索引时，
	// 既有行在原地更新文本与 Active 索引，不重建 Popover 卡片。
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	itemsSig := ui.NewSignalFunc([]CommandMenuItem{
		{Key: "a", Prefix: "/", Name: "alpha", Title: "/alpha", Description: "初版说明", Icon: icons.Terminal},
		{Key: "b", Prefix: "/", Name: "beta", Title: "/beta", Description: "次项说明", Icon: icons.Sparkles},
	}, nil)
	activeSig := ui.NewSignal(0)
	var anchor ui.Element
	cardMounts := 0
	picked := -1

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20)).Children(func() {
			ui.Spacer()
			ui.ButtonBase().Key("cm-upd-anchor").Style(s.Width(320), s.Height(36)).Label("输入框").Ref(&anchor)
		})
		CommandMenu(CommandMenuSpec{
			Key:       "cm-forstore-upd",
			Anchor:    anchor,
			WidthMode: WidthMatchAnchor,
			Label:     func() string { return "命令" },
			Items:     itemsSig.Get,
			Active:    activeSig.Get,
			OnCard:    func(ui.Element) { cardMounts++ },
			OnSelect:  func(idx int) { picked = idx },
		})
	}, 480, 320)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("初版说明") {
		t.Fatalf("初始行说明未渲染，texts=%q", tt.Texts())
	}

	// 过滤掉首项 "a"，仅留 "b" 并原地更新其说明与来源，索引由 1 迁移为 0。
	itemsSig.Set([]CommandMenuItem{
		{Key: "b", Prefix: "/", Name: "beta", Title: "/beta", Description: "更新后说明", Source: "项目", Icon: icons.Sparkles},
	})
	tt.Frame()
	if cardMounts != 1 {
		t.Fatalf("稳定键行更新不得重建 Popover 卡片：cardMounts=%d", cardMounts)
	}
	if !tt.HasText("更新后说明") || !tt.HasText("项目") || tt.HasText("初版说明") {
		t.Fatalf("ForStore 行原地更新结果异常，texts=%q", tt.Texts())
	}
	if err := tt.Click("/beta"); err != nil {
		t.Fatalf("点击迁移索引后的 /beta 失败：%v", err)
	}
	tt.Frame()
	if picked != 0 {
		t.Fatalf("迁移索引后点击 /beta 应回调 idx=0，实际 got=%d", picked)
	}
	assertNoReactiveIssues(t, tt)
}

func TestPopoverColumnClampMatchesWebViewCovers(t *testing.T) {
	t.Run("ltr_negative_shift", func(t *testing.T) {
		p := theme.Compute(false, theme.AccentBlue, 0.5)
		p.Reduced = true
		open := ui.NewSignal(false)
		page := &ui.TestWebView{}
		var colEl, anchorEl, cardEl ui.Element

		tt := ui.NewTester(func() {
			c := ui.Current()
			theme.Bind(theme.StaticReader(p))
			c.Root().Style(s.Background(p.Shell))
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.WebView(page).Key("clamp-wv-ltr").Style(
					s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				)
				ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					ui.Box().Style(s.Width(500), s.Height(s.Fill))
					colEl = ui.Box().Key("clamp-wv-col").Style(s.Width(470), s.Height(s.Fill)).Children(func() {
						ui.Box().Style(s.Position(s.Absolute), s.Left(420), s.Top(60), s.Width(40), s.Height(28)).Ref(&anchorEl)
					})
				})
			})
			Popover(PopoverSpec{
				Key:          "clamp-wv-pop-ltr",
				Open:         open.Get,
				Anchor:       anchorEl,
				Column:       colEl,
				Placement:    PlacementBottom,
				Align:        AlignStart,
				Width:        200,
				MotionPreset: MotionInstant,
				Label:        func() string { return "列约束 LTR 遮挡" },
				OnCard:       func(card ui.Element) { cardEl = card },
				Body: func(ui.Element) {
					MenuItem(MenuItemSpec{Key: "wv-ce-1", Title: func() string { return "示例项" }})
				},
			})
		}, 1000, 480)
		defer tt.Close()

		tt.Frame()
		open.Set(true)
		tt.Frame()
		tt.Frame()

		got := cardEl.Bounds()
		if math.Abs(float64(got.X-766)) > 1.0 || math.Abs(float64(got.X+got.W-966)) > 1.0 {
			t.Fatalf("LTR 视觉边界应为 [766, 966]，got=%+v", got)
		}
		midY := got.Y + got.H/2
		// X=775 位于视觉卡片 [766, 966] 内但位于布局 [788, 988] 外，必须被浮层遮挡。
		if wv := tt.WebViewAt(ui.Point{X: 775, Y: midY}); wv == page {
			t.Fatalf("LTR 视觉区内 X=775 (y=%.1f) 应被浮层遮挡，但穿透到了 WebView", midY)
		}
		// X=980 位于陈旧布局 [788, 988] 内但位于视觉卡片 [766, 966] 外，必须透传给底层 WebView。
		if wv := tt.WebViewAt(ui.Point{X: 980, Y: midY}); wv != page {
			t.Fatalf("LTR 视觉区外 X=980 (y=%.1f) 应透传给底层 WebView，got=%v", midY, wv)
		}
		assertNoReactiveIssues(t, tt)
	})

	t.Run("rtl_positive_shift", func(t *testing.T) {
		p := theme.Compute(false, theme.AccentBlue, 0.5)
		p.Reduced = true
		open := ui.NewSignal(false)
		page := &ui.TestWebView{}
		var colEl, anchorEl, cardEl ui.Element

		tt := ui.NewTester(func() {
			c := ui.Current()
			theme.Bind(theme.StaticReader(p))
			c.Root().Style(s.Background(p.Shell))
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.WebView(page).Key("clamp-wv-rtl").Style(
					s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				)
				colEl = ui.Box().Key("clamp-wv-rtl-col").Style(
					s.Position(s.Absolute), s.Left(50), s.Top(0), s.Width(470), s.Height(s.Fill),
				).Children(func() {
					ui.Box().Style(s.Position(s.Absolute), s.Left(40), s.Top(60), s.Width(40), s.Height(28)).Ref(&anchorEl)
				})
			})
			Popover(PopoverSpec{
				Key:          "clamp-wv-pop-rtl",
				Open:         open.Get,
				Anchor:       anchorEl,
				Column:       colEl,
				Placement:    PlacementBottom,
				Align:        AlignStart,
				Width:        200,
				MotionPreset: MotionInstant,
				Label:        func() string { return "列约束 RTL 遮挡" },
				OnCard:       func(card ui.Element) { cardEl = card },
				Body: func(ui.Element) {
					MenuItem(MenuItemSpec{Key: "wv-rtl-1", Title: func() string { return "RTL 示例项" }})
				},
			})
		}, 1000, 480)
		defer tt.Close()

		tt.SetDirection(ui.RightToLeft)
		tt.Frame()
		open.Set(true)
		tt.Frame()
		tt.Frame()

		got := cardEl.Bounds()
		if math.Abs(float64(got.X-54)) > 1.0 || math.Abs(float64(got.X+got.W-254)) > 1.0 {
			t.Fatalf("RTL 视觉边界应为 [54, 254]，got=%+v", got)
		}
		midY := got.Y + got.H/2
		// X=240 位于视觉卡片 [54, 254] 内但位于布局 [12, 212] 外，必须被浮层遮挡。
		if wv := tt.WebViewAt(ui.Point{X: 240, Y: midY}); wv == page {
			t.Fatalf("RTL 视觉区内 X=240 (y=%.1f) 应被浮层遮挡，但穿透到了 WebView", midY)
		}
		// X=30 位于陈旧布局 [12, 212] 内但位于视觉卡片 [54, 254] 外，必须透传给底层 WebView。
		if wv := tt.WebViewAt(ui.Point{X: 30, Y: midY}); wv != page {
			t.Fatalf("RTL 视觉区外 X=30 (y=%.1f) 应透传给底层 WebView，got=%v", midY, wv)
		}
		assertNoReactiveIssues(t, tt)
	})
}

func TestCommandMenuForStoreCollisionFreeKeysAndReorderClick(t *testing.T) {
	cases := []struct {
		name      string
		thirdKey  string
		thirdName string
	}{
		{name: "hash1_collision", thirdKey: "x#1", thirdName: "literal-hash-1"},
		{name: "hash2_collision", thirdKey: "x#2", thirdName: "literal-hash-2"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := theme.Compute(false, theme.AccentBlue, 0.5)
			p.Reduced = true
			itemsSig := ui.NewSignalFunc([]CommandMenuItem{
				{Key: "x", Prefix: "/", Name: "first-x", Title: "/first-x", Description: "第一项"},
				{Key: "x", Prefix: "/", Name: "second-x", Title: "/second-x", Description: "第二项"},
				{Key: tc.thirdKey, Prefix: "/", Name: tc.thirdName, Title: "/" + tc.thirdName, Description: "带井号项"},
			}, nil)
			activeSig := ui.NewSignal(0)
			var anchor ui.Element
			picked := -1

			tt := ui.NewTester(func() {
				theme.Bind(theme.StaticReader(p))
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20)).Children(func() {
					ui.Spacer()
					ui.ButtonBase().Key("cm-col-anchor").Style(s.Width(320), s.Height(36)).Label("输入框").Ref(&anchor)
				})
				CommandMenu(CommandMenuSpec{
					Key:       "cm-col-" + tc.name,
					Anchor:    anchor,
					WidthMode: WidthMatchAnchor,
					Label:     func() string { return "无碰撞命令菜单" },
					Items:     itemsSig.Get,
					Active:    activeSig.Get,
					OnSelect:  func(idx int) { picked = idx },
				})
			}, 480, 320)
			defer tt.Close()
			tt.Frame()

			for _, want := range []string{"第一项", "第二项", "带井号项"} {
				if !tt.HasText(want) {
					t.Fatalf("三行项均应完整可见，缺少 %q，texts=%q", want, tt.Texts())
				}
			}

			// 验证初始顺序下点击三行分别命中精准索引 0, 1, 2。
			for wantIdx, lbl := range []string{"/first-x", "/second-x", "/" + tc.thirdName} {
				picked = -1
				if err := tt.Click(lbl); err != nil {
					t.Fatalf("点击 %q 失败：%v", lbl, err)
				}
				tt.Frame()
				if picked != wantIdx {
					t.Fatalf("初始顺序点击 %q 应返回 idx=%d，got=%d", lbl, wantIdx, picked)
				}
			}

			// 重排顺序：将带井号项移至首位并调换两个 x 项，验证仍全部渲染且点击回调指向新索引。
			itemsSig.Set([]CommandMenuItem{
				{Key: tc.thirdKey, Prefix: "/", Name: tc.thirdName, Title: "/" + tc.thirdName, Description: "带井号项"},
				{Key: "x", Prefix: "/", Name: "second-x", Title: "/second-x", Description: "第二项"},
				{Key: "x", Prefix: "/", Name: "first-x", Title: "/first-x", Description: "第一项"},
			})
			tt.Frame()
			for _, want := range []string{"第一项", "第二项", "带井号项"} {
				if !tt.HasText(want) {
					t.Fatalf("重排后三行项均应完整可见，缺少 %q，texts=%q", want, tt.Texts())
				}
			}
			for wantIdx, lbl := range []string{"/" + tc.thirdName, "/second-x", "/first-x"} {
				picked = -1
				if err := tt.Click(lbl); err != nil {
					t.Fatalf("重排后点击 %q 失败：%v", lbl, err)
				}
				tt.Frame()
				if picked != wantIdx {
					t.Fatalf("重排后点击 %q 应返回 idx=%d，got=%d", lbl, wantIdx, picked)
				}
			}
			assertNoReactiveIssues(t, tt)
		})
	}
}
