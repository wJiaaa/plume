package overlay

import (
	"bytes"
	"fmt"
	"image/color"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func sampleCommandMenuItems() []CommandMenuItem {
	return []CommandMenuItem{
		{
			Key:         "cmd-clear",
			GroupKey:    "builtin",
			Group:       "命令",
			Prefix:      "/",
			Name:        "clear",
			Title:       "/clear",
			Description: "开始新对话",
			Icon:        icons.Eraser,
		},
		{
			Key:         "cmd-compact",
			GroupKey:    "builtin",
			Group:       "命令",
			Prefix:      "/",
			Name:        "compact",
			Title:       "/compact",
			ArgHint:     "[关注重点]",
			Description: "压缩当前上下文",
			Icon:        icons.Minimize2,
		},
		{
			Key:         "cmd-git-commit",
			GroupKey:    "custom",
			Group:       "自定义命令",
			Prefix:      "/",
			Name:        "git:commit",
			Title:       "/git:commit",
			ArgHint:     "[scope]",
			Description: "生成规范提交信息",
			Source:      "项目",
			Icon:        icons.Terminal,
		},
		{
			Key:         "cmd-mcp-pr",
			GroupKey:    "mcp",
			Group:       "MCP",
			Prefix:      "/",
			Name:        "mcp:github:pr",
			Title:       "/mcp:github:pr",
			Description: "总结拉取请求变更",
			Source:      "github",
			Icon:        icons.Plug,
		},
		{
			Key:         "cmd-plan",
			GroupKey:    "builtin",
			Group:       "命令",
			Prefix:      "/",
			Name:        "plan",
			Title:       "/plan",
			ArgHint:     "[要规划的任务]",
			Description: "先规划 plan 方案再执行",
			Icon:        icons.ListChecks,
		},
	}
}

func TestCommandMenuMinimalSingleLineAndMatchAnchor(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	items := sampleCommandMenuItems()
	var anchor ui.Element
	anchorW := ui.NewSignal(float32(620))

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24)).Children(func() {
			ui.Spacer()
			ui.ButtonBase().Key("composer-anchor").Style(
				s.Width(func() s.Length { return s.Px(anchorW.Get()) }), s.Height(48),
			).Label("输入框").Ref(&anchor)
		})
		theme.With(p, func() {
			CommandMenu(CommandMenuSpec{
				Key:         "test-cmd-menu",
				Anchor:      anchor,
				WidthMode:   WidthMatchAnchor,
				HeaderTitle: "命令",
				FooterHints: "↑↓ 选择 · Tab/Enter 确认",
				ShowGroups:  true,
				Items:       func() []CommandMenuItem { return items },
				Active:      func() int { return 0 },
			})
		})
	}, 800, 520)

	tester.Frame()
	tester.Advance(250 * time.Millisecond)
	tester.Frame()

	// 1. 宽度严格齐平锚点（620px），零冗余顶栏/底栏/分组标题/方括号参数占位。
	menuInfo, ok := tester.AccessByRole(ui.RoleMenu, "命令")
	if !ok {
		t.Fatalf("找不到命令菜单 RoleMenu，texts=%q", tester.Texts())
	}
	if math.Abs(float64(menuInfo.Bounds.W-620)) > 1.5 {
		t.Fatalf("WidthMatchAnchor 菜单宽度应与输入框 620px 齐平，got=%.1f", menuInfo.Bounds.W)
	}
	for _, forbidden := range []string{"↑↓", "选择", "Tab", "↵", "Esc", "自定义命令", "MCP", "[关注重点]", "[要规划的任务]", "[scope]"} {
		if tester.HasText(forbidden) {
			t.Fatalf("极简命令菜单不应再渲染冗余元素 %q，texts=%q", forbidden, tester.Texts())
		}
	}
	// 无障碍标签保留在 RoleMenu 上，但正文不再渲染「命令」顶栏文本节点。
	for _, node := range tester.AccessAll() {
		if node.Role == ui.RoleText && node.Name == "命令" {
			t.Fatalf("极简命令菜单不应再渲染顶栏「命令」文本节点，texts=%q", tester.Texts())
		}
	}

	// 2. 统一 34px 单行密度与满宽通栏选中条（零左右缩进盒套盒），自然紧凑排布，来源标签右对齐可见。
	rowClear, ok := tester.AccessByRole(ui.RoleMenuItem, "/clear")
	if !ok || math.Abs(float64(rowClear.Bounds.H-CommandMenuSingleRowH)) > 1.5 {
		t.Fatalf("单行高度应固定为 %.0f，ok=%v bounds=%+v", CommandMenuSingleRowH, ok, rowClear.Bounds)
	}
	if leftInset := rowClear.Bounds.X - menuInfo.Bounds.X; leftInset > 1.5 {
		t.Fatalf("通栏菜单行不应存在左缩进盒套盒（<=1.5px 边框宽），got leftInset=%.1f (menu=%+v row=%+v)", leftInset, menuInfo.Bounds, rowClear.Bounds)
	}
	if rightInset := (menuInfo.Bounds.X + menuInfo.Bounds.W) - (rowClear.Bounds.X + rowClear.Bounds.W); rightInset > 1.5 {
		t.Fatalf("通栏菜单行不应存在右缩进盒套盒（<=1.5px 边框宽），got rightInset=%.1f (menu=%+v row=%+v)", rightInset, menuInfo.Bounds, rowClear.Bounds)
	}
	// 选中行左右内边缘像素应与行内浅灰高亮底色一致（无圆角内盒或两侧白边缝）。
	imgFull := tester.Image()
	midY := int(rowClear.Bounds.Y + rowClear.Bounds.H/2)
	activeCenter := sampleCmdMenuStripe(imgFull, rowClear.Bounds)
	leftEdgePx := imgFull.RGBAAt(int(rowClear.Bounds.X)+1, midY)
	rightEdgePx := imgFull.RGBAAt(int(rowClear.Bounds.X+rowClear.Bounds.W)-2, midY)
	if cmdMenuColorDiff(leftEdgePx, activeCenter) > 4 || cmdMenuColorDiff(rightEdgePx, activeCenter) > 4 {
		t.Fatalf("通栏选中条左右边缘应贴边满宽无圆角留白：center=%v leftEdge=%v rightEdge=%v", activeCenter, leftEdgePx, rightEdgePx)
	}
	cmd1, okC1 := tester.Find("/clear")
	desc1, okD1 := tester.Find("开始新对话")
	_, okC4 := tester.Find("/mcp:github:pr")
	desc4, okD4 := tester.Find("总结拉取请求变更")
	if !okC1 || !okD1 || !okC4 || !okD4 {
		t.Fatalf("找不到命令或说明节点：okC1=%v okD1=%v okC4=%v okD4=%v texts=%q", okC1, okD1, okC4, okD4, tester.Texts())
	}
	if math.Abs(float64((desc1.Y+desc1.H/2)-(cmd1.Y+cmd1.H/2))) > 3 || desc1.X <= cmd1.X {
		t.Fatalf("说明应与命令同行且在其右侧：cmd=%+v desc=%+v", cmd1, desc1)
	}
	if gap := desc1.X - (cmd1.X + cmd1.W); gap > 24 {
		t.Fatalf("短命令名后应自然紧凑排布（间距<=24px），实际 gap=%.1f (cmd=%+v desc=%+v)", gap, cmd1, desc1)
	}
	if desc1.X >= desc4.X {
		t.Fatalf("自然紧凑流式排布下短命令描述起点(%.1f)应早于长命令描述起点(%.1f)", desc1.X, desc4.X)
	}
	if !tester.HasText("项目") || !tester.HasText("github") {
		t.Fatalf("自定义与 MCP 命令应保留右对齐来源标签，texts=%q", tester.Texts())
	}

	// 3. 窄窗格（380px < 460px）同样保持 34px 清爽单行，不再退化为 48px 双行大块。
	anchorW.Set(380)
	tester.Resize(440, 520)
	tester.Frame()
	tester.Frame()
	rowNarrow, ok := tester.AccessByRole(ui.RoleMenuItem, "/clear")
	if !ok || math.Abs(float64(rowNarrow.Bounds.H-CommandMenuSingleRowH)) > 1.5 {
		t.Fatalf("窄窗格仍应保持 %.0f 单行高度，ok=%v bounds=%+v", CommandMenuSingleRowH, ok, rowNarrow.Bounds)
	}
	cmdN, okCN := tester.Find("/compact")
	descN, okDN := tester.Find("压缩当前上下文")
	if !okCN || !okDN || math.Abs(float64((descN.Y+descN.H/2)-(cmdN.Y+cmdN.H/2))) > 3 {
		t.Fatalf("窄窗格仍应保持单行同行排布：cmd=%+v desc=%+v", cmdN, descN)
	}
	assertNoReactiveIssues(t, tester)
}

