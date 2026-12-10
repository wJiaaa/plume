// t3_waiter_lifecycle_test.go 回归验证文件解析等待者的窗口归属隔离，以及窗口关闭销毁时自动移除等待者且不再向已关闭窗回投。
package filelink

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestT3WorkspaceWaiterWindowOwnershipAndCleanupOnDestroy(t *testing.T) {
	dir := t.TempDir()
	targetFile := filepath.Join(dir, "demo.go")
	if err := os.WriteFile(targetFile, []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	absDir = filepath.Clean(absDir)

	var index WorkspaceIndexStore
	// 暂挂后台扫描槽位，确保两窗口都能在扫描完成前进入 Waiters 队列。
	resume := pauseScans(t, &index)
	resumed := false
	defer func() {
		if !resumed {
			resume()
		}
	}()

	var ctx1, ctx2 *ui.Context
	var rev1, rev2 uint64
	w1 := ui.NewTester(func() {
		ctx1 = ui.Current()
		ui.Text(func() string {
			rev1 = index.RevisionFor(ctx1)
			return fmt.Sprintf("w1=%d", rev1)
		})
	}, 200, 60)
	defer w1.Close()
	w1.Frame()

	w2 := ui.NewTester(func() {
		ctx2 = ui.Current()
		ui.Text(func() string {
			rev2 = index.RevisionFor(ctx2)
			return fmt.Sprintf("w2=%d", rev2)
		})
	}, 200, 60)
	w2.Frame()

	if ctx1 == nil || ctx2 == nil || ctx1 == ctx2 {
		t.Fatalf("两窗口应拥有互异的非空 ui.Context: ctx1=%p ctx2=%p", ctx1, ctx2)
	}

	// 两窗口分别登记工作区根等待者与单路径查询等待者。
	if _, ready := index.Locate(dir, "demo.go", ctx1); ready {
		t.Fatal("扫描槽被占满时首个 Locate 不应立即 ready")
	}
	if _, ready := index.Locate(dir, "demo.go", ctx2); ready {
		t.Fatal("扫描槽被占满时第二个 Locate 不应立即 ready")
	}
	if _, ready := index.Locate("", targetFile, ctx1); ready {
		t.Fatal("绝对路径探测在槽满时不应立即 ready")
	}
	if _, ready := index.Locate("", targetFile, ctx2); ready {
		t.Fatal("绝对路径探测在槽满时不应立即 ready")
	}

	// 校验关闭前两窗口各自归属 revSigs / Roots.Waiters / Queries.waiters。
	index.Mu.Lock()
	_, sig1Before := index.revSigs[ctx1]
	_, sig2Before := index.revSigs[ctx2]
	rootEntry := index.Roots[absDir]
	_, rootW1Before := rootEntry.Waiters[ctx1]
	_, rootW2Before := rootEntry.Waiters[ctx2]
	qEntry := index.Queries["\x00"+filepath.Clean(targetFile)]
	_, qW1Before := qEntry.waiters[ctx1]
	_, qW2Before := qEntry.waiters[ctx2]
	index.Mu.Unlock()
	if !sig1Before || !sig2Before || !rootW1Before || !rootW2Before || !qW1Before || !qW2Before {
		t.Fatalf("关闭前两窗口应全部登记为等待者: sig=(%v,%v) root=(%v,%v) query=(%v,%v)",
			sig1Before, sig2Before, rootW1Before, rootW2Before, qW1Before, qW2Before)
	}

	// 在扫描完成前销毁窗口 2。
	w2.Close()

	// 断言窗口 2 销毁后其等待者与 revSig 自动彻底移除，且窗口 1 完整保留。
	index.Mu.Lock()
	_, sig1After := index.revSigs[ctx1]
	_, sig2After := index.revSigs[ctx2]
	_, rootW1After := rootEntry.Waiters[ctx1]
	_, rootW2After := rootEntry.Waiters[ctx2]
	_, qW1After := qEntry.waiters[ctx1]
	_, qW2After := qEntry.waiters[ctx2]
	index.Mu.Unlock()

	if !sig1After || !rootW1After || !qW1After {
		t.Fatalf("窗口 2 销毁不得影响活跃窗口 1 的等待者归属: sig1=%v rootW1=%v qW1=%v", sig1After, rootW1After, qW1After)
	}
	if sig2After || rootW2After || qW2After {
		t.Fatalf("窗口 2 销毁后其 revSig/Waiters 应自动移除不泄漏: sig2=%v rootW2=%v qW2=%v", sig2After, rootW2After, qW2After)
	}

	// 放开扫描槽位：仅活跃窗口 1 收到更新通知，已关闭窗口 2 不被回投、不崩溃。
	resume()
	resumed = true

	deadline := time.After(2 * time.Second)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		w1.Frame()
		matches, ready := index.Locate(dir, "demo.go", ctx1)
		if ready && len(matches) == 1 && rev1 > 0 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("等待活跃窗口 1 收到后台索引刷新超时: rev1=%d", rev1)
		case <-ticker.C:
		}
	}
	if rev2 != 0 {
		t.Fatalf("已关闭窗口 2 不应再收到修订号回投: rev2=%d", rev2)
	}
	if got := w1.Untracked(); len(got) > 0 {
		t.Fatalf("Untracked: %v", got)
	}
	if got := w1.OwnedWrites(); len(got) > 0 {
		t.Fatalf("OwnedWrites: %v", got)
	}
	if got := w1.StaticEffects(); len(got) > 0 {
		t.Fatalf("StaticEffects: %v", got)
	}
}
