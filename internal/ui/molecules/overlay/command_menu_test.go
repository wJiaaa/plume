package overlay

import (
	"bytes"
	"fmt"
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
	}
}

func TestCommandMenuDesktopSingleLineVsCompactTwoLine(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	items := sampleCommandMenuItems()
	var anchor ui.Element
	menuWidth := ui.NewSignal(CommandMenuDefaultWidth)

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24)).Children(func() {
			ui.Spacer()
			ui.ButtonBase().Key("composer-anchor").Style(s.Width(s.Fill), s.Height(48)).Label("输入框").Ref(&anchor)
		})
		ui.Dynamic(func() {
			CommandMenu(p, CommandMenuSpec{
				Key:         "test-cmd-menu",
				Anchor:      anchor,
				Width:       menuWidth.Get(),
				HeaderTitle: "命令",
				FooterHints: "↑↓ 选择 · Tab/Enter 确认",
				ShowGroups:  true,
				Items:       items,
				Active:      0,
			})
		})
	}, 800, 520)

	tester.Frame()
	tester.Advance(250 * time.Millisecond)
	tester.Frame()

	// 1. 桌面宽度（540px）：单行高度 34px，命令与说明同行，跨行说明左边界对齐，底栏渲染按键胶囊含 Esc。
	menuInfo, ok := tester.AccessByRole(ui.RoleMenu, "命令")
	if !ok {
		t.Fatalf("找不到命令菜单 RoleMenu，texts=%q", tester.Texts())
	}
	if math.Abs(float64(menuInfo.Bounds.W-CommandMenuDefaultWidth)) > 1.5 {
		t.Fatalf("桌面命令菜单宽度应为 %.0f，got=%.1f", CommandMenuDefaultWidth, menuInfo.Bounds.W)
	}
	rowClear, ok := tester.AccessByRole(ui.RoleMenuItem, "/clear")
	if !ok || math.Abs(float64(rowClear.Bounds.H-CommandMenuSingleRowH)) > 1.5 {
		t.Fatalf("桌面单行高度应为 %.0f，ok=%v bounds=%+v", CommandMenuSingleRowH, ok, rowClear.Bounds)
	}
	desc1, ok1 := tester.Find("开始新对话")
	desc2, ok2 := tester.Find("压缩当前上下文")
	cmd2, okCmd := tester.Find("/compact [关注重点]")
	if !ok1 || !ok2 || !okCmd {
		t.Fatalf("找不到命令或说明节点：ok1=%v ok2=%v okCmd=%v texts=%q", ok1, ok2, okCmd, tester.Texts())
	}
	cmd2MidY := cmd2.Y + cmd2.H/2
	desc2MidY := desc2.Y + desc2.H/2
	if math.Abs(float64(desc2MidY-cmd2MidY)) > 3 || desc2.X <= cmd2.X {
		t.Fatalf("桌面单行模式下说明应与命令同行且在其右侧：cmd=%+v desc=%+v", cmd2, desc2)
	}
	if math.Abs(float64(desc1.X-desc2.X)) > 1.5 {
		t.Fatalf("桌面单行模式下多行说明列应对齐：desc1.X=%.1f desc2.X=%.1f", desc1.X, desc2.X)
	}
	for _, want := range []string{"↑↓", "选择", "Tab", "↵", "确认", "Esc"} {
		if !tester.HasText(want) {
			t.Fatalf("底栏应渲染按键提示 %q，texts=%q", want, tester.Texts())
		}
	}

	// 2. 窄窗格（380px < 460px）：切换双行紧凑模式（48px 行高），说明位于命令下方且与 `/` 左缘对齐。
	menuWidth.Set(380)
	tester.Resize(440, 520)
	tester.Frame()
	tester.Frame()
	rowCompact, ok := tester.AccessByRole(ui.RoleMenuItem, "/clear")
	if !ok || math.Abs(float64(rowCompact.Bounds.H-CommandMenuTwoLineRowH)) > 1.5 {
		t.Fatalf("窄窗格双行高度应为 %.0f，ok=%v bounds=%+v", CommandMenuTwoLineRowH, ok, rowCompact.Bounds)
	}
	cmdNarrow, okCmdN := tester.Find("/compact [关注重点]")
	descNarrow, okDescN := tester.Find("压缩当前上下文")
	if !okCmdN || !okDescN || descNarrow.Y <= cmdNarrow.Y {
		t.Fatalf("窄窗格双行模式下说明应位于命令下方：cmd=%+v desc=%+v", cmdNarrow, descNarrow)
	}
	if math.Abs(float64(descNarrow.X-cmdNarrow.X)) > 2 {
		t.Fatalf("窄窗格双行模式下说明应与 `/` 左缘对齐：cmd.X=%.1f desc.X=%.1f", cmdNarrow.X, descNarrow.X)
	}

	// 3. 超窄宽度（320px < 360px）：隐藏右侧 Esc 键帽以防底栏拥挤。
	menuWidth.Set(320)
	tester.Frame()
	if tester.HasText("Esc") {
		t.Fatalf("宽度 < 360px 时底栏应隐藏 Esc 键帽，texts=%q", tester.Texts())
	}
	assertNoReactiveIssues(t, tester)
}

