// layout_signals.go 定义主窗口舞台导航纯标量快照（StageNavSnapshot）、窗口布局域信号集（WindowLayoutSignals）及 App 级布局导航读写入口。
package state

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// StageNavSnapshot 是主舞台路由、双分屏拓扑、导航历史、空白草稿世代与右侧面板摘要的纯标量不可变快照。
// 所有字段均为可比标量，支持单次原子发布与零虚假重算。
type StageNavSnapshot struct {
	InExtensions      bool
	RailPageID        string
	RailPanelScopeKey string
	CurrentID         string
	PrimarySID        string
	SecondarySID      string
	ActivePaneID      string
	SplitEnabled      bool
	SplitActive       bool
	SplitShare        float32
	HistoryIdx        int
	HistoryLen        int
	HasDraft          bool
	DraftEpoch        uint64
	NavEpoch          uint64
	PanelSessionID    string
	PanelOpen         bool
	PanelMax          bool
}

// WindowLayoutSignals 封装单个窗口的布局域细粒度主线程响应式信号：
// StageNav 负责舞台/分屏/历史/面板开关摘要，SidebarOpen 负责侧栏开合，
// SidebarWidthRev 与 PanelGeomRev 分别驱动侧栏拖宽与面板几何刷新。
type WindowLayoutSignals struct {
	StageNav               *ui.Signal[StageNavSnapshot]
	SidebarOpen            *ui.Signal[bool]
	SidebarWidthRev        *ui.Signal[uint64]
	SidebarResizerDragging *ui.Signal[bool]
	PanelGeomRev           *ui.Signal[uint64]

	draftEpoch     uint64
	navEpoch       uint64
	panelSessionID string
	panelOpen      bool
	panelMax       bool
}

func normalizeStageNavShare(v float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
		return 0
	}
	return v
}

// NewWindowLayoutSignals 按给定初始快照与侧栏开关状态创建窗口布局域信号集。
func NewWindowLayoutSignals(snap StageNavSnapshot, sidebarOpen bool) *WindowLayoutSignals {
	snap.SplitShare = normalizeStageNavShare(snap.SplitShare)
	return &WindowLayoutSignals{
		StageNav:               ui.NewSignal(snap),
		SidebarOpen:            ui.NewSignal(sidebarOpen),
		SidebarWidthRev:        ui.NewSignal(uint64(0)),
		SidebarResizerDragging: ui.NewSignal(false),
		PanelGeomRev:           ui.NewSignal(uint64(0)),
		draftEpoch:             snap.DraftEpoch,
		navEpoch:               snap.NavEpoch,
		panelSessionID:         snap.PanelSessionID,
		panelOpen:              snap.PanelOpen,
		panelMax:               snap.PanelMax,
	}
}

// ApplyCachedMeta 将窗口内持久记忆的草稿世代、导航世代与面板摘要回填至新采集的快照。
func (w *WindowLayoutSignals) ApplyCachedMeta(snap StageNavSnapshot) StageNavSnapshot {
	if w == nil {
		return snap
	}
	snap.DraftEpoch = w.draftEpoch
	snap.NavEpoch = w.navEpoch
	snap.PanelSessionID = w.panelSessionID
	snap.PanelOpen = w.panelOpen
	snap.PanelMax = w.panelMax
	snap.SplitShare = normalizeStageNavShare(snap.SplitShare)
	return snap
}

// CommitStageNav 将目标快照按值去重写入 StageNav 信号并同步记忆世代与面板摘要。
func (w *WindowLayoutSignals) CommitStageNav(next StageNavSnapshot) bool {
	if w == nil || w.StageNav == nil {
		return false
	}
	next.SplitShare = normalizeStageNavShare(next.SplitShare)
	w.draftEpoch = next.DraftEpoch
	w.navEpoch = next.NavEpoch
	w.panelSessionID = next.PanelSessionID
	w.panelOpen = next.PanelOpen
	w.panelMax = next.PanelMax
	if w.StageNav.Peek() == next {
		return false
	}
	w.StageNav.Set(next)
	return true
}

// SetPanelSummaryQuiet 静默更新窗口内记忆的面板归属会话、开合态与最大化摘要，不推送 StageNav 信号；
// 供复合切换事务在阶段 1 备齐最新面板摘要，待阶段 2 单次 CommitStageNav 原子发布。
func (w *WindowLayoutSignals) SetPanelSummaryQuiet(sessionID string, open, maximized bool) {
	if w == nil {
		return
	}
	w.panelSessionID = sessionID
	w.panelOpen = open
	w.panelMax = maximized
}

