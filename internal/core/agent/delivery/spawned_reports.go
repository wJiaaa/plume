// spawned_reports.go 管理派生会话唤醒判定、未归子任务 CarryWake 顺延、实时审批探针（ApprovalProbe）
// 与同源兄弟聚批等待/超时/卡审即时释放。
// 核心入口：ShouldWakeOrigin、ApprovalProbe、SiblingInfo、SiblingWaitStatus、SpawnedReportTracker。
package delivery

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// ReportMaxChars 派生会话汇报正文截取上限（按 Unicode 字符数计）。
	ReportMaxChars = 400
	// SpawnedWaitMax 等待同源兄弟会话完成汇报的最长上限，超时后立即释放已就绪报告。
	SpawnedWaitMax = 60 * time.Second
)

// ApprovalProbe 实时探查指定会话集合中哪些正等待人工审批（由宿主注入，直读 AgentRuntime.Approvals）。
type ApprovalProbe func(ctx context.Context, sessionIDs []string) map[string]bool

// ShouldWakeOrigin 判定派生会话结束本轮后是否应唤醒来源会话：
// 仅当 stopReason == "done" 且（为 CauseLaunch 首轮 或 本轮读过来自来源会话的来信）时返回 true。
func ShouldWakeOrigin(cause TurnCause, peerReadOrigin bool, stopReason string) bool {
	if strings.TrimSpace(stopReason) != "done" {
		return false
	}
	return cause.By == CauseLaunch || peerReadOrigin
}

// SiblingInfo 描述同一个来源会话下处于活跃 reportBack 集合中的单个兄弟会话。
type SiblingInfo struct {
	SessionID string
	Label     string
	StartedAt time.Time
}

// SiblingWaitStatus 汇总某来源会话下兄弟聚批等待的实时状态。
type SiblingWaitStatus struct {
	OriginID        string
	Active          []SiblingInfo
	WaitingApproval []SiblingInfo
	ShouldWait      bool
	TimedOut        bool
}

type originSiblingGroup struct {
	order          []string
	siblings       map[string]*SiblingInfo
	deferred       []SpawnedReportItem
	batchWaitSince time.Time
	waitTimer      Timer
	waitTimerGen   uint64
}

// SpawnedReportTracker 线程安全地追踪同源兄弟 reportBack 聚批等待集合、超时释放、审批变动即时释放与 CarryWake 标记。
// 并发契约：ApprovalProbe 与 enqueue 回调始终在释放内部锁后调用，严禁持锁跨组件重入。
type SpawnedReportTracker struct {
	mu           sync.Mutex
	closed       bool
	clock        func() time.Time
	afterFunc    func(d time.Duration, f func()) Timer
	probe        ApprovalProbe
	enqueue      func(SpawnedReportItem)
	origins      map[string]*originSiblingGroup
	byChild      map[string]string // spawnedID -> originID
	carryWake    map[string]bool
	carryLetters map[string][]string
}

// NewSpawnedReportTracker 创建新的派生会话汇报追踪器。
func NewSpawnedReportTracker() *SpawnedReportTracker {
	return &SpawnedReportTracker{
		clock:        time.Now,
		afterFunc:    func(d time.Duration, f func()) Timer { return time.AfterFunc(d, f) },
		origins:      map[string]*originSiblingGroup{},
		byChild:      map[string]string{},
		carryWake:    map[string]bool{},
		carryLetters: map[string][]string{},
	}
}

// SetClock 注入自定义时钟（用于确定性测试 SpawnedWaitMax 超时逻辑，无需 time.Sleep）。
func (t *SpawnedReportTracker) SetClock(fn func() time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if fn == nil {
		t.clock = time.Now
	} else {
		t.clock = fn
	}
	t.mu.Unlock()
}

