// environment_registry_lifecycle_test.go 验证环境注册表由界面宿主持有并独立于后台运行时，以及审查行增删行数渲染与增量刷新。
package overlays

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	envreg "plume/internal/app/desktop/overlays/environment"
	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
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
	app.Prefs.SetReduceMotion("on")
	app.Prefs.SetEnvironmentCard(&envview.Prefs{Open: true})
	app.MainWindow().EnvCard.SetDockedActive(true)

	app.SetGitStatusSnapshot(cwd, gitutil.Status{
		IsRepo:  true,
		Root:    cwd,
		Branch:  "dev",
		Changes: []gitutil.FileChange{{Path: "a.go"}, {Path: "b.go"}},
		Added:   15,
		Removed: 231,
	})

	host := &Host{
		Deps: Deps{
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

func TestEnvironmentToggleOverlaysAndNotifyFollowLiveLocale(t *testing.T) {
	cwd := "/repo/live-locale"
	sv := &state.SessionView{Id: "s-env-loc"}
	app := &state.App{
		CurrentID: "s-env-loc",
		Sessions:  []session.Summary{{ID: "s-env-loc", CWD: cwd}},
		Views:     map[string]*state.SessionView{"s-env-loc": sv},
	}
	app.Prefs.SetReduceMotion("on")
	app.Prefs.SetEnvironmentCard(&envview.Prefs{Open: false})
	mainWin := app.MainWindow()
	mainWin.EnvCard.SectionsMenu = true
	mainWin.EnvCard.UsePointAnchor = true
	mainWin.EnvCard.SectionsPoint = ui.Point{X: 120, Y: 120}
	mainWin.SetNotifyOpen(true)

	var seenNotifyLocales []string
	host := &Host{
		Deps: Deps{
			PluginSlotsHost: PluginSlotsHost{
				NotificationItems: func(m locales.Messages) []stateplugins.NotificationItem {
					seenNotifyLocales = append(seenNotifyLocales, m.Locale())
					return []stateplugins.NotificationItem{{
						ID:     "n-1",
						Title:  m.RailNotifications(),
						Unread: true,
					}}
				},
				EnvironmentSections: func(_ stateplugins.EnvironmentSectionReq, m locales.Messages) []envview.SectionSnapshot {
					return []envview.SectionSnapshot{{
						ID:         "plugin-sec",
						Place:      envview.PlaceOutput,
						Order:      50,
						Label:      m.EnvSectionJobs(),
						Attention:  m.EnvSectionJobs(),
						HasContent: true,
					}}
				},
			},
		},
	}

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	rootBuilds := 0
	var gotUnread int
	tt := ui.NewTester(func() {
		rootBuilds++
		theme.Bind(theme.StaticReader(pal))
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildEnvironmentToggle(app, host)
			BuildGlobalOverlaysLive(app, host, nil)
		})
	}, 720, 560)
	defer tt.Close()
	defer tt.SetLocale("")

	hasAccessName := func(want string) bool {
		for _, info := range tt.AccessAll() {
			if info.Name == want {
				return true
			}
		}
		return false
	}

	zh, en := locales.In("zh-Hans"), locales.In("en")
	tt.SetLocale("zh-Hans")
	tt.Frame()
	gotUnread = UnreadNotificationCount(app, host)
	if gotUnread != 1 {
		t.Fatalf("中文态未读通知数应为 1，got=%d", gotUnread)
	}
	if !hasAccessName(zh.EnvToggleLabel() + " · " + zh.EnvSectionJobs()) {
		t.Fatalf("中文态环境卡片开关提醒未拼接，all=%+v", tt.AccessAll())
	}
	if !hasAccessName(zh.RailNotifications()) {
		t.Fatalf("中文态通知菜单无障碍标题缺失，all=%+v", tt.AccessAll())
	}
	if !tt.HasText(zh.EnvSectionOpenIn()) {
		t.Fatalf("中文态已展开的环境卡片子菜单缺少词条 %q，texts=%v", zh.EnvSectionOpenIn(), tt.Texts())
	}

	seenNotifyLocales = nil
	tt.SetLocale("en")
	tt.Frame()
	gotUnread = UnreadNotificationCount(app, host)
	if gotUnread != 1 || len(seenNotifyLocales) == 0 || seenNotifyLocales[len(seenNotifyLocales)-1] != "en" {
		t.Fatalf("切至英文后 UnreadNotificationCount 应传递 en 语言包，got=%d locales=%v", gotUnread, seenNotifyLocales)
	}
	if !hasAccessName(en.EnvToggleLabel() + " · " + en.EnvSectionJobs()) {
		t.Fatalf("切至英文后环境卡片开关提醒未实时更新，all=%+v", tt.AccessAll())
	}
	if !hasAccessName(en.RailNotifications()) {
		t.Fatalf("切至英文后通知菜单无障碍标题未更新，all=%+v", tt.AccessAll())
	}
	if !tt.HasText(en.EnvSectionOpenIn()) {
		t.Fatalf("切至英文后已展开的环境卡片子菜单未更新为 %q，texts=%v", en.EnvSectionOpenIn(), tt.Texts())
	}

	if rootBuilds != 1 {
		t.Fatalf("切换语言不应重建根视图，rootBuilds=%d", rootBuilds)
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 || len(tt.OwnedWrites()) != 0 {
		t.Fatalf("切换语言后存在响应式异常，untracked=%v static=%v writes=%v", tt.Untracked(), tt.StaticEffects(), tt.OwnedWrites())
	}
}

func TestDockedEnvBandsRefreshFineGrained(t *testing.T) {
	t.Cleanup(kit.SetEditorsCacheForTest([]kit.DetectedEditor{{ID: "zed", Name: "Zed"}}))

	cwd := "/repo/env-bands"
	sv := &state.SessionView{Id: "s-bands"}
	app := &state.App{
		CurrentID: "s-bands",
		Sessions:  []session.Summary{{ID: "s-bands", CWD: cwd}},
		Views:     map[string]*state.SessionView{"s-bands": sv},
	}
	app.Prefs.SetReduceMotion("on")
	app.Prefs.SetPreferredEditor(kit.PreferredEditorReveal)
	app.Prefs.SetEnvironmentCard(&envview.Prefs{Open: true})
	app.MainWindow().EnvCard.SetDockedActive(true)

	app.SetGitStatusSnapshot(cwd, gitutil.Status{
		IsRepo:  true,
		Root:    cwd,
		Branch:  "main",
		Changes: []gitutil.FileChange{{Path: "a.go"}},
		Added:   3,
		Removed: 1,
	})

	host := &Host{
		Deps: Deps{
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
		},
	}

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Box().Style(s.Width(280), s.Height(560)).Children(func() {
			BuildEnvironmentCard(app, host, sv, 1200)
		})
	}, 320, 600)
	defer tt.Close()
	defer tt.SetLocale("")

	zh := locales.In("zh-Hans")
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText("+3") || !tt.HasText("−1") || !tt.HasText("main") || !tt.HasText(kit.PreferredEditorRevealLabel(zh)) {
		t.Fatalf("初始 5 Band 渲染内容缺失，texts=%v", tt.Texts())
	}

	// 1. 不触发任何全局浮层广播或会话消息信号：仅推送 GitRev 刷新 Quick 与 VCS。
	app.SetGitStatusSnapshot(cwd, gitutil.Status{
		IsRepo:  true,
		Root:    cwd,
		Branch:  "feat/env",
		Changes: []gitutil.FileChange{{Path: "a.go"}, {Path: "b.go"}},
		Added:   19,
		Removed: 4,
	})
	tt.Frame()
	if !tt.HasText("+19") || !tt.HasText("−4") || !tt.HasText("feat/env") {
		t.Fatalf("仅推送 GitRev 应刷新 Quick/VCS 分区，texts=%v", tt.Texts())
	}

	// 2. 仅更新 Prefs.PreferredEditor 刷新 Head。
	app.Prefs.SetPreferredEditor("zed")
	tt.Frame()
	if !tt.HasText(zh.EnvOpenInApp("Zed")) {
		t.Fatalf("更新 PreferredEditor 信号应刷新 Head 分区，texts=%v", tt.Texts())
	}

	// 3. 仅增量推进 RefsRev 刷新 Body 引用区。
	refMsg := &statetranscript.ChatMessage{
		Id:       1,
		Mine:     true,
		FileRefs: []llm.FileAttachment{{Name: "spec.md", Path: "/repo/env-bands/spec.md"}},
	}
	sv.Messages = append(sv.Messages, refMsg)
	sv.RecordEnvProjectionMessage(refMsg)
	tt.Frame()
	if !tt.HasText("spec.md") {
		t.Fatalf("增量推进 RefsRev 应刷新 Body 引用区，texts=%v", tt.Texts())
	}

	// 4. 仅增量推进 PlansRev 刷新 Body 已批准计划区。
	planRaw, err := json.Marshal(corewf.PlanDetails{
		Title:  "细粒度信号计划",
		Plan:   "# Plan",
		File:   "/repo/env-bands/plan.md",
		Status: "approved",
	})
	if err != nil {
		t.Fatal(err)
	}
	sv.RecordEnvProjectionApprovedPlan(&statetranscript.ToolCallEntry{
		Id:      "tc-plan-fg",
		Name:    "submit_plan",
		Details: planRaw,
	})
	tt.Frame()
	if !tt.HasText("细粒度信号计划") {
		t.Fatalf("增量推进 PlansRev 应刷新 Body 计划区，texts=%v", tt.Texts())
	}

	// 5. 仅增量推进 CompactionRev 刷新 Foot 压缩区。
	sv.CompactionRuns = append(sv.CompactionRuns, session.CompactionRun{ID: "cmp-1", Status: "done"})
	sv.SyncEnvCompactionCount()
	tt.Frame()
	compText := zh.EnvRegCompactionCount(1)
	if !tt.HasText(compText) {
		t.Fatalf("增量推进 CompactionRev 应刷新 Foot 压缩区，texts=%v", tt.Texts())
	}

	// 6. 仅经 Prefs.EnvironmentCard 隐藏 Foot 分区，其余分区不受影响。
	app.SetEnvironmentCardPrefs(envview.Prefs{
		Open:   true,
		Hidden: []string{string(envreg.SectionCompactions)},
	})
	tt.Frame()
	if tt.HasText(compText) {
		t.Fatalf("隐藏压缩区后不应继续展示 %q，texts=%v", compText, tt.Texts())
	}
	if !tt.HasText("spec.md") || !tt.HasText("细粒度信号计划") {
		t.Fatalf("隐藏压缩区不应影响 Body 既有内容，texts=%v", tt.Texts())
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 || len(tt.OwnedWrites()) != 0 {
		t.Fatalf("细粒度 EnvBand 响应式检查异常，untracked=%v static=%v writes=%v", tt.Untracked(), tt.StaticEffects(), tt.OwnedWrites())
	}
}

