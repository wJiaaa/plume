package turnhost

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"

	panelterminal "plume/internal/app/panel/terminal"
	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/tools"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/filechanges"
	corescripts "plume/internal/core/workspace/project/scripts"
)

func TestHasActiveBackgroundWorkForUndoDetectsRunningScriptAndSameCWD(t *testing.T) {
	dir := t.TempDir()
	a := &state.App{
		Sessions: []session.Summary{
			{ID: "s-1", CWD: dir},
			{ID: "s-2", CWD: dir},
		},
		AgentRuntime: state.AgentRuntimeState{
			RunningScripts: map[string]*envview.RunningScriptInfo{
				"s-2": {ScriptID: "dev", Name: "dev", JobID: "tab-1"},
			},
		},
	}
	if !hasActiveBackgroundWorkForUndo(a, "s-1", dir) {
		t.Fatal("同目录下其他会话运行项目托管脚本时应判定存在写冲突风险")
	}
	if !hasActiveBackgroundWorkForUndo(a, "s-2", t.TempDir()) {
		t.Fatal("当前会话自身运行项目托管脚本时应判定存在写冲突风险")
	}
	cwds := RunningCWDs(a, "s-1")
	if !filechanges.HasOverlappingRunningSession(dir, cwds) {
		t.Fatalf("RunningCWDs 应包含运行中项目脚本的工作目录，实际=%v", cwds)
	}

	delete(a.AgentRuntime.RunningScripts, "s-2")
	if hasActiveBackgroundWorkForUndo(a, "s-1", dir) {
		t.Fatal("停止托管脚本后不应再拦截交付撤销")
	}
}

type stubScriptTermExec struct {
	stopped []string
	started []string
}

func (s *stubScriptTermExec) Run(_ context.Context, opts bgjobs.TerminalRunOptions) (bgjobs.TerminalRunResult, error) {
	s.started = append(s.started, opts.Title)
	return bgjobs.TerminalRunResult{TabID: "tab-new"}, nil
}
func (s *stubScriptTermExec) Reveal(string, string)     {}
func (s *stubScriptTermExec) CloseByTag(string, string) {}
func (s *stubScriptTermExec) StopTabImmediate(sessionID, tabID string) error {
	s.stopped = append(s.stopped, sessionID+":"+tabID)
	return nil
}
func (s *stubScriptTermExec) RunFromUIWithExit(_ context.Context, opts bgjobs.TerminalRunOptions, _ func(string, int)) (bgjobs.TerminalRunResult, error) {
	s.started = append(s.started, opts.Title)
	return bgjobs.TerminalRunResult{TabID: "tab-" + opts.Title}, nil
}

func TestRunProjectScriptStopsPreviousRunningScriptBeforeLaunchingNext(t *testing.T) {
	dir := t.TempDir()
	store := corescripts.NewStore(dir)
	if err := store.SetForProject("proj-1", []corescripts.ProjectScript{
		{ID: "dev", Name: "dev", Command: "echo dev"},
		{ID: "test", Name: "test", Command: "echo test"},
	}, ""); err != nil {
		t.Fatal(err)
	}
	execStub := &stubScriptTermExec{}
	a := &state.App{
		Sessions: []session.Summary{{ID: "s-1", ProjectID: "proj-1", CWD: dir}},
		AgentRuntime: state.AgentRuntimeState{
			RunningScripts: map[string]*envview.RunningScriptInfo{
				"s-1": {ScriptID: "dev", Name: "dev", JobID: "tab-old-dev"},
			},
		},
		RT: &state.Runtime{
			Ext: &state.ExtensionHub{
				Scripts:  store,
				TermExec: execStub,
			},
		},
	}

	RunProjectScript(a, nil, "s-1", "proj-1", dir, "test")

	if len(execStub.stopped) != 1 || execStub.stopped[0] != "s-1:tab-old-dev" {
		t.Fatalf("切换新脚本前必须先停止旧运行中脚本，stopped=%v", execStub.stopped)
	}
	if len(execStub.started) != 1 || execStub.started[0] != "test" {
		t.Fatalf("应启动新选中的 test 脚本，started=%v", execStub.started)
	}
	cur := a.AgentRuntime.RunningScripts["s-1"]
	if cur == nil || cur.ScriptID != "test" || cur.JobID != "tab-test" {
		t.Fatalf("RunningScripts 应更新为新脚本信息，actual=%+v", cur)
	}
}

