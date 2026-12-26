// layout_plugins_signals.go 定义主窗口舞台导航纯标量快照（StageNavSnapshot）与布局域细粒度响应式信号（零兄弟 state/* 导入）。
package workflow

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// StageNavSnapshot 是主舞台路由、双分屏拓扑、导航历史、空白草稿世代与右侧面板摘要的纯标量不可变快照。
// 所有字段均为可比标量，避免持有 *SessionView / 枚举兄弟包依赖，支持单次原子发布与零虚假重算。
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
	StageNav        *ui.Signal[StageNavSnapshot]
	SidebarOpen     *ui.Signal[bool]
	SidebarWidthRev *ui.Signal[uint64]
	PanelGeomRev    *ui.Signal[uint64]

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
		StageNav:        ui.NewSignal(snap),
		SidebarOpen:     ui.NewSignal(sidebarOpen),
		SidebarWidthRev: ui.NewSignal(uint64(0)),
		PanelGeomRev:    ui.NewSignal(uint64(0)),
		draftEpoch:      snap.DraftEpoch,
		navEpoch:        snap.NavEpoch,
		panelSessionID:  snap.PanelSessionID,
		panelOpen:       snap.PanelOpen,
		panelMax:        snap.PanelMax,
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
	if w != nil && w.SidebarWidthRev != nil {
		w.SidebarWidthRev.Set(w.SidebarWidthRev.Peek() + 1)
	}
}

// BumpPanelGeom 递增右侧面板几何变更修订号。
func (w *WindowLayoutSignals) BumpPanelGeom() {
	if w != nil && w.PanelGeomRev != nil {
		w.PanelGeomRev.Set(w.PanelGeomRev.Peek() + 1)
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

// PluginsReactiveSignals 封装插件域 8 个窄职责修订信号与 3 个声明式轻槽位修订信号（主线程独占、零锁、零兄弟 state/* 依赖）。
type PluginsReactiveSignals struct {
	CatalogRev      *ui.Signal[uint64]
	UIMountRev      *ui.Signal[uint64]
	RulesRev        *ui.Signal[uint64]
	StewardRev      *ui.Signal[uint64]
	MemoryHintRev   *ui.Signal[uint64]
	EngineModelsRev *ui.Signal[uint64]
	ExtHubRev       *ui.Signal[uint64]
	NotifsRev       *ui.Signal[uint64]

	SessionMarkRev *ui.Signal[uint64]
	StartPaneRev   *ui.Signal[uint64]
	LightSlotsRev  *ui.Signal[uint64]
}

// NewPluginsReactiveSignals 创建全部插件域细粒度响应式信号。
func NewPluginsReactiveSignals() *PluginsReactiveSignals {
	return &PluginsReactiveSignals{
		CatalogRev:      ui.NewSignal(uint64(0)),
		UIMountRev:      ui.NewSignal(uint64(0)),
		RulesRev:        ui.NewSignal(uint64(0)),
		StewardRev:      ui.NewSignal(uint64(0)),
		MemoryHintRev:   ui.NewSignal(uint64(0)),
		EngineModelsRev: ui.NewSignal(uint64(0)),
		ExtHubRev:       ui.NewSignal(uint64(0)),
		NotifsRev:       ui.NewSignal(uint64(0)),
		SessionMarkRev:  ui.NewSignal(uint64(0)),
		StartPaneRev:    ui.NewSignal(uint64(0)),
		LightSlotsRev:   ui.NewSignal(uint64(0)),
	}
}

func bumpU64(sig *ui.Signal[uint64]) {
	if sig != nil {
		sig.Set(sig.Peek() + 1)
	}
}

func watchU64(sig *ui.Signal[uint64]) uint64 {
	if sig == nil {
		return 0
	}
	return sig.Get()
}

func (p *PluginsReactiveSignals) WatchCatalog() uint64      { return watchU64(p.CatalogRev) }
func (p *PluginsReactiveSignals) BumpCatalog()              { bumpU64(p.CatalogRev) }
func (p *PluginsReactiveSignals) WatchUIMount() uint64      { return watchU64(p.UIMountRev) }
func (p *PluginsReactiveSignals) BumpUIMount()              { bumpU64(p.UIMountRev) }
func (p *PluginsReactiveSignals) WatchRules() uint64        { return watchU64(p.RulesRev) }
func (p *PluginsReactiveSignals) BumpRules()                { bumpU64(p.RulesRev) }
func (p *PluginsReactiveSignals) WatchSteward() uint64      { return watchU64(p.StewardRev) }
func (p *PluginsReactiveSignals) BumpSteward()              { bumpU64(p.StewardRev) }
func (p *PluginsReactiveSignals) WatchMemoryHint() uint64   { return watchU64(p.MemoryHintRev) }
func (p *PluginsReactiveSignals) BumpMemoryHint()           { bumpU64(p.MemoryHintRev) }
func (p *PluginsReactiveSignals) WatchEngineModels() uint64 { return watchU64(p.EngineModelsRev) }
func (p *PluginsReactiveSignals) BumpEngineModels()         { bumpU64(p.EngineModelsRev) }
func (p *PluginsReactiveSignals) WatchExtHub() uint64       { return watchU64(p.ExtHubRev) }
func (p *PluginsReactiveSignals) BumpExtHub()               { bumpU64(p.ExtHubRev) }
func (p *PluginsReactiveSignals) WatchNotifs() uint64       { return watchU64(p.NotifsRev) }
func (p *PluginsReactiveSignals) BumpNotifs()               { bumpU64(p.NotifsRev) }
func (p *PluginsReactiveSignals) WatchSessionMark() uint64  { return watchU64(p.SessionMarkRev) }
func (p *PluginsReactiveSignals) BumpSessionMark()          { bumpU64(p.SessionMarkRev) }
func (p *PluginsReactiveSignals) WatchStartPane() uint64    { return watchU64(p.StartPaneRev) }
func (p *PluginsReactiveSignals) BumpStartPane()            { bumpU64(p.StartPaneRev) }
func (p *PluginsReactiveSignals) WatchLightSlots() uint64   { return watchU64(p.LightSlotsRev) }
func (p *PluginsReactiveSignals) BumpLightSlots()           { bumpU64(p.LightSlotsRev) }
