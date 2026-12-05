package shell

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	panelgit "plume/internal/app/panel/git"
	panelpreview "plume/internal/app/panel/preview"
	sidebarproj "plume/internal/app/sidebar/projects"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
)

// scriptedRichModel 实现 agent.RichModel，用于端到端测试多步工具调用循环与审批卡。
type scriptedRichModel struct {
	mu    sync.Mutex
	steps []func(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error)
	idx   int
}

func (m *scriptedRichModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *scriptedRichModel) StreamWithOptions(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	m.mu.Lock()
	i := m.idx
	m.idx++
	m.mu.Unlock()
	if i >= len(m.steps) {
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "done"}},
			StopReason: llm.StopDone,
			Timestamp:  time.Now().UnixMilli(),
		}, nil
	}
	return m.steps[i](ctx, history, opts, cb)
}

func runTempGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(gitutil.CleanEnv(os.Environ()),
		"GIT_AUTHOR_NAME=Plume Test",
		"GIT_AUTHOR_EMAIL=test@plume.local",
		"GIT_COMMITTER_NAME=Plume Test",
		"GIT_COMMITTER_EMAIL=test@plume.local",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v 失败: %v\n%s", args, err, string(out))
	}
}

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runTempGit(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package demo\n\nfunc Hello() string { return \"old\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTempGit(t, dir, "add", "main.go")
	runTempGit(t, dir, "commit", "-m", "init")
	return dir
}

func TestProjectsSidebarGroupingMultiFolderAndTerminalCWD(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)

	projA := filepath.Join(t.TempDir(), "alpha-repo")
	extraDir := filepath.Join(t.TempDir(), "shared-lib")
	projB := filepath.Join(t.TempDir(), "beta-repo")
	for _, d := range []string{projA, extraDir, projB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	var gotTermDir string
	h.app.Panels.NewTerminal = func(opts terminal.Options) (*terminal.Terminal, error) {
		gotTermDir = opts.Dir
		opts.Command = []string{"/bin/sh"}
		opts.ShellIntegration = false
		return terminal.New(opts)
	}

	// 通过目录对话框钩子添加项目 A，并验证 projects.json 落盘与欢迎页副标题切换。
	h.app.Host.OpenDirDialog = func(opts mygo.OpenDialogOptions) ([]string, error) {
		if !opts.Directory {
			t.Errorf("选项目应传 Directory=true")
		}
		return []string{projA}, nil
	}
	h.settle()
	sidebarproj.AddProjectFromDialog(&h.app.App, &h.app.sidebar.projects)
	h.applyUntil("项目 A 已添加", func() bool { return len(h.app.Projects) == 1 })
	h.settle()

	if !h.tester.HasText("要在 alpha-repo 里开发什么？") {
		t.Fatalf("选中项目后欢迎页副标题应更新，当前文本：%q", h.tester.Texts())
	}
	if !h.tester.HasText("项目") || !h.tester.HasText("alpha-repo") {
		t.Fatalf("侧栏应展示项目分组与项目名，当前文本：%q", h.tester.Texts())
	}

	// 验证 projects.json 原子落盘。
	deadline := time.Now().Add(5 * time.Second)
	for {
		loaded, err := project.Load(h.app.DataDir)
		if err == nil && len(loaded) == 1 && loaded[0].Name == "alpha-repo" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("projects.json 未及时落盘，loaded=%+v err=%v", loaded, err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 打开终端时默认工作目录应绑定到当前项目主目录。
	h.tester.Key(ui.Ctrl, ui.KeyBackquote)
	h.settle()
	wantDir, _ := filepath.EvalSymlinks(projA)
	if wantDir == "" {
		wantDir = projA
	}
	if filepath.Clean(gotTermDir) != filepath.Clean(wantDir) {
		t.Fatalf("终端工作目录应为项目目录 %q，实际 %q", wantDir, gotTermDir)
	}
	h.tester.Key(ui.Ctrl, ui.KeyBackquote)
	h.settle()

	// 给项目 A 追加额外源目录并校验 Scope.ExtraRoots。
	pA := h.app.Projects[0]
	sidebarproj.AddFolderToProject(&h.app.App, &h.app.sidebar.projects, pA.ID, extraDir)
	h.settle()
	if got := len(sidebarproj.CurrentScope(&h.app.App).ExtraRoots); got != 1 {
		t.Fatalf("追加源目录后 ExtraRoots 应为 1，实际 %d", got)
	}
	if h.tester.HasText("+1") {
		t.Fatalf("项目行不应再显示 +1 源文件夹数标记（改由项目悬停卡展示），画面上是 %q", h.tester.Texts())
	}

	// 在项目 A 中发一条消息 -> 会话归属于项目 A。
	h.sendByEnter("在 alpha-repo 开始开发")
	h.applyUntil("会话建好", func() bool { return h.app.CurrentID != "" })
	close(h.model.next)
	h.applyUntil("首轮结束", func() bool { return h.app.CurrentView().Cancel == nil })
	sid := h.app.CurrentID
	s, ok := h.app.FindSession(sid)
	if !ok || s.ProjectID != pA.ID || filepath.Clean(s.CWD) != filepath.Clean(wantDir) {
		t.Fatalf("新会话应归属项目 A：got=%+v wantProject=%s", s, pA.ID)
	}

	// 添加项目 B 并将该会话移动到项目 B。
	pB := sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, projB)
	if pB == nil {
		t.Fatal("添加项目 B 失败")
	}
	sidebarproj.MoveSessionToProject(&h.app.App, &h.app.sidebar.projects, sid, pB.ID)
	h.applyUntil("会话已移到项目 B", func() bool {
		cur, ok := h.app.FindSession(sid)
		return ok && cur.ProjectID == pB.ID
	})
}

func TestProjectConfigTighteningAndPermissionModes(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)

	projDir := filepath.Join(t.TempDir(), "strict-proj")
	if err := os.MkdirAll(filepath.Join(projDir, ".plume"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, ".plume", "config.json"), []byte(`{"permissionMode":"ask"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, projDir)
	h.applyUntil("项目配置已加载", func() bool { return h.app.Workspace.ProjectCfgLoaded })
	h.settle()

	// 默认是 auto，被项目 .plume/config.json 收紧为 ask。
	eff, tightened, _ := sidebarproj.EffectivePermission(&h.app.App)
	if eff != agent.PermissionAsk || !tightened {
		t.Fatalf("应被项目配置收紧为 ask，实际 eff=%q tightened=%v", eff, tightened)
	}

	// 尝试切到「完全访问」必须弹确认对话框。
	chattools.RequestPermissionModeChange(&h.app.App, &h.app.chat.tools, agent.PermissionFull)
	h.settle()
	if !h.app.Overlays.FullAccessConfirm || !h.tester.HasText("开启完全访问？") {
		t.Fatalf("切到完全访问前应弹确认框，fullAccessConfirm=%v texts=%q", h.app.Overlays.FullAccessConfirm, h.tester.Texts())
	}
	if err := h.tester.Click("确认开启"); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("项目配置重新计算", func() bool { return h.app.Workspace.ProjectCfgLoaded })
	h.settle()
	if h.app.Prefs.ResolvedPermissionMode() != agent.PermissionFull {
		t.Fatalf("确认后全局偏好应为 full，实际 %q", h.app.Prefs.ResolvedPermissionMode())
	}
	// 即使全局为 full，项目 config.json 仍把它收紧为 ask。
	eff, tightened, _ = sidebarproj.EffectivePermission(&h.app.App)
	if eff != agent.PermissionAsk || !tightened {
		t.Fatalf("全局 full 时项目 config.json 仍应收紧为 ask，实际 eff=%q tightened=%v", eff, tightened)
	}

	// 项目配置尝试放宽权限（global=ask, project=full）时必须被忽略，不放宽！
	if err := os.WriteFile(filepath.Join(projDir, ".plume", "config.json"), []byte(`{"permissionMode":"full"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	chattools.RequestPermissionModeChange(&h.app.App, &h.app.chat.tools, agent.PermissionAsk)
	h.applyUntil("项目配置重载完成", func() bool { return h.app.Workspace.ProjectCfgLoaded && len(h.app.Workspace.ProjectCfg.Warnings) > 0 })
	eff, tightened, warns := sidebarproj.EffectivePermission(&h.app.App)
	if eff != agent.PermissionAsk || tightened || len(warns) == 0 {
		t.Fatalf("项目配置不得放宽权限并应保留告警：eff=%q tightened=%v warns=%v", eff, tightened, warns)
	}
}

func TestFileTreeAndFilePreviewPanels(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)

	projDir := filepath.Join(t.TempDir(), "files-proj")
	if err := os.MkdirAll(filepath.Join(projDir, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	goFile := filepath.Join(projDir, "hello.go")
	mdFile := filepath.Join(projDir, "notes.md")
	imgFile := filepath.Join(projDir, "pixel.png")
	if err := os.WriteFile(goFile, []byte("package main\n\nfunc main() { println(\"hi\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mdFile, []byte("# 标题\n\n正文 **加粗**\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imgFile, makeTinyPNG(t), 0o644); err != nil {
		t.Fatal(err)
	}
	sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, projDir)
	projID := ""
	if len(h.app.Projects) > 0 {
		projID = h.app.Projects[len(h.app.Projects)-1].ID
	}
	h.app.Sessions = append(h.app.Sessions, session.Summary{ID: "s-files-preview", Title: "文件树会话", ProjectID: projID, CWD: projDir})
	h.app.CurrentID = "s-files-preview"
	h.app.Composer.Panes.EnsureInit()
	h.app.Composer.Panes.Primary.SessionID = "s-files-preview"
	h.settle()

	// ⌘P 打开「项目文件」面板并加载文件树。
	h.tester.Key(ui.Cmd, ui.KeyP)
	h.applyUntil("文件树根目录加载完", func() bool {
		tab := h.app.FindPanelTabByKind(state.PanelFiles)
		return tab != nil && tab.Files != nil && len(tab.Files.Roots) == 1 && tab.Files.Roots[0].Loaded
	})
	h.settle()

	if !h.tester.HasText("hello.go") || !h.tester.HasText("notes.md") || !h.tester.HasText("pixel.png") {
		t.Fatalf("文件树应显示项目文件，画面上是 %q", h.tester.Texts())
	}

	// 点击 hello.go -> 打开只读代码预览（MyGo editor.View）。
	if err := h.tester.Click("hello.go"); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("代码文件预览加载完", func() bool {
		tab := h.app.ActivePanelTab()
		return tab != nil && tab.Kind == state.PanelPreview && tab.Preview != nil && tab.Preview.Mode == state.PreviewCode
	})
	h.settle()
	prevTab := h.app.ActivePanelTab()
	if prevTab.Preview.Ed == nil || !prevTab.Preview.Ed.ReadOnly {
		t.Fatalf("代码预览应初始化只读 editor.State")
	}

	// 打开 Markdown 预览并切换渲染 / 源码模式。
	panelpreview.OpenFilePreview(&h.app.App, &h.app.panels.preview, nil, mdFile)
	h.applyUntil("Markdown 预览加载完", func() bool {
		tab := h.app.ActivePanelTab()
		return tab != nil && tab.Kind == state.PanelPreview && tab.Preview != nil && tab.Preview.Mode == state.PreviewMarkdown
	})
	h.settle()
	if !h.tester.HasText("标题") {
		t.Fatalf("Markdown 预览应渲染标题，画面上是 %q", h.tester.Texts())
	}
	h.app.ActivePanelTab().Preview.ShowSource = true
	h.tester.Frame()

	// 打开图片预览 -> 解码为 *ui.Bitmap。
	panelpreview.OpenFilePreview(&h.app.App, &h.app.panels.preview, nil, imgFile)
	h.applyUntil("图片预览加载完", func() bool {
		tab := h.app.ActivePanelTab()
		return tab != nil && tab.Kind == state.PanelPreview && tab.Preview != nil && tab.Preview.Mode == state.PreviewImage
	})
	h.settle()
	if h.app.ActivePanelTab().Preview.Bitmap == nil {
		t.Fatal("图片预览应解码出位图")
	}
}

func TestGitPanelInspectDiffStageAndCommit(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)

	repo := initTempGitRepo(t)
	// 修改已跟踪文件 + 新增未跟踪文件。
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package demo\n\nfunc Hello() string { return \"new\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "extra.txt"), []byte("hello git\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, repo)
	h.applyUntil("工作区 Git 分支签加载完", func() bool {
		return h.app.Workspace.GitStatus != nil && h.app.Workspace.GitStatus.IsRepo && len(h.app.Workspace.GitStatus.Changes) == 2
	})
	h.settle()

	if !h.tester.HasText("main") {
		t.Fatalf("输入框工作区条应显示当前分支 main，画面上是 %q", h.tester.Texts())
	}

	// ⇧⌘R 打开 Git 面板，校验工具栏、改动列表与手风琴内联 editor.DiffView 加载。
	h.tester.Key(ui.Cmd|ui.Shift, ui.KeyR)
	h.applyUntil("Git 面板状态加载完", func() bool {
		tab := h.app.FindPanelTabByKind(state.PanelGit)
		return tab != nil && tab.Git != nil && !tab.Git.Loading && len(tab.Git.Status.Changes) == 2
	})
	h.settle()

	gitTab := h.app.FindPanelTabByKind(state.PanelGit)
	// 点击展开 main.go 的手风琴内联 Diff 并验证分栏渲染不出错。
	if err := h.tester.Click("main.go"); err != nil {
		t.Fatalf("展开 main.go 手风琴 Diff 失败：%v", err)
	}
	h.applyUntil("main.go 内联 Diff 加载完", func() bool {
		ent := gitTab.Git.DiffCache[panelgit.GitChangeDiffKey("main.go", false)]
		return ent != nil && !ent.Loading && ent.DiffState != nil
	})
	h.app.Prefs.DiffSplit = true
	h.tester.Frame()

	// 点击分区头「全部暂存」并通过提交弹窗提交。
	if err := h.tester.Click("全部暂存"); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("全部暂存完成", func() bool {
		if gitTab.Git.Busy || gitTab.Git.Loading {
			return false
		}
		staged := 0
		for _, ch := range gitTab.Git.Status.Changes {
			if ch.Staged {
				staged++
			}
		}
		return staged == 2
	})
	h.settle()

	// 点击同步行提交入口打开提交弹窗并完成提交。
	if err := h.tester.Click("提交改动"); err != nil {
		t.Fatalf("打开提交弹窗失败：%v", err)
	}
	h.settle()
	if !gitTab.Git.CommitDialogOpen {
		t.Fatal("点击同步行提交按钮后应打开提交弹窗")
	}
	gitTab.Git.CommitMsg = "feat: update demo"
	h.tester.Frame()
	if err := h.tester.Click("提交"); err != nil {
		t.Fatalf("点击弹窗内提交按钮失败：%v", err)
	}
	h.applyUntil("提交后工作区干净", func() bool {
		return !gitTab.Git.Busy && !gitTab.Git.Loading && len(gitTab.Git.Status.Changes) == 0
	})
	h.settle()
	if !h.tester.HasText("工作区干净") {
		t.Fatalf("提交完成后应显示干净提示，画面上是 %q", h.tester.Texts())
	}
}

func TestMultiStepToolGroupCardsApprovalAndPersistence(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)

	projDir := filepath.Join(t.TempDir(), "agent-proj")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	targetFile := filepath.Join(projDir, "app.txt")
	if err := os.WriteFile(targetFile, []byte("line one\nline two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, projDir)
	// 切到「请求批准」档：read 自动放行，edit 会弹审批卡并带 editor.DiffView。
	h.app.Prefs.PermissionMode = string(agent.PermissionAsk)
	h.app.Prefs.AutoTitle = state.BoolPtr(false)
	h.settle()

	readArgs, _ := json.Marshal(map[string]any{"path": "app.txt"})
	editArgs, _ := json.Marshal(map[string]any{
		"path":       "app.txt",
		"old_string": "line two",
		"new_string": "line TWO updated",
	})

	rm := &scriptedRichModel{
		steps: []func(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error){
			func(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
				if len(opts.Tools) == 0 {
					t.Errorf("应向模型传入内置工具定义")
				}
				return llm.Message{
					Role: llm.RoleAssistant,
					Content: []llm.Content{
						{Type: "tool_use", ID: "tu-read", Name: "read", Input: readArgs},
						{Type: "tool_use", ID: "tu-edit", Name: "edit", Input: editArgs},
					},
					StopReason: llm.StopToolUse,
					Timestamp:  time.Now().UnixMilli(),
				}, nil
			},
			func(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
				// 第 2 步历史里必须包含 tool_result。
				foundResult := false
				for _, m := range history {
					for _, blk := range m.ToolResults() {
						if blk.ToolUseID == "tu-edit" && !blk.IsError {
							foundResult = true
						}
					}
				}
				if !foundResult {
					t.Errorf("第 2 步历史里缺少 tu-edit 的成功 tool_result")
				}
				if cb.OnText != nil {
					cb.OnText("已读取并完成更新。")
				}
				return llm.Message{
					Role:       llm.RoleAssistant,
					Content:    []llm.Content{{Type: "text", Text: "已读取并完成更新。"}},
					StopReason: llm.StopDone,
					Timestamp:  time.Now().UnixMilli(),
				}, nil
			},
		},
	}
	h.app.NewModel = func(_ magpie.Gateway, _ string) agent.Model { return rm }

	h.sendByEnter("把 app.txt 第二行改成大写")
	// 等待 edit 触发审批卡。
	h.applyUntil("审批卡出现", func() bool { return len(h.app.Overlays.Approvals) == 1 })
	h.settle()

	if h.app.Overlays.Approvals[0].DiffState == nil {
		t.Fatal("edit 审批卡应内嵌 editor.DiffState 预览")
	}
	if !h.tester.HasText("允许一次") || !h.tester.HasText("拒绝") {
		t.Fatalf("审批卡应显示允许/拒绝按钮，画面上是 %q", h.tester.Texts())
	}

	// 点击「允许一次」放行 edit 工具，完成第 2 步回答。
	if err := h.tester.Click("允许一次"); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("多步工具循环结束", func() bool {
		return h.app.CurrentView() != nil && h.app.CurrentView().Cancel == nil
	})
	h.settle()

	// 磁盘文件应已被 edit 修改。
	gotDisk, err := os.ReadFile(targetFile)
	if err != nil || !strings.Contains(string(gotDisk), "line TWO updated") {
		t.Fatalf("edit 工具应修改磁盘文件，实际内容：%q err=%v", string(gotDisk), err)
	}

	// 对话区应将连续的工具调用合并为一个无框 Step 标题行（「查看 1 个文件，修改 1 个文件 +1 −1」）与最终回复。
	if !h.tester.HasText("查看 1 个文件，修改 1 个文件") || !h.tester.HasText("+1") || !h.tester.HasText("−1") {
		t.Fatalf("应显示对齐旧版的合并 Step 标题与增删行数，画面上是 %q", h.tester.Texts())
	}
	if !h.tester.HasText("已读取并完成更新。") {
		t.Fatalf("应显示第 2 步回复正文，画面上是 %q", h.tester.Texts())
	}

	// 先展开合并后的 Step 组，再点击其中的「修改 app.txt」展开内嵌 Diff 详情。
	if err := h.tester.Click("查看 1 个文件，修改 1 个文件"); err != nil {
		t.Fatalf("点击合并 Step 标题展开步骤列表失败：%v（画面上是 %q）", err, h.tester.Texts())
	}
	h.settle()
	if err := h.tester.Click("修改 app.txt"); err != nil {
		t.Fatalf("点击「修改 app.txt」展开详情失败：%v（画面上是 %q）", err, h.tester.Texts())
	}
	h.settle()
	view := h.app.CurrentView()
	var editEntry *state.ToolCallEntry
	for _, msg := range view.Messages {
		for _, tc := range msg.ToolCalls {
			if tc.Name == "edit" {
				editEntry = tc
			}
		}
	}
	if editEntry == nil {
		t.Fatal("找不到 edit 工具调用记录")
	}
	if editEntry.DiffState == nil {
		t.Fatal("点击展开单次 edit 工具组应直接构造内嵌 DiffState")
	}

	// 模拟重启从 SQLite 重新加载会话：tool_result 不应画成用户气泡，工具组卡片保留完整 diff。
	sid := h.app.CurrentID
	delete(h.app.Views, sid)
	h.app.sessions.ShowSession(sid)
	h.applyUntil("重读会话完成", func() bool {
		v := h.app.Views[sid]
		return v != nil && !v.Loading
	})
	h.settle()

	reloaded := h.app.Views[sid]
	userCount := 0
	toolCount := 0
	for _, m := range reloaded.Messages {
		if m.Mine {
			userCount++
		}
		toolCount += len(m.ToolCalls)
	}
	if userCount != 1 {
		t.Fatalf("重读会话后应只有 1 条真实用户消息（tool_result 不画成气泡），实际 %d", userCount)
	}
	if toolCount != 2 {
		t.Fatalf("重读会话后应恢复 2 条工具调用记录，实际 %d", toolCount)
	}
}

func TestApprovalDenyAndCancelCleanup(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)

	projDir := filepath.Join(t.TempDir(), "deny-proj")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	targetFile := filepath.Join(projDir, "keep.txt")
	if err := os.WriteFile(targetFile, []byte("original\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, projDir)
	h.app.Prefs.PermissionMode = string(agent.PermissionAsk)
	h.app.Prefs.AutoTitle = state.BoolPtr(false)
	h.settle()

	writeArgs, _ := json.Marshal(map[string]any{"path": "keep.txt", "content": "overwritten\n"})
	rm := &scriptedRichModel{
		steps: []func(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error){
			func(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
				return llm.Message{
					Role:       llm.RoleAssistant,
					Content:    []llm.Content{{Type: "tool_use", ID: "tu-w", Name: "write", Input: writeArgs}},
					StopReason: llm.StopToolUse,
					Timestamp:  time.Now().UnixMilli(),
				}, nil
			},
			func(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
				if cb.OnText != nil {
					cb.OnText("好的，已取消写入。")
				}
				return llm.Message{
					Role:       llm.RoleAssistant,
					Content:    []llm.Content{{Type: "text", Text: "好的，已取消写入。"}},
					StopReason: llm.StopDone,
					Timestamp:  time.Now().UnixMilli(),
				}, nil
			},
		},
	}
	h.app.NewModel = func(_ magpie.Gateway, _ string) agent.Model { return rm }

	h.sendByEnter("覆盖 keep.txt")
	h.applyUntil("等待写入审批", func() bool { return len(h.app.Overlays.Approvals) == 1 })
	h.settle()

	if err := h.tester.Click("拒绝"); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("拒绝后完成回合", func() bool {
		return h.app.CurrentView() != nil && h.app.CurrentView().Cancel == nil
	})
	h.settle()

	raw, _ := os.ReadFile(targetFile)
	if string(raw) != "original\n" {
		t.Fatalf("拒绝审批后文件不应被修改，实际 %q", string(raw))
	}
	if len(h.app.Overlays.Approvals) != 0 {
		t.Fatalf("拒绝后审批队列应清空，实际 %d", len(h.app.Overlays.Approvals))
	}

	// 验证在等待审批时直接停止回合（stopCurrent）不会卡死且清理审批卡。
	rm.mu.Lock()
	rm.idx = 0
	rm.mu.Unlock()
	h.sendByEnter("再试一次覆盖")
	h.applyUntil("第二次等待审批", func() bool { return len(h.app.Overlays.Approvals) == 1 })
	h.app.turns.StopCurrent()
	h.applyUntil("停止后清理审批并结束回合", func() bool {
		return len(h.app.Overlays.Approvals) == 0 && h.app.CurrentView().Cancel == nil
	})
}

func TestFormatGroupedInt(t *testing.T) {
	cases := []struct {
		in   int
		want string
	}{
		{0, "0"},
		{7, "7"},
		{722, "722"},
		{1000, "1,000"},
		{18085, "18,085"},
		{1234567, "1,234,567"},
	}
	for _, tc := range cases {
		if got := sidebarproj.FormatGroupedInt(tc.in); got != tc.want {
			t.Errorf("formatGroupedInt(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestComposerWorkspaceTrayProjectBranchAndChanges(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.settle()

	// 未选项目时显示「聊天」，没有分支签、改动计数和「打开项目文件」按钮。
	if _, ok := h.tester.Find("项目：聊天"); !ok {
		t.Fatalf("未选项目时托盘顶部应显示「项目：聊天」，画面上是 %q", h.tester.Texts())
	}
	if _, ok := h.tester.Find("打开项目文件"); ok {
		t.Fatal("输入框顶部栏不应再出现旧「打开项目文件」按钮")
	}

	repo := initTempGitRepo(t)
	// 新建一个待切换的本地分支 dev。
	runTempGit(t, repo, "branch", "dev")
	// 修改 1 行成 2 行（+2/-1），新增未跟踪 3 行（+3），合计 +5 −1。
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package demo\n\nfunc Hello() string { return \"new\" }\nfunc Bye() string { return \"bye\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "extra.txt"), []byte("a\nb\nc\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, repo)
	h.applyUntil("Git 状态与改动行数加载完", func() bool {
		return h.app.Workspace.GitStatus != nil && h.app.Workspace.GitStatus.IsRepo && h.app.Workspace.GitStatus.Added == 5 && h.app.Workspace.GitStatus.Removed == 1
	})
	h.settle()

	projName := filepath.Base(repo)
	projChip, ok := h.tester.Find("项目：" + projName)
	if !ok {
		t.Fatalf("选中项目后应显示项目签 %q，画面上是 %q", projName, h.tester.Texts())
	}
	branchChip, ok := h.tester.Find("Git 分支：main")
	if !ok {
		t.Fatalf("应显示 Git 分支签 main，画面上是 %q", h.tester.Texts())
	}
	changesBtn, ok := h.tester.Find("未提交改动 +5 −1")
	if !ok {
		t.Fatalf("右侧应显示未提交改动 +5 −1，画面上是 %q", h.tester.Texts())
	}
	openGitBtn, ok := h.tester.Find("在 Git 面板中查看并提交")
	if !ok {
		t.Fatalf("最右侧应显示提交图标按钮，画面上是 %q", h.tester.Texts())
	}
	if _, ok := h.tester.Find("打开项目文件"); ok {
		t.Fatal("选中项目后输入框顶部栏不应出现「打开项目文件」按钮")
	}
	// 几何顺序：项目签 → 分支签 → 弹性空白 → +5 −1 → 提交图标，都在同一水平行内。
	if !(projChip.X < branchChip.X && branchChip.X+branchChip.W < changesBtn.X && changesBtn.X < openGitBtn.X) {
		t.Fatalf("顶部栏水平顺序异常：proj=%v branch=%v changes=%v openGit=%v", projChip, branchChip, changesBtn, openGitBtn)
	}
	// 灰色外层托盘底色在浅色模式下应区别于纯白对话区底色。
	img := h.tester.Image()
	shellBg := img.RGBAAt(int(kit.RailWidth+kit.SidebarDefaultWidth+24), int(kit.MainToolbarHeight+24))
	trayMidX := int((branchChip.X + branchChip.W + changesBtn.X) / 2)
	trayMidY := int(projChip.Y + projChip.H/2)
	trayCol := img.RGBAAt(trayMidX, trayMidY)
	if colorDiff(trayCol, shellBg) < 4 {
		t.Fatalf("外层托盘顶栏背景应区别于页面底色：tray=%v shell=%v at (%d,%d)", trayCol, shellBg, trayMidX, trayMidY)
	}

	// 点击改动计数应打开 Git 面板。
	if err := h.tester.Click("未提交改动 +5 −1"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.app.Panels.PanelOpen || h.app.ActivePanelTab() == nil || h.app.ActivePanelTab().Kind != state.PanelGit {
		t.Fatalf("点击 +5 −1 应打开 Git 面板：panelOpen=%v tab=%v", h.app.Panels.PanelOpen, h.app.ActivePanelTab())
	}
	h.app.Panels.PanelOpen = false
	h.settle()

	// 点击分支签打开分支切换菜单并切换到 dev 分支。
	if err := h.tester.Click("Git 分支：main"); err != nil {
		t.Fatal(err)
	}
	cwd := h.app.CurrentSessionCWD()
	h.applyUntil("分支列表加载完", func() bool {
		return h.app.Workspace.BranchMenuOpen && len(h.app.Workspace.BranchCache[cwd].Local) == 2
	})
	h.settle()
	if err := h.tester.Click("dev"); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("切到 dev 分支完成", func() bool {
		return !h.app.Workspace.BranchSwitching && h.app.Workspace.GitStatus != nil && h.app.Workspace.GitStatus.Branch == "dev"
	})
	h.settle()
	if _, ok := h.tester.Find("Git 分支：dev"); !ok {
		t.Fatalf("切分支后分支签应更新为 dev，画面上是 %q", h.tester.Texts())
	}

	// 悬停项目签应浮出「不在项目中工作」清除按钮，点击后恢复无项目态「聊天」。
	h.tester.Move(projChip.X+projChip.W/2, projChip.Y+projChip.H/2)
	h.settle()
	if err := h.tester.Click("不在项目中工作"); err != nil {
		t.Fatalf("悬停项目签后应可点击「不在项目中工作」清除按钮：%v", err)
	}
	h.settle()
	if h.app.CurrentProject() != nil {
		t.Fatal("点击清除按钮后当前项目应为空")
	}
	if _, ok := h.tester.Find("项目：聊天"); !ok {
		t.Fatalf("清除项目后应恢复显示「项目：聊天」，画面上是 %q", h.tester.Texts())
	}
}

func TestComposerProjectPickerStartsNewSessionWithoutMovingCurrent(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)

	dirA := filepath.Join(t.TempDir(), "proj-alpha")
	dirB := filepath.Join(t.TempDir(), "proj-beta")
	for _, dir := range []string{dirA, dirB} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	pA := sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, dirA)
	pB := sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, dirB)
	if pA == nil || pB == nil {
		t.Fatal("添加测试项目失败")
	}

	now := time.Now().UnixMilli()
	s := seedTestSession(t, h, "项目内已有会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "在项目里提问"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "在项目里回复"}}, StopReason: llm.StopDone, Timestamp: now - 1000},
	})
	sidebarproj.MoveSessionToProject(&h.app.App, &h.app.sidebar.projects, s.ID, pA.ID)
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("项目会话加载并落盘完成", func() bool {
		v := h.app.Views[s.ID]
		cur, ok := h.app.FindSession(s.ID)
		return v != nil && !v.Loading && ok && cur.ProjectID == pA.ID && h.app.CurrentProject() != nil && h.app.CurrentProject().ID == pA.ID
	})
	h.settle()

	assertSessionStillInA := func(step string) {
		t.Helper()
		cur, ok := h.app.FindSession(s.ID)
		if !ok || cur.ProjectID != pA.ID || filepath.Clean(cur.CWD) != filepath.Clean(pA.Path) {
			t.Fatalf("%s：内存中的原会话应仍归属项目 A，实际 %+v（want project=%s cwd=%s）", step, cur, pA.ID, pA.Path)
		}
		list, err := h.store.List(context.Background())
		if err != nil {
			t.Fatalf("%s：读取会话列表失败：%v", step, err)
		}
		found := false
		for _, item := range list {
			if item.ID == s.ID {
				found = true
				if item.ProjectID != pA.ID || filepath.Clean(item.CWD) != filepath.Clean(pA.Path) {
					t.Fatalf("%s：数据库中的原会话应仍归属项目 A，实际 %+v（want project=%s cwd=%s）", step, item, pA.ID, pA.Path)
				}
			}
		}
		if !found {
			t.Fatalf("%s：数据库中找不到原会话 %s", step, s.ID)
		}
	}

	// 1. 在项目会话里打开项目选择器，点击菜单底部「不在项目中工作」：应新开无项目会话，原会话留在项目 A。
	chipLabelA := "项目：" + pA.Name
	projChip, ok := h.tester.Find(chipLabelA)
	if !ok {
		t.Fatalf("找不到项目签 %q，画面上是 %q", chipLabelA, h.tester.Texts())
	}
	h.tester.ClickAt(projChip.X+16, projChip.Y+projChip.H/2)
	h.settle()
	if !h.app.Workspace.ProjectPickerOpen {
		t.Fatal("点击项目签后应打开项目选择器")
	}
	noneItem, ok := h.tester.AccessByRole(ui.RoleMenuItem, "不在项目中工作")
	if !ok {
		t.Fatalf("项目选择器菜单中找不到「不在项目中工作」，画面上是 %q", h.tester.Texts())
	}
	h.tester.ClickAt(noneItem.Bounds.X+noneItem.Bounds.W/2, noneItem.Bounds.Y+noneItem.Bounds.H/2)
	h.settle()
	if h.app.CurrentID != "" {
		t.Fatalf("点击「不在项目中工作」后应切到新会话，实际 currentID=%q", h.app.CurrentID)
	}
	if h.app.CurrentProject() != nil {
		t.Fatalf("新开的会话不应归属任何项目，实际 %+v", h.app.CurrentProject())
	}
	if _, ok := h.tester.Find("项目：聊天"); !ok {
		t.Fatalf("新开无项目会话后项目签应显示「项目：聊天」，画面上是 %q", h.tester.Texts())
	}
	if !h.tester.HasText("想聊点什么？") {
		t.Fatalf("新开无项目会话后应展示无项目欢迎语，画面上是 %q", h.tester.Texts())
	}
	if !h.tester.Focused("消息") {
		t.Fatal("新开无项目会话后消息输入框应自动聚焦")
	}
	assertSessionStillInA("菜单点击不在项目中工作")

	// 2. 切回原会话，悬停项目签点击 ×「不在项目中工作」：同样应新开无项目会话，不挪走原会话。
	h.app.sessions.OpenSession(s.ID)
	h.settle()
	projChip, ok = h.tester.Find(chipLabelA)
	if !ok {
		t.Fatalf("切回原会话后找不到项目签 %q，画面上是 %q", chipLabelA, h.tester.Texts())
	}
	h.tester.Move(projChip.X+projChip.W/2, projChip.Y+projChip.H/2)
	h.settle()
	clearBtn, ok := h.tester.AccessByRole(ui.RoleButton, "不在项目中工作")
	if !ok {
		t.Fatalf("悬停项目签后找不到 ×「不在项目中工作」按钮，画面上是 %q", h.tester.Texts())
	}
	h.tester.ClickAt(clearBtn.Bounds.X+clearBtn.Bounds.W/2, clearBtn.Bounds.Y+clearBtn.Bounds.H/2)
	h.settle()
	if h.app.CurrentID != "" || h.app.CurrentProject() != nil {
		t.Fatalf("点击 ×「不在项目中工作」后应处于无项目新会话，实际 currentID=%q proj=%+v", h.app.CurrentID, h.app.CurrentProject())
	}
	assertSessionStillInA("悬停点击清除按钮")

	// 3. 切回原会话，在项目选择器里点选项目 B：应新开项目 B 的会话，原会话仍留在项目 A。
	h.app.sessions.OpenSession(s.ID)
	h.settle()
	projChip, ok = h.tester.Find(chipLabelA)
	if !ok {
		t.Fatalf("切回原会话后找不到项目签 %q", chipLabelA)
	}
	h.tester.ClickAt(projChip.X+16, projChip.Y+projChip.H/2)
	h.settle()
	itemB, ok := h.tester.AccessByRole(ui.RoleMenuItem, pB.Name)
	if !ok {
		t.Fatalf("项目选择器中找不到项目 %q", pB.Name)
	}
	h.tester.ClickAt(itemB.Bounds.X+itemB.Bounds.W/2, itemB.Bounds.Y+itemB.Bounds.H/2)
	h.settle()
	if h.app.CurrentID != "" {
		t.Fatalf("在已有会话中选择其他项目应新开会话，实际 currentID=%q", h.app.CurrentID)
	}
	if h.app.CurrentProject() == nil || h.app.CurrentProject().ID != pB.ID {
		t.Fatalf("新开的会话应归属项目 B，实际 %+v", h.app.CurrentProject())
	}
	if !h.tester.HasText("要在 " + pB.Name + " 里开发什么？") {
		t.Fatalf("新开项目 B 会话后应展示项目 B 欢迎语，画面上是 %q", h.tester.Texts())
	}
	assertSessionStillInA("选择器点选其他项目")
}
