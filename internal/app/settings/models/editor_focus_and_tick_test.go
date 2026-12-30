// editor_focus_and_tick_test.go 验证模型设置页测速 tick 推进零设置壳层/页面列表扰动且重命名框不失焦、API Key 输入与行更多锚点稳定。
package models

import (
	"net/http"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/prefs"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestElapsedTickNoSettingsShellBroadcastAndRenameKeepsFocus(t *testing.T) {
	updates := make(chan func(), 64)
	drain := func() {
		for {
			select {
			case fn := <-updates:
				fn()
			default:
				return
			}
		}
	}
	a := &state.App{
		DataDir: t.TempDir(),
		RT:      &state.Runtime{},
		Prefs:   prefs.NewStore(prefs.DefaultPreferences()),
		Providers: []llm.ProviderConfig{
			{
				ID:      "prov-1",
				Name:    "OpenAI Custom",
				API:     llm.APIOpenAIChat,
				BaseURL: "https://api.example.com/v1",
				Enabled: true,
				Models: []llm.ProviderModel{
					{ModelID: "gpt-5", Name: "GPT-5", ContextWindow: 128000, MaxOutputTokens: 16384},
				},
			},
		},
	}
	a.Settings.SetOpen(true)
	a.Settings.SetSection(statenav.SecModels)
	a.RT.BindDispatch(func(fn func()) {
		select {
		case updates <- fn:
		default:
		}
	})
	a.ProviderHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	host := &Host{Providers: &setproviders.Host{NotifyPopoutWindows: func() {}}}
	st := host.ModelsState()
	st.SelectedID = "prov-1"
	t.Cleanup(func() {
		setproviders.CancelProviderTest(a, host.Providers, "prov-1", "")
		drain()
	})

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	m := locales.In("zh-Hans")

	shellSigBumps := 0
	pageRevBumps := 0
	overlayRevBumps := 0
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		first := true
		ui.Watch(func() [2]any {
			return [2]any{a.Settings.WatchOpen(), a.Settings.WatchSection()}
		}, func(_, _ [2]any) {
			if first {
				first = false
				return
			}
			shellSigBumps++
		})
		firstPage := true
		ui.Watch(st.WatchPageRev, func(_, _ uint64) {
			if firstPage {
				firstPage = false
				return
			}
			pageRevBumps++
		})
		firstOverlay := true
		ui.Watch(st.WatchOverlayRev, func(_, _ uint64) {
			if firstOverlay {
				firstOverlay = false
				return
			}
			overlayRevBumps++
		})
		BuildModelsPage(a, host)
		BuildSettingsModelsOverlays(a, host)
	}, 1024, 860)
	tester.Frame()

	// 标题栏仅保留供应商名称，不再在名称下方重复展示 API 格式与模型数量摘要。
	if summary := m.ProviderSummary(llm.APIFormatLabel(llm.APIOpenAIChat), 1); tester.HasText(summary) {
		t.Fatalf("常规供应商标题栏不应渲染冗余摘要 %q，texts=%v", summary, tester.Texts())
	}

	// 1. 点击供应商标题重命名按钮进入重命名输入态并确认聚焦。
	if err := tester.Click(m.ProviderRename()); err != nil {
		t.Fatalf("点击供应商标题重命名按钮失败：%v", err)
	}
	tester.Frame()
	if !st.Renaming || !st.RenameH.Valid() || !st.RenameH.Focused() {
		t.Fatalf("进入重命名后输入框应处于聚焦态：renaming=%v valid=%v focused=%v",
			st.Renaming, st.RenameH.Valid(), st.RenameH.Valid() && st.RenameH.Focused())
	}

	// 2. 启动真实测速并推进独立 elapsed tick 信号，验证不惊动设置壳层/页面列表且重命名框全程不失焦。
	setproviders.RunProviderTest(a, host.Providers, "prov-1", "")
	tester.Frame()

	shellSigBumps = 0
	pageRevBeforeTick := pageRevBumps
	overlayRevBeforeTick := overlayRevBumps
	tick := st.EnsureTestElapsedTick()
	for i := 0; i < 3; i++ {
		drain()
		tick.Set(tick.Peek() + 1)
		tester.Frame()
		if shellSigBumps != 0 || pageRevBumps != pageRevBeforeTick || overlayRevBumps != overlayRevBeforeTick {
			t.Fatalf("第 %d 次测速 elapsed tick 不得惊动设置壳层、页面或浮层信号，shell=%d page=%d->%d overlay=%d->%d",
				i+1, shellSigBumps, pageRevBeforeTick, pageRevBumps, overlayRevBeforeTick, overlayRevBumps)
		}
		if !st.RenameH.Valid() || !st.RenameH.Focused() {
			t.Fatalf("第 %d 次测速 elapsed tick 后重命名输入框失焦", i+1)
		}
	}

	// 3. 在重命名框继续输入，验证焦点仍稳定接收键盘文本。
	tester.Type("X")
	tester.Frame()
	if st.DraftName == "OpenAI Custom" {
		t.Fatalf("测速 tick 后重命名输入框应持续接收输入，DraftName=%q", st.DraftName)
	}

	// 退出重命名并取消测速，测试 API Key 输入与行更多菜单锚点零壳层/列表扰动。
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	setproviders.CancelProviderTest(a, host.Providers, "prov-1", "")
	drain()
	tester.Frame()

	// 点击 API Key 输入框并键入草稿，验证 KeyH 不失焦且不重建。
	if !st.KeyH.Valid() {
		t.Fatal("API Key 输入框句柄应有效")
	}
	keyBounds := st.KeyH.Bounds()
	tester.ClickAt(ui.Point{X: keyBounds.X + keyBounds.W/2, Y: keyBounds.Y + keyBounds.H/2})
	tester.Frame()
	shellSigBumps = 0
	pageRevBeforeKey := pageRevBumps
	overlayRevBeforeKey := overlayRevBumps
	tester.Type("sk-test-12345")
	tester.Frame()
	if !st.KeyH.Focused() {
		t.Fatal("输入 API Key 期间输入框不应失焦")
	}
	if shellSigBumps != 0 || pageRevBumps != pageRevBeforeKey || overlayRevBumps != overlayRevBeforeKey {
		t.Fatalf("输入 API Key 草稿期间不应惊动壳层或页面列表，shell=%d page=%d->%d overlay=%d->%d",
			shellSigBumps, pageRevBeforeKey, pageRevBumps, overlayRevBeforeKey, overlayRevBumps)
	}

	// 点击模型行「更多」锚点按钮：仅走私有行菜单信号，零壳层扰动且不惊动页面列表，弹层成功展开。
	moreAnchor := st.RowMenuHandleFor("prov-1", "gpt-5")
	if !moreAnchor.Valid() {
		t.Fatal("模型行更多按钮锚点应有效")
	}
	pageRevBeforeMore := pageRevBumps
	overlayRevBeforeMore := overlayRevBumps
	moreRect := moreAnchor.Bounds()
	tester.ClickAt(ui.Point{X: moreRect.X + moreRect.W/2, Y: moreRect.Y + moreRect.H/2})
	tester.Frame()
	if st.RowMenuModelID != "gpt-5" {
		t.Fatalf("点击行更多按钮应打开行菜单，RowMenuModelID=%q", st.RowMenuModelID)
	}
	if shellSigBumps != 0 || pageRevBumps != pageRevBeforeMore || overlayRevBumps <= overlayRevBeforeMore {
		t.Fatalf("打开行更多菜单应仅走私有行菜单信号，不得惊动壳层或重绘列表，shell=%d pageRev=%d->%d overlayRev=%d->%d",
			shellSigBumps, pageRevBeforeMore, pageRevBumps, overlayRevBeforeMore, overlayRevBumps)
	}
	if !moreAnchor.Valid() {
		t.Fatal("打开行更多菜单后锚点按钮不应被销毁")
	}

	assertCleanModelsSignals(t, tester)
}