// SetAfterFunc 注入自定义单次延迟定时器构造器（用于无 sleep 确定性测试 60s 兄弟聚批超时）。
func (t *SpawnedReportTracker) SetAfterFunc(fn func(d time.Duration, f func()) Timer) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if fn == nil {
		t.afterFunc = func(d time.Duration, f func()) Timer { return time.AfterFunc(d, f) }
	} else {
		t.afterFunc = fn
	}
	t.mu.Unlock()
}

// SetApprovalProbe 动态绑定实时审批状态探针（由宿主直读 AgentRuntime.Approvals）。
func (t *SpawnedReportTracker) SetApprovalProbe(probe ApprovalProbe) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.probe = probe
	t.mu.Unlock()
}

// SetEnqueue 绑定释放兄弟聚批报告时的投递入口（通常由 Coordinator 绑定为 CollabHub.EnqueueSpawnedReport）。
func (t *SpawnedReportTracker) SetEnqueue(fn func(SpawnedReportItem)) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.enqueue = fn
	t.mu.Unlock()
}

func (t *SpawnedReportTracker) nowLocked() time.Time {
	if t.clock != nil {
		return t.clock()
	}
	return time.Now()
}

func (t *SpawnedReportTracker) stopWaitTimerLocked(grp *originSiblingGroup) {
	if grp == nil {
		return
	}
	grp.waitTimerGen++
	if grp.waitTimer != nil {
		grp.waitTimer.Stop()
		grp.waitTimer = nil
	}
}

func (t *SpawnedReportTracker) drainDeferredLocked(originID string, grp *originSiblingGroup) []SpawnedReportItem {
	items := grp.deferred
	grp.deferred = nil
	grp.batchWaitSince = time.Time{}
	t.stopWaitTimerLocked(grp)
	if len(grp.siblings) == 0 {
		delete(t.origins, originID)
	}
	return items
}

func runApprovalProbe(ctx context.Context, probe ApprovalProbe, ids []string) map[string]bool {
	if probe == nil || len(ids) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return probe(ctx, ids)
}

// RegisterSibling 登记一个活跃的 reportBack 兄弟会话归属于指定来源会话。
func (t *SpawnedReportTracker) RegisterSibling(originID, spawnedID, label string) {
	oid, sid := strings.TrimSpace(originID), strings.TrimSpace(spawnedID)
	if t == nil || oid == "" || sid == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	if prevOrigin, exists := t.byChild[sid]; exists && prevOrigin != oid {
		t.removeSiblingLocked(prevOrigin, sid)
	}
	grp := t.origins[oid]
	if grp == nil {
		grp = &originSiblingGroup{siblings: map[string]*SiblingInfo{}}
		t.origins[oid] = grp
	}
	if _, exists := grp.siblings[sid]; !exists {
		grp.order = append(grp.order, sid)
	}
	cleanLabel := strings.TrimSpace(label)
	if cleanLabel == "" {
		cleanLabel = sid
	}
	grp.siblings[sid] = &SiblingInfo{
		SessionID: sid,
		Label:     cleanLabel,
		StartedAt: t.nowLocked(),
	}
	t.byChild[sid] = oid
}

// MarkSiblingFinished 将已完成/失败/取消的兄弟会话移出活跃 reportBack 集合，并通过实时 ApprovalProbe 计算剩余兄弟状态；
// 若同源下仍有其他未卡审的运行中兄弟，记录首次聚批等待起点以计算 SpawnedWaitMax 超时。
func (t *SpawnedReportTracker) MarkSiblingFinished(ctx context.Context, spawnedID string) SiblingWaitStatus {
	sid := strings.TrimSpace(spawnedID)
	if t == nil || sid == "" {
		return SiblingWaitStatus{}
	}
	t.mu.Lock()
	originID, ok := t.byChild[sid]
	if !ok {
		t.mu.Unlock()
		return SiblingWaitStatus{}
	}
	t.removeSiblingLocked(originID, sid)
	grp := t.origins[originID]
	if grp == nil || len(grp.siblings) == 0 {
		t.mu.Unlock()
		return SiblingWaitStatus{OriginID: originID}
	}
	if grp.batchWaitSince.IsZero() {
		grp.batchWaitSince = t.nowLocked()
	}
	ids, probe := append([]string(nil), grp.order...), t.probe
	t.mu.Unlock()

	waitingMap := runApprovalProbe(ctx, probe, ids)
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.siblingStatusLocked(originID, waitingMap)
}

