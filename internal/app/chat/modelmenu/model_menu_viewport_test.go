// model_menu_viewport_test.go 验证聊天模型菜单迁移至 viewport 几何包后的虚拟窗口、折叠组、键盘滚动、搜索收缩与收藏契约。
package modelmenu

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func makeLargeModelMenuCatalog(n int) []pane.ComposerModel {
	models := make([]pane.ComposerModel, 0, n)
	for i := range n {
		prov := "OpenAI"
		provID := "openai"
		if i >= n/2 {
			prov = "Anthropic"
			provID = "anthropic"
		}
		models = append(models, pane.ComposerModel{
			Id:            fmt.Sprintf("%s/model-%02d", provID, i),
			ProviderID:    provID,
			Provider:      prov,
			ModelID:       fmt.Sprintf("model-%02d", i),
			Name:          fmt.Sprintf("model-%02d", i),
			Window:        "256K",
			ContextTokens: 256_000,
		})
	}
	return models
}

func TestModelMenuViewportGeometryAndFoldedScrollContract(t *testing.T) {
	a := &state.App{}
	a.ReplaceModels(makeLargeModelMenuCatalog(30))
	v := newView(a, nil)

	sections := []modelMenuSection{
		{key: "__favourites__", title: "收藏", models: []int{0}, foldable: false},
		{key: "OpenAI", title: "OpenAI", models: []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14}, foldable: true},
		{key: "Anthropic", title: "Anthropic", models: []int{15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29}, foldable: true},
	}

	// 折叠 OpenAI 组：组标题仍占 24px 布局高度，其下模型不进入可达行。
	layout := buildModelMenuLayout(sections, func(sec modelMenuSection) bool {
		return sec.key != "OpenAI"
	})
	if got := len(layout.reachable); got != 16 {
		t.Fatalf("折叠 OpenAI 后可达行数应为 1+15=16，got=%d", got)
	}
	if !layout.items[2].isHead || !layout.items[2].folded || layout.items[2].height != modelMenuSectionHeadHeight {
		t.Fatalf("折叠组头应保留 24px 布局高度，got=%+v", layout.items[2])
	}
	if layout.items[3].top != layout.items[2].top+modelMenuSectionHeadHeight {
		t.Fatalf("折叠组后的下一组头 top 应紧接折叠组头下沿，got=%.1f want=%.1f",
			layout.items[3].top, layout.items[2].top+modelMenuSectionHeadHeight)
	}

	snap := menuSnapshot{
		sections: sections,
		layout:   layout,
		clashes:  map[string]bool{},
	}

	// 空布局返回空窗口。
	ps := a.ActivePaneScope()
	if emptyWin := buildVisibleMenuWindow(v, ps, menuSnapshot{}, true, 0, 120); len(emptyWin.refs) != 0 || emptyWin.topSpacer != 0 {
		t.Fatalf("空布局应返回零窗口，got=%+v", emptyWin)
	}

	// 中部视口只渲染局部可见窗口（远小于全量条目数），且首尾占位高度与 totalH 闭合。
	winMid := buildVisibleMenuWindow(v, ps, snap, true, 160, 100)
	if len(winMid.refs) == 0 || len(winMid.refs) >= len(layout.items) {
		t.Fatalf("中部虚拟窗口应仅渲染局部可见行，got=%d total=%d", len(winMid.refs), len(layout.items))
	}
	if winMid.topSpacer <= 0 || winMid.bottomSpacer <= 0 {
		t.Fatalf("中部滚动时首尾占位均应 > 0，top=%.1f bot=%.1f", winMid.topSpacer, winMid.bottomSpacer)
	}

	// 越界超大滚动偏移钳制至底部，末行可见且 bottomSpacer 为 0。
	winEnd := buildVisibleMenuWindow(v, ps, snap, true, 99999, 100)
	if len(winEnd.refs) == 0 || winEnd.bottomSpacer != 0 {
		t.Fatalf("越界偏移应钳制至底部且 bottomSpacer=0，got len=%d bot=%.1f", len(winEnd.refs), winEnd.bottomSpacer)
	}

	// 验证最小视口高度回退逻辑仍保留在 chat/modelmenu。
	if got := modelMenuViewportHeight(0, true); got != modelMenuMaxHeight-49 {
		t.Fatalf("searchable 回退视口高应为 %.1f，got=%.1f", modelMenuMaxHeight-49, got)
	}
	if got := modelMenuViewportHeight(0, false); got != modelMenuMaxHeight-14 {
		t.Fatalf("non-searchable 回退视口高应为 %.1f，got=%.1f", modelMenuMaxHeight-14, got)
	}

	// 通过挂载真实 ScrollView 验证 scrollModelMenuActiveIntoView 驱动 ScrollTo 的全链路行为。
	scroll := kit.EnsureScroll(&ps.ModelMenu.Scroll)
	viewH := ui.NewSignal(float32(100))
	tt := ui.NewTester(func() {
		ui.ScrollView().TrackScroll(scroll).Style(
			s.Width(280),
			s.Height(func() s.Length { return s.Px(viewH.Get()) }),
		).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Px(layout.totalH)))
		})
	}, 320, 200)
	tt.Frame()

	ps.ModelMenu.SetActive(len(layout.reachable)-1, true)
	v.scrollModelMenuActiveIntoView(ps, layout, viewH.Peek())
	tt.Frame()
	wantBottom := layout.totalH - 100
	if got := scroll.Y(); got != wantBottom {
		t.Fatalf("高亮末行后应滚至底部 %.1f，got=%.1f", wantBottom, got)
	}

	// 可见行再次触发滚动定位保持当前偏移不变。
	v.scrollModelMenuActiveIntoView(ps, layout, viewH.Peek())
	tt.Frame()
	if got := scroll.Y(); got != wantBottom {
		t.Fatalf("目标行已在视口内时偏移应保持 %.1f，got=%.1f", wantBottom, got)
	}

	// 测试高于视口的行（viewH=16 < rowHeight=28）：行跨越上下沿时上沿优先。
	viewH.Set(16)
	targetItem := layout.items[layout.activeToItem[5]]
	ps.ModelMenu.SetActive(5, true)
	scroll.ScrollTo(0, targetItem.top+6)
	tt.Frame()
	v.scrollModelMenuActiveIntoView(ps, layout, 16)
	tt.Frame()
	if got := scroll.Y(); got != targetItem.top {
		t.Fatalf("高于视口且跨越上下沿时应优先对齐上沿 %.1f，got=%.1f", targetItem.top, got)
	}
	// 当上沿已对齐但下沿超出短视口时，滚至下沿对齐。
	v.scrollModelMenuActiveIntoView(ps, layout, 16)
	tt.Frame()
	wantTallBottom := targetItem.top + targetItem.height - 16
	if got := scroll.Y(); got != wantTallBottom {
		t.Fatalf("高于视口且上沿已对齐时应滚至下沿对齐 %.1f，got=%.1f", wantTallBottom, got)
	}
}

