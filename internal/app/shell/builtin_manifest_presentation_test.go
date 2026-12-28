// builtin_manifest_presentation_test.go 锁定 7 个纯契约内置插件清单分类/图标以及原生内置模块（plume.usage、plume.worktree、plume.session-status-cards、plume.browser、plume.preview）的目录展示。
package shell

import (
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	pluginhost "plume/internal/plugin/host"
	"plume/internal/ui/tokens/icons"
)

func TestBuiltinManifestPresentationMatchesCatalogAndEntries(t *testing.T) {
	h, pluginRT := newBuiltinPluginsHarness(t)

	wantMeta := map[string]struct {
		category pluginapi.PluginCategory
		icon     string
	}{
		"plume.festival":      {pluginapi.CategoryAppearance, "calendar"},
		"plume.sessions":      {pluginapi.CategoryCollaboration, "messages-square"},
		"plume.spawn-session": {pluginapi.CategoryCollaboration, "git-fork"},
		"plume.side-chat":     {pluginapi.CategoryCollaboration, "messages-square"},
		"plume.subagents":     {pluginapi.CategoryCollaboration, "bot"},
		"plume.image":         {pluginapi.CategoryWorkspace, "images"},
		"plume.bots":          {pluginapi.CategoryCollaboration, "orbit"},
	}
	seen := 0
	for _, e := range pluginRT.CatalogSnapshot() {
		if e.Origin != string(pluginhost.OriginBuiltin) {
			continue
		}
		want, ok := wantMeta[e.ID]
		if !ok {
			t.Fatalf("内置插件 %s 缺少分类与图标期望", e.ID)
		}
		seen++
		if e.Category != want.category || e.Icon != want.icon {
			t.Fatalf("内置插件 %s 的分类/图标 = %q/%q，期望 %q/%q", e.ID, e.Category, e.Icon, want.category, want.icon)
		}
		if _, ok := icons.Lookup(e.Icon); !ok {
			t.Fatalf("内置插件 %s 声明的图标 %q 未登记", e.ID, e.Icon)
		}
	}
	if seen != len(wantMeta) {
		t.Fatalf("内置纯契约插件数 = %d，期望 %d", seen, len(wantMeta))
	}
	wantNative := map[string]struct {
		category    stateplugins.PluginCategory
		hasSettings bool
	}{
		"plume.usage":                {stateplugins.CategoryWorkspace, true},
		"plume.worktree":             {stateplugins.CategoryWorkspace, true},
		"plume.session-status-cards": {stateplugins.CategoryAppearance, true},
		"plume.browser":              {stateplugins.CategoryWorkspace, true},
		"plume.preview":              {stateplugins.CategoryWorkspace, false},
	}
	foundNative := map[string]bool{}
	for _, ov := range h.app.actions.PluginCatalog(locales.In("zh-Hans")) {
		if want, ok := wantNative[ov.ID]; ok {
			foundNative[ov.ID] = true
			if ov.Source != stateplugins.SourceBuiltin || ov.Category != want.category || ov.Icon == nil || ov.HasSettings != want.hasSettings {
				t.Fatalf("原生内置模块 %s 目录元数据异常: %+v", ov.ID, ov)
			}
		}
	}
	for id := range wantNative {
		if !foundNative[id] {
			t.Fatalf("PluginCatalog 缺少原生内置模块 %s", id)
		}
	}

	type entryCopy struct{ title, desc string }
	checkPages := func(lang string, want map[string]entryCopy) {
		t.Helper()
		got := map[string]entryCopy{}
		for _, p := range h.app.extUI.RailPages(locales.In(lang)) {
			if p.Tooltip != p.Title {
				t.Fatalf("%s 页面入口 %s 的提示 %q 应与标题 %q 一致", lang, p.ID, p.Tooltip, p.Title)
			}
			got[p.ID] = entryCopy{p.Title, p.Description}
		}
		for id, w := range want {
			if got[id] != w {
				t.Fatalf("%s 页面入口 %s = %+v，期望 %+v", lang, id, got[id], w)
			}
		}
		if len(got) != len(want) {
			t.Fatalf("%s 页面入口数 = %d，期望 %d：%+v", lang, len(got), len(want), got)
		}
	}
	checkPages("zh-Hans", map[string]entryCopy{
		"ext:plume.bots:bots": {"拍档", ""},
	})
	checkPages("en", map[string]entryCopy{
		"ext:plume.bots:bots": {"Partners", ""},
	})

	checkPanels := func(lang string, want map[string]entryCopy) {
		t.Helper()
		got := map[string]entryCopy{}
		for _, sp := range h.app.extUI.PanelSpecs(locales.In(lang)) {
			got[sp.Kind] = entryCopy{sp.Title, sp.Description}
		}
		for kind, w := range want {
			if got[kind] != w {
				t.Fatalf("%s 面板 %s = %+v，期望 %+v", lang, kind, got[kind], w)
			}
		}
		if len(got) != len(want) {
			t.Fatalf("%s 面板数 = %d，期望 %d：%+v", lang, len(got), len(want), got)
		}
	}
	checkPanels("zh-Hans", map[string]entryCopy{
		"ext:plume.side-chat:side-chat": {"侧边聊天", "侧边聊天"},
		"ext:plume.subagents:subagents": {"子智能体", "子智能体"},
	})
	checkPanels("en", map[string]entryCopy{
		"ext:plume.side-chat:side-chat": {"Side Chat", "Side Chat"},
		"ext:plume.subagents:subagents": {"Subagents", "Subagents"},
	})
}
