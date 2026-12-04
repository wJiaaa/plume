// phase3b_guard_title_test.go 端到端验证 P3-03：独立标题模型（失效不静默回退）与停机状态持久化恢复。
package shell

import (
	"context"
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestPhase3BIndependentTitleModelNeverFallsBackOnMissing(t *testing.T) {
	h := newHarness(t)
	h.app.Models = []state.ComposerModel{
		{Id: "p/main", ProviderID: "p", ModelID: "main", Name: "Main"},
		{Id: "p/fast", ProviderID: "p", ModelID: "fast", Name: "Fast"},
	}
	mainModel := h.app.Models[0]
	longText := "请帮我详细分析一下服务端高并发场景下的连接池泄漏原因与修复方案"

	// 1. 未配置 TitleModel 时跟随主模型。
	h.app.Prefs.TitleModel = ""
	_, prov, mid, _, ok := h.app.resolveAutoTitleTarget("", longText, mainModel)
	if !ok || prov != "p" || mid != "main" {
		t.Fatalf("未配置独立标题模型应跟随主模型，got ok=%v prov=%q mid=%q", ok, prov, mid)
	}

	// 2. 配置有效轻量模型时优先使用该轻量模型。
	h.app.Prefs.TitleModel = "p/fast"
	_, prov, mid, _, ok = h.app.resolveAutoTitleTarget("", longText, mainModel)
	if !ok || prov != "p" || mid != "fast" {
		t.Fatalf("配置有效 TitleModel 应选 p/fast，got ok=%v prov=%q mid=%q", ok, prov, mid)
	}

	// 3. 配置失效/下线模型时必须跳过起标题，绝不回退主模型。
	h.app.Prefs.TitleModel = "p/deleted-model"
	mdl, _, _, _, ok := h.app.resolveAutoTitleTarget("", longText, mainModel)
	if ok || mdl != nil {
		t.Fatalf("TitleModel 不可用时必须跳过而非回退主模型，got ok=%v mdl=%v", ok, mdl)
	}
}

func TestPhase3BShowSessionRestoresPersistedTurnStop(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	s, err := h.store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.Append(ctx, s.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "run"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Append(ctx, s.ID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "text", Text: "halfway"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.SetTurnStop(ctx, s.ID, &session.TurnStop{
		Reason: session.StopReasonStalled,
		Error:  "检测到重复执行相同调用且无进展，本轮已自动停止",
	}); err != nil {
		t.Fatal(err)
	}

	h.app.showSession(s.ID)
	h.applyUntil("加载会话停机状态", func() bool {
		v := h.app.Views[s.ID]
		return v != nil && !v.Loading
	})
	v := h.app.Views[s.ID]
	if v.LastStop == nil || v.LastStop.Reason != session.StopReasonStalled {
		t.Fatalf("showSession 应还原持久化的 TurnStop=stalled，got=%+v", v.LastStop)
	}
}
