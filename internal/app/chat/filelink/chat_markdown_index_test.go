package filelink

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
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

func TestInvalidateBurstCoalescedByDebounceAndCooldown(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	index := WorkspaceIndexStore{
		DebounceDelay:  40 * time.Millisecond,
		RescanCooldown: 400 * time.Millisecond,
	}
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(2 * time.Second)
	for {
		if _, ready := index.Locate(dir, "a.go", nil); ready {
			break
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatal("等待初始工作区索引超时")
		}
	}
	initialScans := index.ScanCount.Load()

	// 模拟 8 个并发子智能体短时间内疯狂触发 40 次 Invalidate，必须被合并为极少数全盘扫描。
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 5 {
				index.Invalidate(nil)
			}
		}()
	}
	wg.Wait()

	// 等待防抖补扫与冷却合并窗口结束后核查总扫描次数。
	waitEnd := time.After(600 * time.Millisecond)
	<-waitEnd
	deltaScans := index.ScanCount.Load() - initialScans
	t.Logf("8并发×5次(共40次)高频 Invalidate 合并后全盘扫描次数=%d", deltaScans)
	if deltaScans == 0 || deltaScans > 4 {
		t.Fatalf("40次并发 Invalidate 应被防抖冷却合并至 1..4 次扫描，实际=%d", deltaScans)
	}
}

func TestResolveAbsoluteLocalFileRefAsyncZeroMainThreadStat(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "outside_note.md")
	if err := os.WriteFile(target, []byte("# note\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 暂停全局扫描槽位，验证带 Dispatch 的运行态调用 ResolveAbsoluteLocalFileRef 绝不在主线程阻塞或同步 lstat。
	resume := pauseScans(t, &MarkdownWorkspaceIndexes)
	dispatched := make(chan struct{}, 4)
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: filepath.Join(dir, ".plume-data")})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.BindDispatch(func(fn func()) {
		if fn != nil {
			fn()
		}
		select {
		case dispatched <- struct{}{}:
		default:
		}
	})
	app := &state.App{RT: rt}

	ref0 := ResolveAbsoluteLocalFileRef(app, target, 12, 0)
	if ref0.Ok {
		t.Fatalf("后台扫描槽位暂停时主线程不应同步 stat 命中外部路径，got=%+v", ref0)
	}
	// 纯词法不安全路径必须零 syscall 立即拦截（即便是暂停槽位态也不开后台任务）。
	if bad := ResolveAbsoluteLocalFileRef(app, "/dev/null", 0, 0); bad.Ok {
		t.Fatalf("设备路径必须拦截，got=%+v", bad)
	}

	resume()
	select {
	case <-dispatched:
	case <-time.After(2 * time.Second):
		t.Fatal("后台外部路径探测完成后应触发 Dispatch 刷新通知")
	}

	ref1 := ResolveAbsoluteLocalFileRef(app, target, 12, 0)
	if !ref1.Ok || !ref1.External || ref1.AbsPath != target || ref1.Line != 12 {
		t.Fatalf("后台探测完成后再次渲染应秒命中缓存，got=%+v", ref1)
	}
	// 已签发的 LocalLinkScheme 令牌在渲染热路径解析不得同步触发真盘 lstat（即便目标文件已删，词法复核仍走纯内存）。
	tok := EncodeLocalFileLinkDest(ref1)
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	v := newView(app, nil)
	got, ready := v.resolveWorkspaceFileRefUncachedFor(dir, "", tok, nil)
	if !ready || !got.Ok || got.AbsPath != target {
		t.Fatalf("LocalLinkScheme 渲染热路径应纯内存词法复核零 lstat，got=%+v ready=%v", got, ready)
	}
}

