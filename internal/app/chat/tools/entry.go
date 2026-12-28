// entry.go 定义 tools 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package tools

import (
	"cmp"
	"encoding/json"
	"strings"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/chat/tools/webcards"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// Host 定义工具调用分组、审批卡、计划审批与权限切换所需的最小跨大域回调契约。
type Host struct {
	Markdown *chatmd.Host

	BuildThinkingBlock      func(view *state.SessionView, m *state.ChatMessage, live bool)
	EffectivePermission     func(sessionID string) (mode agent.PermissionMode, tightened bool, warnings []string)
	HasAnyOverlayOpen       func() bool
	HasModalBackdropOpen    func() bool
	OpenBrowserPanel        func(sessionID string)
	OpenFilePreview         func(filePath string)
	OpenPlanPanel           func(sessionID, reqID, title, filePath, md string)
	OpenTasksPanel          func(locateJobID string)
	OpenURL                 func(rawURL, sessionID string, forceExternal bool) error
	PanelFocusWithin        func() bool
	RefreshProjectConfigFor func(cwd string)
	SetSessionPermission    func(sessionID string, choice agent.PermissionMode)
	SetDefaultPermission    func(mode agent.PermissionMode)
	ResolveAskUser          func(id string, reply workflow.AskUserReply)
	ResolveElicitation      func(id string, ans mcp.ElicitAnswer) error
	ResolvePlanApproval     func(id string, reply statewf.PlanReply)
	SessionActions          statewf.SessionActions
	MatchRequestCard        func(stateplugins.RequestCardReq) bool
	BuildRequestCard        func(stateplugins.RequestCardReq) bool
	CleanupRequestCard      func(requestID string)

	askDrafts map[string]*askCardDraft
	// otherRequestSlots 是此刻挂着的、会顺带显示别处请求的插件页请求位（SessionRequestsSpec.Others）；
	// 大于 0 时非对话页底部不再浮出那条提示，免得压住插件页自己的输入框。
	otherRequestSlots int
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	app  *state.App
	host *Host
	// framedByHost 在出入场容器画卡期间为真：浮卡外框已由容器画好，卡片自己不再画（见 composerFrame）。
	framedByHost bool
	// inlineMode 在消息流底部内联槽渲染请求卡期间为真：采用左对齐定宽、无毛玻璃/无投影与零嵌套滚动布局。
	inlineMode bool
	// swapBlocked 在换卡淡出或交接第 0 帧期间为真，供卡片门控窗口级快捷键防连按误触。
	swapBlocked ui.Reader[bool]
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

// BuildApprovalBannerFor 为指定 ChatPane 渲染会话隔离的审批/问答横幅与非可见会话提示条。
// 当窗格启用 InlineRequestHost 时，当前会话请求已迁至消息流底部内联槽，本入口仅承接跨会话跳转提示条。
func BuildApprovalBannerFor(a *state.App, h *Host, cp *state.ChatPane) {
	newView(a, h).buildApprovalBannerFor(cp)
}

// BuildInlineRequestFor 在主对话消息流底部（ItemInlineRequest）内联渲染当前窗格的审批/提问/计划/MCP 表单卡。
func BuildInlineRequestFor(a *state.App, h *Host, cp *state.ChatPane) {
	newView(a, h).buildInlineRequestFor(cp)
}

// BuildNonChatApprovalBanner 在主页、插件市场、拉取请求、画廊等非对话页面底部渲染全局待审批/待回答跳转条。
func BuildNonChatApprovalBanner(a *state.App, h *Host) {
	newView(a, h).buildNonChatApprovalBanner()
}

// BuildPlanApprovalCardFor 在指定 ChatPane 的消息流末尾渲染带焦点门控与分屏宽度自适应的计划审批卡。
func BuildPlanApprovalCardFor(a *state.App, h *Host, cp *state.ChatPane, pa *state.PendingApproval, extraCount int) {
	v, readExtra := newView(a, h), func() int { return extraCount }
	if v.tryBuildPluginRequestCard(cp, pa, nil, readExtra, false) {
		return
	}
	v.buildPlanApprovalCardFor(cp, pa, readExtra, true, "")
}

// BuildFullAccessConfirmDialog 在主窗口挂载「开启完全访问」确认弹窗（委托至 BuildFullAccessConfirmDialogFor）。
func BuildFullAccessConfirmDialog(a *state.App, h *Host) {
	BuildFullAccessConfirmDialogFor(a, h, a.MainWindow())
}

// BuildFullAccessConfirmDialogFor 为指定窗口作用域挂载「开启完全访问」确认弹窗。
func BuildFullAccessConfirmDialogFor(a *state.App, h *Host, win *state.WindowScope) {
	newView(a, h).buildFullAccessConfirmDialogFor(win)
}

// BuildPermissionMenu 在主窗口当前激活窗格挂载权限模式下拉菜单（委托至 BuildPermissionMenuFor）。
func BuildPermissionMenu(a *state.App, h *Host) {
	BuildPermissionMenuFor(a, h, a.MainWindow(), a.ActivePaneScope())
}

// BuildPermissionMenuFor 为指定窗口与持久窗格作用域挂载独立权限模式下拉菜单，确保分屏与副窗互不串扰。
func BuildPermissionMenuFor(a *state.App, h *Host, win *state.WindowScope, ps *state.PaneScope) {
	newView(a, h).buildPermissionMenuFor(win, ps)
}

// BuildPermissionTriggerFor 为指定 ChatPane 渲染按会话工作区生效的权限模式切换触发器。
func BuildPermissionTriggerFor(a *state.App, h *Host, iconOnly bool, cp *state.ChatPane) {
	newView(a, h).buildPermissionTriggerFor(iconOnly, cp)
}
func BuildToolGroup(a *state.App, h *Host, sv *state.SessionView, groupKey string, members []state.ToolGroupMember, tailLive bool) {
	BuildToolGroupFor(a, h, sv, a.ActivePane(), groupKey, members, tailLive)
}

// BuildToolGroupFor 为指定 ChatPane 与会话视图渲染工具调用聚合分组。
func BuildToolGroupFor(a *state.App, h *Host, sv *state.SessionView, cp *state.ChatPane, groupKey string, members []state.ToolGroupMember, tailLive bool) {
	if len(members) > 0 {
		newView(a, h).buildToolGroupReactive(
			sv, cp, groupKey,
			func() []state.ToolGroupMember { return members },
			func() bool { return tailLive },
		)
	}
}

// BuildToolGroupLive 为流式追加成员的工具组挂载 Retained 响应式分组视图，保持入场、换句与行露出动画连续。
func BuildToolGroupLive(a *state.App, h *Host, sv *state.SessionView, groupKey string, readMembers func() []state.ToolGroupMember, readTailLive func() bool) {
	newView(a, h).buildToolGroupReactive(sv, a.ActivePane(), groupKey, readMembers, readTailLive)
}

// BuildToolGroupForLive 为指定 ChatPane 挂载 Retained 响应式工具聚合分组视图。
func BuildToolGroupForLive(
	a *state.App,
	h *Host,
	sv *state.SessionView,
	cp *state.ChatPane,
	groupKey string,
	readMembers func() []state.ToolGroupMember,
	readTailLive func() bool,
) {
	newView(a, h).buildToolGroupReactive(sv, cp, groupKey, readMembers, readTailLive)
}
func CancelApproval(a *state.App, id string) { newView(a, nil).cancelApproval(id) }

// CancelApprovalWithHost 取消指定审批并通过 Host 回调清理对应插件请求卡片。
func CancelApprovalWithHost(a *state.App, h *Host, id string) {
	newView(a, h).cancelApproval(id)
}
func EnqueueApproval(a *state.App, req agent.ApprovalRequest, respCh chan agent.ApprovalDecision, expiresAt time.Time) {
	newView(a, nil).enqueueApproval(req, respCh, expiresAt)
}
func HasPendingApprovalForCall(a *state.App, callID string) bool {
	return newView(a, nil).hasPendingApprovalForCall(callID)
}
func HasPendingApprovalForSession(a *state.App, sessionID string) bool {
	return newView(a, nil).hasPendingApprovalForSession(sessionID)
}

// RequestPermissionModeChange 为当前激活会话发起单对话权限档位切换（切入完全访问时打开单对话确认弹窗）。
func RequestPermissionModeChange(a *state.App, h *Host, mode agent.PermissionMode) {
	newView(a, h).requestPermissionModeChange(mode)
}

// ResolveApproval 结算指定审批请求并唤醒等待通道。
func ResolveApproval(a *state.App, id string, dec agent.ApprovalDecision) {
	newView(a, nil).resolveApproval(id, dec)
}

// RejudgeApprovals 撤下 match 命中的待审工具审批卡并发送 VerdictRejudge 交回发起方重判；提问卡、计划卡与 Elicitation 表单卡不受影响。
func RejudgeApprovals(a *state.App, match func(pa *state.PendingApproval) bool) {
	newView(a, nil).rejudgeApprovals(match)
}

// ResolveApprovalWithHost 结算指定审批决策并通过 Host 回调清理对应插件请求卡片。
func ResolveApprovalWithHost(a *state.App, h *Host, id string, dec agent.ApprovalDecision) {
	newView(a, h).resolveApproval(id, dec)
}

// ToolLineExpandField 描述外部插件 ToolLineRule 求值返回的单个展开详情键值字段。
type ToolLineExpandField struct {
	Label string
	Value string
	Kind  string
}

type cachedToolJSONEntry struct {
	raw string
	val map[string]any
}

var toolJSONMapCache atomic.Pointer[[]cachedToolJSONEntry]

func decodeToolJSONMap(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	key := string(raw)
	if len(key) <= 32*1024 {
		if snap := toolJSONMapCache.Load(); snap != nil {
			for _, e := range *snap {
				if e.raw == key {
					return e.val
				}
			}
		}
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	if len(key) <= 32*1024 {
		var prev []cachedToolJSONEntry
		if snap := toolJSONMapCache.Load(); snap != nil {
			prev = *snap
		}
		keep := min(len(prev), 63)
		next := make([]cachedToolJSONEntry, 1+keep)
		next[0] = cachedToolJSONEntry{raw: key, val: m}
		copy(next[1:], prev[:keep])
		toolJSONMapCache.Store(&next)
	}
	return m
}

func toolLangFromMessages(m locales.Messages) string {
	if strings.Contains(m.MenuAboutApp(), "关于") {
		return "zh-Hans"
	}
	return "en"
}

// EvalToolExpandFields 对外部插件注册的 ToolLineRule 求值并返回展开详情字段（零 IPC）。
func EvalToolExpandFields(m locales.Messages, tc *state.ToolCallEntry) []ToolLineExpandField {
	if tc == nil {
		return nil
	}
	if evalPtr := toolLineEval.Load(); evalPtr != nil && *evalPtr != nil {
		args := tc.EnsureParsedArgs()
		if _, _, _, fields, ok := (*evalPtr)(tc.Name, toolLangFromMessages(m), decodeToolJSONMap(args.Effective), decodeToolJSONMap(tc.Details)); ok && len(fields) > 0 {
			return fields
		}
	}
	return nil
}

type detailKVRow struct {
	label string
	value string
	kind  string
}

func (a *view) renderToolMetaKVCard(itemKey string, rows []detailKVRow) {
	pal := theme.Reader()
	ui.Column().Key(itemKey+"-meta").Style(
		s.Width(s.Fill), s.Padding(7, 10), s.Gap(4), s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Shell), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		faintCol := palFaint(pal)
		for _, r := range rows {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
				ui.Text(r.label).Style(s.FontSize(12), s.TextColor(faintCol), s.Width(68), s.NoShrink(true))
				attrs := []s.Attr{s.FontSize(12), s.LineHeight(1.45), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0)}
				if r.kind == "code" || r.kind == "path" {
					attrs = append(attrs, s.Dynamic(func() s.Attr { return s.Font(a.app.ResolvedCodeFont()) }))
				}
				ui.Text(r.value).Style(attrs...).Selectable()
			})
		}
	})
}

