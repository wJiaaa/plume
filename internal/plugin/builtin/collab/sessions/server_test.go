// server_test.go 通过 plugintest 真双工管道端到端验证 plume.sessions 纯契约插件的清单校验、
// list_sessions/read_session/send_message 工具、零 IPC UISlotToolLine 规则、InterceptModelContext 零动态态注入
// 以及 native_settings 统计面板与多语切换（纯事件驱动断言）。
package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func waitForPublishedUI(
	t *testing.T,
	h *plugintest.Harness,
	desc string,
	match func(pub pluginapi.UIPublishBody) bool,
) pluginapi.UIPublishBody {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(2 * time.Millisecond)
	defer ticker.Stop()

	for {
		pubs := h.PublishedUIs()
		for i := len(pubs) - 1; i >= 0; i-- {
			if match(pubs[i]) {
				return pubs[i]
			}
		}
		select {
		case <-timer.C:
			t.Fatalf("timed out waiting for published UI: %s (total=%d)", desc, len(h.PublishedUIs()))
		case <-ticker.C:
		}
	}
}

func marshalCap(t *testing.T, v any) pluginapi.CapabilityResult {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal capability response failed: %v", err)
	}
	return pluginapi.CapabilityResult{Data: raw}
}

func collectNodeTexts(nodes []uischema.Node) []string {
	var out []string
	var walk func(list []uischema.Node)
	walk = func(list []uischema.Node) {
		for _, n := range list {
			if n.Text != "" {
				out = append(out, n.Text)
			}
			if n.Label != "" {
				out = append(out, n.Label)
			}
			if len(n.Children) > 0 {
				walk(n.Children)
			}
		}
	}
	walk(nodes)
	return out
}

func TestManifestDefaultsCapabilitiesSlotsAndExternalPortability(t *testing.T) {
	srv, m := NewServer(pluginapi.Identity{})
	if srv.Identity().ID != PluginID || srv.Identity().Version != "1.0.0" || srv.Identity().API != pluginapi.V2_14Range {
		t.Fatalf("unexpected default identity: %+v", srv.Identity())
	}
	if m.ManifestVersion != pluginapi.ManifestVersion || m.ID != PluginID || m.Runtime != pluginapi.RuntimeNativeBin || m.API != pluginapi.V2_14Range {
		t.Fatalf("unexpected manifest header: %+v", m)
	}
	if !IsSessionTool(ToolListSessions) || !IsSessionTool(ToolReadSession) || !IsSessionTool(ToolSendMessage) || IsSessionTool("bash") {
		t.Fatal("IsSessionTool classification mismatch")
	}

	// 核验 4 项必需能力，且不再申请已退役的 CapUIHostAction。
	wantCaps := map[pluginapi.Capability]bool{
		pluginapi.CapSessionPeer: false,
		pluginapi.CapUIPublish:   false,
		pluginapi.CapStoreRead:   false,
		pluginapi.CapStoreWrite:  false,
	}
	for _, cg := range m.Capabilities {
		if cg.Name == pluginapi.CapUIHostAction {
			t.Fatalf("manifest must not grant retired capability %q", pluginapi.CapUIHostAction)
		}
		if _, ok := wantCaps[cg.Name]; ok {
			wantCaps[cg.Name] = true
		}
	}
	for capName, seen := range wantCaps {
		if !seen {
			t.Fatalf("manifest missing required capability %q", capName)
		}
	}

	// 核验 6 个 TopLevelOnly 工具（3 个只读 + 3 个交互/治理写操作）与 ReadOnly 属性。
	if len(m.Tools) != 6 {
		t.Fatalf("expected 6 tools, got %d", len(m.Tools))
	}
	toolMap := make(map[string]pluginapi.ToolDef, len(m.Tools))
	for _, td := range m.Tools {
		toolMap[td.Name] = td
		if !td.TopLevelOnly {
			t.Fatalf("tool %q must declare TopLevelOnly=true", td.Name)
		}
	}
	if !toolMap[ToolListSessions].ReadOnly || !toolMap[ToolReadSession].ReadOnly || !toolMap[ToolSearchSessions].ReadOnly ||
		toolMap[ToolSendMessage].ReadOnly || toolMap[ToolDetachSession].ReadOnly || toolMap[ToolStopSession].ReadOnly {
		t.Fatalf("unexpected ReadOnly flags: %+v", toolMap)
	}
	if !IsSessionTool(ToolDetachSession) || !IsSessionTool(ToolSearchSessions) || !IsSessionTool(ToolStopSession) {
		t.Fatal("IsSessionTool must recognize detach_session, search_sessions, and stop_session")
	}

	// 核验 InterceptModelContext Before Order=30。
	if len(m.Interceptors) != 1 ||
		m.Interceptors[0].Hook != pluginapi.InterceptModelContext ||
		m.Interceptors[0].Phase != pluginapi.PhaseBefore ||
		m.Interceptors[0].Order != 30 {
		t.Fatalf("unexpected interceptors: %+v", m.Interceptors)
	}

	// 核验 3 个生命周期事件。
	wantEvents := []pluginapi.EventHook{
		pluginapi.EventTurnFinished,
		pluginapi.EventSessionDeleted,
		pluginapi.EventSessionArchived,
	}
	for _, ev := range wantEvents {
		if !slices.Contains(m.Events, ev) {
			t.Fatalf("manifest missing event %q in %+v", ev, m.Events)
		}
	}

	// 核验 7 个 UI 槽位：6 个零 IPC UISlotToolLine + 1 个 native_settings，严禁再声明 tool_card。
	toolLineTools := map[string]bool{}
	var gotSettings bool
	for _, sl := range m.UISlots {
		switch sl.Kind {
		case pluginapi.UISlotToolCard:
			t.Fatalf("manifest must not declare retired tool_card slot: %+v", sl)
		case pluginapi.UISlotToolLine:
			var rule uischema.ToolLineRule
			if err := json.Unmarshal(sl.ToolLine, &rule); err != nil {
				t.Fatalf("unmarshal toolLine for slot %q failed: %v", sl.ID, err)
			}
			if err := rule.Validate(); err != nil {
				t.Fatalf("validate toolLine for slot %q failed: %v", sl.ID, err)
			}
			if rule.ResolveVerb("zh-Hans") == "" || rule.ResolveVerb("en") == "" {
				t.Fatalf("toolLine %q must provide bilingual verbs: %+v", sl.ID, rule)
			}
			toolLineTools[rule.Tool] = true
		case pluginapi.UISlotNativeSettings:
			if sl.ID == SettingsSlotID {
				gotSettings = true
			}
		}
	}
	for _, wantTool := range []string{
		ToolListSessions, ToolReadSession, ToolSendMessage,
		ToolSearchSessions, ToolStopSession, ToolDetachSession,
	} {
		if !toolLineTools[wantTool] {
			t.Fatalf("manifest missing UISlotToolLine rule for %q", wantTool)
		}
	}
	if !gotSettings {
		t.Fatalf("manifest missing native_settings slot: %+v", m.UISlots)
	}

	// 外置市场清单不含可挂载 HTML 槽位，补齐二进制制品后即可直接通过 ParseManifest 校验。
	_, extM := NewServer(pluginapi.Identity{ID: "market.sessions", Version: "1.2.3"})
	extM.Artifacts = map[string]pluginapi.Artifact{
		"linux-amd64": {
			Path:   "bin/linux-amd64/plugin",
			SHA256: strings.Repeat("a", 64),
			Size:   1024,
		},
	}
	rawExt, err := json.Marshal(extM)
	if err != nil {
		t.Fatalf("marshal external manifest: %v", err)
	}
	if _, err := pluginapi.ParseManifest(rawExt); err != nil {
		t.Fatalf("external manifest validation failed: %v", err)
	}
}

