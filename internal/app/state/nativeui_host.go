// nativeui_host.go 提供内建原生界面块（```ui）与 :followup 能力的宿主开关、诊断单一 Owner 写入、
// 顶层会话判定以及受控原生动作点击瞬间的二次鉴权、世代核验与幂等防重入守卫。
package state

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/egoist/mygo/ui"

	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// NativeActionSendMessage 是 ```ui 原生界面块提交消息按钮使用的内建受控只读动作名。
const NativeActionSendMessage = "nativeui.send"

// NativeActionExecRequest 描述用户点击原生动作时提交给宿主二次鉴权的完整上下文。
type NativeActionExecRequest struct {
	Proposal         workflow.NativeActionProposal
	CurrentSessionID string // 实际发生点击的会话 ID（留空则回退 ActiveSessionID）
	CurrentEpoch     uint64 // 可选显式当前世代（存在持久化 Store 时以 Store 权威 Epoch 为准）
	PermissionMode   string // 当前会话有效权限档位（"ask"|"auto"|"bypass"）
	ReadOnly         bool   // 当前会话有效只读态
	UserGesture      bool   // 必须为真实用户手势点击，模型提案绝不可自动执行
}

// NativeActionExecResult 描述受控原生动作点击瞬间二次鉴权与幂等执行结果。
type NativeActionExecResult struct {
	Decision  workflow.NativeActionCheckDecision
	Executed  bool
	Duplicate bool
}

// RegisterBuiltinNativeActions 向受控原生动作白名单注册宿主内建动作策略。
func RegisterBuiltinNativeActions(reg *workflow.NativeActionRegistry) {
	if reg == nil {
		return
	}
	if _, ok := reg.Lookup(NativeActionSendMessage); !ok {
		reg.Register(workflow.NativeActionPolicy{
			Action:           NativeActionSendMessage,
			ReadOnly:         true,
			RequiresApproval: false,
			MinPermission:    "ask",
		})
	}
}

// BuildNativeUISendProposalID 为原生界面块提交点击构造确定性幂等提案 ID（同一块不同按钮/载荷互不冲突）。
func BuildNativeUISendProposalID(sessionID, blockKey, displayText, modelText string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(sessionID) + "\x00" + strings.TrimSpace(blockKey) + "\x00" + displayText + "\x00" + modelText))
	return NativeActionSendMessage + ":" + hex.EncodeToString(sum[:8])
}

// SessionContextEpoch 读取指定会话当前权威上下文 Epoch（存在持久化 Store 时优先读无锁 RO 句柄）。
func (a *App) SessionContextEpoch(sessionID string) uint64 {
	sid := strings.TrimSpace(sessionID)
	if a == nil || sid == "" {
		return 0
	}
	if a.RT != nil && a.RT.Data != nil && a.RT.Data.Store != nil {
		if rec, err := a.RT.Data.Store.Context(context.Background(), sid); err == nil {
			return rec.State.Epoch
		}
	}
	return 0
}

// NativeActionRegistry 返回微内核受控原生动作白名单注册表，并确保内建原生动作策略已注册。
func (a *App) NativeActionRegistry() *workflow.NativeActionRegistry {
	if a == nil || a.RT == nil || a.RT.Agent == nil {
		return nil
	}
	reg := a.RT.Agent.NativeActions()
	RegisterBuiltinNativeActions(reg)
	return reg
}

// SessionEffectiveReadOnly 判断指定会话当前在 UI 侧是否处于只读约束态（计划模式、隔离上下文、受限模式或最近请求只读清单）。
func (a *App) SessionEffectiveReadOnly(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if a == nil || sid == "" {
		return false
	}
	if a.AgentRuntime.Workflow.PlanModeBySess[sid] {
		return true
	}
	if sum, ok := a.FindSession(sid); ok && (sum.IsolatedContext || sum.Restricted) {
		return true
	}
	if manifest, ok := a.ContextManifestForSession(sid); ok && manifest.EffectiveReadOnly {
		return true
	}
	return false
}

// AuthorizeNativeUISend 对 ```ui 原生界面块点击提交动作执行点击期二次鉴权、世代核验与幂等保护后触发发送回调。
func (a *App) AuthorizeNativeUISend(
	sessionID, blockKey, displayText, modelText, permissionMode string,
	proposalEpoch uint64,
	run func() bool,
) bool {
	sid := strings.TrimSpace(sessionID)
	if sid == "" && a != nil {
		sid = strings.TrimSpace(a.ActiveSessionID())
	}
	res := a.AuthorizeAndRunNativeAction(a.NativeActionRegistry(), NativeActionExecRequest{
		Proposal: workflow.NativeActionProposal{
			ProposalID: BuildNativeUISendProposalID(sid, blockKey, displayText, modelText),
			Action:     NativeActionSendMessage,
			SessionID:  sid,
			Epoch:      proposalEpoch,
		},
		CurrentSessionID: sid,
		PermissionMode:   permissionMode,
		UserGesture:      true,
	}, run)
	return res.Executed
}

