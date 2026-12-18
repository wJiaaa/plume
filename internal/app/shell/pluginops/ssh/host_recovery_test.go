// host_recovery_test.go 验证主机库启动时没能打开（比如数据目录读写不了）时，找回入口照样留着，修好后点「找回」能重试打开并合并。
package ssh

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"plume/internal/plugin/runtime/capext/sshhost"
)

// 数据目录当时是个文件、主机库打不开：要算 1 份待找回、留着「找回」，还打不开时如实报错；
// 修好后不用重启，点「找回」就重试打开，打开时并好的挪旁备份也算进这次的结果；应用关闭后不再报错，也不再留入口。
func TestHostRecoveryRetriesOpenAfterStoreFailedToOpen(t *testing.T) {
	a, rt, root := newStandaloneAppAndRT(t, nil)
	dataDir := filepath.Join(root, "data")
	if err := os.WriteFile(dataDir, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := New(Deps{App: a, RT: rt, DataDir: dataDir})
	t.Cleanup(h.Close)
	if h.EnsureService("") != nil {
		t.Fatal("数据目录是个文件时主机库应打不开")
	}
	if !h.HostRecoveryPending() || h.LockedHostBackups() != 1 {
		t.Fatalf("主机库打不开时要留「找回」，pending=%v locked=%d", h.HostRecoveryPending(), h.LockedHostBackups())
	}
	if _, err := h.RetryHostRecovery(); !errors.Is(err, ErrHostStoreUnavailable) {
		t.Fatalf("还打不开时应如实报错，got=%v", err)
	}

	// 修好：换成真正的目录，里面有一份挪旁的主机库（用当前主密钥写的，打开时就能并回来）。
	if err := os.Remove(dataDir); err != nil {
		t.Fatal(err)
	}
	seedAsideLibrary(t, dataDir)
	res, err := h.RetryHostRecovery()
	if err != nil || res != (sshhost.MergeResult{Added: 1, Libraries: 1}) {
		t.Fatalf("修好后点「找回」应打开并并回挪旁的主机库，res=%+v err=%v", res, err)
	}
	if h.HostRecoveryPending() || h.LockedHostBackups() != 0 {
		t.Fatalf("并好后不再留「找回」，pending=%v locked=%d", h.HostRecoveryPending(), h.LockedHostBackups())
	}
	h.Close()
	if _, err := h.RetryHostRecovery(); err != nil || h.HostRecoveryPending() {
		t.Fatalf("应用关闭后不再报错、不再留入口，err=%v", err)
	}
}

// seedAsideLibrary 在 dir 里存一台主机，再把主机库改名成挪旁备份（.bad-<ts>），模拟打开时要并回来的那份。
func seedAsideLibrary(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := sshhost.OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Upsert(sshhost.HostInput{Name: "aside", Address: "198.51.100.9", Port: 22, User: "ops", Password: "secret"}); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(dir, "ssh-hosts.vault")
	if err := os.Rename(lib, lib+".bad-1000"); err != nil {
		t.Fatal(err)
	}
}
