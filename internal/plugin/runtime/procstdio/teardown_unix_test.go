//go:build !windows

// teardown_unix_test.go 验证脱离进程组并持有 stdout/stderr 句柄的孤儿孙进程不会导致 Kill 或 CloseAll 永久阻塞。
package procstdio

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const detachedHelperEnvKey = "PLUME_PROCSTDIO_DETACHED_HELPER"

// TestDetachedGrandchildHelperProcess 仅在测试子进程模式下运行，用于构造 setsid() 脱离进程组但继承 stdio 管道的孙进程。
func TestDetachedGrandchildHelperProcess(t *testing.T) {
	mode := os.Getenv(detachedHelperEnvKey)
	if mode == "" {
		return
	}
	switch mode {
	case "spawn-detached":
		exe, err := os.Executable()
		if err != nil {
			os.Exit(31)
		}
		gc := exec.Command(exe, "-test.run=^TestDetachedGrandchildHelperProcess$")
		gc.Env = append(os.Environ(), detachedHelperEnvKey+"=sleep-detached")
		gc.Stdout = os.Stdout
		gc.Stderr = os.Stderr
		gc.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := gc.Start(); err != nil {
			os.Exit(32)
		}
		if _, err := fmt.Fprintf(os.Stdout, "DETACHED_PID=%d\n", gc.Process.Pid); err != nil {
			os.Exit(33)
		}
		select {}
	case "sleep-detached":
		select {}
	default:
		os.Exit(39)
	}
}

func TestKillReturnsPromptlyWhenDetachedGrandchildHoldsStdio(t *testing.T) {
	_, helperPath := setupHelperBinary(t, "demo-cli")

	for _, force := range []bool{true, false} {
		name := "graceful"
		if force {
			name = "force"
		}
		t.Run(name, func(t *testing.T) {
			col := newEventCollector()
			mgr := New(Config{DataDir: t.TempDir(), OnEvent: col.onEvent})
			t.Cleanup(mgr.CloseAll)

			req := SpawnRequest{
				Binary:       "demo-cli",
				OverridePath: helperPath,
				Args:         []string{"-test.run=^TestDetachedGrandchildHelperProcess$"},
				Env:          map[string]string{detachedHelperEnvKey: "spawn-detached"},
				CWDMode:      CWDModeIsolatedEmpty,
				TempDir:      true,
				SandboxMode:  SandboxModeNone,
			}
			res, err := mgr.Spawn(context.Background(), "com.example.detached", req)
			if err != nil {
				t.Fatalf("spawn detached helper failed: %v", err)
			}

			detachedPID := waitForDetachedPID(t, col, res.ProcID, 10*time.Second)
			t.Cleanup(func() {
				// 清理测试中刻意脱离进程组的孤儿孙进程，确保零残留。
				_ = syscall.Kill(detachedPID, syscall.SIGKILL)
			})

			start := time.Now()
			killRes, killErr := mgr.Kill(context.Background(), "com.example.detached", res.ProcID, force)
			elapsed := time.Since(start)
			if killErr != nil {
				t.Fatalf("Kill(force=%v) failed: %v", force, killErr)
			}
			if !killRes.OK || !killRes.Exited {
				t.Fatalf("expected clean exit result, got %+v", killRes)
			}
			if elapsed > 3*time.Second {
				t.Fatalf("Kill(force=%v) took too long (%s); stdio teardown may have stalled", force, elapsed)
			}
			if mgr.ActiveCount("com.example.detached") != 0 {
				t.Fatalf("expected 0 active procs after Kill, got %d", mgr.ActiveCount("com.example.detached"))
			}
			if _, statErr := os.Stat(res.TempDir); !os.IsNotExist(statErr) {
				t.Fatalf("expected tempDir %q removed after Kill, statErr=%v", res.TempDir, statErr)
			}

			exitEv := col.waitExit(t, res.ProcID, 2*time.Second)
			if exitEv.Kind != "exit" {
				t.Fatalf("expected exit event, got %+v", exitEv)
			}
			for _, ev := range col.procEvents(res.ProcID) {
				if ev.Kind == "error" {
					t.Fatalf("closing host read pipes during teardown must not emit spurious error event: %+v", ev)
				}
			}
		})
	}
}

func waitForDetachedPID(t *testing.T, col *eventCollector, procID string, timeout time.Duration) int {
	t.Helper()
	var acc strings.Builder
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case ev := <-col.chunkCh:
			if ev.ProcID != procID || ev.Kind != "stdout" {
				continue
			}
			b, err := base64.StdEncoding.DecodeString(ev.DataBase64)
			if err != nil {
				t.Fatalf("decode stdout: %v", err)
			}
			acc.Write(b)
			if line, ok := strings.CutPrefix(strings.TrimSpace(acc.String()), "DETACHED_PID="); ok {
				if pid, perr := strconv.Atoi(strings.Fields(line)[0]); perr == nil && pid > 0 {
					return pid
				}
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for detached grandchild pid, captured=%q", acc.String())
		}
	}
}
