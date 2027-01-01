// portability_collab_stubs_test.go 提供 V2_15Range 外部契约集成测试所需的宿主能力桩实现。
package pluginruntime

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/plugin/runtime/capext"
	"plume/internal/plugin/runtime/capext/media"
	"plume/internal/plugin/runtime/capext/subsessions"
)

type stubPortabilitySessionOps struct {
	mu              sync.Mutex
	approvalSummary any
	projects        any
	models          any
}

func (s *stubPortabilitySessionOps) ListJobs(context.Context, string) (any, error) { return nil, nil }
func (s *stubPortabilitySessionOps) StopJob(context.Context, string, string) error { return nil }
func (s *stubPortabilitySessionOps) JobOutput(context.Context, string, string) (string, error) {
	return "", nil
}
func (s *stubPortabilitySessionOps) ScratchDir(context.Context, string) (string, error) {
	return "", nil
}
func (s *stubPortabilitySessionOps) ListWakeups(context.Context, string) (any, error) {
	return nil, nil
}
func (s *stubPortabilitySessionOps) ScheduleWakeup(context.Context, capext.WakeupScheduleRequest) (capext.WakeupInfo, error) {
	return capext.WakeupInfo{}, nil
}
func (s *stubPortabilitySessionOps) CancelWakeup(context.Context, string, string) error { return nil }
func (s *stubPortabilitySessionOps) CompactSession(context.Context, string, string) (any, error) {
	return nil, nil
}
func (s *stubPortabilitySessionOps) LaunchSession(context.Context, json.RawMessage) (any, error) {
	return nil, nil
}
func (s *stubPortabilitySessionOps) StartSession(context.Context, string, string) (any, error) {
	return nil, nil
}
func (s *stubPortabilitySessionOps) WaitSession(context.Context, string, time.Duration) (any, error) {
	return nil, nil
}
func (s *stubPortabilitySessionOps) ReportSession(context.Context, string) (any, error) {
	return nil, nil
}
func (s *stubPortabilitySessionOps) SteerSession(context.Context, string, string) error { return nil }
func (s *stubPortabilitySessionOps) SendSession(context.Context, string, string) (string, error) {
	return "turn-send-1", nil
}
func (s *stubPortabilitySessionOps) DraftSession(context.Context, string, string) error { return nil }
func (s *stubPortabilitySessionOps) StopSession(context.Context, string) error          { return nil }
func (s *stubPortabilitySessionOps) ListModels(context.Context) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.models, nil
}
func (s *stubPortabilitySessionOps) ListProjects(context.Context) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.projects, nil
}
func (s *stubPortabilitySessionOps) ActiveSession(context.Context) (pluginapi.ActiveSessionContext, error) {
	return pluginapi.ActiveSessionContext{SessionID: "active-1"}, nil
}
func (s *stubPortabilitySessionOps) PendingApproval(context.Context, string) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.approvalSummary, nil
}

type stubPortabilitySubsessionOps struct {
	mu        sync.Mutex
	origins   []pluginapi.CollabTaskOrigin
	seenCalls []string
}

var _ subsessions.CollabSubsessionOps = (*stubPortabilitySubsessionOps)(nil)

func (s *stubPortabilitySubsessionOps) record(name string) {
	s.mu.Lock()
	s.seenCalls = append(s.seenCalls, name)
	s.mu.Unlock()
}

func (s *stubPortabilitySubsessionOps) Launch(_ context.Context, req pluginapi.SubsessionLaunchRequest) (pluginapi.SubsessionLaunchResponse, error) {
	s.record("launch")
	return pluginapi.SubsessionLaunchResponse{OK: true, SessionID: "child-ext-1", ParentSessionID: req.ParentSessionID}, nil
}

func (s *stubPortabilitySubsessionOps) Start(_ context.Context, req pluginapi.SubsessionStartRequest) (pluginapi.SubsessionStartResponse, error) {
	s.record("start")
	return pluginapi.SubsessionStartResponse{OK: true, SessionID: req.SessionID, TurnID: "turn-sub-1"}, nil
}

