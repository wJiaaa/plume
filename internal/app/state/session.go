// session.go 定义会话视图 SessionView、单会话响应式信号注册与合流、全局运行态检测以及跨窗口视口协调入口。
package state

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
)

// MaxColdSessionViews 限制常驻内存中的冷会话视图上限；超出后按最近访问序淘汰，重开时从 SQLite 重新水合。
const MaxColdSessionViews = 8

// SessionReactiveSignals 封装单个会话视图的消息流、运行态、队列、会话元状态与待办细粒度主线程响应式信号。
type SessionReactiveSignals struct {
	MessagesRev *ui.Signal[uint64]
	RunningRev  *ui.Signal[uint64]
	QueueRev    *ui.Signal[uint64]
	MetaRev     *ui.Signal[uint64]
	TodoRev     *ui.Signal[uint64]
}

// NewSessionReactiveSignals 创建单会话全套细粒度主线程响应式信号集合。
func NewSessionReactiveSignals() *SessionReactiveSignals {
	return &SessionReactiveSignals{
		MessagesRev: ui.NewSignal(uint64(0)),
		RunningRev:  ui.NewSignal(uint64(0)),
		QueueRev:    ui.NewSignal(uint64(0)),
		MetaRev:     ui.NewSignal(uint64(0)),
		TodoRev:     ui.NewSignal(uint64(0)),
	}
}

// WatchMessages 响应式订阅本会话的消息流结构、工具生命周期、重试、压缩与加载修订号。
func (s *SessionReactiveSignals) WatchMessages() uint64 {
	if s == nil {
		return 0
	}
	return kit.WatchExistingRev(s.MessagesRev)
}

// BumpMessages 递增本会话消息流修订号。
func (s *SessionReactiveSignals) BumpMessages() {
	if s != nil {
		kit.BumpExistingRev(s.MessagesRev)
	}
}

// WatchRunning 响应式订阅本会话运行/压缩/截断/停止原因与工具步进修订号。
func (s *SessionReactiveSignals) WatchRunning() uint64 {
	if s == nil {
		return 0
	}
	return kit.WatchExistingRev(s.RunningRev)
}

// BumpRunning 递增本会话运行态修订号。
func (s *SessionReactiveSignals) BumpRunning() {
	if s != nil {
		kit.BumpExistingRev(s.RunningRev)
	}
}

// WatchQueue 响应式订阅本会话待发队列与拖拽重排修订号。
func (s *SessionReactiveSignals) WatchQueue() uint64 {
	if s == nil {
		return 0
	}
	return kit.WatchExistingRev(s.QueueRev)
}

// BumpQueue 递增本会话待发队列修订号。
func (s *SessionReactiveSignals) BumpQueue() {
	if s != nil {
		kit.BumpExistingRev(s.QueueRev)
	}
}

// WatchMeta 响应式订阅本会话上下文估算、选择卡、折叠展开、原地编辑与会话级模型档位等局部元状态修订号。
func (s *SessionReactiveSignals) WatchMeta() uint64 {
	if s == nil {
		return 0
	}
	return kit.WatchExistingRev(s.MetaRev)
}

// BumpMeta 递增本会话局部元状态修订号。
func (s *SessionReactiveSignals) BumpMeta() {
	if s != nil {
		kit.BumpExistingRev(s.MetaRev)
	}
}

// WatchTodo 响应式订阅本会话待办卡展开态与时间线缓存修订号。
func (s *SessionReactiveSignals) WatchTodo() uint64 {
	if s == nil {
		return 0
	}
	return kit.WatchExistingRev(s.TodoRev)
}

// BumpTodo 递增本会话待办修订号。
func (s *SessionReactiveSignals) BumpTodo() {
	if s != nil {
		kit.BumpExistingRev(s.TodoRev)
	}
}

// BumpLifecycle 在会话视图挂载合流、卸载或删除前统一唤醒本会话全部细粒度订阅者。
func (s *SessionReactiveSignals) BumpLifecycle() {
	if s == nil {
		return
	}
	kit.BumpExistingRev(s.MessagesRev)
	kit.BumpExistingRev(s.RunningRev)
	kit.BumpExistingRev(s.QueueRev)
	kit.BumpExistingRev(s.MetaRev)
	kit.BumpExistingRev(s.TodoRev)
}