// SiblingWaitState 查询指定来源会话当前的兄弟聚批等待实时状态（在锁外调用 ApprovalProbe）。
func (t *SpawnedReportTracker) SiblingWaitState(ctx context.Context, originID string) SiblingWaitStatus {
	oid := strings.TrimSpace(originID)
	if t == nil || oid == "" {
		return SiblingWaitStatus{}
	}
	t.mu.Lock()
	grp := t.origins[oid]
	if grp == nil || len(grp.siblings) == 0 {
		t.mu.Unlock()
		return SiblingWaitStatus{OriginID: oid}
	}
	ids, probe := append([]string(nil), grp.order...), t.probe
	t.mu.Unlock()

	waitingMap := runApprovalProbe(ctx, probe, ids)
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.siblingStatusLocked(oid, waitingMap)
}

// Defer 将已完成的单份兄弟汇报暂存等待同源其他活跃兄弟，并在首次暂存时启动 SpawnedWaitMax（60s）超时释放定时器。
func (t *SpawnedReportTracker) Defer(originID string, item SpawnedReportItem) {
	oid := strings.TrimSpace(originID)
	if t == nil || oid == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	grp := t.origins[oid]
	if grp == nil {
		grp = &originSiblingGroup{siblings: map[string]*SiblingInfo{}}
		t.origins[oid] = grp
	}
	grp.deferred = upsertDeferredReport(grp.deferred, item)
	now := t.nowLocked()
	if grp.batchWaitSince.IsZero() {
		grp.batchWaitSince = now
	}
	if grp.waitTimer == nil && t.afterFunc != nil {
		rem := max(time.Duration(0), SpawnedWaitMax-now.Sub(grp.batchWaitSince))
		grp.waitTimerGen++
		gen := grp.waitTimerGen
		grp.waitTimer = t.afterFunc(rem, func() { t.onWaitTimeout(oid, gen) })
	}
}

// Release 停止聚批等待定时器，取出该来源会话下全部已暂存兄弟汇报并合并可选新项，统一附带卡审兄弟点名尾注后交由 enqueue 投递。
func (t *SpawnedReportTracker) Release(originID string, item *SpawnedReportItem, waitingLabels []string) []SpawnedReportItem {
	oid := strings.TrimSpace(originID)
	if t == nil || (oid == "" && item == nil) {
		return nil
	}
	t.mu.Lock()
	var items []SpawnedReportItem
	if grp := t.origins[oid]; grp != nil {
		items = t.drainDeferredLocked(oid, grp)
	}
	if item != nil {
		items = upsertDeferredReport(items, *item)
	}
	enqueue, closed := t.enqueue, t.closed
	t.mu.Unlock()

	if len(items) == 0 {
		return nil
	}
	return t.flushItems(enqueue, closed, items, waitingLabels)
}

// OnApprovalChanged 在审批队列发生变动时由宿主触发：若 sessionID 所属同源组存在已暂存兄弟汇报，
// 且剩余活跃兄弟已全部进入人工审批等待态（或达到 SpawnedWaitMax 超时），立即释放全部已就绪汇报并点名卡审兄弟。
// 注意：该函数会在释放内部锁后同步调用 ApprovalProbe(context.Background(), ids)。
func (t *SpawnedReportTracker) OnApprovalChanged(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if t == nil || sid == "" {
		return false
	}
	t.mu.Lock()
	originID, ok := t.byChild[sid]
	grp := t.origins[originID]
	if t.closed || !ok || grp == nil || len(grp.deferred) == 0 {
		t.mu.Unlock()
		return false
	}
	ids, probe := append([]string(nil), grp.order...), t.probe
	t.mu.Unlock()

	if probe == nil && len(ids) > 0 {
		return false
	}
	waitingMap := runApprovalProbe(context.Background(), probe, ids)

	t.mu.Lock()
	grp = t.origins[originID]
	if t.closed || grp == nil || len(grp.deferred) == 0 {
		t.mu.Unlock()
		return false
	}
	st := t.siblingStatusLocked(originID, waitingMap)
	if st.ShouldWait {
		t.mu.Unlock()
		return false
	}
	items := t.drainDeferredLocked(originID, grp)
	enqueue := t.enqueue
	t.mu.Unlock()

	t.flushItems(enqueue, false, items, waitingLabelsFromStatus(st))
	return true
}