func TestCommandMenuGroupsFilteringAndInteraction(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	allItems := sampleCommandMenuItems()
	curItems := allItems
	itemsRev := ui.NewSignal(0)
	showGroups := ui.NewSignal(true)
	query := ui.NewSignal("")
	selected := -1
	closed := false
	var anchor ui.Element

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24)).Children(func() {
			ui.Spacer()
			ui.ButtonBase().Key("composer-anchor").Style(s.Width(s.Fill), s.Height(48)).Label("输入框").Ref(&anchor)
		})
		ui.Dynamic(func() {
			_ = itemsRev.Get()
			CommandMenu(p, CommandMenuSpec{
				Key:         "test-cmd-interact",
				Anchor:      anchor,
				Width:       CommandMenuDefaultWidth,
				HeaderTitle: "命令",
				Query:       query.Get(),
				FooterHints: "↑↓ Select · Tab/Enter Confirm",
				ShowGroups:  showGroups.Get(),
				Items:       curItems,
				Active:      0,
				OnClose:     func() { closed = true },
				OnSelect:    func(idx int) { selected = idx },
			})
		})
	}, 760, 520)

	tester.Frame()
	tester.Advance(250 * time.Millisecond)
	tester.Frame()

	// 1. 首个与 HeaderTitle 同名的「命令」分组标题被去重（RoleText 仅 1 个），后续「自定义命令」「MCP」分组正常展示。
	cmdHeaderCount := 0
	for _, node := range tester.AccessAll() {
		if node.Role == ui.RoleText && node.Name == "命令" {
			cmdHeaderCount++
		}
	}
	if cmdHeaderCount != 1 {
		t.Fatalf("与顶栏同名的首个「命令」分组标题应被抑制（RoleText 总数=1），实际=%d texts=%q", cmdHeaderCount, tester.Texts())
	}
	if !tester.HasText("自定义命令") || !tester.HasText("MCP") {
		t.Fatalf("后续分组标题应正常渲染，texts=%q", tester.Texts())
	}
	if !tester.HasText("4") {
		t.Fatalf("顶栏右侧应显示总条数 4，texts=%q", tester.Texts())
	}

	// 2. 点击顶栏「命令」不触发条目选中也不关闭浮层。
	if err := tester.Click("命令"); err != nil {
		t.Fatalf("点击顶栏标题失败：%v", err)
	}
	tester.Frame()
	if selected != -1 || closed {
		t.Fatalf("点击顶栏标题不应触发选中或关闭：selected=%d closed=%v", selected, closed)
	}

	// 3. 点击具体命令项触发 OnSelect(0)。
	if err := tester.Click("/clear"); err != nil {
		t.Fatalf("点击 /clear 失败：%v", err)
	}
	tester.Frame()
	if selected != 0 {
		t.Fatalf("点击 /clear 应触发 OnSelect(0)，实际 selected=%d", selected)
	}

	// 4. 筛选态（ShowGroups=false, Query="git"）：显示 /git 查询徽标，隐藏分组标题。
	showGroups.Set(false)
	query.Set("git")
	curItems = []CommandMenuItem{allItems[2]}
	itemsRev.Set(1)
	tester.Frame()
	if !tester.HasText("/git") {
		t.Fatalf("筛选态顶栏应显示 /git 查询徽标，texts=%q", tester.Texts())
	}
	if tester.HasText("自定义命令") || tester.HasText("MCP") {
		t.Fatalf("筛选态不应显示分组标题，texts=%q", tester.Texts())
	}
	assertNoReactiveIssues(t, tester)
}

