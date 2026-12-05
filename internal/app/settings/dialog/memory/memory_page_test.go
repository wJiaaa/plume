// memory_page_test.go 无头测试「设置 › 个性化 › 记忆」与命令增强只读诊断片段：
// 3 独立开关与关闭项目记忆隐藏 learn 提示、Git 工作树归属主仓提示、生效记忆文件与最后进提示词时间、
// 只读查看弹窗、清空/删除二次确认弹窗（取消保留、确认删除），以及 4 目录优先级/遮蔽来源/加载错/内置只读命令。
package memory

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	corememory "plume/internal/core/commands/memory"
	"plume/internal/core/commands/skills"
	"plume/internal/ui/tokens/theme"
)

func TestMemoryPageThreeSwitchesWorktreeReadOnlyPreviewAndClearConfirm(t *testing.T) {
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 4, 22, 30, 0, 0, time.Local)
	store := corememory.NewStore(dataDir, func() time.Time { return now })

	// 构造真实主仓库 + Git 工作树结构，验证工作树自动归属主仓提示。
	mainRepo := filepath.Join(t.TempDir(), "main-repo")
	wtDir := filepath.Join(t.TempDir(), "wt-feature")
	wtGitAdmin := filepath.Join(mainRepo, ".git", "worktrees", "wt-feature")
	if err := os.MkdirAll(wtGitAdmin, 0o755); err != nil {
		t.Fatalf("创建主仓 worktrees 目录失败：%v", err)
	}
	if err := os.MkdirAll(wtDir, 0o755); err != nil {
		t.Fatalf("创建工作树目录失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+wtGitAdmin+"\n"), 0o600); err != nil {
		t.Fatalf("写入工作树 .git 指针失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(wtGitAdmin, "gitdir"), []byte(filepath.Join(wtDir, ".git")+"\n"), 0o600); err != nil {
		t.Fatalf("写入主仓 worktrees 反向 gitdir 指针失败：%v", err)
	}

	// 准备用户记忆、项目 learned.md、项目 MEMORY.md 及最后进入提示词时间。
	if _, err := store.AddUserEntry("回答始终使用简体中文"); err != nil {
		t.Fatalf("添加用户记忆失败：%v", err)
	}
	if _, err := store.Learn(corememory.LearnInput{
		ProjectCWD: wtDir,
		Entry:      "所有 Go 命令必须显式设置 GOWORK=off",
	}); err != nil {
		t.Fatalf("写入 learned.md 失败：%v", err)
	}
	_, projDir, err := store.ProjectDir(wtDir)
	if err != nil {
		t.Fatalf("定位项目记忆目录失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "MEMORY.md"), []byte("## 项目摘要\n\n- 架构分层严格单向。\n"), 0o600); err != nil {
		t.Fatalf("写入 MEMORY.md 失败：%v", err)
	}
	// 触发首轮冻结并记录最后进入提示词时间。
	if _, err := store.SnapshotForSession("sess-1", wtDir); err != nil {
		t.Fatalf("冻结会话记忆失败：%v", err)
	}

	st := StateFor(nil)
	host := Host{
		Store:        store,
		WorkspaceDir: wtDir,
		Reduced:      true,
	}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	inputFocused := false
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		BuildMemoryPage(c, p, st, host)
		BuildMemoryOverlays(c, p, st, host)
		inputFocused = st.NewUserHandle.Focused(c)
	}, 920, 1080)

	tester.Frame()

	// 1. 验证工作树自动归属主仓提示与最后进入提示词时间。
	if !st.IsWorktree {
		t.Fatalf("应识别当前目录为 Git 工作树：raw=%q canonical=%q", st.RawCWD, st.Project.CanonicalPath)
	}
	if _, ok := tester.Find("Git 工作树记忆已自动归属主仓库"); !ok {
		t.Fatalf("应渲染工作树归属主仓提示，texts=%v", tester.Texts())
	}
	wantTime := now.Local().Format("2006-01-02 15:04")
	if _, ok := tester.Find("最后进入提示词：" + wantTime); !ok {
		t.Fatalf("应展示最后进入提示词时间 %q，texts=%v", wantTime, tester.Texts())
	}

	// 2. 验证 3 个独立开关：切换用户记忆、关闭项目记忆（提示隐藏 learn）、开启空闲 5 分钟自动总结并全部持久化。
	if err := tester.Click("开关：启用用户记忆"); err != nil {
		t.Fatalf("点击用户记忆开关失败：%v", err)
	}
	tester.Frame()
	if st.Settings.UserEnabled {
		t.Fatal("关闭后 UserEnabled 应为 false")
	}
	if err := tester.Click("开关：启用用户记忆"); err != nil {
		t.Fatalf("重新开启用户记忆开关失败：%v", err)
	}
	tester.Frame()

	if err := tester.Click("开关：启用项目记忆"); err != nil {
		t.Fatalf("点击项目记忆开关失败：%v", err)
	}
	tester.Frame()
	if st.Settings.ProjectEnabled {
		t.Fatal("关闭后 ProjectEnabled 应为 false")
	}
	if _, ok := tester.Find("项目记忆已关闭：将隐藏 learn 工具"); !ok {
		t.Fatalf("关闭项目记忆时必须明确提示将隐藏 learn 工具，texts=%v", tester.Texts())
	}
	if expose, err := store.ShouldExposeLearnTool(wtDir); err != nil || expose {
		t.Fatalf("关闭项目记忆后 ShouldExposeLearnTool 必须返回 false：expose=%v err=%v", expose, err)
	}

	if err := tester.Click("开关：启用空闲 5 分钟自动总结"); err != nil {
		t.Fatalf("点击空闲自动总结开关失败：%v", err)
	}
	tester.Frame()
	savedCfg, err := store.Settings()
	if err != nil || !savedCfg.UserEnabled || savedCfg.ProjectEnabled || !savedCfg.AutoSummarizeEnabled {
		t.Fatalf("3 开关持久化结果异常：err=%v cfg=%+v", err, savedCfg)
	}

	// 3. 验证新增用户记忆输入框 FocusBind 按 Esc 真失焦。
	st.FocusField = "new-user-memory"
	tester.Frame()
	if !inputFocused {
		t.Fatal("设置 FocusField 后用户记忆输入框应获焦")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if st.FocusField != "" || inputFocused {
		t.Fatalf("用户记忆输入框按 Esc 应真失焦：focus=%q focused=%v", st.FocusField, inputFocused)
	}

	// 4. 点击 learned.md 行打开只读查看弹窗，验证展示内容并关闭。
	if err := tester.Click("查看 项目学习教训（learned.md）"); err != nil {
		t.Fatalf("点击查看 learned.md 失败：%v", err)
	}
	tester.Frame()
	if st.Preview == nil || !strings.Contains(st.Preview.Content, "GOWORK=off") {
		t.Fatalf("只读查看弹窗内容异常：%+v", st.Preview)
	}
	foundPreviewBody := false
	for _, txt := range tester.Texts() {
		if strings.Contains(txt, "所有 Go 命令必须显式设置 GOWORK=off") {
			foundPreviewBody = true
			break
		}
	}
	if !foundPreviewBody {
		t.Fatalf("只读查看弹窗应展示 learned.md 正文，texts=%v", tester.Texts())
	}
	if err := tester.Click("关闭"); err != nil {
		t.Fatalf("点击关闭查看弹窗失败：%v", err)
	}
	tester.Frame()
	if st.Preview != nil {
		t.Fatal("点击关闭后只读查看弹窗应关闭")
	}

	// 5. 清空 MEMORY.md 二次确认：先点取消不删除，再点确认删除并保留 learned.md。
	if err := tester.Click("清空 项目自动总结（MEMORY.md）"); err != nil {
		t.Fatalf("点击清空 MEMORY.md 图标失败：%v", err)
	}
	tester.Frame()
	if st.ClearTarget == nil || st.ClearTarget.Kind != ClearKindSummary {
		t.Fatalf("点击清空应进入 MEMORY.md 二次确认态：%+v", st.ClearTarget)
	}
	if err := tester.Click("取消"); err != nil {
		t.Fatalf("点击取消清空失败：%v", err)
	}
	tester.Frame()
	pmAfterCancel, err := store.LoadProjectMemory(wtDir)
	if err != nil || pmAfterCancel.SummaryRaw == "" {
		t.Fatalf("取消后不应删除 MEMORY.md：err=%v raw=%q", err, pmAfterCancel.SummaryRaw)
	}

	if err := tester.Click("清空 项目自动总结（MEMORY.md）"); err != nil {
		t.Fatalf("再次点击清空 MEMORY.md 失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("确认删除"); err != nil {
		t.Fatalf("点击确认删除 MEMORY.md 失败：%v", err)
	}
	tester.Frame()
	pmAfterDel, err := store.LoadProjectMemory(wtDir)
	if err != nil || pmAfterDel.SummaryRaw != "" || len(pmAfterDel.LearnedEntries) != 1 {
		t.Fatalf("确认删除 MEMORY.md 后应清空总结且保留 learned.md：err=%v summary=%q learned=%d",
			err, pmAfterDel.SummaryRaw, len(pmAfterDel.LearnedEntries))
	}

	// 6. 清空 learned.md 与清空用户记忆的二次确认。
	if err := tester.Click("清空 项目学习教训（learned.md）"); err != nil {
		t.Fatalf("点击清空 learned.md 失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("确认删除"); err != nil {
		t.Fatalf("确认清空 learned.md 失败：%v", err)
	}
	tester.Frame()
	if pmAfterLearned, err := store.LoadProjectMemory(wtDir); err != nil || len(pmAfterLearned.LearnedEntries) != 0 {
		t.Fatalf("确认清空后 learned.md 应为空：err=%v len=%d", err, len(pmAfterLearned.LearnedEntries))
	}

	if err := tester.Click("清空 用户记忆（USER_MEMORY.md）"); err != nil {
		t.Fatalf("点击清空用户记忆失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("确认删除"); err != nil {
		t.Fatalf("确认清空用户记忆失败：%v", err)
	}
	tester.Frame()
	if usersAfter, err := store.ListUserEntries(); err != nil || len(usersAfter) != 0 {
		t.Fatalf("确认清空后用户记忆应为空：err=%v len=%d", err, len(usersAfter))
	}
}

func TestCommandDiagnosticsSectionFourDirsShadowsErrorsAndBuiltins(t *testing.T) {
	appData := t.TempDir()
	ws := t.TempDir()
	claudeHome := t.TempDir()

	// 在 4 个扫描目录制造同名遮蔽 + 损坏 frontmatter 诊断。
	projPlume := filepath.Join(ws, ".plume", "commands")
	userPlume := filepath.Join(appData, "commands")
	projClaude := filepath.Join(ws, ".claude", "commands")
	userClaude := filepath.Join(claudeHome, "commands")
	for _, dir := range []string{projPlume, userPlume, projClaude, userClaude} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("创建命令目录 %s 失败：%v", dir, err)
		}
	}
	if err := os.WriteFile(filepath.Join(projPlume, "deploy.md"), []byte("---\ndescription: 项目发布\n---\n发布项目\n"), 0o600); err != nil {
		t.Fatalf("写入项目 deploy.md 失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(userClaude, "deploy.md"), []byte("---\ndescription: Claude 个人发布\n---\n被遮蔽\n"), 0o600); err != nil {
		t.Fatalf("写入个人 .claude deploy.md 失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(userPlume, "broken.md"), []byte("---\ndescription: 未闭合 frontmatter\n没有结束分隔符\n"), 0o600); err != nil {
		t.Fatalf("写入损坏 broken.md 失败：%v", err)
	}

	mgr := &skills.CommandManager{
		AppDataDir: appData,
		ClaudeHome: claudeHome,
	}

	p := theme.Compute(true, theme.AccentEmerald, 0.5)
	p.Reduced = true
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		BuildCommandDiagnosticsSection(c, p, CommandDiagnosticsHost{
			Manager:      mgr,
			WorkspaceDir: ws,
		})
	}, 900, 1080)

	tester.Frame()

	// 验证 4 目录优先级标签、遮蔽来源、加载错明细与内置只读命令均正确渲染。
	for _, expect := range []string{
		"#1", "#2", "#3", "#4",
		"项目 (.plume)", "个人 (.plume)", "项目 (.claude)", "个人 (.claude)",
		"/deploy", "frontmatter 未闭合",
		"/commands", "/clear", "/compact", "/plan", "只读",
	} {
		if _, ok := tester.Find(expect); !ok {
			t.Fatalf("命令诊断片段缺少预期项 %q，texts=%v", expect, tester.Texts())
		}
	}
}

func TestCommandDiagnosticsCacheTTLWorkspaceSwitchAndManualRefresh(t *testing.T) {
	appData := t.TempDir()
	wsA := t.TempDir()
	wsB := t.TempDir()
	claudeHome := t.TempDir()
	mgr := &skills.CommandManager{
		AppDataDir: appData,
		ClaudeHome: claudeHome,
	}

	curWS := wsA
	scanCount := 0
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		BuildCommandDiagnosticsSection(c, p, CommandDiagnosticsHost{
			Manager:      mgr,
			WorkspaceDir: curWS,
			CacheTTL:     2 * time.Second,
			OnScan:       func() { scanCount++ },
		})
	}, 900, 1080)

	// 1. 连续多帧（模拟 60Hz 重绘）在同一工作区与 2s TTL 内，只能扫盘 1 次。
	tester.Frame()
	tester.Advance(16 * time.Millisecond)
	tester.Frame()
	tester.Advance(16 * time.Millisecond)
	tester.Frame()
	if scanCount != 1 {
		t.Fatalf("60Hz 连续重绘在 TTL 内应命中缓存仅扫盘 1 次，got=%d", scanCount)
	}

	// 2. 超过 2s TTL 后自动重扫 1 次。
	tester.Advance(3 * time.Second)
	tester.Frame()
	if scanCount != 2 {
		t.Fatalf("超过 TTL 后应重扫 1 次，got=%d", scanCount)
	}

	// 3. 点击「刷新命令诊断」按钮立即强制重扫。
	if err := tester.Click("刷新命令诊断"); err != nil {
		t.Fatalf("点击刷新命令诊断按钮失败：%v", err)
	}
	tester.Frame()
	if scanCount != 3 {
		t.Fatalf("点击手动刷新后应立即重扫，got=%d", scanCount)
	}

	// 4. 切换工作区目录时缓存键变更，立即重扫。
	curWS = wsB
	tester.Frame()
	if scanCount != 4 {
		t.Fatalf("切换工作区目录后应立即重扫，got=%d", scanCount)
	}
}