func TestCommandMenuKeywordHighlightAndInteraction(t *testing.T) {
	// 1. 纯算法校验大小写不敏感、多处命中与 UTF-8 中英混排安全切分。
	segs, matched := matchHighlightSegments("先规划 Plan 与 plan 步骤", "plan")
	if !matched || len(segs) != 5 {
		t.Fatalf("应命中 2 处 plan 并切分为 5 段，got matched=%v segs=%+v", matched, segs)
	}
	if segs[1].text != "Plan" || !segs[1].matched || segs[3].text != "plan" || !segs[3].matched {
		t.Fatalf("高亮段内容不符：%+v", segs)
	}

	// 2. 真实渲染验证：Query="plan" 时命令名与描述区域均出现主题蓝像素，点击触发 OnSelect。
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true
	planItem := sampleCommandMenuItems()[4]
	itemsSig := ui.NewSignalFunc([]CommandMenuItem{planItem}, func(a, b []CommandMenuItem) bool { return false })
	querySig := ui.NewSignal("plan")
	activeSig := ui.NewSignal(0)
	selected := -1
	var anchor ui.Element

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24)).Children(func() {
			ui.Spacer()
			ui.ButtonBase().Key("composer-anchor").Style(s.Width(s.Fill), s.Height(48)).Label("输入框").Ref(&anchor)
		})
		theme.With(p, func() {
			CommandMenu(CommandMenuSpec{
				Key:       "test-cmd-hl",
				Anchor:    anchor,
				WidthMode: WidthMatchAnchor,
				Label:     func() string { return "命令" },
				Items:     itemsSig.Get,
				Query:     querySig.Get,
				Active:    activeSig.Get,
				OnSelect:  func(idx int) { selected = idx },
			})
		})
	}, 720, 420)

	tester.Frame()
	tester.Frame()

	rowPlan, ok := tester.AccessByRole(ui.RoleMenuItem, "/plan")
	if !ok {
		t.Fatalf("找不到 /plan 菜单项，texts=%q", tester.Texts())
	}
	img := tester.Image()
	bluePixels := 0
	for y := max(img.Bounds().Min.Y, int(rowPlan.Bounds.Y)); y < min(img.Bounds().Max.Y, int(rowPlan.Bounds.Y+rowPlan.Bounds.H)); y++ {
		for x := max(img.Bounds().Min.X, int(rowPlan.Bounds.X)); x < min(img.Bounds().Max.X, int(rowPlan.Bounds.X+rowPlan.Bounds.W)); x++ {
			px := img.RGBAAt(x, y)
			if int(px.B)-int(px.R) > 60 && px.B > 170 {
				bluePixels++
			}
		}
	}
	if bluePixels < 12 {
		t.Fatalf("Query=\"plan\" 应在命令名与描述中渲染主题蓝高亮像素（>=12），实际=%d", bluePixels)
	}

	if err := tester.Click("/plan"); err != nil {
		t.Fatalf("点击 /plan 失败：%v", err)
	}
	tester.Frame()
	if selected != 0 {
		t.Fatalf("点击 /plan 应触发 OnSelect(0)，实际=%d", selected)
	}
	assertNoReactiveIssues(t, tester)
}

