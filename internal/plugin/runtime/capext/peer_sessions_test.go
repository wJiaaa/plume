// peer_sessions_test.go 验证 sessions.peer 纯协议网关的全部 8 个动作分发、调用会话/插件身份透传及未配置守卫。
package capext

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/delivery"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

type fakePeerOps struct {
	liveByID map[string]PeerLiveInfo
}

var _ PeerOps = (*fakePeerOps)(nil)

func (f *fakePeerOps) LiveStatuses(_ context.Context, ids []string) map[string]PeerLiveInfo {
	out := make(map[string]PeerLiveInfo, len(ids))
	for _, id := range ids {
		if info, ok := f.liveByID[id]; ok {
			out[id] = info
		}
	}
	return out
}

func (f *fakePeerOps) OnLetterSent(delivery.PeerLetter, delivery.LetterReceipt) {}

type stubPeerSessionOps struct {
	lastAction     string
	lastCallerSID  string
	lastCallerPlug string
	lastSendReq    pluginapi.PeerSendRequest
	lastStopReq    pluginapi.PeerStopRequest
	lastDetachReq  pluginapi.PeerDetachRequest
}

var _ PeerSessionOps = (*stubPeerSessionOps)(nil)

func (s *stubPeerSessionOps) List(_ context.Context, callerSID string, _ pluginapi.PeerListRequest) (pluginapi.PeerListResponse, error) {
	s.lastAction = pluginapi.PeerActionList
	s.lastCallerSID = callerSID
	return pluginapi.PeerListResponse{Self: pluginapi.PeerSelfContext{SessionID: callerSID}, Total: 1}, nil
}

func (s *stubPeerSessionOps) Read(_ context.Context, callerSID string, req pluginapi.PeerReadRequest) (pluginapi.PeerReadResponse, error) {
	s.lastAction = pluginapi.PeerActionRead
	s.lastCallerSID = callerSID
	return pluginapi.PeerReadResponse{SessionID: req.To, Returned: 1}, nil
}

func (s *stubPeerSessionOps) Send(_ context.Context, callerSID, callerPluginID string, req pluginapi.PeerSendRequest) (pluginapi.PeerSendResponse, error) {
	s.lastAction = pluginapi.PeerActionSend
	s.lastCallerSID = callerSID
	s.lastCallerPlug = callerPluginID
	s.lastSendReq = req
	return pluginapi.PeerSendResponse{LetterID: "let-1", FromSession: callerSID, ToSession: req.To, Fate: "queued"}, nil
}

func (s *stubPeerSessionOps) Receipts(_ context.Context, callerSID string, _ pluginapi.PeerReceiptsRequest) (pluginapi.PeerReceiptsResponse, error) {
	s.lastAction = pluginapi.PeerActionReceipts
	s.lastCallerSID = callerSID
	return pluginapi.PeerReceiptsResponse{Receipts: []pluginapi.PeerReceipt{{LetterID: "let-1"}}}, nil
}

func (s *stubPeerSessionOps) Stats(_ context.Context) (pluginapi.PeerStatsResponse, error) {
	s.lastAction = pluginapi.PeerActionStats
	return pluginapi.PeerStatsResponse{Total: 3, MaxPairs: 100}, nil
}

func (s *stubPeerSessionOps) Search(_ context.Context, callerSID string, req pluginapi.PeerSearchRequest) (pluginapi.PeerSearchResponse, error) {
	s.lastAction = pluginapi.PeerActionSearch
	s.lastCallerSID = callerSID
	return pluginapi.PeerSearchResponse{Query: req.Query, ScannedSessions: 2}, nil
}

func (s *stubPeerSessionOps) Stop(_ context.Context, callerSID string, req pluginapi.PeerStopRequest) (pluginapi.PeerStopResponse, error) {
	s.lastAction = pluginapi.PeerActionStop
	s.lastCallerSID = callerSID
	s.lastStopReq = req
	return pluginapi.PeerStopResponse{OK: true, SessionID: req.To, Stopped: true}, nil
}

