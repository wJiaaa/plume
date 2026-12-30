// panel_terminal_links_test.go 覆盖终端扩展链接识别（Python 堆栈、括号行列与普通函数调用排除）、
// CopyVisibleOnly 选项与选区预填查找词行为。
package terminal

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
)

func makeTestLogicalLine(text string) logicalLinkLine {
	runes := []rune(text)
	cells := make([]linkRunePos, 0, len(runes))
	byteToRune := make([]int, 0, len(text))
	for i, r := range runes {
		cells = append(cells, linkRunePos{row: 0, col0: i, col1: i + 1})
		n := len(string(r))
		for range n {
			byteToRune = append(byteToRune, i)
		}
	}
	return logicalLinkLine{text: text, cells: cells, byteToRune: byteToRune}
}

func TestTerminalLinkDetectors(t *testing.T) {
	pyLine := makeTestLogicalLine(`  File "src/worker/runner.py", line 42, in run`)
	pyCol := strings.Index(pyLine.text, "runner.py")
	pyLink, ok := matchPythonTracebackLink(pyLine, pyCol)
	if !ok {
		t.Fatal("应识别 Python traceback 文件与行号")
	}
	if pyLink.Text != "src/worker/runner.py:42" || !pyLink.Path || len(pyLink.Spans) != 1 {
		t.Fatalf("Python traceback 解析异常：%+v", pyLink)
	}

	tsLine := makeTestLogicalLine(`ERROR src/ui/button.tsx(18,7): TS2322`)
	tsCol := strings.Index(tsLine.text, "button.tsx")
	tsLink, ok := matchParenFileLineLink(tsLine, tsCol)
	if !ok {
		t.Fatal("应识别 TypeScript 括号行列路径")
	}
	if tsLink.Text != "src/ui/button.tsx:18" || !tsLink.Path || len(tsLink.Spans) != 1 {
		t.Fatalf("括号行列路径解析异常：%+v", tsLink)
	}

	plainLine := makeTestLogicalLine(`call foo(12, 34) and bar(9)`)
	plainCol := strings.Index(plainLine.text, "foo")
	if _, ok := matchParenFileLineLink(plainLine, plainCol); ok {
		t.Fatal("普通函数调用 foo(12, 34) 不应误判为文件路径链接")
	}
}

func TestTerminalOptionsEnableCopyVisibleOnlyAndLinkAt(t *testing.T) {
	dir := t.TempDir()
	a := &state.App{DataDir: dir}
	var gotOpts terminal.Options
	h := &Host{
		Deps: Deps{
			NewTerminal: func(opts terminal.Options) (*terminal.Terminal, error) {
				gotOpts = opts
				return nil, nil
			},
		},
	}
	ref := statewf.PanelTabRef{ID: 1, Kind: "terminal", Owner: statewf.PanelOwnerKey{SessionID: "sess-1"}}
	st := h.ensureTab(ref)
	st.Dir = dir
	newView(a, h).startTerminal(st)

	if !gotOpts.CopyVisibleOnly {
		t.Fatal("终端选项应默认开启 CopyVisibleOnly 以避免复制隐藏 SGR 8 文本")
	}
	if gotOpts.OpenLink == nil || gotOpts.LinkAt == nil {
		t.Fatalf("存在有效会话目录时应同时挂载 OpenLink 与 LinkAt：openLink=%v linkAt=%v", gotOpts.OpenLink != nil, gotOpts.LinkAt != nil)
	}
}