func TestMemoryPageSummarizeModelSelectorPersistsAndFollowsDefault(t *testing.T) {
	store := corememory.NewStore(t.TempDir(), nil)
	st := StateFor(nil)
	var callbackModels []string
	host := Host{
		Store:   store,
		Reduced: true,
		Models: []ModelChoice{
			{ID: "anthropic/claude-haiku-4-5", Name: "Claude Haiku 4.5", Provider: "Anthropic"},
			{ID: "openai/gpt-5-mini", Name: "GPT-5 Mini", Provider: "OpenAI"},
		},
		OnSettingsChanged: func(cfg corememory.Settings) {
			callbackModels = append(callbackModels, cfg.SummarizeModel)
		},
	}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		BuildMemoryPage(c, p, st, host)
		BuildMemoryOverlays(c, p, st, host)
	}, 920, 960)
	tester.Frame()

	// 初始为「跟随默认模型」。
	if _, ok := tester.Find("记忆整理模型"); !ok {
		t.Fatalf("记忆设置页应渲染「记忆整理模型」设置项，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("跟随默认模型"); !ok {
		t.Fatalf("未设置整理模型时应展示「跟随默认模型」，texts=%v", tester.Texts())
	}

	// 打开选择器并选择 Claude Haiku 4.5，验证立即写回并持久化。
	clickModelSelect := func() {
		t.Helper()
		for _, info := range tester.AccessAll() {
			if info.Name == "记忆整理模型" && (info.Role == ui.RoleButton || info.Role == ui.RoleComboBox) {
				tester.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
				return
			}
		}
		t.Fatalf("找不到可点击的「记忆整理模型」选择器控件，access=%+v", tester.AccessAll())
	}
	clickModelSelect()
	tester.Frame()
	if !st.ModelMenuOpen || !st.HasChildOverlay() {
		t.Fatalf("点击选择器后应打开模型下拉浮层：open=%v", st.ModelMenuOpen)
	}
	if err := tester.Click("记忆整理模型 · Claude Haiku 4.5"); err != nil {
		t.Fatalf("选择 Claude Haiku 4.5 失败：%v", err)
	}
	tester.Frame()
	saved, err := store.Settings()
	if err != nil || saved.SummarizeModel != "anthropic/claude-haiku-4-5" || st.Settings.SummarizeModel != "anthropic/claude-haiku-4-5" {
		t.Fatalf("选择后应立即持久化 SummarizeModel：err=%v saved=%+v state=%+v", err, saved, st.Settings)
	}

	// 再次切回「跟随默认模型」，验证写回空串并持久化。
	clickModelSelect()
	tester.Frame()
	if err := tester.Click("记忆整理模型 · 跟随默认模型"); err != nil {
		t.Fatalf("切回跟随默认模型失败：%v", err)
	}
	tester.Frame()
	saved, err = store.Settings()
	if err != nil || saved.SummarizeModel != "" || len(callbackModels) != 2 || callbackModels[1] != "" {
		t.Fatalf("切回跟随默认模型后应持久化空值：err=%v saved=%+v callbacks=%v", err, saved, callbackModels)
	}
}

