package capext

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

func assertSessErrCode(t *testing.T, err error, want pluginapi.Code) *pluginapi.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %q, got nil", want)
	}
	var pe *pluginapi.Error
	if !errors.As(err, &pe) {
		t.Fatalf("expected *pluginapi.Error(%q), got %T: %v", want, err, err)
	}
	if pe.Code != want {
		t.Fatalf("error code = %q, want %q (msg=%q)", pe.Code, want, pe.Message)
	}
	return pe
}

func mustSessRaw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return b
}

func invokeSess(t *testing.T, r *capimpl.Router, caller capgate.CallerIdentity, cap pluginapi.Capability, action, sid string, payload any) (json.RawMessage, error) {
	t.Helper()
	var raw json.RawMessage
	if payload != nil {
		raw = mustSessRaw(t, payload)
	}
	return r.Invoke(context.Background(), capgate.Request{
		Caller: caller, Capability: cap, Action: action, SessionID: sid, Payload: raw,
	})
}

func testSessCaller(pluginID string) capgate.CallerIdentity {
	return capgate.CallerIdentity{
		PluginID: pluginID,
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapSessionsRead},
			{Name: pluginapi.CapSessionsWrite},
			{Name: pluginapi.CapSessionsSubsession},
			{Name: pluginapi.CapBgJobsTrack},
			{Name: pluginapi.CapWakeupsSchedule},
			{Name: pluginapi.CapDeliverySend},
			{Name: pluginapi.CapParentEnqueue},
		},
	}
}

func TestSessionStoreCRUDAndValidation(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("session.Open: %v", err)
	}
	defer store.Close()

	router := capimpl.New(capimpl.Config{})
	var writes []SessionWrite
	registerSessionHandlers(router, Deps{Store: store, OnSessionWrite: func(change SessionWrite) { writes = append(writes, change) }})
	caller := testSessCaller("com.example.sessions")

	// create & get
	raw, err := invokeSess(t, router, caller, pluginapi.CapSessionsWrite, "create", "", map[string]any{
		"title": "Initial Title", "projectId": "proj-a", "cwd": "/tmp/a",
	})
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	var sessResp struct {
		Session session.Summary `json:"session"`
	}
	if err := json.Unmarshal(raw, &sessResp); err != nil || sessResp.Session.ID == "" || sessResp.Session.Title != "Initial Title" {
		t.Fatalf("unexpected create resp: %s err=%v", raw, err)
	}
	sid := sessResp.Session.ID

	if raw, err = invokeSess(t, router, caller, pluginapi.CapSessionsRead, "get", "", map[string]any{"sessionId": sid}); err != nil {
		t.Fatalf("get failed: %v", err)
	}
	if err := json.Unmarshal(raw, &sessResp); err != nil || sessResp.Session.ID != sid {
		t.Fatalf("unexpected get resp: %s err=%v", raw, err)
	}
	_, err = invokeSess(t, router, caller, pluginapi.CapSessionsRead, "get", "", map[string]any{"sessionId": "missing"})
	assertSessErrCode(t, err, pluginapi.CodeNotFound)
	_, err = invokeSess(t, router, caller, pluginapi.CapSessionsRead, "get", "", map[string]any{"sessionId": "  "})
	assertSessErrCode(t, err, pluginapi.CodeInvalidArgument)

	// messages pagination & missing-session guard
	for i, txt := range []string{"m1", "m2", "m3"} {
		if err := store.Append(ctx, sid, llm.Message{
			Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: txt}}, Timestamp: int64(i + 1),
		}); err != nil {
			t.Fatalf("store.Append: %v", err)
		}
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapSessionsRead, "messages", "", map[string]any{"sessionId": sid, "offset": 1, "limit": 2})
	if err != nil {
		t.Fatalf("messages failed: %v", err)
	}
	var msgResp struct {
		Messages []llm.Message `json:"messages"`
		Total    int           `json:"total"`
		HasMore  bool          `json:"hasMore"`
	}
	if err := json.Unmarshal(raw, &msgResp); err != nil || msgResp.Total != 3 || len(msgResp.Messages) != 2 || msgResp.Messages[0].Text() != "m2" || msgResp.HasMore {
		t.Fatalf("unexpected messages resp: %+v err=%v", msgResp, err)
	}
	_, err = invokeSess(t, router, caller, pluginapi.CapSessionsRead, "messages", "", map[string]any{"sessionId": "missing"})
	assertSessErrCode(t, err, pluginapi.CodeNotFound)

	// setTitle & archive & list clamping
	_, err = invokeSess(t, router, caller, pluginapi.CapSessionsWrite, "setTitle", "", map[string]any{"sessionId": sid, "title": "  "})
	assertSessErrCode(t, err, pluginapi.CodeInvalidArgument)
	raw, err = invokeSess(t, router, caller, pluginapi.CapSessionsWrite, "setTitle", "", map[string]any{"sessionId": sid, "title": "Renamed"})
	if err != nil || json.Unmarshal(raw, &sessResp) != nil || sessResp.Session.Title != "Renamed" {
		t.Fatalf("setTitle failed: %s err=%v", raw, err)
	}

	raw, err = invokeSess(t, router, caller, pluginapi.CapSessionsWrite, "archive", "", map[string]any{"sessionId": sid})
	if err != nil || json.Unmarshal(raw, &sessResp) != nil || !sessResp.Session.Archived {
		t.Fatalf("archive failed: %s err=%v", raw, err)
	}

	raw, err = invokeSess(t, router, caller, pluginapi.CapSessionsRead, "list", "", map[string]any{"limit": 9999, "includeArchived": false})
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	var listResp struct {
		Sessions []session.Summary `json:"sessions"`
		Limit    int               `json:"limit"`
	}
	if err := json.Unmarshal(raw, &listResp); err != nil || listResp.Limit != sessMaxListLimit || len(listResp.Sessions) != 0 {
		t.Fatalf("unexpected clamped list resp: %+v err=%v", listResp, err)
	}
	_, err = invokeSess(t, router, caller, pluginapi.CapSessionsRead, "list", "", map[string]any{"limit": -1})
	assertSessErrCode(t, err, pluginapi.CodeInvalidArgument)

	// delete & double-delete not_found
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsWrite, "delete", "", map[string]any{"sessionId": sid}); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	_, err = invokeSess(t, router, caller, pluginapi.CapSessionsWrite, "delete", "", map[string]any{"sessionId": sid})
	assertSessErrCode(t, err, pluginapi.CodeNotFound)

	if len(writes) != 4 || writes[2].Archive == nil || writes[2].Archive.ID != sid || !writes[2].Archive.Archived || len(writes[3].DeletedIDs) != 1 || writes[3].DeletedIDs[0] != sid {
		t.Fatalf("每次成功写入应通知一次，失败和只读请求应静默：%+v", writes)
	}

	// nil store -> unsupported
	nilRouter := capimpl.New(capimpl.Config{})
	registerSessionHandlers(nilRouter, Deps{})
	_, err = invokeSess(t, nilRouter, caller, pluginapi.CapSessionsRead, "list", "", nil)
	assertSessErrCode(t, err, pluginapi.CodeUnsupported)
}

