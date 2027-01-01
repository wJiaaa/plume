// agent_runtime_ui.go 定义主线程 UI 独占的 AgentRuntimeState、审批队列、Steward 代管、运行态信号与交付审核恢复协调（零锁）。
package state

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	envview "plume/internal/app/state/environment"
	stateext "plume/internal/app/state/extensions"
	statediag "plume/internal/app/state/interaction/diagnostics"
	"plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/project"
)

// PendingApproval 描述统一待审批/问答/计划/另开会话/MCP 表单请求队列中的单条挂起项。
type PendingApproval struct {
	AnsweredBy    string
	Kind          statewf.HumanRequestKind
	Req           agent.ApprovalRequest
	RespCh        chan agent.ApprovalDecision
	AllowFeedback bool // true 表示工具执行审批卡（可展开「附原因」引导续跑）；false 表示来信放行等非工具受保护卡
	HumanReq      *corewf.HumanRequest
	HumanRespCh   chan corewf.HumanResponse
	AskPayload    *corewf.AskUserInput
	AskMeta       json.RawMessage // 插件自定义 request_card/steward 透传元数据，与纯单轨 AskUserInput 解耦
	PlanPayload   *statewf.PlanPayload
	Elicit        *stateext.ElicitationForm
	WaitingText   string
	OnDismiss     func()
	DiffDoc       *statewf.DiffDocument
	DiffFits      bool
	ShownAt       time.Time // 卡片首次展示的主线程时间戳，供键盘快捷键防误触冷却窗口使用
	ExpiresAt     time.Time
	Answering     bool
	SettleOnce    sync.Once
	CopiedUntil   time.Time
}

// BlocksTurn 报告该请求是否卡住正在跑的回合。另开会话的询问问完就返回，答复另行投递，不占着回合。
func (p *PendingApproval) BlocksTurn() bool {
	return p != nil && p.Kind != statewf.RequestKindOffer
}

// StewardBannerState 保存主会话顶部展示的插件代管会话（Steward）只读快照（零 pluginhost 依赖）。
type StewardBannerState struct {
	Active                             bool
	PluginID, DisplayName, RelayNotice string
}

// AgentRuntimeState 承载主线程 UI 独占的工作流、诊断、扩展中心与插件设置界面状态。
type AgentRuntimeState struct {
	Workflow            statewf.Runtime
	JobsPanel           statediag.JobsPanelState
	SetupBar            statediag.SetupStatusBar
	approvals           []*PendingApproval
	RunningScripts      map[string]*envview.RunningScriptInfo
	Steward             StewardBannerState
	SidebarNav          stateext.SidebarNavState
	MemoryPreview       stateext.MemoryPreviewState
	PluginsReactive     *stateext.PluginsReactiveSignals
	PanelReactive       *statewf.PanelReactiveSignals
	sessionSignals      map[string]*SessionReactiveSignals
	approvalsRev        *ui.Signal[uint64]
	errorTextSig        *ui.Signal[string]
	anyRunningSig       *ui.Signal[bool]
	chatBannerRev       *ui.Signal[uint64]
	viewsRev            *ui.Signal[uint64]
	bgJobsAndWakeupsRev *ui.Signal[uint64]
	scriptsRev          *ui.Signal[uint64]
	runningScriptsRev   *ui.Signal[uint64]
}

// Approvals 返回当前待审批/人工问答/计划请求的只读队列切片（主线程独占，禁止调用方原地修改）。
func (r *AgentRuntimeState) Approvals() []*PendingApproval {
	if r == nil {
		return nil
	}
	return r.approvals
}

// EnqueueApproval 在主线程向待审批队列追加一项请求并递增审批修订号。
func (r *AgentRuntimeState) EnqueueApproval(pa *PendingApproval) {
	if r == nil || pa == nil {
		return
	}
	r.approvals = append(r.approvals, pa)
	kit.BumpRevSignal(&r.approvalsRev)
}

// ReplaceApproval 在主线程先剔除匹配旧项再追加新审批项，并统一递增审批修订号。
func (r *AgentRuntimeState) ReplaceApproval(match func(*PendingApproval) bool, pa *PendingApproval) {
	if r == nil || pa == nil {
		return
	}
	if match != nil && len(r.approvals) > 0 {
		r.approvals = slices.DeleteFunc(r.approvals, match)
	}
	r.approvals = append(r.approvals, pa)
	kit.BumpRevSignal(&r.approvalsRev)
}