func TestMemoryPageProjectSelectorContextBarAndSwitch(t *testing.T) {
	store := corememory.NewStore(t.TempDir(), nil)
	projA := filepath.Join(t.TempDir(), "Eim")
	projB := filepath.Join(t.TempDir(), "Plume")
	for _, dir := range []string{projA, projB} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("创建项目目录失败：%v", err)
		}
	}
	if _, err := store.AddUserEntry("回答始终简洁明了"); err != nil {
		t.Fatalf("写入用户记忆失败：%v", err)
	}
	if _, err := store.Learn(corememory.LearnInput{ProjectCWD: projA, Entry: "Eim 使用 pnpm 构建"}); err != nil {
		t.Fatalf("写入 Eim learned.md 失败：%v", err)
	}
	if _, err := store.Learn(corememory.LearnInput{ProjectCWD: projB, Entry: "Plume 所有 Go 命令需设 GOWORK=off"}); err != nil {
		t.Fatalf("写入 Plume learned.md 失败：%v", err)
	}

	st := StateFor(nil)
	host := Host{
		Store:        store,
		WorkspaceDir: projA,
		Projects: []ProjectChoice{
			{ID: "p-eim", Name: "Eim", RootPath: projA},
			{ID: "p-plume", Name: "Plume", RootPath: projB},
		},
		Models: []ModelChoice{
			{ID: "anthropic/claude-haiku-4-5", Name: "Claude Haiku 4.5", Provider: "Anthropic"},
		},
		Reduced: true,
	}
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Row(c).FillWidth().Justify(ui.Center).Padding(24, 28, 24, 28).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).MaxWidth(720).Children(func() {
				BuildMemoryPage(c, p, st, host)
			})
		})
		BuildMemoryOverlays(c, p, st, host)
	}, 800, 1080)
	tester.Frame()

	// 验证紧凑自适应项目切换按钮已嵌入项目记忆卡片顶栏，短项目名不再撑成 240px 空壳。
	var wsBounds ui.Rect
	foundWS := false
	for _, info := range tester.AccessAll() {
		if info.Name == "项目工作区" && (info.Role == ui.RoleButton || info.Role == ui.RoleComboBox) {
			wsBounds = info.Bounds
			foundWS = true
			break
		}
	}
	if !foundWS {
		t.Fatalf("找不到项目工作区切换按钮，access=%+v", tester.AccessAll())
	}
	if wsBounds.W <= 0 || wsBounds.W >= 180 {
		t.Fatalf("短项目名 Eim 的项目切换按钮应自适应紧凑宽度（<180px），got W=%.1f", wsBounds.W)
	}

	previewDir := strings.TrimSpace(os.Getenv("MEMORY_PREVIEW_DIR"))
	savePNG := func(name string) {
		if previewDir == "" {
			return
		}
		if err := os.MkdirAll(previewDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", previewDir, err)
		}
		f, err := os.Create(filepath.Join(previewDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, tester.Image()); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
	}
	savePNG("memory_dark_closed.png")

	// 打开项目切换浮层时应关闭模型菜单，并展示带路径副标题的项目选项。
	st.ModelMenuOpen = true
	tester.ClickAt(wsBounds.X+wsBounds.W/2, wsBounds.Y+wsBounds.H/2)
	tester.Frame()
	tester.Advance(250 * time.Millisecond)
	tester.Frame()
	if !st.ProjectMenuOpen || st.ModelMenuOpen {
		t.Fatalf("点击项目切换按钮后应打开项目菜单并关闭模型菜单：proj=%v model=%v", st.ProjectMenuOpen, st.ModelMenuOpen)
	}
	savePNG("memory_dark_open.png")

	if err := tester.Click("项目工作区 · Plume"); err != nil {
		t.Fatalf("切换至 Plume 项目失败：%v", err)
	}
	tester.Frame()
	if st.ProjectMenuOpen {
		t.Fatal("选择项目后应关闭项目下拉浮层")
	}
	if !strings.Contains(st.Project.LearnedRaw, "GOWORK=off") {
		t.Fatalf("切换到 Plume 后应加载 Plume 的 learned.md，got=%q", st.Project.LearnedRaw)
	}

	// 浅色主题独立渲染核验。
	lightP := theme.Compute(false, theme.AccentBlue, 0.5)
	lightP.Reduced = true
	lightTester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(lightP.Shell)
		ui.Row(c).FillWidth().Justify(ui.Center).Padding(24, 28, 24, 28).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).MaxWidth(720).Children(func() {
				BuildMemoryPage(c, lightP, st, host)
			})
		})
		BuildMemoryOverlays(c, lightP, st, host)
	}, 800, 1080)
	lightTester.Frame()
	if previewDir != "" {
		f, err := os.Create(filepath.Join(previewDir, "memory_light_switched.png"))
		if err != nil {
			t.Fatalf("create light png: %v", err)
		}
		defer f.Close()
		if err := png.Encode(f, lightTester.Image()); err != nil {
			t.Fatalf("encode light png: %v", err)
		}
	}
}
