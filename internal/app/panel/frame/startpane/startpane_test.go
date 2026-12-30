// startpane_test.go 全面验证开始页 URL 判定、宽/窄屏水平居中几何、实时搜索、
// Customize Sections 11 类分区勾选与持久化、4 条截断/查看全部展开以及插件子菜单交互。
package startpane_test

import (
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/panel/frame/startpane"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func assertNoReactiveIssues(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现未追踪信号读取 Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现绑定/视图内非法写信号 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现静态无依赖副作用 StaticEffects: %v", se)
	}
}

func TestLooksLikeDirectURLAndExtractors(t *testing.T) {
	urlCases := map[string]bool{
		"https://github.com/wJiaaa/plume": true,
		"http://127.0.0.1:5192/site/":     true,
		"localhost:3000":                  true,
		"devbox:3000":                     true,
		"grafana:3000/d/1":                true,
		"0.0.0.0:8000":                    true,
		"devbox":                          false,
		"github.com":                      true,
		"docs.rs/tokio":                   true,
		"index.html":                      true,
		"main.go":                         false,
		"README.md":                       false,
		"app.tsx":                         false,
		"后台任务":                            false,
		"go test race":                    false,
	}
	for input, want := range urlCases {
		if got := startpane.LooksLikeDirectURL(input); got != want {
			t.Fatalf("LooksLikeDirectURL(%q) = %v, want %v", input, got, want)
		}
	}

	urls := startpane.ExtractURLs("参考 https://example.com/a，以及 (https://docs.go.dev/spec). 重复 https://example.com/a")
	if len(urls) != 2 || urls[0] != "https://example.com/a" || urls[1] != "https://docs.go.dev/spec" {
		t.Fatalf("ExtractURLs 异常: %v", urls)
	}

	skills := startpane.ExtractDollarSkills("用 $unslop 和 $mygo-maintenance 处理 $HOME 路径")
	if len(skills) != 2 || skills[0] != "unslop" || skills[1] != "mygo-maintenance" {
		t.Fatalf("ExtractDollarSkills 异常: %v", skills)
	}

	name, dir := startpane.SplitFileDisplay("/repo/cmd/deneb/locales/catalog_gen.go", "/repo")
	if name != "catalog_gen.go" || dir != "cmd/deneb/locales" {
		t.Fatalf("SplitFileDisplay = (%q, %q)", name, dir)
	}

	if got := startpane.SkillNameFromSkillMDPath("/Users/me/.agents/skills/ui/SKILL.md"); got != "ui" {
		t.Fatalf("SkillNameFromSkillMDPath = %q, want ui", got)
	}
}