// RemoveApprovalByID 在主线程按请求 ID 移除首个匹配项并递增审批修订号。
func (r *AgentRuntimeState) RemoveApprovalByID(id string) (*PendingApproval, bool) {
	if r == nil || id == "" {
		return nil, false
	}
	for i, pa := range r.approvals {
		if pa != nil && pa.Req.ID == id {
			r.approvals = append(r.approvals[:i], r.approvals[i+1:]...)
			kit.BumpRevSignal(&r.approvalsRev)
			return pa, true
		}
	}
	return nil, false
}

// RemoveApprovalAt 在主线程按合法下标移除审批项并递增审批修订号。
func (r *AgentRuntimeState) RemoveApprovalAt(idx int) (*PendingApproval, bool) {
	if r == nil || idx < 0 || idx >= len(r.approvals) {
		return nil, false
	}
	removed := r.approvals[idx]
	r.approvals = append(r.approvals[:idx], r.approvals[idx+1:]...)
	kit.BumpRevSignal(&r.approvalsRev)
	return removed, true
}

// RemoveApprovalsWhere 在主线程剔除全部满足谓词的审批项，并在实际移除时递增审批修订号。
func (r *AgentRuntimeState) RemoveApprovalsWhere(pred func(*PendingApproval) bool) int {
	if r == nil || pred == nil || len(r.approvals) == 0 {
		return 0
	}
	before := len(r.approvals)
	r.approvals = slices.DeleteFunc(r.approvals, pred)
	removed := before - len(r.approvals)
	if removed > 0 {
		kit.BumpRevSignal(&r.approvalsRev)
	}
	return removed
}

// ClearApprovals 在主线程清空待审批队列并在非空时递增审批修订号。
func (r *AgentRuntimeState) ClearApprovals() {
	if r == nil || len(r.approvals) == 0 {
		return
	}
	r.approvals = nil
	kit.BumpRevSignal(&r.approvalsRev)
}

// HasPendingApproval 报告目标会话的回合是否正卡在等人处理的审批或问答上；不占回合的另开会话询问不算。
func HasPendingApproval(approvals []*PendingApproval, sid string) bool {
	if sid == "" {
		return false
	}
	return slices.ContainsFunc(approvals, func(pa *PendingApproval) bool {
		return pa.BlocksTurn() && (pa.Req.SessionID == sid || (pa.HumanReq != nil && pa.HumanReq.SessionID == sid))
	})
}

// LeaveExtensions 若当前处于活动栏「扩展」页则切回「对话」页。
func (r *AgentRuntimeState) LeaveExtensions() {
	if r != nil && r.SidebarNav.IsExtensions() {
		r.SidebarNav.SwitchTo(stateext.PageChats)
	}
}

// PluginsSignals 惰性创建并返回插件域细粒度主线程响应式信号集合。
func (a *App) PluginsSignals() *stateext.PluginsReactiveSignals {
	if a == nil {
		return nil
	}
	if a.AgentRuntime.PluginsReactive == nil {
		a.AgentRuntime.PluginsReactive = stateext.NewPluginsReactiveSignals()
	}
	return a.AgentRuntime.PluginsReactive
}

// PanelSignals 惰性创建并返回右侧面板域 8 个细粒度主线程响应式信号集合。
func (a *App) PanelSignals() *statewf.PanelReactiveSignals {
	if a == nil {
		return nil
	}
	if a.AgentRuntime.PanelReactive == nil {
		a.AgentRuntime.PanelReactive = statewf.NewPanelReactiveSignals()
	}
	return a.AgentRuntime.PanelReactive
}

// SetStewardBanner 在主线程差量更新插件代管横幅快照，并精准推进 StewardRev 信号。
func (a *App) SetStewardBanner(next StewardBannerState) {
	if a == nil || a.AgentRuntime.Steward == next {
		return
	}
	a.AgentRuntime.Steward = next
	if ps := a.AgentRuntime.PluginsReactive; ps != nil {
		ps.BumpSteward()
	}
}

// IsStewardActiveNow 实时判断宿主当前是否处于插件代管会话状态（优先直查线程安全原子探针，回退主线程 UI 快照）。
func (a *App) IsStewardActiveNow() bool {
	if a == nil {
		return false
	}
	if a.RT != nil && a.RT.Ext != nil && a.RT.Ext.HasStewardActiveFn() {
		return a.RT.Ext.IsStewardActive()
	}
	return a.AgentRuntime.Steward.Active
}

// IsSessionStewardActive 在主线程纯内存判断全局或目标会话是否处于插件代管归属（零 SQLite 同步查询）。
func (a *App) IsSessionStewardActive(sessionID string) bool {
	if a.IsStewardActiveNow() {
		return true
	}
	if a == nil || sessionID == "" {
		return false
	}
	if sum, ok := a.FindSession(sessionID); ok {
		return sum.Steward != ""
	}
	return false
}

