package state

import (
	"strings"
	"testing"

	"plume/internal/app/state/kit/pane"
)

func TestResolveBoundModel(t *testing.T) {
	host := pane.ComposerModel{Id: "openai/gpt-5", Provider: "openai", ModelID: "gpt-5"}
	codexA := pane.ComposerModel{Id: "codex/m1", Provider: "codex", ModelID: "m1", AgentID: "com.plume.codex:codex", PluginID: "com.plume.codex"}
	codexB := pane.ComposerModel{Id: "codex/m2", Provider: "codex", ModelID: "m2", AgentID: "com.plume.codex:codex", PluginID: "com.plume.codex"}

	models := []pane.ComposerModel{host, codexA, codexB}
	// 默认内置 harness 归一化为空，直接返回选中索引。
	if got, err := ResolveBoundModel(models, 0, "plume.default-harness", host.Id, ""); err != nil || got.Id != host.Id {
		t.Fatalf("default harness resolve mismatch: got=%+v err=%v", got, err)
	}
	// 选中索引不匹配绑定引擎时，应定位同引擎目标模型而非误用全局默认。
	if got, err := ResolveBoundModel(models, 0, codexA.EngineMeta().HarnessID(), "m2", ""); err != nil || got.Id != codexB.Id {
		t.Fatalf("bound external model match failed: got=%+v err=%v", got, err)
	}
	// 绑定引擎完全不可用时必须报错，严禁静默回退。
	if _, err := ResolveBoundModel(models, 0, "com.missing.engine", "m1", ""); err == nil || !strings.Contains(err.Error(), "refusing silent fallback") {
		t.Fatalf("missing bound external engine must fail, got err=%v", err)
	}
	// sidechat 绑定模型缺失时必须拒绝静默回退。
	if _, err := ResolveBoundModel(models, 0, "", "openai/missing", "plume.side-chat"); err == nil || !strings.Contains(err.Error(), "sidechat") {
		t.Fatalf("missing sidechat bound model must fail, got err=%v", err)
	}
}
