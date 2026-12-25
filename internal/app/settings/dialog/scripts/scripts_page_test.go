// scripts_page_test.go 无头测试项目脚本设置页：作用域切换、继承/覆写重置二次确认、.plume/scripts.json 导入去重与红框错误、480px 弹窗 FocusBind 真失焦与等待条。
package scripts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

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

func TestScriptsSettingsImportDedupeInvalidRedBannerAndResetConfirm(t *testing.T) {
	dataDir := t.TempDir()
	projRoot := t.TempDir()
	store := corescripts.NewStore(dataDir)
	if err := store.SetGlobal([]corescripts.ProjectScript{
		{ID: "dev", Name: "Dev Server", Command: "pnpm dev", Icon: corescripts.IconPlay},
	}, ""); err != nil {
		t.Fatalf("初始化全局脚本失败：%v", err)
	}

	st := &statediag.ScriptsSettingsState{}
	host := Host{
		Store:   store,
		Reduced: true,
		Projects: []statediag.ProjectChoice{
			{ID: "p1", Name: "Plume App", RootPath: projRoot},
		},
	}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		BuildPage(st, host)
		BuildOverlays(st, host)
	}, 840, 760)

	// 1. 初始在全局默认作用域；切换至项目作用域「Plume App」，初始应显示继承提示条。
	tester.Frame()
	st.SelectProject("p1")
	Notify(st)
	tester.Frame()
	if _, ok := tester.Find("当前继承全局默认脚本；编辑或添加后将为该项目保存独立配置。"); !ok {
		t.Fatalf("未覆写项目应展示继承说明条，texts=%v", tester.Texts())
	}

	// 2. 写入格式损坏的 .plume/scripts.json -> 点击导入按钮 -> 顶部必须出现红框解析失败错误，且不改写脚本。
	plumeDir := filepath.Join(projRoot, ".plume")
	if err := os.MkdirAll(plumeDir, 0o755); err != nil {
		t.Fatalf("创建 .plume 目录失败：%v", err)
	}
	repoFile := filepath.Join(plumeDir, "scripts.json")
	if err := os.WriteFile(repoFile, []byte(`{ broken json`), 0o600); err != nil {
		t.Fatalf("写入非法 scripts.json 失败：%v", err)
	}
	if err := tester.Click("从 .plume/scripts.json 导入"); err != nil {
		t.Fatalf("点击导入按钮失败：%v", err)
	}
	tester.Frame()
	if st.Import.Error == "" || st.Import.Status != corescripts.RepoScriptsInvalid {
		t.Fatalf("损坏 JSON 应置红框错误态，got=%+v", st.Import)
	}
	if _, ok := tester.Find(".plume/scripts.json 解析失败"); !ok {
		t.Fatalf("界面顶部应渲染红框错误标题，texts=%v", tester.Texts())
	}

	// 3. 写入合法 .plume/scripts.json：含 1 条名称大小写重复、1 条命令原文重复、1 条全新脚本 -> 导入仅增 1 条并跳过 2 条，且绝不自动运行。
	validJSON := `{
		"scripts": [
			{"name": "dev server", "command": "npm run dev", "icon": "play"},
			{"name": "Alias Dev", "command": "pnpm dev", "icon": "debug"},
			{"name": "Run Tests", "command": "go test ./...", "icon": "test"}
		]
	}`
	if err := os.WriteFile(repoFile, []byte(validJSON), 0o600); err != nil {
		t.Fatalf("写入合法 scripts.json 失败：%v", err)
	}
	if err := tester.Click("从 .plume/scripts.json 导入"); err != nil {
		t.Fatalf("再次点击导入失败：%v", err)
	}
	tester.Frame()
	if st.Import.Error != "" || st.Import.LastImportedCount != 1 || st.Import.LastSkippedCount != 2 {
		t.Fatalf("双向去重导入计数异常：got=%+v", st.Import)
	}
	eff, overridden := store.EffectiveForProject("p1")
	if !overridden || len(eff) != 2 || eff[1].Name != "Run Tests" {
		t.Fatalf("导入后应固化项目覆写并仅新增 Run Tests：overridden=%v list=%+v", overridden, eff)
	}

	// 4. 排序：点击 Run Tests 的上移按钮将其挪到首位。
	if err := tester.Click("上移 Run Tests"); err != nil {
		t.Fatalf("点击上移按钮失败：%v", err)
	}
	tester.Frame()
	eff, _ = store.EffectiveForProject("p1")
	if eff[0].Name != "Run Tests" {
		t.Fatalf("上移后首位应为 Run Tests，got=%+v", eff)
	}

	// 5. 点击「重置为全局默认」弹出二次确认 -> 确认后移除项目覆写恢复继承全局。
	if err := tester.Click("重置为全局默认"); err != nil {
		t.Fatalf("点击重置按钮失败：%v", err)
	}
	tester.Frame()
	if !st.ConfirmReset {
		t.Fatal("点击重置按钮应进入二次确认态")
	}
	if err := tester.Click("重置"); err != nil {
		t.Fatalf("点击确认重置按钮失败：%v", err)
	}
	tester.Frame()
	eff, overridden = store.EffectiveForProject("p1")
	if overridden || len(eff) != 1 || eff[0].Name != "Dev Server" {
		t.Fatalf("重置后应恢复继承全局默认：overridden=%v list=%+v", overridden, eff)
	}
	assertNoReactiveIssues(t, tester)
}