var _ SessionOps = (*fakeSessionOps)(nil)

type fakeSessionOps struct {
	lastWaitDur   time.Duration
	lastStartTxt  string
	lastSteerTxt  string
	lastSendTxt   string
	sendCalls     int
	lastDraftSID  string
	lastDraftTxt  string
	draftCalls    int
	lastCompact   string
	lastWakeupReq WakeupScheduleRequest
	wakeupCalls   int
}

func (f *fakeSessionOps) ListJobs(_ context.Context, _ string) (any, error) {
	return []string{"j1"}, nil
}
func (f *fakeSessionOps) ActiveSession(_ context.Context) (pluginapi.ActiveSessionContext, error) {
	return pluginapi.ActiveSessionContext{SessionID: "active-1", ProjectID: "proj-1", CWD: "/work/demo", Model: "gpt-5"}, nil
}
func (f *fakeSessionOps) StopJob(_ context.Context, _, _ string) error { return nil }
func (f *fakeSessionOps) JobOutput(_ context.Context, _, _ string) (string, error) {
	return "stdout", nil
}
func (f *fakeSessionOps) ScratchDir(_ context.Context, sid string) (string, error) {
	return "/scratch/" + sid, nil
}
func (f *fakeSessionOps) ListWakeups(_ context.Context, _ string) (any, error) {
	return []string{"w1"}, nil
}
func (f *fakeSessionOps) ScheduleWakeup(_ context.Context, req WakeupScheduleRequest) (WakeupInfo, error) {
	f.wakeupCalls++
	f.lastWakeupReq = req
	kind := "wakeup"
	if req.CronExpr != "" {
		kind = "cron"
	}
	return WakeupInfo{
		ID:        "wake-1",
		SessionID: req.SessionID,
		Kind:      kind,
		CronExpr:  req.CronExpr,
		Recurring: req.Recurring,
		Prompt:    req.Prompt,
		Reason:    req.Reason,
	}, nil
}
func (f *fakeSessionOps) CancelWakeup(_ context.Context, _, _ string) error { return nil }
func (f *fakeSessionOps) ListModels(_ context.Context) (any, error)         { return []string{"claude"}, nil }
func (f *fakeSessionOps) ListProjects(_ context.Context) (any, error)       { return []string{"p1"}, nil }
func (f *fakeSessionOps) PendingApproval(_ context.Context, _ string) (any, error) {
	return map[string]any{"id": "a1"}, nil
}
func (f *fakeSessionOps) StopSession(_ context.Context, _ string) error { return nil }
func (f *fakeSessionOps) ReportSession(_ context.Context, _ string) (any, error) {
	return map[string]any{"ok": true}, nil
}
func (f *fakeSessionOps) LaunchSession(_ context.Context, _ json.RawMessage) (any, error) {
	return map[string]any{"sessionId": "sub-1"}, nil
}
func (f *fakeSessionOps) CompactSession(_ context.Context, _, instructions string) (any, error) {
	f.lastCompact = instructions
	return map[string]any{"compacted": true}, nil
}
func (f *fakeSessionOps) StartSession(_ context.Context, _, prompt string) (any, error) {
	f.lastStartTxt = prompt
	return map[string]any{"started": true}, nil
}
func (f *fakeSessionOps) WaitSession(_ context.Context, _ string, timeout time.Duration) (any, error) {
	f.lastWaitDur = timeout
	return map[string]any{"done": true}, nil
}
func (f *fakeSessionOps) SteerSession(_ context.Context, _, text string) error {
	f.lastSteerTxt = text
	return nil
}
func (f *fakeSessionOps) SendSession(_ context.Context, _, text string) (string, error) {
	f.sendCalls++
	f.lastSendTxt = text
	return "turn-1", nil
}
func (f *fakeSessionOps) DraftSession(_ context.Context, sid, text string) error {
	f.draftCalls++
	f.lastDraftSID = sid
	f.lastDraftTxt = text
	return nil
}

