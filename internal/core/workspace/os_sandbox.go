// os_sandbox.go 探测本机能否由操作系统拦截工作区外的写入，供审批裁决与命令沙箱共用同一结论。
package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

var (
	// ErrBubblewrapMissing 表示没有安装 bubblewrap。
	ErrBubblewrapMissing = errors.New("bubblewrap is not installed")
	// ErrBubblewrapBlocked 表示已安装但系统不允许它创建隔离环境（Ubuntu 23.10 起默认如此）。
	ErrBubblewrapBlocked = errors.New("bubblewrap is not permitted to create namespaces")

	bubblewrapOnce sync.Once
	bubblewrapPath string
	bubblewrapErr  error
)

// ProbeBubblewrap 实测 Linux 的 bubblewrap 能否启动，返回其路径；结果按进程缓存，装好后重启应用生效。
func ProbeBubblewrap() (string, error) {
	bubblewrapOnce.Do(func() {
		bubblewrapPath, bubblewrapErr = probeBubblewrap()
	})
	return bubblewrapPath, bubblewrapErr
}

func probeBubblewrap() (string, error) {
	if runtime.GOOS != "linux" {
		return "", ErrBubblewrapMissing
	}
	bin, err := exec.LookPath("bwrap")
	if err != nil {
		return "", ErrBubblewrapMissing
	}
	truePath := "/bin/true"
	if _, err := os.Stat(truePath); err != nil {
		truePath = "/usr/bin/true"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, bin,
		"--unshare-all", "--share-net", "--die-with-parent", "--new-session",
		"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--", truePath,
	).Run(); err != nil {
		return "", ErrBubblewrapBlocked
	}
	return bin, nil
}

// OSWriteSandboxAvailable 判断当前平台是否由操作系统强制拦截工作区外写入：macOS 用 Seatbelt，Linux 取决于 bubblewrap，Windows 没有。
func OSWriteSandboxAvailable() bool {
	switch runtime.GOOS {
	case "darwin":
		return true
	case "linux":
		_, err := ProbeBubblewrap()
		return err == nil
	default:
		return false
	}
}