func TestPrewarmRootIdempotentAndRespectsContextTimeout(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	if err := os.WriteFile(filepath.Join(dirA, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirB, "b.go"), []byte("package b\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var index WorkspaceIndexStore

	// 1. 扫描槽被占满时，PrewarmRoot 必须在预算内按 ctx 超时返回 false，绝不阻塞调用方。
	resume := pauseScans(t, &index)
	shortCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if ok := index.PrewarmRoot(shortCtx, dirA); ok {
		t.Fatal("扫描槽占满时 PrewarmRoot 不应提前报告就绪")
	}

	// 2. 并发多个调用方复用同一在途扫描，释放槽位后同时唤醒且总扫描次数仅记 1 次。
	const callers = 4
	results := make(chan bool, callers)
	var wg sync.WaitGroup
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			waitCtx, waitCancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer waitCancel()
			results <- index.PrewarmRoot(waitCtx, dirA)
		}()
	}
	resume()
	wg.Wait()
	close(results)
	for ok := range results {
		if !ok {
			t.Fatal("释放扫描槽后并发等待 PrewarmRoot 应全部就绪")
		}
	}
	if got := index.ScanCount.Load(); got != 1 {
		t.Fatalf("并发预热同一目录应共享单次全盘扫描，got ScanCount=%d", got)
	}
	if matches, ready := index.Locate(dirA, "a.go", nil); !ready || len(matches) != 1 {
		t.Fatalf("预热完成后 Locate 应首帧同步命中，got ready=%v matches=%v", ready, matches)
	}

	// 3. 已存在快照时再次 StartRootPrewarm 直接返回 nil 且不重复扫描。
	if ch := index.StartRootPrewarm(dirA); ch != nil {
		t.Fatal("已有可用快照时 StartRootPrewarm 应立即返回 nil")
	}
	if got := index.ScanCount.Load(); got != 1 {
		t.Fatalf("已有快照不应触发重复扫描，got ScanCount=%d", got)
	}

	// 4. PrewarmRootsAsync 按序预热剩余未热目录，不重复扫描已热目录。
	asyncCtx, asyncCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer asyncCancel()
	index.PrewarmRootsAsync(asyncCtx, []string{dirA, dirB, dirB, ""})
	deadline := time.After(2 * time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if matches, ready := index.Locate(dirB, "b.go", nil); ready && len(matches) == 1 {
			break
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatal("等待 PrewarmRootsAsync 预热 dirB 超时")
		}
	}
	if got := index.ScanCount.Load(); got != 2 {
		t.Fatalf("去重后应仅新增扫描 dirB 一次，总 ScanCount=%d want 2", got)
	}
}

