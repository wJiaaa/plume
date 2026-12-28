// worktree_collab_subsessions_test.go 验证 sessions.subsession 纯协议网关的全部 10 个子会话动作 + 2 个 Offer 动作转发、
// 调用方插件身份注入、跨归属任务注册拒绝、旧别名移除以及未配置时统一返回 CodeUnsupported。
package capext

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capext/subsessions"
	"plume/internal/plugin/runtime/capimpl"
)

type stubCollabSubsessionOps struct {
	lastAction       string
	lastCaller       string
	lastSteward      string
	lastScope        subsessions.SubsessionScopeFlags
	lastLaunchReq    pluginapi.SubsessionLaunchRequest
	lastStartReq     pluginapi.SubsessionStartRequest
	lastWaitReq      pluginapi.SubsessionWaitRequest
	lastReportReq    pluginapi.SubsessionReportRequest
	lastRegTaskReq   pluginapi.SubsessionRegisterTaskRequest
	lastUpdTaskReq   pluginapi.SubsessionUpdateTaskRequest
	lastGetTaskReq   pluginapi.SubsessionGetTaskRequest
	lastListTasksReq pluginapi.SubsessionListTasksRequest
	lastCancelReq    pluginapi.SubsessionCancelTaskRequest
	lastListToolsReq pluginapi.SubsessionListToolsRequest
	lastOfferPending subsessions.SubsessionOfferPendingRequest
	lastOfferResolve subsessions.SubsessionOfferResolvedRequest
	launchResp       pluginapi.SubsessionLaunchResponse
	err              error
}

var (
	_ subsessions.CollabSubsessionOps = (*stubCollabSubsessionOps)(nil)
	_ subsessions.OfferOps            = (*stubCollabSubsessionOps)(nil)
)

func (s *stubCollabSubsessionOps) recordCtx(ctx context.Context, action string) {
	s.lastAction = action
	s.lastCaller = subsessions.CollabCallerPluginFromContext(ctx)
	s.lastSteward = SessionStewardFromContext(ctx)
	s.lastScope = subsessions.ScopeFlagsFromContext(ctx)
}

func (s *stubCollabSubsessionOps) Launch(ctx context.Context, req pluginapi.SubsessionLaunchRequest) (pluginapi.SubsessionLaunchResponse, error) {
	s.recordCtx(ctx, "launch")
	s.lastLaunchReq = req
	if s.launchResp.SessionID != "" || s.err != nil {
		return s.launchResp, s.err
	}
	return pluginapi.SubsessionLaunchResponse{OK: true, SessionID: "child-1"}, nil
}

func (s *stubCollabSubsessionOps) Start(ctx context.Context, req pluginapi.SubsessionStartRequest) (pluginapi.SubsessionStartResponse, error) {
	s.recordCtx(ctx, "start")
	s.lastStartReq = req
	return pluginapi.SubsessionStartResponse{OK: true, SessionID: req.SessionID, TurnID: "turn-1"}, s.err
}

func (s *stubCollabSubsessionOps) Wait(ctx context.Context, req pluginapi.SubsessionWaitRequest) (pluginapi.SubsessionWaitResponse, error) {
	s.recordCtx(ctx, "wait")
	s.lastWaitReq = req
	return pluginapi.SubsessionWaitResponse{SessionID: req.SessionID, State: pluginapi.CollabTaskStateDone}, s.err
}

func (s *stubCollabSubsessionOps) Report(ctx context.Context, req pluginapi.SubsessionReportRequest) (pluginapi.SubsessionReportResponse, error) {
	s.recordCtx(ctx, "report")
	s.lastReportReq = req
	return pluginapi.SubsessionReportResponse{SessionID: req.SessionID, State: pluginapi.CollabTaskStateDone}, s.err
}

func (s *stubCollabSubsessionOps) RegisterTask(ctx context.Context, req pluginapi.SubsessionRegisterTaskRequest) (pluginapi.SubsessionRegisterTaskResponse, error) {
	s.recordCtx(ctx, "register_task")
	s.lastRegTaskReq = req
	return pluginapi.SubsessionRegisterTaskResponse{Task: req.Task, Version: 1}, s.err
}

func (s *stubCollabSubsessionOps) UpdateTask(ctx context.Context, req pluginapi.SubsessionUpdateTaskRequest) (pluginapi.SubsessionUpdateTaskResponse, error) {
	s.recordCtx(ctx, "update_task")
	s.lastUpdTaskReq = req
	return pluginapi.SubsessionUpdateTaskResponse{Task: pluginapi.CollabTaskSnapshot{ID: req.TaskID}, Version: 2}, s.err
}

