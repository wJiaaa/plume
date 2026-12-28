// settings_test.go 覆盖本体工作树设置页的配置加载/乐观合批保存、聚焦草稿保护、工作区信号刷新、
// 删除/清理阻塞确认弹窗（锁定目标与脏树拦截）以及 HasChildOverlay/ResetOverlays 契约。
package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func initTestGitRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=PlumeTest",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=PlumeTest",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "initial")
	return repo
}

func mountSettingsPage(t *testing.T, st *State, host Host) *ui.Tester {
	t.Helper()
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildPage(st, host)
		})
	}, 900, 760)
	t.Cleanup(func() {
		tt.SetLocale("")
		tt.Close()
	})
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()
	return tt
}

func clickAccessNth(t *testing.T, tt *ui.Tester, name string, nth int) {
	t.Helper()
	seen := 0
	for _, info := range tt.AccessAll() {
		if info.Name == name {
			if seen == nth {
				tt.ClickAt(info.Bounds.Center())
				return
			}
			seen++
		}
	}
	t.Fatalf("access node %q #%d not found; access=%+v", name, nth, tt.AccessAll())
}

func TestWorktreeSettingsConfigSaveAndDraftProtection(t *testing.T) {
	dataDir := t.TempDir()
	coord := wt.NewCoordinator(dataDir)
	if err := coord.SaveConfig(wt.Config{RootDir: "/tmp/wt-init", FetchFirst: false, AutoClean: true, KeepLimit: 12}); err != nil {
		t.Fatal(err)
	}

	wsRev := ui.NewSignal[uint64](0)
	mutated := 0
	st := NewState()
	tt := mountSettingsPage(t, st, Host{
		Worktree:          coord,
		WatchWorkspaceRev: wsRev.Get,
		OnMutated:         func(string) { mutated++ },
		PickRootDir: func(done func(string, error)) {
			done("/tmp/wt-picked", nil)
		},
	})

	if st.active == nil {
		t.Fatal("settingsViewState should bind to State.active")
	}
	if got := st.active.rootSig.Peek(); got != "/tmp/wt-init" {
		t.Fatalf("initial rootDir=%q, want /tmp/wt-init", got)
	}
	if got := st.active.keepSig.Peek(); got != "12" {
		t.Fatalf("initial keepLimit=%q, want 12", got)
	}

	// 聚焦输入草稿期间，外部工作区修订刷新不得覆盖用户正在编辑的文本。
	st.active.rootFocused = true
	st.active.rootSig.Set("/tmp/user-typing")
	wsRev.Set(wsRev.Peek() + 1)
	tt.Frame()
	if got := st.active.rootSig.Peek(); got != "/tmp/user-typing" {
		t.Fatalf("focused draft was overwritten: got %q", got)
	}
	st.active.rootFocused = false

	m := locales.In("zh-Hans")
	if err := tt.Click(m.WtSettingsFetchLabel()); err != nil {
		t.Fatalf("click fetch switch: %v", err)
	}
	if err := tt.Click("+"); err != nil {
		t.Fatalf("click keep inc: %v", err)
	}
	if err := tt.Click(m.WtSettingsRootChoose()); err != nil {
		t.Fatalf("click root choose: %v", err)
	}
	tt.Frame()

	cfg, err := coord.Config()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.FetchFirst || cfg.KeepLimit != 13 || cfg.RootDir != "/tmp/wt-picked" {
		t.Fatalf("persisted config mismatch: %+v", cfg)
	}
	if mutated == 0 {
		t.Fatal("expected OnMutated callback fired after saving config")
	}
	if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("reactive violations: untracked=%v static=%v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestWorktreeSettingsListDeleteDirtyGuardAndCleanModal(t *testing.T) {
	repo := initTestGitRepo(t)
	dataDir := t.TempDir()
	coord := wt.NewCoordinator(dataDir)
	ctx := context.Background()

	cleanRes, err := coord.PrepareTurnWorkspace(ctx, wt.TurnWorkspaceRequest{
		SessionID:        "s-clean",
		ProjectID:        "p-demo",
		ProjectRoot:      repo,
		FallbackCWD:      repo,
		IsNewSession:     true,
		WorktreeSelected: func() *bool { v := true; return &v }(),
	})
	if err != nil || !cleanRes.Created {
		t.Fatalf("prepare clean worktree failed: res=%+v err=%v", cleanRes, err)
	}
	dirtyRes, err := coord.PrepareTurnWorkspace(ctx, wt.TurnWorkspaceRequest{
		SessionID:        "s-dirty",
		ProjectID:        "p-demo",
		ProjectRoot:      repo,
		FallbackCWD:      repo,
		IsNewSession:     true,
		WorktreeSelected: func() *bool { v := true; return &v }(),
	})
	if err != nil || !dirtyRes.Created {
		t.Fatalf("prepare dirty worktree failed: res=%+v err=%v", dirtyRes, err)
	}
	if err := os.WriteFile(filepath.Join(dirtyRes.CWD, "dirty.txt"), []byte("uncommitted"), 0o644); err != nil {
		t.Fatal(err)
	}

	var revealed []string
	var toasts []string
	st := NewState()
	tt := mountSettingsPage(t, st, Host{
		Worktree:         coord,
		ProjectNames:     func() map[string]string { return map[string]string{"p-demo": "DemoRepo"} },
		ActiveSessionIDs: func(context.Context) map[string]bool { return map[string]bool{} },
		IsSessionRunning: func(context.Context, string) bool { return false },
		RevealRoot: func(sid string) error {
			revealed = append(revealed, sid)
			return nil
		},
		NotifyToast: func(level, title, _ string) {
			toasts = append(toasts, level+":"+title)
		},
	})

	if !tt.HasText("DemoRepo") {
		t.Fatalf("expected project display name rendered, texts=%v", tt.Texts())
	}
	if ui.Untrack(st.HasChildOverlay) {
		t.Fatal("initial HasChildOverlay should be false")
	}

	// 找到两行在列表中的实际顺序。
	cleanIdx, dirtyIdx := -1, -1
	for i, it := range st.active.items {
		switch it.SessionID {
		case "s-clean":
			cleanIdx = i
		case "s-dirty":
			dirtyIdx = i
		}
	}
	if cleanIdx < 0 || dirtyIdx < 0 {
		t.Fatalf("expected both s-clean and s-dirty in items: %+v", st.active.items)
	}

	m := locales.In("zh-Hans")
	// 1. 点击 s-clean 定位目录按钮应传入目标会话 ID。
	clickAccessNth(t, tt, revealMenuLabel(), cleanIdx)
	if len(revealed) != 1 || revealed[0] != "s-clean" {
		t.Fatalf("reveal calls=%v, want [s-clean]", revealed)
	}

	// 2. 点击脏树删除：打开确认框，HasChildOverlay 为真，但确认删除按钮被脏树保护禁用，点击不删除工作树。
	clickAccessNth(t, tt, m.WtSettingsDeleteConfirmTitle(), dirtyIdx)
	tt.Frame()
	if !ui.Untrack(st.HasChildOverlay) {
		t.Fatal("HasChildOverlay should be true when delete dialog is open")
	}
	_ = tt.Click(m.CommonDelete())
	tt.Frame()
	if !coord.HasActiveWorktree("s-dirty") {
		t.Fatal("dirty worktree must NOT be deleted from safe delete modal")
	}
	st.ResetOverlays()
	tt.Frame()
	if ui.Untrack(st.HasChildOverlay) {
		t.Fatal("ResetOverlays must close delete confirm modal")
	}

	// 3. 点击干净树删除并确认：应真实移除工作树并推送成功 Toast。
	clickAccessNth(t, tt, m.WtSettingsDeleteConfirmTitle(), cleanIdx)
	tt.Frame()
	if err := tt.Click(m.CommonDelete()); err != nil {
		t.Fatalf("confirm clean delete: %v", err)
	}
	tt.Frame()
	if coord.HasActiveWorktree("s-clean") {
		t.Fatal("clean worktree should be removed after confirming modal")
	}
	if len(toasts) == 0 || !strings.HasPrefix(toasts[len(toasts)-1], "success:") {
		t.Fatalf("expected success toast after removal, toasts=%v", toasts)
	}

	// 4. 点击立即清理弹窗并确认：应跳过脏树并推送清理完成 Toast。
	if err := tt.Click(m.WtSettingsCleanNow()); err != nil {
		t.Fatalf("click clean now: %v", err)
	}
	tt.Frame()
	if !ui.Untrack(st.HasChildOverlay) {
		t.Fatal("HasChildOverlay should be true when clean dialog is open")
	}
	// 弹窗确认按钮与页面按钮同名，最后一个匹配的即弹窗主按钮。
	var cleanBtns []ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Name == m.WtSettingsCleanNow() {
			cleanBtns = append(cleanBtns, info)
		}
	}
	if len(cleanBtns) < 2 {
		t.Fatalf("expected clean modal confirm button, found=%d", len(cleanBtns))
	}
	tt.ClickAt(cleanBtns[len(cleanBtns)-1].Bounds.Center())
	tt.Frame()
	if ui.Untrack(st.HasChildOverlay) {
		t.Fatal("clean dialog should close after confirming")
	}
	if !coord.HasActiveWorktree("s-dirty") {
		t.Fatal("manual clean must skip dirty worktree")
	}
	if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("reactive violations: untracked=%v static=%v", tt.Untracked(), tt.StaticEffects())
	}
}
