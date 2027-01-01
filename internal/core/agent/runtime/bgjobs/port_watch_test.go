package bgjobs

import (
	"context"
	"net"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/workspace/sandbox"
	"plume/internal/core/workspace/scratch"
)

func launchCommand(t *testing.T, mgr *Manager, dir, command string) *jobEntry {
	t.Helper()
	snap, err := mgr.Launch(LaunchRequest{
		SessionID: "s1", Kind: KindCommand, Command: command, CWD: dir,
		Policy: sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: dir},
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr.mu.Lock()
	defer mgr.mu.Unlock()
	return mgr.jobs[snap.ID]
}

func waitDone(t *testing.T, entry *jobEntry) {
	t.Helper()
	select {
	case <-entry.doneCh:
	case <-time.After(20 * time.Second):
		t.Fatal("任务迟迟没有结束")
	}
}

func TestFinishedJobsReleaseOutputButStayReadable(t *testing.T) {
	const jobs, size = 10, 300_000
	dir := t.TempDir()
	mgr := NewManager(scratch.NewManager(t.TempDir()), nil, nil)
	mgr.SetListenProbeSchedule()
	defer mgr.CloseAll()
	heap := func() uint64 {
		runtime.GC()
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		return ms.HeapAlloc
	}
	run := func() *jobEntry {
		entry := launchCommand(t, mgr, dir, "yes 'a line of build output' | head -c 300000")
		waitDone(t, entry)
		return entry
	}
	run() // 先跑一个，把一次性的初始化排除在外
	before := heap()
	entries := make([]*jobEntry, jobs)
	for i := range entries {
		entries[i] = run()
	}
	if per := (int64(heap()) - int64(before)) / jobs; per > 50*1024 {
		t.Errorf("结束后每个任务还占 %d KiB 内存，应低于 50", per/1024)
	}

	res, err := mgr.ReadOutput(context.Background(), "s1", entries[0].id, false)
	if err != nil || !res.Truncated || !strings.Contains(res.Output, "a line of build output") || !strings.Contains(res.Output, res.Snapshot.LogPath) {
		t.Fatalf("结束后仍应读到输出和全文位置，实际长度=%d err=%v", len(res.Output), err)
	}
	if info, err := os.Stat(res.Snapshot.LogPath); err != nil || info.Size() != size {
		t.Fatalf("日志应保留全文，info=%v err=%v", info, err)
	}
	if again, err := mgr.ReadOutput(context.Background(), "s1", entries[0].id, false); err != nil || again.Output != "" {
		t.Fatalf("读过的输出不该再给一遍，长度=%d err=%v", len(again.Output), err)
	}
}

func TestPortWatchSharesOneSnapshotAcrossJobs(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(scratch.NewManager(t.TempDir()), nil, nil)
	mgr.SetListenProbeSchedule(400 * time.Millisecond)
	mgr.SetSoftStopGrace(50 * time.Millisecond)
	defer mgr.CloseAll()
	var scans atomic.Int32
	mgr.snapshotListeners = func(context.Context) (map[int]int, []tcpListener, error) {
		scans.Add(1)
		return map[int]int{}, nil, nil
	}
	var entries []*jobEntry
	for range 5 {
		entries = append(entries, launchCommand(t, mgr, dir, "sleep 30"))
	}
	// 五个任务都进入稳定期才算都查过一遍。
	deadline := time.After(10 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		mgr.mu.Lock()
		checked, next := 0, map[time.Time]bool{}
		for _, e := range entries {
			if e.probeStep > 0 {
				checked++
			}
			next[e.probeAt] = true
		}
		mgr.mu.Unlock()
		if checked == len(entries) {
			if got := scans.Load(); int(got) >= len(entries) || len(next) != 1 {
				t.Fatalf("五个任务应共用快照并对齐下一次，扫描=%d 下次时间=%d 个", got, len(next))
			}
			break
		}
		select {
		case <-deadline:
			t.Fatalf("只有 %d 个任务查过端口", checked)
		case <-tick.C:
		}
	}

	// 任务都结束后不再空转；再来新任务又能接着查。
	for _, e := range entries {
		if err := mgr.Kill(e.id, true); err != nil {
			t.Fatal(err)
		}
		waitDone(t, e)
	}
	mgr.mu.Lock()
	idle := mgr.portWatchStop == nil
	mgr.mu.Unlock()
	if !idle {
		t.Fatal("没有运行中的任务时应停掉端口定时器")
	}
	before := scans.Load()
	launchCommand(t, mgr, dir, "sleep 30")
	for scans.Load() == before {
		select {
		case <-deadline:
			t.Fatal("停掉之后新任务没有再查端口")
		case <-tick.C:
		}
	}
}

func TestSilentPortsAreProbedConcurrently(t *testing.T) {
	var eps []*ServiceEndpoint
	for range 8 {
		// 只监听不应答，探测要等满超时。
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()
		eps = append(eps, &ServiceEndpoint{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port})
	}
	start := time.Now()
	probeEndpoints(context.Background(), eps)
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Fatalf("8 个不应答的端口应在 1.5 秒内探完，实际 %v", took)
	}
	for _, ep := range eps {
		if ep.IsHTTP || ep.URL != "" {
			t.Fatalf("不应答的端口不能当成网页服务：%+v", ep)
		}
	}
}

func TestPortWatchCanceledProbeDoesNotAdvanceNewJob(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(scratch.NewManager(t.TempDir()), nil, nil)
	mgr.SetListenProbeSchedule(50 * time.Millisecond)
	mgr.SetSoftStopGrace(20 * time.Millisecond)
	defer mgr.CloseAll()

	oldStarted := make(chan struct{})
	releaseOld := make(chan struct{})
	var calls atomic.Int32
	mgr.snapshotListeners = func(context.Context) (map[int]int, []tcpListener, error) {
		if calls.Add(1) == 1 {
			close(oldStarted)
			<-releaseOld
		}
		return map[int]int{}, nil, nil
	}

	oldJob := launchCommand(t, mgr, dir, "sleep 30")
	select {
	case <-oldStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("旧探测未如期启动")
	}

	// 取消并清理旧任务，立即启动新任务，使旧 watchPorts 的 ctx 被取消且新任务尚未完成首探。
	if err := mgr.Kill(oldJob.id, true); err != nil {
		t.Fatal(err)
	}
	waitDone(t, oldJob)
	mgr.mu.Lock()
	mgr.stopIdlePortWatchLocked()
	mgr.mu.Unlock()

	mgr.SetListenProbeSchedule(5 * time.Second)
	newJob := launchCommand(t, mgr, dir, "sleep 30")
	mgr.mu.Lock()
	stepBefore := newJob.probeStep
	mgr.mu.Unlock()

	close(releaseOld)
	// 新任务首次探测排在 5s 后，短等让旧协程完成取消复检与退出。
	waitTimer := time.NewTimer(30 * time.Millisecond)
	defer waitTimer.Stop()
	<-waitTimer.C
	mgr.mu.Lock()
	stepAfter := newJob.probeStep
	mgr.mu.Unlock()
	if stepAfter != stepBefore {
		t.Fatalf("已取消的旧探测不得推进新任务步进：before=%d after=%d", stepBefore, stepAfter)
	}
	if err := mgr.Kill(newJob.id, true); err != nil {
		t.Fatal(err)
	}
	waitDone(t, newJob)
}