func (s *stubPeerSessionOps) Detach(_ context.Context, callerSID string, req pluginapi.PeerDetachRequest) (pluginapi.PeerDetachResponse, error) {
	s.lastAction = pluginapi.PeerActionDetach
	s.lastCallerSID = callerSID
	s.lastDetachReq = req
	return pluginapi.PeerDetachResponse{OK: true, SessionID: req.To, DetachedFrom: callerSID, ForkedFromPreserved: true}, nil
}

func TestPeerSessionGatewayProtocolDispatchAndNilGuard(t *testing.T) {
	caller := capgate.CallerIdentity{
		PluginID:     "plume.side-chat",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionPeer}},
	}

	// 1. 未注入 PeerSessionOps 时所有动作均返回 CodeUnsupported。
	nilRouter := capimpl.New(capimpl.Config{})
	RegisterAll(nilRouter, Deps{})
	for _, action := range []string{
		pluginapi.PeerActionList, pluginapi.PeerActionRead, pluginapi.PeerActionSend,
		pluginapi.PeerActionReceipts, pluginapi.PeerActionStats, pluginapi.PeerActionSearch,
		pluginapi.PeerActionStop, pluginapi.PeerActionDetach,
	} {
		_, err := invokeSess(t, nilRouter, caller, pluginapi.CapSessionPeer, action, "sess-1", map[string]any{})
		assertSessErrCode(t, err, pluginapi.CodeUnsupported)
	}

	// 2. 注入 PeerSessionOps 后全部 8 个动作精准透传调用会话与插件身份。
	stub := &stubPeerSessionOps{}
	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{PeerSessionOps: stub})

	rawSend, err := invokeSess(t, router, caller, pluginapi.CapSessionPeer, pluginapi.PeerActionSend, "sess-self", map[string]any{
		"to": "sess-peer", "message": "hello peer",
	})
	if err != nil {
		t.Fatalf("peer send failed: %v", err)
	}
	var sendResp pluginapi.PeerSendResponse
	if err := json.Unmarshal(rawSend, &sendResp); err != nil || sendResp.LetterID != "let-1" {
		t.Fatalf("unexpected peer send resp: %s err=%v", rawSend, err)
	}
	if stub.lastCallerSID != "sess-self" || stub.lastCallerPlug != "plume.side-chat" || stub.lastSendReq.To != "sess-peer" {
		t.Fatalf("unexpected peer send capture: sid=%q plug=%q req=%+v", stub.lastCallerSID, stub.lastCallerPlug, stub.lastSendReq)
	}

	for _, tc := range []struct {
		action  string
		payload map[string]any
	}{
		{pluginapi.PeerActionList, map[string]any{"linked": true}},
		{pluginapi.PeerActionRead, map[string]any{"to": "sess-peer"}},
		{pluginapi.PeerActionReceipts, map[string]any{"limit": 10}},
		{pluginapi.PeerActionStats, map[string]any{}},
		{pluginapi.PeerActionSearch, map[string]any{"query": "auth"}},
		{pluginapi.PeerActionStop, map[string]any{"to": "sess-child", "turnId": "t1"}},
		{pluginapi.PeerActionDetach, map[string]any{"to": "self"}},
	} {
		if _, err := invokeSess(t, router, caller, pluginapi.CapSessionPeer, tc.action, "sess-self", tc.payload); err != nil {
			t.Fatalf("peer %s failed: %v", tc.action, err)
		}
		if stub.lastAction != tc.action {
			t.Fatalf("peer %s dispatched to %q", tc.action, stub.lastAction)
		}
	}

	// 3. 未知动作返回 CodeInvalidArgument。
	_, err = invokeSess(t, router, caller, pluginapi.CapSessionPeer, "bogus", "sess-self", map[string]any{})
	assertSessErrCode(t, err, pluginapi.CodeInvalidArgument)
}