type blockingTestConn struct {
	closed chan struct{}
}

func (c *blockingTestConn) Read(_ []byte) (int, error)  { <-c.closed; return 0, os.ErrClosed }
func (c *blockingTestConn) Write(p []byte) (int, error) { return len(p), nil }
func (c *blockingTestConn) Close() error {
	select {
	case <-c.closed:
	default:
		close(c.closed)
	}
	return nil
}

func TestRunProjectScriptReusedIdleTerminalReleasesRunningScriptsOnShellIdle(t *testing.T) {
	dir := t.TempDir()
	store := corescripts.NewStore(dir)
	if err := store.SetForProject("proj-1", []corescripts.ProjectScript{
		{ID: "check", Name: "check", Command: "echo ok", StopOnArchive: false},
	}, ""); err != nil {
		t.Fatal(err)
	}

	uiQueue := make(chan func(), 32)
	drainUI := func() {
		for {
			select {
			case fn := <-uiQueue:
				fn()
			default:
				return
			}
		}
	}

	rt := state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) { uiQueue <- fn }})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{
		RT:        rt,
		CurrentID: "s-1",
		Sessions:  []session.Summary{{ID: "s-1", ProjectID: "proj-1", CWD: dir}},
		AgentRuntime: state.AgentRuntimeState{
			RunningScripts: map[string]*envview.RunningScriptInfo{},
		},
	}

	var tabIDs []int
	var liveTerm *terminal.Terminal
	termHost := &panelterminal.Host{
		Deps: panelterminal.Deps{
			NewTerminal: func(opts terminal.Options) (*terminal.Terminal, error) {
				opts.Conn = &blockingTestConn{closed: make(chan struct{})}
				opts.ShellIntegration = false
				inst, err := terminal.New(opts)
				if err == nil {
					liveTerm = inst
				}
				return inst, err
			},
			SessionTerminalTabIDs: func(string) []int { return append([]int(nil), tabIDs...) },
			OnPersistNeeded:       func(int) {},
		},
	}
	t.Cleanup(func() {
		leaf := panelterminal.NewLeaf(a, termHost)
		for _, id := range tabIDs {
			leaf.Dispose(id)
		}
	})

	// 预先打开一个普通交互空闲终端并回报 OSC 133 Idle。
	ref := statewf.PanelTabRef{
		ID:    1,
		Kind:  "terminal",
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "s-1"},
	}
	tabIDs = []int{1}
	panelterminal.StartTab(a, termHost, ref, dir)
	if liveTerm == nil {
		t.Fatal("预期创建交互测试终端")
	}
	liveTerm.Feed([]byte("\x1b]133;A\a\x1b]133;B\a"))
	drainUI()

	termExec := panelterminal.NewExecutor(a, termHost)
	termExec.SetOnTabExit(func(sessionID, tabID string, _ int) {
		clearRunningScriptForTab(a, sessionID, tabID)
	})
	rt.Ext.Scripts = store
	rt.Ext.TermExec = termExec

	// 运行非 StopOnArchive 脚本（ReuseIdle=true）：应复用 tab 1 并登记 RunningScripts["s-1"]。
	RunProjectScript(a, nil, "s-1", "proj-1", dir, "check")
	drainUI()
	if got := a.AgentRuntime.RunningScripts["s-1"]; got == nil || got.ScriptID != "check" {
		t.Fatalf("脚本启动后应登记 RunningScripts，got=%+v", got)
	}

	// 交互 Shell 跑完脚本从 Running 转回 Idle（终端进程未退出）：必须准确释放 RunningScripts["s-1"]。
	liveTerm.Feed([]byte("\x1b]133;C\a"))
	drainUI()
	if a.AgentRuntime.RunningScripts["s-1"] == nil {
		t.Fatal("脚本运行期间不应提前释放 RunningScripts")
	}
	liveTerm.Feed([]byte("\x1b]133;D;0\a\x1b]133;A\a"))
	drainUI()
	if got := a.AgentRuntime.RunningScripts["s-1"]; got != nil {
		t.Fatalf("复用交互终端从 Running 转 Idle 后必须释放 RunningScripts，仍残留 %+v", got)
	}
}