func TestLocateWorkspaceQueryWalkLimitAndRevisionSignalReuse(t *testing.T) {
	dir := t.TempDir()
	// 创建多个子目录文件，验证 locateWorkspaceQueryWithLimit 在命中遍历上限后立即截断不失控扫盘。
	for i := range 25 {
		sub := filepath.Join(dir, fmt.Sprintf("pkg_%02d", i))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		name := "other.go"
		if i == 24 {
			name = "target_deep.go"
		}
		if err := os.WriteFile(filepath.Join(sub, name), []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := locateWorkspaceQueryWithLimit(dir, "target_deep.go", 10); len(got) != 0 {
		t.Fatalf("遍历上限为 10 时应提前中止，不应命中位于尾部的 target_deep.go，got=%v", got)
	}
	if got := locateWorkspaceQueryWithLimit(dir, "target_deep.go", 100); len(got) != 1 {
		t.Fatalf("放宽上限后应命中 target_deep.go，got=%v", got)
	}

	var index WorkspaceIndexStore
	if got := index.PeekRevision(); got != 0 {
		t.Fatalf("初始 PeekRevision 应为 0，got=%d", got)
	}
	var ctx *ui.Context
	var sig1, sig2 *ui.Signal[uint64]
	tt := ui.NewTester(func() {
		ctx = ui.Current()
		sig1 = index.RevisionSignalFor(ctx)
		sig2 = index.RevisionSignalFor(ctx)
		ui.Text(func() string { return fmt.Sprintf("%d", sig1.Get()) })
	}, 120, 40)
	tt.Frame()
	if sig1 == nil || sig1 != sig2 {
		t.Fatalf("同一窗口上下文重复调用 RevisionSignalFor 应复用同一信号实例")
	}
	nextRev := index.Revision.Add(1)
	if got := index.PeekRevision(); got != nextRev {
		t.Fatalf("PeekRevision 应立即反映原子递增：got=%d want=%d", got, nextRev)
	}
	tt.Close()
	index.Mu.Lock()
	_, kept := index.revSigs[ctx]
	index.Mu.Unlock()
	if kept {
		t.Fatal("窗口销毁后 RevisionSignalFor 注册的引用应全部回收")
	}
}

func TestWorkspaceIndexUnchangedRescanKeepsRevision(t *testing.T) {
	dir := t.TempDir()
	fileA := filepath.Join(dir, "a.go")
	if err := os.WriteFile(fileA, []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env.example"), []byte("SECRET=\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	index := WorkspaceIndexStore{RescanCooldown: time.Millisecond}
	if !index.PrewarmRoot(t.Context(), dir) {
		t.Fatal("初始工作区索引预热失败")
	}
	if matches, ready := index.Locate(dir, ".env", nil); !ready || len(matches) != 0 {
		t.Fatalf(".env 应由词法敏感规则过滤，got ready=%v matches=%v", ready, matches)
	}
	if matches, ready := index.Locate(dir, ".env.example", nil); !ready || len(matches) != 1 {
		t.Fatalf(".env.example 应保留在索引中，got ready=%v matches=%v", ready, matches)
	}

	revAfterInit := index.PeekRevision()
	scansAfterInit := index.ScanCount.Load()

	// 原地修改已有文件内容（文件集合不变）：重扫完成后不应递增 Revision。
	if err := os.WriteFile(fileA, []byte("package demo\n// edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	doneEdit := make(chan struct{})
	index.Invalidate(func() { close(doneEdit) })
	select {
	case <-doneEdit:
	case <-time.After(2 * time.Second):
		t.Fatal("等待原地编辑后的重扫完成超时")
	}
	if index.ScanCount.Load() <= scansAfterInit {
		t.Fatalf("原地编辑后应执行重扫：before=%d after=%d", scansAfterInit, index.ScanCount.Load())
	}
	if got := index.PeekRevision(); got != revAfterInit {
		t.Fatalf("文件集合未变时重扫不应递增 Revision：before=%d after=%d", revAfterInit, got)
	}

	// 新增文件后重扫：必须递增 Revision 并定位到新文件。
	if err := os.WriteFile(filepath.Join(dir, "b.go"), []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	doneAdd := make(chan struct{})
	index.Invalidate(func() { close(doneAdd) })
	select {
	case <-doneAdd:
	case <-time.After(2 * time.Second):
		t.Fatal("等待新增文件后的重扫完成超时")
	}
	if got := index.PeekRevision(); got <= revAfterInit {
		t.Fatalf("新增文件后重扫必须递增 Revision：before=%d after=%d", revAfterInit, got)
	}
	if matches, ready := index.Locate(dir, "b.go", nil); !ready || len(matches) != 1 {
		t.Fatalf("新增文件后应命中 b.go，got ready=%v matches=%v", ready, matches)
	}
}

func TestWorkspaceIndexIncludesSafeProjectDotDirs(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(rel, content string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(".github/workflows/ci.yml", "name: ci\n")
	mustWrite(".agents/skills/demo/SKILL.md", "# demo\n")
	mustWrite(".git/HEAD", "ref: refs/heads/main\n")
	mustWrite(".github/.env", "SECRET=1\n")

	snap, err := BuildWorkspacePathIndex(dir)
	if err != nil {
		t.Fatalf("BuildWorkspacePathIndex 失败: %v", err)
	}
	if _, ok := snap.ByBase["ci.yml"]; !ok {
		t.Fatal("应索引 .github/workflows/ci.yml")
	}
	if _, ok := snap.ByBase["skill.md"]; !ok {
		t.Fatal("应索引 .agents/skills/demo/SKILL.md")
	}
	if _, ok := snap.ByBase["head"]; ok {
		t.Fatal("不得索引 .git 目录下的文件")
	}
	if _, ok := snap.ByBase[".env"]; ok {
		t.Fatal("安全点目录内的 .env 敏感文件仍须被拦截")
	}
}

func TestLocalFileLinkTokenCacheEvictsLeastRecentlyUsed(t *testing.T) {
	hotRef := pane.WorkspaceFileRef{AbsPath: "/tmp/lru-hot-keep.go", Line: 1, External: true, Ok: true}
	coldRef := pane.WorkspaceFileRef{AbsPath: "/tmp/lru-cold-evict.go", Line: 1, External: true, Ok: true}

	hotDest := EncodeLocalFileLinkDest(hotRef)
	coldDest := EncodeLocalFileLinkDest(coldRef)

	// 先填满接近容量，再访问 hotDest 将其提升到 LRU 队头，之后继续写入直至超出容量。
	for i := 0; i < maxMarkdownLinkCache-10; i++ {
		EncodeLocalFileLinkDest(pane.WorkspaceFileRef{
			AbsPath:  fmt.Sprintf("/tmp/lru-filler-%d.go", i),
			Line:     i + 1,
			External: true,
			Ok:       true,
		})
	}
	if _, ok := decodeLocalFileLinkDest(hotDest); !ok {
		t.Fatal("淘汰前应能解码 hotDest")
	}
	for i := 0; i < 64; i++ {
		EncodeLocalFileLinkDest(pane.WorkspaceFileRef{
			AbsPath:  fmt.Sprintf("/tmp/lru-overflow-%d.go", i),
			Line:     i + 1,
			External: true,
			Ok:       true,
		})
	}
	if _, ok := decodeLocalFileLinkDest(hotDest); !ok {
		t.Fatal("最近访问的 hotDest 不应在满容淘汰时被整表误清")
	}
	if _, ok := decodeLocalFileLinkDest(coldDest); ok {
		t.Fatal("长期未访问的 coldDest 应在满容后被 LRU 淘汰")
	}
}