// SessionView 是一个打开过的会话视图：承载消息列表、待发队列、运行取消句柄、主视口状态与会话细粒度信号。
type SessionView struct {
	// Id 为空时是还没存进会话库的新对话。
	Id string
	// ViewKey 是稳定的界面节点 key，避免新对话 adoptDraft 拿到正式 id 时重建整棵转录树。
	ViewKey  string
	Messages []*transcript.ChatMessage
	Queue    []session.QueueItem
	// QueueOpGen 在主线程每次乐观修改 Queue 时单调递增，防止后台写败回读快照覆盖后续新状态。
	QueueOpGen uint64
	// QueueNeedsResync 标记曾有旧世代写败或回读失败未能即时回滚，需在最新写胜收敛时按 SQLite 权威快照对账清零。
	QueueNeedsResync bool
	Loading          bool
	Truncating       bool
	// Disposed 为真表示该会话视图已被删除或被切项目弃置，禁止在途回调再次重启新轮或复活会话。
	Disposed bool
	// Cancel 不为 nil 时有一轮在跑，调用它停下这一轮。
	Cancel context.CancelFunc
	// TitleCancel 在删除或弃置会话时取消后台自动标题请求，正常首轮收尾时不取消它。
	TitleCancel context.CancelFunc
	// PendingSendNow 在用户点「现在就发」打断当前轮后立刻接着发出。
	PendingSendNow *session.QueueItem
	RevealPump     transcript.RevealPumpState
	// PendingResend 在连接/等重试期间确认切换模型后，等待旧轮收尾并原位截断重发。
	PendingResend *PendingModelResend
	// LastStop 记录本会话最近一轮非正常结束的原因，供转录尾部 ResumeRow 精确呈现。
	LastStop *session.TurnStop
	// CompactionRuns 记录展示在转录流中的压缩状态行；Compacting 防止并发重复压缩或压缩期间启动新轮。
	CompactionRuns     []session.CompactionRun
	Compacting         bool
	ContextEstimate    *session.ContextEstimate
	ContextMemExpanded bool

	transcript.TranscriptViewport
	GroupExpanded      map[string]bool
	QueueDragID        string
	QueueDragFrom      int
	QueueDragTo        int
	QueueDragStartY    float32
	QueueDragDeltaY    float32
	QueueDragging      bool
	ActiveToolStep     string
	LastToolName       string
	LastToolSummary    string
	LastToolFinishedAt time.Time
	TurnRun            transcript.TurnRunMetrics
	TouchedFiles       map[string]bool
	// TranscriptCache / RoundCache / RoundWeights 按轻量签名缓存虚拟列表、已结算回合条目与回合权重，避免每帧全量扫描。
	TranscriptCacheValid bool
	TranscriptCacheSig   uint64
	TranscriptCacheCount int
	TranscriptCacheItems []transcript.TranscriptItem
	RoundCache           []transcript.TranscriptRoundCacheEntry
	RoundWeights         struct {
		Valid  bool
		Sig    uint64
		Count  int
		Values []int
	}
	NativeUI SessionNativeUIStates
	EnvProj  envview.SessionEnvProjection
	// ActiveStreamWatchers 记录当前挂载着本会话流式视图的嵌入式子窗格计数，供流式合批器判定可见性。
	ActiveStreamWatchers int
	// SyncStreamVisibility 在主线程刷新本会话流式合批器的可见态并在变可见时立即冲刷积压增量。
	SyncStreamVisibility func()
	// CloseStreamCoalescer 在单轮收尾前冲刷残余流式增量并关闭合批定时器（主线程调用）。
	CloseStreamCoalescer func()
	// LastAccessSeq 记录本视图在主线程最近一次被激活或访问的单调序号，供冷会话 LRU 驱逐排序。
	LastAccessSeq uint64
	signals       *SessionReactiveSignals
}

// Signals 惰性创建并返回本 SessionView 专属的细粒度响应式信号集合（主线程独占）。
func (v *SessionView) Signals() *SessionReactiveSignals {
	if v == nil {
		return nil
	}
	if v.signals == nil {
		v.signals = NewSessionReactiveSignals()
	}
	return v.signals
}

// SessionSignal 返回指定正式会话 ID 专属的细粒度响应式信号集合（主线程独占）。
// 空串或纯空白 ID 直接返回 nil 且绝不向 sessionSignals 表写入空键；若视图已存在则合流同一指针。
func (a *App) SessionSignal(sid string) *SessionReactiveSignals {
	sid = strings.TrimSpace(sid)
	if a == nil || sid == "" {
		return nil
	}
	if a.AgentRuntime.sessionSignals == nil {
		a.AgentRuntime.sessionSignals = map[string]*SessionReactiveSignals{}
	}
	if sig := a.AgentRuntime.sessionSignals[sid]; sig != nil {
		if v := a.Views[sid]; v != nil && v.signals == nil {
			v.signals = sig
		}
		return sig
	}
	var sig *SessionReactiveSignals
	if v := a.Views[sid]; v != nil {
		sig = v.Signals()
	} else {
		sig = NewSessionReactiveSignals()
	}
	a.AgentRuntime.sessionSignals[sid] = sig
	return sig
}

