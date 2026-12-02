// desktop_terminal_regression_test.go 覆盖 P1-05 桌面体验（拖放分发、Toast 分组与排查、Windows 遮罩态）与 P1-06 终端增强回归。
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/project"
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
	h.app.filesDropHandler = func(_ *filesPanelState, paths []string) bool {
		droppedToFiles = append([]string(nil), paths...)
		return true
	}
	h.app.panelOpen = true
	h.app.panelRect = ui.Rect{X: 600, Y: 40, W: 400, H: 600}
	h.app.panelTabs = []*panelTab{{
		id:    1,
		kind:  panelFiles,
		files: &filesPanelState{rootPath: t.TempDir()},
	}}
	h.app.activePanelTabID = 1

	// 1. 落点在打开的文件面板内：交给文件树处理器，不加入输入框附件。
	h.app.dispatchFileDrop([]string{tmpFile}, 720, 200)
	if len(droppedToFiles) != 1 || droppedToFiles[0] != tmpFile {
		t.Fatalf("应分发给文件面板处理，got=%v", droppedToFiles)
	}
	if len(h.app.attachments) != 0 {
		t.Fatalf("文件面板已消费拖放，不应同时挂入输入框附件，got=%d", len(h.app.attachments))
	}

	// 2. 设置弹窗打开时屏蔽拖放，不透传给下层面板或输入框。
	droppedToFiles = nil
	h.app.settingsOpen = true
	h.app.dispatchFileDrop([]string{tmpFile}, 720, 200)
	if len(droppedToFiles) != 0 || len(h.app.attachments) != 0 {
		t.Fatalf("设置模态开启时应阻断拖放，files=%v atts=%d", droppedToFiles, len(h.app.attachments))
	}
	h.app.settingsOpen = false

	// 3. 落点在面板外：归入输入框附件。
	h.app.dispatchFileDrop([]string{tmpFile}, 120, 200)
	if len(h.app.attachments) != 1 {
		t.Fatalf("落点在主聊天区应加入输入框附件，got=%d", len(h.app.attachments))
	}
}

func TestToastGroupingAndErrorTroubleshootDraft(t *testing.T) {
	h := newHarness(t)

	// 同类错误合并计数，只保留一条待展示项。
	h.app.enqueueToast(ui.Toast{Title: "网络超时", Description: "first", Type: "error"})
	h.app.enqueueToast(ui.Toast{Title: "网络超时", Description: "second", Type: "error"})
	if len(h.app.pendingToasts) != 1 {
		t.Fatalf("同类 Toast 应合并为 1 条，got=%d", len(h.app.pendingToasts))
	}
	key := toastGroupKey(h.app.pendingToasts[0])
	if h.app.toastCounts[key] != 2 {
		t.Fatalf("合并计数应为 2，got=%d", h.app.toastCounts[key])
	}
	gotToast := h.app.pendingToasts[0]
	if gotToast.Action == "" || gotToast.OnAction == nil {
		t.Fatal("未带自定义动作的错误 Toast 应自动附加排查按钮")
	}

	// 点击排查：打开新对话并将错误详情写入草稿而不自动发送。
	gotToast.OnAction()
	if h.app.currentID != "" {
		t.Fatalf("排查应切到空白新对话，got=%q", h.app.currentID)
	}
	if !strings.Contains(h.app.input, "网络超时") || !strings.Contains(h.app.input, "second") {
		t.Fatalf("草稿应包含错误标题与详情，got=%q", h.app.input)
	}
	if !h.app.pendingDraftSet || h.app.pendingDraft != h.app.input {
		t.Fatalf("应同步设置 pendingDraft 刷新原生文本框：set=%v draft=%q", h.app.pendingDraftSet, h.app.pendingDraft)
	}

	// 自定义动作的错误 Toast 不应被覆盖。
	customCalled := false
	h.app.pendingToasts = nil
	h.app.enqueueToast(ui.Toast{
		Title:    "导出失败",
		Type:     "error",
		Action:   "自定义",
		OnAction: func() { customCalled = true },
	})
	if h.app.pendingToasts[0].Action != "自定义" {
		t.Fatalf("不应覆盖自定义动作，got=%q", h.app.pendingToasts[0].Action)
	}
	h.app.pendingToasts[0].OnAction()
	if !customCalled {
		t.Fatal("自定义动作回调未被触发")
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
	tab := &panelTab{id: 7, kind: panelTerminal, number: 1, title: "node — ~/repo"}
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
	h.app.currentID = ""
	h.app.prefs.SelectedProjectID = ""
	if h.app.handleTerminalOpenLink(tab, "hello.go:3") {
		t.Fatal("无会话且无工作目录时不应解析裸路径")
	}

	proj := project.Project{ID: "p1", Name: "P1", Path: mainDir, Folders: []string{mainDir, extraDir}}
	h.app.projects = []project.Project{proj}
	h.app.prefs.SelectedProjectID = proj.ID
	tab.dir = mainDir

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
	h.app.panelOpen = true
	realTab := h.app.newTerminalTab()
	realTab.title = "node — ~/repo"
	h.app.activePanelTabID = realTab.id
	if got := terminalTabDisplayLabel(realTab, m); !strings.Contains(got, "node") {
		t.Fatalf("运行中终端标签应展示前台程序名，got=%q", got)
	}
	h.app.closePanelTab(nil, realTab.id)
	if h.app.terminalCloseConfirm == nil || h.app.terminalCloseConfirm.tabID != realTab.id {
		t.Fatalf("运行中终端关闭应弹出确认框，got=%+v", h.app.terminalCloseConfirm)
	}
	if len(h.app.panelTabs) != 1 {
		t.Fatalf("确认前不应直接移除终端标签，got=%d", len(h.app.panelTabs))
	}
	if !h.app.hasModalBackdropOpen() {
		t.Fatal("终端关闭确认弹窗打开时 hasModalBackdropOpen 应为 true")
	}
	h.app.forceClosePanelTab(nil, realTab.id)
	if len(h.app.panelTabs) != 0 {
		t.Fatalf("forceClosePanelTab 应直接移除标签，got=%d", len(h.app.panelTabs))
	}
}