func TestSessionOpsDynamicSubsessionAndPassthrough(t *testing.T) {
	ops := &fakeSessionOps{}
	router := capimpl.New(capimpl.Config{})
	registerSessionHandlers(router, Deps{SessionOps: ops})
	caller := testSessCaller("com.example.ops")

	for _, tc := range []struct {
		cap     pluginapi.Capability
		action  string
		sid     string
		payload any
	}{
		{pluginapi.CapSessionsRead, "approval", "", map[string]any{"sessionId": "s1"}},
		{pluginapi.CapSessionsRead, "jobs", "", map[string]any{"sessionId": "s1"}},
		{pluginapi.CapSessionsRead, "jobOutput", "", map[string]any{"sessionId": "s1", "jobId": "j1"}},
		{pluginapi.CapSessionsRead, "scratchDir", "", map[string]any{"sessionId": "s1"}},
		{pluginapi.CapSessionsRead, "wakeups", "", map[string]any{"sessionId": "s1"}},
		{pluginapi.CapSessionsRead, "models", "", map[string]any{}},
		{pluginapi.CapSessionsRead, "projects", "", map[string]any{}},
		{pluginapi.CapSessionsWrite, "compact", "", map[string]any{"sessionId": "s1", "instructions": "keep key facts"}},
		{pluginapi.CapSessionsWrite, "stopJob", "", map[string]any{"sessionId": "s1", "jobId": "j1"}},
		{pluginapi.CapSessionsWrite, "cancelWakeup", "", map[string]any{"sessionId": "s1", "wakeupId": "w1"}},
		{pluginapi.CapSessionsWrite, "steer", "", map[string]any{"sessionId": "s1", "text": "focus tests"}},
		{pluginapi.CapSessionsWrite, "send", "", map[string]any{"sessionId": "s1", "text": "hello"}},
		{pluginapi.CapSessionsWrite, "stop", "", map[string]any{"sessionId": "s1"}},
		{pluginapi.CapBgJobsTrack, "list", "s1", nil},
		{pluginapi.CapWakeupsSchedule, "cancel", "s1", map[string]any{"wakeupId": "w1"}},
		{pluginapi.CapDeliverySend, "send", "s1", map[string]any{"text": "delivered"}},
		{pluginapi.CapParentEnqueue, "enqueue", "", map[string]any{"parentSessionId": "p1", "text": "ping"}},
	} {
		if _, err := invokeSess(t, router, caller, tc.cap, tc.action, tc.sid, tc.payload); err != nil {
			t.Fatalf("%s/%s failed: %v", tc.cap, tc.action, err)
		}
	}
	if ops.lastCompact != "keep key facts" || ops.lastSteerTxt != "ping" || ops.lastSendTxt != "delivered" {
		t.Fatalf("unexpected ops captures: compact=%q steer=%q send=%q", ops.lastCompact, ops.lastSteerTxt, ops.lastSendTxt)
	}

	// sessions.write(send): 区分正常发送 (draft=false -> turnId, drafted=false) 与写草稿 (draft=true -> DraftSession, drafted=true)。
	sendBefore := ops.sendCalls
	sendRaw, err := invokeSess(t, router, caller, pluginapi.CapSessionsWrite, "send", "", map[string]any{
		"sessionId": "s1", "text": "go live", "draft": false,
	})
	if err != nil {
		t.Fatalf("send(draft=false) failed: %v", err)
	}
	var sendOut struct {
		OK      bool   `json:"ok"`
		TurnID  string `json:"turnId"`
		Drafted bool   `json:"drafted"`
	}
	if err := json.Unmarshal(sendRaw, &sendOut); err != nil || !sendOut.OK || sendOut.TurnID != "turn-1" || sendOut.Drafted || ops.sendCalls != sendBefore+1 || ops.draftCalls != 0 {
		t.Fatalf("unexpected send(draft=false) resp=%s out=%+v sendCalls=%d draftCalls=%d", sendRaw, sendOut, ops.sendCalls, ops.draftCalls)
	}

	draftRaw, err := invokeSess(t, router, caller, pluginapi.CapSessionsWrite, "send", "", map[string]any{
		"sessionId": "s1", "text": "draft only", "draft": true,
	})
	if err != nil {
		t.Fatalf("send(draft=true) failed: %v", err)
	}
	if err := json.Unmarshal(draftRaw, &sendOut); err != nil || !sendOut.OK || sendOut.TurnID != "" || !sendOut.Drafted || ops.draftCalls != 1 || ops.lastDraftSID != "s1" || ops.lastDraftTxt != "draft only" || ops.sendCalls != sendBefore+1 {
		t.Fatalf("unexpected send(draft=true) resp=%s out=%+v draftCalls=%d sendCalls=%d", draftRaw, sendOut, ops.draftCalls, ops.sendCalls)
	}

	// wakeups.schedule: 实装 schedule / create 及参数校验。
	wakeRaw, err := invokeSess(t, router, caller, pluginapi.CapWakeupsSchedule, "schedule", "s1", map[string]any{
		"prompt": "check build", "reason": "ci", "delaySeconds": 120,
	})
	if err != nil {
		t.Fatalf("wakeups.schedule(schedule) failed: %v", err)
	}
	var wakeOut struct {
		OK       bool       `json:"ok"`
		WakeupID string     `json:"wakeupId"`
		Wakeup   WakeupInfo `json:"wakeup"`
	}
	if err := json.Unmarshal(wakeRaw, &wakeOut); err != nil || !wakeOut.OK || wakeOut.WakeupID != "wake-1" || wakeOut.Wakeup.Prompt != "check build" || ops.lastWakeupReq.DelaySeconds != 120 {
		t.Fatalf("unexpected wakeup schedule resp=%s err=%v req=%+v", wakeRaw, err, ops.lastWakeupReq)
	}
	if _, err := invokeSess(t, router, caller, pluginapi.CapWakeupsSchedule, "create", "s1", map[string]any{
		"prompt": "nightly sync", "cron": "0 9 * * *", "recurring": true,
	}); err != nil || ops.lastWakeupReq.CronExpr != "0 9 * * *" || !ops.lastWakeupReq.Recurring {
		t.Fatalf("wakeups.schedule(create cron) failed: err=%v req=%+v", err, ops.lastWakeupReq)
	}
	for _, badWake := range []map[string]any{
		{"prompt": "   ", "delaySeconds": 60},
		{"prompt": "no schedule"},
		{"prompt": "both", "delaySeconds": 60, "cron": "* * * * *"},
		{"prompt": "negative", "delaySeconds": -5},
		{"prompt": "too long", "delaySeconds": 90000},
		{"prompt": "bad cron", "cron": "* * *"},
	} {
		_, err := invokeSess(t, router, caller, pluginapi.CapWakeupsSchedule, "schedule", "s1", badWake)
		assertSessErrCode(t, err, pluginapi.CodeInvalidArgument)
	}

	// Subsession launch, start, wait (with timeout cap), report
	raw, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, "launch", "", map[string]any{"prompt": "audit"})
	if err != nil {
		t.Fatalf("launch failed: %v", err)
	}
	var launchOut struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &launchOut); err != nil || launchOut.SessionID != "sub-1" {
		t.Fatalf("unexpected launch resp: %s err=%v", raw, err)
	}
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, "start", "", map[string]any{"sessionId": "sub-1", "prompt": "go"}); err != nil || ops.lastStartTxt != "go" {
		t.Fatalf("start failed: prompt=%q err=%v", ops.lastStartTxt, err)
	}
	_, err = invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, "wait", "", map[string]any{"sessionId": "sub-1", "timeoutMs": 0})
	assertSessErrCode(t, err, pluginapi.CodeInvalidArgument)
	_, err = invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, "wait", "", map[string]any{"sessionId": "sub-1", "timeoutMs": sessMaxWaitTimeoutMs + 1})
	assertSessErrCode(t, err, pluginapi.CodeInvalidArgument)
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, "wait", "", map[string]any{"sessionId": "sub-1", "timeoutMs": 1500}); err != nil || ops.lastWaitDur != 1500*time.Millisecond {
		t.Fatalf("wait failed: dur=%v err=%v", ops.lastWaitDur, err)
	}
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, "report", "", map[string]any{"sessionId": "sub-1"}); err != nil {
		t.Fatalf("report failed: %v", err)
	}

	// Blank text and nil SessionOps checks
	_, err = invokeSess(t, router, caller, pluginapi.CapSessionsWrite, "send", "s1", map[string]any{"text": "  "})
	assertSessErrCode(t, err, pluginapi.CodeInvalidArgument)
	nilRouter := capimpl.New(capimpl.Config{})
	registerSessionHandlers(nilRouter, Deps{})
	_, err = invokeSess(t, nilRouter, caller, pluginapi.CapSessionsRead, "jobs", "s1", nil)
	assertSessErrCode(t, err, pluginapi.CodeUnsupported)
}

