// close_cleanup_regression_test.go 覆盖关闭接管在途启动、并发 Close 等待、Refresh 清理汇入与关停错误广播回归测试。
package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// P0-1b：启动进行中调用 Close 必须接管并撤销在途启动，Close 返回后零新增子进程；并发 Refresh/Close 有界退出。
func TestP0_1_CloseOwnsPendingStartAndConcurrentRefreshClose(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{ID: "fixture.pending", KeyID: "k1", PrivateKey: priv})

	base := newTestControlledLauncher(stagingDir, binSHA)
	inLaunch := make(chan struct{})
	unblockLaunch := make(chan struct{})
	var closeReturned atomic.Bool
	var launchedAfterClose atomic.Int64

	gl := &gatedLauncher{
		inner: base,
		onLaunch: func(_ context.Context, _ VerifiedImage) error {
			close(inLaunch)
			// 模拟启动器内部尚在收尾，在 unblockLaunch 后才返回（即便是忽略 ctx 的启动器，Close 也必须等其结束并立即回收）。
			<-unblockLaunch
			return nil
		},
		afterHook: func(_ int) {
			if closeReturned.Load() {
				launchedAfterClose.Add(1)
			}
		},
	}

	host := New(Config{
		DataDir:     dataDir,
		StagingDir:  stagingDir,
		Launcher:    gl,
		CloseBudget: 3 * time.Second,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
		},
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	callDone := make(chan error, 1)
	go func() {
		_, err := host.Call(context.Background(), "fixture.pending/echo", json.RawMessage(`{"text":"race"}`))
		callDone <- err
	}()
	<-inLaunch

	closeDone := make(chan error, 1)
	go func() {
		err := host.Close(context.Background())
		closeReturned.Store(true)
		closeDone <- err
	}()

	// Close 在启动未收束前不得提前返回成功。
	select {
	case err := <-closeDone:
		t.Fatalf("Close returned prematurely before pending start settled: err=%v", err)
	case <-time.After(60 * time.Millisecond):
	}

	// 同时并发调用 Refresh 验证锁序统一无死锁且受 Close 拦截。
	var refreshWG sync.WaitGroup
	for i := 0; i < 4; i++ {
		refreshWG.Add(1)
		go func() {
			defer refreshWG.Done()
			_, _ = host.Refresh(context.Background())
		}()
	}

	close(unblockLaunch)

	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close deadlocked waiting for pending start")
	}
	refreshWG.Wait()
	if err := <-callDone; err == nil {
		t.Fatal("Call during Close must fail")
	}
	if launchedAfterClose.Load() != 0 {
		t.Fatalf("Close returned before launcher finished; children launched afterwards=%d", launchedAfterClose.Load())
	}
	if host.Stats().RunningProcs != 0 {
		t.Fatalf("expected 0 running procs after Close, got %d", host.Stats().RunningProcs)
	}
	base.assertZeroResidualProcesses(t)
}

