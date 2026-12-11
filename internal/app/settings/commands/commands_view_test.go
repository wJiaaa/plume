package commands

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domaincmd "plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func testMessages() locales.Messages {
	return locales.In("zh-Hans")
}

func assertNoReactiveIssues(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现未追踪信号读取 Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现视图/绑定内写信号 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现静态无依赖副作用 StaticEffects: %v", se)
	}
}

func newViewTester(st *State, host *Host, dark bool) *ui.Tester {
	p := theme.Compute(dark, s.Hex("#339cff"), 0.5)
	p.Reduced = true
	m := testMessages()
	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.ScrollView().Key("test-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Key("test-root").Style(s.Width(s.Fill), s.Padding(24)).Children(func() {
				BuildPage(m, st, *host)
			})
		})
		ui.Overlay(func() {})
		BuildOverlays(m, st, *host)
	}, 900, 760)
	tester.SetDark(dark)
	return tester
}

func TestStateHelpersDeduplicateAndFallback(t *testing.T) {
	choices := DeduplicateProjects([]ProjectChoice{
		{Path: "/repo/shared", Name: "Web"},
		{Path: "/repo/solo", Name: "Solo"},
		{Path: "/repo/shared", Name: "API"},
		{Path: "   ", Name: "Ignored"},
	})
	if len(choices) != 2 {
		t.Fatalf("去重后项目数=%d，期望 2：%#v", len(choices), choices)
	}
	if choices[0].Path != "/repo/shared" || choices[0].Name != "Web / API" {
		t.Fatalf("首项去重结果=%#v，期望 /repo/shared -> Web / API", choices[0])
	}
	if choices[1].Path != "/repo/solo" || choices[1].Name != "Solo" {
		t.Fatalf("次项去重结果=%#v，期望 /repo/solo -> Solo", choices[1])
	}

	st := &State{ShownProject: "/repo/shared"}
	if got := st.ActiveProject(choices); got == nil || got.Name != "Web / API" {
		t.Fatalf("ActiveProject=%#v，期望 Web / API", got)
	}
	if got := st.ActiveCWD(choices); got != "/repo/shared" {
		t.Fatalf("ActiveCWD=%q，期望 /repo/shared", got)
	}
	if got := st.ActiveScope(choices); got != domaincmd.ScopeWorkspace {
		t.Fatalf("ActiveScope=%q，期望 workspace", got)
	}

	// 项目被移除后自动回落「个人」。
	st.ShownProject = "/repo/removed"
	if got := st.ActiveProject(choices); got != nil {
		t.Fatalf("已移除项目应回落 nil，实际=%#v", got)
	}
	if got := st.ActiveCWD(choices); got != "" {
		t.Fatalf("已移除项目 ActiveCWD=%q，期望空串", got)
	}
	if got := st.ActiveScope(choices); got != domaincmd.ScopeUser {
		t.Fatalf("已移除项目 ActiveScope=%q，期望 user", got)
	}

	st.ScopeMenuOpen = true
	if !st.HasChildOverlay() {
		t.Fatal("ScopeMenuOpen=true 时 HasChildOverlay 应为 true")
	}
	st.CloseTransient()
	if st.ScopeMenuOpen || st.HasChildOverlay() {
		t.Fatal("CloseTransient 应关闭 ScopeMenuOpen")
	}

	st.OpenCreate(domaincmd.ScopeWorkspace)
	if !st.Creating || !st.CreateFocus || st.CreateScope != domaincmd.ScopeWorkspace || !st.HasChildOverlay() {
		t.Fatalf("OpenCreate 后状态异常：%+v", st)
	}
	st.CloseTransient()
	if !st.Creating {
		t.Fatal("CloseTransient 不应关闭新建模态弹窗")
	}

	st.SetPending("/a.md", true)
	if !st.PendingPaths["/a.md"] {
		t.Fatal("SetPending(true) 未写入 PendingPaths")
	}
	st.SetPending("/a.md", false)
	if st.PendingPaths["/a.md"] {
		t.Fatal("SetPending(false) 未清理 PendingPaths")
	}
}