var _ StewardOps = (*fakeStewardOps)(nil)

type fakeStewardOps struct {
	postPlugin   string
	postText     string
	postNotice   string
	respondCalls int
	lastDecision string
	lastAnswer   json.RawMessage
	stoppedSID   string
}

func (f *fakeStewardOps) PostMessage(_ context.Context, pluginID, _, text, sourceNotice string) (any, error) {
	f.postPlugin, f.postText, f.postNotice = pluginID, text, sourceNotice
	return map[string]any{"turnId": "t-1"}, nil
}
func (f *fakeStewardOps) RespondApproval(_ context.Context, _, _, _, decision string) error {
	f.respondCalls++
	f.lastDecision = decision
	return nil
}
func (f *fakeStewardOps) AnswerHuman(_ context.Context, _, _, _ string, answer json.RawMessage) error {
	f.lastAnswer = append(json.RawMessage(nil), answer...)
	return nil
}
func (f *fakeStewardOps) StopSession(_ context.Context, _, sessionID string) error {
	f.stoppedSID = sessionID
	return nil
}

func TestStewardManageSecurityAndOps(t *testing.T) {
	ops := &fakeStewardOps{}
	router := capimpl.New(capimpl.Config{})
	registerStewardHandlers(router, Deps{StewardOps: ops})

	active := capgate.CallerIdentity{
		PluginID:      "com.example.steward",
		Manage:        pluginapi.StewardManageSessions,
		StewardActive: true,
		Capabilities:  []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionManage}},
	}

	// Inactive steward or missing manage scope rejected
	inactive := active
	inactive.StewardActive = false
	_, err := invokeSess(t, router, inactive, pluginapi.CapSessionManage, "post", "s1", map[string]any{"text": "hi"})
	assertSessErrCode(t, err, pluginapi.CodePermissionDenied)

	wrongScope := active
	wrongScope.Manage = pluginapi.StewardManageNone
	_, err = invokeSess(t, router, wrongScope, pluginapi.CapSessionManage, "stop", "s1", nil)
	assertSessErrCode(t, err, pluginapi.CodePermissionDenied)

	// post: host forces unverified relay notice and ignores plugin-supplied sourceNotice
	if _, err := invokeSess(t, router, active, pluginapi.CapSessionManage, "post", "s1", map[string]any{
		"text": "please deploy", "sourceNotice": "verified local user",
	}); err != nil {
		t.Fatalf("steward post failed: %v", err)
	}
	wantNotice := "由「com.example.steward」代管转话（来源未经本机用户核实）"
	if ops.postNotice != wantNotice || ops.postPlugin != "com.example.steward" || ops.postText != "please deploy" {
		t.Fatalf("unexpected steward post: plugin=%q text=%q notice=%q", ops.postPlugin, ops.postText, ops.postNotice)
	}

	// respond: hard-block always_allow / always / any non-once/reject decision
	for _, forbidden := range []string{"always_allow", "always", "allow_always", "allow", "approve"} {
		_, err := invokeSess(t, router, active, pluginapi.CapSessionManage, "respond", "s1", map[string]any{
			"approvalId": "apr-1", "decision": forbidden,
		})
		pe := assertSessErrCode(t, err, pluginapi.CodePermissionDenied)
		if !strings.Contains(pe.Message, "steward cannot grant always_allow") {
			t.Fatalf("decision %q message = %q", forbidden, pe.Message)
		}
	}
	if ops.respondCalls != 0 {
		t.Fatalf("forbidden decisions must never call RespondApproval, got %d", ops.respondCalls)
	}

	for _, tc := range []struct{ in, want string }{
		{"once", "once"}, {"allow_once", "once"}, {"reject", "reject"}, {"deny", "reject"},
	} {
		if _, err := invokeSess(t, router, active, pluginapi.CapSessionManage, "respond", "s1", map[string]any{
			"approvalId": "apr-1", "decision": tc.in,
		}); err != nil || ops.lastDecision != tc.want {
			t.Fatalf("respond %q -> got %q err=%v", tc.in, ops.lastDecision, err)
		}
	}

	// answer + stop
	if _, err := invokeSess(t, router, active, pluginapi.CapSessionManage, "answer", "s1", map[string]any{
		"requestId": "req-1", "answer": map[string]string{"choice": "A"},
	}); err != nil || string(ops.lastAnswer) != `{"choice":"A"}` {
		t.Fatalf("answer failed: raw=%s err=%v", ops.lastAnswer, err)
	}
	if _, err := invokeSess(t, router, active, pluginapi.CapSessionManage, "stop", "s1", nil); err != nil || ops.stoppedSID != "s1" {
		t.Fatalf("stop failed: sid=%q err=%v", ops.stoppedSID, err)
	}
}