func TestCommandMenuScrollAndHoverNoRemount(t *testing.T) {
	// P0 Bug #020A 核心防回归：长列表滚到中段后连续 20 次 Hover 与键盘切项，
	// Popover/NativeScroll 挂载实例数严格 == 1、滚动偏移 0 弹顶、Active 精准切换。
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true
	items := make([]CommandMenuItem, 16)
	for i := range items {
		items[i] = CommandMenuItem{
			Key:         fmt.Sprintf("cmd-%02d", i),
			Prefix:      "/",
			Name:        fmt.Sprintf("cmd%02d", i),
			Title:       fmt.Sprintf("/cmd%02d", i),
			Description: fmt.Sprintf("命令描述 %02d", i),
			Icon:        icons.Terminal,
		}
	}
	itemsSig := ui.NewSignalFunc(items, func(a, b []CommandMenuItem) bool { return len(a) == len(b) })
	querySig := ui.NewSignal("")
	activeSig := ui.NewSignal(0)
	scrollState := ui.NewScrollState()
	popoverMounts := 0
	var anchor ui.Element

	tt := ui.NewTester(func() {
		gate := NewPointerHoverGate()
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24)).Children(func() {
			ui.Spacer()
			ui.ButtonBase().Key("composer-anchor").Style(s.Width(s.Fill), s.Height(48)).Label("输入框").Ref(&anchor)
		})
		theme.With(p, func() {
			CommandMenu(CommandMenuSpec{
				Key:         "test-cmd-scroll-stable",
				Anchor:      anchor,
				WidthMode:   WidthMatchAnchor,
				Label:       func() string { return "命令" },
				Items:       itemsSig.Get,
				Query:       querySig.Get,
				Active:      activeSig.Get,
				ScrollState: scrollState,
				PointerGate: gate,
				OnCard:      func(ui.Element) { popoverMounts++ },
				OnHover: func(idx int) {
					gate.MarkPointerSelect(idx)
					activeSig.Set(idx)
				},
			})
		})
	}, 720, 520)

	tt.Frame()
	tt.Frame()
	if popoverMounts != 1 {
		t.Fatalf("打开命令菜单后 Popover 挂载实例数应为 1，got=%d", popoverMounts)
	}

	// 向下滚动到中段（露出 /cmd04../cmd10），校验滚动偏移稳定生效。
	scrollState.ScrollTo(0, 140)
	tt.Frame()
	tt.Frame()
	wantScrollY := scrollState.Y()
	if wantScrollY < 100 {
		t.Fatalf("长列表应允许向下滚动至中段（>=100），实际 ScrollY=%.1f MaxY=%.1f", wantScrollY, scrollState.MaxY())
	}

	// 在可视区域内的行之间连续触发 20 次鼠标移动 Hover 切换。
	targets := []int{5, 6, 7, 8, 9}
	rects := make(map[int]ui.Rect, len(targets))
	for _, idx := range targets {
		info, ok := tt.AccessByRole(ui.RoleMenuItem, fmt.Sprintf("/cmd%02d", idx))
		if !ok {
			t.Fatalf("滚动后找不到可见项 /cmd%02d", idx)
		}
		rects[idx] = info.Bounds
	}
	for step := range 20 {
		idx := targets[step%len(targets)]
		pt := rects[idx].Center()
		pt.X += float32((step % 3) * 5) // 每次保证真实位移 >= 2px
		tt.MoveTo(pt)
		tt.Frame()
		if activeSig.Peek() != idx {
			t.Fatalf("第 %d 次 Hover 后 Active 应为 %d，got=%d", step, idx, activeSig.Peek())
		}
		if math.Abs(float64(scrollState.Y()-wantScrollY)) > 0.5 {
			t.Fatalf("第 %d 次 Hover 后 ScrollY 发生弹顶漂移：want=%.1f got=%.1f", step, wantScrollY, scrollState.Y())
		}
		if popoverMounts != 1 {
			t.Fatalf("第 %d 次 Hover 导致 Popover 被重建！popoverMounts=%d", step, popoverMounts)
		}
	}

	// 验证高亮条颜色准确落在当前选中行且非选中行透明无双亮。
	img := tt.Image()
	lastIdx := targets[19%len(targets)]
	otherIdx := targets[0]
	bgActive := sampleCmdMenuStripe(img, rects[lastIdx])
	bgIdle := sampleCmdMenuStripe(img, rects[otherIdx])
	if cmdMenuColorDiff(bgActive, bgIdle) < 8 {
		t.Fatalf("选中行 %d (%v) 应明显区别于未选中行 %d (%v)", lastIdx, bgActive, otherIdx, bgIdle)
	}
	assertNoReactiveIssues(t, tt)
}

