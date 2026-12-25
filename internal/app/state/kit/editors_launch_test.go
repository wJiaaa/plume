// editors_launch_test.go 验证外部编辑器与终端命令参数拼装边界。
package kit

import (
	"slices"
	"testing"
)

func TestBuildEditorAndTerminalOpenCommands(t *testing.T) {
	vscode := DetectedEditor{ID: "vscode", Cmd: "code.cmd"}
	cmd := buildEditorOpenCommand(vscode, "/repo/main.go", 42)
	if cmd == nil || !slices.Equal(cmd.Args, []string{"code.cmd", "-g", "/repo/main.go:42"}) {
		t.Fatalf("vscode 带行号参数拼装异常：got=%v", cmd)
	}

	subl := DetectedEditor{ID: "sublime", Cmd: "subl.exe"}
	sublCmd := buildEditorOpenCommand(subl, "/repo/main.go", 9)
	if sublCmd == nil || !slices.Equal(sublCmd.Args, []string{"subl.exe", "/repo/main.go:9"}) {
		t.Fatalf("sublime 带行号参数拼装异常：got=%v", sublCmd)
	}

	wt := DetectedEditor{ID: "windows-terminal", Cmd: "wt.exe", IsTerminal: true}
	wtCmd := buildTerminalOpenCommand(wt, "/repo")
	if wtCmd == nil || !slices.Equal(wtCmd.Args, []string{"wt.exe", "-d", "/repo"}) {
		t.Fatalf("Windows Terminal 启动参数拼装异常：got=%v", wtCmd)
	}
}
