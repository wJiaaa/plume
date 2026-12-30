// preview_store_test.go 验证 PreviewStore.DrainDirtyStates 在落盘失败时的日志记录与按 StateVersion 精准回滚语义。
package preview

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncPreviewLogBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncPreviewLogBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncPreviewLogBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestPreviewStoreDrainDirtyStatesRollbackOnPersistFailure(t *testing.T) {
	store := NewPreviewStore(t.TempDir())
	const sid = "sess-drain-fail"

	if _, err := store.Upsert(PreviewSnapshot{
		ID:         "snap-same",
		SessionID:  sid,
		Title:      "Same Version",
		SourceKind: SourceHTML,
		HTML:       "<p>same</p>",
	}); err != nil {
		t.Fatalf("Upsert snap-same failed: %v", err)
	}
	if _, err := store.Upsert(PreviewSnapshot{
		ID:         "snap-advanced",
		SessionID:  sid,
		Title:      "Advanced Version",
		SourceKind: SourceHTML,
		HTML:       "<p>adv</p>",
	}); err != nil {
		t.Fatalf("Upsert snap-advanced failed: %v", err)
	}

	if _, err := store.UpdateState("snap-same", json.RawMessage(`{"secret":"v1-same"}`), true); err != nil {
		t.Fatalf("UpdateState snap-same failed: %v", err)
	}
	if _, err := store.UpdateState("snap-advanced", json.RawMessage(`{"secret":"v1-adv"}`), true); err != nil {
		t.Fatalf("UpdateState snap-advanced failed: %v", err)
	}

	// 将会话落盘目标替换为目录，确保后续 persistSession 确定性失败。
	target := store.sessionFilePath(sid)
	if err := os.Remove(target); err != nil {
		t.Fatalf("remove session file failed: %v", err)
	}
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatalf("mkdir blocking session path failed: %v", err)
	}

	var logBuf syncPreviewLogBuf
	prevWriter := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(prevWriter)

	// 先占住 ioSem，使 DrainDirtyStates 在清空内存脏标记后、完成 persistSession 失败前确定性停顿，
	// 期间并发推进 snap-advanced 至更高 StateVersion（且 DirtyForModel=false）。
	store.ioSem <- struct{}{}
	done := make(chan []PreviewStateChangeSummary, 1)
	go func() {
		done <- store.DrainDirtyStates(sid)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		s1, _ := store.Get("snap-same")
		s2, _ := store.Get("snap-advanced")
		if !s1.DirtyForModel && !s2.DirtyForModel {
			break
		}
		if time.Now().After(deadline) {
			<-store.ioSem
			t.Fatal("timed out waiting for DrainDirtyStates to clear in-memory dirty flags")
		}
		time.Sleep(time.Millisecond)
	}

	store.mutate(func(next *previewStoreState) bool {
		cp := clonePreviewSnapshot(next.byID["snap-advanced"])
		cp.State = json.RawMessage(`{"secret":"v2-adv"}`)
		cp.StateVersion++
		cp.DirtyForModel = false
		next.byID["snap-advanced"] = cp
		return true
	})

	<-store.ioSem
	changes := <-done

	if len(changes) != 2 {
		t.Fatalf("DrainDirtyStates should return drained changes without blocking main flow, got %d", len(changes))
	}

	gotSame, ok := store.Get("snap-same")
	if !ok || gotSame.StateVersion != 1 || !gotSame.DirtyForModel {
		t.Fatalf("same-version snapshot must roll back DirtyForModel=true: ok=%v ver=%d dirty=%v",
			ok, gotSame.StateVersion, gotSame.DirtyForModel)
	}
	gotAdv, ok := store.Get("snap-advanced")
	if !ok || gotAdv.StateVersion != 2 || gotAdv.DirtyForModel {
		t.Fatalf("concurrently advanced snapshot must not be rolled back: ok=%v ver=%d dirty=%v",
			ok, gotAdv.StateVersion, gotAdv.DirtyForModel)
	}

	logged := logBuf.String()
	if !strings.Contains(logged, sid) {
		t.Fatalf("expected persist failure log to include session id %q, got %q", sid, logged)
	}
	if strings.Contains(logged, "v1-same") || strings.Contains(logged, "v1-adv") {
		t.Fatalf("persist failure log must not leak state payload, got %q", logged)
	}
}