func TestScriptEditorDialogFocusBindAndSetupStatusBar(t *testing.T) {
	store := corescripts.NewStore(t.TempDir())
	st := &statediag.ScriptsSettingsState{}
	host := Host{Store: store, Reduced: true}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	var openedSess, openedTab string
	t0 := time.Date(2026, 12, 4, 19, 0, 0, 0, time.UTC)
	bar := &statediag.SetupStatusBar{
		OnOpenTerminal: func(sid, tab string) {
			openedSess, openedTab = sid, tab
		},
	}
	bar.ApplyFromCore(corescripts.SetupBarState{
		Active:     true,
		SessionID:  "s-wt",
		ScriptName: "Install Deps",
		TabID:      "term-3",
	}, t0)

	isNameFocused := func() bool {
		return st.Editor.NameHandle.Valid() && ui.Untrack(st.Editor.NameHandle.Focused)
	}

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		BuildSetupStatusBar(bar, Icons{}, t0.Add(12*time.Second))
		BuildPage(st, host)
		BuildOverlays(st, host)
	}, 840, 760)

	// 1. 验证工作树等待条显示运行中脚本名、12s 耗时与「查看终端」回调，推进 1 秒后走到 13s。
	tester.Frame()
	if _, ok := tester.Find("12s"); !ok {
		t.Fatalf("等待条应显示 12s 耗时，texts=%v", tester.Texts())
	}
	tester.Advance(time.Second)
	tester.Frame()
	if _, ok := tester.Find("13s"); !ok {
		t.Fatalf("等待条 1 秒后应更新为 13s，texts=%v", tester.Texts())
	}
	if err := tester.Click("查看终端"); err != nil {
		t.Fatalf("点击查看终端按钮失败：%v", err)
	}
	if openedSess != "s-wt" || openedTab != "term-3" {
		t.Fatalf("点击查看终端未回调预期会话与标签：sess=%q tab=%q", openedSess, openedTab)
	}

	// 2. 打开 480px 新建脚本弹窗 -> 名称输入框经 FocusBind 聚焦 -> 按 Esc 先将焦点退出输入框而不关窗 -> 填写并保存。
	st.Editor.OpenCreate()
	Notify(st)
	tester.Frame()
	if !isNameFocused() {
		t.Fatal("打开新建弹窗后名称输入框应经 FocusBind 自动聚焦")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if !st.Editor.Open || st.Editor.FocusField != "dialog" || isNameFocused() {
		t.Fatalf("输入框聚焦时按 Esc 应先退出输入态并保留弹窗：open=%v focus=%q focused=%v",
			st.Editor.Open, st.Editor.FocusField, isNameFocused())
	}

	st.Editor.Name = "Lint Code"
	st.Editor.Command = "golangci-lint run"
	st.Editor.Icon = corescripts.IconLint
	st.Editor.RunOnWorktreeCreate = true
	st.Editor.WaitForSetup = true
	Notify(st)
	tester.Frame()
	if err := tester.Click("保存"); err != nil {
		t.Fatalf("点击保存脚本失败：%v", err)
	}
	tester.Frame()
	if st.Editor.Open {
		t.Fatalf("保存成功后应关闭弹窗，err=%q", st.Editor.Error)
	}
	saved := store.Global()
	if len(saved) != 1 || saved[0].Icon != corescripts.IconLint || !saved[0].RunOnWorktreeCreate || !saved[0].WaitForSetup {
		t.Fatalf("保存后的脚本不符合预期：%+v", saved)
	}
	if !strings.Contains(saved[0].Command, "golangci-lint") {
		t.Fatalf("脚本命令保存异常：%+v", saved[0])
	}

	// 3. 验证 BlockEscape 拆分：输入框聚焦时点击暗幕直接关闭，Saving=true 时点击暗幕仍被阻止。
	st.Editor.OpenCreate()
	Notify(st)
	tester.Frame()
	if !st.Editor.Open || !isNameFocused() {
		t.Fatal("再次打开新建脚本弹窗后名称输入框应聚焦")
	}
	st.Editor.Saving = true
	Notify(st)
	tester.Frame()
	backdropPt := ui.Point{X: 8, Y: 8}
	tester.Press(backdropPt, 0)
	tester.Frame()
	tester.Release(backdropPt)
	tester.Frame()
	if !st.Editor.Open {
		t.Fatal("Saving=true 时点击暗幕不应关闭脚本编辑弹窗")
	}
	st.Editor.Saving = false
	Notify(st)
	tester.Frame()
	tester.Press(backdropPt, 0)
	tester.Frame()
	tester.Release(backdropPt)
	tester.Frame()
	if st.Editor.Open {
		t.Fatal("输入框聚焦但非保存中时，点击暗幕应立即关闭脚本编辑弹窗")
	}
	assertNoReactiveIssues(t, tester)
}