func TestCommandMenuActiveScrollY(t *testing.T) {
	items := make([]CommandMenuItem, 12)
	for i := range items {
		items[i] = CommandMenuItem{Prefix: "/", Name: fmt.Sprintf("cmd%d", i)}
	}
	viewH := float32(140) // 约可完整容纳 4 行（4 * 34 = 136）
	if got := CommandMenuActiveScrollY(items, 3, false, false, "", viewH, 0); got != 0 {
		t.Fatalf("item 3 仍在视口内应保持 Y=0，got=%.1f", got)
	}
	// item 4: bot = 5 * 34 = 170 -> scrollY = 170 - 140 = 30
	y4 := CommandMenuActiveScrollY(items, 4, false, false, "", viewH, 0)
	if y4 != 30 {
		t.Fatalf("item 4 向下滚动目标应为 30，got=%.1f", y4)
	}
	// item 8: bot = 9 * 34 = 306 -> scrollY = 306 - 140 = 166
	y8 := CommandMenuActiveScrollY(items, 8, false, false, "", viewH, y4)
	if y8 != 166 {
		t.Fatalf("item 8 向下滚动目标应为 166，got=%.1f", y8)
	}
	// 从 y8=166 向上回到 item 4: top = 4 * 34 = 136 < 166 -> scrollY = 136
	if got := CommandMenuActiveScrollY(items, 4, false, false, "", viewH, y8); got != 136 {
		t.Fatalf("向上回到 item 4 应滚到 136，got=%.1f", got)
	}
	// 回到 item 0 归零
	if got := CommandMenuActiveScrollY(items, 0, false, false, "", viewH, 136); got != 0 {
		t.Fatalf("回到 item 0 应滚回 0，got=%.1f", got)
	}
}