// ViewSignal 按目标会话 ID 与视图返回合流后的细粒度响应式信号：优先按非空 sid 绑定 App 槽位，草稿回退 view.Signals()。
func (a *App) ViewSignal(sid string, view *SessionView) *SessionReactiveSignals {
	if sid == "" && view != nil {
		sid = view.Id
	}
	if a != nil && strings.TrimSpace(sid) != "" {
		sig := a.SessionSignal(sid)
		if view != nil && view.signals == nil {
			view.signals = sig
		}
		return sig
	}
	if view != nil {
		return view.Signals()
	}
	return nil
}

// ForgetSessionSignal 在会话删除清理前先唤醒所有仍在订阅该槽位的组件，再从 sessionSignals 表内删除防泄漏。
func (a *App) ForgetSessionSignal(sid string) {
	sid = strings.TrimSpace(sid)
	if a == nil || sid == "" || a.AgentRuntime.sessionSignals == nil {
		return
	}
	if sig, ok := a.AgentRuntime.sessionSignals[sid]; ok {
		if sig != nil {
			sig.BumpLifecycle()
		}
		delete(a.AgentRuntime.sessionSignals, sid)
	}
}

// UiKey 返回当前 SessionView 在转录列表与滚动条上的稳定 key：
// 同一新对话从草稿落盘拿到正式 id 时保持不变，切换不同 SessionView 时变化。
func (v *SessionView) UiKey() string {
	if v == nil {
		return ""
	}
	if v.ViewKey == "" {
		if v.Id != "" {
			v.ViewKey = v.Id
		} else {
			v.ViewKey = fmt.Sprintf("draft-%p", v)
		}
	}
	return v.ViewKey
}

// AnchorSentMessage 在主视口激活指定用户消息的回合最小高锚定。
func (v *SessionView) AnchorSentMessage(msgID int) {
	if v == nil {
		return
	}
	v.TranscriptViewport.AnchorSentMessage(msgID)
}

// ReleasePendingRevealWaiters 在对话流列表卸载时释放仍在等待首帧挂载的播尾等待者，
// 避免用户在回复首帧渲染前就切走会话时交互卡干等兜底超时。
func (v *SessionView) ReleasePendingRevealWaiters(post func(func())) {
	if v == nil {
		return
	}
	for i := len(v.Messages) - 1; i >= 0; i-- {
		m := v.Messages[i]
		if m == nil {
			continue
		}
		if m.Mine {
			break
		}
		if m.RevealGate.LiveMounts <= 0 {
			m.NotifyRevealWaiters(post)
		}
	}
}

// IsGroupOpen 返回指定工具组或思考块在本会话视图内的展开状态。
func (v *SessionView) IsGroupOpen(key string) bool {
	if v == nil || v.GroupExpanded == nil {
		return false
	}
	return v.GroupExpanded[key]
}

// SetGroupOpen 设置指定工具组或思考块在本会话视图内的展开状态。
func (v *SessionView) SetGroupOpen(key string, open bool) {
	if v == nil {
		return
	}
	if v.GroupExpanded == nil {
		v.GroupExpanded = map[string]bool{}
	}
	v.GroupExpanded[key] = open
}

// RecordUnreadIfAway 在主视口滚离底端时递增本会话未读计数并同步原生信号。
func (v *SessionView) RecordUnreadIfAway() {
	if v == nil {
		return
	}
	v.TranscriptViewport.RecordUnreadIfAway()
}

// activeTurnAnchor 返回当前末尾活跃回合的首条助手消息 ID 与开始时间（与运行行 turnKey 计算保持一致）。
func (v *SessionView) activeTurnAnchor() (int, time.Time) {
	if v == nil || len(v.Messages) == 0 {
		return 0, time.Time{}
	}
	var first *transcript.ChatMessage
	for i := len(v.Messages) - 1; i >= 0; i-- {
		m := v.Messages[i]
		if m == nil {
			continue
		}
		if m.Mine {
			break
		}
		first = m
	}
	if first == nil {
		return 0, time.Time{}
	}
	start := first.RunStartedAt
	if start.IsZero() {
		start = first.StartedAt
	}
	return first.Id, start
}