func (t *SpawnedReportTracker) onWaitTimeout(originID string, gen uint64) {
	t.mu.Lock()
	grp := t.origins[originID]
	if t.closed || grp == nil || grp.waitTimerGen != gen {
		t.mu.Unlock()
		return
	}
	grp.waitTimer = nil
	if len(grp.deferred) == 0 {
		t.mu.Unlock()
		return
	}
	ids, probe := append([]string(nil), grp.order...), t.probe
	t.mu.Unlock()

	waitingMap := runApprovalProbe(context.Background(), probe, ids)

	t.mu.Lock()
	grp = t.origins[originID]
	if t.closed || grp == nil || grp.waitTimerGen != gen || len(grp.deferred) == 0 {
		t.mu.Unlock()
		return
	}
	st := t.siblingStatusLocked(originID, waitingMap)
	items := t.drainDeferredLocked(originID, grp)
	enqueue := t.enqueue
	t.mu.Unlock()

	t.flushItems(enqueue, false, items, waitingLabelsFromStatus(st))
}

func (t *SpawnedReportTracker) flushItems(
	enqueue func(SpawnedReportItem),
	closed bool,
	items []SpawnedReportItem,
	waitingLabels []string,
) []SpawnedReportItem {
	anyWake := false
	for _, it := range items {
		if it.Wake {
			anyWake = true
			break
		}
	}
	out := make([]SpawnedReportItem, len(items))
	for i, it := range items {
		if anyWake {
			// 同批释放中任一兄弟需唤醒来源时，整批一起随该唤醒送达，避免失败兄弟滞留 held。
			it.Wake = true
		}
		if len(waitingLabels) > 0 {
			it.WaitingLabels = slices.Clone(waitingLabels)
		}
		out[i] = it
	}
	if !closed && enqueue != nil {
		for _, it := range out {
			enqueue(it)
		}
	}
	return out
}

// CarryWake 登记派生会话因本轮结束仍有未归子任务而暂缓回传，将其唤醒来源会话的权利顺延至收尾轮。
func (t *SpawnedReportTracker) CarryWake(spawnedID string) {
	sid := strings.TrimSpace(spawnedID)
	if t == nil || sid == "" {
		return
	}
	t.mu.Lock()
	if !t.closed {
		t.carryWake[sid] = true
	}
	t.mu.Unlock()
}

// TakeCarry 原子取出并清除指定派生会话顺延的唤醒来源标记。
func (t *SpawnedReportTracker) TakeCarry(spawnedID string) bool {
	sid := strings.TrimSpace(spawnedID)
	if t == nil || sid == "" {
		return false
	}
	t.mu.Lock()
	ok := t.carryWake[sid]
	delete(t.carryWake, sid)
	t.mu.Unlock()
	return ok
}

func (t *SpawnedReportTracker) carryReadLetters(spawnedID string, letterIDs []string) {
	sid := strings.TrimSpace(spawnedID)
	if t == nil || sid == "" || len(letterIDs) == 0 {
		return
	}
	t.mu.Lock()
	if !t.closed {
		existing := t.carryLetters[sid]
		for _, id := range letterIDs {
			if id != "" && !slices.Contains(existing, id) {
				existing = append(existing, id)
			}
		}
		t.carryLetters[sid] = existing
	}
	t.mu.Unlock()
}

