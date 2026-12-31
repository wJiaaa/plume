package pane

import (
	"image"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/llm"
)

func TestComposerModelEngineMetadataFields(t *testing.T) {
	// 宿主直连模型保持零值引擎元数据。
	host := ComposerModel{
		Id:         "openai/gpt-5",
		ProviderID: "openai",
		ModelID:    "gpt-5",
		Api:        llm.APIOpenAIChat,
	}
	if host.AgentID != "" || host.PluginID != "" || host.EngineModelMode != "" ||
		host.EngineIcon != "" || len(host.NativeTools) != 0 ||
		host.EngineCaps != (pluginapi.EngineCapabilities{}) {
		t.Fatalf("宿主直连模型零值引擎元数据不匹配: %+v", host)
	}

	// 外部引擎模型显式携带完整能力矩阵与原生工具组。
	ext := ComposerModel{
		Id:              "eng-codex/gpt-5-codex",
		ProviderID:      "eng-codex",
		ModelID:         "gpt-5-codex",
		ManagedBy:       "com.plumeai.codex",
		AgentID:         "codex",
		PluginID:        "com.plumeai.codex",
		EngineModelMode: pluginapi.EngineModelModeOwnModels,
		EngineIcon:      "terminal",
		EngineCaps: pluginapi.EngineCapabilities{
			Compact:             true,
			AutoTitle:           true,
			Revert:              true,
			MCPBridge:           true,
			SessionLock:         true,
			ApprovalGranularity: pluginapi.EngineApprovalTurnOnly,
		},
		NativeTools: []string{"fs", "shell", "search"},
	}
	if ext.AgentID != "codex" || ext.PluginID != "com.plumeai.codex" {
		t.Fatalf("引擎身份字段不匹配: agent=%q plugin=%q", ext.AgentID, ext.PluginID)
	}
	if ext.EngineModelMode != pluginapi.EngineModelModeOwnModels || ext.EngineIcon != "terminal" {
		t.Fatalf("引擎模式或图标字段不匹配: mode=%q icon=%q", ext.EngineModelMode, ext.EngineIcon)
	}
	if !ext.EngineCaps.Compact || !ext.EngineCaps.SessionLock ||
		ext.EngineCaps.ApprovalGranularity != pluginapi.EngineApprovalTurnOnly {
		t.Fatalf("引擎能力字段不匹配: %+v", ext.EngineCaps)
	}
	if !slices.Equal(ext.NativeTools, []string{"fs", "shell", "search"}) {
		t.Fatalf("原生工具组字段不匹配: %v", ext.NativeTools)
	}
}

func TestMarkdownImageCacheLRUEvictsByCountAndBytes(t *testing.T) {
	makeBmp := func(w, h int) *ui.Bitmap {
		return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, w, h)))
	}

	var byCount MarkdownImageCache
	byCount.PutWithBudget("k1", makeBmp(10, 10), false, 2, 0)
	byCount.PutWithBudget("k2", makeBmp(10, 10), false, 2, 0)
	if _, ok := byCount.Get("k1"); !ok {
		t.Fatal("已写入的 k1 应命中缓存")
	}
	byCount.PutWithBudget("k3", makeBmp(10, 10), false, 2, 0)
	if byCount.Len() != 2 {
		t.Fatalf("按条数上限淘汰后长度应为 2，got=%d", byCount.Len())
	}
	if _, ok := byCount.Get("k2"); ok {
		t.Fatal("最久未访问的 k2 应被淘汰")
	}
	if _, ok := byCount.Get("k1"); !ok {
		t.Fatal("刚访问刷新热度的 k1 应保留")
	}

	// 每张 100x100 RGBA 约 40000 字节；预算 90000 字节最多保留 2 张，并保护加载中占位项。
	var byBytes MarkdownImageCache
	inflight := byBytes.BeginLoad("loading")
	byBytes.PutWithBudget("b1", makeBmp(100, 100), false, 10, 90_000)
	byBytes.PutWithBudget("b2", makeBmp(100, 100), false, 10, 90_000)
	byBytes.PutWithBudget("b3", makeBmp(100, 100), false, 10, 90_000)
	if _, ok := byBytes.Get("loading"); !ok {
		t.Fatal("加载中的占位条目在解码完成前不得被淘汰")
	}
	if _, ok := byBytes.Get("b1"); ok {
		t.Fatal("超出字节预算时最老的已完成条目 b1 应被淘汰")
	}
	if byBytes.TotalBytes != 80_000 {
		t.Fatalf("字节账本应等于剩余两张位图总字节 80000，got=%d", byBytes.TotalBytes)
	}
	byBytes.FinishLoad("loading", inflight, makeBmp(100, 100), false)
	if inflight.Loading || inflight.Source == nil || byBytes.TotalBytes != 120_000 {
		// FinishLoad 使用默认 48 MiB 上限，因此 3 张 40KB 图均保留并准确记账。
		t.Fatalf("FinishLoad 状态或字节账本异常：loading=%v total=%d", inflight.Loading, byBytes.TotalBytes)
	}
}