func TestRefreshWorkspaceAfterDiskChangeForwardsPopoutSyncCallback(t *testing.T) {
	repoA := t.TempDir()
	a := &state.App{CurrentID: "s-cur"}

	// SyncPopoutPanelsForCWD 为 nil 时必须安全返回、不 panic。
	RefreshWorkspaceAfterDiskChange(a, &Host{}, repoA, "")

	var gotScopes []string
	h := &Host{WorkspaceOps: WorkspaceOps{
		SyncPopoutPanelsForCWD: func(cleanScope string) {
			gotScopes = append(gotScopes, cleanScope)
		},
	}}
	RefreshWorkspaceAfterDiskChange(a, h, repoA, "")

	if len(gotScopes) != 1 || gotScopes[0] != canonicalWorkspaceDir(repoA) {
		t.Fatalf("磁盘变更刷新应将规范化工作区路径透传给 SyncPopoutPanelsForCWD，got=%v want=%q", gotScopes, canonicalWorkspaceDir(repoA))
	}
}

func TestPersistSessionChatWorkspaceOnTouch(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	// 1. 正常散聊非空临时工作区：经 SetChatWorkspaceIfEmpty 持久化并经 ApplyPersistedChatWorkspace 通知侧栏与面板。
	// 因为 ValidateChatWorkspaceRoot 禁止聊天工作区根目录与 dataDir 重叠，所以使用独立的 t.TempDir()。
	chatRoot := t.TempDir()
	loose, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Loose Chat"})
	if err != nil {
		t.Fatal(err)
	}
	chatDir, err := workspace.ChatWorkspaceDir(chatRoot, dataDir, loose.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(chatDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chatDir, "out.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}

	doneCh := make(chan struct{}, 4)
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir: dataDir,
		Store:   store,
		Dispatch: func(fn func()) {
			fn()
			select {
			case doneCh <- struct{}{}:
			default:
			}
		},
	})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{
		RT:       rt,
		DataDir:  dataDir,
		Prefs:    prefs.NewStore(prefs.Preferences{ChatWorkspaceRoot: chatRoot}),
		Sessions: []session.Summary{loose},
	}
	sidebarBefore := a.SidebarSignals().PeekSessions()
	frameBefore := a.PanelSignals().FrameRev.Peek()

	persistSessionChatWorkspaceOnTouch(a, loose.ID, chatDir)
	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("等待散聊工作区持久化回流超时")
	}
	rt.FlushDB()

	gotSum, ok := a.FindSession(loose.ID)
	if !ok || gotSum.CWD != chatDir {
		t.Fatalf("成功落库后应通过 ApplyPersistedChatWorkspace 更新 CWD: got=%+v want=%q", gotSum, chatDir)
	}
	if a.SidebarSignals().PeekSessions() == sidebarBefore || a.PanelSignals().FrameRev.Peek() == frameBefore {
		t.Fatal("成功更新散聊 CWD 后应通知 SidebarSignals().SessionsRev 与 PanelSignals().FrameRev")
	}
	if persisted, err := store.Get(ctx, loose.ID); err != nil || persisted.CWD != chatDir {
		t.Fatalf("SQLite 应持久化 CWD=%q，got=%+v err=%v", chatDir, persisted, err)
	}

	// 2. 数据库中已被移入项目（条件不成立）：绝不向 UI 写入虚假 CWD，也不误发刷新通知。
	moved, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Moved Concurrently"})
	if err != nil {
		t.Fatal(err)
	}
	movedChatDir, err := workspace.ChatWorkspaceDir(chatRoot, dataDir, moved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(movedChatDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(movedChatDir, "a.txt"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.MoveToProject(ctx, moved.ID, "proj-1", filepath.Join(dataDir, "proj-1")); err != nil {
		t.Fatal(err)
	}
	a.InsertSessionSummary(moved, 0)
	sbBefore2 := a.SidebarSignals().PeekSessions()
	persistSessionChatWorkspaceOnTouch(a, moved.ID, movedChatDir)
	rt.WaitTurns()
	rt.FlushDB()
	if cur, ok := a.FindSession(moved.ID); !ok || cur.CWD != "" {
		t.Fatalf("条件更新被拒时不得发布虚假 CWD: %+v", cur)
	}
	if a.SidebarSignals().PeekSessions() != sbBefore2 {
		t.Fatal("未发生实际持久化更新时不得误发侧栏刷新")
	}

	// 3. ReadDir 失败（目标路径是普通文件而非目录）：上报错误提示且绝不发布虚假 CWD。
	badSess, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Bad Dir"})
	if err != nil {
		t.Fatal(err)
	}
	badFile, err := workspace.ChatWorkspaceDir(chatRoot, dataDir, badSess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(badFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badFile, []byte("not-a-dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.InsertSessionSummary(badSess, 0)
	toastsBefore := len(a.PendingToasts)
	persistSessionChatWorkspaceOnTouch(a, badSess.ID, badFile)
	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("等待 ReadDir 错误回流超时")
	}
	if cur, _ := a.FindSession(badSess.ID); cur.CWD != "" {
		t.Fatalf("ReadDir 失败不得发布虚假 CWD: %+v", cur)
	}
	if len(a.PendingToasts) <= toastsBefore {
		t.Fatal("ReadDir 真实错误应上报错误 Toast")
	}
}

func TestDeliveryUndoInvalidatesReadStateAndQueuesOneShotReminder(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	cwd := t.TempDir()
	sid := "sess-delivery-undo-remind"
	t.Cleanup(func() { ClearDeliveryUndoReminder(sid) })

	fileA := filepath.Join(cwd, "note.txt")
	if err := os.WriteFile(fileA, []byte("v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := filechanges.NewManager(dataDir)
	before := "v1\n"
	if err := os.WriteFile(fileA, []byte("v2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ref := mgr.RecordAfterToolWrite(sid, cwd, fileA, &before, nil, "v2\n", "")
	if ref == nil || len(ref.IDs) == 0 {
		t.Fatalf("expected recorded change ref, got %+v", ref)
	}

	// 记录会话已读快照（落盘到 dataDir/read-files/）。
	tools.MarkFileRead(dataDir, sid, fileA, false, true)
	canonA := workspace.Canonical(fileA)
	readFilesDir := filepath.Join(dataDir, "read-files")
	hasPersistedRead := func() bool {
		entries, err := os.ReadDir(readFilesDir)
		if err != nil {
			return false
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(readFilesDir, e.Name()))
			if err != nil {
				continue
			}
			var m map[string]json.RawMessage
			if json.Unmarshal(raw, &m) == nil {
				if _, ok := m[canonA]; ok {
					return true
				}
			}
		}
		return false
	}
	if !hasPersistedRead() {
		t.Fatal("前置 MarkFileRead 应已将 note.txt 写入持久化 read-files 快照")
	}

	// 注册一次性交付撤销提醒 BeforePromptSubmit 钩子。
	reg := agent.NewRegistry()
	RegisterDeliveryUndoReminderHook(reg)
	kern := agent.NewKernel(nil, reg)

	origMsg := &statetranscript.ChatMessage{Id: 1, Mine: true, Text: "保留历史消息", Done: true}
	view := &state.SessionView{Id: sid, Messages: []*statetranscript.ChatMessage{origMsg}}
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{
		RT:       rt,
		DataDir:  dataDir,
		Sessions: []session.Summary{{ID: sid, CWD: cwd}},
		Views:    map[string]*state.SessionView{sid: view},
	}
	a.AgentRuntime.Workflow.FileChanges = mgr
	a.AgentRuntime.Workflow.UndoConfirm = &statewf.DeliveryUndoConfirm{
		SessionID: sid,
		CWD:       cwd,
		TurnKey:   "turn-undo-1",
		ChangeIDs: ref.IDs,
	}
	ExecuteDeliveryUndo(a, nil)

	// 1. 磁盘文件已还原为 v1。
	gotDisk, err := os.ReadFile(fileA)
	if err != nil || string(gotDisk) != "v1\n" {
		t.Fatalf("交付撤销后文件应还原为 v1，got=%q err=%v", string(gotDisk), err)
	}
	// 2. 持久化与内存读状态均已失效（重启恢复后同样必须重读）。
	if hasPersistedRead() {
		t.Fatal("交付撤销后持久化 read-files 缓存必须清除已还原路径")
	}
	// 3. BeforePromptSubmit 钩子首轮一次性注入 <workspace_undo_notice>，次轮为空，且不改写对话历史消息。
	firstCtx, _, firstBlocked := kern.RunBeforePromptSubmit(ctx, &agent.TurnRequest{SessionID: sid, Text: "继续修改"}, approval.PermissionAuto)
	if firstBlocked || !strings.Contains(firstCtx, "<workspace_undo_notice>") || !strings.Contains(firstCtx, "note.txt") {
		t.Fatalf("首轮 BeforePromptSubmit 应一次性注入撤销提醒，got=%q blocked=%v", firstCtx, firstBlocked)
	}
	secondCtx, _, secondBlocked := kern.RunBeforePromptSubmit(ctx, &agent.TurnRequest{SessionID: sid, Text: "下一轮"}, approval.PermissionAuto)
	if secondBlocked || secondCtx != "" {
		t.Fatalf("次轮 BeforePromptSubmit 不得重复注入撤销提醒，got=%q blocked=%v", secondCtx, secondBlocked)
	}
	if len(view.Messages) != 1 || view.Messages[0].Text != "保留历史消息" {
		t.Fatalf("交付撤销提醒绝不得改写历史消息流，got=%+v", view.Messages)
	}

	// 4. 连文件撤回（ExecuteRevertWithFiles）还原磁盘后同样使已读快照失效。
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	revSess, err := store.CreateWithOptions(ctx, session.CreateOptions{CWD: cwd, Title: "Revert Test"})
	if err != nil {
		t.Fatal(err)
	}
	_ = store.Append(ctx, revSess.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "改 note.txt"}}})
	if err := os.WriteFile(fileA, []byte("v3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ref2 := mgr.RecordAfterToolWrite(revSess.ID, cwd, fileA, &before, nil, "v3\n", "")
	tools.MarkFileRead(dataDir, revSess.ID, fileA, false, true)
	revRT := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: store})
	t.Cleanup(func() { revRT.Close(time.Second, nil, nil) })
	revView := &state.SessionView{Id: revSess.ID, Messages: []*statetranscript.ChatMessage{{Id: 1, Seq: 0, Mine: true, Text: "改 note.txt"}}}
	revApp := &state.App{
		RT:        revRT,
		DataDir:   dataDir,
		CurrentID: revSess.ID,
		Sessions:  []session.Summary{revSess},
		Views:     map[string]*state.SessionView{revSess.ID: revView},
	}
	revApp.AgentRuntime.Workflow.FileChanges = mgr
	revApp.AgentRuntime.Workflow.RevertModal = &statewf.RevertWithFilesState{
		SessionID: revSess.ID,
		CWD:       cwd,
		Seq:       0,
		ChangeIDs: ref2.IDs,
	}
	ExecuteRevertWithFiles(revApp, nil, true, nil)
	if gotDisk2, err := os.ReadFile(fileA); err != nil || string(gotDisk2) != "v1\n" {
		t.Fatalf("连文件撤回后文件应还原为 v1，got=%q err=%v", string(gotDisk2), err)
	}
	if hasPersistedRead() {
		t.Fatal("连文件撤回后必须同步清理被还原文件的已读快照")
	}
}
