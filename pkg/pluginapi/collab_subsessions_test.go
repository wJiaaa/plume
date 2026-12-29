// collab_subsessions_test.go 验证 sessions.subsession 常量、中立 CollabTaskOrigin、只读上下文契约、
// HandlesOwnedSessionLinks、PluginDataDir 路径净化与全部 DTO JSON 往返契约。
package pluginapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

func TestCollabSubsessionsConstantsAndManifestCompat(t *testing.T) {
	if CapSessionsSubsession != "sessions.subsession" || !ValidCapability(CapSessionsSubsession) {
		t.Fatalf("unexpected CapSessionsSubsession: %q", CapSessionsSubsession)
	}
	if ValidCapability("parent.enqueue") {
		t.Fatal("retired parent.enqueue capability must be rejected")
	}
	for _, cap := range []Capability{CapProjectsList, CapModelsList, CapPermissionsRead} {
		if !ValidCapability(cap) {
			t.Fatalf("expected read-only query capability %q valid", cap)
		}
	}

	gotSubActions := []string{
		SubsessionActionLaunch,
		SubsessionActionStart,
		SubsessionActionWait,
		SubsessionActionReport,
		SubsessionActionRegisterTask,
		SubsessionActionUpdateTask,
		SubsessionActionGetTask,
		SubsessionActionListTasks,
		SubsessionActionCancelTask,
		SubsessionActionListTools,
	}
	wantSubActions := []string{
		"launch", "start", "wait", "report",
		"register_task", "update_task", "get_task", "list_tasks", "cancel_task", "list_tools",
	}
	if !reflect.DeepEqual(gotSubActions, wantSubActions) {
		t.Fatalf("subsession actions mismatch: got=%v want=%v", gotSubActions, wantSubActions)
	}

	states := []CollabTaskState{
		CollabTaskStateQueued,
		CollabTaskStateRunning,
		CollabTaskStateDone,
		CollabTaskStateFailed,
		CollabTaskStateStopped,
	}
	for _, st := range states {
		if !ValidCollabTaskState(st) {
			t.Fatalf("expected valid CollabTaskState %q", st)
		}
	}
	if ValidCollabTaskState("unknown") {
		t.Fatalf("expected invalid CollabTaskState for unknown")
	}
	if !CollabTaskStateQueued.IsActive() || !CollabTaskStateRunning.IsActive() || CollabTaskStateDone.IsActive() {
		t.Fatalf("unexpected IsActive results")
	}
	if CollabTaskStateRunning.IsTerminal() || !CollabTaskStateDone.IsTerminal() ||
		!CollabTaskStateFailed.IsTerminal() || !CollabTaskStateStopped.IsTerminal() {
		t.Fatalf("unexpected IsTerminal results")
	}

	origins := []CollabTaskOrigin{
		CollabTaskOriginLocal,
		CollabTaskOriginProviderNative,
		CollabTaskOriginPlugin,
	}
	for _, o := range origins {
		if !ValidCollabTaskOrigin(o) {
			t.Fatalf("expected valid CollabTaskOrigin %q", o)
		}
	}
	for _, badOrigin := range []CollabTaskOrigin{"sidechat", "spawn", "custom"} {
		if ValidCollabTaskOrigin(badOrigin) {
			t.Fatalf("expected invalid CollabTaskOrigin for %q", badOrigin)
		}
	}

	m := baseManifestForSlotTest([]UISlotDecl{{
		Kind:                     UISlotPage,
		ID:                       "orchestrator",
		Title:                    "Orchestrator",
		Presentation:             PresentationHTML,
		Entry:                    "ui/index.html",
		HandlesOwnedSessionLinks: true,
	}})
	m.UIAssets = []AssetDigest{{Path: "ui/index.html", SHA256: strings.Repeat("b", 64)}}
	m.Capabilities = []CapabilityGrant{
		{Name: CapSessionsSubsession, Reason: "orchestrate child sessions and tasks"},
		{Name: CapProjectsList, Reason: "list workspace projects"},
		{Name: CapModelsList, Reason: "list available models"},
		{Name: CapPermissionsRead, Reason: "inspect global permission profile"},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	parsed, err := ParseManifest(raw)
	if err != nil {
		t.Fatalf("ParseManifest failed: %v", err)
	}
	if !parsed.UISlots[0].HandlesOwnedSessionLinks {
		t.Fatal("expected handlesOwnedSessionLinks preserved after ParseManifest")
	}

	// 同一清单内禁止两个 page 槽位重复声明 handlesOwnedSessionLinks。
	dup := m
	dup.UISlots = append(append([]UISlotDecl(nil), m.UISlots...), UISlotDecl{
		Kind:                     UISlotPage,
		ID:                       "orchestrator-2",
		Title:                    "Orchestrator 2",
		Presentation:             PresentationHTML,
		Entry:                    "ui/index.html",
		HandlesOwnedSessionLinks: true,
	})
	dupRaw, _ := json.Marshal(dup)
	if _, err := ParseManifest(dupRaw); err == nil {
		t.Fatal("expected duplicate handlesOwnedSessionLinks pages rejected")
	}

	badRaw := `{"manifestVersion":2,"id":"com.acme.child","version":"1.0.0","displayName":"Child","api":{"major":2,"minMinor":15,"maxMinor":15},"runtime":"native-bin","artifacts":{"darwin-arm64":{"path":"bin/darwin-arm64/plugin","sha256":"` + strings.Repeat("a", 64) + `"}},"uiSlots":[{"kind":"panel","id":"child_panel","presentation":"host_native","nativeView":"child_session"}]}`
	if _, err := ParseManifest([]byte(badRaw)); err == nil {
		t.Fatal("expected retired host_native/child_session rejected")
	}

	schemaBytes, err := os.ReadFile("manifest-v2.schema.json")
	if err != nil {
		t.Fatalf("read manifest-v2.schema.json: %v", err)
	}
	if _, err := strictjson.Parse(schemaBytes, 24); err != nil {
		t.Fatalf("manifest-v2.schema.json invalid strict JSON: %v", err)
	}
	schemaText := string(schemaBytes)
	for _, token := range []string{`"sessions.subsession"`, `"projects.list"`, `"models.list"`, `"permissions.read"`, `"handlesOwnedSessionLinks"`} {
		if !strings.Contains(schemaText, token) {
			t.Fatalf("manifest-v2.schema.json missing %s", token)
		}
	}
	for _, retired := range []string{`"parent.enqueue"`, `"general_settings"`, `"queue_action"`, `"agent_delivery"`, `"child_session"`} {
		if strings.Contains(schemaText, retired) {
			t.Fatalf("manifest-v2.schema.json must not contain retired token %s", retired)
		}
	}
}

func TestPluginDataDirAndHelloDataDirValidation(t *testing.T) {
	base := t.TempDir()
	got, err := PluginDataDir(base, "com.example.orch")
	if err != nil {
		t.Fatalf("PluginDataDir failed: %v", err)
	}
	want := filepath.Join(base, "plugin-data", "com.example.orch")
	if got != want {
		t.Fatalf("PluginDataDir = %q, want %q", got, want)
	}
	workDir, err := PluginWorkDir(base, "com.example.orch")
	if err != nil || workDir != filepath.Join(want, "work") {
		t.Fatalf("PluginWorkDir = %q err=%v", workDir, err)
	}
	for _, badID := range []string{"", ".", "..", "../escape", "a/b", `a\b`, "bad id"} {
		if _, err := PluginDataDir(base, badID); err == nil {
			t.Fatalf("PluginDataDir(%q) must fail", badID)
		}
	}

	helloRaw, err := json.Marshal(HelloRequest{
		PluginID:       "com.example.orch",
		PluginVersion:  "1.0.0",
		ManifestSHA256: strings.Repeat("a", 64),
		API:            V2_15Range,
		Nonce:          strings.Repeat("b", 32),
		DataDir:        got,
	})
	if err != nil {
		t.Fatalf("marshal HelloRequest: %v", err)
	}
	decoded, err := DecodeHelloRequest(helloRaw)
	if err != nil || decoded.DataDir != got {
		t.Fatalf("DecodeHelloRequest dataDir mismatch: got=%+v err=%v", decoded, err)
	}
}

func TestSubsessionAndTaskDTOJSONRoundtrip(t *testing.T) {
	reported := true
	nativeTask := CollabTaskSnapshot{
		ID:              "ns-dead01",
		ParentSessionID: "parent-1",
		ChildSessionID:  "",
		ToolCallID:      "tc-1",
		Owner:           "plume.subagents",
		Origin:          CollabTaskOriginProviderNative,
		Agent:           "reviewer",
		Description:     "审查权限边界",
		Prompt:          "核对全部 capability 校验",
		CWD:             "/workspace/repo",
		Model:           "codex-5",
		Thinking:        "high",
		PinModel:        true,
		State:           CollabTaskStateDone,
		StopReason:      "done",
		ResultText:      "已核验通过",
		Yielded:         json.RawMessage(`{"ok":true}`),
		YieldWarnings:   []string{"warn-1"},
		Resumable:       false,
		Reported:        &reported,
		ResumedCount:    1,
		Provider:        "codex",
		NativeID:        "agent-77",
		NativeTurnID:    "turn-9",
		CurrentActivity: "completed",
		ToolCallCount:   6,
		ActivityLog:     []string{"step 1", "step 2"},
		CreatedAt:       1700000100,
		StartedAt:       1700000105,
		UpdatedAt:       1700000120,
		FinishedAt:      1700000120,
	}
	if !nativeTask.IsProviderNative() {
		t.Fatalf("expected IsProviderNative() == true")
	}

	rawTask, err := json.Marshal(nativeTask)
	if err != nil {
		t.Fatalf("marshal CollabTaskSnapshot: %v", err)
	}
	if strings.Contains(string(rawTask), `"childSessionId"`) {
		t.Fatalf("empty childSessionId should be omitted for provider_native task: %s", string(rawTask))
	}
	var gotTask CollabTaskSnapshot
	if err := json.Unmarshal(rawTask, &gotTask); err != nil {
		t.Fatalf("unmarshal CollabTaskSnapshot: %v", err)
	}
	if !reflect.DeepEqual(gotTask, nativeTask) {
		t.Fatalf("CollabTaskSnapshot mismatch:\ngot:  %+v\nwant: %+v", gotTask, nativeTask)
	}

	launchReq := SubsessionLaunchRequest{
		ParentSessionID:    "parent-1",
		ProjectID:          "proj-1",
		CWD:                "/workspace/repo",
		Owner:              "plume.spawn-session",
		Kind:               "spawn",
		Title:              "拆分测试子任务",
		Name:               "split-tests",
		Prompt:             "执行独立隔离修复",
		StartTurn:          true,
		Model:              "gpt-5",
		ThinkingEffort:     "medium",
		PinModel:           true,
		ForkFromSessionID:  "parent-1",
		ForkUpToSeq:        12,
		UseWorktree:        true,
		WorktreeBranch:     "plume/split-tests",
		WorktreeBase:       "main",
		RunWorktreeInit:    true,
		ReportBack:         true,
		AutoArchive:        true,
		OriginLabel:        "主会话",
		CallIn:             "proposal-1",
		Role:               "explorer",
		ReadOnly:           true,
		ToolAllowlist:      allowPtr("read_file", "grep"),
		ToolDenylist:       []string{"write_file"},
		SystemPromptAppend: "保持只读审查",
		TaskID:             "task-1",
		ToolCallID:         "tc-launch",
		Description:        "只读探索",
		Steward:            "com.example.steward",
	}
	rawLaunch, err := json.Marshal(launchReq)
	if err != nil {
		t.Fatalf("marshal SubsessionLaunchRequest: %v", err)
	}
	for _, key := range []string{
		"parentSessionId", "owner", "kind", "forkFromSessionId", "forkUpToSeq",
		"useWorktree", "worktreeBranch", "worktreeBase", "runWorktreeInit",
		"reportBack", "autoArchive", "originLabel", "callIn",
		"role", "readOnly", "toolAllowlist", "toolDenylist", "systemPromptAppend",
		"taskId", "toolCallId", "description", "steward",
	} {
		if !strings.Contains(string(rawLaunch), `"`+key+`"`) {
			t.Fatalf("SubsessionLaunchRequest missing key %q: %s", key, string(rawLaunch))
		}
	}
	var gotLaunch SubsessionLaunchRequest
	if err := json.Unmarshal(rawLaunch, &gotLaunch); err != nil || !reflect.DeepEqual(gotLaunch, launchReq) {
		t.Fatalf("SubsessionLaunchRequest roundtrip mismatch: got=%+v err=%v", gotLaunch, err)
	}

	errText := ""
	resText := "done text"
	resumable := false
	resumedCount := 2
	activity := "running tests"
	toolCalls := 4
	updateReq := SubsessionUpdateTaskRequest{
		TaskID:          "task-1",
		ParentSessionID: "parent-1",
		ChildSessionID:  "child-1",
		State:           CollabTaskStateRunning,
		Error:           &errText,
		ResultText:      &resText,
		Yielded:         json.RawMessage(`{"step":2}`),
		YieldWarnings:   []string{"w1"},
		Resumable:       &resumable,
		Reported:        &reported,
		ResumedCount:    &resumedCount,
		CurrentActivity: &activity,
		ToolCallCount:   &toolCalls,
		AppendActivity:  []string{"delta 1"},
		MemoryOnly:      true,
	}

	launchResp := SubsessionLaunchResponse{
		OK:              true,
		SessionID:       "child-1",
		ParentSessionID: "parent-1",
		TaskID:          "task-1",
		WorktreeBranch:  "plume/b",
		Task:            &nativeTask,
	}
	reportResp := SubsessionReportResponse{
		SessionID:  "child-1",
		TaskID:     "task-1",
		State:      CollabTaskStateDone,
		Summary:    "ok",
		ResultText: "all green",
		Task:       &nativeTask,
	}
	waitResp := SubsessionWaitResponse{
		SessionID: "child-1",
		TaskID:    "task-1",
		State:     CollabTaskStateDone,
		TimedOut:  false,
		Task:      &nativeTask,
	}
	cancelResp := SubsessionCancelTaskResponse{
		OK:           true,
		Cancelled:    1,
		CancelledIDs: []string{"task-1"},
		Task:         &nativeTask,
		Version:      10,
	}

	pairs := map[string][2]any{
		"LaunchResp":   {launchResp, &SubsessionLaunchResponse{}},
		"StartReq":     {SubsessionStartRequest{SessionID: "child-1", Prompt: "go", DisplayText: "给用户看的摘要", Model: "m1", TaskID: "task-1", PeerInbound: "mode_parity", Steer: true}, &SubsessionStartRequest{}},
		"StartResp":    {SubsessionStartResponse{OK: true, SessionID: "child-1", TurnID: "turn-1", Steered: true, Result: json.RawMessage(`{"accepted":true}`)}, &SubsessionStartResponse{}},
		"WaitReq":      {SubsessionWaitRequest{SessionID: "child-1", TaskID: "task-1", TimeoutMs: 5000}, &SubsessionWaitRequest{}},
		"WaitResp":     {waitResp, &SubsessionWaitResponse{}},
		"ReportReq":    {SubsessionReportRequest{SessionID: "child-1", TaskID: "task-1"}, &SubsessionReportRequest{}},
		"ReportResp":   {reportResp, &SubsessionReportResponse{}},
		"RegTaskReq":   {SubsessionRegisterTaskRequest{Task: nativeTask}, &SubsessionRegisterTaskRequest{}},
		"RegTaskResp":  {SubsessionRegisterTaskResponse{Task: nativeTask, Version: 7}, &SubsessionRegisterTaskResponse{}},
		"UpdTaskReq":   {updateReq, &SubsessionUpdateTaskRequest{}},
		"UpdTaskResp":  {SubsessionUpdateTaskResponse{Task: nativeTask, Version: 8}, &SubsessionUpdateTaskResponse{}},
		"GetTaskReq":   {SubsessionGetTaskRequest{TaskID: "task-1", ParentSessionID: "parent-1", Query: "reviewer"}, &SubsessionGetTaskRequest{}},
		"GetTaskResp":  {SubsessionGetTaskResponse{Found: true, Task: &nativeTask}, &SubsessionGetTaskResponse{}},
		"ListTaskReq":  {SubsessionListTasksRequest{ParentSessionID: "parent-1", Origin: CollabTaskOriginLocal, ActiveOnly: true}, &SubsessionListTasksRequest{}},
		"ListTaskResp": {SubsessionListTasksResponse{ParentSessionID: "parent-1", Tasks: []CollabTaskSnapshot{nativeTask}, Version: 9}, &SubsessionListTasksResponse{}},
		"CancelReq":    {SubsessionCancelTaskRequest{TaskID: "task-1", Reason: "user_stop", StopSession: true}, &SubsessionCancelTaskRequest{}},
		"CancelResp":   {cancelResp, &SubsessionCancelTaskResponse{}},
		"ListToolsReq": {SubsessionListToolsRequest{SessionID: "child-1", ReadOnly: true, Allowlist: []string{"read_file"}, IncludeMCP: true}, &SubsessionListToolsRequest{}},
		"ListToolsRes": {SubsessionListToolsResponse{Tools: []SubsessionToolInfo{{Name: "read_file", Source: "builtin", ReadOnly: true}}}, &SubsessionListToolsResponse{}},
	}
	for name, pair := range pairs {
		b, err := json.Marshal(pair[0])
		if err != nil {
			t.Fatalf("marshal %s: %v", name, err)
		}
		if err := json.Unmarshal(b, pair[1]); err != nil {
			t.Fatalf("unmarshal %s: %v", name, err)
		}
	}
}

func allowPtr(names ...string) *[]string {
	if names == nil {
		empty := []string{}
		return &empty
	}
	return &names
}

func TestSubsessionEmptyToolAllowlistSurvivesJSON(t *testing.T) {
	// 显式空切片 &[]string{} 表示禁用全部适用宿主工具，经 JSON 编解码后严禁退化为 nil（不限白名单）。
	emptyAllow := []string{}
	denyAllReq := SubsessionLaunchRequest{
		ParentSessionID: "parent-1",
		Role:            "no-tools-role",
		ToolAllowlist:   &emptyAllow,
	}
	raw, err := json.Marshal(denyAllReq)
	if err != nil {
		t.Fatalf("marshal SubsessionLaunchRequest(empty allowlist): %v", err)
	}
	if !strings.Contains(string(raw), `"toolAllowlist":[]`) {
		t.Fatalf("explicit empty ToolAllowlist must serialize as \"toolAllowlist\":[] instead of being omitted, got %s", string(raw))
	}
	var decoded SubsessionLaunchRequest
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal SubsessionLaunchRequest(empty allowlist): %v", err)
	}
	if decoded.ToolAllowlist == nil || *decoded.ToolAllowlist == nil || len(*decoded.ToolAllowlist) != 0 {
		t.Fatalf("explicit empty ToolAllowlist degenerated across JSON roundtrip: got %#v (nil=%v), want non-nil empty slice",
			decoded.ToolAllowlist, decoded.ToolAllowlist == nil)
	}

	// 对照：未声明限制（nil）经 JSON 往返后仍应保持 nil，与显式空集严格区分。
	unrestrictedReq := SubsessionLaunchRequest{
		ParentSessionID: "parent-1",
		Role:            "default-role",
		ToolAllowlist:   nil,
	}
	rawNil, err := json.Marshal(unrestrictedReq)
	if err != nil {
		t.Fatalf("marshal SubsessionLaunchRequest(nil allowlist): %v", err)
	}
	var decodedNil SubsessionLaunchRequest
	if err := json.Unmarshal(rawNil, &decodedNil); err != nil {
		t.Fatalf("unmarshal SubsessionLaunchRequest(nil allowlist): %v", err)
	}
	if decodedNil.ToolAllowlist != nil {
		t.Fatalf("nil ToolAllowlist must stay nil after JSON roundtrip, got %#v", decodedNil.ToolAllowlist)
	}
}