func TestRepoScriptsCacheBelongsToHostAndSurvivesRewire(t *testing.T) {
	root := t.TempDir()
	plumeDir := filepath.Join(root, ".plume")
	if err := os.MkdirAll(plumeDir, 0o755); err != nil {
		t.Fatalf("mkdir .plume: %v", err)
	}
	raw := `{"scripts":[{"id":"lint","name":"Repo Lint","command":"echo ok"}]}`
	if err := os.WriteFile(filepath.Join(plumeDir, "scripts.json"), []byte(raw), 0o600); err != nil {
		t.Fatalf("write scripts.json: %v", err)
	}

	dispatched := make(chan func(), 4)
	rt := state.NewRuntime(state.RuntimeOptions{
		Dispatch: func(fn func()) { dispatched <- fn },
	})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	app := &state.App{RT: rt}
	host := &Host{}

	var rev uint64
	tt := ui.NewTester(func() {
		ui.DynamicOn(host.RepoScriptsCache().Rev, func(v uint64) { rev = v })
	}, 120, 80)
	defer tt.Close()
	tt.Frame()
	if rev != 0 {
		t.Fatalf("初始修订号应为 0，got=%d", rev)
	}

	v := newView(app, host)
	if got := v.loadCachedImportableScripts(root, nil); len(got) != 0 {
		t.Fatalf("异步首次加载返回前应为空，got=%+v", got)
	}
	select {
	case fn := <-dispatched:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("等待异步仓库脚本扫描回主线程超时")
	}
	tt.Frame()

	cache := host.RepoScriptsCache()
	if len(cache.Scripts) != 1 || cache.Scripts[0].Name != "Repo Lint" || rev != 1 {
		t.Fatalf("Host 缓存应保存扫描结果并推进修订号：scripts=%+v rev=%d", cache.Scripts, rev)
	}

	origEnvReg := v.ensureEnvRegistry()
	// 重装配时仅替换 Deps，私有运行态指针与信号订阅必须原样保留。
	host.Deps = Deps{
		WatchArchivedClearConfirm: func() bool { return true },
	}
	if host.WatchArchivedClearConfirm == nil || !host.WatchArchivedClearConfirm() {
		t.Fatal("替换 Deps 后应生效新的依赖回调")
	}
	if host.RepoScriptsCache() != cache {
		t.Fatal("替换 Deps 后必须保留原 *RepoScriptsCacheState 指针")
	}
	if newView(app, host).ensureEnvRegistry() != origEnvReg {
		t.Fatal("替换 Deps 后必须保留原 *envreg.Registry 指针")
	}
	host.RepoScriptsCache().BumpRev()
	tt.Frame()
	if rev != 2 {
		t.Fatalf("重装配后推进修订号应继续唤醒原订阅者，got=%d", rev)
	}
}