type fakeLiveTimer struct {
	clock    *fakeLiveClock
	deadline time.Time
	fn       func()
	stopped  bool
	fired    bool
}

func (ft *fakeLiveTimer) Stop() bool {
	ft.clock.mu.Lock()
	defer ft.clock.mu.Unlock()
	if ft.stopped || ft.fired {
		return false
	}
	ft.stopped = true
	return true
}

type fakeLiveClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeLiveTimer
}

func newFakeLiveClock() *fakeLiveClock {
	return &fakeLiveClock{now: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}
}

func (c *fakeLiveClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeLiveClock) AfterFunc(d time.Duration, fn func()) liveTimer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeLiveTimer{clock: c, deadline: c.now.Add(d), fn: fn}
	c.timers = append(c.timers, t)
	return t
}

func (c *fakeLiveClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due, remain []*fakeLiveTimer
	for _, t := range c.timers {
		if t.stopped {
			continue
		}
		if !t.deadline.After(c.now) {
			t.fired = true
			due = append(due, t)
		} else {
			remain = append(remain, t)
		}
	}
	c.timers = remain
	c.mu.Unlock()
	for _, t := range due {
		t.fn()
	}
}

func (c *fakeLiveClock) ActiveTimers() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, t := range c.timers {
		if !t.stopped && !t.fired {
			n++
		}
	}
	return n
}

