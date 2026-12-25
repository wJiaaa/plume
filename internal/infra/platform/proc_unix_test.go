//go:build !windows

// proc_unix_test.go 验证非 Windows 平台进程组隔离配置与脱离启动无控制台辅助函数的安全空操作。
package platform

import (
	"os/exec"
	"testing"
	"time"
)

func TestConfigureProcessGroupSetsPgidAndCancel(t *testing.T) {
	ConfigureProcessGroup(nil)

	cmd := exec.Command("true")
	ConfigureProcessGroup(cmd)

	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid {
		t.Fatalf("ConfigureProcessGroup 应启用 Setpgid：%+v", cmd.SysProcAttr)
	}
	if cmd.WaitDelay != 2*time.Second {
		t.Fatalf("WaitDelay 应默认为 2s，got=%v", cmd.WaitDelay)
	}
	if cmd.Cancel == nil {
		t.Fatal("ConfigureProcessGroup 应配置整组清理 Cancel 回调")
	}
}

func TestConfigureDetachedNoConsoleIsSafeNoOp(t *testing.T) {
	ConfigureDetachedNoConsole(nil)

	cmd := exec.Command("true")
	ConfigureDetachedNoConsole(cmd)
	if cmd.SysProcAttr != nil {
		t.Fatalf("非 Windows 下 ConfigureDetachedNoConsole 不应写入 SysProcAttr：%+v", cmd.SysProcAttr)
	}
}
