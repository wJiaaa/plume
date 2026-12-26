// settings_locale_roundtrip_test.go 端到端验证主设置弹窗在中文→英文→中文热切语言时文案原位更新、内容根容器与输入框句柄身份零重建、草稿与滚动位置完整保留。
package dialog_test

import (
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setdialog "plume/internal/app/settings/dialog"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/websearch"
	toolsext "plume/internal/core/agent/tools/ext"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/vault"
)

func assertNoSettingsRemakes(t *testing.T, phase string, remakes []ui.Remake) {
	t.Helper()
	for _, r := range remakes {
		if r.Remade() {
			t.Fatalf("%s 触发意外子树重建：%s made=%d retired=%d exiting=%d cause=%v", phase, r.At, r.Made, r.Retired, r.Exiting, r.Cause)
		}
	}
}

func assertNoDialogShellRemakes(t *testing.T, phase string, remakes []ui.Remake) {
	t.Helper()
	for _, r := range remakes {
		if r.Remade() && !strings.Contains(r.At, "/personalization/presets.go:") {
			t.Fatalf("%s 触发设置壳层/子页意外重建：%s made=%d retired=%d exiting=%d cause=%v", phase, r.At, r.Made, r.Retired, r.Exiting, r.Cause)
		}
	}
}

func TestSettingsOverlayLocaleSwitchPreservesDraftScrollAndHandles(t *testing.T) {
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	t.Run("websearch_input_handle_draft_scroll_and_zero_remake", func(t *testing.T) {
		h := newSettingsHarness(t)
		defer h.tester.Close()
		defer h.tester.SetLocale("")

		store, err := websearch.NewSettingsStore(websearch.DefaultSettingsPath(h.app.DataDir), vault.New(h.app.DataDir))
		if err != nil {
			t.Fatalf("创建 websearch.SettingsStore 失败：%v", err)
		}
		h.app.RT.Ext.ExtBundle = &toolsext.Bundle{WebSearchStore: store}
		h.app.Prefs.SetReduceMotion("on")
		h.app.Settings.SetOpen(true)
		h.app.Settings.SetSection(state.SecWebSearch)
		h.tester.Resize(1120, 480)
		h.settle()

		// 1. 初始中文态：核对左侧导航、顶层面包屑与网页搜索子页文案。
		for _, want := range []string{
			zh.SettingsTitle(),
			zh.SettingsNavGeneral(),
			zh.SettingsNavWebSearch(),
			zh.SidxWebSubtitle(),
			zh.SidxWebTitle(),
		} {
			if !h.tester.HasText(want) {
				t.Fatalf("初始中文态缺少预期文案 %q，texts=%v", want, h.tester.Texts())
			}
		}

		// 2. 展开 Tavily 密钥输入框，输入未保存草稿，再滚动 SettingsScroll 至非零位置。
		wst := setdialog.WebSearchStateForTest(&h.app.dialogHost)
		wst.FocusField = "key-tavily"
		wst.Notify()
		h.tester.Frame()

		inputPtr := wst.KeyHandles[websearch.KeyTavily]
		if inputPtr == nil || !inputPtr.Valid() || inputPtr.ID() == 0 {
			t.Fatalf("Tavily 密钥输入框句柄未就绪：ptr=%v", inputPtr)
		}
		inputBefore := *inputPtr
		inputBefore.Focus()
		h.tester.Frame()

		const draftKey = "tvly-unsaved-draft-42"
		h.tester.Type(draftKey)
		h.tester.Frame()
		if !strings.Contains(wst.DraftKeys[websearch.KeyTavily], draftKey) {
			t.Fatalf("Tavily 密钥草稿未写入状态：draft=%q", wst.DraftKeys[websearch.KeyTavily])
		}

		scroll := kit.EnsureScroll(&h.app.Settings.SettingsScroll)
		maxY := ui.Untrack(scroll.MaxY)
		if maxY <= 20 {
			t.Fatalf("SettingsScroll 期望存在可滚动余量以便验证滚动保留，maxY=%.1f", maxY)
		}
		targetY := min(float32(120), maxY)
		scroll.ScrollTo(0, targetY)
		h.tester.Frame()
		beforeScrollY := ui.Untrack(scroll.Y)
		assertNear(t, "初始 SettingsScroll.Y", beforeScrollY, targetY)

		// 3. 热切 zh-Hans -> en：全树 0 重建，导航/面包屑/子页文案即时切换，输入框句柄、草稿与滚动位置完整保留。
		remakesBeforeEN := len(h.tester.Remakes())
		h.tester.SetLocale("en")
		h.tester.Frame()

		assertNoSettingsRemakes(t, "websearch zh-Hans->en", h.tester.Remakes()[remakesBeforeEN:])
		if cur := wst.KeyHandles[websearch.KeyTavily]; cur == nil || *cur != inputBefore || cur.ID() != inputBefore.ID() || !inputBefore.Valid() {
			t.Fatalf("切英文后输入框句柄被重建：before=%d valid=%v after=%v", inputBefore.ID(), inputBefore.Valid(), cur)
		}
		if !strings.Contains(wst.DraftKeys[websearch.KeyTavily], draftKey) {
			t.Fatalf("切英文后输入框草稿丢失：draft=%q", wst.DraftKeys[websearch.KeyTavily])
		}
		assertNear(t, "切英文后 SettingsScroll.Y", ui.Untrack(scroll.Y), beforeScrollY)
		for _, want := range []string{
			en.SettingsTitle(),
			en.SettingsNavGeneral(),
			en.SettingsNavWebSearch(),
			en.SidxWebSubtitle(),
			en.SidxWebTitle(),
		} {
			if !h.tester.HasText(want) {
				t.Fatalf("切英文后缺少目标语言文案 %q，texts=%v", want, h.tester.Texts())
			}
		}
		for _, stale := range []string{
			zh.SettingsTitle(),
			zh.SettingsNavGeneral(),
			zh.SettingsNavWebSearch(),
			zh.SidxWebSubtitle(),
		} {
			if h.tester.HasText(stale) {
				t.Fatalf("切英文后残留旧中文文案 %q，texts=%v", stale, h.tester.Texts())
			}
		}

		// 4. 热切 en -> zh-Hans：全树 0 重建、原位恢复中文、草稿与滚动偏移完整保留。
		remakesBeforeZH := len(h.tester.Remakes())
		h.tester.SetLocale("zh-Hans")
		h.tester.Frame()

		assertNoSettingsRemakes(t, "websearch en->zh-Hans", h.tester.Remakes()[remakesBeforeZH:])
		if cur := wst.KeyHandles[websearch.KeyTavily]; cur == nil || *cur != inputBefore || cur.ID() != inputBefore.ID() || !inputBefore.Valid() {
			t.Fatalf("切回中文后输入框句柄被重建：before=%d valid=%v", inputBefore.ID(), inputBefore.Valid())
		}
		if !strings.Contains(wst.DraftKeys[websearch.KeyTavily], draftKey) {
			t.Fatalf("切回中文后输入框草稿丢失：draft=%q", wst.DraftKeys[websearch.KeyTavily])
		}
		assertNear(t, "切回中文后 SettingsScroll.Y", ui.Untrack(scroll.Y), beforeScrollY)
		for _, want := range []string{
			zh.SettingsTitle(),
			zh.SettingsNavGeneral(),
			zh.SettingsNavWebSearch(),
			zh.SidxWebSubtitle(),
			zh.SidxWebTitle(),
		} {
			if !h.tester.HasText(want) {
				t.Fatalf("切回中文后未恢复文案 %q，texts=%v", want, h.tester.Texts())
			}
		}
		assertCleanDialogTestSignals(t, h.tester)
	})

	t.Run("personalization_multiline_draft_and_scroll", func(t *testing.T) {
		h := newSettingsHarness(t)
		defer h.tester.Close()
		defer h.tester.SetLocale("")

		h.app.Prefs.SetReduceMotion("on")
		h.app.Settings.SetOpen(true)
		h.app.Settings.SetSection(state.SecPersonalization)
		h.tester.Resize(1120, 520)
		h.settle()

		pst := setdialog.PersonalizationStateForTest(&h.app.dialogHost)
		inputBefore := pst.InstructionsHandle
		if !inputBefore.Valid() || inputBefore.ID() == 0 {
			t.Fatalf("个性化指令输入框句柄未就绪：valid=%v id=%d", inputBefore.Valid(), inputBefore.ID())
		}
		inputBefore.Focus()
		h.tester.Frame()
		const draftText = "keep-this-unsaved-draft-42"
		h.tester.Type(draftText)
		h.tester.Frame()
		if !strings.Contains(pst.InstructionsDraft, draftText) || !hasTextFieldValue(h.tester, pst.InstructionsDraft) {
			t.Fatalf("输入草稿未写入表单状态或控件：draft=%q", pst.InstructionsDraft)
		}

		scroll := kit.EnsureScroll(&h.app.Settings.SettingsScroll)
		maxY := ui.Untrack(scroll.MaxY)
		if maxY <= 20 {
			t.Fatalf("个性化页 SettingsScroll 期望存在可滚动余量，maxY=%.1f", maxY)
		}
		targetY := min(float32(120), maxY)
		scroll.ScrollTo(0, targetY)
		h.tester.Frame()
		beforeScrollY := ui.Untrack(scroll.Y)
		assertNear(t, "个性化页初始 SettingsScroll.Y", beforeScrollY, targetY)

		remakesBeforeEN := len(h.tester.Remakes())
		h.tester.SetLocale("en")
		h.tester.Frame()

		assertNoDialogShellRemakes(t, "personalization zh-Hans->en", h.tester.Remakes()[remakesBeforeEN:])
		if pst.InstructionsHandle != inputBefore || pst.InstructionsHandle.ID() != inputBefore.ID() || !inputBefore.Valid() {
			t.Fatalf("切英文后输入框句柄被重建：before=%d valid=%v after=%d", inputBefore.ID(), inputBefore.Valid(), pst.InstructionsHandle.ID())
		}
		if !strings.Contains(pst.InstructionsDraft, draftText) || !hasTextFieldValue(h.tester, pst.InstructionsDraft) {
			t.Fatalf("切英文后输入框草稿丢失：draft=%q", pst.InstructionsDraft)
		}
		assertNear(t, "切英文后 SettingsScroll.Y", ui.Untrack(scroll.Y), beforeScrollY)
		for _, want := range []string{
			en.SettingsTitle(),
			en.SettingsNavPersonalization(),
			en.SettingsPersonalizationSubtitle(),
			en.PersonalizationToneTitle(),
		} {
			if !h.tester.HasText(want) {
				t.Fatalf("切英文后缺少 %q，texts=%v", want, h.tester.Texts())
			}
		}

		remakesBeforeZH := len(h.tester.Remakes())
		h.tester.SetLocale("zh-Hans")
		h.tester.Frame()

		assertNoDialogShellRemakes(t, "personalization en->zh-Hans", h.tester.Remakes()[remakesBeforeZH:])
		if pst.InstructionsHandle != inputBefore || pst.InstructionsHandle.ID() != inputBefore.ID() || !inputBefore.Valid() {
			t.Fatalf("切回中文后输入框句柄被重建：before=%d valid=%v after=%d", inputBefore.ID(), inputBefore.Valid(), pst.InstructionsHandle.ID())
		}
		if !strings.Contains(pst.InstructionsDraft, draftText) || !hasTextFieldValue(h.tester, pst.InstructionsDraft) {
			t.Fatalf("切回中文后输入框草稿丢失：draft=%q", pst.InstructionsDraft)
		}
		assertNear(t, "切回中文后 SettingsScroll.Y", ui.Untrack(scroll.Y), beforeScrollY)
		assertCleanDialogTestSignals(t, h.tester)
	})
}