func TestCommandMenuLightAndDarkRenderSanity(t *testing.T) {
	items := sampleCommandMenuItems()
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			p := theme.Compute(dark, s.Hex("#339cff"), 0.5)
			var anchor ui.Element
			open := ui.NewSignal(false)

			tester := ui.NewTester(func() {
				c := ui.Current()
				c.Root().Style(s.Background(p.Shell))
				ui.Column().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24)).Children(func() {
					ui.Spacer()
					ui.ButtonBase().Key("composer-anchor").Style(s.Width(s.Fill), s.Height(48)).Label("输入框").Ref(&anchor)
				})
				ui.Show(open, func() {
					theme.With(p, func() {
						CommandMenu(CommandMenuSpec{
							Key:       "sanity-cmd-menu",
							Anchor:    anchor,
							WidthMode: WidthMatchAnchor,
							Label:     func() string { return "命令" },
							Items:     func() []CommandMenuItem { return items },
							Active:    func() int { return 1 },
							OnClose:   func() { open.Set(false) },
						})
					})
				})
			}, 760, 520)
			tester.SetDark(dark)
			tester.Frame()
			basePix := bytes.Clone(tester.Image().Pix)

			open.Set(true)
			tester.Frame()
			tester.Advance(250 * time.Millisecond)
			tester.Frame()

			menu, ok := tester.AccessByRole(ui.RoleMenu, "命令")
			if !ok {
				t.Fatalf("mode=%s 未渲染命令菜单", name)
			}
			img := tester.Image()
			x0, y0 := int(menu.Bounds.X)+20, int(menu.Bounds.Y)+2
			x1, y1 := min(img.Bounds().Max.X, x0+120), min(img.Bounds().Max.Y, y0+4)
			var sum float64
			var cnt int
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					px := img.RGBAAt(x, y)
					sum += 0.299*float64(px.R) + 0.587*float64(px.G) + 0.114*float64(px.B)
					cnt++
				}
			}
			luma := sum / float64(max(cnt, 1))
			if dark && luma > 85 {
				t.Fatalf("暗黑模式命令菜单底色亮度应较低（<=85），实际=%.1f", luma)
			}
			if !dark && luma < 200 {
				t.Fatalf("浅色模式命令菜单底色亮度应较高（>=200），实际=%.1f", luma)
			}

			// 校验边框柔和清晰，退场后完整内容淡出零残影。
			_ = color.RGBA{}
			open.Set(false)
			tester.Frame()
			if _, stillOpen := tester.AccessByRole(ui.RoleMenu, "命令"); stillOpen {
				t.Fatalf("mode=%s 关闭命令菜单当帧应从无障碍树隐藏", name)
			}
			tester.Advance(100 * time.Millisecond)
			tester.Frame()
			if !bytes.Equal(basePix, tester.Image().Pix) {
				t.Fatalf("mode=%s MotionCrisp 退场结束后应彻底卸载还原底图无残影", name)
			}
			assertNoReactiveIssues(t, tester)
		})
	}
}
