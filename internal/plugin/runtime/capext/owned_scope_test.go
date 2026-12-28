// owned_scope_test.go 验证会话观测归属隔离、受限子会话网关作用域边界、跨插件读写隔离与可信代管身份注入。
package capext

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/session"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capext/subsessions"
	"plume/internal/plugin/runtime/capimpl"
)

func TestSessionLiveHubOwnedScopeDeltaCoalesceAndUTF8Chunking(t *testing.T) {
	var (
		mu  sync.Mutex
		got = map[string][]pluginapi.SessionLiveFrame{}
	)
	observers := []ReadyLiveObserver{
		{PluginID: "dev.example.bots", InstGen: 1, Observe: pluginapi.StewardObserveOwned, AllowDrafts: true},
		{PluginID: "dev.example.other", InstGen: 1, Observe: pluginapi.StewardObserveOwned, AllowDrafts: true},
		{PluginID: "plume.all", InstGen: 1, Observe: pluginapi.StewardObserveAll, AllowDrafts: true},
		{PluginID: "plume.headers-only", InstGen: 1, Observe: pluginapi.StewardObserveAll, AllowDrafts: false},
	}
	hub := NewSessionLiveHub(
		func() []ReadyLiveObserver { return observers },
		func(pid string, _ uint64, frame pluginapi.SessionLiveFrame, _ string) {
			mu.Lock()
			defer mu.Unlock()
			got[pid] = append(got[pid], frame)
		},
	)
	defer hub.Close()
	hub.SetSessionOwnerLookup(func(_ context.Context, sid string) string {
		if sid == "s-bots" {
			return "dev.example.bots"
		}
		if sid == "s-other" {
			return "dev.example.other"
		}
		return ""
	})

	hub.AppendTextDelta("s-other", "t1", 0, "机密")
	hub.FinishSession("s-other")
	hub.FinishSession("s-top")

	hub.AppendTextDelta("s-bots", "t2", 0, "你好，")
	hub.AppendTextDelta("s-bots", "t2", 0, "世界！")
	hub.FinishSession("s-bots")

	mu.Lock()
	defer mu.Unlock()
	if len(got["dev.example.bots"]) != 2 {
		t.Fatalf("bots should receive exactly 2 frames (merged delta + finish), got %+v", got["dev.example.bots"])
	}
	if got["dev.example.bots"][0].Phase != pluginapi.LivePhaseStreaming || got["dev.example.bots"][0].TextDelta != "你好，世界！" {
		t.Fatalf("delta not merged before terminal flush: %+v", got["dev.example.bots"][0])
	}
	if got["dev.example.bots"][1].Phase != pluginapi.LivePhaseIdle || got["dev.example.bots"][1].Running || got["dev.example.bots"][1].Seq <= got["dev.example.bots"][0].Seq {
		t.Fatalf("expected ordered idle frame after flushed delta, got %+v", got["dev.example.bots"][1])
	}
	if len(got["dev.example.other"]) != 2 || got["dev.example.other"][0].SessionID != "s-other" {
		t.Fatalf("other plugin got unexpected frames: %+v", got["dev.example.other"])
	}
	if len(got["plume.all"]) != 5 {
		t.Fatalf("observe=all should receive all 5 frames, got %d", len(got["plume.all"]))
	}
	for _, f := range got["plume.headers-only"] {
		if f.TextDelta != "" {
			t.Fatalf("headers-only observer must never receive non-empty TextDelta: %+v", f)
		}
	}

	big := strings.Repeat("汉", 25000)
	chunks := splitLiveUTF8Chunks(big, maxLiveTextDeltaBytes)
	for _, c := range chunks {
		if !utf8.ValidString(c) || len(c) > maxLiveTextDeltaBytes {
			t.Fatalf("invalid utf8 or oversized chunk: len=%d valid=%v", len(c), utf8.ValidString(c))
		}
	}
	if strings.Join(chunks, "") != big || len(chunks) < 2 {
		t.Fatalf("utf8 chunk join mismatch: chunks=%d len=%d", len(chunks), len(strings.Join(chunks, "")))
	}
}

