// desktop_terminal_regression_test.go 覆盖 P1-05 桌面体验（拖放分发、Toast 分组与排查、Windows 遮罩态）与 P1-06 终端增强回归。
package shell

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
)

func TestQuotePathsForShellPOSIXAndWindows(t *testing.T) {
	posix := quotePathsForShell([]string{"/tmp/simple.txt", "/tmp/my file's (1).md"}, false)
	wantPosix := `/tmp/simple.txt '/tmp/my file'\''s (1).md' `
	if posix != wantPosix {
		t.Fatalf("POSIX 转义不符：got=%q want=%q", posix, wantPosix)
	}

	win := quotePathsForShell([]string{`C:\Users\o'neil\file 1.txt`}, true)
	wantWin := `'C:\Users\o''neil\file 1.txt' `
	if win != wantWin {
		t.Fatalf("Windows 转义不符：got=%q want=%q", win, wantWin)
	}

	if got := quotePathsForShell([]string{"   ", ""}, false); got != "" {
		t.Fatalf("空白路径应返回空串，got=%q", got)
	}
}

func TestDispatchFileDropRoutesByRectAndModals(t *testing.T) {
	h := newHarness(t)
	tmpFile := filepath.Join(t.TempDir(), "sample.txt")
	if err := os.WriteFile(tmpFile, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	var droppedToFiles []string
	h.app.FilesDropHandler = func(_ *filesPanelState, paths []string) bool {
		droppedToFiles = append([]string(nil), paths...)
		return true
	}
	h.app.PanelOpen = true
	h.app.PanelRect = ui.Rect{X: 600, Y: 40, W: 400, H: 600}
	h.app.PanelTabs = []*panelTab{{
		Id:    1,
		Kind:  panelFiles,
		Files: &filesPanelState{RootPath: t.TempDir()},
	}}
	h.app.ActivePanelTabID = 1

	// 1. 落点在打开的文件面板内：交给文件树处理器，不加入输入框附件。
	h.app.dispatchFileDrop([]string{tmpFile}, 720, 200)
	if len(droppedToFiles) != 1 || droppedToFiles[0] != tmpFile {
		t.Fatalf("应分发给文件面板处理，got=%v", droppedToFiles)
	}
	if len(h.app.Attachments) != 0 {
		t.Fatalf("文件面板已消费拖放，不应同时挂入输入框附件，got=%d", len(h.app.Attachments))
	}

	// 2. 设置弹窗打开时屏蔽拖放，不透传给下层面板或输入框。
	droppedToFiles = nil
	h.app.SettingsOpen = true
	h.app.dispatchFileDrop([]string{tmpFile}, 720, 200)
	if len(droppedToFiles) != 0 || len(h.app.Attachments) != 0 {
		t.Fatalf("设置模态开启时应阻断拖放，files=%v atts=%d", droppedToFiles, len(h.app.Attachments))
	}
	h.app.SettingsOpen = false

	// 3. 落点在面板外：归入输入框附件。
	h.app.dispatchFileDrop([]string{tmpFile}, 120, 200)
	if len(h.app.Attachments) != 1 {
		t.Fatalf("落点在主聊天区应加入输入框附件，got=%d", len(h.app.Attachments))
	}
}

func TestToastExplicitIDGroupingAndIndependentToasts(t *testing.T) {
	h := newHarness(t)

	// 显式指定相同 ID 的 Toast 原地合并计数。
	h.app.EnqueueToast(ui.Toast{ID: "net-timeout", Title: "网络超时", Description: "first", Type: "error"})
	h.app.EnqueueToast(ui.Toast{ID: "net-timeout", Title: "网络超时", Description: "second", Type: "error"})
	if len(h.app.PendingToasts) != 1 {
		t.Fatalf("显式同 ID Toast 应合并为 1 条，got=%d", len(h.app.PendingToasts))
	}
	if h.app.ToastCounts["net-timeout"] != 2 {
		t.Fatalf("合并计数应为 2，got=%d", h.app.ToastCounts["net-timeout"])
	}
	if h.app.PendingToasts[0].Action != "" {
		t.Fatalf("未带自定义动作的错误 Toast 不应强行注入动作按钮，got=%q", h.app.PendingToasts[0].Action)
	}

	// 未指定 ID 的同标题 Toast 各自独立入队，不互相覆盖描述或回调。
	h.app.PendingToasts = nil
	act1, act2 := false, false
	h.app.EnqueueToast(ui.Toast{Title: "已导出", Description: "a.md", Action: "打开 A", OnAction: func() { act1 = true }})
	h.app.EnqueueToast(ui.Toast{Title: "已导出", Description: "b.md", Action: "打开 B", OnAction: func() { act2 = true }})
	if len(h.app.PendingToasts) != 2 {
		t.Fatalf("未指定 ID 的同标题 Toast 应各自独立保留，got=%d", len(h.app.PendingToasts))
	}
	h.app.PendingToasts[0].OnAction()
	h.app.PendingToasts[1].OnAction()
	if !act1 || !act2 {
		t.Fatalf("独立 Toast 的回调均应保留：act1=%v act2=%v", act1, act2)
	}
}

func TestTerminalProcessTitleLinksAndCloseConfirm(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"", ""},
		{"zsh", ""},
		{"-zsh", ""},
		{"bash", ""},
		{"pwsh.exe", ""},
		{"user@mac: ~/Developer/plume", ""},
		{"~/Developer/plume", ""},
		{"/Users/test/project", ""},
		{"node — ~/repo", "node"},
		{"python3 app.py", "python3"},
		{"/usr/bin/vim", "vim"},
	}
	for _, tc := range cases {
		if got := extractTerminalProcessName(tc.raw); got != tc.want {
			t.Errorf("extractTerminalProcessName(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	m := locales.In("zh-Hans")
	tab := &panelTab{Id: 7, Kind: panelTerminal, Number: 1, Title: "node — ~/repo"}
	if got := terminalTabDisplayLabel(tab, m); !strings.Contains(got, "node") {
		t.Fatalf("运行中终端标签应展示前台程序名，got=%q", got)
	}

	// 验证 splitPathAndLine（含 Windows 盘符与 :line:col）。
	p1, l1 := splitPathAndLine("src/app.go:42:10")
	if p1 != "src/app.go" || l1 != 42 {
		t.Fatalf("拆解 :line:col 失败：path=%q line=%d", p1, l1)
	}
	p2, l2 := splitPathAndLine(`C:\work\main.go:18`)
	if p2 != `C:\work\main.go` || l2 != 18 {
		t.Fatalf("拆解 Windows 路径失败：path=%q line=%d", p2, l2)
	}

	// 验证路径解析（拒 ../、拒目录、支持主目录和额外源目录、无会话无 CWD 拒裸链）。
	h := newHarness(t)
	mainDir := t.TempDir()
	extraDir := t.TempDir()
	mainFile := filepath.Join(mainDir, "hello.go")
	extraFile := filepath.Join(extraDir, "sub", "extra.go")
	if err := os.WriteFile(mainFile, []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(extraFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(extraFile, []byte("package sub\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 无会话且无工作目录时不解析裸路径。
	h.app.CurrentID = ""
	h.app.Prefs.SelectedProjectID = ""
	if h.app.handleTerminalOpenLink(tab, "hello.go:3") {
		t.Fatal("无会话且无工作目录时不应解析裸路径")
	}

	proj := project.Project{ID: "p1", Name: "P1", Path: mainDir, Folders: []string{mainDir, extraDir}}
	h.app.Projects = []project.Project{proj}
	h.app.Prefs.SelectedProjectID = proj.ID
	tab.Dir = mainDir

	if _, _, ok := h.app.resolveTerminalFileLink(tab, "../escape.go:1"); ok {
		t.Fatal("应拒绝 ../ 开头的逃逸路径")
	}
	if _, _, ok := h.app.resolveTerminalFileLink(tab, "sub"); ok {
		t.Fatal("应拒绝目录路径")
	}
	gotPath, gotLine, ok := h.app.resolveTerminalFileLink(tab, "sub/extra.go:9:2")
	if !ok || gotPath != extraFile || gotLine != 9 {
		t.Fatalf("应解析额外源目录文件与行号：ok=%v path=%q line=%d", ok, gotPath, gotLine)
	}

	// 运行中终端关闭触发确认框而不直接关闭。
	h.app.PanelOpen = true
	realTab := h.app.newTerminalTab()
	realTab.Title = "node — ~/repo"
	h.app.ActivePanelTabID = realTab.Id
	if got := terminalTabDisplayLabel(realTab, m); !strings.Contains(got, "node") {
		t.Fatalf("运行中终端标签应展示前台程序名，got=%q", got)
	}
	h.app.closePanelTab(nil, realTab.Id)
	if h.app.TerminalCloseConfirm == nil || h.app.TerminalCloseConfirm.TabID != realTab.Id {
		t.Fatalf("运行中终端关闭应弹出确认框，got=%+v", h.app.TerminalCloseConfirm)
	}
	if len(h.app.PanelTabs) != 1 {
		t.Fatalf("确认前不应直接移除终端标签，got=%d", len(h.app.PanelTabs))
	}
	if !h.app.hasModalBackdropOpen() {
		t.Fatal("终端关闭确认弹窗打开时 hasModalBackdropOpen 应为 true")
	}
	h.app.forceClosePanelTab(nil, realTab.Id)
	if len(h.app.PanelTabs) != 0 {
		t.Fatalf("forceClosePanelTab 应直接移除标签，got=%d", len(h.app.PanelTabs))
	}
}
