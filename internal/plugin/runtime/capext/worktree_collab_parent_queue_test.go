// worktree_collab_parent_queue_test.go 验证 parent.enqueue 纯协议网关分发、缺省会话继承、未配置失败与工作树错误映射。
package capext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

type stubParentQueueOps struct {
	lastAction     string
	lastFromPlugin string
	lastEnqueueReq pluginapi.ParentEnqueueRequest
	lastClearReq   pluginapi.ParentEnqueueClearRequest
	lastListReq    pluginapi.ParentEnqueueListRequest
	err            error
}

var _ ParentQueueOps = (*stubParentQueueOps)(nil)

func (s *stubParentQueueOps) Enqueue(_ context.Context, fromPlugin string, req pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error) {
	s.lastAction = "enqueue"
	s.lastFromPlugin = fromPlugin
	s.lastEnqueueReq = req
	if s.err != nil {
		return pluginapi.ParentEnqueueResponse{}, s.err
	}
	return pluginapi.ParentEnqueueResponse{OK: true, ParentSessionID: req.ParentSessionID, QueueItemID: "pq-1", Queued: true, QueueLen: 1}, nil
}

func (s *stubParentQueueOps) Send(_ context.Context, fromPlugin string, req pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error) {
	s.lastAction = "send"
	s.lastFromPlugin = fromPlugin
	s.lastEnqueueReq = req
	return pluginapi.ParentEnqueueResponse{OK: true, ParentSessionID: req.ParentSessionID, TurnID: "turn-1"}, s.err
}

func (s *stubParentQueueOps) Steer(_ context.Context, fromPlugin string, req pluginapi.ParentEnqueueRequest) (pluginapi.ParentEnqueueResponse, error) {
	s.lastAction = "steer"
	s.lastFromPlugin = fromPlugin
	s.lastEnqueueReq = req
	return pluginapi.ParentEnqueueResponse{OK: true, ParentSessionID: req.ParentSessionID}, s.err
}

func (s *stubParentQueueOps) Clear(_ context.Context, req pluginapi.ParentEnqueueClearRequest) (pluginapi.ParentEnqueueClearResponse, error) {
	s.lastAction = "clear"
	s.lastClearReq = req
	return pluginapi.ParentEnqueueClearResponse{OK: true, ParentSessionID: req.ParentSessionID, Cleared: 1}, s.err
}

func (s *stubParentQueueOps) List(_ context.Context, req pluginapi.ParentEnqueueListRequest) (pluginapi.ParentEnqueueListResponse, error) {
	s.lastAction = "list"
	s.lastListReq = req
	return pluginapi.ParentEnqueueListResponse{ParentSessionID: req.ParentSessionID, QueueLen: 2}, s.err
}

func TestParentQueueGatewayProtocolDispatchAndNilGuard(t *testing.T) {
	caller := capgate.CallerIdentity{
		PluginID:     "plume.side-chat",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapParentEnqueue}},
	}

	// 1. 未注入 ParentQueueOps 时所有动作均返回 CodeUnsupported（零回退实现）。
	nilRouter := capimpl.New(capimpl.Config{})
	RegisterAll(nilRouter, Deps{})
	for _, action := range []string{"", "enqueue", "send", "steer", "clear", "list"} {
		_, err := invokeSess(t, nilRouter, caller, pluginapi.CapParentEnqueue, action, "parent-1", map[string]any{"text": "hi"})
		assertSessErrCode(t, err, pluginapi.CodeUnsupported)
	}

	// 2. 注入 ParentQueueOps 后全部 5 个动作完整透传调用方与默认会话 ID。
	stub := &stubParentQueueOps{}
	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{ParentQueueOps: stub})

	raw, err := invokeSess(t, router, caller, pluginapi.CapParentEnqueue, "", "parent-fallback", map[string]any{"text": "follow up", "childId": "c1"})
	if err != nil {
		t.Fatalf("default enqueue failed: %v", err)
	}
	var enqResp pluginapi.ParentEnqueueResponse
	if err := json.Unmarshal(raw, &enqResp); err != nil || !enqResp.OK || enqResp.QueueItemID != "pq-1" {
		t.Fatalf("unexpected enqueue resp: %s err=%v", raw, err)
	}
	if stub.lastAction != "enqueue" || stub.lastFromPlugin != "plume.side-chat" || stub.lastEnqueueReq.ParentSessionID != "parent-fallback" {
		t.Fatalf("unexpected enqueue forwarding: action=%q from=%q req=%+v", stub.lastAction, stub.lastFromPlugin, stub.lastEnqueueReq)
	}

	for _, tc := range []struct {
		action string
		want   string
	}{
		{"send", "send"},
		{"steer", "steer"},
		{"clear", "clear"},
		{"list", "list"},
	} {
		if _, err := invokeSess(t, router, caller, pluginapi.CapParentEnqueue, tc.action, "parent-fb", map[string]any{"text": "msg"}); err != nil {
			t.Fatalf("action %s failed: %v", tc.action, err)
		}
		if stub.lastAction != tc.want {
			t.Fatalf("action %s dispatched to %q, want %q", tc.action, stub.lastAction, tc.want)
		}
	}

	// 3. 未知动作返回 CodeInvalidArgument。
	_, err = invokeSess(t, router, caller, pluginapi.CapParentEnqueue, "unknown_action", "parent-fb", map[string]any{})
	assertSessErrCode(t, err, pluginapi.CodeInvalidArgument)
}

func TestMapWorktreeCollabErrCodes(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		err  error
		want pluginapi.Code
	}{
		{fmt.Errorf("wrap: %w", wt.ErrWorktreeMissing), pluginapi.CodeNotFound},
		{wt.ErrBaseMissing, pluginapi.CodeNotFound},
		{wt.ErrSessionRunning, pluginapi.CodeBusy},
		{wt.ErrMainRepoBusy, pluginapi.CodeBusy},
		{wt.ErrGitTooOldForMergeTree, pluginapi.CodeUnsupported},
	}
	for _, tc := range cases {
		mapped := mapWorktreeCollabErr(ctx, tc.err)
		var perr *pluginapi.Error
		if !errors.As(mapped, &perr) || perr.Code != tc.want {
			t.Fatalf("mapWorktreeCollabErr(%v) = %v, want code %s", tc.err, mapped, tc.want)
		}
	}
}