func (s *stubCollabSubsessionOps) GetTask(ctx context.Context, req pluginapi.SubsessionGetTaskRequest) (pluginapi.SubsessionGetTaskResponse, error) {
	s.recordCtx(ctx, "get_task")
	s.lastGetTaskReq = req
	return pluginapi.SubsessionGetTaskResponse{Found: true, Task: &pluginapi.CollabTaskSnapshot{ID: req.TaskID}}, s.err
}

func (s *stubCollabSubsessionOps) ListTasks(ctx context.Context, req pluginapi.SubsessionListTasksRequest) (pluginapi.SubsessionListTasksResponse, error) {
	s.recordCtx(ctx, "list_tasks")
	s.lastListTasksReq = req
	return pluginapi.SubsessionListTasksResponse{ParentSessionID: req.ParentSessionID, Version: 1}, s.err
}

func (s *stubCollabSubsessionOps) CancelTask(ctx context.Context, req pluginapi.SubsessionCancelTaskRequest) (pluginapi.SubsessionCancelTaskResponse, error) {
	s.recordCtx(ctx, "cancel_task")
	s.lastCancelReq = req
	return pluginapi.SubsessionCancelTaskResponse{OK: true, Cancelled: 1, Version: 3}, s.err
}

func (s *stubCollabSubsessionOps) ListTools(ctx context.Context, req pluginapi.SubsessionListToolsRequest) (pluginapi.SubsessionListToolsResponse, error) {
	s.recordCtx(ctx, "list_tools")
	s.lastListToolsReq = req
	return pluginapi.SubsessionListToolsResponse{}, s.err
}

func (s *stubCollabSubsessionOps) OfferPending(ctx context.Context, req subsessions.SubsessionOfferPendingRequest) (subsessions.SubsessionOfferPendingResponse, error) {
	s.recordCtx(ctx, "offer_pending")
	s.lastOfferPending = req
	return subsessions.SubsessionOfferPendingResponse{OK: true, OfferID: req.OfferID}, s.err
}

func (s *stubCollabSubsessionOps) OfferResolved(ctx context.Context, req subsessions.SubsessionOfferResolvedRequest) (subsessions.SubsessionOfferResolvedResponse, error) {
	s.recordCtx(ctx, "offer_resolved")
	s.lastOfferResolve = req
	return subsessions.SubsessionOfferResolvedResponse{OK: true, OfferID: req.OfferID}, s.err
}

type subsessionOpsWithoutOffer struct {
	subsessions.CollabSubsessionOps
}