func TestToolsListReadAndSendMessageWithToolLineDetails(t *testing.T) {
	var (
		mu          sync.Mutex
		gotListReq  pluginapi.PeerListRequest
		gotReadReq  pluginapi.PeerReadRequest
		gotSendReq  pluginapi.PeerSendRequest
		sendFate    = "queued"
		sendReason  = ""
		sendFailErr error
	)

	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv,
		plugintest.WithSessionID("s-origin"),
		plugintest.WithCapabilities(
			pluginapi.CapSessionPeer,
			pluginapi.CapUIPublish,
			pluginapi.CapUIHostAction,
			pluginapi.CapStoreRead,
			pluginapi.CapStoreWrite,
		),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionPeer, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			switch req.Action {
			case "list":
				var in pluginapi.PeerListRequest
				if err := json.Unmarshal(req.Payload, &in); err != nil {
					return pluginapi.CapabilityResult{}, err
				}
				mu.Lock()
				gotListReq = in
				mu.Unlock()
				return marshalCap(t, pluginapi.PeerListResponse{
					Self: pluginapi.PeerSelfContext{SessionID: req.SessionID, Name: "main", Title: "主协调"},
					Items: []pluginapi.PeerSessionInfo{
						{
							ID:          "s-worker-1",
							Address:     "worker-1 [s-worker-1]",
							Name:        "worker-1",
							Title:       "后端实现",
							Linked:      true,
							Status:      "working",
							StatusLabel: "干活",
							CurrentTodo: "补齐单测 (1/2)",
						},
						{
							ID:            "s-worker-2",
							Address:       "worker-2 [s-worker-2]",
							Name:          "worker-2",
							Title:         "安全评审",
							Linked:        true,
							Status:        "waiting",
							WaitingReason: "approval:bash",
						},
					},
					Total:   5,
					Offset:  in.Offset,
					Limit:   in.Limit,
					HasMore: true,
				}), nil

			case "read":
				var in pluginapi.PeerReadRequest
				if err := json.Unmarshal(req.Payload, &in); err != nil {
					return pluginapi.CapabilityResult{}, err
				}
				mu.Lock()
				gotReadReq = in
				mu.Unlock()
				if in.To == "forbidden" {
					return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "target session not visible")
				}
				if in.Start == "tail" {
					// 模拟宿主不返回 Formatted 时，插件纯标准库回退格式化分页结果。
					return marshalCap(t, pluginapi.PeerReadResponse{
						SessionID:     "s-worker-1",
						Label:         "worker-1",
						Title:         "后端实现",
						Start:         "tail",
						Offset:        in.Offset,
						Returned:      2,
						TotalMatched:  4,
						TotalMessages: 10,
						HasMore:       true,
						NextOffset:    in.Offset + 2,
						Messages: []pluginapi.PeerReadMessage{
							{Seq: 8, Role: "user", Text: "检查 auth token 刷新"},
							{Seq: 9, Role: "assistant", Text: "已补齐 auth token 刷新逻辑", Truncated: true},
						},
					}), nil
				}
				return marshalCap(t, pluginapi.PeerReadResponse{
					SessionID:     "s-worker-1",
					Label:         "worker-1",
					Start:         "head",
					Offset:        0,
					Returned:      1,
					TotalMatched:  1,
					TotalMessages: 1,
					Formatted:     "Session: worker-1 [s-worker-1]\nPage: start=head offset=0 returned=1/1 hasMore=false\n\n--- #1 [assistant] ---\nhost formatted transcript",
				}), nil

			case "send":
				var in pluginapi.PeerSendRequest
				if err := json.Unmarshal(req.Payload, &in); err != nil {
					return pluginapi.CapabilityResult{}, err
				}
				mu.Lock()
				gotSendReq = in
				fail := sendFailErr
				fate := sendFate
				reason := sendReason
				mu.Unlock()
				if fail != nil {
					return pluginapi.CapabilityResult{}, fail
				}
				return marshalCap(t, pluginapi.PeerSendResponse{
					LetterID:    "let-100",
					FromSession: req.SessionID,
					ToSession:   "s-worker-1",
					ToAddress:   "worker-1 [s-worker-1]",
					ToLabel:     "worker-1",
					ToName:      "worker-1",
					Preview:     "请核对接口字段",
					Fate:        fate,
					Reason:      reason,
				}), nil

			case "stats":
				return marshalCap(t, ReceiptStats{MaxPairs: PeerPairLRULimit}), nil
			case "receipts":
				return marshalCap(t, pluginapi.PeerReceiptsResponse{}), nil
			default:
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unexpected action")
			}
		}),
	)

	// 1. list_sessions 分页与筛选参数透传及结构化 Details。
	listOut, err := h.CallTool(ToolListSessions, map[string]any{
		"linked": true,
		"offset": 1,
		"limit":  2,
		"query":  "worker",
	})
	if err != nil || listOut.Result.IsError {
		t.Fatalf("list_sessions failed: out=%+v err=%v", listOut, err)
	}
	mu.Lock()
	capturedList := gotListReq
	mu.Unlock()
	if !capturedList.Linked || capturedList.Offset != 1 || capturedList.Limit != 2 || capturedList.Query != "worker" {
		t.Fatalf("list_sessions did not forward pagination/filter args: %+v", capturedList)
	}
	for _, want := range []string{"Visible peer sessions (2/5)", "offset=1", "hasMore=true", "nextOffset=3", "worker-1 [s-worker-1]", "干活", "补齐单测 (1/2)", "worker-2 [s-worker-2]", "等人", "approval:bash"} {
		if !strings.Contains(listOut.Result.Content, want) {
			t.Fatalf("list_sessions content missing %q:\n%s", want, listOut.Result.Content)
		}
	}
	var listDet struct {
		Linked  bool            `json:"linked"`
		Total   int             `json:"total"`
		Offset  int             `json:"offset"`
		HasMore bool            `json:"hasMore"`
		Items   []ListedSession `json:"items"`
	}
	if err := json.Unmarshal(listOut.Result.Details, &listDet); err != nil {
		t.Fatalf("unmarshal list_sessions details: %v", err)
	}
	if !listDet.Linked || listDet.Total != 5 || listDet.Offset != 1 || !listDet.HasMore || len(listDet.Items) != 2 {
		t.Fatalf("unexpected list_sessions details: %+v", listDet)
	}

	// 2. read_session 宿主 Formatted 直出与纯标准库分页回退格式化。
	readHead, err := h.CallTool(ToolReadSession, map[string]any{"to": "worker-1"})
	if err != nil || readHead.Result.IsError {
		t.Fatalf("read_session head failed: out=%+v err=%v", readHead, err)
	}
	if !strings.Contains(readHead.Result.Content, "host formatted transcript") {
		t.Fatalf("expected host formatted transcript, got:\n%s", readHead.Result.Content)
	}

	readTail, err := h.CallTool(ToolReadSession, map[string]any{
		"to":       "worker-1",
		"start":    "tail",
		"offset":   2,
		"limit":    2,
		"maxChars": MaxReadChars + 5000,
		"query":    "auth token",
	})
	if err != nil || readTail.Result.IsError {
		t.Fatalf("read_session tail failed: out=%+v err=%v", readTail, err)
	}
	mu.Lock()
	capturedRead := gotReadReq
	mu.Unlock()
	if capturedRead.To != "worker-1" || capturedRead.Start != "tail" || capturedRead.Offset != 2 || capturedRead.Limit != 2 || capturedRead.MaxChars != MaxReadChars || capturedRead.Query != "auth token" {
		t.Fatalf("unexpected read_session forwarded args: %+v", capturedRead)
	}
	for _, want := range []string{"Session: worker-1 [s-worker-1]", "start=tail offset=2 returned=2/4", `query="auth token"`, "hasMore=true nextOffset=4", "--- #8 [user] ---", "--- #9 [assistant] (truncated) ---"} {
		if !strings.Contains(readTail.Result.Content, want) {
			t.Fatalf("read_session fallback content missing %q:\n%s", want, readTail.Result.Content)
		}
	}

	// 不可见目标错误以 IsError 工具输出优雅反馈给模型。
	readDenied, err := h.CallTool(ToolReadSession, map[string]any{"to": "forbidden"})
	if err != nil || !readDenied.Result.IsError || !strings.Contains(readDenied.Result.Content, "not visible") {
		t.Fatalf("expected IsError tool result on denied read, got out=%+v err=%v", readDenied, err)
	}

	// 3. send_message 返回完整结构化业务 SendMessageDetails（不再内嵌通用 summaryCard）。
	fullBody := "请核对接口字段\n第二行详细上下文"
	sendOut, err := h.CallTool(ToolSendMessage, map[string]any{
		"to":      "worker-1",
		"message": fullBody,
	})
	if err != nil || sendOut.Result.IsError {
		t.Fatalf("send_message failed: out=%+v err=%v", sendOut, err)
	}
	mu.Lock()
	capturedSend := gotSendReq
	mu.Unlock()
	if capturedSend.To != "worker-1" || capturedSend.Message != fullBody {
		t.Fatalf("unexpected send_message request: %+v", capturedSend)
	}

	if sendOut.Result.IsError || !strings.Contains(sendOut.Result.Content, "[worker-1](session://s-worker-1)") {
		t.Fatalf("send_message content should include session link: out=%+v", sendOut)
	}
	var sendDet SendMessageDetails
	if err := json.Unmarshal(sendOut.Result.Details, &sendDet); err != nil {
		t.Fatalf("unmarshal send_message details failed: %v", err)
	}
	if sendDet.LetterID != "let-100" || sendDet.FromSession != "s-origin" || sendDet.ToSession != "s-worker-1" ||
		sendDet.ToLabel != "worker-1" || sendDet.ToName != "worker-1" || sendDet.Preview != "请核对接口字段" ||
		sendDet.Body != fullBody || sendDet.Fate != "queued" || sendDet.StatusLabel != "" || sendDet.IsError {
		t.Fatalf("unexpected SendMessageDetails fields: %+v", sendDet)
	}
	var rawSendMap map[string]any
	if err := json.Unmarshal(sendOut.Result.Details, &rawSendMap); err != nil {
		t.Fatalf("unmarshal raw send details failed: %v", err)
	}
	if _, hasLegacy := rawSendMap["summaryCard"]; hasLegacy {
		t.Fatalf("send_message Details must not include legacy summaryCard: %s", string(sendOut.Result.Details))
	}

	// 3b. send_message 返回 awaiting 与 refused 时给出清晰模型提示并保留 Fate/Reason。
	mu.Lock()
	sendFate, sendReason = "awaiting", "mode_parity"
	mu.Unlock()
	awaitOut, err := h.CallTool(ToolSendMessage, map[string]any{"to": "worker-1", "message": "need full approval"})
	if err != nil || awaitOut.Result.IsError || !strings.Contains(awaitOut.Result.Content, "human approval") {
		t.Fatalf("unexpected awaiting send_message result: out=%+v err=%v", awaitOut, err)
	}
	var awaitDet SendMessageDetails
	if err := json.Unmarshal(awaitOut.Result.Details, &awaitDet); err != nil || awaitDet.Fate != "awaiting" || awaitDet.Reason != "mode_parity" || awaitDet.StatusLabel != "等待批准" {
		t.Fatalf("unexpected awaiting SendMessageDetails: %+v err=%v", awaitDet, err)
	}

	mu.Lock()
	sendFate, sendReason = "refused", "inbox_full"
	mu.Unlock()
	refOut, err := h.CallTool(ToolSendMessage, map[string]any{"to": "worker-1", "message": "overflow"})
	if err != nil || refOut.Result.IsError || !strings.Contains(refOut.Result.Content, "refused") {
		t.Fatalf("unexpected refused send_message result: out=%+v err=%v", refOut, err)
	}
	var refDet SendMessageDetails
	if err := json.Unmarshal(refOut.Result.Details, &refDet); err != nil || refDet.Fate != "refused" || refDet.Reason != "inbox_full" || refDet.StatusLabel != "已拒收" {
		t.Fatalf("unexpected refused SendMessageDetails: %+v err=%v", refDet, err)
	}

	// 4. send_message 失败时返回 IsError 且附带未送达业务错误详情。
	mu.Lock()
	sendFailErr = pluginapi.NewError(pluginapi.CodeInvalidArgument, "duplicate message within 30s")
	mu.Unlock()
	failOut, err := h.CallTool(ToolSendMessage, map[string]any{"to": "worker-1", "message": "dup"})
	if err != nil || !failOut.Result.IsError {
		t.Fatalf("expected failed send_message IsError=true, got out=%+v err=%v", failOut, err)
	}
	var failDet SendMessageDetails
	if err := json.Unmarshal(failOut.Result.Details, &failDet); err != nil {
		t.Fatalf("expected SendMessageDetails on failed send_message, got det=%+v err=%v", failDet, err)
	}
	if failDet.Fate != string(SentUndelivered) || failDet.StatusLabel != "未送达" || !failDet.IsError || !strings.Contains(failDet.ErrorText, "duplicate") {
		t.Fatalf("unexpected failed SendMessageDetails: %+v", failDet)
	}
}

