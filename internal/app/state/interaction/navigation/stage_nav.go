// stage_nav.go 定义主窗口舞台导航纯标量快照（StageNavSnapshot）与窗口布局域细粒度响应式信号集（WindowLayoutSignals）。
package navigation

import (
	"math"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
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
	// 因为 NaN != NaN 会破坏 StageNavSnapshot 按值去重比较导致无限重算，所以统一归一化为 0。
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
		kit.BumpExistingRev(w.SidebarWidthRev)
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
		kit.BumpExistingRev(w.PanelGeomRev)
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
