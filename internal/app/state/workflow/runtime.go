// Package workflow 承载 Phase 4（文件交付卡、审核面板、连文件撤回、待办清单、ask_user 问答与计划模式）的全部 UI 共享状态模型。
package workflow

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/filechanges"
)

// SessionPermEntry 记录单会话（或未建库草稿）在主线程投影中的显式权限覆盖、单调修改代际与水合/落盘状态（零锁）。
type SessionPermEntry struct {
	Choice        approval.PermissionMode // "" 表示跟随继承基线（全局默认或父会话）
	PendingChoice approval.PermissionMode // 异步升权写盘期间暂存的目标档位，落盘确认前不提前放大 Choice
	HasPending    bool                    // 标识是否存在尚未落盘确认的异步升权目标
	Rev           uint64
	Hydrated      bool // Choice 是否可信；为 false 时表示还没读到，求值要改看会话摘要，不能当成没设过
	Saving        bool
}

// ChoicePickState 记录选择卡点击后的瞬时已选过渡态，对齐 Electron ChoiceCard 的 picking + SETTLE_MS(1000ms) 逻辑。
type ChoicePickState struct {
	CardID    string
	OptionID  string
	Label     string
	Send      string
	StartedAt int64 // 点击时的 UI 时钟（UnixMilli）
	SeenRun   bool  // 是否观察到会话进入运行态（对应 Electron ran.current）
	SettleAt  int64 // 停跑且无队列时起算 1000ms 结算窗的起点（UnixMilli）
}

// Runtime 挂载在 AgentRuntimeState 上，供各垂直业务原子包经主线程显式 Host 回调协同读写。
type Runtime struct {
	FileChanges         *filechanges.Manager
	Delivery            *DeliveryCache
	Plans               *UnifiedPlanManager // 统一计划全生命周期运行态（Draft/Reviewing/Running/Paused/Done + 双向选中）
	RevertModal         *RevertWithFilesState
	UndoConfirm         *DeliveryUndoConfirm
	TodoOpen            map[string]bool                        // sessionID -> 待办浮卡展开态（默认 true）
	TodoCache           map[string]TodoCacheEntry              // sessionID -> 消息签名与待办清单缓存
	PlanDraftMode       bool                                   // 未建会话草稿的计划模式开关
	PlanModeBySess      map[string]bool                        // sessionID -> 计划模式开关内存缓存
	PlanModeRev         map[string]uint64                      // sessionID -> 计划模式主线程修改代数（防异步加载旧快照覆写）
	PlanReviews         map[string]*PlanReviewState            // requestID -> 等批计划评论与修订草稿
	ChoiceDismissed     map[string]string                      // sessionID -> 已关闭隐藏的选择卡集合（逗号分隔稳定键）
	ChoicePicking       map[string]ChoicePickState             // cardKey -> 点击后的即时已选过渡态与 1000ms 结算计时
	ChoiceError         map[string]string                      // cardKey -> 发送失败恢复提示
	PendingOutcomeReply map[string]*session.RecordOutcomeReply // sessionID -> 选择卡点击后待绑定到下一条用户回合的结构化回传凭据
	WorkspaceDirty      *workspace.WorkspaceDirtyTracker       // 规范化 CWD 维度的撤回/切分支脏路径追踪器（主线程无锁）

	transcriptPlanAlive map[string]*ui.Signal[bool] // view.UiKey() -> 对话流嵌入计划卡是否处于挂载/完成停留/退场中
	planPanelDraftCount map[string]int              // sessionID -> 右侧计划面板当前可见 Draft 操作栏引用计数
	planPanelDraftSig   map[string]*ui.Signal[bool] // sessionID -> 右侧计划面板是否正在展示同会话 Draft 操作栏

	permBySess     map[string]SessionPermEntry // sessionID -> 单对话权限投影（主线程独占，零锁）
	permDraft      SessionPermEntry            // 未建库草稿的单对话权限投影（DiscardDraft 清零，转正迁入正式 sid）
	permRev        *ui.Signal[uint64]          // 单对话/草稿权限投影变更修订号
	planModeSig    *ui.Signal[uint64]          // 计划模式开关与审批卡弹窗修订号
	revertModalRev *ui.Signal[uint64]          // 连文件撤回确认弹窗修订号
	undoConfirmRev *ui.Signal[uint64]          // 交付卡撤销确认弹窗修订号
}

