// tasks_panel_test.go 无头测试右侧「后台任务」面板：按需端口发现、停止/红 X 强停二次确认、256KiB 尾窗与 ≤2MiB 完整日志及外部定位高亮。
package diagnostics

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/interaction/diagnostics"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/ui/tokens/theme"
)

func assertNoReactiveIssues(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现未追踪信号读取 Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现绑定/视图内非法写信号 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现静态无依赖副作用 StaticEffects: %v", se)
	}
}

func TestTasksPanelDiscoverPortsStopForceKillAndFullLog(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "job.log")
	// 写入超过 256KiB 的日志以触发尾窗截断与完整日志按钮。
	bigContent := "HEAD-START-MARKER\n" + strings.Repeat("line-payload-0123456789\n", 13000) + "TAIL-END-MARKER\n"
	if err := os.WriteFile(logPath, []byte(bigContent), 0o600); err != nil {
		t.Fatalf("写入测试日志失败：%v", err)
	}

	now := time.Date(2026, 12, 4, 18, 0, 0, 0, time.UTC)
	st := &statediag.JobsPanelState{}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	jobs := []bgjobs.JobSnapshot{
		{
			ID:          "job-dev",
			SessionID:   "s1",
			Kind:        bgjobs.KindCommand,
			Command:     "pnpm dev",
			Description: "本地开发服务",
			Status:      bgjobs.StatusRunning,
			LogPath:     logPath,
			StartedAt:   now.Add(-65 * time.Second),
		},
	}

	discoverCalls := 0
	var openedURL, copiedText string
	var stopCalls []bool

	host := TasksHost{
		SessionID:   func() string { return "s1" },
		Shown:       true,
		Reduced:     true,
		Now:         now,
		ScratchRoot: dir,
		Jobs:        func() []bgjobs.JobSnapshot { return jobs },
		OnDiscoverEndpoints: func(sid string, _ []bgjobs.JobSnapshot) {
			discoverCalls++
			st.SetEndpoints(sid, map[string][]bgjobs.ServiceEndpoint{
				"job-dev": {{Host: "127.0.0.1", Port: 5173, URL: "http://127.0.0.1:5173/", IsHTTP: true}},
			}, "", now)
		},
		OnStopJob: func(_ string, jobID string, force bool) error {
			stopCalls = append(stopCalls, force)
			for i := range jobs {
				if jobs[i].ID == jobID {
					if force {
						fin := now
						jobs[i].Status = bgjobs.StatusStopped
						jobs[i].FinishedAt = &fin
					} else {
						jobs[i].Status = bgjobs.StatusStopping
					}
				}
			}
			return nil
		},
		OnOpenURL:  func(rawURL, _ string) { openedURL = rawURL },
		OnCopyText: func(text string) { copiedText = text },
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildTasksPanel(st, host)
		BuildTasksOverlays(st, host)
	}, 520, 720)

	// 1. 首帧打开面板：按需触发一次端口发现，展示整秒计时 1m05s 与端口签 127.0.0.1:5173。
	tester.Frame()
	if discoverCalls != 1 {
		t.Fatalf("面板首次打开应按需触发 1 次端口发现，got=%d", discoverCalls)
	}
	tester.Frame()
	if discoverCalls != 1 {
		t.Fatalf("后续帧不应重复触发端口发现，got=%d", discoverCalls)
	}
	if _, ok := tester.Find("1m05s"); !ok {
		t.Fatalf("应展示整秒耗时 1m05s，texts=%v", tester.Texts())
	}
	if err := tester.Click("127.0.0.1:5173"); err != nil {
		t.Fatalf("点击端口签失败：%v", err)
	}
	if openedURL != "http://127.0.0.1:5173/" {
		t.Fatalf("点击端口签应打开 URL，got=%q", openedURL)
	}
	if err := tester.Click("复制服务地址"); err != nil {
		t.Fatalf("点击复制地址失败：%v", err)
	}
	if copiedText != "http://127.0.0.1:5173/" {
		t.Fatalf("点击复制地址应复制 URL，got=%q", copiedText)
	}

	// 2. 展开卡片读取 256KiB 尾窗（truncated=true）-> 点击「查看完整日志」读取开头 ≤2MiB 内容。
	if err := tester.Click("本地开发服务"); err != nil {
		t.Fatalf("展开任务卡片失败：%v", err)
	}
	tester.Frame()
	cache := st.OutputCacheFor("job-dev")
	if !cache.Truncated || !strings.Contains(cache.Text, "TAIL-END-MARKER") {
		t.Fatalf("超过 256KiB 日志应截断并显示尾部标记：trunc=%v len=%d", cache.Truncated, len(cache.Text))
	}
	if err := tester.Click("查看完整日志"); err != nil {
		t.Fatalf("点击查看完整日志失败：%v", err)
	}
	tester.Frame()
	if !st.FullLogDrawerOpen || !strings.Contains(st.FullLogText, "HEAD-START-MARKER") {
		t.Fatalf("完整日志抽屉应打开并包含开头内容：open=%v len=%d err=%q", st.FullLogDrawerOpen, len(st.FullLogText), st.FullLogError)
	}
	st.CloseFullLog()
	SyncTasksState(st)
	tester.Frame()

	// 3. 软停 -> 进入 StatusStopping 显露红 X 强停按钮 -> 点击红 X 弹二次确认 -> 确认强停。
	if err := tester.Click("停止"); err != nil {
		t.Fatalf("点击停止失败：%v", err)
	}
	tester.Frame()
	if len(stopCalls) != 1 || stopCalls[0] != false {
		t.Fatalf("首次停止应为 force=false，got=%v", stopCalls)
	}
	if err := tester.Click("强制结束"); err != nil {
		t.Fatalf("点击停止中红色 X 强停按钮失败：%v", err)
	}
	tester.Frame()
	if st.ConfirmForceKill == nil || st.ConfirmForceKill.JobID != "job-dev" {
		t.Fatalf("点击强停按钮应弹出二次确认框，got=%+v", st.ConfirmForceKill)
	}
	if _, ok := tester.Find("强制结束这个任务？"); !ok {
		t.Fatalf("二次确认弹窗标题缺失，texts=%v", tester.Texts())
	}
	if err := tester.Click("强制结束"); err != nil {
		t.Fatalf("点击确认强停按钮失败：%v", err)
	}
	tester.Frame()
	if len(stopCalls) != 2 || stopCalls[1] != true {
		t.Fatalf("二次确认后应调用 force=true 强停，got=%v", stopCalls)
	}
	if jobs[0].Status != bgjobs.StatusStopped || st.ConfirmForceKill != nil {
		t.Fatalf("强停完成后应更新状态并关闭确认框：status=%v confirm=%+v", jobs[0].Status, st.ConfirmForceKill)
	}

	// 4. 筛选切换（运行中为空态 -> 切回已结束显示已停止任务）验证 1.0 Segmented 信号驱动。
	if err := tester.Click("运行中"); err != nil {
		t.Fatalf("切换筛选至运行中失败：%v", err)
	}
	tester.Frame()
	if st.Filter != statediag.JobFilterRunning {
		t.Fatalf("筛选应切换为 JobFilterRunning，got=%v", st.Filter)
	}
	if _, ok := tester.Find("还没有后台任务或子智能体"); !ok {
		t.Fatalf("全部任务已结束后筛选「运行中」应展示空态，texts=%v", tester.Texts())
	}
	if err := tester.Click("已结束"); err != nil {
		t.Fatalf("切换筛选至已结束失败：%v", err)
	}
	tester.Frame()
	if _, ok := tester.Find("本地开发服务"); !ok {
		t.Fatalf("切换至「已结束」应展示已停止任务卡片，texts=%v", tester.Texts())
	}
	assertNoReactiveIssues(t, tester)
}