// isProtectedRequestCard 直接依据核心权威标记拦截提权、显式 MustAskHuman 与自保护红线（BypassNonExempt）审批卡，
// 严禁外部 request_card 插件接管受保护审批或劫持内置 MCP Elicitation 表单卡。
func (a *view) isProtectedRequestCard(pa *state.PendingApproval) bool {
	if pa == nil {
		return true
	}
	if pa.Kind == statewf.RequestKindOffer {
		return false
	}
	if pa.Kind == statewf.RequestKindElicitation {
		return true
	}
	return pa.Req.IsEscalation || pa.Req.MustAskHuman || pa.Req.BypassNonExempt
}

func (a *view) baseRequestCardReq(cp *state.ChatPane, pa *state.PendingApproval) stateplugins.RequestCardReq {
	sid, paneID, kind := pa.Req.SessionID, "", "approval"
	if sid == "" {
		sid = a.paneSessionID(cp)
	}
	if cp != nil {
		paneID = cp.ID
	}
	switch {
	case pa.Kind == statewf.RequestKindOffer:
		kind = string(statewf.RequestKindOffer)
	case pa.Kind == statewf.RequestKindQuestion && pa.AskPayload != nil:
		kind = "ask_user"
	case pa.Kind == statewf.RequestKindPlan && pa.PlanPayload != nil:
		kind = "plan_approval"
	}
	return stateplugins.RequestCardReq{
		PaneID: paneID, SessionID: sid, RequestID: pa.Req.ID, CallID: pa.Req.CallID,
		Kind: kind, ToolName: pa.Req.ToolName, Title: pa.Req.Title, Summary: pa.Req.Summary,
	}
}

