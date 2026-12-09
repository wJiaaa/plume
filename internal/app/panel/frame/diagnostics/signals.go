// signals.go 集中管理后台任务与调用轨迹面板的 MyGo 1.0 信号协调器，
// 使主面板与 Overlay 浮层按同一状态指针共享响应式信号，并随组件生命周期自动回收。
package diagnostics

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	corediag "plume/internal/core/agent/runtime/diagnostics"
)

type tasksBridge struct {
	st             *statediag.JobsPanelState
	refs           int
	rev            *ui.Signal[uint64]
	filter         *ui.Signal[int]
	endedOpen      *ui.Signal[bool]
	fullLogOpen    *ui.Signal[bool]
	forceKillOpen  *ui.Signal[bool]
	busyJobID      *ui.Signal[string]
	selectedJobID  *ui.Signal[string]
	highlightJobID *ui.Signal[string]
	tick           *ui.Signal[time.Time]
}

type traceBridge struct {
	st             *statediag.TracePanelState
	refs           int
	rev            *ui.Signal[uint64]
	query          *ui.Signal[string]
	focusField     *ui.Signal[string]
	selectedID     *ui.Signal[string]
	targetEntryID  *ui.Signal[string]
	detailWidth    *ui.Signal[float32]
	detailResizing *ui.Signal[bool]
	detailTab      *ui.Signal[int]
	followLatest   *ui.Signal[bool]
	filterMenuOpen *ui.Signal[bool]
	exportMenuOpen *ui.Signal[bool]

	sessionID     string
	sessionIDFn   func() string
	onReadRequest func(sessionID, requestID string) (*corediag.RequestPayload, error)
	entriesFn     func() []corediag.Entry
}

func (b *traceBridge) currentSessionID() string {
	if b != nil && b.sessionIDFn != nil {
		if sid := b.sessionIDFn(); sid != "" {
			return sid
		}
	}
	if b != nil {
		return b.sessionID
	}
	return ""
}

var (
	tasksBridges sync.Map // map[*statediag.JobsPanelState]*tasksBridge（主线程按状态指针共享信号，零互斥锁）
	traceBridges sync.Map // map[*statediag.TracePanelState]*traceBridge（主线程按状态指针共享信号，零互斥锁）
)

func acquireTasksBridge(st *statediag.JobsPanelState, initNow time.Time) (*tasksBridge, bool) {
	var b *tasksBridge
	created := false
	if raw, ok := tasksBridges.Load(st); ok {
		b = raw.(*tasksBridge)
	} else {
		st.EnsureInit()
		cand := &tasksBridge{
			st:             st,
			rev:            ui.NewSignal[uint64](0),
			filter:         ui.NewSignal(int(st.Filter)),
			endedOpen:      ui.NewSignal(st.EndedOpen),
			fullLogOpen:    ui.NewSignal(st.FullLogDrawerOpen),
			forceKillOpen:  ui.NewSignal(st.ConfirmForceKill != nil),
			busyJobID:      ui.NewSignal(st.BusyJobID),
			selectedJobID:  ui.NewSignal(st.SelectedJobID),
			highlightJobID: ui.NewSignal(st.HighlightJobID),
			tick:           ui.NewSignal(initNow),
		}
		if actual, loaded := tasksBridges.LoadOrStore(st, cand); loaded {
			b = actual.(*tasksBridge)
		} else {
			b = cand
			created = true
		}
	}
	b.refs++

	ui.OnCleanup(func() {
		b.refs--
		if b.refs <= 0 {
			tasksBridges.CompareAndDelete(st, b)
		}
	})
	return b, created
}

func (b *tasksBridge) bump() {
	if b == nil {
		return
	}
	b.rev.Update(func(v uint64) uint64 { return v + 1 })
}

func (b *tasksBridge) syncFromState() {
	if b == nil || b.st == nil {
		return
	}
	st := b.st
	st.EnsureInit()
	b.filter.Set(int(st.Filter))
	b.endedOpen.Set(st.EndedOpen)
	b.fullLogOpen.Set(st.FullLogDrawerOpen)
	b.forceKillOpen.Set(st.ConfirmForceKill != nil)
	b.busyJobID.Set(st.BusyJobID)
	b.selectedJobID.Set(st.SelectedJobID)
	b.highlightJobID.Set(st.HighlightJobID)
	b.bump()
}

// SyncTasksState 在外部宿主或异步回调直接更新 JobsPanelState 后，
// 将普通状态字段同步推送至已挂载的后台任务面板与浮层 1.0 信号。
func SyncTasksState(st *statediag.JobsPanelState) {
	if st == nil {
		return
	}
	if raw, ok := tasksBridges.Load(st); ok {
		raw.(*tasksBridge).syncFromState()
	}
}