func drainDiagQueueUntil(t *testing.T, q chan func(), cond func() bool) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for !cond() {
		select {
		case fn := <-q:
			fn()
		case <-deadline:
			t.Fatal("等待诊断异步 Dispatch 回调超时")
		}
	}
}

func TestTasksPanelAsyncReadsDeduplicateInFlightAndDiscardStaleSession(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "async.log")
	content := "ASYNC-HEAD\n" + strings.Repeat("payload-line-0123456789\n", 13000) + "ASYNC-TAIL\n"
	if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	uiQueue := make(chan func(), 32)
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	st := &statediag.JobsPanelState{}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	curSession := "s1"
	jobs := []bgjobs.JobSnapshot{
		{
			ID:          "job-async",
			SessionID:   "s1",
			Kind:        bgjobs.KindCommand,
			Command:     "go test ./...",
			Description: "异步读盘任务",
			Status:      bgjobs.StatusRunning,
			LogPath:     logPath,
			StartedAt:   now.Add(-10 * time.Second),
		},
	}
	host := TasksHost{
		SessionID:   func() string { return curSession },
		Shown:       true,
		Reduced:     true,
		Now:         now,
		ScratchRoot: dir,
		Dispatch:    func(fn func()) { uiQueue <- fn },
		Jobs:        func() []bgjobs.JobSnapshot { return jobs },
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildTasksPanel(st, host)
		BuildTasksOverlays(st, host)
	}, 520, 720)
	defer tester.Close()
	tester.Frame()

	rawBridge, ok := tasksBridges.Load(st)
	if !ok {
		t.Fatal("挂载后应创建 tasksBridge")
	}
	bridge := rawBridge.(*tasksBridge)

	// 1. 展开卡片进入异步读尾窗：队列未排空前 cache.Loading 与 tailInFlight 均为 true，重入不重复触发。
	if err := tester.Click("异步读盘任务"); err != nil {
		t.Fatalf("展开卡片失败：%v", err)
	}
	tester.Frame()
	cache := st.OutputCacheFor("job-async")
	if !cache.Loading || !bridge.tailInFlight["job-async"] {
		t.Fatalf("异步读尾窗期间应置 Loading 与 inFlight：loading=%v inFlight=%v", cache.Loading, bridge.tailInFlight["job-async"])
	}
	// 再次请求应被 inFlight 拦截，不会多发任务。
	requestJobTailRead(st, host, bridge, jobs[0], now, false)
	drainDiagQueueUntil(t, uiQueue, func() bool { return cache.Loaded && !cache.Loading })
	tester.Frame()
	if !cache.Truncated || !strings.Contains(cache.Text, "ASYNC-TAIL") {
		t.Fatalf("尾窗异步回调后应写入截断内容：trunc=%v len=%d", cache.Truncated, len(cache.Text))
	}

	// 2. 打开完整日志抽屉：排空前 FullLogLoading=true，排空后展示 HEAD 内容。
	if err := tester.Click("查看完整日志"); err != nil {
		t.Fatalf("点击查看完整日志失败：%v", err)
	}
	tester.Frame()
	if !st.FullLogDrawerOpen || !st.FullLogLoading {
		t.Fatalf("打开完整日志抽屉后排空前应处于 FullLogLoading：open=%v loading=%v", st.FullLogDrawerOpen, st.FullLogLoading)
	}
	drainDiagQueueUntil(t, uiQueue, func() bool { return !st.FullLogLoading })
	tester.Frame()
	if !strings.Contains(st.FullLogText, "ASYNC-HEAD") {
		t.Fatalf("完整日志异步读取完成后应包含 HEAD 内容，len=%d err=%q", len(st.FullLogText), st.FullLogError)
	}

	// 3. 在途读盘期间切换会话：旧会话回调在 sessionGen 校验处被丢弃，不污染新会话缓存。
	st.CloseFullLog()
	cache.Loaded = false
	cache.Text = ""
	requestJobTailRead(st, host, bridge, jobs[0], now, false)
	if !bridge.tailInFlight["job-async"] {
		t.Fatal("二次尾窗请求应标记 tailInFlight")
	}
	curSession = "s2"
	bridge.syncSession("s2")
	select {
	case fn := <-uiQueue:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("等待旧会话在途尾窗回调超时")
	}
	if cache.Text != "" {
		t.Fatalf("切会话后旧会话的在途读盘回调必须被丢弃，got len=%d", len(cache.Text))
	}
	assertNoReactiveIssues(t, tester)
}