// AuthorizeAndRunNativeAction 在用户点击原生动作瞬间执行全链路二次鉴权、世代核验、审批拦截与幂等执行：
// 绝不绕过手势要求、白名单、世代一致或审批门控；审批未通过时不自动执行，执行失败时自动释放幂等占坑。
func (a *App) AuthorizeAndRunNativeAction(
	reg *workflow.NativeActionRegistry,
	req NativeActionExecRequest,
	run func() bool,
) NativeActionExecResult {
	reject := func(reason string) NativeActionExecResult {
		dec := workflow.NativeActionCheckDecision{Reason: reason}
		if a != nil {
			a.PushToast(ui.Toast{Title: locales.NativeActionBlocked(reason), Type: "warning"})
		}
		return NativeActionExecResult{Decision: dec}
	}
	if reg == nil {
		return reject("native action registry is unavailable")
	}
	if a != nil && !a.NativeUIEnabled() {
		return reject("native UI is disabled")
	}
	curSID := strings.TrimSpace(req.CurrentSessionID)
	if curSID == "" && a != nil {
		curSID = strings.TrimSpace(a.ActiveSessionID())
	}
	if a != nil && !a.IsTopLevelSession(curSID) {
		return reject("native actions are restricted to top-level sessions")
	}
	if a != nil && a.isSessionStewarded(curSID) {
		return reject("native actions are blocked while steward is active")
	}
	curEpoch := req.CurrentEpoch
	if a != nil && a.RT != nil && a.RT.Data != nil && a.RT.Data.Store != nil && curSID != "" {
		curEpoch = a.SessionContextEpoch(curSID)
	}
	effectiveRO := req.ReadOnly
	if a != nil && a.SessionEffectiveReadOnly(curSID) {
		effectiveRO = true
	}
	dec := reg.EvaluateClick(workflow.NativeActionCheckInput{
		Proposal:          req.Proposal,
		CurrentSessionID:  curSID,
		CurrentEpoch:      curEpoch,
		EffectiveReadOnly: effectiveRO,
		PermissionMode:    req.PermissionMode,
		UserGesture:       req.UserGesture,
	})
	if !dec.Allowed {
		if a != nil {
			a.PushToast(ui.Toast{Title: locales.NativeActionBlocked(dec.Reason), Type: "warning"})
		}
		return NativeActionExecResult{Decision: dec}
	}
	if dec.NeedsApproval {
		if a != nil {
			a.PushToast(ui.Toast{Title: locales.NativeActionNeedsApproval(), Type: "warning"})
		}
		return NativeActionExecResult{Decision: dec}
	}
	if !reg.ClaimIdempotent(req.Proposal.ProposalID) {
		if a != nil {
			a.PushToast(ui.Toast{Title: locales.NativeActionDuplicate(), Type: "warning"})
		}
		return NativeActionExecResult{Decision: dec, Duplicate: true}
	}
	if run == nil || !run() {
		reg.ReleaseIdempotent(req.Proposal.ProposalID)
		return NativeActionExecResult{Decision: dec}
	}
	return NativeActionExecResult{Decision: dec, Executed: true}
}

func (a *App) isSessionStewarded(sessionID string) bool {
	if a == nil {
		return false
	}
	if a.AgentRuntime.Steward.Active {
		return true
	}
	if sessionID != "" {
		if sum, ok := a.FindSession(sessionID); ok && strings.TrimSpace(sum.Steward) != "" {
			return true
		}
	}
	return false
}

// NativeUIEnabled 返回后台运行时配置快照中的原生界面块开关状态（零值默认启用）。
func (c RuntimeConfig) NativeUIEnabled() bool {
	return !c.nativeUIDisabled
}

// NativeUIEnabled 判断主线程偏好中的原生界面块与 :followup 能力当前是否启用（nil 接收者默认启用）。
func (a *App) NativeUIEnabled() bool {
	if a == nil {
		return true
	}
	return a.Prefs.IsNativeUIEnabled()
}

// RecordNativeUIDiagnostic 在原生界面块启用期间向唯一诊断存储 Owner 记录单条坏块诊断。
func (a *App) RecordNativeUIDiagnostic(sessionID, blockKey, message string) {
	if a == nil || !a.NativeUIEnabled() || a.RT == nil || a.RT.Data == nil || a.RT.Data.NativeUIDiags == nil {
		return
	}
	a.RT.Data.NativeUIDiags.Record(sessionID, blockKey, message)
}

