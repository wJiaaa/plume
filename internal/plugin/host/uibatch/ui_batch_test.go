package uibatch

import (
	"testing"
	"time"
)

func TestUIBatchClockRollbackDispatchesImmediately(t *testing.T) {
	b := NewUIBatch(UIBatchConfig{
		Deliver:     func(fn func()) { fn() },
		MinInterval: 16 * time.Millisecond,
	})
	defer b.Close()

	b.mu.Lock()
	b.lastDelivery = time.Now().Add(10 * time.Second)
	b.dirty = true
	dispatchNow := b.scheduleLocked()
	b.mu.Unlock()
	if !dispatchNow {
		t.Fatal("系统时钟回拨时 UIBatch 应立即派发而非挂起等待")
	}
}