func TestInterceptModelContextOriginAndCacheSafeRoster(t *testing.T) {
	var phase atomic.Int32

	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv,
		plugintest.WithSessionID("s-worker-a"),
		plugintest.WithCapabilities(pluginapi.CapSessionPeer, pluginapi.CapUIPublish),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionPeer, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			if req.Action == "receipts" {
				return marshalCap(t, pluginapi.PeerReceiptsResponse{}), nil
			}
			if req.Action != "list" {
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unexpected action")
			}
			var in pluginapi.PeerListRequest
			if err := json.Unmarshal(req.Payload, &in); err != nil || !in.Linked {
				t.Errorf("InterceptModelContext must query PeerListRequest{Linked:true}, got %s", string(req.Payload))
			}

			switch req.SessionID {
			case "s-child":
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "child sessions cannot access peers")
			case "s-solo":
				return marshalCap(t, pluginapi.PeerListResponse{
					Self:  pluginapi.PeerSelfContext{SessionID: "s-solo", Title: "独立散聊"},
					Items: nil,
				}), nil
			}

			// 故意在两次调用间剧烈变动动态态字段，验证 ROSTER_SECTION 字节级完全稳定。
			st, stLabel, waitReason, todo, updated := "working", "干活", "", "步骤一", int64(1700000100)
			if phase.Load() == 1 {
				st, stLabel, waitReason, todo, updated = "waiting", "等人", "rm -rf /tmp", "步骤二", int64(1700009999)
			}
			return marshalCap(t, pluginapi.PeerListResponse{
				Self: pluginapi.PeerSelfContext{
					SessionID:     "s-worker-a",
					Name:          "backend",
					Title:         "后端实现",
					OriginID:      "s-origin",
					OriginAddress: "主设计 [s-origin]",
					OriginTitle:   "主设计",
					ReportBack:    true,
				},
				Items: []pluginapi.PeerSessionInfo{
					{
						ID:            "s-origin",
						Address:       "主设计 [s-origin]",
						Title:         "主设计",
						Linked:        true,
						Status:        st,
						StatusLabel:   stLabel,
						WaitingReason: waitReason,
						CurrentTodo:   todo,
						UpdatedAtUnix: updated,
					},
					{
						ID:            "s-worker-b",
						Address:       "frontend [s-worker-b]",
						Name:          "frontend",
						Title:         "前端联调",
						Linked:        true,
						Status:        st,
						StatusLabel:   stLabel,
						WaitingReason: waitReason,
						CurrentTodo:   todo,
						UpdatedAtUnix: updated,
					},
				},
			}), nil
		}),
	)

	// 1. 首次调用（phase=0）：同时注入 COLLAB、ORIGIN（含 reportBack 指引）与 ROSTER 命名空间贡献（lifetime=epoch）。
	resp0, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "s-worker-a",
		Payload:   json.RawMessage(`{"sessionId":"s-worker-a"}`),
	})
	if err != nil {
		t.Fatalf("Intercept phase 0 failed: %v", err)
	}
	patch0, err := pluginapi.DecodeModelContextPatch(resp0.Patch)
	if err != nil {
		t.Fatalf("decode patch0 failed: %v raw=%s", err, string(resp0.Patch))
	}
	if len(patch0.Remove) != 0 {
		t.Fatalf("unexpected remove keys: %+v", patch0.Remove)
	}
	if len(patch0.Upsert) != 3 || patch0.Upsert[0].Key != CollabSectionID || patch0.Upsert[1].Key != OriginSectionID || patch0.Upsert[2].Key != RosterSectionID {
		t.Fatalf("unexpected upsert contributions: %+v", patch0.Upsert)
	}
	collabText := patch0.Upsert[0].Text
	for _, want := range []string{"## Session collaboration", "list_sessions", "read_session", "send_message", "session://<session-id>"} {
		if !strings.Contains(collabText, want) {
			t.Fatalf("COLLAB contribution missing %q:\n%s", want, collabText)
		}
	}
	originText := patch0.Upsert[1].Text
	for _, want := range []string{"## Origin session", "主设计 [s-origin]", "read_session", "Automatic report-back is enabled", "send_message"} {
		if !strings.Contains(originText, want) {
			t.Fatalf("ORIGIN contribution missing %q:\n%s", want, originText)
		}
	}
	rosterText0 := patch0.Upsert[2].Text
	for _, want := range []string{"## Linked sessions", "主设计 [s-origin]", "frontend — 前端联调 [s-worker-b]"} {
		if !strings.Contains(rosterText0, want) {
			t.Fatalf("ROSTER contribution missing %q:\n%s", want, rosterText0)
		}
	}
	for _, forbidden := range []string{"working", "waiting", "idle", "干活", "等人", "闲着", "步骤一", "步骤二", "rm -rf", "1700000100", "1700009999"} {
		if strings.Contains(strings.ToLower(rosterText0), strings.ToLower(forbidden)) {
			t.Fatalf("ROSTER contribution leaked dynamic runtime state %q:\n%s", forbidden, rosterText0)
		}
	}

	// 2. 动态状态变化后再次拦截（phase=1）：响应 Patch 与 COLLAB/ROSTER 贡献必须字节级完全一致。
	phase.Store(1)
	resp1, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "s-worker-a",
		Payload:   json.RawMessage(`{"sessionId":"s-worker-a"}`),
	})
	if err != nil {
		t.Fatalf("Intercept phase 1 failed: %v", err)
	}
	if string(resp0.Patch) != string(resp1.Patch) {
		t.Fatalf("InterceptModelContext patch changed across dynamic state transitions (breaks KV cache):\nbefore: %s\nafter:  %s", string(resp0.Patch), string(resp1.Patch))
	}

	// 3. 独立平级顶层会话（非派生链）仍注入纯静态 sessions.collab，并清理未持有的 origin/roster 键。
	soloResp, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "s-solo",
		Payload:   json.RawMessage(`{"sessionId":"s-solo"}`),
	})
	if err != nil {
		t.Fatalf("solo intercept failed: %v", err)
	}
	soloPatch, err := pluginapi.DecodeModelContextPatch(soloResp.Patch)
	if err != nil {
		t.Fatalf("decode soloPatch failed: %v", err)
	}
	if len(soloPatch.Upsert) != 1 || soloPatch.Upsert[0].Key != CollabSectionID || soloPatch.Upsert[0].Lifetime != pluginapi.ContextLifetimeEpoch {
		t.Fatalf("solo top-level session must receive static sessions.collab, got %+v", soloPatch)
	}
	if !slices.Equal(soloPatch.Remove, []string{OriginSectionID, RosterSectionID}) {
		t.Fatalf("solo top-level session must remove unused origin/roster keys, got %+v", soloPatch.Remove)
	}

	// 若自有命名空间中曾残留旧 sessions.origin，平级会话同样在保留 sessions.collab 的同时通过 remove 清理旧键。
	cleanupResp, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "s-solo",
		Payload:   json.RawMessage(`{"sessionId":"s-solo","ownSections":[{"key":"sessions.origin","lifetime":"epoch","bytes":12}]}`),
	})
	if err != nil {
		t.Fatalf("stale cleanup intercept failed: %v", err)
	}
	cleanupPatch, err := pluginapi.DecodeModelContextPatch(cleanupResp.Patch)
	if err != nil {
		t.Fatalf("decode cleanupPatch failed: %v", err)
	}
	if len(cleanupPatch.Upsert) != 1 || cleanupPatch.Upsert[0].Key != CollabSectionID || !slices.Equal(cleanupPatch.Remove, []string{OriginSectionID, RosterSectionID}) {
		t.Fatalf("expected static collab + stale contribution removal patch, got %+v", cleanupPatch)
	}

	// 4. 子会话被拒权时优雅降级返回空响应，绝不报错阻断模型回合。
	childResp, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "s-child",
		Payload:   json.RawMessage(`{"sessionId":"s-child"}`),
	})
	if err != nil || len(childResp.Patch) != 0 {
		t.Fatalf("child session intercept must degrade to no-op, got resp=%+v err=%v", childResp, err)
	}
}