func (s *stubPortabilitySubsessionOps) Wait(_ context.Context, req pluginapi.SubsessionWaitRequest) (pluginapi.SubsessionWaitResponse, error) {
	s.record("wait")
	return pluginapi.SubsessionWaitResponse{SessionID: req.SessionID, State: pluginapi.CollabTaskStateDone}, nil
}

func (s *stubPortabilitySubsessionOps) Report(_ context.Context, req pluginapi.SubsessionReportRequest) (pluginapi.SubsessionReportResponse, error) {
	s.record("report")
	return pluginapi.SubsessionReportResponse{SessionID: req.SessionID, State: pluginapi.CollabTaskStateDone, Summary: "done"}, nil
}

func (s *stubPortabilitySubsessionOps) RegisterTask(_ context.Context, req pluginapi.SubsessionRegisterTaskRequest) (pluginapi.SubsessionRegisterTaskResponse, error) {
	s.record("register_task")
	s.mu.Lock()
	s.origins = append(s.origins, req.Task.Origin)
	s.mu.Unlock()
	return pluginapi.SubsessionRegisterTaskResponse{Task: req.Task, Version: 1}, nil
}

func (s *stubPortabilitySubsessionOps) UpdateTask(_ context.Context, req pluginapi.SubsessionUpdateTaskRequest) (pluginapi.SubsessionUpdateTaskResponse, error) {
	s.record("update_task")
	return pluginapi.SubsessionUpdateTaskResponse{Task: pluginapi.CollabTaskSnapshot{ID: req.TaskID, Origin: pluginapi.CollabTaskOriginPlugin}, Version: 2}, nil
}

func (s *stubPortabilitySubsessionOps) GetTask(_ context.Context, req pluginapi.SubsessionGetTaskRequest) (pluginapi.SubsessionGetTaskResponse, error) {
	s.record("get_task")
	return pluginapi.SubsessionGetTaskResponse{Found: true, Task: &pluginapi.CollabTaskSnapshot{ID: req.TaskID, Origin: pluginapi.CollabTaskOriginPlugin}}, nil
}

func (s *stubPortabilitySubsessionOps) ListTasks(_ context.Context, req pluginapi.SubsessionListTasksRequest) (pluginapi.SubsessionListTasksResponse, error) {
	s.record("list_tasks")
	return pluginapi.SubsessionListTasksResponse{ParentSessionID: req.ParentSessionID, Tasks: []pluginapi.CollabTaskSnapshot{{ID: "t1", Origin: pluginapi.CollabTaskOriginLocal}}, Version: 2}, nil
}

func (s *stubPortabilitySubsessionOps) CancelTask(_ context.Context, req pluginapi.SubsessionCancelTaskRequest) (pluginapi.SubsessionCancelTaskResponse, error) {
	s.record("cancel_task")
	return pluginapi.SubsessionCancelTaskResponse{OK: true, Cancelled: 1, CancelledIDs: []string{req.TaskID}, Version: 3}, nil
}

func (s *stubPortabilitySubsessionOps) ListTools(_ context.Context, _ pluginapi.SubsessionListToolsRequest) (pluginapi.SubsessionListToolsResponse, error) {
	s.record("list_tools")
	return pluginapi.SubsessionListToolsResponse{Tools: []pluginapi.SubsessionToolInfo{{Name: "read", ReadOnly: true}}}, nil
}

type stubPortabilityPeerOps struct {
	mu      sync.Mutex
	actions []string
}

var _ capext.PeerSessionOps = (*stubPortabilityPeerOps)(nil)

func (p *stubPortabilityPeerOps) mark(a string) {
	p.mu.Lock()
	p.actions = append(p.actions, a)
	p.mu.Unlock()
}