func TestStartPaneCenteredLayoutAndAll11SectionsAndMenus(t *testing.T) {
	dumpDir := os.Getenv("PLUME_STARTPANE_VISUAL_DIR")

	for _, dark := range []bool{false, true} {
		st := &statewf.StartPaneState{}
		spPrefs := prefs.StartPanePrefs{}
		rev := ui.NewSignal[uint64](0)
		bump := func() { rev.Set(rev.Peek() + 1) }

		var (
			launchedQuick  string
			openedBrowser  string
			openedMarket   bool
			openedRailPage string
			clickedSection string
		)

		makeSections := func() []startpane.SectionSnapshot {
			out := make([]startpane.SectionSnapshot, 0, len(startpane.SectionCatalog))
			for idx, spec := range startpane.SectionCatalog {
				id := spec.ID
				count := 2
				if id == startpane.SectionBackgroundTasks || id == startpane.SectionModifiedFiles {
					count = 6
				}
				items := make([]startpane.SectionItem, 0, count)
				for j := 1; j <= count; j++ {
					title := fmt.Sprintf("%s-item-%d", id, j)
					sub := ""
					if id == startpane.SectionModifiedFiles {
						title = fmt.Sprintf("live_%d.go", j)
						sub = "client"
					} else if id == startpane.SectionBackgroundTasks {
						title = fmt.Sprintf("Run verification suite #%d", j)
					} else if id == startpane.SectionSkillsUsed {
						title = fmt.Sprintf("skill-%d", j)
					}
					itTitle := title
					items = append(items, startpane.SectionItem{
						Key:        fmt.Sprintf("%s-%d", id, j),
						Title:      itTitle,
						Subtitle:   sub,
						Icon:       spec.Icon,
						Running:    id == startpane.SectionBackgroundTasks && j == 1,
						Trailing:   fmt.Sprintf("#%d", j),
						SearchText: itTitle + " " + sub,
						OnClick: func() {
							clickedSection = string(id) + ":" + itTitle
						},
					})
				}
				out = append(out, startpane.SectionSnapshot{
					ID:         id,
					Items:      items,
					TotalCount: len(items),
					Running:    idx == 3,
				})
			}
			return out
		}

		data := startpane.ViewData{
			ScrollKey: "test-start-scroll",
			Quick: []startpane.QuickEntry{
				{Key: "git", Title: "Git", Icon: icons.GitBranch, ShortcutHint: "⌘⇧R", OnClick: func() { launchedQuick = "git" }},
				{Key: "files", Title: "项目文件", Icon: icons.Folder, ShortcutHint: "⌘P", OnClick: func() { launchedQuick = "files" }},
				{Key: "terminal", Title: "终端", Icon: icons.SquareTerminal, ShortcutHint: "⌃`", OnClick: func() { launchedQuick = "terminal" }},
				{Key: "browser", Title: "浏览器", Icon: icons.Compass, ShortcutHint: "⌘⇧B", OnClick: func() { launchedQuick = "browser" }},
			},
			PluginItems: []startpane.PluginMenuItem{
				{Key: "ext-chart", Title: "图表扩展", Icon: icons.BarChart3, Group: "panel", OnClick: func() { launchedQuick = "ext-chart" }},
				{Key: "page-gallery", Title: "AI 画廊", Icon: icons.FileImage, Group: "page", OnClick: func() { openedRailPage = "gallery" }},
			},
			Sections: makeSections(),
			Reduced:  true,
		}
		host := startpane.Host{
			Revision:            rev,
			IsSectionHidden:     func(id startpane.SectionID) bool { return spPrefs.IsSectionHidden(string(id)) },
			ToggleSectionHidden: func(id startpane.SectionID) { spPrefs = spPrefs.ToggleSectionHidden(string(id)) },
			ShowAllSections:     func() { spPrefs = spPrefs.ShowAllSections() },
			HiddenCount:         func() int { return spPrefs.HiddenCount() },
			OpenBrowserOmnibox:  func(raw string) { openedBrowser = raw },
			OpenPluginMarket:    func() { openedMarket = true },
		}

		p := theme.Compute(dark, prefs.AccentPresets[0].Color, 0.5)
		p.Reduced = true

		const winW, winH = 820, 760
		localeReady := ui.NewSignal(false)
		tester := ui.NewTester(func() {
			theme.Bind(ui.NewSignal(p))
			ui.Show(localeReady, func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
					startpane.Build(st, data, host)
					startpane.BuildOverlays(st, data, host)
				})
			})
		}, winW, winH)
		tester.SetLocale("zh-Hans")
		localeReady.Set(true)
		tester.Frame()
		tester.Frame()

		// 1. 严格几何验证：820px 宽屏下，内容列必须水平居中（左右边距误差 <= 2.5px，且左右均留白 > 140px）。
		gitRect, ok := tester.Find("Git")
		if !ok {
			t.Fatalf("dark=%v 未找到 Git 快捷入口", dark)
		}
		leftMargin := gitRect.X
		rightMargin := float32(winW) - (gitRect.X + gitRect.W)
		if math.Abs(float64(leftMargin-rightMargin)) > 2.5 || leftMargin < 140 {
			t.Fatalf("dark=%v 宽屏下开始页未水平居中：winW=%d gitRect=%+v left=%.1f right=%.1f", dark, winW, gitRect, leftMargin, rightMargin)
		}

		// 导出默认宽屏居中截图（浅色 + 暗黑）。
		if dumpDir != "" {
			name := "startpane_wide_light.png"
			if dark {
				name = "startpane_wide_dark.png"
			}
			savePNG(t, filepath.Join(dumpDir, name), tester.Image())
		}

		// 2. 验证默认 4 条截断与「查看全部」展开/收起。
		if !tester.HasText("Run verification suite #4") {
			t.Fatalf("dark=%v 后台任务第 4 条应可见", dark)
		}
		if tester.HasText("Run verification suite #5") {
			t.Fatalf("dark=%v 后台任务默认仅显示前 4 条，第 5 条不应直接露出", dark)
		}
		if err := tester.Click("查看全部"); err != nil {
			t.Fatalf("dark=%v 点击后台任务查看全部失败: %v", dark, err)
		}
		tester.Frame()
		if !tester.HasText("Run verification suite #6") {
			t.Fatalf("dark=%v 点击查看全部后应展开第 5-6 条", dark)
		}

		// 3. 验证「自定义分区」下拉菜单（全部 11 项）：点击 ⋮ 打开菜单、勾选切换即时隐藏分区且菜单不关闭。
		if err := tester.Click("自定义分区"); err != nil {
			t.Fatalf("dark=%v 点击 ⋮ 按钮失败: %v", dark, err)
		}
		tester.Frame()
		tester.Frame()
		if !st.CustomizeMenuOpen {
			t.Fatalf("dark=%v 点击 ⋮ 后自定义分区菜单应展开", dark)
		}
		lbl := startpane.LabelsFor("zh-Hans")
		for _, spec := range startpane.SectionCatalog {
			if !tester.HasText(lbl.SectionTitle(spec.ID)) {
				t.Fatalf("dark=%v 自定义分区菜单缺少 %q", dark, lbl.SectionTitle(spec.ID))
			}
		}
		tester.Advance(250 * time.Millisecond)
		tester.Frame()
		// 校验「自定义分区」菜单标题（排除上方同名的 ⋮ 触发按钮）与首个勾选行「拉取请求」之间无横向间隔线。
		if firstItemRect, okFirst := tester.Find(lbl.ToggleSectionAria(lbl.SectionTitle(startpane.SectionCatalog[0].ID))); okFirst {
			var titleRect ui.Rect
			okTitle := false
			for _, acc := range tester.AccessAll() {
				if acc.Role == ui.RoleText && acc.Name == lbl.CustomizeSections && acc.Bounds.Y < firstItemRect.Y && acc.Bounds.X >= firstItemRect.X-16 {
					titleRect = acc.Bounds
					okTitle = true
					break
				}
			}
			if !okTitle {
				t.Fatalf("dark=%v 未找到自定义分区菜单内部标题文本", dark)
			}
			menuImg := tester.Image()
			x0 := int(firstItemRect.X) + 8
			x1 := int(firstItemRect.X+firstItemRect.W) - 8
			refBg := menuImg.RGBAAt(x0, max(0, int(titleRect.Y)-3))
			for y := int(titleRect.Y+titleRect.H) + 1; y < int(firstItemRect.Y)-1; y++ {
				diffCnt := 0
				for x := x0; x < x1; x++ {
					px := menuImg.RGBAAt(x, y)
					if px.R != refBg.R || px.G != refBg.G || px.B != refBg.B {
						diffCnt++
					}
				}
				if x1 > x0 && diffCnt > (x1-x0)/2 {
					t.Fatalf("dark=%v 自定义分区标题与列表项间 y=%d 不应绘制间隔线（diff=%d/%d, refBg=%v, title=%+v, first=%+v）",
						dark, y, diffCnt, x1-x0, refBg, titleRect, firstItemRect)
				}
			}
		}
		if dumpDir != "" {
			name := "startpane_customize_menu_light.png"
			if dark {
				name = "startpane_customize_menu_dark.png"
			}
			savePNG(t, filepath.Join(dumpDir, name), tester.Image())
		}

		// 取消勾选「后台任务」（通过菜单内条目点击）：菜单保持打开，且背后「后台任务」分区立即隐藏。
		if err := tester.Click(lbl.ToggleSectionAria(lbl.SectionTitle(startpane.SectionBackgroundTasks))); err != nil {
			t.Fatalf("dark=%v 切换后台任务显隐失败: %v", dark, err)
		}
		tester.Frame()
		if !st.CustomizeMenuOpen {
			t.Fatalf("dark=%v 勾选自定义分区条目后菜单应保持展开便于连续勾选", dark)
		}
		if !spPrefs.IsSectionHidden(string(startpane.SectionBackgroundTasks)) {
			t.Fatalf("dark=%v 后台任务应被标记为隐藏", dark)
		}
		if tester.HasText("Run verification suite #1") {
			t.Fatalf("dark=%v 隐藏后台任务后其条目不应再显示", dark)
		}
		// 一键「全部显示」恢复。
		if err := tester.Click("全部显示"); err != nil {
			t.Fatalf("dark=%v 点击全部显示重置按钮失败: %v", dark, err)
		}
		tester.Frame()
		if spPrefs.HiddenCount() != 0 || !tester.HasText("Run verification suite #1") {
			t.Fatalf("dark=%v 点击全部显示后应恢复所有分区", dark)
		}
		// 关闭自定义菜单。
		st.CloseMenus()
		bump()
		tester.Frame()

		// 4. 验证「插件 >」子菜单（含扩展面板、扩展工作区页与插件市场）。
		if err := tester.Click("插件"); err != nil {
			t.Fatalf("dark=%v 点击插件入口失败: %v", dark, err)
		}
		tester.Frame()
		tester.Frame()
		if !st.PluginsMenuOpen || !tester.HasText("图表扩展") || !tester.HasText("AI 画廊") || !tester.HasText("打开插件市场") {
			t.Fatalf("dark=%v 插件子菜单缺少预期条目，texts=%q", dark, tester.Texts())
		}
		if dumpDir != "" && !dark {
			tester.Advance(250 * time.Millisecond)
			tester.Frame()
			savePNG(t, filepath.Join(dumpDir, "startpane_plugins_menu_light.png"), tester.Image())
		}
		if err := tester.Click("AI 画廊"); err != nil {
			t.Fatalf("dark=%v 点击 AI 画廊失败: %v", dark, err)
		}
		tester.Frame()
		if openedRailPage != "gallery" {
			t.Fatalf("dark=%v 应触发打开 gallery 页，实际=%q", dark, openedRailPage)
		}
		// 再次打开并点插件市场。
		if err := tester.Click("插件"); err != nil {
			t.Fatalf("dark=%v 再次点击插件入口失败: %v", dark, err)
		}
		tester.Frame()
		if err := tester.Click("打开插件市场"); err != nil {
			t.Fatalf("dark=%v 点击打开插件市场失败: %v", dark, err)
		}
		tester.Frame()
		if !openedMarket {
			t.Fatalf("dark=%v 应触发打开插件市场回调", dark)
		}

		// 5. 验证实时搜索过滤 + 穿透插件项 + 回车响应（网址直达 / 首条匹配 / 无匹配浏览器搜索）。
		st.Query = "图表"
		bump()
		tester.Frame()
		if !tester.HasText("图表扩展") {
			t.Fatalf("dark=%v 搜索应穿透收纳在插件子菜单里的条目", dark)
		}
		if tester.HasText("Run verification suite #1") {
			t.Fatalf("dark=%v 搜索「图表」时应过滤掉不匹配的后台任务", dark)
		}
		// 模拟回车命中首条匹配。
		filteredQuick := startpane.FilterQuickEntries(data.Quick, data.PluginItems, st.Query)
		filteredSec := startpane.BuildFilteredSections(data.Sections, host.IsSectionHidden, st.Query, lbl)
		if !startpane.HandleOmniboxSubmit(st.Query, filteredQuick, filteredSec.Sections, host) || launchedQuick != "ext-chart" {
			t.Fatalf("dark=%v 搜索词回车应触发首条匹配 ext-chart，实际=%q", dark, launchedQuick)
		}

		// 输入明确网址 -> 回车直接走内置浏览器。
		if !startpane.HandleOmniboxSubmit("https://go.dev/doc", filteredQuick, filteredSec.Sections, host) || openedBrowser != "https://go.dev/doc" {
			t.Fatalf("dark=%v 明确网址回车应直达内置浏览器，实际=%q", dark, openedBrowser)
		}

		// 无本地匹配时展示「在内置浏览器搜索」兜底行并可点击触发。
		openedBrowser = ""
		st.Query = "quantum entanglement xyz"
		bump()
		tester.Frame()
		if err := tester.Click(lbl.SearchInBrowser("quantum entanglement xyz")); err != nil {
			t.Fatalf("dark=%v 无匹配时应渲染浏览器兜底建议行并可点击: %v", dark, err)
		}
		tester.Frame()
		if openedBrowser != "quantum entanglement xyz" {
			t.Fatalf("dark=%v 点击兜底行应调用浏览器搜索，实际=%q", dark, openedBrowser)
		}

		// 点击动态分区具体条目回调。
		st.Query = "live_2.go"
		bump()
		tester.Frame()
		if err := tester.Click("live_2.go"); err != nil {
			t.Fatalf("dark=%v 点击搜索命中的动态分区条目失败: %v", dark, err)
		}
		tester.Frame()
		if clickedSection != "modified_files:live_2.go" {
			t.Fatalf("dark=%v 动态分区条目点击未触发，实际=%q", dark, clickedSection)
		}

		// 验证悬停态触发动画与背景高亮。
		st.Query = ""
		bump()
		tester.Frame()
		termRect, ok := tester.Find("终端")
		if !ok {
			t.Fatalf("dark=%v 未找到终端快捷入口", dark)
		}
		before := tester.Image()
		sx, sy := int(termRect.X+termRect.W/2), int(termRect.Y+termRect.H/2)
		br, bg, bb, _ := before.At(sx, sy).RGBA()
		tester.MoveTo(ui.Point{X: termRect.X + termRect.W/2, Y: termRect.Y + termRect.H/2})
		tester.Frame()
		tester.Advance(200 * time.Millisecond)
		tester.Frame()
		after := tester.Image()
		ar, ag, ab, _ := after.At(sx, sy).RGBA()
		if br == ar && bg == ag && bb == ab {
			t.Fatalf("dark=%v 悬停快捷入口应产生背景高亮变化", dark)
		}

		assertNoReactiveIssues(t, tester)
	}
}