func TestScopedLaunchGatewayAndOwnedSessionIsolation(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	ownSum, err := st.CreateWithOptions(ctx, session.CreateOptions{Owner: "dev.example.bots", Title: "own"})
	if err != nil {
		t.Fatal(err)
	}
	otherSum, err := st.CreateWithOptions(ctx, session.CreateOptions{Owner: "dev.example.other", Title: "other"})
	if err != nil {
		t.Fatal(err)
	}

	stub := &stubCollabSubsessionOps{launchResp: pluginapi.SubsessionLaunchResponse{OK: true, SessionID: ownSum.ID}}
	h := &sessionHandler{deps: Deps{Store: st, CollabSubsessionOps: stub}}
	caller := capgate.CallerIdentity{
		PluginID: "dev.example.bots",
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapSessionsRead, Scope: "owned"},
			{Name: pluginapi.CapSessionsWrite, Scope: "owned-lifecycle"},
			{Name: pluginapi.CapSessionsSubsession, Scope: "owned-readonly"},
		},
	}

	for _, bad := range []string{
		`{"owner":"plume.subagents","title":"x"}`,
		`{"parentSessionId":"` + otherSum.ID + `"}`,
		`{"forkFromSessionId":"` + otherSum.ID + `"}`,
		`{"useWorktree":true}`,
	} {
		if _, err := h.handleSubsession(ctx, capgate.Request{Caller: caller, Action: "launch", Payload: json.RawMessage(bad)}); err == nil {
			t.Fatalf("expected launch payload %s rejected", bad)
		}
	}

	raw, err := h.handleSubsession(ctx, capgate.Request{
		Caller:  caller,
		Action:  "launch",
		Payload: json.RawMessage(`{"title":"bot","toolAllowlist":[],"startTurn":true,"prompt":"hi"}`),
	})
	if err != nil {
		t.Fatalf("valid launch failed: %v", err)
	}
	var lr pluginapi.SubsessionLaunchResponse
	_ = json.Unmarshal(raw, &lr)
	if stub.lastCaller != "dev.example.bots" || !stub.lastScope.Restricted || !stub.lastScope.ReadOnly || !stub.lastScope.IsolatedContext {
		t.Fatalf("gateway must inject caller & readonly scope flags: caller=%q scope=%+v", stub.lastCaller, stub.lastScope)
	}
	if stub.lastLaunchReq.Owner != "dev.example.bots" || !stub.lastLaunchReq.ReadOnly || stub.lastLaunchReq.ToolAllowlist == nil || len(*stub.lastLaunchReq.ToolAllowlist) != 0 {
		t.Fatalf("unexpected forwarded launch req: %+v", stub.lastLaunchReq)
	}

	// 跨插件读写与 start/wait/report 均须被 owned 作用域拦截。
	if _, err := h.handleRead(ctx, capgate.Request{Caller: caller, Action: "get", Payload: json.RawMessage(`{"sessionId":"` + otherSum.ID + `"}`)}); err == nil {
		t.Fatal("expected cross-plugin read denied")
	}
	if _, err := h.handleWrite(ctx, capgate.Request{Caller: caller, Action: "archive", Payload: json.RawMessage(`{"sessionId":"` + otherSum.ID + `"}`)}); err == nil {
		t.Fatal("expected cross-plugin archive denied")
	}
	for _, action := range []string{"start", "wait", "report"} {
		if _, err := h.handleSubsession(ctx, capgate.Request{Caller: caller, Action: action, Payload: json.RawMessage(`{"sessionId":"` + otherSum.ID + `","prompt":"hi"}`)}); err == nil {
			t.Fatalf("expected scoped cross-plugin %s denied", action)
		}
	}
	// 受限作用域禁止 register_task 等非白名单子会话动作。
	if _, err := h.handleSubsession(ctx, capgate.Request{Caller: caller, Action: "register_task", Payload: json.RawMessage(`{"task":{"id":"t1"}}`)}); err == nil {
		t.Fatal("expected register_task denied under owned-readonly scope")
	}
	// 自有会话 start 允许转发。
	if _, err := h.handleSubsession(ctx, capgate.Request{Caller: caller, Action: "start", Payload: json.RawMessage(`{"sessionId":"` + ownSum.ID + `","prompt":"ok"}`)}); err != nil {
		t.Fatalf("owned session start failed: %v", err)
	}

	// 无 owned-* 作用域的外置插件同样注入调用方身份，且不强加 Restricted 标记。
	fullCaller := capgate.CallerIdentity{
		PluginID:     "com.example.full-agent",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsSubsession}},
	}
	if _, err := h.handleSubsession(ctx, capgate.Request{
		Caller:  fullCaller,
		Action:  "launch",
		Payload: json.RawMessage(`{"owner":"com.example.full-agent","title":"full"}`),
	}); err != nil {
		t.Fatalf("unscoped external launch failed: %v", err)
	}
	if stub.lastCaller != "com.example.full-agent" || stub.lastScope.Restricted || stub.lastScope.IsolatedContext {
		t.Fatalf("unscoped external launch must inject caller without forced restriction: caller=%q scope=%+v", stub.lastCaller, stub.lastScope)
	}
}

