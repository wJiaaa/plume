// store_merge_test.go 走打开主机库的整条路径（盘上摆好当前库与挪旁备份、重新打开），验证合并时不会悄悄丢主机：
// 同一份备份里同端点的几台都保留、改过地址的主机不会被指向原地址的另一台盖掉、不同跳板机后面的同一个内网地址各算一台。
package sshhost

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// mergeTestMaster 是这组测试里当前库与挪旁备份共用的 vault.key。
var mergeTestMaster = bytes.Repeat([]byte{0x5a}, 32)

// seedBackups 在空数据目录里摆好 vault.key、当前库与几份挪旁备份（排在前面的挪旁得晚），返回数据目录；current 为空时不摆当前库。
func seedBackups(t *testing.T, current []Host, backups ...[]Host) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "vault.key"), mergeTestMaster, 0o600); err != nil {
		t.Fatal(err)
	}
	if len(current) > 0 {
		writeLibrary(t, dir, hostsVaultFilename, current)
	}
	for i, hosts := range backups {
		writeLibrary(t, dir, fmt.Sprintf("%s.bad-%d", hostsVaultFilename, 1000-i), hosts)
	}
	return dir
}

// writeLibrary 用 mergeTestMaster 加密一份主机库写到数据目录里。
func writeLibrary(t *testing.T, dir, name string, hosts []Host) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), sealLibraryWith(t, mergeTestMaster, hostDBPayload{Hosts: hosts}), 0o600); err != nil {
		t.Fatal(err)
	}
}

// openWithBackups 摆好盘面后打开主机库：打开时就会把解得开的备份按挪旁时间从新到旧并进来。
func openWithBackups(t *testing.T, current []Host, backups ...[]Host) *Store {
	t.Helper()
	st, err := openStoreWithClock(seedBackups(t, current, backups...), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func endpointHost(id, name string, updated int64) Host {
	return Host{ID: id, Name: name, Address: "10.0.0.1", Port: 22, User: "ops", UpdatedAt: updated}
}

// 同一份备份里本来就有两台同端点的主机：一台与当前库那台配对（较新的为准），另一台照样加回来，不随备份里的排列顺序变。
func TestOpenMergeKeepsEverySameEndpointHostInBackup(t *testing.T) {
	older, newer := endpointHost("b1", "older", 100), endpointHost("b2", "newer", 300)
	for _, order := range [][]Host{{older, newer}, {newer, older}} {
		st := openWithBackups(t, []Host{endpointHost("c", "current", 200)}, order)
		if got := hostNames(st); !slices.Equal(got, []string{"newer", "older"}) {
			t.Fatalf("两台都应保留、当前那台改用较新的版本，备份顺序 %s/%s，got=%v", order[0].Name, order[1].Name, got)
		}
	}
	// 备份里两台都比当前那台旧：一台与当前那台配对（当前的为准），另一台照样加回来，不能两台都被吞掉。
	b100, b150 := endpointHost("b1", "b-100", 100), endpointHost("b2", "b-150", 150)
	for _, order := range [][]Host{{b100, b150}, {b150, b100}} {
		st := openWithBackups(t, []Host{endpointHost("c", "current", 200)}, order)
		if got := hostNames(st); !slices.Equal(got, []string{"b-100", "current"}) {
			t.Fatalf("两台都比当前旧时只配对一台，另一台要加回来，备份顺序 %s/%s，got=%v", order[0].Name, order[1].Name, got)
		}
	}
}

// 主机在较新的备份里改过地址：更旧的备份里指向原地址的另一台主机不会被当成它，两台都在。
func TestOpenMergeDoesNotPairByStaleAddress(t *testing.T) {
	moved := endpointHost("id1", "moved", 200)
	moved.Address = "10.0.0.2"
	st := openWithBackups(t, []Host{endpointHost("id1", "moved", 100)},
		[]Host{moved},
		[]Host{endpointHost("id2", "other", 250)},
	)
	if got := hostNames(st); !slices.Equal(got, []string{"moved", "other"}) {
		t.Fatalf("改过地址的主机与指向原地址的另一台都应保留，got=%v", got)
	}
}

// 不同跳板机后面的同一个内网地址是两台主机，不能配成一台；跳板机写法只差大小写与空白时算同一台。
func TestOpenMergeTellsHostsApartByProxyJump(t *testing.T) {
	prod := endpointHost("p", "prod", 100)
	prod.ProxyJump = "bastion-prod"
	staging := endpointHost("s", "staging", 200)
	staging.ProxyJump = "bastion-staging"
	st := openWithBackups(t, []Host{prod}, []Host{staging})
	if got := hostNames(st); !slices.Equal(got, []string{"prod", "staging"}) {
		t.Fatalf("跳板机不同应各自保留，got=%v", got)
	}

	again := endpointHost("s2", "prod-again", 300)
	again.ProxyJump = " Bastion-Prod "
	st = openWithBackups(t, []Host{prod}, []Host{again})
	if got := hostNames(st); !slices.Equal(got, []string{"prod-again"}) {
		t.Fatalf("跳板机写法只差大小写与空白时算同一台、以较新的为准，got=%v", got)
	}
}
