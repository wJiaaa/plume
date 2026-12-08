// sidechat_missing_engine_test.go 回归验证侧边聊天在外部引擎插件卸载/缺失时明确报错，严禁静默回退到其他收费模型。
package sidechat

import (
	"strings"
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
)

func TestSideChatRefusesSilentFallbackWhenExternalEngineRemoved(t *testing.T) {
	t.Run("default_model_external_engine_removed", func(t *testing.T) {
		h := newSideChatHarness(t)
		h.app.Models = []state.ComposerModel{
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"},
		}
		h.app.ModelIdx = 0
		if err := h.plugin.SetDefaultModelID("codex/gpt-5.4"); err != nil {
			t.Fatal(err)
		}
		beforeSent := len(h.sent)
		if _, err := h.plugin.createSideChatSession(h.parent.ID); err == nil || !strings.Contains(err.Error(), "codex/gpt-5.4") {
			t.Fatalf("expected explicit error for removed default external engine, got %v", err)
		}
		h.plugin.ExecuteSlashCommand(h.parent.ID, "btw", "hello")
		if len(h.sent) != beforeSent {
			t.Fatalf("/btw must not send with fallback paid model, sent=%d", len(h.sent))
		}
	})

	t.Run("parent_bound_external_engine_removed", func(t *testing.T) {
		h := newSideChatHarness(t)
		h.app.Models = []state.ComposerModel{
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"},
		}
		h.app.ModelIdx = 0
		// 父会话绑定了已卸载的 agy 外部引擎。
		for i := range h.app.Sessions {
			if h.app.Sessions[i].ID == h.parent.ID {
				h.app.Sessions[i].Model = "agy/claude-sonnet"
				h.app.Sessions[i].HarnessID = "agy"
			}
		}
		if _, err := h.plugin.createSideChatSession(h.parent.ID); err == nil || !strings.Contains(err.Error(), "agy") {
			t.Fatalf("expected explicit error when parent external engine agy removed, got %v", err)
		}
	})

	t.Run("existing_sidechat_session_engine_removed_blocks_send", func(t *testing.T) {
		h := newSideChatHarness(t)
		h.app.Models = []state.ComposerModel{
			{Id: "codex/gpt-5.4", AgentID: "codex", ProviderID: "codex", ModelID: "gpt-5.4"},
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"},
		}
		if err := h.plugin.SetDefaultModelID("codex/gpt-5.4"); err != nil {
			t.Fatal(err)
		}
		side, err := h.plugin.createSideChatSession(h.parent.ID)
		if err != nil || side.HarnessID != "codex" {
			t.Fatalf("creating codex sidechat should succeed and persist HarnessID, got side=%+v err=%v", side, err)
		}
		// 卸载 codex 插件后，向已存在的 codex 侧聊继续发消息必须被拦截，不得偷换 openai/gpt-5。
		h.app.Models = []state.ComposerModel{
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"},
		}
		beforeSent := len(h.sent)
		h.plugin.sendToSessionView(side.ID, "continue with codex", nil, nil)
		if len(h.sent) != beforeSent {
			t.Fatalf("sendToSessionView must refuse sending when sidechat bound engine removed, sent=%d", len(h.sent))
		}
	})

	t.Run("dispatch_to_new_session_refuses_removed_external_engine", func(t *testing.T) {
		h := newSideChatHarness(t)
		h.app.Models = []state.ComposerModel{
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"},
		}
		st := &dispatchCardUIState{ModelID: "codex/gpt-5.4", ReportBack: true}
		payload := sidechatdomain.DispatchCardPayload{
			ParentID:    h.parent.ID,
			ChildID:     "side-1",
			Title:       "Dispatch Task",
			Instruction: "do work",
		}
		beforeSessions := len(h.app.Sessions)
		beforeSent := len(h.sent)
		h.plugin.dispatchToNewSession(payload, st)
		if st.LaunchError == "" || !strings.Contains(st.LaunchError, "codex/gpt-5.4") {
			t.Fatalf("expected LaunchError naming removed engine/model, got %+v", st)
		}
		if len(h.app.Sessions) != beforeSessions || len(h.sent) != beforeSent {
			t.Fatalf("failed dispatch must not create session or send message: sessions=%d->%d sent=%d->%d",
				beforeSessions, len(h.app.Sessions), beforeSent, len(h.sent))
		}
	})

	t.Run("dispatch_do_here_refuses_removed_child_engine", func(t *testing.T) {
		h := newSideChatHarness(t)
		h.app.Models = []state.ComposerModel{
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"},
		}
		h.app.Sessions = append(h.app.Sessions, session.Summary{
			ID: "side-removed", ParentSessionID: h.parent.ID, Owner: sidechatdomain.OwnerID,
			Model: "agy/sonnet", HarnessID: "agy",
		})
		st := &dispatchCardUIState{}
		beforeSent := len(h.sent)
		h.plugin.dispatchDoHere(sidechatdomain.DispatchCardPayload{
			ParentID: h.parent.ID, ChildID: "side-removed", Instruction: "run here",
		}, st)
		if st.LaunchError == "" || !strings.Contains(st.LaunchError, "agy") {
			t.Fatalf("expected LaunchError for removed child engine, got %+v", st)
		}
		if len(h.sent) != beforeSent {
			t.Fatalf("dispatchDoHere must not send on removed engine, sent=%d", len(h.sent))
		}
	})

	t.Run("transfer_queue_item_preserves_source_when_sidechat_rejects", func(t *testing.T) {
		h := newSideChatHarness(t)
		h.app.Models = []state.ComposerModel{
			{Id: "codex/gpt-5.4", AgentID: "codex", ProviderID: "codex", ModelID: "gpt-5.4"},
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"},
		}
		if err := h.plugin.SetDefaultModelID("codex/gpt-5.4"); err != nil {
			t.Fatal(err)
		}
		// 预先创建 codex 侧聊标签页，再卸载 codex 插件。
		tab, sideID, err := h.plugin.activateSidePanelTab(h.parent.ID, false, true, msgFor(locales.Messages{}))
		if err != nil || tab == nil || sideID == "" {
			t.Fatalf("activateSidePanelTab setup failed: tab=%+v sideID=%q err=%v", tab, sideID, err)
		}
		h.app.Models = []state.ComposerModel{
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"},
		}
		pv := h.app.Views[h.parent.ID]
		pv.Queue = append(pv.Queue, session.QueueItem{ID: "q-keep-1", Text: "do not lose me", DisplayText: "do not lose me"})

		beforeSent := len(h.sent)
		if ok := h.plugin.TransferQueueItemToSideChat(h.parent.ID, "q-keep-1"); ok {
			t.Fatal("TransferQueueItemToSideChat must return false when target sidechat engine is removed")
		}
		if len(h.sent) != beforeSent {
			t.Fatalf("must not send when target sidechat engine is removed, sent=%d", len(h.sent))
		}
		if len(pv.Queue) != 1 || pv.Queue[0].ID != "q-keep-1" {
			t.Fatalf("source queue item must be preserved on rejection, got %+v", pv.Queue)
		}
	})
}