func TestSubsessionGatewayCallerInjectionAndOwnerEnforcement(t *testing.T) {
	stub := &stubCollabSubsessionOps{}
	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{CollabSubsessionOps: stub})
	caller := capgate.CallerIdentity{
		PluginID:     "plume.spawn-session",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsSubsession}},
	}

	// 1. 非 scoped 派生同样无条件注入调用方插件身份并归一化启动策略。
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionLaunch, "parent-1", map[string]any{
		"title":          "child",
		"permissionMode": " ASK ",
		"approvalScope":  "team-a",
		"peerInbound":    "HOLD",
	}); err != nil {
		t.Fatalf("launch failed: %v", err)
	}
	if stub.lastCaller != "plume.spawn-session" || stub.lastLaunchReq.PermissionMode != "ask" ||
		stub.lastLaunchReq.ApprovalScope != "plume.spawn-session/team-a" || stub.lastLaunchReq.PeerInbound != "hold" {
		t.Fatalf("unexpected launch forwarding: caller=%q req=%+v", stub.lastCaller, stub.lastLaunchReq)
	}

	// 2. 启动策略非法（自报 accept）在网关边界即拒绝。
	_, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionLaunch, "", map[string]any{
		"peerInbound": "accept",
	})
	assertSessErrCode(t, err, pluginapi.CodePermissionDenied)

	// 3. RegisterTask 拒绝伪造异主 Owner，缺省 Owner 自动补为调用方。
	_, err = invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionRegisterTask, "parent-1", map[string]any{
		"task": map[string]any{"id": "t-forged", "owner": "plume.other"},
	})
	assertSessErrCode(t, err, pluginapi.CodePermissionDenied)

	rawReg, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionRegisterTask, "parent-1", map[string]any{
		"task": map[string]any{"id": "t-own"},
	})
	if err != nil {
		t.Fatalf("own RegisterTask failed: %v", err)
	}
	var regResp pluginapi.SubsessionRegisterTaskResponse
	if err := json.Unmarshal(rawReg, &regResp); err != nil || regResp.Task.Owner != "plume.spawn-session" || stub.lastCaller != "plume.spawn-session" {
		t.Fatalf("RegisterTask must bind caller owner: resp=%+v caller=%q", regResp, stub.lastCaller)
	}

	// 4. Start/Wait/Report/UpdateTask/GetTask/ListTasks/CancelTask/ListTools/OfferPending/OfferResolved 全部直通转发。
	for _, tc := range []struct {
		action  string
		payload map[string]any
		want    string
	}{
		{pluginapi.SubsessionActionStart, map[string]any{"prompt": "hi", "permissionMode": "AUTO"}, "start"},
		{pluginapi.SubsessionActionWait, map[string]any{"timeoutMs": 1000}, "wait"},
		{pluginapi.SubsessionActionReport, map[string]any{}, "report"},
		{pluginapi.SubsessionActionUpdateTask, map[string]any{"taskId": "t-own"}, "update_task"},
		{pluginapi.SubsessionActionGetTask, map[string]any{"taskId": "t-own"}, "get_task"},
		{pluginapi.SubsessionActionListTasks, map[string]any{}, "list_tasks"},
		{pluginapi.SubsessionActionCancelTask, map[string]any{"cancelAll": true}, "cancel_task"},
		{pluginapi.SubsessionActionListTools, map[string]any{}, "list_tools"},
		{subsessions.SubsessionActionOfferPending, map[string]any{"offerId": "off-1"}, "offer_pending"},
		{subsessions.SubsessionActionOfferResolved, map[string]any{"offerId": "off-1"}, "offer_resolved"},
	} {
		if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, tc.action, "sess-fb", tc.payload); err != nil {
			t.Fatalf("action %s failed: %v", tc.action, err)
		}
		if stub.lastAction != tc.want {
			t.Fatalf("action %s dispatched to %q, want %q", tc.action, stub.lastAction, tc.want)
		}
	}
	if stub.lastOfferPending.Owner != "plume.spawn-session" || stub.lastOfferPending.SessionID != "sess-fb" {
		t.Fatalf("offer_pending must default owner & sessionId: %+v", stub.lastOfferPending)
	}

	// 5. 旧断链 "spawn" 别名已彻底移除，返回 CodeInvalidArgument。
	_, err = invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, "spawn", "sess-fb", map[string]any{})
	assertSessErrCode(t, err, pluginapi.CodeInvalidArgument)
}

func TestSubsessionGatewayUnconfiguredReturnsUnsupported(t *testing.T) {
	caller := capgate.CallerIdentity{
		PluginID:     "plume.subagents",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsSubsession}},
	}
	nilRouter := capimpl.New(capimpl.Config{})
	RegisterAll(nilRouter, Deps{})
	for _, action := range []string{
		pluginapi.SubsessionActionLaunch,
		pluginapi.SubsessionActionStart,
		pluginapi.SubsessionActionWait,
		pluginapi.SubsessionActionReport,
		pluginapi.SubsessionActionRegisterTask,
		pluginapi.SubsessionActionUpdateTask,
		pluginapi.SubsessionActionGetTask,
		pluginapi.SubsessionActionListTasks,
		pluginapi.SubsessionActionCancelTask,
		pluginapi.SubsessionActionListTools,
		subsessions.SubsessionActionOfferPending,
		subsessions.SubsessionActionOfferResolved,
	} {
		_, err := invokeSess(t, nilRouter, caller, pluginapi.CapSessionsSubsession, action, "s1", map[string]any{})
		assertSessErrCode(t, err, pluginapi.CodeUnsupported)
	}

	// 仅实现 CollabSubsessionOps 未实现 OfferOps 时，Offer 动作返回 CodeUnsupported（零空实现兜底）。
	noOfferRouter := capimpl.New(capimpl.Config{})
	RegisterAll(noOfferRouter, Deps{CollabSubsessionOps: subsessionOpsWithoutOffer{CollabSubsessionOps: &stubCollabSubsessionOps{}}})
	for _, action := range []string{subsessions.SubsessionActionOfferPending, subsessions.SubsessionActionOfferResolved} {
		_, err := invokeSess(t, noOfferRouter, caller, pluginapi.CapSessionsSubsession, action, "s1", map[string]any{"offerId": "off-1"})
		assertSessErrCode(t, err, pluginapi.CodeUnsupported)
	}
}