// ClearNativeUIDiagnostics 清空指定会话的原生界面块待注入诊断与去重记录。
func (a *App) ClearNativeUIDiagnostics(sessionID string) {
	if a == nil || a.RT == nil || a.RT.Data == nil || a.RT.Data.NativeUIDiags == nil {
		return
	}
	a.RT.Data.NativeUIDiags.Clear(sessionID)
}

// ClearAllNativeUIDiagnostics 清空全部会话的原生界面块诊断状态（关闭偏好开关时调用）。
func (a *App) ClearAllNativeUIDiagnostics() {
	if a == nil || a.RT == nil || a.RT.Data == nil || a.RT.Data.NativeUIDiags == nil {
		return
	}
	a.RT.Data.NativeUIDiags.ClearAll()
}

// IsTopLevelSession 判断指定会话是否为顶层主会话（供后台与主线程过滤 ui_help 等顶层专属能力）。
// 存在持久化 Store 时优先读并发安全的 Store；无 Store 且在同步测试上下文时回退读内存 Sessions。
func (a *App) IsTopLevelSession(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || a == nil {
		return true
	}
	var (
		sum session.Summary
		ok  bool
	)
	if a.RT != nil && a.RT.Data != nil && a.RT.Data.Store != nil {
		if got, err := a.RT.Data.Store.Get(context.Background(), sid); err == nil {
			sum, ok = got, true
		}
	} else if a.RT == nil || !a.RT.HasDispatch() {
		sum, ok = a.FindSession(sid)
	}
	if !ok {
		return true
	}
	if sum.IsChild() {
		return false
	}
	return sum.SessionKind() == session.SessionKindTop
}

// ContextManifestSegment 描述实际发往模型的单个上下文语义段及其估算 Token 占用。
type ContextManifestSegment struct {
	ID         string
	Layer      string
	Category   string
	Origin     string
	TrustLevel string
	Tokens     int
	Chars      int
	Trimmed    bool
}

// ContextManifestInfo 是「实际请求上下文清单」在主线程 UI 层的只读投影，隔离 overlays 与 core/agent 依赖。
type ContextManifestInfo struct {
	SessionID             string
	TurnID                string
	StepIndex             int
	Epoch                 uint64
	PersonaPresetID       string
	PersonaCustom         bool
	RoleID                string
	RoleOrigin            string
	RolePluginID          string
	PersonaPolicy         string
	MemoryAccess          string
	ControlKind           string
	EffectiveReadOnly     bool
	ReadOnlyReasons       []string
	IsolatedContext       bool
	Segments              []ContextManifestSegment
	DirectToolCount       int
	DeferredToolCount     int
	TrimmedSegmentIDs     []string
	LastRebuildCause      session.CacheAttributionCause
	LastDivergedSegmentID string
	LastDivergedCategory  session.SegmentCategory
	LastCacheMetricsAvail bool
	UpdatedAt             int64
}

// ContextManifestFromAgent 将核心层只读上下文清单快照转换为 UI 投影结构。
func ContextManifestFromAgent(snap agent.ContextManifestSnapshot) ContextManifestInfo {
	segs := make([]ContextManifestSegment, len(snap.Segments))
	for i, seg := range snap.Segments {
		segs[i] = ContextManifestSegment{
			ID:         seg.ID,
			Layer:      seg.Layer,
			Category:   seg.Category,
			Origin:     seg.Origin,
			TrustLevel: seg.TrustLevel,
			Tokens:     seg.Tokens,
			Chars:      seg.Chars,
			Trimmed:    seg.Trimmed,
		}
	}
	return ContextManifestInfo{
		SessionID:             snap.SessionID,
		TurnID:                snap.TurnID,
		StepIndex:             snap.StepIndex,
		Epoch:                 snap.Epoch,
		PersonaPresetID:       snap.PersonaPresetID,
		PersonaCustom:         snap.PersonaCustom,
		RoleID:                snap.RoleID,
		RoleOrigin:            snap.RoleOrigin,
		RolePluginID:          snap.RolePluginID,
		PersonaPolicy:         snap.PersonaPolicy,
		MemoryAccess:          snap.MemoryAccess,
		ControlKind:           string(snap.ControlKind),
		EffectiveReadOnly:     snap.EffectiveReadOnly,
		ReadOnlyReasons:       append([]string(nil), snap.ReadOnlyReasons...),
		IsolatedContext:       snap.IsolatedContext,
		Segments:              segs,
		DirectToolCount:       snap.DirectToolCount,
		DeferredToolCount:     snap.DeferredToolCount,
		TrimmedSegmentIDs:     append([]string(nil), snap.TrimmedSegmentIDs...),
		LastRebuildCause:      snap.LastRebuildCause,
		LastDivergedSegmentID: snap.LastDivergedSegmentID,
		LastDivergedCategory:  snap.LastDivergedCategory,
		LastCacheMetricsAvail: snap.LastCacheMetricsAvail,
		UpdatedAt:             snap.UpdatedAt,
	}
}

