// compact_sync_regression_test.go 验证重型主会话下侧聊经 compact 视图同步 <main-chat-delta>、
// read_main_chat 分页/搜索、Limit=1 轻量关闭探测及拉取失败显式降级提示不推水位的回归契约。
package sidechat

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestHeavyParentSessionCompactSyncReadMainChatAndFetchErrorNotice(t *testing.T) {
	t.Parallel()

	env := newSideChatTestEnv()
	seedParentAndSideSessions(env)

	heavyOld := strings.Repeat("O", 40*1024)
	heavyNew := strings.Repeat("N", 40*1024)
	heavyOutput := strings.Repeat("R", 20*1024)
	heavyThinking := strings.Repeat("T", 10*1024)

	rawMsgs := make([]map[string]any, 0, 10)
	for i := 1; i <= 10; i++ {
		if i%2 == 1 {
			text := fmt.Sprintf("user turn #%d", i)
			if i == 5 {
				text = "user turn #5 with unique-needle-700k marker"
			}
			rawMsgs = append(rawMsgs, map[string]any{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": text},
					{
						"type":      "tool_result",
						"toolUseId": fmt.Sprintf("tu-%d", i),
						"name":      "edit_file",
						"summary":   fmt.Sprintf("edited file-%d.go", i),
						"diffPath":  fmt.Sprintf("pkg/file-%d.go", i),
						"diffOld":   heavyOld,
						"diffNew":   heavyNew,
						"content":   heavyOutput,
						"details":   map[string]any{"rawBlob": heavyOutput},
						"changes":   map[string]any{"paths": []string{fmt.Sprintf("pkg/file-%d.go", i)}},
					},
				},
			})
			continue
		}
		reply := fmt.Sprintf("assistant reply #%d", i)
		if i == 10 {
			reply = "latest-parent-summary-700k completed cleanly"
		}
		rawMsgs = append(rawMsgs, map[string]any{
			"role": "assistant",
			"content": []map[string]any{
				{"type": "thinking", "thinking": heavyThinking, "signature": "sig-secret"},
				{"type": "text", "text": reply},
				{
					"type":     "tool_use",
					"id":       fmt.Sprintf("tu-%d", i),
					"name":     "edit_file",
					"input":    map[string]any{"path": "pkg/a.go", "patch": strings.Repeat("p", 3000)},
					"rawInput": heavyNew,
				},
			},
		})
	}
	rawBytes, err := json.Marshal(rawMsgs)
	if err != nil {
		t.Fatalf("marshal raw heavy messages failed: %v", err)
	}
	if len(rawBytes) <= 700*1024 {
		t.Fatalf("test fixture raw messages must exceed 700 KiB, got %d bytes", len(rawBytes))
	}
	env.rawMessages["parent-1"] = rawMsgs

	// 侧聊消息放入 env.messages 但 meta.MessageCount 保持 0，验证关闭确认走 Limit=1 的轻量探测。
	env.messages["side-1"] = []chatMessage{
		{Role: "user", TextField: "side turn 1"},
		{Role: "assistant", TextField: "side reply 1"},
	}

	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv, env.harnessOpts(
		plugintest.WithSessionID("side-1"),
		plugintest.WithStore(map[string]any{
			kvKeyBindings: persistedBindings{
				Order:        []string{"tab-1"},
				Items:        map[string]tabBinding{"tab-1": {TabID: "tab-1", ParentID: "parent-1", SideID: "side-1", Title: "Side 1"}},
				ActiveParent: map[string]string{"parent-1": "tab-1"},
			},
		}),
	)...)

	// 1. >700 KiB 父会话通过 compact 视图自动注入 <main-chat-delta> 成功。
	ctxResp, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "side-1",
	})
	if err != nil {
		t.Fatalf("InterceptModelContext on >700 KiB parent failed: %v", err)
	}
	var patch modelContextPatch
	if err := json.Unmarshal(ctxResp.Patch, &patch); err != nil {
		t.Fatalf("decode modelContextPatch failed: %v", err)
	}
	var deltaText string
	for _, sec := range patch.AddSections {
		if sec.ID == sectionDeltaID {
			deltaText = sec.Text
		}
	}
	if !strings.Contains(deltaText, "latest-parent-summary-700k") || !strings.Contains(deltaText, "edited file-9.go") {
		t.Fatalf("expected compact <main-chat-delta> with latest reply & tool summary, got %q", deltaText)
	}
	env.mu.Lock()
	if len(env.messageReqs) == 0 || env.messageReqs[0].View != pluginapi.SessionMessagesViewCompact {
		t.Fatalf("expected fetchSessionMessages to request compact view, got %+v", env.messageReqs)
	}
	env.mu.Unlock()

	// 2. read_main_chat 在默认、小 limit/maxChars、以及 query 三种调用下全部成功。
	defOut, err := h.CallTool(ToolReadMainChat, map[string]any{})
	if err != nil || defOut.Result.IsError {
		t.Fatalf("read_main_chat(default) failed: out=%+v err=%v", defOut.Result, err)
	}
	var defPage ScanPage
	if err := json.Unmarshal(defOut.Result.Details, &defPage); err != nil || defPage.Returned == 0 {
		t.Fatalf("unexpected default read_main_chat page: %+v err=%v", defPage, err)
	}

	smallOut, err := h.CallTool(ToolReadMainChat, map[string]any{"start": "latest", "limit": 2, "maxChars": 400})
	if err != nil || smallOut.Result.IsError {
		t.Fatalf("read_main_chat(small) failed: out=%+v err=%v", smallOut.Result, err)
	}
	var smallPage ScanPage
	if err := json.Unmarshal(smallOut.Result.Details, &smallPage); err != nil || smallPage.Returned == 0 || runeLen(smallPage.Content) > 400 || !smallPage.HasMore {
		t.Fatalf("unexpected small-budget read_main_chat page: %+v err=%v", smallPage, err)
	}

	qOut, err := h.CallTool(ToolReadMainChat, map[string]any{"query": "unique-needle-700k"})
	if err != nil || qOut.Result.IsError {
		t.Fatalf("read_main_chat(query) failed: out=%+v err=%v", qOut.Result, err)
	}
	var qPage ScanPage
	if err := json.Unmarshal(qOut.Result.Details, &qPage); err != nil || qPage.TotalMatches != 1 || !strings.Contains(qPage.Content, "unique-needle-700k") {
		t.Fatalf("unexpected query read_main_chat page: %+v err=%v", qPage, err)
	}

	// 3. 关闭确认检查仅以 limit=1 + view=compact 探测侧聊消息存在性，不拉取全量历史。
	env.mu.Lock()
	reqIdxBeforeClose := len(env.messageReqs)
	env.mu.Unlock()
	closeArgs, _ := json.Marshal(map[string]any{"tabId": "tab-1"})
	closeResp, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: PanelSlotID,
		Method:    actionTabClose,
		SessionID: "parent-1",
		Args:      closeArgs,
	})
	if err != nil || !strings.Contains(string(closeResp.Result), `"needsConfirm":true`) {
		t.Fatalf("expected needsConfirm=true for non-empty side tab, resp=%s err=%v", string(closeResp.Result), err)
	}
	env.mu.Lock()
	var sawLimitOneProbe bool
	for _, r := range env.messageReqs[reqIdxBeforeClose:] {
		if r.SessionID == "side-1" && r.Limit == 1 && r.View == pluginapi.SessionMessagesViewCompact {
			sawLimitOneProbe = true
		}
	}
	env.mu.Unlock()
	if !sawLimitOneProbe {
		t.Fatal("expected sideSessionHasMessages to probe with limit=1 and view=compact")
	}

	// 4. 父会话拉取失败时：不推进水位，显式注入带错误原因与 read_main_chat 提示的 sectionDeltaID；恢复后完整补注新消息。
	env.mu.Lock()
	env.rawMessages["parent-1"] = append(env.rawMessages["parent-1"], map[string]any{
		"role":    "user",
		"content": []map[string]any{{"type": "text", "text": "after-transient-failure-msg"}},
	})
	env.failMessagesFor["parent-1"] = errors.New("db busy timeout")
	env.mu.Unlock()

	errCtxResp, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "side-1",
	})
	if err != nil {
		t.Fatalf("InterceptModelContext during fetch failure returned error: %v", err)
	}
	var errPatch modelContextPatch
	if err := json.Unmarshal(errCtxResp.Patch, &errPatch); err != nil {
		t.Fatalf("decode error patch failed: %v", err)
	}
	var errNotice string
	for _, sec := range errPatch.AddSections {
		if sec.ID == sectionDeltaID {
			errNotice = sec.Text
		}
	}
	if !strings.Contains(errNotice, "db busy timeout") || !strings.Contains(errNotice, "read_main_chat") || !strings.Contains(errNotice, "<main-chat-delta>") {
		t.Fatalf("expected explicit degradation notice in sectionDeltaID, got %q", errNotice)
	}

	env.mu.Lock()
	delete(env.failMessagesFor, "parent-1")
	env.mu.Unlock()
	recovResp, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "side-1",
	})
	if err != nil {
		t.Fatalf("InterceptModelContext after recovery failed: %v", err)
	}
	var recovPatch modelContextPatch
	_ = json.Unmarshal(recovResp.Patch, &recovPatch)
	var recovDelta string
	for _, sec := range recovPatch.AddSections {
		if sec.ID == sectionDeltaID {
			recovDelta = sec.Text
		}
	}
	if !strings.Contains(recovDelta, "after-transient-failure-msg") {
		t.Fatalf("watermark must not advance on error; expected missed message after recovery, got %q", recovDelta)
	}
}