// EnsureInit 幂等初始化内部全部 map 与缓存。
func (r *Runtime) EnsureInit() {
	if r.Delivery == nil {
		r.Delivery = NewDeliveryCache()
	}
	if r.Plans == nil {
		r.Plans = NewUnifiedPlanManager()
	}
	if r.TodoOpen == nil {
		r.TodoOpen = map[string]bool{}
	}
	if r.TodoCache == nil {
		r.TodoCache = map[string]TodoCacheEntry{}
	}
	if r.PlanModeBySess == nil {
		r.PlanModeBySess = map[string]bool{}
	}
	if r.PlanModeRev == nil {
		r.PlanModeRev = map[string]uint64{}
	}
	if r.PlanReviews == nil {
		r.PlanReviews = map[string]*PlanReviewState{}
	}
	if r.ChoiceDismissed == nil {
		r.ChoiceDismissed = map[string]string{}
	}
	if r.ChoicePicking == nil {
		r.ChoicePicking = map[string]ChoicePickState{}
	}
	if r.ChoiceError == nil {
		r.ChoiceError = map[string]string{}
	}
	if r.PendingOutcomeReply == nil {
		r.PendingOutcomeReply = map[string]*session.RecordOutcomeReply{}
	}
	if r.WorkspaceDirty == nil {
		r.WorkspaceDirty = workspace.NewWorkspaceDirtyTracker()
	}
	if r.transcriptPlanAlive == nil {
		r.transcriptPlanAlive = map[string]*ui.Signal[bool]{}
	}
	if r.planPanelDraftCount == nil {
		r.planPanelDraftCount = map[string]int{}
	}
	if r.planPanelDraftSig == nil {
		r.planPanelDraftSig = map[string]*ui.Signal[bool]{}
	}
	if r.permBySess == nil {
		r.permBySess = map[string]SessionPermEntry{}
	}
}

func normalizePermChoice(m approval.PermissionMode) approval.PermissionMode {
	if strings.TrimSpace(string(m)) == "" {
		return ""
	}
	return approval.NormalizeMode(m)
}

// SessionPerm 读取指定正式会话在主线程投影中的单对话权限记录（空 ID 返回零值与 false）。
func (r *Runtime) SessionPerm(sessionID string) (SessionPermEntry, bool) {
	sid := strings.TrimSpace(sessionID)
	if r == nil || sid == "" || r.permBySess == nil {
		return SessionPermEntry{}, false
	}
	entry, ok := r.permBySess[sid]
	return entry, ok
}

// DraftPerm 读取未建库草稿的权限投影快照。
func (r *Runtime) DraftPerm() SessionPermEntry {
	if r == nil {
		return SessionPermEntry{}
	}
	return r.permDraft
}

func ensureWfRev(slot **ui.Signal[uint64]) *ui.Signal[uint64] {
	if *slot == nil {
		*slot = ui.NewSignal(uint64(0))
	}
	return *slot
}

func watchWfRev(slot **ui.Signal[uint64]) uint64 {
	return ensureWfRev(slot).Get()
}

func bumpWfRev(slot **ui.Signal[uint64]) {
	sig := ensureWfRev(slot)
	sig.Set(sig.Peek() + 1)
}

func (r *Runtime) bumpPermRev() {
	if r != nil {
		bumpWfRev(&r.permRev)
	}
}

// WatchPermRev 响应式订阅单对话与草稿权限投影变更修订号。
func (r *Runtime) WatchPermRev() uint64 {
	if r == nil {
		return 0
	}
	return watchWfRev(&r.permRev)
}

// WatchPlanModeRev 响应式订阅计划模式状态与审批卡弹层变更修订号。
func (r *Runtime) WatchPlanModeRev() uint64 {
	if r == nil {
		return 0
	}
	return watchWfRev(&r.planModeSig)
}