func TestProviderSelectionFallbackKeepsSignalInSync(t *testing.T) {
	provA := llm.ProviderConfig{
		ID:      "prov-a",
		Name:    "Provider Alpha",
		API:     llm.APIOpenAIChat,
		BaseURL: "https://alpha.example.com/v1",
		Enabled: true,
	}
	provB := llm.ProviderConfig{
		ID:      "prov-b",
		Name:    "Provider Beta",
		API:     llm.APIOpenAIChat,
		BaseURL: "https://beta.example.com/v1",
		Enabled: true,
	}
	a := &state.App{
		DataDir:   t.TempDir(),
		RT:        &state.Runtime{},
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		Providers: []llm.ProviderConfig{provA, provB},
	}
	a.Settings.SetOpen(true)
	a.Settings.SetSection(statenav.SecModels)
	// 初始 SelectedID 留空，验证首次挂载默认落位到首项且 WatchSelectedID() 同步。
	host := &Host{Providers: &setproviders.Host{NotifyPopoutWindows: func() {}}}
	st := host.ModelsState()
	p := theme.Compute(false, theme.AccentBlue, 0.5)

	var watchedID string
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.DynamicOn(st.WatchSelectedID, func(id string) {
			watchedID = id
		})
		BuildModelsPage(a, host)
	}, 1024, 720)
	defer tester.Close()
	tester.Frame()
	tester.Frame()

	if st.SelectedID != "prov-a" || watchedID != "prov-a" || ui.Untrack(st.WatchSelectedID) != "prov-a" {
		t.Fatalf("首帧默认选中首项后字段与信号必须一致：SelectedID=%q watchedID=%q sig=%q",
			st.SelectedID, watchedID, ui.Untrack(st.WatchSelectedID))
	}
	if st.DraftForID != "prov-a" || st.DraftName != "Provider Alpha" {
		t.Fatalf("首帧编辑器草稿应已同步至 prov-a：forID=%q name=%q", st.DraftForID, st.DraftName)
	}

	// 1. 切换到 prov-b，随后从供应商列表移除 prov-b 并仅递增 PageRev，验证自动回落到 prov-a 且信号同步不失步。
	setproviders.SelectSettingsProvider(a, host.Providers, "prov-b")
	tester.Frame()
	if st.SelectedID != "prov-b" || watchedID != "prov-b" {
		t.Fatalf("切到 prov-b 后应同步更新：SelectedID=%q watchedID=%q", st.SelectedID, watchedID)
	}

	a.Providers = []llm.ProviderConfig{provA}
	st.BumpPageRev()
	tester.Frame()
	tester.Frame()
	if st.SelectedID != "prov-a" || watchedID != "prov-a" || ui.Untrack(st.WatchSelectedID) != "prov-a" {
		t.Fatalf("移除当前选中供应商后字段与 WatchSelectedID() 不得失步：SelectedID=%q watchedID=%q sig=%q",
			st.SelectedID, watchedID, ui.Untrack(st.WatchSelectedID))
	}
	if st.DraftForID != "prov-a" || st.DraftName != "Provider Alpha" {
		t.Fatalf("回落到 prov-a 后草稿应同步：forID=%q name=%q", st.DraftForID, st.DraftName)
	}

	// 2. 重新加入 prov-b 并再次选中，验证信号未停留在陈旧的 "prov-b" 而漏发通知。
	a.Providers = []llm.ProviderConfig{provA, provB}
	st.BumpPageRev()
	tester.Frame()
	setproviders.SelectSettingsProvider(a, host.Providers, "prov-b")
	tester.Frame()
	if st.SelectedID != "prov-b" || watchedID != "prov-b" || ui.Untrack(st.WatchSelectedID) != "prov-b" {
		t.Fatalf("重新加入并选中 prov-b 后 WatchSelectedID() 应正常触发：SelectedID=%q watchedID=%q sig=%q",
			st.SelectedID, watchedID, ui.Untrack(st.WatchSelectedID))
	}

	// 3. 清空全部供应商后字段与信号应同步归零。
	a.Providers = nil
	st.BumpPageRev()
	tester.Frame()
	tester.Frame()
	if st.SelectedID != "" || watchedID != "" || ui.Untrack(st.WatchSelectedID) != "" {
		t.Fatalf("清空供应商后字段与 WatchSelectedID() 应归零：SelectedID=%q watchedID=%q sig=%q",
			st.SelectedID, watchedID, ui.Untrack(st.WatchSelectedID))
	}

	assertCleanModelsSignals(t, tester)
}
