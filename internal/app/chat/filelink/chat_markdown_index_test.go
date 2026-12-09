package filelink

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func pauseScans(t *testing.T, index *WorkspaceIndexStore) func() {
	t.Helper()
	for range WorkspaceScanConcurrency {
		index.AcquireScanSlot()
	}
	held := true
	release := func() {
		if !held {
			return
		}
		held = false
		for range WorkspaceScanConcurrency {
			index.ReleaseScanSlot()
		}
	}
	t.Cleanup(release)
	return release
}

func TestLocatePathKeepsStaleMatchOnTTLExpiry(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "abs_target.go")
	if err := os.WriteFile(file, []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var index WorkspaceIndexStore
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(2 * time.Second)
	for {
		matches, ready := index.Locate("", file, nil)
		if ready && len(matches) == 1 {
			break
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatal("等待绝对路径初始索引就绪超时")
		}
	}

	resumeScans := pauseScans(t, &index)

	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	index.Mu.Lock()
	for _, entry := range index.Queries {
		entry.at = time.Now().Add(-workspaceIndexTTL - time.Second)
	}
	index.Mu.Unlock()

	matches, ready := index.Locate("", file, nil)
	if !ready || len(matches) != 1 {
		t.Fatalf("TTL 过期重扫期间应保留旧命中，got ready=%v matches=%v", ready, matches)
	}

	resumeScans()
	deadline = time.After(2 * time.Second)
	for {
		matches, ready = index.Locate("", file, nil)
		if ready && len(matches) == 0 {
			return
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatalf("后台重扫完成后应清除已删除文件命中，got ready=%v matches=%v", ready, matches)
		}
	}
}

func TestInvalidateMidScanTriggersFollowupRescan(t *testing.T) {
	dir := t.TempDir()
	initial := filepath.Join(dir, "initial.go")
	if err := os.WriteFile(initial, []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var index WorkspaceIndexStore
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(2 * time.Second)
	for {
		matches, ready := index.Locate(dir, "initial.go", nil)
		if ready && len(matches) == 1 {
			break
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatal("等待初始工作区索引就绪超时")
		}
	}

	resumeScans := pauseScans(t, &index)

	index.Invalidate(nil)

	var refreshCalls atomic.Int32
	var round1SawAdded atomic.Bool
	errCh := make(chan error, 1)
	followupDone := make(chan struct{})
	added := filepath.Join(dir, "added.go")
	index.Invalidate(func() {
		switch refreshCalls.Add(1) {
		case 1:
			if matches, ready := index.Locate(dir, "added.go", nil); ready && len(matches) > 0 {
				round1SawAdded.Store(true)
			}
			if err := os.WriteFile(added, []byte("package demo\n"), 0o644); err != nil {
				select {
				case errCh <- err:
				default:
				}
			}
		case 2:
			close(followupDone)
		}
	})

	resumeScans()
	select {
	case err := <-errCh:
		t.Fatal(err)
	case <-followupDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("扫描中并发 Invalidate 未触发自动补扫，refreshCalls=%d", refreshCalls.Load())
	}

	if round1SawAdded.Load() {
		t.Fatal("首轮扫描不应提前看到 added.go")
	}
	matches, ready := index.Locate(dir, "added.go", nil)
	if !ready || len(matches) != 1 || matches[0].RelPath != "added.go" {
		t.Fatalf("补扫完成后应命中新增文件 added.go，got ready=%v matches=%v", ready, matches)
	}
	if got := refreshCalls.Load(); got != 2 {
		t.Fatalf("期望首轮扫描与自动补扫各回调一次，got=%d", got)
	}
}

func TestRevisionForEvictsColdOnlyAndKeepsActiveSignal(t *testing.T) {
	var index WorkspaceIndexStore
	var activeCtx *ui.Context
	var activeRev uint64

	tt := ui.NewTester(func() {
		activeCtx = ui.Current()
		ui.Text(func() string {
			activeRev = index.RevisionFor(activeCtx)
			return fmt.Sprintf("rev=%d", activeRev)
		})
	}, 240, 80)
	tt.Frame()

	// 模拟 70 个瞬时窗口上下文已卸载（refs 归零），不应误杀活跃窗口的 revSig。
	index.Mu.Lock()
	for range 70 {
		coldCtx := &ui.Context{}
		index.revSigs[coldCtx] = &revSigEntry{sig: ui.NewSignal(uint64(0)), refs: 0}
	}
	index.Mu.Unlock()

	// 触发一次新窗口加入以激活冷条目清理。
	other := ui.NewTester(func() {
		otherCtx := ui.Current()
		ui.Text(func() string { return fmt.Sprintf("r=%d", index.RevisionFor(otherCtx)) })
	}, 120, 40)
	other.Frame()
	other.Close()

	index.Mu.Lock()
	_, activeKept := index.revSigs[activeCtx]
	mapLen := len(index.revSigs)
	index.Mu.Unlock()
	if !activeKept {
		t.Fatal("冷条目淘汰误杀了仍在活跃监听的窗口 revSig")
	}
	if mapLen > 10 {
		t.Fatalf("冷条目应已被淘汰回收，got mapLen=%d", mapLen)
	}

	nextRev := index.Revision.Add(1)
	index.notifyWorkspaceWaiters(nil, nextRev)
	tt.Frame()
	if activeRev != nextRev {
		t.Fatalf("活跃窗口应在通知后刷新修订号，got=%d want=%d", activeRev, nextRev)
	}
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("Untracked: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("OwnedWrites: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("StaticEffects: %v", got)
	}
}