// BumpPlanModeRev 递增计划模式状态与审批卡弹层修订号。
func (r *Runtime) BumpPlanModeRev() {
	if r != nil {
		bumpWfRev(&r.planModeSig)
	}
}

// WatchRevertModalRev 响应式订阅连文件撤回确认弹窗的显隐与状态变化修订号。
func (r *Runtime) WatchRevertModalRev() uint64 {
	if r == nil {
		return 0
	}
	return watchWfRev(&r.revertModalRev)
}

// BumpRevertModal 在连文件撤回确认弹窗打开、进度刷新或关闭时递增修订号。
func (r *Runtime) BumpRevertModal() {
	if r != nil {
		bumpWfRev(&r.revertModalRev)
	}
}

// WatchUndoConfirmRev 响应式订阅交付卡文件撤销二次确认弹窗的显隐与状态变化修订号。
func (r *Runtime) WatchUndoConfirmRev() uint64 {
	if r == nil {
		return 0
	}
	return watchWfRev(&r.undoConfirmRev)
}

// BumpUndoConfirm 在交付卡文件撤销二次确认弹窗打开或关闭时递增修订号。
func (r *Runtime) BumpUndoConfirm() {
	if r != nil {
		bumpWfRev(&r.undoConfirmRev)
	}
}

// SetDraftPerm 在主线程更新未建库草稿的单对话权限覆盖并推进代际（空串表示恢复跟随默认）。
func (r *Runtime) SetDraftPerm(choice approval.PermissionMode) SessionPermEntry {
	if r == nil {
		return SessionPermEntry{}
	}
	r.permDraft.Rev++
	r.permDraft.Choice = normalizePermChoice(choice)
	r.permDraft.Hydrated = true
	r.permDraft.Saving = false
	r.bumpPermRev()
	return r.permDraft
}

// DiscardDraftPerm 清空未建库草稿的权限投影状态。
func (r *Runtime) DiscardDraftPerm() {
	if r == nil {
		return
	}
	had := r.permDraft != (SessionPermEntry{})
	r.permDraft = SessionPermEntry{}
	if had {
		r.bumpPermRev()
	}
}

// PromoteDraftPerm 将未建库草稿的权限投影迁入新建的正式会话并清零草稿态；
// 返回迁入后的记录及是否存在非空显式覆盖（hasExplicitChoice），便于建库后决定是否落盘 ContextRecord.PermissionMode。
func (r *Runtime) PromoteDraftPerm(sessionID string) (SessionPermEntry, bool) {
	sid := strings.TrimSpace(sessionID)
	if r == nil || sid == "" {
		return SessionPermEntry{}, false
	}
	r.EnsureInit()
	draft := r.permDraft
	r.permDraft = SessionPermEntry{}
	entry := SessionPermEntry{
		Choice:   normalizePermChoice(draft.Choice),
		Rev:      max(uint64(1), draft.Rev),
		Hydrated: true,
		Saving:   false,
	}
	r.permBySess[sid] = entry
	r.bumpPermRev()
	return entry, entry.Choice != ""
}

// HydrateSessionPerm 用异步读取到的 ContextRecord.PermissionMode 水合主线程投影；
// 若加载期间主线程已通过 BeginSessionPermChange 推进过 Rev（cur.Rev != expectedRev），则拒绝覆写并返回 false。
func (r *Runtime) HydrateSessionPerm(sessionID string, choice approval.PermissionMode, expectedRev uint64) (SessionPermEntry, bool) {
	sid := strings.TrimSpace(sessionID)
	if r == nil || sid == "" {
		return SessionPermEntry{}, false
	}
	r.EnsureInit()
	cur := r.permBySess[sid]
	if cur.Rev != expectedRev {
		return cur, false
	}
	next := SessionPermEntry{
		Choice:   normalizePermChoice(choice),
		Rev:      cur.Rev,
		Hydrated: true,
		Saving:   cur.Saving,
	}
	r.permBySess[sid] = next
	r.bumpPermRev()
	return next, true
}