func TestSettingsOverlayGeneralModelsAndArchivedLocaleSwitch(t *testing.T) {
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	t.Run("general_root_container_scroll_and_always_allow", func(t *testing.T) {
		h := newSettingsHarness(t)
		defer h.tester.Close()
		defer h.tester.SetLocale("")

		h.app.Prefs.SetReduceMotion("on")
		if err := h.app.RT.Data.AlwaysAllow.Grant(agent.AlwaysAllowGrant{
			Plugin:  "plume.tools",
			Subject: "browser:site:https://example.com",
		}); err != nil {
			t.Fatalf("写入永久授权测试样本失败：%v", err)
		}

		// 借由常规页插件嵌入槽位观测内容根容器句柄身份与构建/卸载次数。
		var contentRoot ui.Element
		contentBuilds, contentUnmounts := 0, 0
		h.app.dialogHost.Plugins = &setdialog.PluginSlotsHost{
			BuildGeneralSettings: func() {
				contentBuilds++
				ui.OnCleanup(func() { contentUnmounts++ })
				contentRoot = ui.Box().Key("settings-general-identity-probe").Style(s.Width(1), s.Height(1))
			},
		}

		h.app.Settings.SetOpen(true)
		h.app.Settings.SetSection(state.SecGeneral)
		h.settle()

		if contentBuilds != 1 || contentUnmounts != 0 || !contentRoot.Valid() || contentRoot.ID() == 0 {
			t.Fatalf("常规页内容根容器初始挂载异常：builds=%d unmounts=%d valid=%v id=%d",
				contentBuilds, contentUnmounts, contentRoot.Valid(), contentRoot.ID())
		}
		rootBefore := contentRoot

		scroll := kit.EnsureScroll(&h.app.Settings.SettingsScroll)
		scroll.ScrollTo(0, 180)
		h.tester.Frame()
		beforeScrollY := ui.Untrack(scroll.Y)
		assertNear(t, "常规页初始滚动位置", beforeScrollY, 180)

		// 验证 zh-Hans -> en -> zh-Hans 期间根容器句柄零重建、滚动位置保留、常规页各子块均原位切换。
		remakesBeforeEN := len(h.tester.Remakes())
		h.tester.SetLocale("en")
		h.tester.Frame()

		assertNoSettingsRemakes(t, "general zh->en", h.tester.Remakes()[remakesBeforeEN:])
		if contentBuilds != 1 || contentUnmounts != 0 || contentRoot != rootBefore || !rootBefore.Valid() {
			t.Fatalf("切英文后常规页内容根容器被销毁重建：builds=%d unmounts=%d valid=%v",
				contentBuilds, contentUnmounts, rootBefore.Valid())
		}
		assertNear(t, "常规页切英文后滚动位置", ui.Untrack(scroll.Y), beforeScrollY)
		for _, want := range []string{
			en.SettingsTitle(),
			en.SettingsNavGeneral(),
			"Scratch Workspace",
			en.SettingsAlwaysAllowTitle(),
			en.SettingsAlwaysAllowCount(1),
		} {
			if !h.tester.HasText(want) {
				t.Fatalf("常规页切英文后缺少 %q，texts=%v", want, h.tester.Texts())
			}
		}

		// 滚至权限分组使「管理」按钮进入视口，打开「以后不再问」管理弹窗后热切中文，验证弹窗内分组标题与授权描述原位切换且零重建。
		if btn, ok := h.tester.AccessByRole(ui.RoleButton, en.SettingsAlwaysAllowManage()); ok {
			scroll.ScrollTo(0, max(float32(0), ui.Untrack(scroll.Y)+btn.Bounds.Y-260))
			h.tester.Frame()
		}
		beforeDialogScrollY := ui.Untrack(scroll.Y)
		if err := h.tester.Click(en.SettingsAlwaysAllowManage()); err != nil {
			t.Fatalf("点击管理永久授权按钮失败：%v", err)
		}
		h.tester.Frame()
		if !h.tester.HasText(en.SettingsAlwaysAllowGroupSites()) || !h.tester.HasText(en.SettingsAlwaysAllowVisit("example.com")) {
			t.Fatalf("英文态永久授权弹窗缺少分组或条目文案，texts=%v", h.tester.Texts())
		}

		remakesBeforeZH := len(h.tester.Remakes())
		h.tester.SetLocale("zh-Hans")
		h.tester.Frame()

		assertNoSettingsRemakes(t, "general+always-allow en->zh", h.tester.Remakes()[remakesBeforeZH:])
		if contentBuilds != 1 || contentUnmounts != 0 || contentRoot != rootBefore || !rootBefore.Valid() {
			t.Fatalf("切回中文后常规页内容根容器被销毁重建：builds=%d unmounts=%d valid=%v",
				contentBuilds, contentUnmounts, rootBefore.Valid())
		}
		assertNear(t, "常规页切回中文后滚动位置", ui.Untrack(scroll.Y), beforeDialogScrollY)
		for _, want := range []string{
			zh.SettingsTitle(),
			zh.SettingsNavGeneral(),
			"聊天临时工作区",
			zh.SettingsAlwaysAllowTitle(),
			zh.SettingsAlwaysAllowGroupSites(),
			zh.SettingsAlwaysAllowVisit("example.com"),
		} {
			if !h.tester.HasText(want) {
				t.Fatalf("常规页与永久授权弹窗切回中文后缺少 %q，texts=%v", want, h.tester.Texts())
			}
		}
		assertCleanDialogTestSignals(t, h.tester)
	})

	t.Run("models_editor_draft_and_handle", func(t *testing.T) {
		h := newSettingsHarness(t)
		defer h.tester.Close()
		defer h.tester.SetLocale("")

		h.app.Prefs.SetReduceMotion("on")
		h.app.setTestProvider(testProvider)
		h.app.Settings.SetOpen(true)
		h.app.Settings.SetSection(state.SecModels)
		h.settle()

		keyHandleBefore := h.app.Settings.SettingsModels.KeyH
		if !keyHandleBefore.Valid() || keyHandleBefore.ID() == 0 {
			t.Fatalf("模型供应商 API Key 输入框句柄未就绪：valid=%v id=%d", keyHandleBefore.Valid(), keyHandleBefore.ID())
		}
		keyHandleBefore.Focus()
		h.tester.Frame()
		const keyDraft = "sk-unsaved-draft-987"
		h.tester.Type(keyDraft)
		h.tester.Frame()
		if !strings.Contains(h.app.Settings.SettingsModels.DraftAPIKey, keyDraft) {
			t.Fatalf("模型页 API Key 草稿未写入状态：draft=%q", h.app.Settings.SettingsModels.DraftAPIKey)
		}

		remakesBeforeEN := len(h.tester.Remakes())
		h.tester.SetLocale("en")
		h.tester.Frame()

		assertNoSettingsRemakes(t, "models zh->en", h.tester.Remakes()[remakesBeforeEN:])
		if h.app.Settings.SettingsModels.KeyH != keyHandleBefore || !keyHandleBefore.Valid() {
			t.Fatalf("模型页切英文后 API Key 句柄被重建：before=%d after=%d valid=%v",
				keyHandleBefore.ID(), h.app.Settings.SettingsModels.KeyH.ID(), keyHandleBefore.Valid())
		}
		if !strings.Contains(h.app.Settings.SettingsModels.DraftAPIKey, keyDraft) {
			t.Fatalf("模型页切英文后草稿丢失：draft=%q", h.app.Settings.SettingsModels.DraftAPIKey)
		}
		for _, want := range []string{
			en.SettingsNavModels(),
			en.ProviderConnectionSection(),
			en.ProviderApiFormat(),
		} {
			if !h.tester.HasText(want) {
				t.Fatalf("模型页切英文后缺少 %q，texts=%v", want, h.tester.Texts())
			}
		}

		remakesBeforeZH := len(h.tester.Remakes())
		h.tester.SetLocale("zh-Hans")
		h.tester.Frame()

		assertNoSettingsRemakes(t, "models en->zh", h.tester.Remakes()[remakesBeforeZH:])
		if h.app.Settings.SettingsModels.KeyH != keyHandleBefore || !keyHandleBefore.Valid() {
			t.Fatalf("模型页切回中文后 API Key 句柄被重建")
		}
		if !strings.Contains(h.app.Settings.SettingsModels.DraftAPIKey, keyDraft) {
			t.Fatalf("模型页切回中文后草稿丢失：draft=%q", h.app.Settings.SettingsModels.DraftAPIKey)
		}
		if !h.tester.HasText(zh.ProviderConnectionSection()) {
			t.Fatalf("模型页切回中文后未恢复文案 %q，texts=%v", zh.ProviderConnectionSection(), h.tester.Texts())
		}
		assertCleanDialogTestSignals(t, h.tester)
	})

	t.Run("archived_search_draft_and_loose_group", func(t *testing.T) {
		h := newSettingsHarness(t)
		defer h.tester.Close()
		defer h.tester.SetLocale("")

		h.app.Prefs.SetReduceMotion("on")
		h.app.Sessions = []session.Summary{{
			ID:           "arch-1",
			Title:        "Alpha Archived Chat",
			Archived:     true,
			MessageCount: 4,
			UpdatedAt:    time.Now().Add(-2 * time.Hour).Unix(),
		}}
		h.app.Settings.SetOpen(true)
		h.app.Settings.SetSection(state.SecArchived)
		h.settle()

		// 在归档搜索输入框输入草稿。
		var searchRect ui.Rect
		foundSearch := false
		for _, info := range h.tester.AccessAll() {
			if info.Role == ui.RoleTextField {
				searchRect = info.Bounds
				foundSearch = true
				break
			}
		}
		if !foundSearch {
			t.Fatalf("找不到归档页搜索框，access=%+v", h.tester.AccessAll())
		}
		h.tester.ClickAt(ui.Point{X: searchRect.X + searchRect.W/2, Y: searchRect.Y + searchRect.H/2})
		h.tester.Frame()
		h.tester.Type("alpha")
		h.tester.Frame()
		if h.app.Settings.ArchivedQuery != "alpha" {
			t.Fatalf("归档页搜索草稿未生效：query=%q", h.app.Settings.ArchivedQuery)
		}

		remakesBeforeEN := len(h.tester.Remakes())
		h.tester.SetLocale("en")
		h.tester.Frame()

		assertNoSettingsRemakes(t, "archived zh->en", h.tester.Remakes()[remakesBeforeEN:])
		if h.app.Settings.ArchivedQuery != "alpha" || !hasTextFieldValue(h.tester, "alpha") {
			t.Fatalf("归档页切英文后搜索草稿丢失：query=%q", h.app.Settings.ArchivedQuery)
		}
		for _, want := range []string{
			en.SettingsNavArchived(),
			en.SettingsArchivedSubtitle(),
			en.SettingsArchivedLooseGroup(),
			en.SettingsArchivedClearAll(),
		} {
			if !h.tester.HasText(want) {
				t.Fatalf("归档页切英文后缺少 %q，texts=%v", want, h.tester.Texts())
			}
		}

		remakesBeforeZH := len(h.tester.Remakes())
		h.tester.SetLocale("zh-Hans")
		h.tester.Frame()

		assertNoSettingsRemakes(t, "archived en->zh", h.tester.Remakes()[remakesBeforeZH:])
		if h.app.Settings.ArchivedQuery != "alpha" || !hasTextFieldValue(h.tester, "alpha") {
			t.Fatalf("归档页切回中文后搜索草稿丢失：query=%q", h.app.Settings.ArchivedQuery)
		}
		for _, want := range []string{
			zh.SettingsNavArchived(),
			zh.SettingsArchivedLooseGroup(),
			zh.SettingsArchivedClearAll(),
		} {
			if !h.tester.HasText(want) {
				t.Fatalf("归档页切回中文后未恢复 %q，texts=%v", want, h.tester.Texts())
			}
		}
		assertCleanDialogTestSignals(t, h.tester)
	})
}