// P0-1c：阻塞启动期间，所有并发/重复 Close 调用（含第二次调用）均必须共享等待全部启动与进程预留归零，
// 绝不可提前返回 nil；短超时调用者必须返回错误且不得破坏其他调用者与后台继续完成回收。
func TestP0_1_AllCloseCallersWaitForCleanup(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{ID: "fixture.closeall", KeyID: "k1", PrivateKey: priv})

	base := newTestControlledLauncher(stagingDir, binSHA)
	inLaunch := make(chan struct{})
	unblockLaunch := make(chan struct{})
	gl := &gatedLauncher{
		inner: base,
		onLaunch: func(_ context.Context, _ VerifiedImage) error {
			close(inLaunch)
			<-unblockLaunch
			return nil
		},
	}

	host := New(Config{
		DataDir:     dataDir,
		StagingDir:  stagingDir,
		Launcher:    gl,
		CloseBudget: 4 * time.Second,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
		},
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	callErrCh := make(chan error, 1)
	go func() {
		_, err := host.Call(context.Background(), "fixture.closeall/echo", json.RawMessage(`{"text":"pending"}`))
		callErrCh <- err
	}()
	<-inLaunch

	if got := host.Stats().RunningProcs; got != 1 {
		t.Fatalf("expected 1 startup reservation before Close, got %d", got)
	}

	// 第一个长超时 Close 与第二个并发长超时 Close 同时发起。
	close1Ch := make(chan error, 1)
	go func() {
		close1Ch <- host.Close(context.Background())
	}()
	close2Ch := make(chan error, 1)
	go func() {
		close2Ch <- host.Close(context.Background())
	}()

	// 第三个短超时 Close 在清理未完成时必须返回超时错误，绝不能提前返回 nil。
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer shortCancel()
	if err := host.Close(shortCtx); err == nil {
		t.Fatalf("short-budget Close returned nil while startup reservation=%d still active", host.Stats().RunningProcs)
	}

	// 阻塞启动尚未放行前，第一与第二个 Close 均不得提前返回。
	select {
	case err := <-close1Ch:
		t.Fatalf("first Close returned early before cleanup settled: err=%v reserved=%d", err, host.Stats().RunningProcs)
	case err := <-close2Ch:
		t.Fatalf("second Close returned early before cleanup settled: err=%v reserved=%d", err, host.Stats().RunningProcs)
	case <-time.After(60 * time.Millisecond):
	}

	// 放行启动器后，两个 Close 均等待全部回收并归零后返回 nil。
	close(unblockLaunch)
	for i, ch := range []chan error{close1Ch, close2Ch} {
		select {
		case err := <-ch:
			if err != nil {
				t.Fatalf("Close caller #%d failed after unblock: %v", i+1, err)
			}
		case <-time.After(4 * time.Second):
			t.Fatalf("Close caller #%d timed out waiting for cleanup", i+1)
		}
	}
	if err := <-callErrCh; err == nil {
		t.Fatal("in-flight Call during Close must fail")
	}
	if got := host.Stats().RunningProcs; got != 0 {
		t.Fatalf("expected 0 reservations after all Close callers finished, got %d", got)
	}
	// 全部收尾完成后再次调用 Close 必须幂等返回 nil。
	if err := host.Close(context.Background()); err != nil {
		t.Fatalf("idempotent Close after cleanup failed: %v", err)
	}
	base.assertZeroResidualProcesses(t)
}