func TestTasksPanelAndOverlaysShareSingleRevisionWatchWithStandbyPromotion(t *testing.T) {
	st := &statediag.JobsPanelState{}
	revSig := ui.NewSignal[uint64](0)
	panelMounted := ui.NewSignal(true)
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	host := TasksHost{
		SessionID: func() string { return "s-watch" },
		Shown:     true,
		Reduced:   true,
		Now:       time.Date(2026, 12, 5, 11, 0, 0, 0, time.UTC),
		Revision:  revSig,
		Jobs:      func() []bgjobs.JobSnapshot { return nil },
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Show(panelMounted, func() {
			BuildTasksPanel(st, host)
		})
		BuildTasksOverlays(st, host)
	}, 520, 480)
	defer tester.Close()
	tester.Frame()

	rawBridge, ok := tasksBridges.Load(st)
	if !ok {
		t.Fatal("应创建共享 tasksBridge")
	}
	bridge := rawBridge.(*tasksBridge)
	if bridge.revWatchRegistrations != 1 {
		t.Fatalf("BuildTasksPanel 与 BuildTasksOverlays 同时挂载仅应注册 1 次外部修订订阅，got=%d", bridge.revWatchRegistrations)
	}

	revSig.Set(1)
	tester.Frame()
	revSig.Set(2)
	tester.Frame()
	if bridge.revSyncCount != 2 {
		t.Fatalf("两次外部修订变更应仅同步 2 次，got=%d", bridge.revSyncCount)
	}

	// 卸载主面板后，仍存活的 Overlays 候补者应平滑接管修订订阅。
	panelMounted.Set(false)
	tester.Frame()
	tester.Frame()
	revSig.Set(3)
	tester.Frame()
	if bridge.revWatchRegistrations != 2 || bridge.revSyncCount != 3 {
		t.Fatalf("主面板卸载后候补视图应接管修订订阅并响应新修订：regs=%d syncs=%d", bridge.revWatchRegistrations, bridge.revSyncCount)
	}
	assertNoReactiveIssues(t, tester)
}