func TestEmptyStateAndOpenCreateDialog(t *testing.T) {
	m := testMessages()
	st := &State{
		Loaded: true,
		Dir:    "/home/user/.plume/commands",
	}
	host := &Host{
		DataDir: "/home/user/.plume",
		Reduced: true,
	}
	tester := newViewTester(st, host, false)
	tester.Frame()

	for _, want := range []string{m.CmdEmptyTitle(), m.CmdWhatIsIt(), m.CmdInstalled(), m.CmdNewCommand()} {
		if !tester.HasText(want) {
			t.Fatalf("空态页面缺少预期文案 %q，实际=%q", want, tester.Texts())
		}
	}

	if err := tester.Click(m.CmdNewCommand()); err != nil {
		t.Fatalf("点击新建命令按钮失败：%v", err)
	}
	tester.Frame()
	if !st.Creating {
		t.Fatal("点击新建命令按钮后应打开新建弹窗")
	}
	if !tester.HasText(m.CmdNameLabel()) || !tester.HasText(m.CmdCreateAndEdit()) {
		t.Fatalf("新建弹窗内容不完整：%q", tester.Texts())
	}
	wantPreview := filepath.Join(st.Dir, "….md")
	if !tester.HasText(wantPreview) {
		t.Fatalf("空输入时路径预览应包含 %q，实际=%q", wantPreview, tester.Texts())
	}
	assertNoReactiveIssues(t, tester)
}

func TestCreateDialogLiveValidationAndClaudeNonBlocking(t *testing.T) {
	m := testMessages()
	st := &State{
		Loaded: true,
		Dir:    "/home/user/.plume/commands",
		Result: domaincmd.LoadResult{
			Commands: []domaincmd.DiskCommand{
				{
					Name:   "deploy",
					Path:   "/home/user/.plume/commands/deploy.md",
					Scope:  domaincmd.ScopeUser,
					Origin: domaincmd.OriginPlume,
				},
				{
					Name:   "review",
					Path:   "/home/user/.claude/commands/review.md",
					Scope:  domaincmd.ScopeUser,
					Origin: domaincmd.OriginClaude,
				},
			},
		},
	}
	var createdName string
	var createdScope domaincmd.Scope
	var createdCWD string
	createCalls := 0
	host := &Host{
		Reduced: true,
		OnCreate: func(name string, scope domaincmd.Scope, cwd string) {
			createCalls++
			createdName = name
			createdScope = scope
			createdCWD = cwd
		},
	}

	st.OpenCreate(domaincmd.ScopeUser)
	tester := newViewTester(st, host, false)
	tester.Frame()

	// 1. 输入非法名 Bad_Name：显示非法提示，点击主按钮不得触发 OnCreate。
	tester.Type("Bad_Name")
	tester.Frame()
	if !tester.HasText(m.CmdNameInvalid()) {
		t.Fatalf("输入 Bad_Name 应显示非法提示 %q，实际=%q", m.CmdNameInvalid(), tester.Texts())
	}
	_ = tester.Click(m.CmdCreateAndEdit())
	tester.Frame()
	if createCalls != 0 {
		t.Fatalf("非法名时主按钮应禁用，实际触发 OnCreate %d 次", createCalls)
	}

	// 2. 输入已有 Plume 同名 deploy：显示重名提示且主按钮禁用。
	st.CreateName = "deploy"
	st.Notify()
	tester.Frame()
	if !tester.HasText(m.CmdNameTaken("deploy")) {
		t.Fatalf("已有 Plume 命令名应显示重名提示 %q，实际=%q", m.CmdNameTaken("deploy"), tester.Texts())
	}
	_ = tester.Click(m.CmdCreateAndEdit())
	tester.Frame()
	if createCalls != 0 {
		t.Fatalf("重名时主按钮应禁用，实际触发 OnCreate %d 次", createCalls)
	}

	// 3. 输入与 .claude 同名的 review：不挡新建，点击创建并编辑成功回调。
	st.CreateName = "review"
	st.Notify()
	tester.Frame()
	if tester.HasText(m.CmdNameTaken("review")) {
		t.Fatalf(".claude 同名命令不应阻挡新建：%q", tester.Texts())
	}
	wantPreview := filepath.Join(st.Dir, "review.md")
	if !tester.HasText(wantPreview) {
		t.Fatalf("路径预览应更新为 %q，实际=%q", wantPreview, tester.Texts())
	}
	if err := tester.Click(m.CmdCreateAndEdit()); err != nil {
		t.Fatalf("点击创建并编辑失败：%v", err)
	}
	tester.Frame()
	if createCalls != 1 || createdName != "review" || createdScope != domaincmd.ScopeUser || createdCWD != "" {
		t.Fatalf("OnCreate 参数不符：calls=%d name=%q scope=%q cwd=%q", createCalls, createdName, createdScope, createdCWD)
	}
	assertNoReactiveIssues(t, tester)
}

