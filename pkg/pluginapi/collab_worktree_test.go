// collab_worktree_test.go 验证 CapWorktree、CapAlarmsManage、CapUINotifications 动作常量、Manifest Schema 及全部 DTO 的 JSON 往返契约。
package pluginapi

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

func TestCapWorktreeAndWakeupsCapabilitiesAndSchema(t *testing.T) {
	if CapWorktree != "workspace.worktree" || !ValidCapability(CapWorktree) {
		t.Fatalf("unexpected CapWorktree: %q valid=%v", CapWorktree, ValidCapability(CapWorktree))
	}
	// 确认只读 workspace.git 边界保持原样未受影响。
	if CapWorkspaceGit != "workspace.git" || !ValidCapability(CapWorkspaceGit) {
		t.Fatalf("unexpected CapWorkspaceGit: %q valid=%v", CapWorkspaceGit, ValidCapability(CapWorkspaceGit))
	}
	if CapAlarmsManage != "alarms.manage" || !ValidCapability(CapAlarmsManage) {
		t.Fatalf("unexpected CapAlarmsManage: %q valid=%v", CapAlarmsManage, ValidCapability(CapAlarmsManage))
	}
	if CapUINotifications != "ui.notifications" || !ValidCapability(CapUINotifications) {
		t.Fatalf("unexpected CapUINotifications: %q valid=%v", CapUINotifications, ValidCapability(CapUINotifications))
	}
	if !ValidHostCallback(CallbackAlarmFired) || !ValidHostCallback(CallbackNotificationClicked) {
		t.Fatalf("expected alarm.fired and notification.clicked callbacks valid")
	}

	wantWorktreeActions := []string{
		WorktreeActionStatus,
		WorktreeActionList,
		WorktreeActionGetConfig,
		WorktreeActionSaveConfig,
		WorktreeActionSetProjectPick,
		WorktreeActionSync,
		WorktreeActionMerge,
		WorktreeActionRemove,
		WorktreeActionClean,
	}
	expectWorktreeActions := []string{
		"status", "list", "get_config", "save_config",
		"set_project_pick", "sync", "merge", "remove", "clean",
	}
	if !reflect.DeepEqual(wantWorktreeActions, expectWorktreeActions) {
		t.Fatalf("worktree action constants mismatch: got=%v want=%v", wantWorktreeActions, expectWorktreeActions)
	}

	wantAlarmActions := []string{AlarmActionSet, AlarmActionGet, AlarmActionList, AlarmActionClear}
	if !reflect.DeepEqual(wantAlarmActions, []string{"set", "get", "list", "clear"}) {
		t.Fatalf("alarm actions mismatch: %v", wantAlarmActions)
	}
	wantNotifActions := []string{NotificationActionUpsert, NotificationActionRemove, NotificationActionList, NotificationActionClear}
	if !reflect.DeepEqual(wantNotifActions, []string{"upsert", "remove", "list", "clear"}) {
		t.Fatalf("notification actions mismatch: %v", wantNotifActions)
	}

	m := baseManifestForSlotTest(nil)
	m.Events = []EventHook{EventTurnFinished}
	m.Callbacks = []HostCallback{CallbackAlarmFired, CallbackNotificationClicked}
	m.Capabilities = []CapabilityGrant{
		{Name: CapWorktree, Reason: "manage isolated git worktrees"},
		{Name: CapAlarmsManage, Reason: "schedule generic background alarms"},
		{Name: CapUINotifications, Reason: "publish top-bar notifications"},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	parsed, err := ParseManifest(raw)
	if err != nil {
		t.Fatalf("ParseManifest with v2.8 capabilities failed: %v", err)
	}
	if len(parsed.Capabilities) != 3 || parsed.Capabilities[1].Name != CapAlarmsManage || parsed.Capabilities[2].Name != CapUINotifications {
		t.Fatalf("unexpected parsed capabilities: %+v", parsed.Capabilities)
	}

	schemaBytes, err := os.ReadFile("manifest-v2.schema.json")
	if err != nil {
		t.Fatalf("read manifest-v2.schema.json: %v", err)
	}
	if _, err := strictjson.Parse(schemaBytes, 24); err != nil {
		t.Fatalf("manifest-v2.schema.json invalid strict JSON: %v", err)
	}
	schemaText := string(schemaBytes)
	for _, token := range []string{`"workspace.worktree"`, `"workspace.git"`, `"alarms.manage"`, `"ui.notifications"`, `"alarm.fired"`, `"notification.clicked"`} {
		if !strings.Contains(schemaText, token) {
			t.Fatalf("manifest-v2.schema.json missing %s", token)
		}
	}
}

func TestWorktreeDTOJSONRoundtrip(t *testing.T) {
	assertRoundtrip := func(name string, in any, dst any, wantKeys ...string) {
		t.Helper()
		b, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal %s: %v", name, err)
		}
		for _, k := range wantKeys {
			if !strings.Contains(string(b), `"`+k+`"`) {
				t.Fatalf("%s missing json key %q: %s", name, k, string(b))
			}
		}
		if err := json.Unmarshal(b, dst); err != nil {
			t.Fatalf("unmarshal %s: %v", name, err)
		}
	}

	cfg := WorktreeConfig{
		RootDir:    "~/plume-wt",
		FetchFirst: true,
		AutoClean:  true,
		KeepLimit:  20,
	}
	var gotCfg WorktreeConfig
	assertRoundtrip("WorktreeConfig", cfg, &gotCfg, "rootDir", "fetchFirst", "autoClean", "keepLimit")
	if gotCfg != cfg {
		t.Fatalf("WorktreeConfig roundtrip mismatch: got=%+v want=%+v", gotCfg, cfg)
	}

	statusReq := WorktreeStatusRequest{SessionID: "sess-1", ProjectID: "proj-1", Refresh: true}
	var gotStatusReq WorktreeStatusRequest
	assertRoundtrip("WorktreeStatusRequest", statusReq, &gotStatusReq, "sessionId", "projectId", "refresh")
	if gotStatusReq != statusReq {
		t.Fatalf("WorktreeStatusRequest mismatch: got=%+v", gotStatusReq)
	}

	statusResp := WorktreeStatusResponse{
		SessionID:         "sess-1",
		ProjectID:         "proj-1",
		ProjectPicked:     true,
		HasActiveWorktree: true,
		Branch:            "plume/session-sess-1",
		Base:              "main",
		Root:              "/tmp/wt/sess-1",
		CWD:               "/tmp/wt/sess-1/sub",
		RepoRoot:          "/tmp/repo",
		SubDir:            "sub",
		Detached:          true,
		Error:             "probe warning",
		Exists:            true,
		Dirty:             true,
		Uncommitted:       []string{"a.go", "b.go"},
		UnmergedCount:     3,
		BehindCount:       2,
		Conflicted:        true,
		ConflictFiles:     []string{"a.go"},
		CurrentBranch:     "plume/session-sess-1",
		BranchExists:      true,
		BaseExists:        true,
		Running:           true,
		Archived:          true,
		CreatedAt:         1700000100,
		UpdatedAt:         1700000200,
	}
	var gotStatusResp WorktreeStatusResponse
	assertRoundtrip(
		"WorktreeStatusResponse",
		statusResp,
		&gotStatusResp,
		"sessionId", "projectId", "projectPicked", "hasActiveWorktree", "branch", "base",
		"root", "cwd", "repoRoot", "subDir", "detached", "error", "exists", "dirty",
		"uncommitted", "unmergedCount", "behindCount", "conflicted", "conflictFiles",
		"currentBranch", "branchExists", "baseExists", "running", "archived", "createdAt", "updatedAt",
	)
	if !reflect.DeepEqual(gotStatusResp, statusResp) {
		t.Fatalf("WorktreeStatusResponse mismatch:\ngot:  %+v\nwant: %+v", gotStatusResp, statusResp)
	}

	listReq := WorktreeListRequest{Refresh: true}
	var gotListReq WorktreeListRequest
	assertRoundtrip("WorktreeListRequest", listReq, &gotListReq, "refresh")
	if gotListReq != listReq {
		t.Fatalf("WorktreeListRequest mismatch: got=%+v", gotListReq)
	}

	listResp := WorktreeListResponse{
		Items: []WorktreeManagedItem{{
			SessionID:         "sess-1",
			ProjectID:         "proj-1",
			ProjectName:       "Plume Workspace",
			HasActiveWorktree: true,
			Branch:            "plume/session-sess-1",
			Base:              "main",
			Root:              "/tmp/wt/sess-1",
			CWD:               "/tmp/wt/sess-1",
			RepoRoot:          "/tmp/repo",
			SubDir:            "pkg",
			Exists:            true,
			Dirty:             true,
			Uncommitted:       []string{"main.go"},
			UnmergedCount:     1,
			BehindCount:       4,
			Conflicted:        false,
			CurrentBranch:     "plume/session-sess-1",
			BranchExists:      true,
			BaseExists:        true,
			CreatedAt:         1700000100,
			UpdatedAt:         1700000200,
			Active:            true,
		}},
		Config:          cfg,
		ResolvedRootDir: "/var/tmp/worktrees",
	}
	var gotListResp WorktreeListResponse
	assertRoundtrip("WorktreeListResponse", listResp, &gotListResp, "items", "config", "resolvedRootDir", "active", "projectName")
	if !reflect.DeepEqual(gotListResp, listResp) {
		t.Fatalf("WorktreeListResponse mismatch:\ngot:  %+v\nwant: %+v", gotListResp, listResp)
	}

	var gotGetCfg WorktreeGetConfigRequest
	assertRoundtrip("WorktreeGetConfigRequest", WorktreeGetConfigRequest{}, &gotGetCfg)

	saveCfgReq := WorktreeSaveConfigRequest{Config: cfg}
	var gotSaveCfgReq WorktreeSaveConfigRequest
	assertRoundtrip("WorktreeSaveConfigRequest", saveCfgReq, &gotSaveCfgReq, "config", "keepLimit")
	if gotSaveCfgReq != saveCfgReq {
		t.Fatalf("WorktreeSaveConfigRequest mismatch: got=%+v", gotSaveCfgReq)
	}

	cfgResp := WorktreeConfigResponse{Config: cfg, ResolvedRootDir: "/var/tmp/worktrees"}
	var gotCfgResp WorktreeConfigResponse
	assertRoundtrip("WorktreeConfigResponse", cfgResp, &gotCfgResp, "config", "resolvedRootDir")
	if gotCfgResp != cfgResp {
		t.Fatalf("WorktreeConfigResponse mismatch: got=%+v", gotCfgResp)
	}

	pickReq := WorktreeSetProjectPickRequest{ProjectID: "proj-1", Enabled: false}
	var gotPickReq WorktreeSetProjectPickRequest
	assertRoundtrip("WorktreeSetProjectPickRequest", pickReq, &gotPickReq, "projectId", "enabled")
	if gotPickReq != pickReq {
		t.Fatalf("WorktreeSetProjectPickRequest mismatch: got=%+v", gotPickReq)
	}

	pickResp := WorktreeSetProjectPickResponse{ProjectID: "proj-1", Enabled: true}
	var gotPickResp WorktreeSetProjectPickResponse
	assertRoundtrip("WorktreeSetProjectPickResponse", pickResp, &gotPickResp, "projectId", "enabled")
	if gotPickResp != pickResp {
		t.Fatalf("WorktreeSetProjectPickResponse mismatch: got=%+v", gotPickResp)
	}

	syncReq := WorktreeSyncRequest{SessionID: "sess-1", Abort: true}
	var gotSyncReq WorktreeSyncRequest
	assertRoundtrip("WorktreeSyncRequest", syncReq, &gotSyncReq, "sessionId", "abort")
	if gotSyncReq != syncReq {
		t.Fatalf("WorktreeSyncRequest mismatch: got=%+v", gotSyncReq)
	}

	syncResp := WorktreeSyncResponse{
		AlreadyUpToDate:  false,
		Commits:          2,
		UncommittedCount: 1,
		Conflicted:       true,
		ConflictFiles:    []string{"README.md"},
		BaseBranch:       "main",
		Aborted:          true,
	}
	var gotSyncResp WorktreeSyncResponse
	assertRoundtrip("WorktreeSyncResponse", syncResp, &gotSyncResp, "commits", "uncommittedCount", "conflicted", "conflictFiles", "baseBranch", "aborted")
	if !reflect.DeepEqual(gotSyncResp, syncResp) {
		t.Fatalf("WorktreeSyncResponse mismatch: got=%+v", gotSyncResp)
	}

	mergeReq := WorktreeMergeRequest{SessionID: "sess-1"}
	var gotMergeReq WorktreeMergeRequest
	assertRoundtrip("WorktreeMergeRequest", mergeReq, &gotMergeReq, "sessionId")
	if gotMergeReq != mergeReq {
		t.Fatalf("WorktreeMergeRequest mismatch: got=%+v", gotMergeReq)
	}

	mergeResp := WorktreeMergeResponse{
		AlreadyUpToDate:  false,
		Commits:          4,
		UncommittedCount: 0,
		ConflictFiles:    []string{"go.mod"},
		ElsewherePath:    "/tmp/other-wt",
		MergedCommit:     "deadbeef",
		Method:           "merge-tree",
		BaseBranch:       "main",
		SourceBranch:     "plume/session-sess-1",
	}
	var gotMergeResp WorktreeMergeResponse
	assertRoundtrip("WorktreeMergeResponse", mergeResp, &gotMergeResp, "commits", "conflictFiles", "elsewherePath", "mergedCommit", "method", "baseBranch", "sourceBranch")
	if !reflect.DeepEqual(gotMergeResp, mergeResp) {
		t.Fatalf("WorktreeMergeResponse mismatch: got=%+v", gotMergeResp)
	}

	remReq := WorktreeRemoveRequest{SessionID: "sess-1", Force: true, ClearErrorOnly: true}
	var gotRemReq WorktreeRemoveRequest
	assertRoundtrip("WorktreeRemoveRequest", remReq, &gotRemReq, "sessionId", "force", "clearErrorOnly")
	if gotRemReq != remReq {
		t.Fatalf("WorktreeRemoveRequest mismatch: got=%+v", gotRemReq)
	}

	remResp := WorktreeRemoveResponse{OK: true, SessionID: "sess-1", Branch: "plume/session-sess-1"}
	var gotRemResp WorktreeRemoveResponse
	assertRoundtrip("WorktreeRemoveResponse", remResp, &gotRemResp, "ok", "sessionId", "branch")
	if gotRemResp != remResp {
		t.Fatalf("WorktreeRemoveResponse mismatch: got=%+v", gotRemResp)
	}

	cleanReq := WorktreeCleanRequest{IgnoreAutoCleanFlag: true}
	var gotCleanReq WorktreeCleanRequest
	assertRoundtrip("WorktreeCleanRequest", cleanReq, &gotCleanReq, "ignoreAutoCleanFlag")
	if gotCleanReq != cleanReq {
		t.Fatalf("WorktreeCleanRequest mismatch: got=%+v", gotCleanReq)
	}

	cleanResp := WorktreeCleanResponse{
		CleanedSessionIDs: []string{"sess-2", "sess-3"},
		SkippedDirty:      1,
		SkippedActive:     2,
	}
	var gotCleanResp WorktreeCleanResponse
	assertRoundtrip("WorktreeCleanResponse", cleanResp, &gotCleanResp, "cleanedSessionIds", "skippedDirty", "skippedActive")
	if !reflect.DeepEqual(gotCleanResp, cleanResp) {
		t.Fatalf("WorktreeCleanResponse mismatch: got=%+v", gotCleanResp)
	}
}