func TestRosterPromptSectionRemainsStaticForKVCache(t *testing.T) {
	TestInterceptModelContextOriginAndCacheSafeRoster(t)
}

func TestSessionsGovernanceToolsDetachSearchAndStop(t *testing.T) {
	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv,
		plugintest.WithSessionID("s-origin"),
		plugintest.WithCapabilities(pluginapi.CapSessionPeer, pluginapi.CapUIPublish),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionPeer, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			switch req.Action {
			case pluginapi.PeerActionDetach:
				return marshalCap(t, pluginapi.PeerDetachResponse{
					OK: true, SessionID: "s-wt", Address: "wt [s-wt]", DetachedFrom: "s-origin", ForkedFromPreserved: true,
				}), nil
			case pluginapi.PeerActionSearch:
				return marshalCap(t, pluginapi.PeerSearchResponse{
					Query: "auth", ScannedSessions: 2, Hits: []pluginapi.PeerSearchHit{{
						SessionID: "s-wt", Address: "wt [s-wt]", Seq: 4, Role: "assistant", Snippet: "fixed auth flow",
					}},
				}), nil
			case pluginapi.PeerActionStop:
				return marshalCap(t, pluginapi.PeerStopResponse{
					OK: true, SessionID: "s-wt", Address: "wt [s-wt]", Stopped: true, TurnID: "turn-7",
				}), nil
			default:
				return marshalCap(t, pluginapi.PeerStatsResponse{MaxPairs: PeerPairLRULimit}), nil
			}
		}),
	)

	detOut, err := h.CallTool(ToolDetachSession, map[string]any{"to": "s-wt"})
	if err != nil || detOut.Result.IsError || !strings.Contains(detOut.Result.Content, "forkedFrom preserved: true") {
		t.Fatalf("unexpected detach_session output: out=%+v err=%v", detOut, err)
	}
	searchOut, err := h.CallTool(ToolSearchSessions, map[string]any{"query": "auth", "limit": 5})
	if err != nil || searchOut.Result.IsError || !strings.Contains(searchOut.Result.Content, "fixed auth flow") {
		t.Fatalf("unexpected search_sessions output: out=%+v err=%v", searchOut, err)
	}
	stopOut, err := h.CallTool(ToolStopSession, map[string]any{"to": "s-wt", "turnId": "turn-7"})
	if err != nil || stopOut.Result.IsError || !strings.Contains(stopOut.Result.Content, "turn-7") {
		t.Fatalf("unexpected stop_session output: out=%+v err=%v", stopOut, err)
	}
}

