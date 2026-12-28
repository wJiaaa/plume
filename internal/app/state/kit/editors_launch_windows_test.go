//go:build windows

// editors_launch_windows_test.go 验证 Windows 下外部非终端编辑器仅附加 CREATE_NO_WINDOW 不设 HideWindow，且终端应用不受影响。
package kit

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestBuildEditorOpenCommandSetsNoConsoleWithoutHideWindowOnWindows(t *testing.T) {
	for _, ed := range []DetectedEditor{
		{ID: "vscode", Cmd: `C:\Tools\VSCode\bin\code.cmd`},
		{ID: "winc", Cmd: `C:\Program Files\Winc\winc.exe`},
		{ID: "idea", Cmd: `C:\Tools\IDEA\bin\idea64.exe`},
		{ID: "notepad", Cmd: `C:\Windows\System32\notepad.exe`},
	} {
		cmd := buildEditorOpenCommand(ed, `C:\repo\main.go`, 12)
		if cmd == nil || cmd.SysProcAttr == nil {
			t.Fatalf("%s 应初始化 SysProcAttr：cmd=%+v", ed.ID, cmd)
		}
		if cmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
			t.Fatalf("%s 应附加 CREATE_NO_WINDOW 抑制控制台闪烁，got=0x%x", ed.ID, cmd.SysProcAttr.CreationFlags)
		}
		if cmd.SysProcAttr.HideWindow {
			t.Fatalf("%s 不得设置 HideWindow=true，以免误隐藏 GUI 编辑器主窗", ed.ID)
		}
	}

	wt := DetectedEditor{ID: "windows-terminal", Cmd: "wt.exe", IsTerminal: true}
	wtCmd := buildTerminalOpenCommand(wt, `C:\repo`)
	if wtCmd == nil {
		t.Fatal("wt.exe 应构造终端启动命令")
	}
	if wtCmd.SysProcAttr != nil && wtCmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW != 0 {
		t.Fatalf("终端应用不应设置 CREATE_NO_WINDOW：%+v", wtCmd.SysProcAttr)
	}
}