func acquireTraceBridge(st *statediag.TracePanelState) (*traceBridge, bool) {
	var b *traceBridge
	created := false
	if raw, ok := traceBridges.Load(st); ok {
		b = raw.(*traceBridge)
	} else {
		st.EnsureInit()
		cand := &traceBridge{
			st:             st,
			rev:            ui.NewSignal[uint64](0),
			query:          ui.NewSignal(st.Query),
			focusField:     ui.NewSignal(st.FocusField),
			selectedID:     ui.NewSignal(st.SelectedEntryID),
			targetEntryID:  ui.NewSignal(st.TargetEntryID),
			detailWidth:    ui.NewSignal(statediag.ClampDetailWidth(st.DetailWidth)),
			detailResizing: ui.NewSignal(st.DetailResizing),
			detailTab:      ui.NewSignal(int(st.DetailTab)),
			followLatest:   ui.NewSignal(st.FollowLatest),
			filterMenuOpen: ui.NewSignal(st.FilterMenuOpen),
			exportMenuOpen: ui.NewSignal(st.Export.MenuOpen),
		}
		if actual, loaded := traceBridges.LoadOrStore(st, cand); loaded {
			b = actual.(*traceBridge)
		} else {
			b = cand
			created = true
		}
	}
	b.refs++

	ui.OnCleanup(func() {
		b.refs--
		if b.refs <= 0 {
			traceBridges.CompareAndDelete(st, b)
		}
	})
	return b, created
}

func (b *traceBridge) bump() {
	if b == nil {
		return
	}
	b.rev.Update(func(v uint64) uint64 { return v + 1 })
}

func (b *traceBridge) loadRequestForSelected() {
	if b == nil || b.st == nil || b.onReadRequest == nil {
		return
	}
	st := b.st
	if st.SelectedEntryID == "" {
		return
	}
	var entries []corediag.Entry
	if b.entriesFn != nil {
		entries = b.entriesFn()
	} else {
		entries = st.SessionCache(b.currentSessionID()).Entries
	}
	if entry, ok := findEntryByID(entries, st.SelectedEntryID); ok {
		ensureRequestPayloadLoaded(st, b.currentSessionID(), b.onReadRequest, entry)
	}
}

func (b *traceBridge) syncFromState() {
	if b == nil || b.st == nil {
		return
	}
	st := b.st
	st.EnsureInit()
	b.loadRequestForSelected()
	b.query.Set(st.Query)
	b.focusField.Set(st.FocusField)
	b.selectedID.Set(st.SelectedEntryID)
	b.targetEntryID.Set(st.TargetEntryID)
	b.detailWidth.Set(statediag.ClampDetailWidth(st.DetailWidth))
	b.detailResizing.Set(st.DetailResizing)
	b.detailTab.Set(int(st.DetailTab))
	b.followLatest.Set(st.FollowLatest)
	b.filterMenuOpen.Set(st.FilterMenuOpen)
	b.exportMenuOpen.Set(st.Export.MenuOpen)
	b.bump()
}

func (b *traceBridge) selectEntry(e corediag.Entry) {
	if b == nil || b.st == nil {
		return
	}
	b.st.SelectEntry(e)
	ensureRequestPayloadLoaded(b.st, b.currentSessionID(), b.onReadRequest, e)
	b.syncFromState()
}

func (b *traceBridge) clearSelection() {
	if b == nil || b.st == nil {
		return
	}
	b.st.ClearSelection()
	b.selectedID.Set("")
	b.targetEntryID.Set("")
	b.detailResizing.Set(false)
	b.bump()
}

// SyncTraceState 在外部宿主、测试或异步加载回调直接修改 TracePanelState 后，
// 将普通状态字段同步推送至已挂载的调用轨迹面板与浮层 1.0 信号，并按需拉取已选请求的原始载荷。
func SyncTraceState(st *statediag.TracePanelState) {
	if st == nil {
		return
	}
	if raw, ok := traceBridges.Load(st); ok {
		raw.(*traceBridge).syncFromState()
	}
}