func TestWorktreeOwnedScopeIsolation(t *testing.T) {
	ctx := context.Background()
	caller := capgate.CallerIdentity{
		PluginID:     "dev.example.bots",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsSubsession, Scope: "owned-worktree"}},
	}
	if _, _, err := subsessions.PrepareScopedLaunch(ctx, caller, pluginapi.SubsessionLaunchRequest{ReadOnly: false, UseWorktree: false}); err == nil {
		t.Fatal("expected writable launch without useWorktree denied")
	}
	lctx, _, err := subsessions.PrepareScopedLaunch(ctx, caller, pluginapi.SubsessionLaunchRequest{ReadOnly: false, UseWorktree: true})
	if err != nil || !subsessions.ScopeFlagsFromContext(lctx).RequireWorktree {
		t.Fatalf("expected RequireWorktree flag set, err=%v flags=%+v", err, subsessions.ScopeFlagsFromContext(lctx))
	}
}

func TestSessionStewardLaunchUsesTrustedCaller(t *testing.T) {
	store, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	stub := &stubCollabSubsessionOps{launchResp: pluginapi.SubsessionLaunchResponse{OK: true, SessionID: "s-steward"}}
	router := capimpl.New(capimpl.Config{})
	registerSessionHandlers(router, Deps{Store: store, CollabSubsessionOps: stub})
	caller := capgate.CallerIdentity{
		PluginID:     "com.example.real",
		Manage:       pluginapi.StewardManageSessions,
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionManage}},
	}
	raw, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, "launch", "", map[string]string{"Steward": "com.example.forged"})
	if err != nil {
		t.Fatal(err)
	}
	var resp pluginapi.SubsessionLaunchResponse
	if err := json.Unmarshal(raw, &resp); err != nil || resp.SessionID != "s-steward" {
		t.Fatalf("unexpected launch response: %s err=%v", raw, err)
	}
	if stub.lastSteward != caller.PluginID || stub.lastLaunchReq.Steward != caller.PluginID {
		t.Fatalf("steward identity must come from trusted caller: ctx=%q req=%q", stub.lastSteward, stub.lastLaunchReq.Steward)
	}
	caller.Capabilities = nil
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, "launch", "", map[string]string{"Steward": "com.example.real"}); err == nil {
		t.Fatal("未授权代管仍可创建")
	}
	caller.Manage = pluginapi.StewardManageNone
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, "launch", "", map[string]string{"Steward": "com.example.real"}); err == nil {
		t.Fatal("管理范围缺失仍可创建")
	}
}