// SyncPanelSummary 原地更新 StageNav 中的面板归属会话、开合态与最大化摘要，仅当摘要变化时推送信号。
func (w *WindowLayoutSignals) SyncPanelSummary(sessionID string, open, maximized bool) bool {
	if w == nil || w.StageNav == nil {
		return false
	}
	w.panelSessionID = sessionID
	w.panelOpen = open
	w.panelMax = maximized
	cur := w.StageNav.Peek()
	if cur.PanelSessionID == sessionID && cur.PanelOpen == open && cur.PanelMax == maximized {
		return false
	}
	cur.PanelSessionID = sessionID
	cur.PanelOpen = open
	cur.PanelMax = maximized
	w.StageNav.Set(cur)
	return true
}

// SetSidebarOpen 差量更新侧栏开合态信号。
func (w *WindowLayoutSignals) SetSidebarOpen(open bool) bool {
	if w == nil || w.SidebarOpen == nil || w.SidebarOpen.Peek() == open {
		return false
	}
	w.SidebarOpen.Set(open)
	return true
}

// BumpSidebarWidth 递增侧栏宽度变更修订号。
func (w *WindowLayoutSignals) BumpSidebarWidth() {
	if w != nil {
		bumpExistingRev(w.SidebarWidthRev)
	}
}

// IsSidebarResizerDragging 响应式读取侧栏边缘分隔条是否正处于拖拽调宽态。
func (w *WindowLayoutSignals) IsSidebarResizerDragging() bool {
	if w == nil || w.SidebarResizerDragging == nil {
		return false
	}
	return w.SidebarResizerDragging.Get()
}

// SetSidebarResizerDragging 差量更新侧栏边缘分隔条拖拽态信号。
func (w *WindowLayoutSignals) SetSidebarResizerDragging(dragging bool) {
	if w == nil || w.SidebarResizerDragging == nil || w.SidebarResizerDragging.Peek() == dragging {
		return
	}
	w.SidebarResizerDragging.Set(dragging)
}

// BumpPanelGeom 递增右侧面板几何变更修订号。
func (w *WindowLayoutSignals) BumpPanelGeom() {
	if w != nil {
		bumpExistingRev(w.PanelGeomRev)
	}
}

// NextDraftEpoch 递增草稿世代计数并返回最新世代值。
func (w *WindowLayoutSignals) NextDraftEpoch() uint64 {
	if w == nil {
		return 0
	}
	w.draftEpoch++
	return w.draftEpoch
}

// NextNavEpoch 递增导航世代计数并返回最新世代值。
func (w *WindowLayoutSignals) NextNavEpoch() uint64 {
	if w == nil {
		return 0
	}
	w.navEpoch++
	return w.navEpoch
}

// CaptureStageNavSnapshot 采集当前主舞台路由、双分屏拓扑、导航历史、草稿世代与面板摘要的纯标量快照（非追踪读）。
func (a *App) CaptureStageNavSnapshot() StageNavSnapshot {
	if a == nil {
		return StageNavSnapshot{}
	}
	mainWin := a.MainWindow()
	splitEnabled := ui.Untrack(a.Prefs.IsSplitViewEnabled)
	splitActive := splitEnabled && a.SplitStage != nil && a.SplitStage.Active()
	var splitShare float32
	if a.SplitStage != nil {
		splitShare = a.SplitStage.Share()
	} else {
		splitShare = a.ChatSplit.Share
	}
	primarySID, secondarySID, activePaneID := a.CurrentID, "", ""
	if p := a.Composer.Panes.Primary; p != nil {
		if splitActive {
			primarySID = p.SessionID
		}
		activePaneID = p.ID
	}
	if splitActive {
		if sec := a.Composer.Panes.Secondary; sec != nil {
			secondarySID = sec.SessionID
		}
	}
	if act := a.Composer.Panes.Active(); act != nil {
		activePaneID = act.ID
	}
	scopeKey := ""
	if sc := a.PanelScope(); sc != nil {
		scopeKey = sc.Key
	}
	snap := StageNavSnapshot{
		InExtensions:      a.AgentRuntime.SidebarNav.IsExtensions(),
		RailPageID:        mainWin.ActivePluginRailPage,
		RailPanelScopeKey: scopeKey,
		CurrentID:         a.CurrentID,
		PrimarySID:        primarySID,
		SecondarySID:      secondarySID,
		ActivePaneID:      activePaneID,
		SplitEnabled:      splitEnabled,
		SplitActive:       splitActive,
		SplitShare:        splitShare,
		HistoryIdx:        a.historyIdx,
		HistoryLen:        len(a.history),
		HasDraft:          a.draft != nil,
	}
	if mainWin.Layout != nil {
		snap = mainWin.Layout.ApplyCachedMeta(snap)
	}
	return snap
}

