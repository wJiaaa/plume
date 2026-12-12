// menu_revision_regression_test.go 回归工作树菜单和设置页的局部修订与域合批更新。
package worktree

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestWorktreeSettingsKeepsBatchedDomainVersions(t *testing.T) {
	a := &state.App{DataDir: t.TempDir(), Prefs: state.DefaultPreferences()}
	p := New(a, nil)
	p.settings.initialized = true
	p.ensureUISignals()
	p.settingsRev.Set(2)
	a.Signals.Signal(kit.DomainSettings).Set(4)
	var c *ui.Context
	tester := ui.NewTester(func() {
		c = ui.Current()
		theme.With(theme.Compute(false, theme.AccentBlue, 0.5), func() {
			p.BuildSettingsBody(locales.In("zh-Hans"))
		})
	}, 900, 720)
	t.Cleanup(tester.Close)
	tester.Frame()
	cfg := p.currentConfig()
	cfg.RootDir = t.TempDir()
	c.Post(func() {
		p.settings.keepFocused = true
		p.settings.keepDraft = "42"
		p.cfg.Store(&cfg)
		p.notifySettingsUI()
		p.notifySettingsUI()
		a.Signals.Notify(kit.DomainSettings)
	})
	tester.Frame()
	if p.settings.rootDraft != cfg.RootDir || p.settings.keepDraft != "42" {
		t.Fatalf("合批通知应更新根目录并保留正在编辑的数量，root=%q keep=%q", p.settings.rootDraft, p.settings.keepDraft)
	}
}

func TestWorktreeMenuKeepsBatchedDomainVersions(t *testing.T) {
	a := &state.App{Prefs: state.DefaultPreferences()}
	a.Prefs.ReduceMotion = "on"
	p := &Plugin{app: a, shellHost: &Host{}, composer: composerUIState{
		menuOpen: true, menuSessionID: "session", menuSlotKey: "slot",
		menuAnchors: map[string]*ui.Element{},
	}}
	p.ensureUISignals()
	p.notifyComposerUI()
	p.notifyComposerUI()
	a.Signals.Notify(kit.DomainPlugins, kit.DomainPlugins)
	snaps := map[string]sessionSnapshot{"session": {
		Record: wt.SessionRecord{Root: "/tmp/worktree", CWD: "/tmp/worktree", Branch: "plume/test", Base: "main"},
		Probe:  wt.ProbeStatus{Exists: true}, ProbedAt: time.Now(),
	}}
	p.snaps.Store(&snaps)
	var c *ui.Context
	tester := ui.NewTester(func() {
		c = ui.Current()
		theme.With(theme.Compute(false, theme.AccentBlue, 0.5), func() {
			ui.Box().Ref(p.menuAnchorFor("slot")).Style(s.Width(120), s.Height(28), s.Y(400))
			p.buildWorktreeMenuPopover(theme.Reader(), "slot", "session")
		})
	}, 800, 700)
	t.Cleanup(tester.Close)
	tester.Frame()
	c.Post(func() {
		p.composer.menuNote = &composerMenuNote{sessionID: "session", tone: "ok", text: "Worktree refresh completed"}
		p.notifyComposerUI()
		p.notifyComposerUI()
		a.Signals.Notify(kit.DomainPlugins)
	})
	tester.Frame()
	if !tester.HasText("Worktree refresh completed") {
		t.Fatalf("工作树局部版本 2→4、插件版本 4→7 后应刷新菜单结果，texts=%v", tester.Texts())
	}
	if got := tester.Untracked(); len(got) != 0 {
		t.Fatalf("存在未跟踪信号读取：%v", got)
	}
	if got := tester.OwnedWrites(); len(got) != 0 {
		t.Fatalf("存在构建期信号写入：%v", got)
	}
	if got := tester.StaticEffects(); len(got) != 0 {
		t.Fatalf("存在无依赖响应式副作用：%v", got)
	}
}
