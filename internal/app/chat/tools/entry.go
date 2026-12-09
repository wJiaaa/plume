// entry.go 定义 tools 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package tools

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// Host 定义工具调用分组、审批卡、计划审批与权限切换所需的最小跨大域回调契约。
type Host struct {
	Markdown *chatmd.Host

	BuildThinkingBlock      func(view *state.SessionView, m *state.ChatMessage, live bool, p theme.Palette)
	EffectivePermission     func() (mode agent.PermissionMode, tightened bool, warnings []string)
	EffectivePermissionFor  func(cwd string) (mode agent.PermissionMode, tightened bool, warnings []string)
	HasAnyOverlayOpen       func() bool
	HasModalBackdropOpen    func() bool
	OpenFilePreview         func(filePath string)
	OpenPlanPanel           func(sessionID, reqID, title, filePath, md string)
	OpenSession             func(sessionID string)
	OpenTasksPanel          func(locateJobID string)
	PanelFocusWithin        func() bool
	RefreshProjectConfigFor func(cwd string)
	ResolveAskUser          func(id string, reply statewf.AskUserReply)
	ResolvePlanApproval     func(id string, reply statewf.PlanReply)
	SessionTitleByID        func(id string) string

	askDrafts map[string]*askCardDraft
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	*state.App
	host *Host
}

func BuildApprovalBanner(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildApprovalBannerFor(p, a.ActivePane())
}

// BuildApprovalBannerFor 为指定 ChatPane 渲染会话隔离的审批/问答横幅与非可见会话提示条。
func BuildApprovalBannerFor(a *state.App, h *Host, p theme.Palette, cp *state.ChatPane) {
	(&view{App: a, host: h.orEmpty()}).buildApprovalBannerFor(p, cp)
}
func BuildPlanApprovalCard(a *state.App, h *Host, pa *state.PendingApproval, extraCount int, p theme.Palette) {
	BuildPlanApprovalCardFor(a, h, a.ActivePane(), pa, extraCount, p)
}

// BuildPlanApprovalCardFor 在指定 ChatPane 的消息流末尾渲染带焦点门控与分屏宽度自适应的计划审批卡。
func BuildPlanApprovalCardFor(a *state.App, h *Host, cp *state.ChatPane, pa *state.PendingApproval, extraCount int, p theme.Palette) {
	v, readExtra := &view{App: a, host: h.orEmpty()}, func() int { return extraCount }
	if v.tryBuildPluginRequestCard(cp, pa, "", readExtra, false, p) {
		return
	}
	v.buildPlanApprovalCardFor(cp, pa, readExtra, true, p)
}
func PendingPlanApprovalForSession(a *state.App, sessionID string) (*state.PendingApproval, int) {
	return (&view{App: a}).pendingPlanApprovalForSession(sessionID)
}
func BuildFullAccessConfirmDialog(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildFullAccessConfirmDialog(p)
}
func BuildPermissionMenu(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildPermissionMenu(p)
}
func BuildPermissionTrigger(a *state.App, h *Host, p theme.Palette, iconOnly bool) {
	(&view{App: a, host: h.orEmpty()}).buildPermissionTriggerFor(p, iconOnly, a.ActivePane())
}

// BuildPermissionTriggerFor 为指定 ChatPane 渲染按会话工作区生效的权限模式切换触发器。
func BuildPermissionTriggerFor(a *state.App, h *Host, p theme.Palette, iconOnly bool, cp *state.ChatPane) {
	(&view{App: a, host: h.orEmpty()}).buildPermissionTriggerFor(p, iconOnly, cp)
}
func BuildToolGroup(a *state.App, h *Host, sv *state.SessionView, groupKey string, members []state.ToolGroupMember, tailLive bool, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildToolGroupFor(sv, a.ActivePane(), groupKey, members, tailLive, p)
}

// BuildToolGroupFor 为指定 ChatPane 与会话视图渲染工具调用聚合分组。
func BuildToolGroupFor(a *state.App, h *Host, sv *state.SessionView, cp *state.ChatPane, groupKey string, members []state.ToolGroupMember, tailLive bool, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildToolGroupFor(sv, cp, groupKey, members, tailLive, p)
}

// BuildToolGroupLive 为流式追加成员的工具组挂载 Retained 响应式分组视图，保持入场、换句与行露出动画连续。
func BuildToolGroupLive(a *state.App, h *Host, sv *state.SessionView, groupKey string, readMembers func() []state.ToolGroupMember, readTailLive func() bool, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildToolGroupReactive(sv, a.ActivePane(), groupKey, readMembers, readTailLive, p)
}