func TestProjectScopeSwitchAndCreateScopeToggle(t *testing.T) {
	m := testMessages()
	st := &State{
		Loaded: true,
		Dir:    "/data/commands",
	}
	var scopeChanges []string
	var createdName string
	var createdScope domaincmd.Scope
	var createdCWD string

	host := &Host{
		Projects: func() []ProjectChoice {
			return []ProjectChoice{
				{Path: "/work/alpha", Name: "Alpha"},
				{Path: "/work/alpha", Name: "AlphaUI"},
				{Path: "/work/beta", Name: "Beta"},
			}
		},
		Reduced: true,
		OnScopeChanged: func(cwd string) {
			scopeChanges = append(scopeChanges, cwd)
			if cwd != "" {
				st.ProjectDir = filepath.Join(cwd, ".plume", "commands")
			} else {
				st.ProjectDir = ""
			}
		},
		OnCreate: func(name string, scope domaincmd.Scope, cwd string) {
			createdName = name
			createdScope = scope
			createdCWD = cwd
		},
	}

	tester := newViewTester(st, host, false)
	tester.Frame()

	// 记录范围按钮坐标，验证真实 mousedown+mouseup 打开与再次点击关闭（不因 PressedOutside+OnClick 误重开）。
	scopeRect, ok := tester.Find(m.CmdProjectScope())
	if !ok {
		t.Fatal("找不到顶部项目范围按钮")
	}
	sx, sy := scopeRect.X+scopeRect.W/2, scopeRect.Y+scopeRect.H/2
	scopePt := ui.Point{X: sx, Y: sy}

	// 点击顶部范围按钮打开菜单，应看到去重后的 "Alpha / AlphaUI" 与 "Beta"。
	tester.Press(scopePt, 0)
	tester.Frame()
	tester.Release(scopePt)
	tester.Frame()
	if !st.ScopeMenuOpen {
		t.Fatal("点击范围按钮后 ScopeMenuOpen 应为 true")
	}
	if !tester.HasText("Alpha / AlphaUI") || !tester.HasText("Beta") {
		t.Fatalf("范围菜单未展示去重项目列表：%q", tester.Texts())
	}

	// 在范围按钮坐标再次 mousedown+mouseup 应关闭菜单而不是立刻重开。
	tester.Press(scopePt, 0)
	tester.Frame()
	tester.Release(scopePt)
	tester.Frame()
	if st.ScopeMenuOpen {
		t.Fatal("再次点击范围按钮应关闭范围菜单")
	}

	// 重新打开并切到合并项目 "Alpha / AlphaUI"。
	tester.Press(scopePt, 0)
	tester.Frame()
	tester.Release(scopePt)
	tester.Frame()
	if err := tester.Click("Alpha / AlphaUI"); err != nil {
		t.Fatalf("选择项目失败：%v", err)
	}
	tester.Frame()
	if st.ScopeMenuOpen || st.ShownProject != "/work/alpha" {
		t.Fatalf("切换项目后状态不符：open=%v shown=%q", st.ScopeMenuOpen, st.ShownProject)
	}
	if len(scopeChanges) != 1 || scopeChanges[0] != "/work/alpha" {
		t.Fatalf("OnScopeChanged 记录不符：%#v", scopeChanges)
	}

	// 打开新建弹窗，默认应落在项目作用域并显示 Segmented 切换器。
	if err := tester.Click(m.CmdNewCommand()); err != nil {
		t.Fatalf("打开新建弹窗失败：%v", err)
	}
	tester.Frame()
	projSegLabel := m.CmdScopeProjectNamed("Alpha / AlphaUI")
	if !tester.HasText(projSegLabel) || !tester.HasText(m.CmdScopeProjectDetail()) {
		t.Fatalf("项目态新建弹窗未显示项目分段与说明：%q", tester.Texts())
	}

	// 在新建框内切到「个人」，说明与路径预览应切至个人目录。
	if err := tester.Click(m.CmdSourcePersonal()); err != nil {
		t.Fatalf("在新建弹窗切换至个人作用域失败：%v", err)
	}
	tester.Frame()
	if st.CreateScope != domaincmd.ScopeUser {
		t.Fatalf("切换后 CreateScope=%q，期望 user", st.CreateScope)
	}
	if !tester.HasText(m.CmdScopePersonalDetail()) {
		t.Fatalf("切换至个人后未显示个人说明：%q", tester.Texts())
	}

	// 切回项目、输入命令名并按回车提交。
	if err := tester.Click(projSegLabel); err != nil {
		t.Fatalf("切回项目作用域失败：%v", err)
	}
	tester.Frame()
	st.CreateFocus = true
	st.Notify()
	tester.Frame()
	tester.Type("ship-release")
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	tester.Frame()

	if createdName != "ship-release" || createdScope != domaincmd.ScopeWorkspace || createdCWD != "/work/alpha" {
		t.Fatalf("回车提交 OnCreate 参数不符：name=%q scope=%q cwd=%q", createdName, createdScope, createdCWD)
	}
	assertNoReactiveIssues(t, tester)
}

