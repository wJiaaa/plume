// environment_registry_lifecycle_test.go 验证环境注册表由界面宿主持有并独立于后台运行时，以及审查行增删行数渲染与增量刷新。
package overlays

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	envreg "plume/internal/app/desktop/overlays/environment"
	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/ui/tokens/theme"
)

func TestEnvironmentRegistryBelongsToHostWithoutRuntime(t *testing.T) {
	app := &state.App{CurrentID: "session-target"}
	main := newView(app, nil)
	popout := newView(app, nil)
	mainRegistry := main.ensureEnvRegistry()
	popoutRegistry := popout.ensureEnvRegistry()
	if mainRegistry != main.ensureEnvRegistry() || mainRegistry == popoutRegistry {
		t.Fatal("注册表应由各自界面宿主持有并稳定复用")
	}
	mainRegistry.Unregister(envreg.SectionJobs)
	if len(mainRegistry.Providers())+1 != len(popoutRegistry.Providers()) {
		t.Fatal("一个宿主替换注册项不得影响另一个窗口")
	}
	// 公开入口允许省略 Host，且空后台运行时仍可渲染内置开关。
	tt := ui.NewTester(func() {
		BuildEnvironmentToggle(app, nil)
	}, 600, 400)
	defer tt.Close()
	tt.Frame()
	if !app.MainWindow().EnvCard.ToggleBtn.Valid() {
		t.Fatal("空 Host 与空 Runtime 应仍构建环境卡片开关")
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 || len(tt.OwnedWrites()) != 0 {
		t.Fatalf("空运行时渲染响应式检查异常，untracked=%v static=%v writes=%v", tt.Untracked(), tt.StaticEffects(), tt.OwnedWrites())
	}
}

func TestEnvironmentCardReviewDiffStatUpdatesOnLineCountChange(t *testing.T) {
	cwd := "/repo/demo"
	sv := &state.SessionView{Id: "s-diff"}
	app := &state.App{
		CurrentID: "s-diff",
		Sessions:  []session.Summary{{ID: "s-diff", CWD: cwd}},
		Views:     map[string]*state.SessionView{"s-diff": sv},
	}
	app.Prefs.ReduceMotion = "on"
	app.Prefs.EnvironmentCard = &envview.Prefs{Open: true}
	app.MainWindow().EnvCard.DockedActive = true

	app.SetGitStatusSnapshot(cwd, gitutil.Status{
		IsRepo:  true,
		Root:    cwd,
		Branch:  "dev",
		Changes: []gitutil.FileChange{{Path: "a.go"}, {Path: "b.go"}},
		Added:   15,
		Removed: 231,
	})

	host := &Host{
		PanelNavigationHost: PanelNavigationHost{
			OpenGitPanel: func() {},
		},
		EnvironmentOpsHost: EnvironmentOpsHost{
			PopulateEnvironmentGitHost: func(eh *envview.Host, dir string) {
				if st, ok := app.GitStatusFor(dir); ok {
					cp := st
					eh.GitRepoChecked = true
					eh.GitIsRepo = cp.IsRepo
					eh.GitStatus = &cp
				}
			},
		},
	}

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Box().Style(s.Width(260), s.Height(480)).Children(func() {
			BuildEnvironmentCard(app, host, sv, 1200)
		})
	}, 320, 520)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()
	for _, want := range []string{"审查", "+15", "−231", "2"} {
		if !tt.HasText(want) {
			t.Fatalf("停靠态环境卡片审查行缺少 %q，texts=%v", want, tt.Texts())
		}
	}

	// 文件数保持 2 个不变，仅增删行数变化时，Quick 分区签名必须失效并实时刷新 +N −M。
	app.SetGitStatusSnapshot(cwd, gitutil.Status{
		IsRepo:  true,
		Root:    cwd,
		Branch:  "dev",
		Changes: []gitutil.FileChange{{Path: "a.go"}, {Path: "b.go"}},
		Added:   42,
		Removed: 7,
	})
	app.Signals.Notify(kit.DomainOverlays)
	tt.Frame()
	for _, want := range []string{"+42", "−7", "2"} {
		if !tt.HasText(want) {
			t.Fatalf("同文件数下增删行数变化后审查行未更新 %q，texts=%v", want, tt.Texts())
		}
	}
	for _, stale := range []string{"+15", "−231"} {
		if tt.HasText(stale) {
			t.Fatalf("增删行数刷新后不应残留旧统计 %q，texts=%v", stale, tt.Texts())
		}
	}

	// 仅二进制/空文件变更（Added=0, Removed=0）时保留文件数胶囊且不渲染 +0 −0。
	app.SetGitStatusSnapshot(cwd, gitutil.Status{
		IsRepo:  true,
		Root:    cwd,
		Branch:  "dev",
		Changes: []gitutil.FileChange{{Path: "logo.png"}, {Path: "empty.txt"}},
		Added:   0,
		Removed: 0,
	})
	app.Signals.Notify(kit.DomainOverlays)
	tt.Frame()
	if !tt.HasText("2") {
		t.Fatalf("仅二进制/空文件变更时应保留右侧文件数胶囊，texts=%v", tt.Texts())
	}
	for _, unexpected := range []string{"+0", "−0", "+42", "−7"} {
		if tt.HasText(unexpected) {
			t.Fatalf("无文本行变更时不应展示 %q，texts=%v", unexpected, tt.Texts())
		}
	}

	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 || len(tt.OwnedWrites()) != 0 {
		t.Fatalf("环境卡片审查行响应式检查异常，untracked=%v static=%v writes=%v", tt.Untracked(), tt.StaticEffects(), tt.OwnedWrites())
	}
}
