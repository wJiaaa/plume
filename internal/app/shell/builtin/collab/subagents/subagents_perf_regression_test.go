// subagents_perf_regression_test.go 回归验证 ISS-15：子代理卡片头像查询零调用全仓 ToolMetas/SortTools，且受缓存与版本号精确失效。
package subagents

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/tokens/theme"
)

func TestAvatarMapForSkipsToolSchemaGenerationAndCachesByVersion(t *testing.T) {
	h := newUITestHarness(t)
	pal := theme.Compute(false, style.Color{}, 0)
	m := locales.In("zh-Hans")

	tt := ui.NewTester(func() {
		for i := 0; i < 4; i++ {
			h.plugin.BuildToolCard(pal, m, stateplugins.ToolCardReq{
				PaneID: "main", SessionID: "parent-1", CallID: "call-" + string(rune('1'+i)),
				ToolName: "task", Summary: "可研报告章节",
			})
		}
	}, 960, 480)
	for i := 0; i < 20; i++ {
		h.plugin.requestRepaint()
		tt.Frame()
	}

	// 验证连续 20 帧渲染后命中主线程缓存（0 次全仓 ToolMetas/SortTools），且保存定义递增 DefinitionVersion 后立刻失效刷新。
	first := h.plugin.avatarMapFor(h.wsDir)
	second := h.plugin.avatarMapFor(h.wsDir)
	if len(first) == 0 || len(second) == 0 {
		t.Fatal("avatarMapFor 应返回内置角色头像表")
	}
	if h.plugin.ui.avatarCache == nil || h.plugin.ui.avatarCacheCWD != h.wsDir {
		t.Fatalf("avatarMapFor 应缓存当前 cwd 的头像表: cwd=%q cacheNil=%v", h.plugin.ui.avatarCacheCWD, h.plugin.ui.avatarCache == nil)
	}
	// 确认命中缓存时不走磁盘和工具 Schema 构造（单次 0 堆分配）。
	allocs := testing.AllocsPerRun(50, func() {
		if got := h.plugin.avatarMapFor(h.wsDir); len(got) == 0 {
			t.Fatal("缓存头像表不应为空")
		}
	})
	if allocs != 0 {
		t.Fatalf("avatarMapFor 缓存命中热路径必须 0 分配，实际 allocs=%.1f", allocs)
	}

	verBefore := h.plugin.Registry().Definitions().DefinitionVersion()
	if _, err := h.plugin.Registry().Definitions().Save(h.wsDir, domain.AgentSave{
		Scope: domain.AgentScopeUser,
		Draft: domain.AgentDraft{
			Name:        "perf-custom-role",
			Description: "perf test role",
			Avatar:      "fox-amber",
			Prompt:      "be helpful",
		},
	}, nil); err != nil {
		t.Fatalf("保存自定义角色失败: %v", err)
	}
	if verAfter := h.plugin.Registry().Definitions().DefinitionVersion(); verAfter <= verBefore {
		t.Fatalf("保存定义后 DefinitionVersion 应递增: %d -> %d", verBefore, verAfter)
	}
	updated := h.plugin.avatarMapFor(h.wsDir)
	if _, ok := updated["perf-custom-role"]; !ok {
		t.Fatalf("保存新角色后 avatarMapFor 缓存必须立刻失效并包含新角色: keys=%v", updated)
	}
}