// BeginSessionPermChange 在主线程立即更新单对话生效权限选择，单调递增 Rev 并按调用方指定标记 Saving 态（用于降权立即收紧或无库测试同步切换）。
func (r *Runtime) BeginSessionPermChange(sessionID string, choice approval.PermissionMode, saving bool) SessionPermEntry {
	sid := strings.TrimSpace(sessionID)
	if r == nil || sid == "" {
		return SessionPermEntry{}
	}
	r.EnsureInit()
	cur := r.permBySess[sid]
	next := SessionPermEntry{
		Choice:   normalizePermChoice(choice),
		Rev:      cur.Rev + 1,
		Hydrated: true,
		Saving:   saving,
	}
	r.permBySess[sid] = next
	r.bumpPermRev()
	return next
}

// BeginSessionPermUpgrade 在主线程登记一次异步升权写盘请求：递增 Rev 并置 Saving=true，
// 但保持已生效 Choice 为落盘前旧值，待 CompleteSessionPermSave 确认 SQLite 落盘成功后再晋升 PendingChoice。
// 还没读到旧值时 Hydrated 保持 false，避免写盘期间把空的 Choice 当成“没设过”而提前放宽。
func (r *Runtime) BeginSessionPermUpgrade(sessionID string, targetChoice approval.PermissionMode) SessionPermEntry {
	sid := strings.TrimSpace(sessionID)
	if r == nil || sid == "" {
		return SessionPermEntry{}
	}
	r.EnsureInit()
	cur := r.permBySess[sid]
	next := SessionPermEntry{
		Choice:        cur.Choice,
		PendingChoice: normalizePermChoice(targetChoice),
		HasPending:    true,
		Rev:           cur.Rev + 1,
		Hydrated:      cur.Hydrated,
		Saving:        true,
	}
	r.permBySess[sid] = next
	r.bumpPermRev()
	return next
}

// CompleteSessionPermSave 在异步持久化成功后核对代际、晋升挂起升权目标并清除 Saving 标记；过期回流不改写最新状态并返回 false。
func (r *Runtime) CompleteSessionPermSave(sessionID string, rev uint64) (SessionPermEntry, bool) {
	sid := strings.TrimSpace(sessionID)
	if r == nil || sid == "" || r.permBySess == nil {
		return SessionPermEntry{}, false
	}
	cur, ok := r.permBySess[sid]
	if !ok || cur.Rev != rev {
		return cur, false
	}
	if cur.HasPending {
		cur.Choice = cur.PendingChoice
		cur.PendingChoice = ""
		cur.HasPending = false
		cur.Hydrated = true
	}
	cur.Saving = false
	r.permBySess[sid] = cur
	r.bumpPermRev()
	return cur, true
}

// RollbackSessionPermSave 在异步写库失败时核对代际并回滚至 fallback 选择同时清除挂起升权与 Saving 标记；若已被更新代际覆盖则返回 false。
func (r *Runtime) RollbackSessionPermSave(sessionID string, rev uint64, fallback approval.PermissionMode) (SessionPermEntry, bool) {
	sid := strings.TrimSpace(sessionID)
	if r == nil || sid == "" || r.permBySess == nil {
		return SessionPermEntry{}, false
	}
	cur, ok := r.permBySess[sid]
	if !ok || cur.Rev != rev {
		return cur, false
	}
	cur.Choice = normalizePermChoice(fallback)
	cur.PendingChoice = ""
	cur.HasPending = false
	cur.Saving = false
	r.permBySess[sid] = cur
	r.bumpPermRev()
	return cur, true
}

// ClearSessionPerm 删除指定会话的单对话权限内存投影。
func (r *Runtime) ClearSessionPerm(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if r == nil || sid == "" || r.permBySess == nil {
		return
	}
	if _, ok := r.permBySess[sid]; ok {
		delete(r.permBySess, sid)
		r.bumpPermRev()
	}
}

