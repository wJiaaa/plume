// remote_state_silent_fetch_test.go 回归测试可取消后台静默 fetch 的节流、失败指数退避、取消不惩罚与单飞互斥。
package gitutil

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSilentFetchTrackerThrottleBackoffCancelAndSingleFlight(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	advance := func(d time.Duration) {
		nowMu.Lock()
		now = now.Add(d)
		nowMu.Unlock()
	}
	clock := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}

	var fetchCalls atomic.Int32
	var fetchErr error
	var fetchMu sync.Mutex

	tracker := NewSilentFetchTracker(60*time.Second, 30*time.Second, 120*time.Second)
	tracker.now = clock
	tracker.fetchFn = func(ctx context.Context, _ string) error {
		fetchCalls.Add(1)
		fetchMu.Lock()
		err := fetchErr
		fetchMu.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	tracker.distanceFn = func(_ context.Context, _ string) (string, int, int) {
		return "origin/main", 2, 3
	}

	// 1. 首次成功返回远端距离，并在节流窗口内跳过第二次调用。
	dist, ok := tracker.Fetch(context.Background(), "/tmp/repo-a")
	if !ok || dist.Upstream != "origin/main" || dist.Ahead != 2 || dist.Behind != 3 {
		t.Fatalf("首次静默 fetch 应返回最新 ahead/behind，got=(%+v,%v)", dist, ok)
	}
	if _, ok := tracker.Fetch(context.Background(), "/tmp/repo-a"); ok || fetchCalls.Load() != 1 {
		t.Fatalf("节流窗口内应跳过重复 fetch，calls=%d", fetchCalls.Load())
	}

	// 2. 越过节流窗口后遇到失败：静默返回 false 并进入 30s -> 60s 指数退避。
	advance(61 * time.Second)
	fetchMu.Lock()
	fetchErr = errors.New("network unreachable")
	fetchMu.Unlock()
	if _, ok := tracker.Fetch(context.Background(), "/tmp/repo-a"); ok {
		t.Fatal("失败时应静默返回 ok=false")
	}
	advance(20 * time.Second)
	if _, ok := tracker.Fetch(context.Background(), "/tmp/repo-a"); ok || fetchCalls.Load() != 2 {
		t.Fatalf("首次失败退避 30s 内不应重试，calls=%d", fetchCalls.Load())
	}
	advance(11 * time.Second) // 累计 31s -> 触发第 2 次失败，退避翻倍为 60s
	if _, ok := tracker.Fetch(context.Background(), "/tmp/repo-a"); ok || fetchCalls.Load() != 3 {
		t.Fatalf("越过首次退避后应重试一次并进入二倍退避，calls=%d", fetchCalls.Load())
	}
	advance(45 * time.Second)
	if _, ok := tracker.Fetch(context.Background(), "/tmp/repo-a"); ok || fetchCalls.Load() != 3 {
		t.Fatalf("二倍退避 60s 内不应重试，calls=%d", fetchCalls.Load())
	}

	// 3. 退避期满后遇 context.Canceled：不惩罚退避，紧接着恢复网络立即可成功。
	advance(20 * time.Second)
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := tracker.Fetch(cctx, "/tmp/repo-a"); ok {
		t.Fatal("已取消的 context 不应返回成功")
	}
	fetchMu.Lock()
	fetchErr = nil
	fetchMu.Unlock()
	if dist, ok := tracker.Fetch(context.Background(), "/tmp/repo-a"); !ok || dist.Behind != 3 {
		t.Fatalf("取消不应施加额外退避，网络恢复后应立即成功：got=(%+v,%v)", dist, ok)
	}

	// 4. 同仓库并发单飞：第二个并发调用立即跳过。
	started := make(chan struct{})
	release := make(chan struct{})
	sfTracker := NewSilentFetchTracker(time.Second, time.Second, time.Minute)
	sfTracker.now = clock
	var sfCalls atomic.Int32
	sfTracker.fetchFn = func(context.Context, string) error {
		sfCalls.Add(1)
		close(started)
		<-release
		return nil
	}
	sfTracker.distanceFn = func(context.Context, string) (string, int, int) { return "origin/main", 0, 1 }

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		sfTracker.Fetch(context.Background(), "/tmp/repo-sf")
	}()
	<-started
	if _, ok := sfTracker.Fetch(context.Background(), "/tmp/repo-sf"); ok {
		t.Fatal("同仓库在途期间并发 fetch 应立即跳过")
	}
	close(release)
	wg.Wait()
	if sfCalls.Load() != 1 {
		t.Fatalf("单飞应只执行 1 次真实 fetch，got=%d", sfCalls.Load())
	}
}

func TestBuildGitRemoteCommandConfiguresProcessGroup(t *testing.T) {
	cmd := buildGitRemoteCommand(context.Background(), t.TempDir(), []string{"fetch"})
	if cmd.SysProcAttr == nil {
		t.Fatal("git 远端命令必须通过 platform.ConfigureProcessGroup 初始化 SysProcAttr（隐藏 Windows 控制台与进程组隔离）")
	}
	if cmd.Cancel == nil || cmd.WaitDelay <= 0 {
		t.Fatalf("git 远端命令必须配置进程树 Cancel 与 WaitDelay：cancel=%v waitDelay=%v", cmd.Cancel != nil, cmd.WaitDelay)
	}
}
