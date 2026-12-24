// commands_sync_test.go 覆盖 plume.sessions 的实时回执推送、禁止回合结束伪造 mark_replied、
// Cmd+K 脱敏聚合统计命令、awaiting/refused/restarted 状态映射与关联名册完整翻页。
package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestSessionsLiveReceiptsStatsInspectAndFullRosterPagination(t *testing.T) {
	var (
		mu               sync.Mutex
		receiptFate      = "queued"
		receiptReason    = ""
		markRepliedCalls atomic.Int64
		globalRecCalls   atomic.Int64
	)

	srv, manifest := NewServer(pluginapi.Identity{ID: PluginID, Version: "1.0.0"})
	if len(manifest.Commands) != 1 || manifest.Commands[0].Name != InspectStatusCommandName {
		t.Fatalf("expected inspect status command in manifest, got %+v", manifest.Commands)
	}

	h := plugintest.New(t, srv,
		plugintest.WithCapabilities(pluginapi.CapSessionPeer, pluginapi.CapUIPublish, pluginapi.CapUIHostAction),
		plugintest.WithSessionID("s-origin"),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionPeer, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			switch strings.ToLower(strings.TrimSpace(req.Action)) {
			case "stats":
				return marshalCap(t, ReceiptStats{
					Total:       8,
					Queued:      1,
					Awaiting:    2,
					Held:        1,
					Delivered:   1,
					Replied:     1,
					Refused:     1,
					Undelivered: 1,
					ActivePairs: 7,
					MaxPairs:    256,
				}), nil
			case "mark_replied":
				markRepliedCalls.Add(1)
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "mark_replied removed")
			case "receipts":
				if req.SessionID == "" && req.CallID == "" {
					globalRecCalls.Add(1)
					return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "global receipts forbidden")
				}
				mu.Lock()
				fate := receiptFate
				reason := receiptReason
				mu.Unlock()
				data, _ := json.Marshal(pluginapi.PeerReceiptsResponse{
					Receipts: []pluginapi.PeerReceipt{
						{LetterID: "let-live-1", FromSession: "s-origin", ToSession: "s-peer", ToLabel: "Peer", Fate: fate, Reason: reason},
					},
				})
				return pluginapi.CapabilityResult{Data: data}, nil
			case "list":
				var in pluginapi.PeerListRequest
				_ = json.Unmarshal(req.Payload, &in)
				// 构造 2 页共 55 条关联会话以验证 >50 完整翻页汇聚。
				const totalPeers = 55
				pageSize := 30
				if in.Offset >= totalPeers {
					data, _ := json.Marshal(pluginapi.PeerListResponse{Total: totalPeers})
					return pluginapi.CapabilityResult{Data: data}, nil
				}
				end := min(in.Offset+pageSize, totalPeers)
				items := make([]pluginapi.PeerSessionInfo, 0, end-in.Offset)
				for i := in.Offset; i < end; i++ {
					items = append(items, pluginapi.PeerSessionInfo{
						ID:      fmt.Sprintf("s-linked-%02d", i+1),
						Address: fmt.Sprintf("peer-%02d [s-linked-%02d]", i+1, i+1),
						Title:   fmt.Sprintf("Peer %02d", i+1),
						Linked:  true,
					})
				}
				data, _ := json.Marshal(pluginapi.PeerListResponse{
					Self:    pluginapi.PeerSelfContext{SessionID: "s-origin", Title: "Origin"},
					Items:   items,
					Total:   totalPeers,
					HasMore: end < totalPeers,
				})
				return pluginapi.CapabilityResult{Data: data}, nil
			default:
				return pluginapi.CapabilityResult{Data: json.RawMessage(`{}`)}, nil
			}
		}),
	)

	// 1. 设置页文档应从 sessions.peer/stats 拉取脱敏聚合统计（含等待批准/已拒收/限流对），绝不发起无作用域全局 receipts 查询。
	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: SettingsSlotID,
		SlotID:    SettingsSlotID,
		Kind:      pluginapi.UISlotNativeSettings,
		MountSeq:  1,
	}); err != nil {
		t.Fatalf("MountUI(settings) failed: %v", err)
	}
	foundStats := false
	for _, pub := range h.PublishedUIs() {
		if pub.SurfaceID == SettingsSlotID && len(pub.Document) > 0 {
			var doc uischema.Document
			raw := string(pub.Document)
			if json.Unmarshal(pub.Document, &doc) == nil &&
				strings.Contains(raw, "7 / 256") &&
				strings.Contains(raw, "等待批准 2") &&
				strings.Contains(raw, "已拒收 1") {
				foundStats = true
			}
		}
	}
	if !foundStats {
		t.Fatalf("expected stats badges (7 / 256, 等待批准 2, 已拒收 1) in settings document")
	}

	// 2. Cmd+K 状态检查命令可执行并汇总可见同伴、关联数、待批/已拒收回执与限流对。
	cmds, err := h.ListCommands()
	if err != nil || len(cmds.Commands) != 1 || cmds.Commands[0].Name != InspectStatusCommandName {
		t.Fatalf("unexpected ListCommands: %+v err=%v", cmds, err)
	}
	cmdResp, err := h.ExecCommand(pluginapi.CommandExecRequest{
		Command:   InspectStatusCommandName,
		SessionID: "s-origin",
	})
	if err != nil || !cmdResp.Handled ||
		!strings.Contains(cmdResp.Output, "55") ||
		!strings.Contains(cmdResp.Output, "7/256") ||
		!strings.Contains(cmdResp.Output, "待批 2") ||
		!strings.Contains(cmdResp.Output, "已拒收 1") {
		t.Fatalf("unexpected inspect command response: %+v err=%v", cmdResp, err)
	}

	// 3. InterceptModelContext 应按 HasMore 完整翻页汇聚全部 55 条关联会话。
	icResp, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "s-origin",
		Payload:   json.RawMessage(`{"sessionId":"s-origin"}`),
	})
	if err != nil || !strings.Contains(string(icResp.Patch), "s-linked-55") {
		t.Fatalf("expected full paginated linked roster containing s-linked-55, got patch=%s err=%v", string(icResp.Patch), err)
	}

	// 4. 挂载回执卡后，receipts.changed RPC 应正确透传 awaiting、held(restarted) 与 refused 状态。
	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: "card-let-1",
		SlotID:    SendMessageCardSlotID,
		Kind:      pluginapi.UISlotToolCard,
		SessionID: "s-origin",
		MountSeq:  2,
		Context:   json.RawMessage(`{"details":{"letterId":"let-live-1","toSession":"s-peer","fate":"awaiting","reason":"mode_parity"}}`),
	}); err != nil {
		t.Fatalf("MountUI(card) failed: %v", err)
	}
	for _, tc := range []struct {
		fate   string
		reason string
	}{
		{fate: "held", reason: "restarted"},
		{fate: "refused", reason: "refused_by_user"},
	} {
		mu.Lock()
		receiptFate = tc.fate
		receiptReason = tc.reason
		mu.Unlock()
		args, _ := json.Marshal(map[string]any{
			"letterId":    "let-live-1",
			"fromSession": "s-origin",
			"toSession":   "s-peer",
			"fate":        tc.fate,
			"reason":      tc.reason,
		})
		if _, err := h.CallUIRPC(pluginapi.UIRPCRequest{
			SurfaceID: SendMessageCardSlotID,
			Method:    RPCReceiptsChanged,
			Args:      args,
		}); err != nil {
			t.Fatalf("CallUIRPC(receipts.changed %s) failed: %v", tc.fate, err)
		}
		found := false
		for _, pub := range h.PublishedUIs() {
			if pub.SurfaceID == "card-let-1" && pub.Event == cardUpdateEvt &&
				strings.Contains(string(pub.Payload), fmt.Sprintf(`"fate":%q`, tc.fate)) &&
				strings.Contains(string(pub.Payload), fmt.Sprintf(`"reason":%q`, tc.reason)) {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected card.updated with fate=%q reason=%q after receipts.changed RPC", tc.fate, tc.reason)
		}
	}

	// 5. EventTurnFinished 仅刷新卡片与设置页统计，绝不得调用已废除的 mark_replied 动作，也不得触发无作用域全局 receipts 查询。
	pubsBefore := h.PublishedUIs()
	var prevSettingsRev uint64
	for _, pub := range pubsBefore {
		if pub.SurfaceID == SettingsSlotID && pub.Revision > prevSettingsRev {
			prevSettingsRev = pub.Revision
		}
	}
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev:turn-9",
		SessionID: "s-peer",
		TurnID:    "turn-9",
		Outcome:   pluginapi.OutcomeCompleted,
		Payload:   json.RawMessage(`{"reportTo":"s-origin"}`),
	}); err != nil {
		t.Fatalf("EmitHook(EventTurnFinished) failed: %v", err)
	}
	waitForPublishedUI(t, h, "settings refreshed after EventTurnFinished", func(pub pluginapi.UIPublishBody) bool {
		return pub.SurfaceID == SettingsSlotID && pub.Revision > prevSettingsRev
	})
	if got := markRepliedCalls.Load(); got != 0 {
		t.Fatalf("EventTurnFinished must never invoke mark_replied, got %d calls", got)
	}
	if got := globalRecCalls.Load(); got != 0 {
		t.Fatalf("settings/inspect must never invoke unscoped global receipts, got %d calls", got)
	}
	if MapFateToSentStatus("awaiting") != SentAwaiting || MapFateToSentStatus("refused") != SentRefused {
		t.Fatalf("unexpected MapFateToSentStatus mapping for awaiting/refused")
	}
}