func TestScriptsScopeSelectMenuSectionSwitchAndResetOverlays(t *testing.T) {
	store := corescripts.NewStore(t.TempDir())
	st := &statediag.ScriptsSettingsState{}
	host := Host{
		Store:   store,
		Reduced: true,
		Projects: []statediag.ProjectChoice{
			{ID: "p1", Name: "Plume App", RootPath: t.TempDir()},
		},
	}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		theme.Bind(theme.StaticReader(p))
		BuildPage(st, host)
		BuildOverlays(st, host)
	}, 840, 760)
	defer tester.Close()
	tester.Frame()

	// 1. 展开作用域下拉，验证状态同步与项目分组标题保留。
	scopeLabel := locales.ScriptsScopeLabel()
	if err := tester.Click(scopeLabel); err != nil {
		t.Fatalf("打开作用域下拉失败：%v", err)
	}
	tester.Frame()
	if !st.ScopeMenuOpen || !st.HasChildOverlay() {
		t.Fatalf("展开作用域下拉后状态异常：open=%v overlay=%v", st.ScopeMenuOpen, st.HasChildOverlay())
	}
	if _, ok := tester.Find(locales.ScriptsProjectsGroup()); !ok {
		t.Fatalf("作用域下拉应保留项目分组标题，texts=%v", tester.Texts())
	}

	// 2. Esc 关闭并同步 ScopeMenuOpen。
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if st.ScopeMenuOpen || st.HasChildOverlay() {
		t.Fatalf("按 Esc 后作用域下拉应关闭：open=%v overlay=%v", st.ScopeMenuOpen, st.HasChildOverlay())
	}

	// 3. 重开并通过 ResetOverlays + Notify 关闭。
	if err := tester.Click(scopeLabel); err != nil {
		t.Fatalf("重开作用域下拉失败：%v", err)
	}
	tester.Frame()
	st.ResetOverlays()
	Notify(st)
	tester.Frame()
	if st.ScopeMenuOpen || st.HasChildOverlay() {
		t.Fatalf("ResetOverlays 后作用域下拉应关闭：open=%v overlay=%v", st.ScopeMenuOpen, st.HasChildOverlay())
	}

	// 4. 重开并切换到项目作用域「Plume App」。
	if err := tester.Click(scopeLabel); err != nil {
		t.Fatalf("第三次打开作用域下拉失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click(scopeLabel + " · Plume App"); err != nil {
		t.Fatalf("点击项目作用域 Plume App 失败：%v", err)
	}
	tester.Frame()
	if st.Scope != statediag.ScopeProject || st.SelectedProjectID != "p1" || st.ScopeMenuOpen {
		t.Fatalf("切换项目作用域后状态异常：scope=%v proj=%q open=%v", st.Scope, st.SelectedProjectID, st.ScopeMenuOpen)
	}
	assertNoReactiveIssues(t, tester)
}

func TestScriptsEditorTwoStepEscapeClosesCleanly(t *testing.T) {
	store := corescripts.NewStore(t.TempDir())
	st := &statediag.ScriptsSettingsState{}
	host := Host{Store: store, Reduced: true}
	p := theme.Compute(false, theme.AccentBlue, 0.5)

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildPage(st, host)
		BuildOverlays(st, host)
	}, 840, 760)
	tester.Frame()

	st.Editor.OpenCreate()
	st.Editor.FocusField = "name"
	Notify(st)
	tester.Frame()
	if !st.Editor.Open {
		t.Fatal("脚本编辑弹窗应已打开")
	}

	// 首次 Esc：输入框退焦至 dialog，弹窗保持打开。
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if !st.Editor.Open {
		t.Fatal("输入框聚焦时首次 Esc 应仅退焦，不应直接关闭脚本弹窗")
	}
	if st.Editor.FocusField != "dialog" {
		t.Fatalf("首次 Esc 后焦点应退至 dialog，实际=%q", st.Editor.FocusField)
	}

	// 第二次 Esc：正常关闭弹窗。
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if st.Editor.Open {
		t.Fatal("焦点位于 dialog 时第二次 Esc 应正常关闭脚本编辑弹窗")
	}

	assertNoReactiveIssues(t, tester)
}