func TestModelMenuEntryKeyboardScrollSearchCollapseAndFavorites(t *testing.T) {
	models := makeLargeModelMenuCatalog(24)
	a := &state.App{
		CurrentID: "s-menu-e3",
	}
	a.ReplaceModels(models)
	a.SetModelIdx(0)
	a.Prefs.SetReduceMotion("on")
	a.Prefs.SetStarredModels([]string{"openai/model-00"})
	a.EnsurePanes()
	a.Composer.Panes.Primary.SessionID = "s-menu-e3"
	ps := a.PaneScopeFor(a.Composer.Panes.Primary)

	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(24), s.Justify(s.End)).Children(func() {
			BuildModelTriggerFor(a, nil, false, a.Composer.Panes.Primary)
		})
		BuildModelMenuFor(a, nil, a.MainWindow(), a.ActivePaneScope())
	}, 640, 560)

	tt.Frame()
	if err := tt.Click("model-00"); err != nil {
		t.Fatalf("打开模型菜单失败：%v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if !ps.ModelMenu.IsOpen() {
		t.Fatal("点击触发器后模型菜单应已打开")
	}

	// 初始位于顶部：收藏与前部模型可见，末尾离屏模型未被虚拟窗口挂载。
	if _, ok := tt.AccessByRole(ui.RoleMenuItem, "model-23"); ok {
		t.Fatal("长列表位于顶部时末尾离屏行 model-23 不应被提前挂载")
	}

	// 连续按 ↓ 跨过首屏滚动至 model-20（收藏 1 条 + OpenAI 12 条 + Anthropic 第 9 条 = 21 步），再按 Enter 选中。
	// reachable 顺序：fav(0), openai(0..11), anthropic(12..23) -> index 21 对应 model-20。
	for range 21 {
		tt.Key(0, ui.KeyDown)
		tt.Frame()
	}
	if ps.ModelMenu.Active() != 21 {
		t.Fatalf("连续下移 21 次后 Active 应为 21，got=%d", ps.ModelMenu.Active())
	}
	if y := ps.ModelMenu.Scroll.Y(); y <= 0 {
		t.Fatalf("下移至离屏行后滚动偏移应 > 0，got=%.1f", y)
	}
	if _, ok := tt.AccessByRole(ui.RoleMenuItem, "model-20"); !ok {
		t.Fatalf("滚动后目标行 model-20 应进入虚拟可见窗口，texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if ps.ModelMenu.IsOpen() || a.ModelIdx() != 20 {
		t.Fatalf("按 Enter 后应关闭菜单并切换至 model-20 (idx=20)，got open=%v idx=%d", ps.ModelMenu.IsOpen(), a.ModelIdx())
	}

	// 重开后测试搜索收缩与高亮重置 + 收藏保留。
	if err := tt.Click("model-20"); err != nil {
		t.Fatalf("重开模型菜单失败：%v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	// 先折叠 OpenAI 分组头，验证折叠后该分组模型不可见。
	if err := tt.Click("OpenAI"); err != nil {
		t.Fatalf("点击 OpenAI 分组头折叠失败：%v", err)
	}
	tt.Frame()
	if !ps.ModelMenu.IsCollapsed("OpenAI") {
		t.Fatal("点击后 OpenAI 应处于折叠状态")
	}
	if _, ok := tt.AccessByRole(ui.RoleMenuItem, "model-05"); ok {
		t.Fatal("折叠 OpenAI 后不应展示 model-05")
	}

	// 搜索具体模型：即便组处于折叠态，搜索期间也应展开命中项，且 Enter 选中正确模型。
	ps.ModelMenu.SetQuery("model-05")
	ps.ModelMenu.SetActive(99, false)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleMenuItem, "model-05"); !ok {
		t.Fatalf("搜索 model-05 时应命中并展示 model-05，texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if ps.ModelMenu.IsOpen() || a.ModelIdx() != 5 {
		t.Fatalf("搜索收缩后按 Enter 应选中唯一命中 model-05 (idx=5)，got open=%v idx=%d", ps.ModelMenu.IsOpen(), a.ModelIdx())
	}

	// 验证收藏列表保持不变且仍可切换收藏。
	if !a.IsModelStarred("openai/model-00") {
		t.Fatal("收藏模型 openai/model-00 应保持收藏状态")
	}
	newView(a, nil).toggleModelStar("anthropic/model-20")
	if !a.IsModelStarred("anthropic/model-20") {
		t.Fatal("toggleModelStar 应添加新收藏模型")
	}

	assertModelMenuReactiveClean(t, tt)
}

func TestModelMenuAuxiliaryControlsPreserveKeyboardSubmitAndTabOrder(t *testing.T) {
	effortOpts := []llm.ThinkingOption{
		{ID: llm.ThinkingLow},
		{ID: llm.ThinkingHigh, IsDefault: true},
		{ID: llm.ThinkingMax},
	}
	models := makeLargeModelMenuCatalog(10)
	for i := range models {
		if i < 5 {
			models[i].ModelID = fmt.Sprintf("gpt-5-%02d", i)
			models[i].Name = fmt.Sprintf("gpt-5-%02d", i)
		} else {
			models[i].ModelID = fmt.Sprintf("claude-sonnet-%02d", i)
			models[i].Name = fmt.Sprintf("claude-sonnet-%02d", i)
		}
		models[i].SupportsThinking = true
		models[i].ThinkingOptions = effortOpts
		models[i].SupportsFastMode = true
	}

	a := &state.App{}
	a.ReplaceModels(models)
	a.SetModelIdx(0)
	a.Prefs.SetReduceMotion("on")
	cp := a.EnsurePanes().Primary
	ps := a.PaneScopeFor(cp)
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true
	m := locales.In("zh-Hans")

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(24), s.Justify(s.End)).Children(func() {
			BuildModelTriggerFor(a, nil, false, cp)
		})
		BuildModelMenuFor(a, nil, a.MainWindow(), ps)
	}, 640, 560)
	defer tt.Close()

	// 1. 搜索+侧栏态：点击品牌轨、收藏星、分组折叠、点阵滑杆、推理刻度与速度分段后，仍保留搜索焦点且 Enter 提交高亮模型。
	tt.Frame()
	if err := tt.Click("gpt-5-00"); err != nil {
		t.Fatalf("打开模型菜单失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click("Claude"); err != nil {
		t.Fatalf("点击 Claude 侧栏失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click(m.ModelMenuAll()); err != nil {
		t.Fatalf("点击全部模型侧栏失败：%v", err)
	}
	tt.Frame()
	if err := tt.Hover("gpt-5-01"); err != nil {
		t.Fatalf("悬停 gpt-5-01 失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click(m.ModelMenuFavoriteTooltip() + " gpt-5-01"); err != nil {
		t.Fatalf("点击收藏星失败：%v", err)
	}
	tt.Frame()
	if !a.IsModelStarred("openai/model-01") || !ps.ModelMenu.IsOpen() {
		t.Fatalf("点击收藏星后应加入收藏且菜单保持打开：starred=%v open=%v", a.IsModelStarred("openai/model-01"), ps.ModelMenu.IsOpen())
	}
	if err := tt.Click("OpenAI"); err != nil {
		t.Fatalf("点击 OpenAI 分组头折叠失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click("OpenAI"); err != nil {
		t.Fatalf("再次点击 OpenAI 分组头展开失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click("调整推理强度"); err != nil {
		t.Fatalf("点击推理强度滑杆失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click("最高"); err != nil {
		t.Fatalf("点击最高推理刻度失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click("快速"); err != nil {
		t.Fatalf("点击快速分段失败：%v", err)
	}
	tt.Frame()
	if ThinkingEffortForPane(a, nil, cp) != llm.ThinkingMax || !PaneFastModeActive(a, nil, cp) {
		t.Fatalf("底栏调节后推理与速度应生效：effort=%q fast=%v", ThinkingEffortForPane(a, nil, cp), PaneFastModeActive(a, nil, cp))
	}
	tt.Type("gpt-5-02")
	tt.Frame()
	if ps.ModelMenu.Query() != "gpt-5-02" {
		t.Fatalf("点击辅助控件后搜索框应保留输入焦点，query=%q", ps.ModelMenu.Query())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if ps.ModelMenu.IsOpen() || a.ModelIdx() != 2 {
		t.Fatalf("按 Enter 应提交高亮模型 gpt-5-02 并关闭菜单：open=%v idx=%d", ps.ModelMenu.IsOpen(), a.ModelIdx())
	}

	// 2. 键盘 Tab 仍可依次到达弹层内的辅助控件，保持完整键盘可达性。
	if err := tt.Click("gpt-5-02"); err != nil {
		t.Fatalf("重开模型菜单失败：%v", err)
	}
	tt.Frame()
	reached := map[string]bool{}
	for range 20 {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		for _, lbl := range []string{m.ModelMenuAll(), "调整推理强度", "低", "快速"} {
			if tt.Focused(lbl) {
				reached[lbl] = true
			}
		}
	}
	for _, lbl := range []string{m.ModelMenuAll(), "调整推理强度", "低", "快速"} {
		if !reached[lbl] {
			t.Fatalf("Tab 键应仍能到达辅助控件 %q，reached=%v", lbl, reached)
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 3. 紧凑无搜索框态（< 8 个模型）：点击触发按钮打开并点击推理刻度与速度分段后，Down+Enter 应提交高亮模型而非误触外侧触发器。
	compact := &state.App{}
	compact.ReplaceModels(models[:3])
	compact.SetModelIdx(0)
	compact.Prefs.SetReduceMotion("on")
	cpCompact := compact.EnsurePanes().Primary
	psCompact := compact.PaneScopeFor(cpCompact)
	ttCompact := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(24), s.Justify(s.End)).Children(func() {
			BuildModelTriggerFor(compact, nil, false, cpCompact)
		})
		BuildModelMenuFor(compact, nil, compact.MainWindow(), psCompact)
	}, 640, 480)
	defer ttCompact.Close()

	ttCompact.Frame()
	if err := ttCompact.Click("gpt-5-00"); err != nil {
		t.Fatalf("打开紧凑模型菜单失败：%v", err)
	}
	ttCompact.Frame()
	if err := ttCompact.Click("最高"); err != nil {
		t.Fatalf("紧凑态点击最高刻度失败：%v", err)
	}
	ttCompact.Frame()
	if err := ttCompact.Click("快速"); err != nil {
		t.Fatalf("紧凑态点击快速分段失败：%v", err)
	}
	ttCompact.Frame()
	ttCompact.Key(0, ui.KeyDown)
	ttCompact.Frame()
	ttCompact.Key(0, ui.KeyEnter)
	ttCompact.Frame()
	if psCompact.ModelMenu.IsOpen() || compact.ModelIdx() != 1 {
		t.Fatalf("紧凑态点击底栏控件后按 Down+Enter 应提交 model-01 并关闭菜单：open=%v idx=%d", psCompact.ModelMenu.IsOpen(), compact.ModelIdx())
	}
	assertModelMenuReactiveClean(t, tt)
	assertModelMenuReactiveClean(t, ttCompact)
}