// GlobalProjectSnapshot 将应用全局偏好转换为供 project.LoadProjectConfigWithGlobal 对比的纯值快照。
func (a *App) GlobalProjectSnapshot() project.GlobalSnapshot {
	return prefs.GlobalProjectSnapshot(a.Prefs.Snapshot())
}

// DrawActionSpinner 绘制动作按钮与状态条的统一旋转指示器，并自动遵循当前减弱动效偏好。
func (a *App) DrawActionSpinner(size float32, col s.Color) {
	anim.DrawActionSpinner(size, col, a.ReduceMotion())
}

// WatchApprovalsRev 响应式订阅待审批/提问/计划/表单请求队列变更修订号。
func (a *App) WatchApprovalsRev() uint64 {
	if a == nil {
		return 0
	}
	return kit.EnsureRevSignal(&a.AgentRuntime.approvalsRev).Get()
}

// BumpApprovals 递增待审批/提问/计划/表单请求队列变更修订号。
func (a *App) BumpApprovals() {
	if a != nil {
		kit.BumpRevSignal(&a.AgentRuntime.approvalsRev)
	}
}

// WatchAnyRunning 响应式订阅全应用是否存在任意运行中的对话轮次。
func (a *App) WatchAnyRunning() bool {
	if a == nil {
		return false
	}
	if a.AgentRuntime.anyRunningSig == nil {
		a.AgentRuntime.anyRunningSig = ui.NewSignal(a.AnyRunning())
	}
	return a.AgentRuntime.anyRunningSig.Get()
}

// SyncAnyRunning 在主线程同步全应用运行态布尔信号（仅 false<->true 翻转时通知订阅者）。
func (a *App) SyncAnyRunning() {
	if a == nil || a.AgentRuntime.anyRunningSig == nil {
		return
	}
	next := a.AnyRunning()
	if a.AgentRuntime.anyRunningSig.Peek() != next {
		a.AgentRuntime.anyRunningSig.Set(next)
	}
}

// WatchChatBannerRev 响应式订阅对话页顶部横幅（错误提示/插件提醒等）修订号。
func (a *App) WatchChatBannerRev() uint64 {
	if a == nil {
		return 0
	}
	return kit.EnsureRevSignal(&a.AgentRuntime.chatBannerRev).Get()
}

// BumpChatBanner 递增对话页顶部横幅修订号。
func (a *App) BumpChatBanner() {
	if a != nil {
		kit.BumpRevSignal(&a.AgentRuntime.chatBannerRev)
	}
}

// BgJobsAndWakeupsRev 响应式读取并订阅后台任务与定时唤醒变更修订号。
func (a *App) BgJobsAndWakeupsRev() uint64 {
	if a == nil {
		return 0
	}
	return kit.EnsureRevSignal(&a.AgentRuntime.bgJobsAndWakeupsRev).Get()
}

// BumpBgJobsAndWakeupsRev 在主线程递增后台任务与定时唤醒修订号。
func (a *App) BumpBgJobsAndWakeupsRev() {
	if a != nil {
		kit.BumpRevSignal(&a.AgentRuntime.bgJobsAndWakeupsRev)
	}
}

// ScriptsRev 响应式读取并订阅项目脚本配置变更修订号。
func (a *App) ScriptsRev() uint64 {
	if a == nil {
		return 0
	}
	return kit.EnsureRevSignal(&a.AgentRuntime.scriptsRev).Get()
}

// BumpScriptsRev 在主线程递增项目脚本配置修订号。
func (a *App) BumpScriptsRev() {
	if a != nil {
		kit.BumpRevSignal(&a.AgentRuntime.scriptsRev)
	}
}

// RunningScriptsRev 响应式读取并订阅运行中项目脚本映射变更修订号。
func (a *App) RunningScriptsRev() uint64 {
	if a == nil {
		return 0
	}
	return kit.EnsureRevSignal(&a.AgentRuntime.runningScriptsRev).Get()
}

// BumpRunningScriptsRev 在主线程递增运行中项目脚本修订号。
func (a *App) BumpRunningScriptsRev() {
	if a != nil {
		kit.BumpRevSignal(&a.AgentRuntime.runningScriptsRev)
	}
}