func TestTasksPanelPrunesDisappearedJobsAndCleansTempLogOnClose(t *testing.T) {
	uiQueue := make(chan func(), 16)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	st := &statediag.JobsPanelState{}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	jobs := []bgjobs.JobSnapshot{
		{ID: "job-keep", SessionID: "s1", Command: "keep", Description: "保留任务", Status: bgjobs.StatusRunning, StartedAt: now},
	}
	var openedTempPath string
	host := TasksHost{
		SessionID:  func() string { return "s1" },
		Shown:      true,
		Reduced:    true,
		Now:        now,
		Dispatch:   func(fn func()) { uiQueue <- fn },
		Jobs:       func() []bgjobs.JobSnapshot { return jobs },
		OnOpenFile: func(path string) error { openedTempPath = path; return nil },
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildTasksPanel(st, host)
		BuildTasksOverlays(st, host)
	}, 520, 640)
	defer tester.Close()
	tester.Frame()

	rawBridge, _ := tasksBridges.Load(st)
	bridge := rawBridge.(*tasksBridge)

	// 1. 注入已消失任务与子智能体缓存，验证 pruneGone 立即裁剪且保留存活任务。
	st.OutputCacheFor("job-keep").Text = "alive"
	st.OutputCacheFor("job-gone").Text = "stale"
	st.ExpandedJobs["job-gone"] = true
	bridge.seenRunning["job:job-keep"] = true
	bridge.seenRunning["job:job-gone"] = true
	bridge.seenRunning["sub:sub-gone"] = true
	bridge.finishSeen["job:job-gone"] = now
	bridge.finishSeen["sub:sub-gone"] = now

	bridge.pruneGone(st, jobs, nil)
	if _, ok := st.Outputs["job-gone"]; ok {
		t.Fatal("已消失任务的 Outputs 缓存应被裁剪")
	}
	if _, ok := st.Outputs["job-keep"]; !ok {
		t.Fatal("存活任务的 Outputs 缓存不应被误删")
	}
	if bridge.seenRunning["job:job-gone"] || bridge.seenRunning["sub:sub-gone"] || len(bridge.finishSeen) != 0 {
		t.Fatalf("已消失任务/子智能体的运行态追踪应被清理：seen=%v finish=%v", bridge.seenRunning, bridge.finishSeen)
	}

	// 2. 内存完整日志通过「在编辑器中打开」异步落临时文件，关闭抽屉时自动删除回收。
	st.OpenFullLog(bgjobs.JobSnapshot{ID: "job-keep", Command: "keep"})
	st.SetFullLogResult("job-keep", "MEMORY-ONLY-FULL-LOG\n", false, "")
	SyncTasksState(st)
	tester.Frame()

	if err := tester.Click("用编辑器打开"); err != nil {
		t.Fatalf("点击用编辑器打开失败：%v", err)
	}
	drainDiagQueueUntil(t, uiQueue, func() bool { return openedTempPath != "" })
	tester.Frame()
	if _, err := os.Stat(openedTempPath); err != nil {
		t.Fatalf("异步落盘后的临时日志文件应存在：%v", err)
	}

	if err := tester.Click("返回"); err != nil {
		t.Fatalf("点击关闭完整日志抽屉失败：%v", err)
	}
	tester.Frame()
	if _, err := os.Stat(openedTempPath); !os.IsNotExist(err) {
		t.Fatalf("关闭抽屉后应自动回收临时日志文件，got err=%v", err)
	}
	assertNoReactiveIssues(t, tester)
}