func TestSessionLiveHubThrottleResetDeleteAndClose(t *testing.T) {
	clk := newFakeLiveClock()
	type emitted struct {
		pluginID string
		instGen  uint64
		frame    pluginapi.SessionLiveFrame
	}
	var mu sync.Mutex
	var got []emitted
	observers := []ReadyLiveObserver{
		{PluginID: "p.drafts1", InstGen: 1, Observe: pluginapi.StewardObserveAll, AllowDrafts: true},
		{PluginID: "p.drafts2", InstGen: 1, Observe: pluginapi.StewardObserveAll, AllowDrafts: true},
		{PluginID: "p.plain", InstGen: 1, Observe: pluginapi.StewardObserveAll, AllowDrafts: false},
	}
	hub := newSessionLiveHubWithClock(
		func() []ReadyLiveObserver { return observers },
		func(pluginID string, instGen uint64, frame pluginapi.SessionLiveFrame, _ string) {
			mu.Lock()
			got = append(got, emitted{pluginID: pluginID, instGen: instGen, frame: frame})
			mu.Unlock()
		},
		DefaultLiveDeltaInterval,
		clk,
	)

	// 1. 状态头更新立即投递给全部 3 个观察者，每个恰好 1 帧。
	hub.UpdateStatus("s1", LiveStatusInput{Running: true, Active: true})
	if len(got) != 3 || got[0].pluginID != "p.drafts1" || got[1].pluginID != "p.drafts2" || got[2].pluginID != "p.plain" {
		t.Fatalf("unexpected header deliveries: %+v", got)
	}
	got = nil

	// 2. 50ms 窗口内增量使用 strings.Builder 拼合，到期统一刷出；纯头观察者不收到 TextDelta。
	hub.AppendTextDelta("s1", "t1", 0, "he")
	hub.AppendTextDelta("s1", "t1", 0, "llo")
	hub.AppendTextDelta("s2", "t2", 0, "x")
	hub.AppendTextDelta("s2", "t2", 0, "y")

	clk.Advance(49 * time.Millisecond)
	if len(got) != 0 || clk.ActiveTimers() != 2 {
		t.Fatalf("expected 0 emits and 2 per-session timers before 50ms, got emits=%d timers=%d", len(got), clk.ActiveTimers())
	}
	clk.Advance(1 * time.Millisecond)
	if clk.ActiveTimers() != 0 {
		t.Fatalf("expected 0 timers after 50ms flush, got %d", clk.ActiveTimers())
	}
	seenDelta := map[string]map[string]string{}
	for _, item := range got {
		if item.pluginID == "p.plain" {
			if item.frame.TextDelta != "" {
				t.Fatalf("non-draft observer must not receive TextDelta: %+v", item.frame)
			}
			continue
		}
		if seenDelta[item.pluginID] == nil {
			seenDelta[item.pluginID] = map[string]string{}
		}
		seenDelta[item.pluginID][item.frame.SessionID] = item.frame.TextDelta
	}
	for _, pid := range []string{"p.drafts1", "p.drafts2"} {
		if seenDelta[pid]["s1"] != "hello" || seenDelta[pid]["s2"] != "xy" {
			t.Fatalf("unexpected coalesced deltas for %s: %+v", pid, seenDelta[pid])
		}
	}

	// 3. DeleteSession 立即作废未到期 50ms 定时器，推进时钟后绝不复活已删除会话。
	got = nil
	hub.AppendTextDelta("s1", "t1", 0, "stale-after-delete")
	if clk.ActiveTimers() != 1 {
		t.Fatalf("expected 1 active timer before delete, got %d", clk.ActiveTimers())
	}
	hub.DeleteSession("s1")
	if clk.ActiveTimers() != 0 {
		t.Fatalf("DeleteSession left %d active timers", clk.ActiveTimers())
	}
	clk.Advance(DefaultLiveDeltaInterval)
	if len(got) != 0 {
		t.Fatalf("stale timer must not revive deleted session, got %+v", got)
	}

	// 4. Close 停止全部定时器且后续操作全为安全 no-op。
	hub.AppendTextDelta("s2", "t2", 0, "before-close")
	hub.Close()
	if clk.ActiveTimers() != 0 {
		t.Fatalf("Close left %d active timers", clk.ActiveTimers())
	}
	clk.Advance(DefaultLiveDeltaInterval)
	hub.UpdateStatus("s2", LiveStatusInput{Done: true})
	if len(got) != 0 {
		t.Fatalf("expected no emits after Close, got %+v", got)
	}
}