func TestUIMountNativeSettingsAndLocaleSync(t *testing.T) {
	type recordedStatsCall struct {
		reqSessionID string
		reqCallID    string
	}
	var (
		mu         sync.Mutex
		statsCalls []recordedStatsCall
		receipts   = []pluginapi.PeerReceipt{
			{LetterID: "let-1", FromSession: "s-origin", ToSession: "s-worker", ToLabel: "worker-1", Preview: "检查构建", Fate: "queued"},
			{LetterID: "let-2", FromSession: "s-origin", ToSession: "s-qa", ToLabel: "qa", Preview: "暂停等待", Fate: "held", Reason: "restarted"},
			{LetterID: "let-3", FromSession: "s-origin", ToSession: "s-doc", ToLabel: "docs", Preview: "同步文档", Fate: "read"},
			{LetterID: "let-4", FromSession: "s-origin", ToSession: "s-rev", ToLabel: "reviewer", Preview: "审阅代码", Fate: "replied"},
			{LetterID: "let-5", FromSession: "s-other-a", ToSession: "s-other-b", ToLabel: "old", Preview: "已归档", Fate: "closed", Reason: "session_archived"},
			{LetterID: "let-6", FromSession: "s-other-a", ToSession: "s-full", ToLabel: "full", Preview: "需确认", Fate: "awaiting", Reason: "mode_parity"},
			{LetterID: "let-7", FromSession: "s-other-a", ToSession: "s-ref", ToLabel: "ref", Preview: "已拒", Fate: "refused", Reason: "refused_by_user"},
		}
	)

	computeStats := func(list []pluginapi.PeerReceipt) ReceiptStats {
		st := ReceiptStats{MaxPairs: PeerPairLRULimit}
		seen := make(map[string]struct{}, len(list))
		for _, r := range list {
			if _, dup := seen[r.LetterID]; dup {
				continue
			}
			seen[r.LetterID] = struct{}{}
			st.Total++
			switch MapFateToSentStatus(r.Fate) {
			case SentQueued:
				st.Queued++
			case SentAwaiting:
				st.Awaiting++
			case SentHeld:
				st.Held++
			case SentDelivered:
				st.Delivered++
			case SentReplied:
				st.Replied++
			case SentRefused:
				st.Refused++
			default:
				st.Undelivered++
			}
		}
		return st
	}

	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv,
		plugintest.WithSessionID("s-origin"),
		plugintest.WithCapabilities(
			pluginapi.CapSessionPeer,
			pluginapi.CapUIPublish,
			pluginapi.CapStoreRead,
			pluginapi.CapStoreWrite,
		),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionPeer, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			switch req.Action {
			case "stats":
				mu.Lock()
				statsCalls = append(statsCalls, recordedStatsCall{
					reqSessionID: req.SessionID,
					reqCallID:    req.CallID,
				})
				snap := append([]pluginapi.PeerReceipt(nil), receipts...)
				mu.Unlock()
				return marshalCap(t, computeStats(snap)), nil
			default:
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unexpected action")
			}
		}),
	)

	// 1. 启动自动发布初始 native_settings；挂载 settings 时拉取最新脱敏聚合统计并发布合规 uischema.Document。
	waitForPublishedUI(t, h, "initial native_settings", func(pub pluginapi.UIPublishBody) bool {
		return pub.SurfaceID == SettingsSlotID && len(pub.Document) > 0
	})

	beforeSettingsMount := len(h.PublishedUIs())
	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: "ext:plume.sessions:settings",
		SlotID:    SettingsSlotID,
		Kind:      pluginapi.UISlotNativeSettings,
		SessionID: "s-origin",
	}); err != nil {
		t.Fatalf("MountUI(settings) failed: %v", err)
	}
	mu.Lock()
	lastStatsCall := statsCalls[len(statsCalls)-1]
	mu.Unlock()
	if lastStatsCall.reqSessionID != "" || lastStatsCall.reqCallID != "" {
		t.Fatalf("MountUI(settings) must issue global plugin-level stats query without session scope, got %+v", lastStatsCall)
	}
	pubs := h.PublishedUIs()
	if len(pubs) <= beforeSettingsMount {
		t.Fatal("MountUI(settings) did not publish refreshed settings document")
	}
	settingsDoc, err := uischema.DecodeDocument(pubs[len(pubs)-1].Document)
	if err != nil {
		t.Fatalf("DecodeDocument(settings) failed: %v", err)
	}
	if settingsDoc.Slot != uischema.SlotNativeSettings || settingsDoc.ID != SettingsSlotID || settingsDoc.Title != "会话互通" {
		t.Fatalf("unexpected settings doc header: %+v", settingsDoc)
	}
	allTexts := strings.Join(collectNodeTexts(settingsDoc.Nodes), "\n")
	for _, want := range []string{
		"活跃回执统计", "回执 7 / 500",
		"排队中 1", "等待批准 1", "等对方开口 1", "已送达 1", "已回复 1", "已拒收 1", "未送达 1",
		"可见性隔离规则", "仅允许未归档的顶层会话互通",
		"限流与防循环护栏", "单封上限 20,000 字", "30s 原文去重", "只读分页 12,000 字/页",
	} {
		if !strings.Contains(allTexts, want) {
			t.Fatalf("settings document missing %q in:\n%s", want, allTexts)
		}
	}

	// 2. 收到 turn.finished 生命周期事件后，设置页经 sessions.peer/stats 发出无会话作用域的全局脱敏统计查询。
	mu.Lock()
	receipts[0].Fate = "held"
	receipts[0].Reason = "restarted"
	statsBeforeHook := len(statsCalls)
	mu.Unlock()
	settingsRevBeforeHook := pubs[len(pubs)-1].Revision
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev:turn-1",
		SessionID: "s-unrelated",
		TurnID:    "turn:1",
		Outcome:   pluginapi.OutcomeCompleted,
	}); err != nil {
		t.Fatalf("EmitHook(turn.finished) failed: %v", err)
	}
	hookSetPub := waitForPublishedUI(t, h, "settings refreshed globally on turn.finished", func(pub pluginapi.UIPublishBody) bool {
		return pub.SurfaceID == SettingsSlotID && pub.Revision > settingsRevBeforeHook && len(pub.Document) > 0
	})
	hookSetDoc, err := uischema.DecodeDocument(hookSetPub.Document)
	if err != nil {
		t.Fatalf("DecodeDocument(hook settings) failed: %v", err)
	}
	hookSetTexts := strings.Join(collectNodeTexts(hookSetDoc.Nodes), "\n")
	for _, want := range []string{"回执 7 / 500", "排队中 0", "等待批准 1", "等对方开口 2", "已送达 1", "已回复 1", "已拒收 1", "未送达 1"} {
		if !strings.Contains(hookSetTexts, want) {
			t.Fatalf("turn.finished settings refresh must aggregate global stats (missing %q):\n%s", want, hookSetTexts)
		}
	}
	mu.Lock()
	hookStatsCalls := append([]recordedStatsCall(nil), statsCalls[statsBeforeHook:]...)
	mu.Unlock()
	if len(hookStatsCalls) == 0 || hookStatsCalls[0].reqSessionID != "" || hookStatsCalls[0].reqCallID != "" {
		t.Fatalf("lifecycle hook settings stats query must not carry session/call scope, got %+v", hookStatsCalls)
	}

	// 3. 切换语言为 en：native_settings 同步切换为英文文案。
	if err := h.EmitStateSync(pluginapi.StateSyncBody{
		Scope: pluginapi.StateScopeLocale,
		Data:  json.RawMessage(`{"locale":"en"}`),
	}); err != nil {
		t.Fatalf("EmitStateSync(locale=en) failed: %v", err)
	}
	enSetPub := waitForPublishedUI(t, h, "english native_settings", func(pub pluginapi.UIPublishBody) bool {
		if pub.SurfaceID != SettingsSlotID || len(pub.Document) == 0 {
			return false
		}
		doc, decErr := uischema.DecodeDocument(pub.Document)
		return decErr == nil && doc.Title == "Session Messaging"
	})
	enDoc, _ := uischema.DecodeDocument(enSetPub.Document)
	enTextsJoined := strings.Join(collectNodeTexts(enDoc.Nodes), "\n")
	for _, want := range []string{"Active Receipt Statistics", "Awaiting approval 1", "Refused 1", "Visibility Isolation Rules", "Rate Limits & Safety Guardrails", "Waiting for user"} {
		if !strings.Contains(enTextsJoined, want) {
			t.Fatalf("english settings doc missing %q:\n%s", want, enTextsJoined)
		}
	}

	// 4. 卸载设置表面后，后续生命周期事件不再触发无效设置刷新。
	if err := h.UnmountUI(pluginapi.UIUnmountBody{SurfaceID: "ext:plume.sessions:settings", Reason: "closed"}); err != nil {
		t.Fatalf("UnmountUI(settings) failed: %v", err)
	}
	mu.Lock()
	statsBeforeDel := len(statsCalls)
	mu.Unlock()
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionDeleted,
		EventID:   "ev:del-1",
		SessionID: "s-worker",
	}); err != nil {
		t.Fatalf("EmitHook(session.deleted) failed: %v", err)
	}
	// 执行一次只读命令作为事件队列同步屏障，确保删除事件已处理完毕且未触发设置统计拉取。
	if _, err := h.ListCommands(); err != nil {
		t.Fatalf("ListCommands barrier failed: %v", err)
	}
	mu.Lock()
	statsAfterDel := len(statsCalls)
	mu.Unlock()
	if statsAfterDel != statsBeforeDel {
		t.Fatalf("unmounted settings must not refresh stats on session.deleted: before=%d after=%d", statsBeforeDel, statsAfterDel)
	}
}