// ContextManifestForSession 查询指定会话最近一次实际编译请求的只读上下文清单快照。
func (a *App) ContextManifestForSession(sessionID string) (ContextManifestInfo, bool) {
	sid := strings.TrimSpace(sessionID)
	if a == nil || sid == "" || a.RT == nil || a.RT.Agent == nil {
		return ContextManifestInfo{}, false
	}
	snap, ok := a.RT.Agent.ContextManifest(sid)
	if !ok {
		return ContextManifestInfo{}, false
	}
	return ContextManifestFromAgent(snap), true
}

// PruneFromSeq 清理内存缓存中所有以 seq: 开头且序号大于等于 fromSeq 的原生界面块状态，
// 防止撤回或重新生成复用同一序号时串用旧状态。
func (n *SessionNativeUIStates) PruneFromSeq(fromSeq int) {
	if n == nil {
		return
	}
	for k := range n.Raw {
		if seq, ok := session.ParseNativeUIStateSeq(k); ok && seq >= fromSeq {
			delete(n.Raw, k)
		}
	}
	for k := range n.Live {
		if seq, ok := session.ParseNativeUIStateSeq(k); ok && seq >= fromSeq {
			delete(n.Live, k)
		}
	}
}

// StageNavSnapshot 与 WindowLayoutSignals 透传 state/workflow 布局域原生信号类型。
type (
	StageNavSnapshot    = statewf.StageNavSnapshot
	WindowLayoutSignals = statewf.WindowLayoutSignals
)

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
		mainWin.Layout = statewf.NewWindowLayoutSignals(a.CaptureStageNavSnapshot(), a.SidebarOpen)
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

// CommitStageNavSnap 将显式构造的 StageNavSnapshot 原子写入 StageNav 信号。
func (a *App) CommitStageNavSnap(next StageNavSnapshot) bool {
	if a == nil {
		return false
	}
	return a.LayoutSignals().CommitStageNav(next)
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

// BumpDraftEpoch 递增草稿会话世代号并同步 StageNav。
func (a *App) BumpDraftEpoch() {
	if a == nil {
		return
	}
	l := a.LayoutSignals()
	l.NextDraftEpoch()
	l.CommitStageNav(a.CaptureStageNavSnapshot())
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

// WatchContextOpen 响应式订阅本窗格上下文用量弹层开关状态。
func (ps *PaneScope) WatchContextOpen() bool {
	if ps == nil {
		return false
	}
	return watchLazySignal(&ps.contextOpenSig, ps.ContextOpen)
}

// SetContextOpen 在主线程更新本窗格上下文用量弹层开关并联动所属窗口聚合遮挡信号。
func (ps *PaneScope) SetContextOpen(open bool) {
	if ps == nil {
		return
	}
	setLazySignal(&ps.ContextOpen, &ps.contextOpenSig, open)
	if ps.win != nil {
		ps.win.SyncAnyPanePopoverSignal()
	}
}

// WatchPermOpen 响应式订阅本窗格权限菜单开关状态。
func (ps *PaneScope) WatchPermOpen() bool {
	if ps == nil {
		return false
	}
	return watchLazySignal(&ps.permOpenSig, ps.PermOpen)
}

// SetPermOpen 在主线程更新本窗格权限菜单开关并联动所属窗口聚合遮挡信号。
func (ps *PaneScope) SetPermOpen(open bool) {
	if ps == nil {
		return
	}
	setLazySignal(&ps.PermOpen, &ps.permOpenSig, open)
	if ps.win != nil {
		ps.win.SyncAnyPanePopoverSignal()
	}
}

func (ps *PaneScope) hasTransientComposerPopover() bool {
	return ps != nil && ps.Pane != nil && ps.Pane.Composer != nil &&
		(ps.Pane.Composer.Ac.Open || ps.Pane.Composer.QuotePreviewID != "")
}

// WatchTransientComposerPopoverOpen 响应式订阅本窗格自动补全与引文预览瞬态浮层的开关态。
func (ps *PaneScope) WatchTransientComposerPopoverOpen() bool {
	if ps == nil {
		return false
	}
	return watchLazySignal(&ps.transientPopoverSig, ps.hasTransientComposerPopover())
}

// SyncTransientComposerPopovers 同步本窗格自动补全/引文预览开关信号并联动所属窗口聚合遮挡信号。
func (ps *PaneScope) SyncTransientComposerPopovers() {
	if ps == nil {
		return
	}
	open := ps.hasTransientComposerPopover()
	if ps.transientPopoverSig != nil && ps.transientPopoverSig.Peek() != open {
		ps.transientPopoverSig.Set(open)
	}
	if ps.win != nil {
		ps.win.SyncAnyPanePopoverSignal()
	}
}
