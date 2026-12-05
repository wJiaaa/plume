// worktree_plugin_test.go 测试 plume.worktree 内置插件的生命周期、Bus 回调、设置页交互、工作树签菜单与 Diff 评论发送。
package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/session"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/core/workspace/project"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func initPluginTestRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "demo-repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v 失败：%v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("add", "a.txt")
	run("commit", "-m", "init")
	return dir
}

func TestPlugin_PrepareAndSendDiffComments(t *testing.T) {
	repo := initPluginTestRepo(t)
	dataDir := t.TempDir()

	var (
		mu          sync.Mutex
		initCalled  bool
		initReq     corescripts.WorktreeInitRequest
		mainFocused int
		submitted   []string
	)

	a := &state.App{
		DataDir:   dataDir,
		CurrentID: "sess12345678",
		Projects:  []project.Project{{ID: "p1", Name: "Demo", Path: repo}},
		Sessions:  []session.Summary{{ID: "sess12345678", ProjectID: "p1", CWD: repo}},
		HostBridgeState: state.HostBridgeState{
			Update:          func(fn func()) { fn() },
			FocusMainWindow: func() { mainFocused++ },
		},
	}
	a.Prefs.SetWorktreeForProject("p1", true)
	a.Bus.RunWorktreeInit = func(_ context.Context, req corescripts.WorktreeInitRequest) (corescripts.WorktreeInitOutcome, error) {
		mu.Lock()
		initCalled = true
		initReq = req
		mu.Unlock()
		return corescripts.WorktreeInitOutcome{}, nil
	}
	a.Bus.SubmitComposer = func(raw string, _ bool, _ func(string)) {
		submitted = append(submitted, raw)
	}

	pl := New(a)
	if err := pl.Activate(nil); err != nil {
		t.Fatal(err)
	}
	pl.WireBus(a)

	// 1. 首条发送前建树：应创建工作树、更新会话 CWD、触发 Bus.RunWorktreeInit。
	newCWD, err := a.Bus.PrepareSessionWorktreeBeforeSend("sess12345678", "p1", repo)
	if err != nil || newCWD == "" || newCWD == repo {
		t.Fatalf("应创建隔离工作树并返回新 CWD：cwd=%q err=%v", newCWD, err)
	}
	if a.Sessions[0].CWD != newCWD {
		t.Fatalf("会话摘要 CWD 应已同步为新工作树：got=%q want=%q", a.Sessions[0].CWD, newCWD)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		done := initCalled
		mu.Unlock()
		if done {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	if !initCalled || initReq.WorktreePath != newCWD {
		t.Fatalf("建树后应联动 RunWorktreeInit 驱动 SetupBar：called=%v req=%+v", initCalled, initReq)
	}
	mu.Unlock()

	// 2. 侧栏热路径 Mark 应命中并返回分支名。
	br, detached, conflict, ok := a.Bus.SessionWorktreeMark("sess12345678")
	if !ok || !strings.HasPrefix(br, wt.BranchPrefix) || detached || conflict {
		t.Fatalf("SessionWorktreeMark 状态异常：br=%q detached=%v conflict=%v ok=%v", br, detached, conflict, ok)
	}

	// 3. 修改文件后删除警告应列出未提交文件。
	if err := os.WriteFile(filepath.Join(newCWD, "dirty.go"), []byte("package x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	uncommitted, _, warnBranch, warnOK := a.Bus.WorktreeDeleteWarning("sess12345678")
	if !warnOK || len(uncommitted) == 0 || warnBranch != br {
		t.Fatalf("WorktreeDeleteWarning 应返回未提交文件：ok=%v files=%v br=%q", warnOK, uncommitted, warnBranch)
	}

	// 4. SendDiffCommentsToAgent：空框直发 + 弹出窗转主窗。
	a.Bus.SendDiffCommentsToAgent("sess12345678", "(1) `a.txt:1`\n改一下", true)
	if mainFocused != 1 || len(submitted) != 1 || !strings.Contains(submitted[0], "a.txt:1") {
		t.Fatalf("空框+弹出窗应聚焦主窗并直发：focused=%d submitted=%v", mainFocused, submitted)
	}

	// 5. 输入框有草稿时应追加而不直发。
	a.Input = "已有草稿"
	a.Bus.SendDiffCommentsToAgent("sess12345678", "(1) `b.txt:2`\n补充建议", false)
	if len(submitted) != 1 || !strings.Contains(a.Input, "已有草稿") || !strings.Contains(a.Input, "b.txt:2") {
		t.Fatalf("有草稿时应追加到输入框：input=%q submitted=%v", a.Input, submitted)
	}

	// 6. 订阅删除事件应强制删树与分支。
	pl.OnSessionEvent(stateplugins.SessionEvent{Kind: stateplugins.EventSessionDeleted, SessionID: "sess12345678", Deleted: true})
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, _, exists := a.Bus.SessionWorktreeMark("sess12345678"); !exists {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(newCWD); err == nil {
		t.Fatal("删除会话事件后工作树目录应已强制移除")
	}
}

func TestPlugin_ComposerBarSettingsAndModals(t *testing.T) {
	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "s-err",
		HostBridgeState: state.HostBridgeState{
			Update: func(fn func()) { fn() },
		},
	}
	pl := New(a)
	if err := pl.Activate(nil); err != nil {
		t.Fatal(err)
	}
	errRec := wt.SessionRecord{
		Project: "p1",
		CWD:     "/tmp/demo",
		Error:   "fatal: invalid reference: broken-branch",
	}
	_ = pl.engine.Store().PutSession("s-err", errRec)
	pl.setRecordSnapshot("s-err", errRec, nil)

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		pl.BuildWorktreeComposerBar(c, p, "s-err")
	}, 640, 480)
	tester.Frame()

	// 点击建树失败琥珀提醒应展开包含 git 原话的模态弹窗。
	if err := tester.Click(locales.WtCreateFailedBanner()); err != nil {
		t.Fatalf("应展示建树失败常驻琥珀提醒：%v (texts=%v)", err, tester.Texts())
	}
	tester.Frame()
	if !strings.Contains(strings.Join(tester.Texts(), "\n"), "invalid reference: broken-branch") {
		t.Fatalf("失败详情弹窗应展示完整 git 原话，实际=%v", tester.Texts())
	}

	// 验证设置页与删除确认浮层（写入 sessions.json 走真实 ListManaged 路径）。
	wtRec := wt.SessionRecord{Project: "p1", Root: "/tmp/wt-1", Branch: "plume/session-11112222", Base: "main"}
	_ = pl.engine.Store().PutSession("s-1", wtRec)
	pl.mu.Lock()
	pl.managed = []wt.ManagedWorktree{{
		SessionID: "s-1",
		Record:    wtRec,
		Probe:     wt.ProbeStatus{Exists: true, Dirty: true, Uncommitted: []string{"x.go"}, UnmergedCount: 2},
	}}
	pl.mu.Unlock()
	pl.uiMu.Lock()
	pl.settings.initialized = true
	pl.settings.keepDraft = "15"
	pl.uiMu.Unlock()

	setTester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		m := locales.In(c.Locale())
		pl.BuildSettingsBody(c, p, m)
		pl.BuildSettingsOverlays(c, p, m)
	}, 720, 680)
	setTester.Frame()
	if err := setTester.Click(locales.WtSettingsDeleteConfirmTitle()); err != nil {
		t.Fatalf("设置页列表应渲染删除按钮：%v (texts=%v)", err, setTester.Texts())
	}
	setTester.Frame()
	if !pl.HasSettingsOverlay() {
		t.Fatal("点击删除按钮后 HasSettingsOverlay 应为 true")
	}
	joined := strings.Join(setTester.Texts(), "\n")
	if !strings.Contains(joined, "plume/session-11112222") {
		t.Fatalf("删除确认弹窗应展示分支名，实际=%s", joined)
	}
}