// IsTranscriptPlanAlive 响应式报告指定会话嵌入对话流的计划卡是否仍处于挂载、完成停留或退场动画中。
func (r *Runtime) IsTranscriptPlanAlive(key string) bool {
	key = strings.TrimSpace(key)
	if r == nil || key == "" {
		return false
	}
	if r.transcriptPlanAlive == nil {
		r.transcriptPlanAlive = map[string]*ui.Signal[bool]{}
	}
	sig, ok := r.transcriptPlanAlive[key]
	if !ok {
		sig = ui.NewSignal(false)
		r.transcriptPlanAlive[key] = sig
	}
	return sig.Get()
}

// SetTranscriptPlanAlive 更新指定会话嵌入对话流计划卡的存活态，供对话流列表延迟卸载直至完成退场结束。
func (r *Runtime) SetTranscriptPlanAlive(key string, alive bool) {
	key = strings.TrimSpace(key)
	if r == nil || key == "" {
		return
	}
	if r.transcriptPlanAlive == nil {
		r.transcriptPlanAlive = map[string]*ui.Signal[bool]{}
	}
	sig, ok := r.transcriptPlanAlive[key]
	if !ok {
		if !alive {
			return
		}
		r.transcriptPlanAlive[key] = ui.NewSignal(true)
		return
	}
	if sig.Peek() != alive {
		sig.Set(alive)
	}
}

// IsPlanPanelDraftOpen 响应式报告右侧计划面板是否正在展示指定会话的 Draft 操作栏（用于收起左侧重复按钮）。
func (r *Runtime) IsPlanPanelDraftOpen(sid string) bool {
	sid = strings.TrimSpace(sid)
	if r == nil || sid == "" {
		return false
	}
	if r.planPanelDraftSig == nil {
		r.planPanelDraftSig = map[string]*ui.Signal[bool]{}
	}
	sig, ok := r.planPanelDraftSig[sid]
	if !ok {
		sig = ui.NewSignal(r.planPanelDraftCount[sid] > 0)
		r.planPanelDraftSig[sid] = sig
	}
	return sig.Get()
}

// AddPlanPanelDraftOpen 增减指定会话右侧计划面板 Draft 操作栏的挂载引用计数，防止步骤切换或并发卸载误清状态。
func (r *Runtime) AddPlanPanelDraftOpen(sid string, delta int) {
	sid = strings.TrimSpace(sid)
	if r == nil || sid == "" || delta == 0 {
		return
	}
	if r.planPanelDraftCount == nil {
		r.planPanelDraftCount = map[string]int{}
	}
	next := max(0, r.planPanelDraftCount[sid]+delta)
	if next == 0 {
		delete(r.planPanelDraftCount, sid)
	} else {
		r.planPanelDraftCount[sid] = next
	}
	open := next > 0
	if r.planPanelDraftSig == nil {
		if !open {
			return
		}
		r.planPanelDraftSig = map[string]*ui.Signal[bool]{}
	}
	sig, ok := r.planPanelDraftSig[sid]
	if !ok {
		if !open {
			return
		}
		r.planPanelDraftSig[sid] = ui.NewSignal(true)
		return
	}
	if sig.Peek() != open {
		sig.Set(open)
	}
}

// PrimeChoicePick 在 UI 点击选项前预填展示标签与结构化 CardID/OptionID（StartedAt 保持 0），待发送校验通过后由 turnhost 激活瞬时已选态。
func (r *Runtime) PrimeChoicePick(cardKey, label, cardID, optionID string) {
	if r == nil || cardKey == "" {
		return
	}
	r.EnsureInit()
	if cur, exists := r.ChoicePicking[cardKey]; !exists || cur.StartedAt == 0 {
		r.ChoicePicking[cardKey] = ChoicePickState{
			CardID:   strings.TrimSpace(cardID),
			OptionID: strings.TrimSpace(optionID),
			Label:    label,
		}
	}
}