func (a *view) hasPluginRequestCardMatch(cp *state.ChatPane, pa *state.PendingApproval) bool {
	if a.host.MatchRequestCard == nil || a.isProtectedRequestCard(pa) {
		return false
	}
	_ = a.app.PluginsSignals().WatchCatalog()
	return a.host.MatchRequestCard(a.baseRequestCardReq(cp, pa))
}

func (a *view) tryBuildPluginRequestCard(cp *state.ChatPane, pa *state.PendingApproval, readSrc func() string, readExtra func() int, hostManagedMotion bool) bool {
	if a.host.MatchRequestCard == nil || a.host.BuildRequestCard == nil || a.isProtectedRequestCard(pa) {
		return false
	}
	req := a.baseRequestCardReq(cp, pa)
	switch req.Kind {
	case string(statewf.RequestKindOffer):
		req.Payload, _ = json.Marshal(map[string]any{"title": pa.Req.Title})
	case "ask_user":
		req.Payload, _ = json.Marshal(pa.AskPayload)
	case "plan_approval":
		req.Payload, _ = json.Marshal(pa.PlanPayload)
	default:
		obj := map[string]any{
			"reason":      pa.Req.Reason,
			"detail":      pa.Req.Detail,
			"diffPath":    pa.Req.DiffPath,
			"subject":     pa.Req.Subject,
			"allowAlways": effectiveApprovalAllowAlways(pa),
		}
		if len(pa.Req.ToolInput) > 0 && json.Valid(pa.Req.ToolInput) {
			obj["toolInput"] = pa.Req.ToolInput
		}
		req.Payload, _ = json.Marshal(obj)
	}
	req.ExtraCount = readExtra
	req.ExpiresAt = pa.ExpiresAt
	req.BuildFallback = func() {}
	req.HostManagedMotion = hostManagedMotion
	req.Popout, req.WindowID, req.NewWebView = state.ResolveSessionWebViewTarget(a.app, cp)
	if !a.host.MatchRequestCard(req) {
		return false
	}
	rendered, wrapAttrs := false, []s.Attr{s.Width(s.Fill)}
	if readSrc != nil {
		wrapAttrs = append(wrapAttrs, s.Gap(4))
	}
	wrap := ui.Column().Key(paneScopedKey(cp, "plugin-reqcard-"+pa.Req.ID)).Style(wrapAttrs...)
	wrap.Children(func() {
		if readSrc != nil {
			buildApprovalSourceBadge(paneScopedKey(cp, "approval-src-"+pa.Req.ID), readSrc)
		}
		rendered = a.host.BuildRequestCard(req)
	})
	if rendered && !hostManagedMotion {
		pal := theme.Reader()
		wrap.Style(theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return theme.MotionAttr(anim.FloatCardTransition(a.app.ReduceMotion() || cur.Reduced))
		}))
	} else if !rendered && readSrc != nil {
		wrap.Style(s.Height(0), s.Overflow(s.Clip))
	}
	return rendered
}