// TranscriptViewportFor 返回目标窗格渲染消息流应使用的视口状态：独立会话窗独占 sw.Viewport，其余使用 view.TranscriptViewport。
func (a *App) TranscriptViewportFor(cp *pane.ChatPane, view *SessionView) *transcript.TranscriptViewport {
	if cp != nil && cp.IsPopout() && a != nil {
		if sw := a.PopoutWindowForPane(cp.ID); sw != nil {
			return &sw.Viewport
		}
	}
	if view != nil {
		return &view.TranscriptViewport
	}
	return nil
}

// HoldTranscriptFor 按目标窗格在对应视口上暂缓贴底跟随，避免双窗同开同一会话时相互干扰。
func (a *App) HoldTranscriptFor(cp *pane.ChatPane, view *SessionView, now time.Time, shrinking float32) {
	if vp := a.TranscriptViewportFor(cp, view); vp != nil {
		vp.HoldTranscript(now, shrinking)
	}
}

// ToggleBottomCardViewportFor 按目标窗格协调最末端交付卡展开/收起时的视口锚定策略。
func (a *App) ToggleBottomCardViewportFor(cp *pane.ChatPane, view *SessionView, now time.Time, shrinking float32) {
	if vp := a.TranscriptViewportFor(cp, view); vp != nil {
		vp.ToggleBottomCardViewport(now, shrinking)
	}
}

// OpenPaneFind 打开或重新聚焦目标聊天窗格的会话内容查找条；当前窗格无可搜消息时返回 false。
func (a *App) OpenPaneFind(cp *pane.ChatPane) bool {
	if a == nil {
		return false
	}
	if cp == nil {
		cp = a.ActivePane()
	}
	if cp == nil {
		return false
	}
	sv := a.ViewForPane(cp)
	if sv == nil || sv.Loading || len(sv.Messages) == 0 {
		return false
	}
	cp.EnsureFind().OpenFromSelection()
	return true
}

// ClosePaneFind 关闭目标聊天窗格的会话内容查找条并清空高亮，返回是否实际关闭。
func (a *App) ClosePaneFind(cp *pane.ChatPane) bool {
	if cp == nil && a != nil {
		cp = a.ActivePane()
	}
	if cp == nil {
		return false
	}
	return cp.EnsureFind().Close()
}

// RecordUnreadIfAwayForSession 同时对主视口与正在展示该会话的独立会话窗视口记录离底未读计数。
func (a *App) RecordUnreadIfAwayForSession(view *SessionView) {
	if view == nil {
		return
	}
	view.RecordUnreadIfAway()
	if a != nil && view.Id != "" && a.SessionWindows != nil {
		if sw := a.SessionWindows[view.Id]; sw != nil {
			sw.Viewport.RecordUnreadIfAway()
		}
	}
}

// ResetTranscriptToLatestForSession 同时将主视口与同会话独立窗口的转录视口恢复至末尾最新位置。
func (a *App) ResetTranscriptToLatestForSession(view *SessionView) {
	if view == nil {
		return
	}
	view.TranscriptViewport.ResetToLatest()
	if a != nil && view.Id != "" && a.SessionWindows != nil {
		if sw := a.SessionWindows[view.Id]; sw != nil {
			sw.Viewport.ResetToLatest()
		}
	}
}

// AnchorTranscriptToSentMessageForSession 同时为主视口与同会话独立窗口激活发送消息的回合最小高锚定。
func (a *App) AnchorTranscriptToSentMessageForSession(view *SessionView, msgID int) {
	if view == nil {
		return
	}
	view.TranscriptViewport.AnchorSentMessage(msgID)
	if a != nil && view.Id != "" && a.SessionWindows != nil {
		if sw := a.SessionWindows[view.Id]; sw != nil {
			sw.Viewport.AnchorSentMessage(msgID)
		}
	}
}

// HasAtEndTranscript 报告目标会话当前是否在主窗格或独立会话窗挂载了停在末尾的对话流列表，
// 用于识别刚收到首字、尚未经历下一帧渲染挂载的活跃流式回复。
func (a *App) HasAtEndTranscript(view *SessionView) bool {
	if view == nil {
		return false
	}
	if view.TranscriptViewport.AtEndLive() {
		return true
	}
	if a != nil && view.Id != "" && a.SessionWindows != nil {
		if sw := a.SessionWindows[view.Id]; sw != nil && sw.Viewport.AtEndLive() {
			return true
		}
	}
	return false
}

// SyncRunningStreamVisibility 在会话切换、分屏变化、子窗格显隐或独立窗口开合后，
// 同步全部在途流式合批器的可见态（切入可见立刻冲刷积压内容，切出后台停用定时唤醒）。
func (a *App) SyncRunningStreamVisibility() {
	if a == nil {
		return
	}
	if a.draft != nil && a.draft.SyncStreamVisibility != nil {
		a.draft.SyncStreamVisibility()
	}
	for _, v := range a.Views {
		if v != nil && v.SyncStreamVisibility != nil {
			v.SyncStreamVisibility()
		}
	}
}