func (t *SpawnedReportTracker) takeCarryReadLetters(spawnedID string) []string {
	sid := strings.TrimSpace(spawnedID)
	if t == nil || sid == "" {
		return nil
	}
	t.mu.Lock()
	ids := t.carryLetters[sid]
	delete(t.carryLetters, sid)
	t.mu.Unlock()
	return ids
}

func (t *SpawnedReportTracker) siblingStatusLocked(originID string, waitingMap map[string]bool) SiblingWaitStatus {
	st := SiblingWaitStatus{OriginID: originID}
	grp := t.origins[originID]
	if grp == nil || len(grp.siblings) == 0 {
		return st
	}
	for _, id := range grp.order {
		info := grp.siblings[id]
		if info == nil {
			continue
		}
		if waitingMap[id] {
			st.WaitingApproval = append(st.WaitingApproval, *info)
		} else {
			st.Active = append(st.Active, *info)
		}
	}
	if !grp.batchWaitSince.IsZero() && t.nowLocked().Sub(grp.batchWaitSince) >= SpawnedWaitMax {
		st.TimedOut = true
	}
	// 仅当存在未被审批阻塞的活跃兄弟且未超过 SpawnedWaitMax 时继续等待聚批。
	st.ShouldWait = len(st.Active) > 0 && !st.TimedOut
	return st
}

func (t *SpawnedReportTracker) removeSiblingLocked(originID, spawnedID string) {
	delete(t.byChild, spawnedID)
	grp := t.origins[originID]
	if grp == nil {
		return
	}
	delete(grp.siblings, spawnedID)
	for i, id := range grp.order {
		if id == spawnedID {
			grp.order = append(grp.order[:i], grp.order[i+1:]...)
			break
		}
	}
	if len(grp.siblings) == 0 && len(grp.deferred) == 0 {
		t.stopWaitTimerLocked(grp)
		delete(t.origins, originID)
	}
}

// ForgetSession 清理指定会话作为来源会话或派生会话的全部兄弟集合、待释放定时器与 CarryWake 记录；
// 若被移除的派生会话恰好是阻塞同源暂存汇报的最后一个活跃兄弟，则同步释放同源已就绪汇报避免空等。
func (t *SpawnedReportTracker) ForgetSession(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if t == nil || sid == "" {
		return
	}
	var (
		releaseItems []SpawnedReportItem
		enqueue      func(SpawnedReportItem)
		closed       bool
	)
	t.mu.Lock()
	delete(t.carryWake, sid)
	delete(t.carryLetters, sid)
	if originID, ok := t.byChild[sid]; ok {
		t.removeSiblingLocked(originID, sid)
		if grp := t.origins[originID]; grp != nil && len(grp.siblings) == 0 && len(grp.deferred) > 0 {
			releaseItems = t.drainDeferredLocked(originID, grp)
			enqueue, closed = t.enqueue, t.closed
		}
	}
	if grp := t.origins[sid]; grp != nil {
		t.stopWaitTimerLocked(grp)
		for childID := range grp.siblings {
			delete(t.byChild, childID)
		}
		delete(t.origins, sid)
	}
	t.mu.Unlock()

	if len(releaseItems) > 0 {
		t.flushItems(enqueue, closed, releaseItems, nil)
	}
}

// Close 停掉全部聚批等待定时器并阻止后续登记或异步回调，避免进程或测试退出时资源泄漏。
func (t *SpawnedReportTracker) Close() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.closed = true
	for oid, grp := range t.origins {
		t.stopWaitTimerLocked(grp)
		delete(t.origins, oid)
	}
	clear(t.byChild)
	clear(t.carryWake)
	clear(t.carryLetters)
	t.mu.Unlock()
}

func upsertDeferredReport(dst []SpawnedReportItem, item SpawnedReportItem) []SpawnedReportItem {
	if item.SpawnedID != "" {
		for i := range dst {
			if dst[i].SpawnedID == item.SpawnedID {
				dst[i] = item
				return dst
			}
		}
	}
	return append(dst, item)
}
