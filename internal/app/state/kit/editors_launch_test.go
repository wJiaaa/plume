// editors_launch_test.go 验证外部编辑器与终端命令参数拼装边界。
package kit

import (
	"os"
	"path/filepath"
	"runtime"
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

	idea := DetectedEditor{ID: "idea", Cmd: "idea64.exe"}
	ideaCmd := buildEditorOpenCommand(idea, "/repo/Main.java", 18)
	if ideaCmd == nil || !slices.Equal(ideaCmd.Args, []string{"idea64.exe", "--line", "18", "/repo/Main.java"}) {
		t.Fatalf("IntelliJ IDEA 带行号参数拼装异常：got=%v", ideaCmd)
	}
	ideaNoLine := buildEditorOpenCommand(idea, "/repo/Main.java", 0)
	if ideaNoLine == nil || !slices.Equal(ideaNoLine.Args, []string{"idea64.exe", "/repo/Main.java"}) {
		t.Fatalf("IntelliJ IDEA 无行号参数拼装异常：got=%v", ideaNoLine)
	}

	winc := DetectedEditor{ID: "winc", Cmd: "winc"}
	wincCmd := buildEditorOpenCommand(winc, "/repo/main.rs", 24)
	if wincCmd == nil || !slices.Equal(wincCmd.Args, []string{"winc", "/repo/main.rs:24"}) {
		t.Fatalf("Winc 带行号参数拼装异常：got=%v", wincCmd)
	}
	wincNoLine := buildEditorOpenCommand(winc, "/repo/main.rs", 0)
	if wincNoLine == nil || !slices.Equal(wincNoLine.Args, []string{"winc", "/repo/main.rs"}) {
		t.Fatalf("Winc 无行号参数拼装异常：got=%v", wincNoLine)
	}

	if runtime.GOOS == "darwin" {
		ideaCE := DetectedEditor{
			ID:      "idea",
			AppName: "IntelliJ IDEA",
			AppPath: "/Applications/IntelliJ IDEA CE.app",
		}
		macCmd := buildEditorOpenCommand(ideaCE, "/repo/Main.java", 0)
		if macCmd == nil || !slices.Equal(macCmd.Args, []string{"open", "-a", "/Applications/IntelliJ IDEA CE.app", "/repo/Main.java"}) {
			t.Fatalf("macOS 无 CLI 时应优先使用探测到的 .app 路径：got=%v", macCmd)
		}

		wincApp := DetectedEditor{
			ID:      "winc",
			AppName: "Winc",
			AppPath: "/Applications/winc.app",
		}
		wincMacCmd := buildEditorOpenCommand(wincApp, "/repo/main.rs", 0)
		if wincMacCmd == nil || !slices.Equal(wincMacCmd.Args, []string{"open", "-a", "/Applications/winc.app", "/repo/main.rs"}) {
			t.Fatalf("macOS Winc 无 CLI 时应使用探测到的 .app 路径：got=%v", wincMacCmd)
		}
	}

	wt := DetectedEditor{ID: "windows-terminal", Cmd: "wt.exe", IsTerminal: true}
	wtCmd := buildTerminalOpenCommand(wt, "/repo")
	if wtCmd == nil || !slices.Equal(wtCmd.Args, []string{"wt.exe", "-d", "/repo"}) {
		t.Fatalf("Windows Terminal 启动参数拼装异常：got=%v", wtCmd)
	}
}

func TestFindWindowsEditorExeMatchesVersionedAndToolboxPaths(t *testing.T) {
	base := t.TempDir()
	older := filepath.Join(base, "JetBrains", "IntelliJ IDEA 2024.3", "bin", "idea64.exe")
	newer := filepath.Join(base, "JetBrains", "IntelliJ IDEA 2025.1", "bin", "idea64.exe")
	for _, p := range []string{older, newer} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("exe"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got := findWindowsEditorExe([]string{base}, []string{
		`Programs\IntelliJ IDEA\bin\idea64.exe`,
		`JetBrains\IntelliJ IDEA*\bin\idea64.exe`,
	})
	if got != newer {
		t.Fatalf("带版本号目录探测应优先最新路径：got=%q want=%q", got, newer)
	}

	wincExe := filepath.Join(base, "Winc", "winc.exe")
	if err := os.MkdirAll(filepath.Dir(wincExe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wincExe, []byte("exe"), 0o644); err != nil {
		t.Fatal(err)
	}
	gotWinc := findWindowsEditorExe([]string{base}, []string{`Programs\Winc\winc.exe`, `Winc\winc.exe`})
	if gotWinc != wincExe {
		t.Fatalf("Winc Windows 目录探测异常：got=%q want=%q", gotWinc, wincExe)
	}
}