// formatSubagentToolLabel 格式化子任务与协作会话工具（stop_subagent / yield / spawn_session / hand_off_to_session / dismiss_task / archive_session）标签。
func formatSubagentToolLabel(m locales.Messages, tc *state.ToolCallEntry, running bool) (ToolCallLabel, bool) {
	if tc == nil {
		return ToolCallLabel{}, false
	}
	raw := tc.EffectiveInput()
	switch canonicalBuiltinToolName(tc.Name) {
	case "spawn_session":
		title := strings.TrimSpace(cmp.Or(ExtractToolJSONString(raw, "title"), kit.ExtractPartialJSONString(tc.PartialInput, "title")))
		return ToolCallLabel{Verb: m.ToolVerbSpawnSession(), Subject: title}, true
	case "hand_off_to_session":
		title := strings.TrimSpace(cmp.Or(ExtractToolJSONString(raw, "title"), kit.ExtractPartialJSONString(tc.PartialInput, "title")))
		return ToolCallLabel{Verb: m.ToolVerbHandOffSession(), Subject: title}, true
	case "dismiss_task":
		return ToolCallLabel{Verb: m.ToolVerbDismissTask()}, true
	case "archive_session":
		return ToolCallLabel{Verb: m.ToolVerbArchiveSession()}, true
	case "stop_subagent":
		verb := m.ToolVerbStopSubagent()
		if running {
			verb = m.ToolVerbStoppingSubagent()
		}
		subj := strings.TrimSpace(ExtractToolJSONString(tc.Details, "description"))
		if subj == "" {
			if ag := strings.TrimSpace(ExtractToolJSONString(tc.Details, "agent")); ag != "" {
				subj = "@" + ag
			}
		}
		return ToolCallLabel{Verb: verb, Subject: subj}, true
	case "yield":
		verb := m.ToolVerbYield()
		if running {
			verb = m.ToolVerbYielding()
		}
		return ToolCallLabel{Verb: verb}, true
	default:
		return ToolCallLabel{}, false
	}
}