func TestCommandMenuActiveScrollYAcrossGroups(t *testing.T) {
	var items []CommandMenuItem
	for i := range 4 {
		items = append(items, CommandMenuItem{
			GroupKey: "builtin", Group: "命令", Prefix: "/", Name: fmt.Sprintf("b%d", i),
		})
	}
	for i := range 4 {
		items = append(items, CommandMenuItem{
			GroupKey: "custom", Group: "自定义命令", Prefix: "/", Name: fmt.Sprintf("c%d", i),
		})
	}
	for i := range 4 {
		items = append(items, CommandMenuItem{
			GroupKey: "mcp", Group: "MCP", Prefix: "/", Name: fmt.Sprintf("m%d", i),
		})
	}

	// 单行模式（34px），视口 140px，首组「命令」抑制（无额外高度），第二/三组各占 9+22=31px。
	viewH := float32(140)
	// 第 0..3 项底边 = 4*34 = 136 <= 140，保持 Y=0。
	if got := CommandMenuActiveScrollY(items, 3, true, false, "命令", viewH, 0); got != 0 {
		t.Fatalf("item 3 仍在视口内应保持 Y=0，got=%.1f", got)
	}
	// 第 4 项是第二组首项：top = 136 + 31 = 167, bot = 201 -> scrollY = 201 - 140 = 61。
	y4 := CommandMenuActiveScrollY(items, 4, true, false, "命令", viewH, 0)
	if y4 != 61 {
		t.Fatalf("item 4 跨分组向下滚动目标应为 61，got=%.1f", y4)
	}
	// 第 8 项是第三组首项：top = 167 + 4*34 + 31 = 334, bot = 368 -> scrollY = 368 - 140 = 228。
	y8 := CommandMenuActiveScrollY(items, 8, true, false, "命令", viewH, y4)
	if y8 != 228 {
		t.Fatalf("item 8 跨两组向下滚动目标应为 228，got=%.1f", y8)
	}
	// 从 y8=228 向上回到第 4 项（第二组首项）：应滚到该组顶部 groupTop=136，使分组标题一同露出。
	if got := CommandMenuActiveScrollY(items, 4, true, false, "命令", viewH, y8); got != 136 {
		t.Fatalf("向上回到分组首项 item 4 应露出分组头至 Y=136，got=%.1f", got)
	}
	// 回到 item 0 应归零。
	if got := CommandMenuActiveScrollY(items, 0, true, false, "命令", viewH, 136); got != 0 {
		t.Fatalf("回到 item 0 应滚回 0，got=%.1f", got)
	}
	// 筛选态（showGroups=false）双行模式（48px）：item 4 bot = 5*48 = 240 -> 240 - 140 = 100。
	if got := CommandMenuActiveScrollY(items, 4, false, true, "命令", viewH, 0); got != 100 {
		t.Fatalf("筛选态双行模式 item 4 滚动目标应为 100，got=%.1f", got)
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
					CommandMenu(p, CommandMenuSpec{
						Key:         "sanity-cmd-menu",
						Anchor:      anchor,
						Width:       CommandMenuDefaultWidth,
						HeaderTitle: "命令",
						FooterHints: "↑↓ 选择 · Tab/Enter 确认",
						ShowGroups:  true,
						Items:       items,
						Active:      1,
						OnClose:     func() { open.Set(false) },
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
			// 采样菜单卡片内中上空白区域确认明暗底色正确。
			x0, y0 := int(menu.Bounds.X)+20, int(menu.Bounds.Y)+10
			x1, y1 := min(img.Bounds().Max.X, x0+120), min(img.Bounds().Max.Y, y0+14)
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
				t.Fatalf("暗黑模式命令菜单顶栏亮度应较低（<=85），实际=%.1f", luma)
			}
			if !dark && luma < 200 {
				t.Fatalf("浅色模式命令菜单顶栏亮度应较高（>=200），实际=%.1f", luma)
			}

			// CommandMenu 采用 MotionCrisp（75ms 完整内容退场）：关闭当帧立刻从无障碍树隐藏，退场 75ms 结束后彻底还原底图零残影。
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