func TestAlarmNotificationAndGlobalHookEventContracts(t *testing.T) {
	alarm := AlarmSpec{
		ID:            "daily_digest",
		Kind:          AlarmKindDaily,
		DailyTime:     "09:30",
		MisfirePolicy: AlarmMisfireFireOnce,
		Payload:       json.RawMessage(`{"tag":"morning"}`),
	}
	if err := ValidateAlarmSpec(&alarm); err != nil {
		t.Fatalf("ValidateAlarmSpec daily failed: %v", err)
	}
	badAlarm := AlarmSpec{ID: "bad", Kind: AlarmKindInterval, IntervalSeconds: 10}
	if err := ValidateAlarmSpec(&badAlarm); err == nil {
		t.Fatal("interval < 60s must be rejected")
	}

	notif := NotificationSpec{
		ID:             "fail-1",
		Title:          "巡检任务",
		Status:         "失败",
		Tone:           NotificationToneDanger,
		Unread:         true,
		Priority:       1,
		PageSlotID:     "scheduled",
		AutoReadOnPage: true,
		ActionID:       "open_task",
		Payload:        json.RawMessage(`{"taskId":"t1"}`),
	}
	if err := ValidateNotificationSpec(&notif); err != nil {
		t.Fatalf("ValidateNotificationSpec failed: %v", err)
	}

	cbAlarm := HostCallbackRequest{
		Name:    CallbackAlarmFired,
		EventID: "cb-alarm-1",
		Payload: json.RawMessage(`{"alarmId":"daily_digest","scheduledForUnixMs":1700000000000,"firedAtUnixMs":1700000005000,"catchUp":true}`),
	}
	rawAlarm, err := json.Marshal(cbAlarm)
	if err != nil {
		t.Fatalf("marshal alarm callback request: %v", err)
	}
	decodedAlarm, err := DecodeHostCallbackRequest(rawAlarm)
	if err != nil || decodedAlarm.Name != CallbackAlarmFired || decodedAlarm.SessionID != "" {
		t.Fatalf("DecodeHostCallbackRequest(alarm.fired) failed: got=%+v err=%v", decodedAlarm, err)
	}

	evTurn := HookEvent{
		Name:      EventTurnFinished,
		EventID:   "ev-turn-1",
		SessionID: "sess-1",
		TurnID:    "turn-1",
		Outcome:   OutcomeFailed,
		Error:     "provider timeout",
	}
	rawTurn, err := json.Marshal(evTurn)
	if err != nil {
		t.Fatalf("marshal turn hook event: %v", err)
	}
	decodedTurn, err := DecodeHookEvent(rawTurn)
	if err != nil || decodedTurn.Error != "provider timeout" {
		t.Fatalf("DecodeHookEvent(turn.finished) failed: got=%+v err=%v", decodedTurn, err)
	}
}
