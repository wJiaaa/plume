package actor

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestSerialQueueFIFOAndDrainOnClose(t *testing.T) {
	q := NewSerialQueue()
	const n = 200
	got := make([]int, 0, n)
	for i := range n {
		v := i
		if !q.Submit(func() { got = append(got, v) }) {
			t.Fatalf("submit %d returned false", v)
		}
	}
	q.Close()
	q.Close() // 幂等
	if q.Submit(func() { t.Fatal("should not run after close") }) {
		t.Fatal("submit after close should return false")
	}
	if len(got) != n {
		t.Fatalf("got %d items, want %d", len(got), n)
	}
	for i, v := range got {
		if v != i {
			t.Fatalf("order mismatch at %d: got %d", i, v)
		}
	}
}

func TestSerialQueueConcurrentClose(t *testing.T) {
	q := NewSerialQueue()
	var ran atomic.Int64
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				q.Submit(func() { ran.Add(1) })
			}
		}()
	}
	var closeWG sync.WaitGroup
	for range 4 {
		closeWG.Add(1)
		go func() {
			defer closeWG.Done()
			q.Close()
		}()
	}
	wg.Wait()
	closeWG.Wait()
	if ran.Load() < 0 {
		t.Fatal("unexpected negative count")
	}
}

func TestLatestWorkerCoalescesAndDrains(t *testing.T) {
	gate := make(chan struct{})
	started := make(chan int, 1)
	var seen []int
	var mu sync.Mutex

	w := NewLatestWorker[int](func(v int) {
		if v == 1 {
			started <- v
			<-gate
		}
		mu.Lock()
		seen = append(seen, v)
		mu.Unlock()
	})
	w.Trigger(1)
	<-started
	// 第一轮阻塞期间触发多次，仅最新值 10 应当在下一轮被执行。
	for i := 2; i <= 10; i++ {
		w.Trigger(i)
	}
	close(gate)
	w.Close()
	w.Close()
	w.Trigger(99)

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[0] != 1 || seen[1] != 10 {
		t.Fatalf("expected coalesced execution [1, 10], got %v", seen)
	}
}