// MatchPreviewToolCard 报告工具调用卡片请求是否属于已启用的原生交互网页预览工具（preview）。
func MatchPreviewToolCard(req stateplugins.ToolCardReq, enabled bool) bool {
	return enabled && strings.EqualFold(strings.TrimSpace(req.ToolName), "preview")
}

// BuildPreviewToolCard 在对话流内渲染原生交互网页预览工具卡片，复用 chat/tools/webcards 纯值契约。
func BuildPreviewToolCard(req stateplugins.ToolCardReq, host webcards.Host) {
	width := req.Width
	if width <= 0 {
		width = 640
	}
	spec := webcards.CardSpec{
		PaneID:     req.PaneID,
		SessionID:  req.SessionID,
		CallID:     req.CallID,
		WindowID:   req.WindowID,
		Popout:     req.Popout,
		Width:      ui.NewSignal(width),
		Shown:      ui.NewSignal(true),
		ToolName:   req.ToolName,
		Summary:    req.Summary,
		Result:     req.Result,
		Partial:    req.Partial,
		Pending:    req.Pending,
		Done:       req.Done,
		IsError:    req.IsError,
		Input:      req.Input,
		DetailsRaw: req.Details,
		Details:    webcards.ParseCardDetails(req.Details),
	}
	webcards.BuildCard(spec, host)
}

type askStepDraft struct {
	selected      map[int]bool
	customOn      bool
	customText    string
	numberText    string
	numberVal     *float64
	notes         string
	notesOpen     bool
	skipped       bool
	previewOptIdx int
}

type askCardDraft struct {
	step  int
	steps []*askStepDraft
}

// askDraft 按请求 ID 持有跨窗格与跨窗口持久化的多题问答草稿，在请求结算或取消时由宿主清理。
func (h *Host) askDraft(reqID string, ap *workflow.AskUserInput) *askCardDraft {
	if h.askDrafts == nil {
		h.askDrafts = map[string]*askCardDraft{}
	}
	if d, ok := h.askDrafts[reqID]; ok && len(d.steps) == len(ap.Questions) {
		return d
	}
	steps := make([]*askStepDraft, len(ap.Questions))
	for i, q := range ap.Questions {
		sel := map[int]bool{}
		previewIdx := -1
		if q.EffectiveKind() == workflow.AskKindChoice {
			if q.DefaultOptionIndex != nil && *q.DefaultOptionIndex >= 0 && *q.DefaultOptionIndex < len(q.Options) {
				sel[*q.DefaultOptionIndex] = true
				if strings.TrimSpace(q.Options[*q.DefaultOptionIndex].Preview) != "" {
					previewIdx = *q.DefaultOptionIndex
				}
			}
			if previewIdx < 0 {
				for optIdx, opt := range q.Options {
					if strings.TrimSpace(opt.Preview) != "" {
						previewIdx = optIdx
						break
					}
				}
			}
		}
		steps[i] = &askStepDraft{
			selected:      sel,
			previewOptIdx: previewIdx,
		}
	}
	h.askDrafts[reqID] = &askCardDraft{steps: steps}
	return h.askDrafts[reqID]
}