// BuildToolGroupForLive 为指定 ChatPane 挂载 Retained 响应式工具聚合分组视图。
func BuildToolGroupForLive(a *state.App, h *Host, sv *state.SessionView, cp *state.ChatPane, groupKey string, readMembers func() []state.ToolGroupMember, readTailLive func() bool, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildToolGroupReactive(sv, cp, groupKey, readMembers, readTailLive, p)
}
func CancelApproval(a *state.App, id string) { (&view{App: a}).cancelApproval(id) }
func EnqueueApproval(a *state.App, req agent.ApprovalRequest, respCh chan agent.ApprovalDecision, expiresAt time.Time) {
	(&view{App: a}).enqueueApproval(req, respCh, expiresAt)
}
func HasPendingApprovalForCall(a *state.App, callID string) bool {
	return (&view{App: a}).hasPendingApprovalForCall(callID)
}
func HasPendingApprovalForCurrent(a *state.App) bool {
	return (&view{App: a}).hasPendingApprovalForCurrent()
}
func HasPendingApprovalForSession(a *state.App, sessionID string) bool {
	return (&view{App: a}).hasPendingApprovalForSession(sessionID)
}
func RequestPermissionModeChange(a *state.App, h *Host, mode agent.PermissionMode) {
	(&view{App: a, host: h.orEmpty()}).requestPermissionModeChange(mode)
}
func ResolveApproval(a *state.App, id string, dec agent.ApprovalDecision) {
	(&view{App: a}).resolveApproval(id, dec)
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

func (a *view) renderToolMetaKVCard(itemKey string, rows []detailKVRow, p theme.Palette) {
	ui.Column().Key(itemKey+"-meta").Style(
		s.Width(s.Fill), s.Padding(7, 10), s.Gap(4), s.Radius(p.RBtn),
		s.Background(p.Shell), s.BorderWidth(1), s.BorderColor(p.LineSoft),
	).Children(func() {
		for _, r := range rows {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
				ui.Text(r.label).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.Width(68), s.NoShrink(true))
				attrs := []s.Attr{s.FontSize(12), s.LineHeight(1.45), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0)}
				if r.kind == "code" || r.kind == "path" {
					attrs = append(attrs, s.Font(a.ResolvedCodeFont()))
				}
				ui.Text(r.value).Style(attrs...).Selectable()
			})
		}
	})
}

// isProtectedRequestCard 复用核心权威判定 agent.IsProtectedApproval，拦截提权审批与写入 Plume DataDir 的高敏审批，严禁交由外部 request_card 插件呈现。
func isProtectedRequestCard(a *state.App, pa *state.PendingApproval) bool {
	if pa == nil || pa.Req.IsEscalation {
		return true
	}
	if pa.Kind == statewf.RequestKindOffer {
		return false
	}
	var scope workspace.Scope
	if a != nil {
		sid := pa.Req.SessionID
		if sid == "" {
			sid = a.CurrentID
		}
		scope.CWD = a.SessionCWD(sid)
		if proj := a.ProjectForSession(sid); proj != nil {
			scope.ExtraRoots = proj.ExtraFolders()
		}
		scope.DataDir = a.DataDir
	}
	isEsc, isDataDir := agent.IsProtectedApproval(scope, pa.Req)
	return isEsc || isDataDir
}