// AnyRunning 返回是否存在任意正在执行模型轮次的会话或草稿。
func (a *App) AnyRunning() bool {
	if a.draft != nil && a.draft.Cancel != nil {
		return true
	}
	for _, view := range a.Views {
		if view != nil && view.Cancel != nil {
			return true
		}
	}
	return false
}

// TouchSessionView 更新指定会话视图的最近访问序号（主线程独占），供冷会话 LRU 驱逐判定。
func (a *App) TouchSessionView(id string) {
	if a == nil || strings.TrimSpace(id) == "" || a.Views == nil {
		return
	}
	v := a.Views[id]
	if v == nil || v.Disposed {
		return
	}
	a.SessionList.viewAccessSeq++
	v.LastAccessSeq = a.SessionList.viewAccessSeq
}

func (a *App) collectPinnedSessionViews() map[string]bool {
	pinned := make(map[string]bool, 8)
	pin := func(id string) {
		if id != "" {
			pinned[id] = true
		}
	}
	pin(a.CurrentID)
	if a.Composer.Panes.Primary != nil {
		pin(a.Composer.Panes.Primary.SessionID)
	}
	if a.Composer.Panes.Secondary != nil {
		pin(a.Composer.Panes.Secondary.SessionID)
	}
	for _, cp := range a.Composer.VisibleChildPanes {
		if cp != nil {
			pin(cp.SessionID)
		}
	}
	for sid, sw := range a.SessionWindows {
		pin(sid)
		if sw != nil {
			pin(sw.SessionID)
			if sw.Pane != nil {
				pin(sw.Pane.SessionID)
			}
		}
	}
	for _, w := range a.windows {
		if w == nil {
			continue
		}
		if w.AnchorPaneRef != nil {
			pin(w.AnchorPaneRef.SessionID)
		}
		if w.RenderPane != nil {
			pin(w.RenderPane.SessionID)
		}
		pin(w.Confirms.TargetSessionID)
		for _, ps := range w.panes {
			if ps != nil && ps.Pane != nil {
				pin(ps.Pane.SessionID)
			}
		}
	}
	for _, pa := range a.AgentRuntime.Approvals() {
		if pa == nil {
			continue
		}
		pin(pa.Req.SessionID)
		if pa.HumanReq != nil {
			pin(pa.HumanReq.SessionID)
		}
	}
	for sid, pending := range a.SessionList.PendingDeletes {
		if pending {
			pin(sid)
		}
	}
	return pinned
}

func (v *SessionView) isEvictableCold(id string) bool {
	if v == nil || v.Disposed || (v.Id != "" && v.Id != id) {
		return false
	}
	if v.Cancel != nil || v.TitleCancel != nil || v.Loading || v.Compacting || v.Truncating {
		return false
	}
	if v.PendingSendNow != nil || v.PendingResend != nil || len(v.Queue) > 0 || v.QueueNeedsResync {
		return false
	}
	if v.ActiveStreamWatchers > 0 || (v.ListEl != nil && v.ListEl.Valid()) {
		return false
	}
	return true
}

// EvictColdSessionViews 在主线程淘汰超出 maxCold 上限的最久未访问冷会话视图，返回实际摘除数量。
// 严格保护当前会话、分屏、子窗格、独立窗口、待删除、待审批及运行/加载/队列/已挂载中的视图，统一经 DetachSessionView 摘除。
func (a *App) EvictColdSessionViews(maxCold int) int {
	if a == nil || maxCold < 0 || len(a.Views) <= maxCold {
		return 0
	}
	pinned := a.collectPinnedSessionViews()
	type coldCandidate struct {
		id   string
		view *SessionView
		seq  uint64
	}
	cold := make([]coldCandidate, 0, len(a.Views))
	for id, v := range a.Views {
		if pinned[id] || !v.isEvictableCold(id) {
			continue
		}
		cold = append(cold, coldCandidate{id: id, view: v, seq: v.LastAccessSeq})
	}
	if len(cold) <= maxCold {
		return 0
	}
	slices.SortFunc(cold, func(x, y coldCandidate) int {
		return cmp.Or(cmp.Compare(x.seq, y.seq), cmp.Compare(x.id, y.id))
	})
	evicted := 0
	for _, item := range cold[:len(cold)-maxCold] {
		item.view.Disposed = true
		if a.DetachSessionView(item.id, item.view) {
			evicted++
		}
	}
	return evicted
}