// DismissApprovalsForSession 同步清除指定会话在待审批/问答/计划请求队列中的全部挂起项并唤醒阻塞通道。
func (a *App) DismissApprovalsForSession(sessionID string) {
	if a == nil || sessionID == "" || len(a.AgentRuntime.approvals) == 0 {
		return
	}
	a.AgentRuntime.RemoveApprovalsWhere(func(pa *PendingApproval) bool {
		if pa == nil || pa.Req.SessionID != sessionID {
			return false
		}
		pa.SettleOnce.Do(func() {
			pa.Answering = true
			if pa.OnDismiss != nil {
				pa.OnDismiss()
			}
			if pa.Elicit != nil {
				pa.Elicit.Cancel()
			}
		})
		if pa.RespCh != nil {
			select {
			case pa.RespCh <- agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceUnavailable}:
			default:
			}
		}
		if pa.HumanRespCh != nil {
			select {
			case pa.HumanRespCh <- corewf.HumanResponse{Declined: true}:
			default:
			}
		}
		a.ClearCollapsedApprovalID(pa.Req.ID)
		return true
	})
	a.SyncHumanWaitMetrics(sessionID, time.Now())
}

// SyncHumanWaitMetrics 在主线程按会话待审批/提问队列启停秒表人工等待扣除，
// 保证用户切去其他会话或主页期间也能完整扣除等待时长；同时通知派生汇报追踪器响应审批状态变更。
func (a *App) SyncHumanWaitMetrics(sessionID string, now time.Time) {
	if a == nil || sessionID == "" {
		return
	}
	if a.RT != nil && a.RT.Collab != nil {
		if sr := a.RT.Collab.SpawnedReports(); sr != nil {
			sid := sessionID
			// 因为 ApprovalProbe 可能经 CallUI 回到主线程，异步 UI 生命周期下须切后台执行避免主线程自锁，关停后直接跳过。
			if a.RT.AcceptsDispatch() {
				a.RT.Spawn(func() { sr.OnApprovalChanged(sid) })
			} else if !a.RT.IsAsyncUI() {
				sr.OnApprovalChanged(sid)
			}
		}
	}
	if now.IsZero() {
		return
	}
	sv := a.Views[sessionID]
	if sv == nil && a.draft != nil && a.draft.Id == sessionID {
		sv = a.draft
	}
	if sv == nil {
		return
	}
	turnKey, turnStart := sv.activeTurnAnchor()
	if turnKey != 0 && sv.TurnRun.TurnKey != turnKey {
		sv.TurnRun = transcript.TurnRunMetrics{TurnKey: turnKey, StartedAt: turnStart}
	}
	if sv.TurnRun.StartedAt.IsZero() && !turnStart.IsZero() {
		sv.TurnRun.StartedAt = turnStart
	}
	// 测试虚拟时钟与真实墙钟偏差超过 12 小时时跳过写回，避免混用时钟污染单测虚拟秒表。
	if !sv.TurnRun.StartedAt.IsZero() {
		delta := now.Sub(sv.TurnRun.StartedAt)
		if delta < -12*time.Hour || delta > 12*time.Hour {
			return
		}
	}
	waiting := false
	for _, pa := range a.AgentRuntime.approvals {
		if pa.BlocksTurn() && (pa.Req.SessionID == "" || pa.Req.SessionID == sessionID) {
			waiting = true
			break
		}
	}
	if waiting {
		sv.TurnRun.BeginHumanWait(now)
	} else {
		sv.TurnRun.EndHumanWait(now)
	}
}

// ClearCollapsedApprovalID 清除所有主舞台窗格与独立弹出窗中匹配指定请求 ID 的折叠审批标记。
func (a *App) ClearCollapsedApprovalID(id string) {
	if a == nil || id == "" {
		return
	}
	for _, cp := range a.VisiblePanes() {
		if cp != nil && cp.CollapsedApprovalID == id {
			cp.CollapsedApprovalID = ""
		}
	}
	for _, sw := range a.SessionWindows {
		if sw != nil && sw.Pane != nil && sw.Pane.CollapsedApprovalID == id {
			sw.Pane.CollapsedApprovalID = ""
		}
	}
}

// DeliveryTurnPrefix 提取交付轮次键中跨重启稳定的「delivery-t<N>-」前缀，规避内存消息自增 ID 重启后漂移。
func DeliveryTurnPrefix(turnKey string) string {
	idx := strings.Index(turnKey, "delivery-t")
	if idx < 0 {
		return ""
	}
	rest := turnKey[idx+len("delivery-t"):]
	dash := strings.IndexByte(rest, '-')
	if dash <= 0 {
		return ""
	}
	return "delivery-t" + rest[:dash+1]
}

// RestoredReviewInputs 封装在 UI 主线程采集好的审核面板补算输入，供后台协程安全执行而不触碰 App 主线程字段。
type RestoredReviewInputs struct {
	SessionID string
	CWD       string
	TurnKey   string
	mgr       *filechanges.Manager
	store     *session.Store
	uiRefs    []*llm.FileChangeRef
}