func TestStartPanePluginsPopoverZeroJitterOnPressHold(t *testing.T) {
	st := &statewf.StartPaneState{}
	rev := ui.NewSignal[uint64](0)
	bump := func() { rev.Set(rev.Peek() + 1) }

	data := startpane.ViewData{
		Quick: []startpane.QuickEntry{
			{Key: "preview", Title: "交互预览", Icon: icons.LayoutGrid},
		},
		PluginItems: []startpane.PluginMenuItem{
			{Key: "ext-trace", Title: "调用轨迹", Icon: icons.History, ShortcutHint: "⌘L", Group: "panel"},
			{Key: "page-tasks", Title: "定时任务", Icon: icons.Clock, Group: "page"},
			{Key: "page-ssh", Title: "SSH", Icon: icons.Server, Group: "page"},
		},
	}
	host := startpane.Host{
		Revision:         rev,
		OnNotify:         bump,
		OpenPluginMarket: func() {},
	}

	palSig := ui.NewSignal(theme.Compute(true, theme.AccentBlue, 0.5))
	localeReady := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		c := ui.Current()
		theme.Bind(palSig)
		c.Root().Style(s.Background(theme.ColorOf(theme.Reader(), func(cur theme.Palette) s.Color { return cur.Shell })))
		ui.Show(localeReady, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				startpane.Build(st, data, host)
			})
			startpane.BuildOverlays(st, data, host)
		})
	}, 520, 640)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	localeReady.Set(true)
	tester.Frame()
	tester.Frame()

	if !st.PluginsBtnHandle.Valid() {
		t.Fatal("插件入口按钮句柄应有效")
	}
	baseAnchor := st.PluginsBtnHandle.Bounds()
	if baseAnchor.W < 300 {
		t.Fatalf("宽屏开始页插件行宽度异常: %+v", baseAnchor)
	}
	if info, ok := tester.AccessNamed("插件"); !ok || info.Expanded {
		t.Fatalf("未展开前插件入口无障碍 Expanded 应为 false: ok=%v info=%+v", ok, info)
	}

	// 悬停稳态后采样左缘内侧 4px 像素，确认内层胶囊底色铺满整个锚点宽；
	// 随后按住 64ms：外层锚点壳必须零收缩（防弹层抖动），同时左缘内侧 4px 退回壳底色（证实内层视觉面真实弹性内缩）。
	pt := ui.Point{X: baseAnchor.X + baseAnchor.W/2, Y: baseAnchor.Y + baseAnchor.H/2}
	midY := int(baseAnchor.Y + baseAnchor.H/2)
	edgeX := int(baseAnchor.X) + 4
	tester.MoveTo(pt)
	tester.Advance(320 * time.Millisecond)
	tester.Frame()
	hoverImg := tester.Image()
	shellBg := hoverImg.RGBAAt(4, midY)
	hoverEdge := hoverImg.RGBAAt(edgeX, midY)
	if hoverEdge == shellBg {
		t.Fatalf("悬停态插件行左缘内侧应绘制悬停底色而非壳底色: edge=%v shell=%v", hoverEdge, shellBg)
	}

	tester.Press(pt, 0)
	tester.Advance(64 * time.Millisecond)
	tester.Frame()
	if held := st.PluginsBtnHandle.Bounds(); math.Abs(float64(held.W-baseAnchor.W)) > 0.01 || math.Abs(float64(held.X-baseAnchor.X)) > 0.01 {
		t.Fatalf("按压保持 64ms 期间插件行外层锚点壳不应缩进变形: base=%+v held=%+v", baseAnchor, held)
	}
	heldEdge := tester.Image().RGBAAt(edgeX, midY)
	if heldEdge != shellBg {
		t.Fatalf("按压保持 64ms 期间插件行内层视觉面应弹性内缩露出左缘底色: heldEdge=%v shell=%v", heldEdge, shellBg)
	}

	// 松手打开弹层：校验连续 12 帧（192ms）内锚点零回弹、弹层布局框零漂移、右缘稳定对齐锚点右缘。
	tester.Release(pt)
	tester.Frame()
	tester.Frame()
	if !st.PluginsMenuOpen || !st.PluginsMenuHandle.Valid() {
		t.Fatalf("松手后应打开插件子菜单: open=%v valid=%v", st.PluginsMenuOpen, st.PluginsMenuHandle.Valid())
	}
	if info, ok := tester.AccessNamed("插件"); !ok || !info.Expanded {
		t.Fatalf("展开后插件入口无障碍 Expanded 应为 true: ok=%v info=%+v", ok, info)
	}

	wantRight := baseAnchor.X + baseAnchor.W
	firstLayout := st.PluginsMenuHandle.LayoutBounds()
	prevVisualW := float32(0)
	for i := 0; i < 12; i++ {
		curAnchor := st.PluginsBtnHandle.Bounds()
		if math.Abs(float64(curAnchor.W-baseAnchor.W)) > 0.01 || math.Abs(float64(curAnchor.X-baseAnchor.X)) > 0.01 {
			t.Fatalf("打开后第 %d 帧插件行几何不应回弹变化: base=%+v cur=%+v", i, baseAnchor, curAnchor)
		}
		curLayout := st.PluginsMenuHandle.LayoutBounds()
		if math.Abs(float64(curLayout.X-firstLayout.X)) > 0.05 || math.Abs(float64(curLayout.Y-firstLayout.Y)) > 0.05 {
			t.Fatalf("打开后第 %d 帧插件弹层布局坐标不应抖动偏移: first=%+v cur=%+v", i, firstLayout, curLayout)
		}
		if math.Abs(float64((curLayout.X+curLayout.W)-wantRight)) > 0.5 {
			t.Fatalf("打开后第 %d 帧插件弹层右缘应始终对齐按钮右缘: popRight=%.2f wantRight=%.2f", i, curLayout.X+curLayout.W, wantRight)
		}
		vis := st.PluginsMenuHandle.Bounds()
		if vis.W+0.05 < prevVisualW {
			t.Fatalf("打开后第 %d 帧插件弹层视觉宽度应单调微展不得回跳: prev=%.2f cur=%.2f", i, prevVisualW, vis.W)
		}
		prevVisualW = vis.W
		tester.Advance(16 * time.Millisecond)
		tester.Frame()
	}

	// 展开态再次按压插件行 64ms：不得把打开中的弹层向左拖拽。
	tester.Press(pt, 0)
	tester.Advance(64 * time.Millisecond)
	tester.Frame()
	if curAnchor := st.PluginsBtnHandle.Bounds(); math.Abs(float64(curAnchor.W-baseAnchor.W)) > 0.01 || math.Abs(float64(curAnchor.X-baseAnchor.X)) > 0.01 {
		t.Fatalf("展开态按压插件行不应收缩: base=%+v cur=%+v", baseAnchor, curAnchor)
	}
	if st.PluginsMenuHandle.Valid() {
		if curLayout := st.PluginsMenuHandle.LayoutBounds(); math.Abs(float64(curLayout.X-firstLayout.X)) > 0.05 {
			t.Fatalf("展开态按压插件行不应向左拖拽弹层: first=%+v cur=%+v", firstLayout, curLayout)
		}
	}
	tester.Release(pt)
	tester.Advance(220 * time.Millisecond)
	tester.Frame()
	assertNoReactiveIssues(t, tester)
}