func TestInstalledListOriginsActionsDiagnosticsAndBuiltins(t *testing.T) {
	m := testMessages()
	userPlume := domaincmd.DiskCommand{
		Name:         "daily",
		Description:  "生成今日工作汇报",
		ArgumentHint: "[date]",
		Path:         "/data/commands/daily.md",
		Scope:        domaincmd.ScopeUser,
		Origin:       domaincmd.OriginPlume,
	}
	userClaude := domaincmd.DiskCommand{
		Name:   "audit",
		Path:   "/home/.claude/commands/audit.md",
		Scope:  domaincmd.ScopeUser,
		Origin: domaincmd.OriginClaude,
	}
	wsPlume := domaincmd.DiskCommand{
		Name:        "release",
		Description: "发布项目版本",
		Path:        "/work/app/.plume/commands/release.md",
		Scope:       domaincmd.ScopeWorkspace,
		Origin:      domaincmd.OriginPlume,
	}
	wsClaude := domaincmd.DiskCommand{
		Name:        "lint",
		Description: "运行仓库静态检查",
		Path:        "/work/app/.claude/commands/lint.md",
		Scope:       domaincmd.ScopeWorkspace,
		Origin:      domaincmd.OriginClaude,
	}

	st := &State{
		Loaded: true,
		Dir:    "/data/commands",
		Result: domaincmd.LoadResult{
			Commands: []domaincmd.DiskCommand{userPlume, userClaude, wsPlume, wsClaude},
			Diagnostics: []domaincmd.Diagnostic{
				{Path: "/data/commands/bad_name.md", Problem: domaincmd.ProblemBadName, Detail: "Bad_Name"},
				{Path: "/home/.claude/commands/dup.md", Problem: domaincmd.ProblemShadowed, Detail: "/data/commands/dup.md"},
				{Path: userPlume.Path, Problem: domaincmd.ProblemUnclosed},
				{Path: userPlume.Path, Problem: domaincmd.ProblemBadDeliver, Detail: "later"},
			},
		},
	}

	var openedPath string
	var openedFolderScope domaincmd.Scope
	var openedFolderCWD string
	refreshed := 0
	var removedCmd domaincmd.DiskCommand
	removedCalls := 0

	host := &Host{
		Projects: func() []ProjectChoice { return []ProjectChoice{{Path: "/work/app", Name: "App"}} },
		Builtins: []BuiltinItem{
			{Name: "clear", Description: m.CmdClearDesc()},
			{Name: "commands", Description: m.CmdManageDesc()},
		},
		Reduced: true,
		OnRefresh: func() {
			refreshed++
		},
		OnOpenPath: func(path string) {
			openedPath = path
		},
		OnOpenFolder: func(scope domaincmd.Scope, cwd string) {
			openedFolderScope = scope
			openedFolderCWD = cwd
		},
		OnRemove: func(cmd domaincmd.DiskCommand, _ string) {
			removedCalls++
			removedCmd = cmd
		},
	}

	tester := newViewTester(st, host, true)
	tester.Frame()

	// 1. 诊断区正确分成「2 个命令没能加载」与「1 个命令需要留意」（同文件两条警告按唯一文件计数）。
	for _, want := range []string{
		m.CmdFailedToLoad(2),
		m.CmdWarnings(1),
		m.CmdDiagBadName("Bad_Name"),
		m.CmdDiagShadowed("/data/commands/dup.md"),
		m.CmdDiagUnclosed(),
		m.CmdDiagBadDeliver("later"),
	} {
		if !tester.HasText(want) {
			t.Fatalf("诊断区缺少 %q，实际=%q", want, tester.Texts())
		}
	}

	// 2. 个人视图仅显示个人命令与对应来源标签（个人、Claude · 个人），不混入项目命令。
	for _, want := range []string{
		"/daily [date]",
		"生成今日工作汇报",
		m.CmdSourcePersonal(),
		"/audit",
		userClaude.Path, // 无 description 时回退展示路径
		m.CmdSourceClaudePersonal(),
		m.CmdBuiltin(),
		"/clear",
		m.CmdClearDesc(),
		"/commands",
		m.CmdManageDesc(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("个人视图缺少 %q，实际=%q", want, tester.Texts())
		}
	}
	if tester.HasText("/release") || tester.HasText("/lint") {
		t.Fatalf("个人视图不应显示项目作用域命令：%q", tester.Texts())
	}

	// 3. 头部打开目录与刷新按钮。
	if err := tester.Click(m.CmdOpenPersonalDir()); err != nil {
		t.Fatalf("点击打开个人目录失败：%v", err)
	}
	if err := tester.Click(m.CmdRefresh()); err != nil {
		t.Fatalf("点击刷新失败：%v", err)
	}
	tester.Frame()
	if openedFolderScope != domaincmd.ScopeUser || openedFolderCWD != "" || refreshed != 1 {
		t.Fatalf("头部动作状态异常：scope=%q cwd=%q refreshed=%d", openedFolderScope, openedFolderCWD, refreshed)
	}

	// 4. 点击命令左侧区域触发 OnOpenPath。
	if err := tester.Click(m.CmdEditNamed("daily")); err != nil {
		t.Fatalf("点击编辑命令失败：%v", err)
	}
	tester.Frame()
	if openedPath != userPlume.Path {
		t.Fatalf("OnOpenPath=%q，期望 %q", openedPath, userPlume.Path)
	}

	// 5. Pending 禁用删除按钮时不得弹出删除确认框。
	st.SetPending(userPlume.Path, true)
	tester.Frame()
	_ = tester.Click(m.CmdDeleteNamed("daily"))
	tester.Frame()
	if st.DeleteTarget != nil {
		t.Fatal("Pending 状态的命令点击删除按钮不应弹出确认框")
	}
	st.SetPending(userPlume.Path, false)
	tester.Frame()

	// 6. 点击删除按钮弹确认框且不误触编辑；确认后触发 OnRemove 并关闭弹窗。
	openedPath = ""
	if err := tester.Click(m.CmdDeleteNamed("daily")); err != nil {
		t.Fatalf("点击删除按钮失败：%v", err)
	}
	tester.Frame()
	if openedPath != "" {
		t.Fatalf("点击删除按钮不应误触 OnOpenPath：%q", openedPath)
	}
	if st.DeleteTarget == nil || st.DeleteTarget.Name != "daily" {
		t.Fatalf("DeleteTarget 异常：%#v", st.DeleteTarget)
	}
	wantDetail := deleteDetailText(m)
	if !tester.HasText(m.CmdDeleteConfirm("daily")) || !tester.HasText(wantDetail) {
		t.Fatalf("删除确认弹窗缺少标题或系统说明（os=%s）：%q", runtime.GOOS, tester.Texts())
	}
	if err := tester.Click(m.CommonDelete()); err != nil {
		t.Fatalf("点击确认删除按钮失败：%v", err)
	}
	tester.Frame()
	if st.DeleteTarget != nil || removedCalls != 1 || removedCmd.Path != userPlume.Path {
		t.Fatalf("删除确认回调异常：target=%v calls=%d cmd=%+v", st.DeleteTarget, removedCalls, removedCmd)
	}

	// 7. 切到项目视图验证「项目」「Claude · 项目」来源标签与项目目录按钮。
	st.ShownProject = "/work/app"
	st.ProjectDir = "/work/app/.plume/commands"
	st.Notify()
	tester.Frame()
	for _, want := range []string{
		"/release",
		m.CmdSourceProject(),
		"/lint",
		m.CmdSourceClaudeProject(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("项目视图缺少 %q，实际=%q", want, tester.Texts())
		}
	}
	if !strings.Contains(strings.Join(tester.Texts(), "\n"), "/clear") {
		t.Fatal("切到项目视图后内置命令区仍应可见")
	}
	if err := tester.Click(m.CmdOpenProjectDir()); err != nil {
		t.Fatalf("点击打开项目目录失败：%v", err)
	}
	tester.Frame()
	if openedFolderScope != domaincmd.ScopeWorkspace || openedFolderCWD != "/work/app" {
		t.Fatalf("项目目录回调不符：scope=%q cwd=%q", openedFolderScope, openedFolderCWD)
	}
	assertNoReactiveIssues(t, tester)
}