// ensureRequestPayloadLoaded 仅在选中了模型请求条目且尚未缓存时按需拉取脱敏原始请求体（绝不进入列表搜索与导出）。
func ensureRequestPayloadLoaded(
	st *statediag.TracePanelState,
	sessionID string,
	onRead func(sessionID, requestID string) (*corediag.RequestPayload, error),
	entry corediag.Entry,
) {
	if st == nil || onRead == nil || entry.RequestID == "" || entry.Input != "" || st.LoadedRequestID == entry.RequestID {
		return
	}
	st.LoadedRequestID = entry.RequestID
	payload, err := onRead(sessionID, entry.RequestID)
	if err != nil {
		st.LoadedRequestErr = err.Error()
		st.LoadedRequestJSON = ""
		return
	}
	if payload == nil {
		st.LoadedRequestErr = ""
		st.LoadedRequestJSON = ""
		return
	}
	raw, merr := json.MarshalIndent(payload, "", "  ")
	if merr != nil {
		st.LoadedRequestErr = merr.Error()
		st.LoadedRequestJSON = ""
		return
	}
	st.LoadedRequestErr = ""
	st.LoadedRequestJSON = string(raw)
}

// watchRev 构造先订阅修订信号再读取派生值的响应式闭包，消除诊断面板各视图重复的修订订阅样板。
func watchRev[T any](sig ui.Reader[uint64], read func() T) func() T {
	return func() T {
		_ = sig.Get()
		return read()
	}
}

func watchExternalRevision(rev *ui.Signal[uint64], syncFn func()) {
	if rev == nil || syncFn == nil {
		return
	}
	first := true
	ui.Watch(rev.Get, func(_, _ uint64) {
		if first {
			first = false
			return
		}
		syncFn()
	})
}

func findEntryByID(list []corediag.Entry, id string) (corediag.Entry, bool) {
	for i := range list {
		if list[i].ID == id {
			return list[i], true
		}
	}
	return corediag.Entry{}, false
}

type traceEntriesSnapshot struct {
	entries []corediag.Entry
	index   map[string]int
}

func buildTraceEntriesSnapshot(entries []corediag.Entry) *traceEntriesSnapshot {
	idx := make(map[string]int, len(entries))
	for i := range entries {
		idx[entries[i].ID] = i
	}
	return &traceEntriesSnapshot{entries: entries, index: idx}
}

func (s *traceEntriesSnapshot) lookup(id string) (corediag.Entry, bool) {
	if s == nil {
		return corediag.Entry{}, false
	}
	if i, ok := s.index[id]; ok && i >= 0 && i < len(s.entries) {
		return s.entries[i], true
	}
	return corediag.Entry{}, false
}

func (s *traceEntriesSnapshot) neighbor(id string, step int) *corediag.Entry {
	if s == nil {
		return nil
	}
	i, ok := s.index[id]
	if !ok {
		return nil
	}
	j := i + step
	if j < 0 || j >= len(s.entries) {
		return nil
	}
	v := s.entries[j]
	return &v
}

type traceTimelineSnapshot struct {
	calls  []corediag.Entry
	byID   map[string]corediag.Entry
	fromMs int64
	toMs   int64
}

func buildTraceTimelineSnapshot(all []corediag.Entry) *traceTimelineSnapshot {
	snap := &traceTimelineSnapshot{byID: make(map[string]corediag.Entry)}
	for _, e := range all {
		if e.Source != corediag.SourceRequest && e.Source != corediag.SourceToolCall {
			continue
		}
		snap.calls = append(snap.calls, e)
		snap.byID[e.ID] = e
		start, end := entryStartMs(e), entryEndMs(e)
		if snap.fromMs == 0 || start < snap.fromMs {
			snap.fromMs = start
		}
		if end > snap.toMs {
			snap.toMs = end
		}
	}
	if snap.toMs <= snap.fromMs {
		snap.toMs = snap.fromMs + 1
	}
	return snap
}

func newTraceMemos(
	st *statediag.TracePanelState, host TraceHost, bridge *traceBridge,
) (allMemo *ui.Memo[*traceEntriesSnapshot], timelineMemo *ui.Memo[*traceTimelineSnapshot], filteredMemo *ui.Memo[*traceEntriesSnapshot]) {
	allMemo = ui.NewMemo(func() *traceEntriesSnapshot {
		_ = bridge.rev.Get()
		return buildTraceEntriesSnapshot(host.currentEntries(st))
	})
	timelineMemo = ui.NewMemo(func() *traceTimelineSnapshot {
		return buildTraceTimelineSnapshot(allMemo.Get().entries)
	})
	filteredMemo = ui.NewMemo(func() *traceEntriesSnapshot {
		_ = bridge.rev.Get()
		_ = bridge.query.Get()
		return buildTraceEntriesSnapshot(st.FilterEntries(allMemo.Get().entries))
	})
	return allMemo, timelineMemo, filteredMemo
}