// LayoutSignals 惰性返回主窗口布局域细粒度信号集合。
func (a *App) LayoutSignals() *WindowLayoutSignals {
	if a == nil {
		return nil
	}
	mainWin := a.MainWindow()
	if mainWin.Layout == nil {
		mainWin.Layout = NewWindowLayoutSignals(a.CaptureStageNavSnapshot(), a.SidebarOpen)
	}
	return mainWin.Layout
}

// WatchStageNav 响应式订阅主舞台纯标量导航快照。
func (a *App) WatchStageNav() StageNavSnapshot {
	if l := a.LayoutSignals(); l != nil {
		return l.StageNav.Get()
	}
	return StageNavSnapshot{}
}

// SyncStageNav 重新采集当前状态并差量推送 StageNav 快照信号。
func (a *App) SyncStageNav() bool {
	if a == nil {
		return false
	}
	return a.LayoutSignals().CommitStageNav(a.CaptureStageNavSnapshot())
}

// SetStageNavPanelSummaryQuiet 静默写入 StageNav 记忆的面板摘要而不触发信号，供三阶段提交在阶段 1 使用。
func (a *App) SetStageNavPanelSummaryQuiet(sessionID string, open, maximized bool) {
	if a == nil {
		return
	}
	a.LayoutSignals().SetPanelSummaryQuiet(sessionID, open, maximized)
}

// SyncStageNavPanelSummary 更新 StageNav 中的面板归属会话、开合态与最大化摘要。
func (a *App) SyncStageNavPanelSummary(sessionID string, open, maximized bool) bool {
	if a == nil {
		return false
	}
	return a.LayoutSignals().SyncPanelSummary(sessionID, open, maximized)
}

// WatchSidebarOpen 响应式订阅主窗口侧栏展开态。
func (a *App) WatchSidebarOpen() bool {
	if l := a.LayoutSignals(); l != nil {
		return l.SidebarOpen.Get()
	}
	return false
}

// SetSidebarOpen 在主线程更新主窗口侧栏展开态并差量同步原生信号。
func (a *App) SetSidebarOpen(open bool) {
	if a == nil {
		return
	}
	a.SidebarOpen = open
	if mainWin := a.MainWindow(); mainWin != nil && mainWin.Layout != nil {
		mainWin.Layout.SetSidebarOpen(open)
	}
}

// WatchSidebarWidthRev 响应式订阅侧栏宽度变更修订号。
func (a *App) WatchSidebarWidthRev() uint64 {
	if l := a.LayoutSignals(); l != nil {
		return l.SidebarWidthRev.Get()
	}
	return 0
}

// BumpSidebarWidth 递增侧栏宽度变更修订号。
func (a *App) BumpSidebarWidth() {
	if a == nil {
		return
	}
	if mainWin := a.MainWindow(); mainWin != nil && mainWin.Layout != nil {
		mainWin.Layout.BumpSidebarWidth()
	}
}

// WatchPanelGeomRev 响应式订阅右侧面板几何修订号。
func (a *App) WatchPanelGeomRev() uint64 {
	if l := a.LayoutSignals(); l != nil {
		return l.PanelGeomRev.Get()
	}
	return 0
}

// BumpPanelGeom 递增右侧面板几何修订号。
func (a *App) BumpPanelGeom() {
	if a == nil {
		return
	}
	if mainWin := a.MainWindow(); mainWin != nil && mainWin.Layout != nil {
		mainWin.Layout.BumpPanelGeom()
	}
}

// BumpNavEpoch 递增主舞台导航世代号并同步 StageNav。
func (a *App) BumpNavEpoch() {
	if a == nil {
		return
	}
	l := a.LayoutSignals()
	l.NextNavEpoch()
	l.CommitStageNav(a.CaptureStageNavSnapshot())
}

// ReplySpill 记录正在输出的回复有多少像素还画在自己的行外：行高平滑追赶时，后面的行按它下移，不会压住正文。
type ReplySpill struct {
	msgID int
	px    *ui.Signal[float32]
}

// SetReplySpill 更新某条回复露在行外的高度；别的回复仍占用时，清零请求不生效。
func (vp *TranscriptViewport) SetReplySpill(msgID int, px float32) {
	if vp == nil {
		return
	}
	r := &vp.ReplySpill
	if r.px == nil {
		r.px = ui.NewSignal(float32(0))
	}
	if px <= 0 && r.msgID != msgID {
		return
	}
	r.msgID = msgID
	r.px.Set(px)
}

// Watch 响应式返回占用的回复与露出高度。
func (r *ReplySpill) Watch() (msgID int, px float32) {
	if r.px == nil {
		r.px = ui.NewSignal(float32(0))
	}
	return r.msgID, r.px.Get()
}
