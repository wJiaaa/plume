package symbols

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSingleflightCallerCancelDoesNotPoisonPeers(t *testing.T) {
	ws := t.TempDir()
	writeSrc(t, filepath.Join(ws, "main.go"), []byte("package main\nfunc AlphaFunc() {}\n"))

	entered := make(chan struct{})
	release := make(chan struct{})
	var scanCalls atomic.Int32

	ix := NewIndexer(IndexerOptions{ScanTimeout: 5 * time.Second})
	ix.scanHook = func(ctx context.Context, _ string) {
		if scanCalls.Add(1) == 1 {
			close(entered)
			<-release
		}
	}

	// 首个调用者使用可取消 ctx；第二个调用者共享同一单飞调用。
	ctx1, cancel1 := context.WithCancel(context.Background())
	err1Ch := make(chan error, 1)
	go func() {
		_, err := ix.GetOrBuild(ctx1, ws)
		err1Ch <- err
	}()

	<-entered

	type res2 struct {
		idx *WorkspaceIndex
		err error
	}
	res2Ch := make(chan res2, 1)
	go func() {
		idx, err := ix.GetOrBuild(context.Background(), ws)
		res2Ch <- res2{idx: idx, err: err}
	}()

	// 确保等待者已挂载到 inflight，再取消首个调用者。
	waitForInflight := time.NewTimer(2 * time.Second)
	defer waitForInflight.Stop()
	cancel1()

	select {
	case err := <-err1Ch:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("first caller expected context.Canceled, got %v", err)
		}
	case <-waitForInflight.C:
		t.Fatal("first caller did not return promptly on cancel")
	}

	// 放行单飞扫描：第二个调用者必须正常收到完整符号结果且仅扫描 1 次！
	close(release)
	select {
	case r := <-res2Ch:
		if r.err != nil || r.idx == nil || len(r.idx.Symbols) != 1 || r.idx.Symbols[0].Name != "AlphaFunc" {
			t.Fatalf("second caller must succeed despite first caller cancel: res=%+v", r)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("second caller timed out")
	}
	if got := scanCalls.Load(); got != 1 {
		t.Fatalf("expected singleflight scan count 1, got %d", got)
	}
}

func TestGenerationPreventsStaleScanFromOverwritingRebuild(t *testing.T) {
	ws := t.TempDir()
	filePath := filepath.Join(ws, "a.go")
	writeSrc(t, filePath, []byte("package a\nfunc OldSymbol() {}\n"))

	oldScanStarted := make(chan struct{})
	allowOldScanFinish := make(chan struct{})
	var callNum atomic.Int32

	ix := NewIndexer(IndexerOptions{ScanTimeout: 5 * time.Second})
	ix.scanHook = func(_ context.Context, _ string) {
		n := callNum.Add(1)
		if n == 1 {
			close(oldScanStarted)
			<-allowOldScanFinish
		}
	}

	// 启动慢速旧扫描。
	oldDone := make(chan struct{})
	go func() {
		defer close(oldDone)
		_, _ = ix.GetOrBuild(context.Background(), ws)
	}()
	<-oldScanStarted

	// 期间修改文件并触发 Rebuild(force=true)，先一步完成新扫描。
	writeSrc(t, filePath, []byte("package a\nfunc NewSymbol() {}\n"))
	rebuilt, err := ix.Rebuild(context.Background(), ws)
	if err != nil || len(rebuilt.Symbols) != 1 || rebuilt.Symbols[0].Name != "NewSymbol" {
		t.Fatalf("Rebuild failed: idx=%+v err=%v", rebuilt, err)
	}

	// 放行旧扫描完成：旧扫描绝对不能覆写 Rebuild 产出的新缓存！
	close(allowOldScanFinish)
	<-oldDone

	cached, err := ix.GetOrBuild(context.Background(), ws)
	if err != nil || !cached.Stats.CacheHit || len(cached.Symbols) != 1 || cached.Symbols[0].Name != "NewSymbol" {
		t.Fatalf("stale scan overwrote newer Rebuild cache! got idx=%+v err=%v", cached, err)
	}
}

func TestSingleflightPanicRecoversCleansInflightAndReturnsClonedSymbols(t *testing.T) {
	ws := t.TempDir()
	writeSrc(t, filepath.Join(ws, "b.go"), []byte("package b\nfunc SafeFunc() {}\nfunc SecondFunc() {}\n"))

	var shouldPanic atomic.Bool
	shouldPanic.Store(true)
	ix := NewIndexer(IndexerOptions{ScanTimeout: 5 * time.Second})
	ix.scanHook = func(_ context.Context, _ string) {
		if shouldPanic.Load() {
			panic("boom during scan")
		}
	}

	// 1. 扫描 panic 时，并发等待者绝不能死锁，inflight 必须被 defer 清理，且后续调用能恢复成功。
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := ix.GetOrBuild(context.Background(), ws)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err == nil || !strings.Contains(err.Error(), "panic") {
			t.Fatalf("expected recovered panic error, got %v", err)
		}
	}

	// 解除 panic 后下一次调用必须干净重建成功。
	shouldPanic.Store(false)
	idx1, err := ix.GetOrBuild(context.Background(), ws)
	if err != nil || len(idx1.Symbols) != 2 {
		t.Fatalf("recovery GetOrBuild failed: idx=%+v err=%v", idx1, err)
	}

	// 2. 外部修改返回的 Symbols 切片绝不能污染缓存或其他并发调用者。
	origName := idx1.Symbols[0].Name
	idx1.Symbols[0].Name = "MUTATED_BY_CALLER"

	idx2, err := ix.GetOrBuild(context.Background(), ws)
	if err != nil || !idx2.Stats.CacheHit || idx2.Symbols[0].Name != origName {
		t.Fatalf("cache Symbols slice was mutated by caller! got=%q want=%q", idx2.Symbols[0].Name, origName)
	}

	// 3. 验证 readRegularFileBounded 拒绝目录并限制超 MaxFileBytes 文件。
	dirPath := filepath.Join(ws, "adir")
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, tooLarge, ok := readRegularFileBounded(dirPath, MaxFileBytes); ok || tooLarge {
		t.Fatalf("directory must not pass readRegularFileBounded: tooLarge=%v ok=%v", tooLarge, ok)
	}
	bigPath := filepath.Join(ws, "giant.go")
	writeSrc(t, bigPath, []byte("package b\n"+strings.Repeat("a", int(MaxFileBytes)+32)))
	if _, tooLarge, ok := readRegularFileBounded(bigPath, MaxFileBytes); ok || !tooLarge {
		t.Fatalf("oversized file must be flagged tooLarge=true ok=false, got tooLarge=%v ok=%v", tooLarge, ok)
	}
}