func TestContractSpecRestartAndConcurrentRaceSafety(t *testing.T) {
	manifest, runStream := ContractSpec(pluginapi.Identity{ID: PluginID, Version: "1.0.0"})
	if manifest.ID != PluginID || runStream == nil {
		t.Fatalf("unexpected ContractSpec result: manifest=%+v", manifest)
	}
	for round := 0; round < 2; round++ {
		h2pR, h2pW := io.Pipe()
		p2hR, p2hW := io.Pipe()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			err := runStream(ctx, h2pR, p2hW)
			_ = p2hW.Close()
			done <- err
		}()
		cancel()
		_ = h2pW.Close()
		_ = p2hR.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("ContractSpec round %d did not exit cleanly", round)
		}
	}

	// 并发竞态自检：同时执行工具调用、拦截器、UI 挂载与回执刷新，验证无数据竞态。
	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv,
		plugintest.WithSessionID("s-race"),
		plugintest.WithConcurrency(4),
		plugintest.WithAllCapabilities(),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionPeer, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			switch req.Action {
			case "list":
				return marshalCap(t, pluginapi.PeerListResponse{
					Self:  pluginapi.PeerSelfContext{SessionID: req.SessionID, OriginID: "s-root", OriginTitle: "Root"},
					Items: []pluginapi.PeerSessionInfo{{ID: "s-root", Address: "Root [s-root]", Title: "Root", Linked: true, Status: "idle"}},
					Total: 1,
				}), nil
			case "send":
				return marshalCap(t, pluginapi.PeerSendResponse{
					LetterID:    fmt.Sprintf("let-%s", req.CallID),
					FromSession: req.SessionID,
					ToSession:   "s-root",
					ToLabel:     "Root",
					Fate:        "queued",
				}), nil
			default:
				return marshalCap(t, pluginapi.PeerReceiptsResponse{}), nil
			}
		}),
	)

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		gid := g
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 4; i++ {
				if _, err := h.CallTool(ToolListSessions, map[string]any{"linked": true}); err != nil {
					t.Errorf("concurrent list_sessions failed: %v", err)
				}
				if _, err := h.CallTool(ToolSendMessage, map[string]any{"to": "s-root", "message": fmt.Sprintf("msg-%d-%d", gid, i)}); err != nil {
					t.Errorf("concurrent send_message failed: %v", err)
				}
				if _, err := h.Intercept(pluginapi.HookInterceptRequest{
					Hook:      pluginapi.InterceptModelContext,
					Phase:     pluginapi.PhaseBefore,
					SessionID: "s-race",
				}); err != nil {
					t.Errorf("concurrent intercept failed: %v", err)
				}
			}
		}()
	}
	wg.Wait()
}