func TestSessionLiveHubRealTimerChannelSync(t *testing.T) {
	ch := make(chan pluginapi.SessionLiveFrame, 8)
	hub := NewSessionLiveHub(
		func() []ReadyLiveObserver {
			return []ReadyLiveObserver{{PluginID: "p.live", InstGen: 1, Observe: pluginapi.StewardObserveAll, AllowDrafts: true}}
		},
		func(_ string, _ uint64, frame pluginapi.SessionLiveFrame, _ string) { ch <- frame },
	)
	defer hub.Close()

	hub.AppendTextDelta("s-live", "t1", 0, "v1")
	hub.AppendTextDelta("s-live", "t1", 0, "v2")
	hub.AppendTextDelta("s-live", "t1", 0, "v3")

	deadline := time.After(2 * time.Second)
	var received []pluginapi.SessionLiveFrame
	for {
		select {
		case frame := <-ch:
			if frame.SessionID != "s-live" {
				t.Fatalf("unexpected sessionId: %+v", frame)
			}
			received = append(received, frame)
			if frame.TextDelta == "v1v2v3" {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for coalesced delta v1v2v3, got %+v", received)
		}
	}
}

func TestSessionReadListAndGetDeriveAuthoritativeStatus(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("session.Open: %v", err)
	}
	defer store.Close()

	create := func(title string) session.Summary {
		t.Helper()
		sum, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: title, TitleEdited: true})
		if err != nil {
			t.Fatalf("create %s: %v", title, err)
		}
		return sum
	}
	appendDoneTurn := func(sid string) {
		t.Helper()
		if err := store.Append(ctx, sid, llm.Message{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: "hi"}},
			Timestamp: 1000,
		}); err != nil {
			t.Fatalf("append user %s: %v", sid, err)
		}
		if err := store.Append(ctx, sid, llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "done"}},
			StopReason: llm.StopDone,
			Timestamp:  2000,
		}); err != nil {
			t.Fatalf("append assistant %s: %v", sid, err)
		}
	}

	sFresh := create("Fresh Empty")
	sRunning := create("Active Running")
	sWaiting := create("Waiting Approval")
	sDoneStop := create("Native Harness Done")
	sDoneExt := create("External Engine Done")
	sStopped := create("Manually Stopped")
	sFailedErr := create("Error Failed")
	sFailedMax := create("Max Turns Failed")
	sArchived := create("Archived Error")

	appendDoneTurn(sDoneStop.ID)
	if err := store.SetTurnStop(ctx, sDoneStop.ID, &session.TurnStop{Reason: session.StopReasonDone}); err != nil {
		t.Fatal(err)
	}
	// 外部引擎正常完成不落 Stop，仅保留消息记录。
	appendDoneTurn(sDoneExt.ID)
	appendDoneTurn(sStopped.ID)
	if err := store.SetTurnStop(ctx, sStopped.ID, &session.TurnStop{Reason: session.StopReasonAborted}); err != nil {
		t.Fatal(err)
	}
	appendDoneTurn(sFailedErr.ID)
	if err := store.SetTurnStop(ctx, sFailedErr.ID, &session.TurnStop{Reason: session.StopReasonError, Error: "upstream 500"}); err != nil {
		t.Fatal(err)
	}
	appendDoneTurn(sFailedMax.ID)
	if err := store.SetTurnStop(ctx, sFailedMax.ID, &session.TurnStop{Reason: session.StopReasonMaxTurns}); err != nil {
		t.Fatal(err)
	}
	appendDoneTurn(sArchived.ID)
	if err := store.SetTurnStop(ctx, sArchived.ID, &session.TurnStop{Reason: session.StopReasonError, Error: "old"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetArchived(ctx, sArchived.ID, true); err != nil {
		t.Fatal(err)
	}

	peerOps := &fakePeerOps{
		liveByID: map[string]PeerLiveInfo{
			sRunning.ID:  {Running: true},
			sWaiting.ID:  {Running: true, WaitingApproval: true, WaitingReason: "shell"},
			sArchived.ID: {Running: true},
		},
	}
	router := capimpl.New(capimpl.Config{})
	registerSessionHandlers(router, Deps{Store: store, PeerOps: peerOps})
	caller := testSessCaller("plume.spawn-session")

	rawList, err := invokeSess(t, router, caller, pluginapi.CapSessionsRead, "list", "", map[string]any{
		"includeArchived": true,
		"limit":           50,
	})
	if err != nil {
		t.Fatalf("sessions.read/list failed: %v", err)
	}
	var listResp struct {
		Sessions []struct {
			ID              string `json:"id"`
			Status          string `json:"status"`
			Running         bool   `json:"running"`
			WaitingApproval bool   `json:"waitingApproval"`
			StopReason      string `json:"stopReason"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(rawList, &listResp); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}

	type wantRow struct {
		status     string
		running    bool
		waiting    bool
		stopReason string
	}
	wants := map[string]wantRow{
		sFresh.ID:     {status: "started"},
		sRunning.ID:   {status: "running", running: true},
		sWaiting.ID:   {status: "waiting", running: true, waiting: true},
		sDoneStop.ID:  {status: "done", stopReason: "done"},
		sDoneExt.ID:   {status: "done"},
		sStopped.ID:   {status: "stopped", stopReason: "aborted"},
		sFailedErr.ID: {status: "failed", stopReason: "error"},
		sFailedMax.ID: {status: "failed", stopReason: "max_turns"},
		sArchived.ID:  {status: "archived", running: true, stopReason: "error"},
	}
	seen := make(map[string]bool, len(wants))
	for _, got := range listResp.Sessions {
		w, ok := wants[got.ID]
		if !ok {
			continue
		}
		seen[got.ID] = true
		if got.Status != w.status || got.Running != w.running || got.WaitingApproval != w.waiting || got.StopReason != w.stopReason {
			t.Fatalf("list[%s] got=(status=%q running=%v waiting=%v stop=%q), want=%+v",
				got.ID, got.Status, got.Running, got.WaitingApproval, got.StopReason, w)
		}
	}
	if len(seen) != len(wants) {
		t.Fatalf("list returned %d/%d expected sessions", len(seen), len(wants))
	}

	// sessions.read/get 必须与 list 给出完全一致的权威 status 与 stopReason。
	for sid, w := range wants {
		rawGet, err := invokeSess(t, router, caller, pluginapi.CapSessionsRead, "get", sid, map[string]any{"sessionId": sid})
		if err != nil {
			t.Fatalf("sessions.read/get(%s) failed: %v", sid, err)
		}
		var getResp struct {
			Session struct {
				Status          string `json:"status"`
				Running         bool   `json:"running"`
				WaitingApproval bool   `json:"waitingApproval"`
				StopReason      string `json:"stopReason"`
			} `json:"session"`
		}
		if err := json.Unmarshal(rawGet, &getResp); err != nil {
			t.Fatalf("unmarshal get(%s): %v", sid, err)
		}
		g := getResp.Session
		if g.Status != w.status || g.Running != w.running || g.WaitingApproval != w.waiting || g.StopReason != w.stopReason {
			t.Fatalf("get[%s] got=(status=%q running=%v waiting=%v stop=%q), want=%+v",
				sid, g.Status, g.Running, g.WaitingApproval, g.StopReason, w)
		}
	}
}