func TestStartPaneCustomizePopoverKeepFocusAndKeyboardToggle(t *testing.T) {
	st := &statewf.StartPaneState{}
	spPrefs := prefs.StartPanePrefs{}
	rev := ui.NewSignal[uint64](0)
	data := startpane.ViewData{
		Quick:   []startpane.QuickEntry{{Key: "files", Title: "项目文件", Icon: icons.Folder}},
		Reduced: true,
	}
	host := startpane.Host{
		Revision:            rev,
		IsSectionHidden:     func(id startpane.SectionID) bool { return spPrefs.IsSectionHidden(string(id)) },
		ToggleSectionHidden: func(id startpane.SectionID) { spPrefs = spPrefs.ToggleSectionHidden(string(id)) },
		ShowAllSections:     func() { spPrefs = spPrefs.ShowAllSections() },
		HiddenCount:         func() int { return spPrefs.HiddenCount() },
	}
	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	localeReady := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		ui.Show(localeReady, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
				startpane.Build(st, data, host)
				startpane.BuildOverlays(st, data, host)
			})
		})
	}, 640, 640)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	localeReady.Set(true)
	tester.Frame()
	tester.Frame()

	lbl := startpane.LabelsFor("zh-Hans")
	bgItem := lbl.ToggleSectionAria(lbl.SectionTitle(startpane.SectionBackgroundTasks))
	modItem := lbl.ToggleSectionAria(lbl.SectionTitle(startpane.SectionModifiedFiles))
	skillItem := lbl.ToggleSectionAria(lbl.SectionTitle(startpane.SectionSkillsUsed))

	if err := tester.Click("自定义分区"); err != nil {
		t.Fatalf("打开自定义分区菜单失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click(bgItem); err != nil {
		t.Fatalf("点击后台任务菜单项失败：%v", err)
	}
	tester.Frame()
	if err := tester.Hover(modItem); err != nil {
		t.Fatalf("悬停修改的文件失败：%v", err)
	}
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if !st.CustomizeMenuOpen || !spPrefs.IsSectionHidden(string(startpane.SectionModifiedFiles)) || !spPrefs.IsSectionHidden(string(startpane.SectionBackgroundTasks)) {
		t.Fatalf("点击一项再悬停另一项后按 Enter 应切换新高亮项且不误关菜单：open=%v hidden=%d", st.CustomizeMenuOpen, spPrefs.HiddenCount())
	}
	tester.Key(0, ui.KeySpace)
	tester.Frame()
	if spPrefs.IsSectionHidden(string(startpane.SectionModifiedFiles)) {
		t.Fatal("按 Space 应再次切换当前高亮项为显示状态")
	}

	if err := tester.Click(lbl.ShowAllSections); err != nil {
		t.Fatalf("点击全部显示失败：%v", err)
	}
	tester.Frame()
	if err := tester.Hover(skillItem); err != nil {
		t.Fatalf("悬停使用过的技能失败：%v", err)
	}
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if !spPrefs.IsSectionHidden(string(startpane.SectionSkillsUsed)) {
		t.Fatal("点击全部显示后悬停目标项并按 Enter 应切换该目标项")
	}

	// Tab 仍可顺序聚焦菜单内部按钮并由 Enter 直接激活当前聚焦项。
	foundTabItem := false
	for range 8 {
		tester.Key(0, ui.KeyTab)
		tester.Frame()
		if tester.Focused(lbl.ShowAllSections) {
			foundTabItem = true
			tester.Key(0, ui.KeyEnter)
			tester.Frame()
			break
		}
	}
	if !foundTabItem || spPrefs.HiddenCount() != 0 {
		t.Fatalf("Tab 应能聚焦全部显示按钮并通过 Enter 触发恢复：found=%v hidden=%d", foundTabItem, spPrefs.HiddenCount())
	}
	assertNoReactiveIssues(t, tester)
}

func savePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create png failed: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode png failed: %v", err)
	}
}