// CaptureRestoredReviewInputs 在 UI 主线程捕获离线审核面板补算所需的不可变句柄与当前视图变更引用。
func (a *App) CaptureRestoredReviewInputs(sessionID, cwd, turnKey string) RestoredReviewInputs {
	if a == nil || sessionID == "" {
		return RestoredReviewInputs{}
	}
	in := RestoredReviewInputs{
		SessionID: sessionID,
		CWD:       cwd,
		TurnKey:   turnKey,
		mgr:       a.AgentRuntime.Workflow.FileChanges,
	}
	if a.RT != nil && a.RT.Data != nil {
		in.store = a.RT.Data.Store
	}
	if v := a.Views[sessionID]; v != nil && len(v.Messages) > 0 {
		in.uiRefs = collectRefsFromChatMessages(v.Messages, parseDeliveryTurnNum(turnKey))
	}
	return in
}

// BuildRestoredReviewSummary 在重启恢复审核变更面板且视口交付卡未水合时，利用已捕获引用或持久化消息库补算目标轮次文件摘要。
func BuildRestoredReviewSummary(in RestoredReviewInputs) filechanges.Summary {
	if in.SessionID == "" || in.mgr == nil {
		return filechanges.Summary{}
	}
	if len(in.uiRefs) > 0 {
		return in.mgr.CollectTurnSummary(in.SessionID, in.CWD, in.uiRefs)
	}
	if in.store != nil {
		if stored, err := in.store.Messages(context.Background(), in.SessionID); err == nil && len(stored) > 0 {
			if refs := collectRefsFromLLMMessages(stored, parseDeliveryTurnNum(in.TurnKey)); len(refs) > 0 {
				return in.mgr.CollectTurnSummary(in.SessionID, in.CWD, refs)
			}
		}
	}
	return filechanges.Summary{}
}

func parseDeliveryTurnNum(turnKey string) int {
	if pref := DeliveryTurnPrefix(turnKey); pref != "" {
		numStr := strings.TrimSuffix(strings.TrimPrefix(pref, "delivery-t"), "-")
		if n, err := strconv.Atoi(numStr); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

func collectRefsFromChatMessages(msgs []*transcript.ChatMessage, wantTurn int) []*llm.FileChangeRef {
	turn := 0
	var matched, latest []*llm.FileChangeRef
	var cur []*llm.FileChangeRef
	flush := func() {
		if len(cur) == 0 {
			return
		}
		if wantTurn > 0 && turn == wantTurn {
			matched = append([]*llm.FileChangeRef(nil), cur...)
		}
		latest = append([]*llm.FileChangeRef(nil), cur...)
		cur = nil
	}
	for _, m := range msgs {
		if m == nil {
			continue
		}
		if m.Mine && m.Delivery == nil && m.Peer == nil {
			flush()
			turn++
			continue
		}
		if m.FileChanges != nil && (len(m.FileChanges.IDs) > 0 || m.FileChanges.Warning != "") {
			cur = append(cur, m.FileChanges)
		}
		for _, tc := range m.ToolCalls {
			if tc != nil && tc.Changes != nil && (len(tc.Changes.IDs) > 0 || tc.Changes.Warning != "") {
				cur = append(cur, tc.Changes)
			}
		}
	}
	flush()
	if len(matched) > 0 {
		return matched
	}
	return latest
}

func collectRefsFromLLMMessages(msgs []llm.Message, wantTurn int) []*llm.FileChangeRef {
	turn := 0
	var matched, latest []*llm.FileChangeRef
	var cur []*llm.FileChangeRef
	flush := func() {
		if len(cur) == 0 {
			return
		}
		if wantTurn > 0 && turn == wantTurn {
			matched = append([]*llm.FileChangeRef(nil), cur...)
		}
		latest = append([]*llm.FileChangeRef(nil), cur...)
		cur = nil
	}
	for i := range msgs {
		m := &msgs[i]
		if m.Role == llm.RoleUser && !m.IsToolResultOnly() && !m.Synthetic && !m.MidTurn && !m.Steered {
			flush()
			turn++
			continue
		}
		if m.FileChanges != nil && (len(m.FileChanges.IDs) > 0 || m.FileChanges.Warning != "") {
			cur = append(cur, m.FileChanges)
		}
		for j := range m.Content {
			if c := m.Content[j].Changes; c != nil && (len(c.IDs) > 0 || c.Warning != "") {
				cur = append(cur, c)
			}
		}
	}
	flush()
	if len(matched) > 0 {
		return matched
	}
	return latest
}
