package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSeatbeltProfileGeneration(t *testing.T) {
	ws := t.TempDir()
	ro := SeatbeltProfile(Policy{Mode: ModeReadOnly, WorkspaceRoot: ws})
	if !strings.Contains(ro, "(deny file-write*)") || !strings.Contains(ro, `(literal "/dev/null")`) || strings.Contains(ro, ws) {
		t.Fatalf("read-only profile 异常：%s", ro)
	}
	if !strings.Contains(ro, "com.apple.coreservices.launchservicesd") {
		t.Fatalf("应包含 HANDS_OFF 规则：%s", ro)
	}

	ww := SeatbeltProfile(Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws})
	if !strings.Contains(ww, "(subpath ") {
		t.Fatalf("workspace-write 应放行工作区与临时目录：%s", ww)
	}

	full := SeatbeltProfile(Policy{Mode: ModeFullAccess, WorkspaceRoot: ws})
	if strings.Contains(full, "(deny file-write*)") {
		t.Fatalf("full access 不应包含 deny file-write*：%s", full)
	}
}

func TestSeatbeltRealEnforcementOnDarwin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("仅在 macOS 上测试真实 Seatbelt 拦截")
	}
	if _, ok := ProbeSeatbelt(); !ok {
		t.Skip("当前沙箱环境中不可嵌套 sandbox-exec")
	}
	ws := t.TempDir()

	// workspace-write：能写工作区。
	cmdOK, err := Command(context.Background(), Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws}, "echo ok > inside.txt", ws)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmdOK.CombinedOutput(); err != nil {
		t.Fatalf("工作区内写入应成功：%v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(ws, "inside.txt")); err != nil {
		t.Fatal("工作区内文件应已创建:", err)
	}

	// read-only：连工作区与临时目录也不允许写，只有 /dev/null 放行。
	cmdDeny, err := Command(context.Background(), Policy{Mode: ModeReadOnly, WorkspaceRoot: ws}, "echo no > blocked.txt", ws)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmdDeny.CombinedOutput(); err == nil {
		t.Fatalf("read-only 模式下写入应被 Seatbelt 拦截，但成功了：%s", out)
	} else if !LooksDenied(string(out)) {
		t.Fatalf("read-only 拦截输出应被 LooksDenied 识别，实际：%s", out)
	}

	cmdDevNull, err := Command(context.Background(), Policy{Mode: ModeReadOnly, WorkspaceRoot: ws}, "echo ok >/dev/null", ws)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmdDevNull.CombinedOutput(); err != nil {
		t.Fatalf("read-only 应允许重定向到 /dev/null：%v %s", err, out)
	}
}