// P0-1d：Refresh 锁内摘表后正在锁外慢回收旧实例期间调用 Close，Close 必须汇入并等待该实例 Wait 释放预留后才返回 nil。
func TestP0_1_CloseJoinsRefreshCleanup(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{ID: "fixture.refclose", KeyID: "k1", PrivateKey: priv})

	base := newTestControlledLauncher(stagingDir, binSHA)
	waitEntered := make(chan struct{})
	releaseWait := make(chan struct{})
	swl := &slowWaitLauncher{
		inner:       base,
		waitEntered: waitEntered,
		releaseWait: releaseWait,
	}

	host := New(Config{
		DataDir:       dataDir,
		StagingDir:    stagingDir,
		Launcher:      swl,
		ShutdownGrace: 150 * time.Millisecond,
		CloseBudget:   4 * time.Second,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
		},
	})
	t.Cleanup(func() {
		select {
		case <-releaseWait:
		default:
			close(releaseWait)
		}
		_ = host.Close(context.Background())
		base.assertZeroResidualProcesses(t)
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	// 启动实例并确认已进入 Wait 协程。
	if _, err := host.Call(context.Background(), "fixture.refclose/echo", json.RawMessage(`{"text":"hi"}`)); err != nil {
		t.Fatalf("initial echo failed: %v", err)
	}
	<-waitEntered

	// 删除目录并后台发起 Refresh：Refresh 锁内摘除实例，锁外 terminate 阻塞在 Wait 未放行。
	if err := os.RemoveAll(filepath.Join(pluginsDir, "fixture.refclose")); err != nil {
		t.Fatal(err)
	}
	refreshDone := make(chan error, 1)
	go func() {
		_, err := host.Refresh(context.Background())
		refreshDone <- err
	}()

	// 等到 Refresh 已把插件从目录摘除，但实例预留仍为 1。
	waitUntil(t, 2*time.Second, func() bool {
		return len(host.List().Plugins) == 0
	}, "Refresh removed deleted plugin from catalog")
	if got := host.Stats().RunningProcs; got != 1 {
		t.Fatalf("expected 1 outstanding reservation during Refresh cleanup, got %d", got)
	}

	// 短预算 Close 必须报错，绝不能在 Refresh 清理未完成时误报 nil。
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer shortCancel()
	if err := host.Close(shortCtx); err == nil {
		t.Fatalf("short Close returned nil during Refresh cleanup; outstanding reservations=%d", host.Stats().RunningProcs)
	}

	// 两个长预算 Close 均必须阻塞直到 Refresh 摘除的实例真正 Wait 返回并释放预留。
	close1Ch := make(chan error, 1)
	close2Ch := make(chan error, 1)
	go func() { close1Ch <- host.Close(context.Background()) }()
	go func() { close2Ch <- host.Close(context.Background()) }()

	select {
	case err := <-close1Ch:
		t.Fatalf("first Close returned early during Refresh cleanup: err=%v reserved=%d", err, host.Stats().RunningProcs)
	case err := <-close2Ch:
		t.Fatalf("second Close returned early during Refresh cleanup: err=%v reserved=%d", err, host.Stats().RunningProcs)
	case <-time.After(60 * time.Millisecond):
	}

	// 放行 Wait，Close 与 Refresh 必须全部干净完成且预留归 0。
	close(releaseWait)
	for i, ch := range []chan error{close1Ch, close2Ch} {
		select {
		case err := <-ch:
			if err != nil {
				t.Fatalf("Close caller #%d failed after Wait released: %v", i+1, err)
			}
		case <-time.After(4 * time.Second):
			t.Fatalf("Close caller #%d timed out after Wait released", i+1)
		}
	}
	select {
	case err := <-refreshDone:
		if err != nil {
			t.Fatalf("Refresh returned error: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("Refresh did not finish after Wait released")
	}
	if got := host.Stats().RunningProcs; got != 0 {
		t.Fatalf("expected 0 reservations after Close joined Refresh cleanup, got %d", got)
	}
	base.assertZeroResidualProcesses(t)
}

// P0-1e：后台共享关停必须保留 Child.Kill 返回的非超时清理错误，并将同一个最终结果返回给所有未超时的首次、并发与重复 Close 调用者；
// 正常清理时首次与重复 Close 返回 nil，短预算超时仍返回超时错。
func TestP0_1_CloseReportsCleanupErrorToAllCallers(t *testing.T) {
	binBytes, binSHA, tpl := buildExternalFixture(t)
	pub, priv := generateTestKeypair(t)

	t.Run("kill_error_reported_to_all_callers", func(t *testing.T) {
		dataDir := t.TempDir()
		pluginsDir := filepath.Join(dataDir, "plugins")
		stagingDir := filepath.Join(dataDir, ".plugin-staging")
		installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
			ID: "fixture.killerr", Version: "1.0.0", KeyID: "k1", PrivateKey: priv,
		})

		errCleanupBoom := errors.New("mock child kill cleanup failed")
		var child *memKillErrChild
		host := New(Config{
			DataDir:       dataDir,
			StagingDir:    stagingDir,
			ShutdownGrace: 20 * time.Millisecond,
			CloseBudget:   2 * time.Second,
			Launcher: &memChildLauncher{newChild: func() Child {
				child = newMemKillErrChild(99999, errCleanupBoom, nil)
				return child
			}},
			TrustPolicy: TrustPolicy{
				Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
			},
		})
		if _, err := host.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := host.Call(context.Background(), "fixture.killerr/echo", json.RawMessage(`{"text":"boot"}`)); err != nil {
			t.Fatalf("boot call failed: %v", err)
		}
		if got := host.Stats().RunningProcs; got != 1 {
			t.Fatalf("expected 1 running proc before Close, got %d", got)
		}

		// 并发发起首次与第二次 Close：两者均须等到清理结束且都收到同一个非超时清理错误。
		err1Ch := make(chan error, 1)
		err2Ch := make(chan error, 1)
		go func() { err1Ch <- host.Close(context.Background()) }()
		go func() { err2Ch <- host.Close(context.Background()) }()

		err1 := <-err1Ch
		err2 := <-err2Ch
		if !errors.Is(err1, errCleanupBoom) {
			t.Fatalf("first Close must return cleanup error %v, got %v", errCleanupBoom, err1)
		}
		if !errors.Is(err2, errCleanupBoom) {
			t.Fatalf("concurrent second Close must return same cleanup error %v, got %v", errCleanupBoom, err2)
		}
		if got := host.Stats().RunningProcs; got != 0 {
			t.Fatalf("expected 0 reservations after Wait completed, got %d", got)
		}
		if child == nil || child.killCalled.Load() == 0 {
			t.Fatal("expected Child.Kill to be invoked")
		}
		// 清理完成后再次重复调用 Close，仍须返回同一个非 nil 清理错误，绝不静默返回 nil。
		err3 := host.Close(context.Background())
		if !errors.Is(err3, errCleanupBoom) {
			t.Fatalf("repeated Close must return same cleanup error %v, got %v", errCleanupBoom, err3)
		}
	})

	t.Run("normal_cleanup_nil_and_short_budget_timeout", func(t *testing.T) {
		dataDir := t.TempDir()
		pluginsDir := filepath.Join(dataDir, "plugins")
		stagingDir := filepath.Join(dataDir, ".plugin-staging")
		installTestPlugin(t, pluginsDir, binBytes, binSHA, tpl, fixtureInstallOpts{
			ID: "fixture.killok", Version: "1.0.0", KeyID: "k1", PrivateKey: priv,
		})

		releaseWait := make(chan struct{})
		var child *memKillErrChild
		host := New(Config{
			DataDir:       dataDir,
			StagingDir:    stagingDir,
			ShutdownGrace: 20 * time.Millisecond,
			CloseBudget:   2 * time.Second,
			Launcher: &memChildLauncher{newChild: func() Child {
				child = newMemKillErrChild(99998, nil, releaseWait)
				return child
			}},
			TrustPolicy: TrustPolicy{
				Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"fixture."}}},
			},
		})
		t.Cleanup(func() {
			select {
			case <-releaseWait:
			default:
				close(releaseWait)
			}
			_ = host.Close(context.Background())
		})
		if _, err := host.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := host.Call(context.Background(), "fixture.killok/echo", json.RawMessage(`{"text":"boot"}`)); err != nil {
			t.Fatalf("boot call failed: %v", err)
		}

		// 短预算调用者必须因超时返错。
		shortCtx, shortCancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer shortCancel()
		if err := host.Close(shortCtx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("short-budget Close expected deadline exceeded, got %v", err)
		}

		// 确认后台关停已触发 Kill 且 Wait 阻塞在 releaseWait 上，进程名额尚未归零。
		if child == nil {
			t.Fatal("expected child to be launched")
		}
		select {
		case <-child.doneCh:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for Close to invoke Child.Kill")
		}
		if got := host.Stats().RunningProcs; got != 1 {
			t.Fatalf("expected 1 running proc reservation while Wait blocked, got %d", got)
		}

		// 长预算首次与重复调用在 Wait 放行前均须保持阻塞，放行后统一返回 nil。
		entered := make(chan struct{}, 2)
		long1Ch := make(chan error, 1)
		long2Ch := make(chan error, 1)
		go func() {
			entered <- struct{}{}
			long1Ch <- host.Close(context.Background())
		}()
		go func() {
			entered <- struct{}{}
			long2Ch <- host.Close(context.Background())
		}()
		<-entered
		<-entered
		select {
		case err := <-long1Ch:
			t.Fatalf("first long Close returned prematurely before Wait released: %v", err)
		case err := <-long2Ch:
			t.Fatalf("second long Close returned prematurely before Wait released: %v", err)
		default:
		}
		close(releaseWait)

		if err := <-long1Ch; err != nil {
			t.Fatalf("normal cleanup first long Close expected nil, got %v", err)
		}
		if err := <-long2Ch; err != nil {
			t.Fatalf("normal cleanup second long Close expected nil, got %v", err)
		}
		if err := host.Close(context.Background()); err != nil {
			t.Fatalf("normal cleanup repeated Close expected nil, got %v", err)
		}
		if got := host.Stats().RunningProcs; got != 0 {
			t.Fatalf("expected 0 reservations after normal Close, got %d", got)
		}
	})
}