func (p *stubPortabilityPeerOps) List(_ context.Context, _ string, _ pluginapi.PeerListRequest) (pluginapi.PeerListResponse, error) {
	p.mark("list")
	return pluginapi.PeerListResponse{
		Items: []pluginapi.PeerSessionInfo{{ID: "standalone-1", Address: "orch", Title: "Orchestrator", Status: "idle"}},
		Total: 1,
	}, nil
}
func (p *stubPortabilityPeerOps) Read(_ context.Context, _ string, req pluginapi.PeerReadRequest) (pluginapi.PeerReadResponse, error) {
	p.mark("read")
	return pluginapi.PeerReadResponse{SessionID: req.To, Start: "tail"}, nil
}
func (p *stubPortabilityPeerOps) Send(_ context.Context, _, _ string, req pluginapi.PeerSendRequest) (pluginapi.PeerSendResponse, error) {
	p.mark("send")
	return pluginapi.PeerSendResponse{LetterID: "lt-1", ToSession: req.To, Fate: pluginapi.PeerFateQueued}, nil
}
func (p *stubPortabilityPeerOps) Receipts(_ context.Context, _ string, _ pluginapi.PeerReceiptsRequest) (pluginapi.PeerReceiptsResponse, error) {
	p.mark("receipts")
	return pluginapi.PeerReceiptsResponse{Receipts: []pluginapi.PeerReceipt{{LetterID: "lt-1", Fate: pluginapi.PeerFateRead}}}, nil
}
func (p *stubPortabilityPeerOps) Stats(_ context.Context) (pluginapi.PeerStatsResponse, error) {
	p.mark("stats")
	return pluginapi.PeerStatsResponse{Total: 1, Delivered: 1}, nil
}
func (p *stubPortabilityPeerOps) Search(_ context.Context, _ string, req pluginapi.PeerSearchRequest) (pluginapi.PeerSearchResponse, error) {
	p.mark("search")
	return pluginapi.PeerSearchResponse{Query: req.Query, ScannedSessions: 1}, nil
}
func (p *stubPortabilityPeerOps) Stop(_ context.Context, _ string, req pluginapi.PeerStopRequest) (pluginapi.PeerStopResponse, error) {
	p.mark("stop")
	return pluginapi.PeerStopResponse{OK: true, SessionID: req.To, Stopped: true, TurnID: "turn-peer-1"}, nil
}
func (p *stubPortabilityPeerOps) Detach(_ context.Context, _ string, req pluginapi.PeerDetachRequest) (pluginapi.PeerDetachResponse, error) {
	p.mark("detach")
	return pluginapi.PeerDetachResponse{OK: true, SessionID: req.To, ForkedFromPreserved: true}, nil
}

type stubPortabilityStewardOps struct {
	mu             sync.Mutex
	postCount      int
	lastPostNotice string
	lastDecision   string
	decisions      []string
}

func (s *stubPortabilityStewardOps) PostMessage(_ context.Context, _, sid, _, sourceNotice string) (any, error) {
	s.mu.Lock()
	s.postCount++
	s.lastPostNotice = sourceNotice
	s.mu.Unlock()
	return map[string]any{"sessionId": sid, "turnId": "turn-real-99"}, nil
}
func (s *stubPortabilityStewardOps) RespondApproval(_ context.Context, _, _, _, decision string) error {
	s.mu.Lock()
	s.lastDecision = decision
	s.decisions = append(s.decisions, decision)
	s.mu.Unlock()
	return nil
}
func (s *stubPortabilityStewardOps) AnswerHuman(context.Context, string, string, string, json.RawMessage) error {
	return nil
}
func (s *stubPortabilityStewardOps) StopSession(context.Context, string, string) error { return nil }

type stubPortabilityModelOps struct {
	blockSlow atomic.Bool
}

func (m *stubPortabilityModelOps) Complete(ctx context.Context, req capext.ModelCompleteRequest) (capext.ModelCompleteResponse, error) {
	if m.blockSlow.Load() {
		select {
		case <-ctx.Done():
			return capext.ModelCompleteResponse{}, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return capext.ModelCompleteResponse{Text: "ok:" + req.Messages[0].Text(), Model: "openai/gpt-5", InputTokens: 5, OutputTokens: 3}, nil
}
func (m *stubPortabilityModelOps) GenerateImage(context.Context, media.ModelImageRequest) (media.ModelImageResponse, error) {
	return media.ModelImageResponse{}, nil
}

type stubPortabilityDefaultModelOps struct{}

func (stubPortabilityDefaultModelOps) GetDefaultModel(context.Context) (string, error) {
	return "openai/gpt-5", nil
}
func (stubPortabilityDefaultModelOps) SetDefaultModel(context.Context, string) error { return nil }
