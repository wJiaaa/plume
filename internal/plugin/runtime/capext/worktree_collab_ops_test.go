// worktree_collab_ops_test.go 覆盖 workspace.worktree 9 动作真实 Git 仓库闭环、
// 会话级 wakeups.schedule 路由，以及通用 alarms.manage / ui.notifications 能力网关路由。
package capext

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capext/worktree"
	"plume/internal/plugin/runtime/capimpl"
)

func testWorktreeCollabCaller(pluginID string) capgate.CallerIdentity {
	return capgate.CallerIdentity{
		PluginID: pluginID,
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapWorktree},
			{Name: pluginapi.CapWakeupsSchedule},
			{Name: pluginapi.CapAlarmsManage},
			{Name: pluginapi.CapUINotifications},
		},
	}
}

func runGitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Plume Test",
		"GIT_AUTHOR_EMAIL=test@plume.local",
		"GIT_COMMITTER_NAME=Plume Test",
		"GIT_COMMITTER_EMAIL=test@plume.local",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func initTestGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGitCmd(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	runGitCmd(t, dir, "add", "README.md")
	runGitCmd(t, dir, "commit", "-m", "initial")
	return dir
}

func TestCapWorktreeAllNineActionsRealGitRepo(t *testing.T) {
	ctx := context.Background()
	repo := initTestGitRepo(t)
	dataDir := t.TempDir()

	coord := wt.NewCoordinator(dataDir)
	var runningMu sync.Mutex
	runningSess := map[string]bool{}
	activeSess := map[string]bool{}
	var changeCalls atomic.Int32

	ops := worktree.NewCoordinatorWorktreeOps(coord, worktree.CoordinatorWorktreeHooks{
		IsSessionRunning: func(_ context.Context, sid string) bool {
			runningMu.Lock()
			defer runningMu.Unlock()
			return runningSess[sid]
		},
		ActiveSessionIDs: func(_ context.Context) map[string]bool {
			runningMu.Lock()
			defer runningMu.Unlock()
			cp := make(map[string]bool, len(activeSess))
			for k, v := range activeSess {
				cp[k] = v
			}
			return cp
		},
		OnChanged: func(_ context.Context, _ string) { changeCalls.Add(1) },
	})

	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{WorktreeOps: ops})
	caller := testWorktreeCollabCaller("plume.worktree")

	// 1. get_config & 2. save_config
	raw, err := invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionGetConfig, "", map[string]any{})
	if err != nil {
		t.Fatalf("get_config: %v", err)
	}
	var cfgResp pluginapi.WorktreeConfigResponse
	if err := json.Unmarshal(raw, &cfgResp); err != nil || cfgResp.ResolvedRootDir == "" {
		t.Fatalf("unexpected get_config resp: %s err=%v", raw, err)
	}

	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionSaveConfig, "", pluginapi.WorktreeSaveConfigRequest{
		Config: pluginapi.WorktreeConfig{AutoClean: true, KeepLimit: 1, FetchFirst: false},
	})
	if err != nil {
		t.Fatalf("save_config: %v", err)
	}
	if err := json.Unmarshal(raw, &cfgResp); err != nil || !cfgResp.Config.AutoClean || cfgResp.Config.KeepLimit != 1 {
		t.Fatalf("unexpected save_config resp: %+v err=%v", cfgResp, err)
	}

	// 3. set_project_pick & project-only status
	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionSetProjectPick, "", pluginapi.WorktreeSetProjectPickRequest{
		ProjectID: "proj-1", Enabled: true,
	})
	if err != nil {
		t.Fatalf("set_project_pick: %v", err)
	}
	var pickResp pluginapi.WorktreeSetProjectPickResponse
	if err := json.Unmarshal(raw, &pickResp); err != nil || !pickResp.Enabled || pickResp.ProjectID != "proj-1" {
		t.Fatalf("unexpected set_project_pick resp: %+v err=%v", pickResp, err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionStatus, "", pluginapi.WorktreeStatusRequest{ProjectID: "proj-1"})
	if err != nil {
		t.Fatalf("project status: %v", err)
	}
	var stResp pluginapi.WorktreeStatusResponse
	if err := json.Unmarshal(raw, &stResp); err != nil || !stResp.ProjectPicked {
		t.Fatalf("expected projectPicked=true, got %+v err=%v", stResp, err)
	}

	// 通过 Coordinator 为 sess-merge 与两个待清理工作树创建真实工作树
	sel := true
	ws1, err := coord.PrepareTurnWorkspace(ctx, wt.TurnWorkspaceRequest{
		SessionID: "sess-merge", ProjectID: "proj-1", ProjectRoot: repo,
		FallbackCWD: repo, IsNewSession: true, WorktreeSelected: &sel,
	})
	if err != nil || !ws1.Created || ws1.CWD == "" {
		t.Fatalf("PrepareTurnWorkspace sess-merge: %+v err=%v", ws1, err)
	}
	ws2, err := coord.PrepareTurnWorkspace(ctx, wt.TurnWorkspaceRequest{
		SessionID: "sess-clean-old", ProjectID: "proj-1", ProjectRoot: repo,
		FallbackCWD: repo, IsNewSession: true, WorktreeSelected: &sel,
	})
	if err != nil || !ws2.Created {
		t.Fatalf("PrepareTurnWorkspace sess-clean-old: %+v err=%v", ws2, err)
	}
	ws3, err := coord.PrepareTurnWorkspace(ctx, wt.TurnWorkspaceRequest{
		SessionID: "sess-clean-new", ProjectID: "proj-1", ProjectRoot: repo,
		FallbackCWD: repo, IsNewSession: true, WorktreeSelected: &sel,
	})
	if err != nil || !ws3.Created {
		t.Fatalf("PrepareTurnWorkspace sess-clean-new: %+v err=%v", ws3, err)
	}
	// 让 sess-clean-old 的更新时间早于 sess-clean-new，使 KeepLimit=1 时确定淘汰 sess-clean-old。
	if rec, ok, gErr := coord.Engine().Store().GetSession("sess-clean-old"); gErr == nil && ok {
		rec.CreatedAt = 1000
		rec.UpdatedAt = 1000
		_ = coord.Engine().Store().PutSession("sess-clean-old", rec)
	}
	activeSess["sess-merge"] = true

	// 4. status（cached & refreshed）以及失败记录错误保留
	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionStatus, "sess-merge", pluginapi.WorktreeStatusRequest{Refresh: true})
	if err != nil {
		t.Fatalf("status refresh: %v", err)
	}
	stResp = pluginapi.WorktreeStatusResponse{}
	if err := json.Unmarshal(raw, &stResp); err != nil || !stResp.HasActiveWorktree || stResp.Base != "main" || !stResp.Exists {
		t.Fatalf("unexpected active status: %+v err=%v", stResp, err)
	}

	// 写入失败记录，验证 Refresh: true 仍保留 Error，随后 remove(ClearErrorOnly) 清空。
	if err := coord.Engine().Store().PutSession("sess-err", wt.SessionRecord{
		Project: "proj-1", RepoRoot: repo, Error: "init hook failed", UpdatedAt: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatalf("PutSession err rec: %v", err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionStatus, "", pluginapi.WorktreeStatusRequest{
		SessionID: "sess-err", Refresh: true,
	})
	if err != nil {
		t.Fatalf("status error record: %v", err)
	}
	stResp = pluginapi.WorktreeStatusResponse{}
	if err := json.Unmarshal(raw, &stResp); err != nil || stResp.HasActiveWorktree || stResp.Error != "init hook failed" {
		t.Fatalf("expected preserved error record on refresh, got %+v err=%v", stResp, err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionRemove, "", pluginapi.WorktreeRemoveRequest{
		SessionID: "sess-err", ClearErrorOnly: true,
	})
	if err != nil {
		t.Fatalf("remove ClearErrorOnly: %v", err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionStatus, "", pluginapi.WorktreeStatusRequest{SessionID: "sess-err"})
	stResp = pluginapi.WorktreeStatusResponse{}
	if err != nil || json.Unmarshal(raw, &stResp) != nil || stResp.Error != "" {
		t.Fatalf("expected cleared error record, got %+v err=%v", stResp, err)
	}

	// 5. list
	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionList, "", pluginapi.WorktreeListRequest{Refresh: true})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var listResp pluginapi.WorktreeListResponse
	if err := json.Unmarshal(raw, &listResp); err != nil || len(listResp.Items) < 2 {
		t.Fatalf("unexpected list resp: %+v err=%v", listResp, err)
	}

	// 6. sync（运行中拒绝 -> 正常同步 -> 冲突 + Abort）
	runningMu.Lock()
	runningSess["sess-merge"] = true
	runningMu.Unlock()
	_, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionSync, "sess-merge", pluginapi.WorktreeSyncRequest{})
	assertSessErrCode(t, err, pluginapi.CodeBusy)
	_, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionMerge, "sess-merge", pluginapi.WorktreeMergeRequest{})
	assertSessErrCode(t, err, pluginapi.CodeBusy)
	runningMu.Lock()
	runningSess["sess-merge"] = false
	runningMu.Unlock()

	if err := os.WriteFile(filepath.Join(repo, "upstream.txt"), []byte("from-main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repo, "add", "upstream.txt")
	runGitCmd(t, repo, "commit", "-m", "main adds upstream")

	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionSync, "sess-merge", pluginapi.WorktreeSyncRequest{})
	if err != nil {
		t.Fatalf("sync normal: %v", err)
	}
	var syncResp pluginapi.WorktreeSyncResponse
	if err := json.Unmarshal(raw, &syncResp); err != nil || syncResp.AlreadyUpToDate || syncResp.Commits < 1 || syncResp.Conflicted {
		t.Fatalf("unexpected sync resp: %+v err=%v", syncResp, err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionSync, "sess-merge", pluginapi.WorktreeSyncRequest{})
	syncResp = pluginapi.WorktreeSyncResponse{}
	if err != nil || json.Unmarshal(raw, &syncResp) != nil || !syncResp.AlreadyUpToDate {
		t.Fatalf("expected AlreadyUpToDate on second sync, got %+v err=%v", syncResp, err)
	}

	// 制造 main 与 worktree 冲突并测试 sync Abort
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("main-conflict\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repo, "add", "README.md")
	runGitCmd(t, repo, "commit", "-m", "main edits README")
	if err := os.WriteFile(filepath.Join(ws1.CWD, "README.md"), []byte("wt-conflict\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, ws1.CWD, "add", "README.md")
	runGitCmd(t, ws1.CWD, "commit", "-m", "wt edits README")

	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionSync, "sess-merge", pluginapi.WorktreeSyncRequest{})
	if err != nil {
		t.Fatalf("sync conflict should return response with Conflicted=true, err=%v", err)
	}
	syncResp = pluginapi.WorktreeSyncResponse{}
	if err := json.Unmarshal(raw, &syncResp); err != nil || !syncResp.Conflicted || !slices.Contains(syncResp.ConflictFiles, "README.md") {
		t.Fatalf("expected conflict on README.md, got %+v err=%v", syncResp, err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionSync, "sess-merge", pluginapi.WorktreeSyncRequest{Abort: true})
	syncResp = pluginapi.WorktreeSyncResponse{}
	if err != nil || json.Unmarshal(raw, &syncResp) != nil || !syncResp.Aborted {
		t.Fatalf("expected sync abort success, got %+v err=%v", syncResp, err)
	}

	// 7. merge（在干净无冲突工作树上提交文件并合并回 main；未提交改动先被拒绝）
	wsMerge, err := coord.PrepareTurnWorkspace(ctx, wt.TurnWorkspaceRequest{
		SessionID: "sess-merge-clean", ProjectID: "proj-1", ProjectRoot: repo,
		FallbackCWD: repo, IsNewSession: true, WorktreeSelected: &sel,
	})
	if err != nil || !wsMerge.Created {
		t.Fatalf("PrepareTurnWorkspace sess-merge-clean: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsMerge.CWD, "feature.txt"), []byte("hello-feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionMerge, "sess-merge-clean", pluginapi.WorktreeMergeRequest{}); err == nil {
		t.Fatal("dirty worktree merge should fail")
	}
	runGitCmd(t, wsMerge.CWD, "add", "feature.txt")
	runGitCmd(t, wsMerge.CWD, "commit", "-m", "add feature")

	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionMerge, "sess-merge-clean", pluginapi.WorktreeMergeRequest{})
	if err != nil {
		t.Fatalf("merge clean worktree: %v", err)
	}
	var mergeResp pluginapi.WorktreeMergeResponse
	if err := json.Unmarshal(raw, &mergeResp); err != nil || mergeResp.Commits < 1 || mergeResp.BaseBranch != "main" {
		t.Fatalf("unexpected merge resp: %+v err=%v", mergeResp, err)
	}
	mergedContent, err := os.ReadFile(filepath.Join(repo, "feature.txt"))
	if err != nil || string(mergedContent) != "hello-feature\n" {
		t.Fatalf("expected merged feature.txt in main repo, got %q err=%v", mergedContent, err)
	}

	// 8. remove（RemoveSafe 拒绝脏工作树，Force 强制移除）
	if err := os.WriteFile(filepath.Join(ws1.CWD, "dirty.tmp"), []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionRemove, "sess-merge", pluginapi.WorktreeRemoveRequest{}); err == nil {
		t.Fatal("safe remove should reject dirty worktree")
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionRemove, "sess-merge", pluginapi.WorktreeRemoveRequest{Force: true})
	if err != nil {
		t.Fatalf("force remove: %v", err)
	}
	var remResp pluginapi.WorktreeRemoveResponse
	if err := json.Unmarshal(raw, &remResp); err != nil || !remResp.OK || !strings.HasPrefix(remResp.Branch, gitutil.DefaultWorktreeBranchPrefix) {
		t.Fatalf("unexpected remove resp: %+v err=%v", remResp, err)
	}

	// 9. clean（KeepLimit=1 且 sess-clean-old 为最旧的非活跃干净工作树，验证被自动清理）
	_, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionSaveConfig, "", pluginapi.WorktreeSaveConfigRequest{
		Config: pluginapi.WorktreeConfig{AutoClean: false, KeepLimit: 1},
	})
	if err != nil {
		t.Fatalf("save_config KeepLimit=1: %v", err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionClean, "", pluginapi.WorktreeCleanRequest{
		IgnoreAutoCleanFlag: true,
	})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	var cleanResp pluginapi.WorktreeCleanResponse
	if err := json.Unmarshal(raw, &cleanResp); err != nil || !slices.Contains(cleanResp.CleanedSessionIDs, "sess-clean-old") {
		t.Fatalf("expected sess-clean-old cleaned, got %+v err=%v", cleanResp, err)
	}
	if changeCalls.Load() == 0 {
		t.Fatal("expected OnChanged hook to fire on mutations")
	}

	// 未知动作、非法 ID 与未配置 capability 错误码校验
	_, err = invokeSess(t, router, caller, pluginapi.CapWorktree, "unknown_op", "", map[string]any{})
	assertSessErrCode(t, err, pluginapi.CodeInvalidArgument)
	_, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionSetProjectPick, "", pluginapi.WorktreeSetProjectPickRequest{ProjectID: "../bad"})
	assertSessErrCode(t, err, pluginapi.CodeInvalidArgument)

	unconfigured := capimpl.New(capimpl.Config{})
	RegisterAll(unconfigured, Deps{})
	_, err = invokeSess(t, unconfigured, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionGetConfig, "", map[string]any{})
	assertSessErrCode(t, err, pluginapi.CodeUnsupported)
}

type stubAlarmOps struct {
	mu     sync.Mutex
	alarms map[string]pluginapi.AlarmRecord
}

func (s *stubAlarmOps) SetAlarm(pluginID string, spec pluginapi.AlarmSpec) (pluginapi.AlarmSetResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.alarms == nil {
		s.alarms = map[string]pluginapi.AlarmRecord{}
	}
	rec := pluginapi.AlarmRecord{AlarmSpec: spec, NextRunAtUnixMs: 1700000000000}
	s.alarms[pluginID+":"+spec.ID] = rec
	return pluginapi.AlarmSetResponse{Alarm: rec, ServerNowUnixMs: 1700000000000}, nil
}

func (s *stubAlarmOps) GetAlarm(pluginID, id string) (pluginapi.AlarmGetResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.alarms[pluginID+":"+id]
	var ptr *pluginapi.AlarmRecord
	if ok {
		cp := rec
		ptr = &cp
	}
	return pluginapi.AlarmGetResponse{Found: ok, Alarm: ptr, ServerNowUnixMs: 1700000000000}, nil
}

func (s *stubAlarmOps) ListAlarms(pluginID string) (pluginapi.AlarmListResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var list []pluginapi.AlarmRecord
	prefix := pluginID + ":"
	for k, v := range s.alarms {
		if strings.HasPrefix(k, prefix) {
			list = append(list, v)
		}
	}
	return pluginapi.AlarmListResponse{Alarms: list, ServerNowUnixMs: 1700000000000}, nil
}

func (s *stubAlarmOps) ClearAlarms(pluginID, id string, all bool) (pluginapi.AlarmClearResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	if all {
		prefix := pluginID + ":"
		for k := range s.alarms {
			if strings.HasPrefix(k, prefix) {
				delete(s.alarms, k)
				removed++
			}
		}
	} else if _, ok := s.alarms[pluginID+":"+id]; ok {
		delete(s.alarms, pluginID+":"+id)
		removed = 1
	}
	return pluginapi.AlarmClearResponse{OK: true, Removed: removed}, nil
}

type stubNotifOps struct {
	mu    sync.Mutex
	items map[string]pluginapi.NotificationSpec
}

func (s *stubNotifOps) UpsertNotification(pluginID string, spec pluginapi.NotificationSpec) (pluginapi.NotificationUpsertResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items == nil {
		s.items = map[string]pluginapi.NotificationSpec{}
	}
	s.items[pluginID+":"+spec.ID] = spec
	return pluginapi.NotificationUpsertResponse{Notification: spec}, nil
}

func (s *stubNotifOps) RemoveNotification(pluginID, id string) (pluginapi.NotificationRemoveResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	if _, ok := s.items[pluginID+":"+id]; ok {
		delete(s.items, pluginID+":"+id)
		removed = 1
	}
	return pluginapi.NotificationRemoveResponse{OK: true, Removed: removed}, nil
}

func (s *stubNotifOps) ListNotifications(pluginID string) (pluginapi.NotificationListResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var list []pluginapi.NotificationSpec
	prefix := pluginID + ":"
	for k, v := range s.items {
		if strings.HasPrefix(k, prefix) {
			list = append(list, v)
		}
	}
	return pluginapi.NotificationListResponse{Notifications: list}, nil
}

func (s *stubNotifOps) ClearNotifications(pluginID string) (pluginapi.NotificationClearResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	prefix := pluginID + ":"
	for k := range s.items {
		if strings.HasPrefix(k, prefix) {
			delete(s.items, k)
			removed++
		}
	}
	return pluginapi.NotificationClearResponse{OK: true, Removed: removed}, nil
}

func TestCapAlarmsNotificationsAndSessionWakeupsRouting(t *testing.T) {
	alarmOps := &stubAlarmOps{}
	notifOps := &stubNotifOps{}
	fakeOps := &fakeSessionOps{}
	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{SessionOps: fakeOps, AlarmOps: alarmOps, NotificationOps: notifOps})
	caller := testWorktreeCollabCaller("com.plumeai.demo")

	// 1. alarms.manage 四动作：set / get / list / clear。
	raw, err := invokeSess(t, router, caller, pluginapi.CapAlarmsManage, pluginapi.AlarmActionSet, "", pluginapi.AlarmSetRequest{
		Alarm: pluginapi.AlarmSpec{ID: "daily-1", Kind: pluginapi.AlarmKindDaily, DailyTime: "09:30", MisfirePolicy: pluginapi.AlarmMisfireFireOnce},
	})
	if err != nil {
		t.Fatalf("alarms.manage set: %v", err)
	}
	var setResp pluginapi.AlarmSetResponse
	if err := json.Unmarshal(raw, &setResp); err != nil || setResp.Alarm.ID != "daily-1" {
		t.Fatalf("unexpected alarm set resp: %+v err=%v", setResp, err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapAlarmsManage, pluginapi.AlarmActionGet, "", pluginapi.AlarmGetRequest{ID: "daily-1"})
	var getResp pluginapi.AlarmGetResponse
	if err != nil || json.Unmarshal(raw, &getResp) != nil || !getResp.Found || getResp.Alarm == nil {
		t.Fatalf("unexpected alarm get resp: %+v err=%v", getResp, err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapAlarmsManage, pluginapi.AlarmActionList, "", map[string]any{})
	var listResp pluginapi.AlarmListResponse
	if err != nil || json.Unmarshal(raw, &listResp) != nil || len(listResp.Alarms) != 1 {
		t.Fatalf("unexpected alarm list resp: %+v err=%v", listResp, err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapAlarmsManage, pluginapi.AlarmActionClear, "", pluginapi.AlarmClearRequest{ID: "daily-1"})
	var clrResp pluginapi.AlarmClearResponse
	if err != nil || json.Unmarshal(raw, &clrResp) != nil || !clrResp.OK || clrResp.Removed != 1 {
		t.Fatalf("unexpected alarm clear resp: %+v err=%v", clrResp, err)
	}

	// 2. ui.notifications 四动作：upsert / list / remove / clear。
	raw, err = invokeSess(t, router, caller, pluginapi.CapUINotifications, pluginapi.NotificationActionUpsert, "", pluginapi.NotificationUpsertRequest{
		Notification: pluginapi.NotificationSpec{ID: "n-1", Title: "Alert", Tone: pluginapi.NotificationToneDanger, Unread: true},
	})
	if err != nil {
		t.Fatalf("ui.notifications upsert: %v", err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapUINotifications, pluginapi.NotificationActionList, "", map[string]any{})
	var nList pluginapi.NotificationListResponse
	if err != nil || json.Unmarshal(raw, &nList) != nil || len(nList.Notifications) != 1 {
		t.Fatalf("unexpected notif list resp: %+v err=%v", nList, err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapUINotifications, pluginapi.NotificationActionRemove, "", pluginapi.NotificationRemoveRequest{ID: "n-1"})
	var nRm pluginapi.NotificationRemoveResponse
	if err != nil || json.Unmarshal(raw, &nRm) != nil || !nRm.OK || nRm.Removed != 1 {
		t.Fatalf("unexpected notif remove resp: %+v err=%v", nRm, err)
	}
	_, _ = invokeSess(t, router, caller, pluginapi.CapUINotifications, pluginapi.NotificationActionUpsert, "", pluginapi.NotificationUpsertRequest{
		Notification: pluginapi.NotificationSpec{ID: "n-2", Title: "Alert 2", Unread: true},
	})
	raw, err = invokeSess(t, router, caller, pluginapi.CapUINotifications, pluginapi.NotificationActionClear, "", map[string]any{})
	var nClr pluginapi.NotificationClearResponse
	if err != nil || json.Unmarshal(raw, &nClr) != nil || !nClr.OK || nClr.Removed != 1 {
		t.Fatalf("unexpected notif clear resp: %+v err=%v", nClr, err)
	}

	// 3. 会话级 wakeups.schedule（list / schedule / cancel）保持原语义不回归。
	raw, err = invokeSess(t, router, caller, pluginapi.CapWakeupsSchedule, "schedule", "sess-legacy", map[string]any{
		"prompt": "check build", "delaySeconds": 60, "reason": "ci",
	})
	if err != nil {
		t.Fatalf("legacy wakeups.schedule schedule: %v", err)
	}
	var legSched struct {
		OK       bool       `json:"ok"`
		WakeupID string     `json:"wakeupId"`
		Wakeup   WakeupInfo `json:"wakeup"`
	}
	if err := json.Unmarshal(raw, &legSched); err != nil || !legSched.OK || legSched.WakeupID == "" {
		t.Fatalf("unexpected legacy schedule resp: %s err=%v", raw, err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapWakeupsSchedule, "list", "sess-legacy", map[string]any{})
	if err != nil {
		t.Fatalf("legacy wakeups.schedule list: %v", err)
	}
	var legList struct {
		SessionID string `json:"sessionId"`
		Wakeups   []any  `json:"wakeups"`
	}
	if err := json.Unmarshal(raw, &legList); err != nil || legList.SessionID != "sess-legacy" || len(legList.Wakeups) == 0 {
		t.Fatalf("unexpected legacy list resp: %s err=%v", raw, err)
	}
	if _, err := invokeSess(t, router, caller, pluginapi.CapWakeupsSchedule, "cancel", "sess-legacy", map[string]any{"wakeupId": legSched.WakeupID}); err != nil {
		t.Fatalf("legacy wakeups.schedule cancel: %v", err)
	}
}

func TestWorktreeMustFixStatusHooksStartupCleanDirtyPayload(t *testing.T) {
	ctx := context.Background()
	repo := initTestGitRepo(t)
	dataDir := t.TempDir()
	coord := wt.NewCoordinator(dataDir)

	ops := worktree.NewCoordinatorWorktreeOps(coord, worktree.CoordinatorWorktreeHooks{
		IsSessionRunning:  func(_ context.Context, sid string) bool { return sid == "s-active" },
		IsSessionArchived: func(_ context.Context, sid string) bool { return sid == "s-active" },
		ProjectNames:      func(_ context.Context) map[string]string { return map[string]string{"proj-custom": "Plume Core"} },
		ActiveSessionIDs:  func(_ context.Context) map[string]bool { return map[string]bool{"s-active": true} },
	})
	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{WorktreeOps: ops})
	caller := testWorktreeCollabCaller("plume.worktree")

	sel := true
	wsAct, err := coord.PrepareTurnWorkspace(ctx, wt.TurnWorkspaceRequest{
		SessionID: "s-active", ProjectID: "proj-custom", ProjectRoot: repo,
		FallbackCWD: repo, IsNewSession: true, WorktreeSelected: &sel,
	})
	if err != nil || !wsAct.Created {
		t.Fatalf("PrepareTurnWorkspace s-active: %+v err=%v", wsAct, err)
	}
	wsOrphan, err := coord.PrepareTurnWorkspace(ctx, wt.TurnWorkspaceRequest{
		SessionID: "s-orphan", ProjectID: "proj-custom", ProjectRoot: repo,
		FallbackCWD: repo, IsNewSession: true, WorktreeSelected: &sel,
	})
	if err != nil || !wsOrphan.Created {
		t.Fatalf("PrepareTurnWorkspace s-orphan: %+v err=%v", wsOrphan, err)
	}

	// 1. Status 回填 Running/Archived，List 回填自定义 ProjectName。
	raw, err := invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionStatus, "s-active", pluginapi.WorktreeStatusRequest{})
	if err != nil {
		t.Fatalf("status s-active: %v", err)
	}
	var stResp pluginapi.WorktreeStatusResponse
	if err := json.Unmarshal(raw, &stResp); err != nil || !stResp.Running || !stResp.Archived {
		t.Fatalf("expected Running=true Archived=true, got %+v err=%v", stResp, err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionList, "", pluginapi.WorktreeListRequest{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var listResp pluginapi.WorktreeListResponse
	if err := json.Unmarshal(raw, &listResp); err != nil || len(listResp.Items) < 2 {
		t.Fatalf("unexpected list resp: %+v err=%v", listResp, err)
	}
	foundName := false
	for _, it := range listResp.Items {
		if it.SessionID == "s-active" && it.ProjectName == "Plume Core" {
			foundName = true
		}
	}
	if !foundName {
		t.Fatalf("expected ProjectName=Plume Core in list items, got %+v", listResp.Items)
	}

	// 2. 脏工作树 Sync 返回结构化 UncommittedCount=2；Merge 返回带精确文件数的错误。
	if err := os.WriteFile(filepath.Join(wsOrphan.CWD, "d1.txt"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsOrphan.CWD, "d2.txt"), []byte("2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionSync, "s-orphan", pluginapi.WorktreeSyncRequest{})
	if err != nil {
		t.Fatalf("dirty sync should return structured response, got err=%v", err)
	}
	var syncResp pluginapi.WorktreeSyncResponse
	if err := json.Unmarshal(raw, &syncResp); err != nil || syncResp.UncommittedCount != 2 {
		t.Fatalf("expected structured UncommittedCount=2, got %+v err=%v", syncResp, err)
	}
	if _, err := invokeSess(t, router, caller, pluginapi.CapWorktree, pluginapi.WorktreeActionMerge, "s-orphan", pluginapi.WorktreeMergeRequest{}); err == nil || !strings.Contains(err.Error(), "(2 uncommitted files)") {
		t.Fatalf("dirty merge error should include exact uncommitted count, got %v", err)
	}

	// 3. 启动维护：传入真实 session.Store（仅含 s-kept），验证清理干净孤儿 s-dead-clean 且保留现存会话。
	sessStore, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("session.Open: %v", err)
	}
	t.Cleanup(func() { _ = sessStore.Close() })
	keptSess, err := sessStore.Create(ctx)
	if err != nil {
		t.Fatalf("Create kept session: %v", err)
	}
	wsKept, err := coord.PrepareTurnWorkspace(ctx, wt.TurnWorkspaceRequest{
		SessionID: keptSess.ID, ProjectID: "proj-custom", ProjectRoot: repo,
		FallbackCWD: repo, IsNewSession: true, WorktreeSelected: &sel,
	})
	if err != nil || !wsKept.Created {
		t.Fatalf("PrepareTurnWorkspace kept: %+v err=%v", wsKept, err)
	}
	wsCleanOrphan, err := coord.PrepareTurnWorkspace(ctx, wt.TurnWorkspaceRequest{
		SessionID: "s-dead-clean", ProjectID: "proj-custom", ProjectRoot: repo,
		FallbackCWD: repo, IsNewSession: true, WorktreeSelected: &sel,
	})
	if err != nil || !wsCleanOrphan.Created {
		t.Fatalf("PrepareTurnWorkspace s-dead-clean: %+v err=%v", wsCleanOrphan, err)
	}
	if _, err := worktree.StartupMaintainWorktrees(ctx, coord, sessStore); err != nil {
		t.Fatalf("StartupMaintainWorktrees: %v", err)
	}
	if _, ok := worktree.LookupWorktreeRecord(coord, "s-dead-clean"); ok {
		t.Fatal("StartupMaintainWorktrees should prune clean orphan session s-dead-clean")
	}
	if _, ok := worktree.LookupWorktreeRecord(coord, keptSess.ID); !ok {
		t.Fatalf("StartupMaintainWorktrees must keep existing session %s", keptSess.ID)
	}
}