func TestTasksPanelAsyncStopKeepsBusyUntilCompletion(t *testing.T) {
	uiQueue := make(chan func(), 16)
	stopStarted := make(chan struct{}, 1)
	releaseStop := make(chan struct{})
	now := time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC)
	st := &statediag.JobsPanelState{}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	jobs := []bgjobs.JobSnapshot{
		{ID: "job-stop", SessionID: "s1", Command: "sleep 60", Description: "待停止任务", Status: bgjobs.StatusRunning, StartedAt: now},
	}
	host := TasksHost{
		SessionID: func() string { return "s1" },
		Shown:     true,
		Reduced:   true,
		Now:       now,
		Dispatch:  func(fn func()) { uiQueue <- fn },
		Jobs:      func() []bgjobs.JobSnapshot { return jobs },
		OnStopJob: func(_ string, _ string, _ bool) error {
			stopStarted <- struct{}{}
			<-releaseStop
			return nil
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildTasksPanel(st, host)
		BuildTasksOverlays(st, host)
	}, 520, 640)
	defer tester.Close()
	tester.Frame()

	rawBridge, _ := tasksBridges.Load(st)
	bridge := rawBridge.(*tasksBridge)

	if err := tester.Click("停止"); err != nil {
		t.Fatalf("点击停止按钮失败：%v", err)
	}
	select {
	case <-stopStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("等待后台调用 OnStopJob 超时")
	}
	tester.Frame()
	if st.BusyJobID != "job-stop" || bridge.busyJobID.Peek() != "job-stop" {
		t.Fatalf("后台停止执行期间 BusyJobID 必须持续生效：state=%q sig=%q", st.BusyJobID, bridge.busyJobID.Peek())
	}

	close(releaseStop)
	drainDiagQueueUntil(t, uiQueue, func() bool { return st.BusyJobID == "" })
	tester.Frame()
	if bridge.busyJobID.Peek() != "" {
		t.Fatalf("后台停止完成后应清空 BusyJobID 信号，got=%q", bridge.busyJobID.Peek())
	}
	assertNoReactiveIssues(t, tester)
}

func TestStopJobAsyncClearsBusyJobIDAfterSessionSwitch(t *testing.T) {
	uiQueue := make(chan func(), 16)
	stopStarted := make(chan struct{}, 1)
	releaseStop := make(chan struct{})
	curSID := "s1"
	now := time.Date(2026, 12, 5, 13, 5, 0, 0, time.UTC)
	st := &statediag.JobsPanelState{}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	jobs := []bgjobs.JobSnapshot{
		{ID: "job-switch", SessionID: "s1", Command: "sleep 60", Description: "跨会话停止", Status: bgjobs.StatusRunning, StartedAt: now},
	}
	host := TasksHost{
		SessionID: func() string { return curSID },
		Shown:     true,
		Reduced:   true,
		Now:       now,
		Dispatch:  func(fn func()) { uiQueue <- fn },
		Jobs:      func() []bgjobs.JobSnapshot { return jobs },
		OnStopJob: func(_ string, _ string, _ bool) error {
			stopStarted <- struct{}{}
			<-releaseStop
			return errors.New("stale-session-stop-error")
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildTasksPanel(st, host)
		BuildTasksOverlays(st, host)
	}, 520, 640)
	defer tester.Close()
	tester.Frame()

	rawBridge, _ := tasksBridges.Load(st)
	bridge := rawBridge.(*tasksBridge)
	genBefore := bridge.sessionGen

	if err := tester.Click("停止"); err != nil {
		t.Fatalf("点击停止按钮失败：%v", err)
	}
	select {
	case <-stopStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("等待后台调用 OnStopJob 超时")
	}
	tester.Frame()

	// 停止在途期间切换到新会话 s2，使 bridge.sessionGen 递增。
	curSID = "s2"
	bridge.syncSession(curSID)
	if bridge.sessionGen == genBefore {
		t.Fatal("切换会话后 sessionGen 应递增")
	}
	if st.BusyJobID != "job-switch" {
		t.Fatalf("后台停止尚未完成前 BusyJobID 应保持为 job-switch，got=%q", st.BusyJobID)
	}

	close(releaseStop)
	drainDiagQueueUntil(t, uiQueue, func() bool { return st.BusyJobID == "" })
	tester.Frame()
	if st.BusyJobID != "" || bridge.busyJobID.Peek() != "" {
		t.Fatalf("切会话后后台停止返回仍应清空 BusyJobID：state=%q sig=%q", st.BusyJobID, bridge.busyJobID.Peek())
	}
	if st.ActionError != "" {
		t.Fatalf("已切换会话时不得将旧会话停止错误写入当前 ActionError，got=%q", st.ActionError)
	}
	assertNoReactiveIssues(t, tester)
}