// SetPendingOutcomeReply 记录选择卡点击后待绑定到目标会话下一条用户消息的结构化 OutcomeReply。
func (r *Runtime) SetPendingOutcomeReply(sessionID string, reply *session.RecordOutcomeReply) {
	sid := strings.TrimSpace(sessionID)
	if r == nil || sid == "" {
		return
	}
	r.EnsureInit()
	if reply == nil || (strings.TrimSpace(reply.CardID) == "" && strings.TrimSpace(reply.OptionID) == "") {
		delete(r.PendingOutcomeReply, sid)
		return
	}
	cp := *reply
	r.PendingOutcomeReply[sid] = &cp
}

// TakePendingOutcomeReply 一次性取走并清除目标会话暂存的结构化 OutcomeReply，供发消息主链绑定到用户回合。
func (r *Runtime) TakePendingOutcomeReply(sessionID string) *session.RecordOutcomeReply {
	sid := strings.TrimSpace(sessionID)
	if r == nil || sid == "" || r.PendingOutcomeReply == nil {
		return nil
	}
	got := r.PendingOutcomeReply[sid]
	delete(r.PendingOutcomeReply, sid)
	if got == nil {
		return nil
	}
	cp := *got
	return &cp
}

// ClearPendingOutcomeReply 清除目标会话未消费的暂存 OutcomeReply（发送前校验失败时回滚）。
func (r *Runtime) ClearPendingOutcomeReply(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if r == nil || sid == "" || r.PendingOutcomeReply == nil {
		return
	}
	delete(r.PendingOutcomeReply, sid)
}

// CleanupSession 清理指定会话在 Workflow Runtime 中的全部缓存与临时状态，防止长期运行内存泄漏。
func (r *Runtime) CleanupSession(sessionID, uiKey string) {
	if r == nil {
		return
	}
	if r.Delivery != nil {
		r.Delivery.CleanupSession(sessionID, uiKey)
	}
	if r.Plans != nil {
		r.Plans.CleanupSession(sessionID, uiKey)
	}
	if uiKey != "" && uiKey != sessionID {
		delete(r.TodoOpen, uiKey)
		delete(r.TodoCache, uiKey)
		delete(r.transcriptPlanAlive, uiKey)
	}
	if sessionID != "" {
		delete(r.TodoOpen, sessionID)
		delete(r.TodoCache, sessionID)
		delete(r.transcriptPlanAlive, sessionID)
		delete(r.planPanelDraftCount, sessionID)
		delete(r.planPanelDraftSig, sessionID)
		delete(r.PlanModeBySess, sessionID)
		delete(r.PlanModeRev, sessionID)
		r.ClearSessionPerm(sessionID)
		delete(r.ChoiceDismissed, sessionID)
		delete(r.PendingOutcomeReply, sessionID)
		prefix := sessionID + ":"
		for k := range r.ChoicePicking {
			if strings.HasPrefix(k, prefix) {
				delete(r.ChoicePicking, k)
			}
		}
		for k := range r.ChoiceError {
			if strings.HasPrefix(k, prefix) {
				delete(r.ChoiceError, k)
			}
		}
		for reqID, rev := range r.PlanReviews {
			if rev != nil && rev.SessionID == sessionID {
				delete(r.PlanReviews, reqID)
			}
		}
		if r.RevertModal != nil && r.RevertModal.SessionID == sessionID {
			r.RevertModal = nil
			r.BumpRevertModal()
		}
		if r.UndoConfirm != nil && r.UndoConfirm.SessionID == sessionID {
			r.UndoConfirm = nil
			r.BumpUndoConfirm()
		}
	}
}

// ClosePopovers 关闭全部进行中的计划审批卡模型下拉菜单。
func (r *Runtime) ClosePopovers() {
	if r == nil {
		return
	}
	changed := false
	for _, rev := range r.PlanReviews {
		if rev != nil && rev.ModelMenuOpen {
			rev.ModelMenuOpen = false
			changed = true
		}
	}
	if changed {
		r.BumpPlanModeRev()
	}
}

// HasOpenPopover 报告是否有任意计划审批卡模型下拉菜单正处于展开状态。
func (r *Runtime) HasOpenPopover() bool {
	if r == nil {
		return false
	}
	for _, rev := range r.PlanReviews {
		if rev != nil && rev.ModelMenuOpen {
			return true
		}
	}
	return false
}