func (a *view) baseRequestCardReq(cp *state.ChatPane, pa *state.PendingApproval) stateplugins.RequestCardReq {
	sid, paneID, kind := pa.Req.SessionID, "", "approval"
	if sid == "" {
		sid = paneSessionID(a.App, cp)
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
	if a == nil || a.RT == nil || a.RT.Plugins == nil || isProtectedRequestCard(a.App, pa) {
		return false
	}
	_ = a.Signals.Watch(kit.DomainPlugins)
	return a.RT.Plugins.FindRequestCardContributor(a.baseRequestCardReq(cp, pa)) != nil
}

func (a *view) tryBuildPluginRequestCard(cp *state.ChatPane, pa *state.PendingApproval, srcLabel string, readExtra func() int, hostManagedMotion bool, p theme.Palette) bool {
	if a == nil || a.RT == nil || a.RT.Plugins == nil || isProtectedRequestCard(a.App, pa) {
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
		obj := map[string]any{"reason": pa.Req.Reason, "detail": pa.Req.Detail, "diffPath": pa.Req.DiffPath, "subject": pa.Req.Subject, "allowAlways": pa.Req.AllowAlways && !a.IsStewardActiveNow()}
		if len(pa.Req.ToolInput) > 0 && json.Valid(pa.Req.ToolInput) {
			obj["toolInput"] = pa.Req.ToolInput
		}
		req.Payload, _ = json.Marshal(obj)
	}
	if readExtra != nil {
		req.ExtraCount = ui.Untrack(readExtra)
	}
	req.ExtraCountReader, req.ExpiresAt, req.BuildFallback, req.HostManagedMotion = readExtra, pa.ExpiresAt, func() {}, hostManagedMotion
	req.Popout, req.WindowID, req.NewWebView = state.ResolveSessionWebViewTarget(a.App, cp)
	rc := a.RT.Plugins.FindRequestCardContributor(req)
	if rc == nil {
		return false
	}
	rendered, wrapAttrs := false, []s.Attr{s.Width(s.Fill)}
	if srcLabel != "" {
		wrapAttrs = append(wrapAttrs, s.Gap(4))
	}
	wrap := ui.Column().Key(paneScopedKey(cp, "plugin-reqcard-"+pa.Req.ID)).Style(wrapAttrs...)
	wrap.Children(func() {
		if srcLabel != "" {
			buildApprovalSourceBadge(paneScopedKey(cp, "approval-src-"+pa.Req.ID), srcLabel, p)
		}
		rendered = rc.BuildRequestCard(p, req)
	})
	if rendered && !hostManagedMotion {
		p.Motion(wrap, anim.FloatCardTransition(a.ReduceMotion() || p.Reduced))
	} else if !rendered && srcLabel != "" {
		wrap.Style(s.Height(0), s.Overflow(s.Clip))
	}
	return rendered
}

// formatSubagentToolLabel 格式化子任务与协作会话工具（stop_subagent / yield / spawn_session / hand_off_to_session / dismiss_task / archive_session）标签。
func formatSubagentToolLabel(tc *state.ToolCallEntry, running, zh bool) (ToolCallLabel, bool) {
	if tc == nil {
		return ToolCallLabel{}, false
	}
	raw := tc.EffectiveInput()
	switch tc.Name {
	case "spawn_session":
		return ToolCallLabel{Verb: pickBiLabel(zh, "建议新会话", "Suggesting a chat"), Subject: strings.TrimSpace(ExtractToolJSONString(raw, "title"))}, true
	case "hand_off_to_session":
		return ToolCallLabel{Verb: pickBiLabel(zh, "移交给新会话", "Handed off to a new chat"), Subject: strings.TrimSpace(ExtractToolJSONString(raw, "title"))}, true
	case "dismiss_task":
		return ToolCallLabel{Verb: pickBiLabel(zh, "撤回建议", "Withdrew a suggestion")}, true
	case "archive_session":
		return ToolCallLabel{Verb: pickBiLabel(zh, "归档会话", "Archived the chat")}, true
	case "stop_subagent":
		verb := pickBiLabel(zh, "停止子任务", "Stopped a subtask")
		if running {
			verb = pickBiLabel(zh, "正在停止子任务", "Stopping a subtask")
		}
		subj := strings.TrimSpace(ExtractToolJSONString(tc.Details, "description"))
		if subj == "" {
			if ag := strings.TrimSpace(ExtractToolJSONString(tc.Details, "agent")); ag != "" {
				subj = "@" + ag
			}
		}
		return ToolCallLabel{Verb: verb, Subject: subj}, true
	case "yield":
		verb := pickBiLabel(zh, "提交结果", "Submitted result")
		if running {
			verb = pickBiLabel(zh, "正在提交结果", "Submitting result")
		}
		return ToolCallLabel{Verb: verb}, true
	default:
		return ToolCallLabel{}, false
	}
}

func pickBiLabel(zh bool, zhText, enText string) string {
	if zh {
		return zhText
	}
	return enText
}

type askCardDraft struct {
	ownerCtx   *ui.Context
	selected   map[int]bool
	customOn   bool
	customText string
}

func (h *Host) askDraft(c *ui.Context, reqID string, ap *statewf.AskUserPayload) *askCardDraft {
	if h.askDrafts == nil {
		h.askDrafts = map[string]*askCardDraft{}
	}
	if d, ok := h.askDrafts[reqID]; ok && d.ownerCtx == c {
		return d
	}
	sel := map[int]bool{}
	if ap.DefaultOptionIndex != nil && *ap.DefaultOptionIndex >= 0 && *ap.DefaultOptionIndex < len(ap.Options) {
		sel[*ap.DefaultOptionIndex] = true
	}
	h.askDrafts[reqID] = &askCardDraft{ownerCtx: c, selected: sel, customOn: len(ap.Options) == 0 && ap.AllowCustomInput}
	return h.askDrafts[reqID]
}
