// store_merge_retry_test.go 验证合并结果怎么报给用户、失败后怎么再试：同一台主机被几份备份改过只算一次；同端点有几台时留下的总是最近改过的；
// 备份里的主机当前库都有时也报「并好了几份」；备份一时读不出或没能落盘时记下待重试，处理好后不用重启再点「找回」就能并好。
package sshhost

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

// 同一台主机被两份备份改过只算一次更新；这次新加回来的主机又被更旧的备份改过，只算新加一台。
func TestOpenMergeCountsEachHostOnceAcrossBackups(t *testing.T) {
	st := openWithBackups(t, []Host{endpointHost("c", "v100", 100)},
		[]Host{endpointHost("c", "v200", 200)},
		[]Host{endpointHost("c", "v300", 300)},
	)
	if added, updated := st.TakeMergedHosts(); added != 0 || updated != 1 || !slices.Equal(hostNames(st), []string{"v300"}) {
		t.Fatalf("同一台被两份备份改过只算一次、以最新的为准，added=%d updated=%d got=%v", added, updated, hostNames(st))
	}
	st = openWithBackups(t, nil,
		[]Host{endpointHost("x", "x-old", 100)},
		[]Host{endpointHost("x", "x-new", 200)},
	)
	if added, updated := st.TakeMergedHosts(); added != 1 || updated != 0 || !slices.Equal(hostNames(st), []string{"x-new"}) {
		t.Fatalf("新加回来的主机又被更旧的备份改过只算新加一台，added=%d updated=%d got=%v", added, updated, hostNames(st))
	}
}

// 当前库同端点有两台、备份里有一台夹在两者之间的版本：不管当前库怎么排列，都换掉最旧的那台，留下两边最近改过的两份。
func TestOpenMergeKeepsNewestVersionsAtSharedEndpoint(t *testing.T) {
	c1, c2 := endpointHost("c1", "c1-v100", 100), endpointHost("c2", "c2-v300", 300)
	for _, current := range [][]Host{{c1, c2}, {c2, c1}} {
		st := openWithBackups(t, current, []Host{endpointHost("b", "b-v200", 200)})
		if got := hostNames(st); !slices.Equal(got, []string{"b-v200", "c2-v300"}) {
			t.Fatalf("应留下最近改过的两份，当前库顺序 %s/%s，got=%v", current[0].ID, current[1].ID, got)
		}
		for _, h := range st.ListPublic("", "") {
			if h.Name == "b-v200" && h.ID != "c1" {
				t.Fatalf("备份版本应沿用被换掉那台的 ID，got=%s", h.ID)
			}
		}
	}
}

// 备份里的主机当前库都有、而且不比当前新：并好后也报并了几份，让结果提示说得出「主机都已在列表里」，而不是一声不吭。
func TestRetryRecoveryReportsLibraryWithNothingNew(t *testing.T) {
	st := openWithBackups(t, []Host{endpointHost("c", "current", 300)})
	writeLibrary(t, st.dir, hostsVaultFilename+".bad-2000", []Host{endpointHost("c", "stale", 100)})
	res, err := st.RetryRecovery()
	if err != nil || res != (MergeResult{Libraries: 1}) || st.LockedBackups() != 0 || !slices.Equal(hostNames(st), []string{"current"}) {
		t.Fatalf("应并好 1 份、没有新加也没有更新，res=%+v err=%v locked=%d got=%v", res, err, st.LockedBackups(), hostNames(st))
	}
}

// 较旧的备份一时读不出（没有读取权限）：较新的照常并好落盘，报「读不出」而不是「写不进去」，记下待重试；权限修好后再点就并好。
func TestRetryRecoveryStopsAtUnreadableBackupAndReportsIt(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("读权限测试仅在非 root Unix 上执行")
	}
	st := openWithBackups(t, []Host{endpointHost("c", "current", 100)})
	writeLibrary(t, st.dir, hostsVaultFilename+".bad-2001", []Host{{ID: "n", Name: "newer", Address: "10.0.0.2", Port: 22, User: "ops", UpdatedAt: 50}})
	older := filepath.Join(st.dir, hostsVaultFilename+".bad-2000")
	writeLibrary(t, st.dir, filepath.Base(older), []Host{{ID: "o", Name: "older", Address: "10.0.0.3", Port: 22, User: "ops", UpdatedAt: 40}})
	if err := os.Chmod(older, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(older, 0o600) })

	res, err := st.RetryRecovery()
	if res.Added != 1 || !errors.Is(err, errBackupUnreadable) || errors.Is(err, ErrMergeNotSaved) || !st.RecoveryPending() || st.LockedBackups() != 1 {
		t.Fatalf("较新的应并好、读不出的那份报读不出并待重试，res=%+v err=%v locked=%d", res, err, st.LockedBackups())
	}
	if err := os.Chmod(older, 0o600); err != nil {
		t.Fatal(err)
	}
	if res, err := st.RetryRecovery(); res.Added != 1 || err != nil || st.RecoveryPending() || !slices.Equal(hostNames(st), []string{"current", "newer", "older"}) {
		t.Fatalf("权限修好后再点应并好，res=%+v err=%v got=%v", res, err, hostNames(st))
	}
}

// 打开主机库时数据目录只读、解得开的备份并好了却没能落盘：照常打开当前库、撤回合并，记下待重试，
// 设置页据此留「找回」；目录修好后不用重启，再点就并好。
func TestOpenWithUnsavedMergeLeavesRetryPending(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("只读目录权限测试仅在非 root Unix 上执行")
	}
	dir := seedBackups(t, []Host{endpointHost("c", "current", 100)}, []Host{{ID: "b", Name: "backup", Address: "10.0.0.9", Port: 22, User: "ops", UpdatedAt: 50}})
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	st, err := openStoreWithClock(dir, time.Now)
	if err != nil {
		t.Fatalf("合并没能落盘不应让主机库打不开：%v", err)
	}
	if !st.RecoveryPending() || st.LockedBackups() != 1 || !slices.Equal(hostNames(st), []string{"current"}) {
		t.Fatalf("应撤回合并、记下待重试，pending=%v locked=%d got=%v", st.RecoveryPending(), st.LockedBackups(), hostNames(st))
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if res, err := st.RetryRecovery(); err != nil || res.Added != 1 || st.RecoveryPending() || st.LockedBackups() != 0 {
		t.Fatalf("目录修好后再点应并好，res=%+v err=%v locked=%d", res, err, st.LockedBackups())
	}
}
