// builtin_manifest_presentation_test.go 锁定 15 个内置插件改由清单声明后的目录分类、图标与入口中英文文案，和改由清单声明前的展示一致。
package shell

import (
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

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
		"plume.session-status-cards": {pluginapi.CategoryAppearance, "sparkles"},
		"plume.usage":                {pluginapi.CategoryWorkspace, "bar-chart-3"},
		"plume.review":               {pluginapi.CategoryWorkflow, "file-search"},
		"plume.sessions":             {pluginapi.CategoryCollaboration, "messages-square"},
		"plume.worktree":             {pluginapi.CategoryWorkspace, "git-fork"},
		"plume.scheduled":            {pluginapi.CategoryWorkflow, "clock"},
		"plume.spawn-session":        {pluginapi.CategoryCollaboration, "git-fork"},
		"plume.side-chat":            {pluginapi.CategoryCollaboration, "messages-square"},
		"plume.subagents":            {pluginapi.CategoryCollaboration, "bot"},
		"plume.pull-requests":        {pluginapi.CategoryWorkflow, "git-pull-request"},
		"plume.image":                {pluginapi.CategoryWorkspace, "images"},
		"plume.ssh":                  {pluginapi.CategoryWorkspace, "server"},
		"plume.preview":              {pluginapi.CategoryWorkspace, "layout-grid"},
		"plume.browser":              {pluginapi.CategoryWorkspace, "globe"},
		"plume.bots":                 {pluginapi.CategoryCollaboration, "orbit"},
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
		t.Fatalf("内置插件数 = %d，期望 %d", seen, len(wantMeta))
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
		"ext:plume.scheduled:scheduled":         {"定时任务", "定时自动化任务与执行记录"},
		"ext:plume.image:gallery":               {"画廊", "AI 生图作品相册与改图"},
		"ext:plume.ssh:ssh":                     {"SSH", "远程服务器监控与终端会话"},
		"ext:plume.pull-requests:pull-requests": {"拉取请求", "代码托管 PR 列表与审查"},
		"ext:plume.bots:bots":                   {"拍档", ""},
	})
	checkPages("en", map[string]entryCopy{
		"ext:plume.scheduled:scheduled":         {"Scheduled", "Scheduled automation and run history"},
		"ext:plume.image:gallery":               {"Gallery", "Generated images and editing"},
		"ext:plume.ssh:ssh":                     {"SSH Hosts", "Remote monitoring and terminals"},
		"ext:plume.pull-requests:pull-requests": {"Pull Requests", "Pull requests and reviews"},
		"ext:plume.bots:bots":                   {"Partners", ""},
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
		"ext:plume.side-chat:side-chat":   {"侧边聊天", "侧边聊天"},
		"ext:plume.subagents:subagents":   {"子智能体", "子智能体"},
		"ext:plume.preview:preview-panel": {"交互预览", "在右侧面板查看并交互式调试回复内的网页"},
		"ext:plume.browser:browser-panel": {"浏览器", "在工作区旁打开网页与本地 HTML 文档"},
		"ext:plume.bots:session":          {"拍档", "拍档会话"},
	})
	checkPanels("en", map[string]entryCopy{
		"ext:plume.side-chat:side-chat":   {"Side Chat", "Side Chat"},
		"ext:plume.subagents:subagents":   {"Subagents", "Subagents"},
		"ext:plume.preview:preview-panel": {"Web Preview", "Inspect and interact with reply previews in the right panel"},
		"ext:plume.browser:browser-panel": {"Browser", "Open web pages and local HTML documents beside your chat"},
		"ext:plume.bots:session":          {"Partners", "Partner session"},
	})
}
