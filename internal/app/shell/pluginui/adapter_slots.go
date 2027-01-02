// adapter_slots.go 实现 ExternalUIAdapter 面向各业务域窄 Host 槽位契约的预编译索引查询与渲染：
// 覆盖面板元数据、关闭守卫、外链打开、通用 session:// 归属深链聚焦、开始页目标导航、工具卡片、划选与 Cmd+K 动作，
// 并将静态槽位点击统一路由至 ui.rpc "slot.invoke"。
package pluginui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/app/shell/pluginui/tsxhost"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

const linkOpenerRPCTimeout = 500 * time.Millisecond

var panelCloseGuardTimeout = 1500 * time.Millisecond

// PanelTabMeta 返回外部插件通过 setTitle/setUnread 设置的面板动态标题与未读红点；多实例面板严格隔离专属键。
func (a *ExternalUIAdapter) PanelTabMeta(tabID int, kind string) (stateplugins.PanelTabMeta, bool) {
	if a == nil || a.cfg.Manager == nil || !strings.HasPrefix(kind, externalSlotPrefix) {
		return stateplugins.PanelTabMeta{}, false
	}
	e, found := a.findSlot(pluginapi.UISlotPanel, kind)
	meta, ok := a.cfg.Manager.PanelMetaFor(tabID, kind, found && e.Slot.MultiInstance)
	if !ok || (!meta.HasTitle && !meta.HasUnread) {
		return stateplugins.PanelTabMeta{}, false
	}
	return stateplugins.PanelTabMeta{Title: meta.Title, Unread: meta.Unread}, true
}

// InterceptClosePanelTab 向运行中的外部插件面板（同时覆盖 HTML、宿主原生实例及已切后台的活跃内置面板）
// 触发 ui.rpc "panel.beforeClose"，按其返回决定拦截或放行关闭，并自动推导面板归属窗口。
func (a *ExternalUIAdapter) InterceptClosePanelTab(tabID int, kind string, confirmClose func()) bool {
	return a.InterceptClosePanelTabInWindow(tabID, kind, "", confirmClose)
}

// InterceptClosePanelTabInWindow 触发外部插件面板关闭前守卫，并将待展示的关闭确认框绑定到指定归属窗口。
func (a *ExternalUIAdapter) InterceptClosePanelTabInWindow(tabID int, kind, windowID string, confirmClose func()) bool {
	if a == nil || a.cfg.Manager == nil || !a.cfg.Manager.HasRuntime() || !strings.HasPrefix(kind, externalSlotPrefix) {
		return false
	}
	e, ok := a.findSlot(pluginapi.UISlotPanel, kind)
	if !ok {
		return false
	}
	sid := htmlhost.PanelSurfaceID(kind, tabID, e.Slot.MultiInstance)
	instPluginID, _, _, active := a.cfg.Manager.ActiveSurfaceIdentity(sid)
	useActiveSurface := active && instPluginID == e.PluginID
	if !useActiveSurface {
		return false
	}
	ownerWinID := strings.TrimSpace(windowID)
	if ownerWinID == "" {
		if surfWin, isPopout, found := a.cfg.Manager.ActiveSurfaceWindowOwnership(sid); found {
			if surfWin != "" {
				ownerWinID = surfWin
			} else if isPopout {
				// 弹出窗表面缺失显式窗口 ID 时使用稳定占位 ID，防止误归属主窗。
				ownerWinID = fmt.Sprintf("popout:tab:%d", tabID)
			}
		}
	}
	if ownerWinID == "" {
		ownerWinID = a.currentOverlayWindowID()
	}
	// 运行态将 panel.beforeClose 卸载到后台协程，避免插件内部回查宿主能力（如 sessions.read/get -> LiveStatuses）与 UI 线程互等死锁。
	normWinID := htmlhost.NormalizeModalWindowID(ownerWinID)
	if a.cfg.RunAsyncUI != nil {
		key := closeCheckKey{tabID: tabID, kind: kind}
		tok, acquired := a.beginCloseCheck(key, normWinID)
		if !acquired {
			return true
		}
		if a.cfg.RunAsyncUI(func() func() {
			prompt, outcome, checkErr := a.runPanelBeforeCloseCheck(e, tabID, kind, sid, normWinID, useActiveSurface)
			return func() {
				if !a.finishCloseCheck(key, tok) {
					return
				}
				a.applyPanelCloseCheckOutcome(e, prompt, outcome, checkErr, confirmClose)
			}
		}) {
			return true
		}
		a.finishCloseCheck(key, tok)
	}
	prompt, outcome, checkErr := a.runPanelBeforeCloseCheck(e, tabID, kind, sid, normWinID, useActiveSurface)
	if outcome == panelCloseAllow {
		return false
	}
	a.applyPanelCloseCheckOutcome(e, prompt, outcome, checkErr, confirmClose)
	return true
}

// HasLinkOpener 报告当前是否存在已启用且声明了 link_opener 槽位的插件（无锁读预编译目录快照）。
func (a *ExternalUIAdapter) HasLinkOpener() bool {
	return a != nil && a.cfg.Manager != nil && a.cfg.Manager.HasRuntime() && len(a.slotsByKind(pluginapi.UISlotLinkOpener, "")) > 0
}

// OpenLink 将非强制外链路由至声明了 link_opener 槽位的外部插件（forceExternal 为真时始终让渡系统浏览器以防循环）。
func (a *ExternalUIAdapter) OpenLink(rawURL, sessionID string, forceExternal bool) (bool, error) {
	if forceExternal || a == nil || a.cfg.Manager == nil || !a.cfg.Manager.HasRuntime() {
		return false, nil
	}
	entries := a.slotsByKind(pluginapi.UISlotLinkOpener, "")
	args, err := htmlhost.MarshalRaw(map[string]any{"url": rawURL, "sessionId": sessionID, "forceExternal": false})
	if len(entries) == 0 || err != nil {
		return false, nil
	}
	for _, e := range entries {
		ctx, cancel := context.WithTimeout(context.Background(), linkOpenerRPCTimeout)
		resp, rpcErr := a.cfg.Manager.InvokeUIRPCSync(ctx, e.PluginID, "", 0, pluginapi.UIRPCRequest{
			SurfaceID: e.Slot.ID, Method: "link.open", SessionID: sessionID, Args: args,
		})
		cancel()
		var res struct {
			Handled bool   `json:"handled"`
			Error   string `json:"error"`
		}
		if rpcErr == nil && len(bytes.TrimSpace(resp.Result)) > 0 && json.Unmarshal(resp.Result, &res) == nil && res.Handled {
			if msg := strings.TrimSpace(res.Error); msg != "" {
				return true, errors.New(msg)
			}
			return true, nil
		}
	}
	return false, nil
}

// StartPaneTarget 描述开始页或快捷入口待解析与跳转的纯值目标。
type StartPaneTarget struct {
	PluginID  string
	SlotID    string
	PageID    string
	PanelKind string
	SessionID string
	Path      string
	URL       string
	ActionID  string
}

// StartPaneNavigator 封装开始页统一跳转的窄宿主回调，避免业务域横向依赖。
type StartPaneNavigator struct {
	OpenRailPage    func(pageID string)
	OpenPanelKind   func(kind string)
	OpenSession     func(sessionID string)
	OpenFilePreview func(path string)
	OpenURL         func(rawURL string)
	TriggerAction   func(pluginID, slotID, actionID string)
}

// ResolveStartPaneTarget 经预编译 page/panel 索引将 (PluginID, SlotID) 解析并补全规范 PageID 或 PanelKind，
// 同时兼容已是 ext:<pluginID>:<slotID> 格式的目标字段。
func (a *ExternalUIAdapter) ResolveStartPaneTarget(target StartPaneTarget) StartPaneTarget {
	out := StartPaneTarget{
		PluginID:  strings.TrimSpace(target.PluginID),
		SlotID:    strings.TrimSpace(target.SlotID),
		PageID:    strings.TrimSpace(target.PageID),
		PanelKind: strings.TrimSpace(target.PanelKind),
		SessionID: strings.TrimSpace(target.SessionID),
		Path:      strings.TrimSpace(target.Path),
		URL:       strings.TrimSpace(target.URL),
		ActionID:  strings.TrimSpace(target.ActionID),
	}
	snap := a.catalogSnapshot()
	if snap == nil {
		return out
	}

	if out.PageID != "" {
		cand := out.PageID
		if !strings.HasPrefix(cand, externalSlotPrefix) && out.PluginID != "" {
			cand = externalSlotKey(out.PluginID, cand)
		}
		if e, ok := snap.byKey[pluginapi.UISlotPage][cand]; ok {
			out.PageID = cand
			if out.PluginID == "" {
				out.PluginID = e.PluginID
			}
			if out.SlotID == "" {
				out.SlotID = e.Slot.ID
			}
		}
	}

	if out.PanelKind != "" {
		cand := out.PanelKind
		if !strings.HasPrefix(cand, externalSlotPrefix) && out.PluginID != "" {
			cand = externalSlotKey(out.PluginID, cand)
		}
		if e, ok := snap.byKey[pluginapi.UISlotPanel][cand]; ok {
			out.PanelKind = cand
			if out.PluginID == "" {
				out.PluginID = e.PluginID
			}
			if out.SlotID == "" {
				out.SlotID = e.Slot.ID
			}
		}
	}

	if out.PageID == "" && out.PanelKind == "" && out.SlotID != "" {
		cand := ""
		if strings.HasPrefix(out.SlotID, externalSlotPrefix) {
			cand = out.SlotID
		} else if out.PluginID != "" {
			cand = externalSlotKey(out.PluginID, out.SlotID)
		}
		if cand != "" {
			if e, ok := snap.byKey[pluginapi.UISlotPage][cand]; ok {
				out.PageID = cand
				out.PluginID = e.PluginID
				out.SlotID = e.Slot.ID
			} else if e, ok := snap.byKey[pluginapi.UISlotPanel][cand]; ok {
				out.PanelKind = cand
				out.PluginID = e.PluginID
				out.SlotID = e.Slot.ID
			}
		}
	}
	return out
}

// NavigateStartPaneTarget 先经预编译槽位索引解析目标，再按既定优先级依次分发至可用导航回调；有路由命中返回 true。
func (a *ExternalUIAdapter) NavigateStartPaneTarget(target StartPaneTarget, nav StartPaneNavigator) bool {
	resolved := a.ResolveStartPaneTarget(target)
	switch {
	case resolved.PageID != "" && nav.OpenRailPage != nil:
		nav.OpenRailPage(resolved.PageID)
		return true
	case resolved.PanelKind != "" && nav.OpenPanelKind != nil:
		nav.OpenPanelKind(resolved.PanelKind)
		return true
	case resolved.SessionID != "" && nav.OpenSession != nil:
		nav.OpenSession(resolved.SessionID)
		return true
	case resolved.Path != "" && nav.OpenFilePreview != nil:
		nav.OpenFilePreview(resolved.Path)
		return true
	case resolved.URL != "" && nav.OpenURL != nil:
		nav.OpenURL(resolved.URL)
		return true
	case resolved.ActionID != "" && nav.TriggerAction != nil:
		nav.TriggerAction(resolved.PluginID, resolved.SlotID, resolved.ActionID)
		return true
	default:
		return false
	}
}

// HasToolCard 以 O(1) 预编译索引报告是否有外部插件声明接管目标工具调用卡片。
func (a *ExternalUIAdapter) HasToolCard(toolName string) bool {
	_, ok := a.matchToolCard(toolName)
	return ok
}

// MatchToolCard 报告是否有外部插件声明接管目标工具调用卡片。
func (a *ExternalUIAdapter) MatchToolCard(req stateplugins.ToolCardReq) bool {
	return a.HasToolCard(req.ToolName)
}

// BuildToolCard 渲染外部插件自定义工具调用卡片（按契约挂载 tsx/html 视图）。
func (a *ExternalUIAdapter) BuildToolCard(req stateplugins.ToolCardReq) {
	e, ok := a.matchToolCard(req.ToolName)
	if !ok {
		if req.BuildFallback != nil {
			req.BuildFallback()
		}
		return
	}
	sid := fmt.Sprintf("%s:%s", externalSlotKey(e.PluginID, e.Slot.ID), htmlhost.FirstNonEmptyStr(req.CallID, req.SessionID, "card"))
	initCtx := buildToolCardContext(req)
	winID := a.resolveWindowID(req.WindowID, req.Popout)
	a.mountExternalCardSlot(externalSlotMountReq{
		entry: e, surfaceID: sid, uiSlot: uischema.SlotToolCard, sessionID: req.SessionID,
		popout: req.Popout, windowID: winID, newWV: req.NewWebView, initCtx: initCtx,
		width: req.Width, fallbackH: defaultCardHeight, fallback: req.BuildFallback, trackBlock: req.TrackBlock,
	})
}

// OwnedSessionLinkPage 返回声明了 handlesOwnedSessionLinks 的插件独立页键（ext:<pluginID>:<slotID>）。
func (a *ExternalUIAdapter) OwnedSessionLinkPage(ownerPluginID string) (string, bool) {
	owner := strings.TrimSpace(ownerPluginID)
	if a == nil || owner == "" {
		return "", false
	}
	snap := a.catalogSnapshot()
	if snap == nil {
		return "", false
	}
	e, ok := snap.ownedSessionLinkPageByPlugin[owner]
	if !ok {
		return "", false
	}
	return externalSlotKey(e.PluginID, e.Slot.ID), true
}

// HandlesOwnedSessionLinks 报告指定归属插件当前是否已启用且声明接管其归属独立会话的 session:// 深链。
func (a *ExternalUIAdapter) HandlesOwnedSessionLinks(ownerPluginID string) bool {
	_, ok := a.OwnedSessionLinkPage(ownerPluginID)
	return ok
}

// FocusRailPageSession 将目标独立会话 ID 以通用契约（host.focus_session 实时事件或初始上下文 focusSessionId）
// 投递给声明了 handlesOwnedSessionLinks 的外部插件独立页（覆盖 TSX 与 HTML 渲染形态）。
func (a *ExternalUIAdapter) FocusRailPageSession(pageID, sessionID string) bool {
	pageID = strings.TrimSpace(pageID)
	sid := strings.TrimSpace(sessionID)
	if a == nil || pageID == "" || sid == "" {
		return false
	}
	e, ok := a.findSlot(pluginapi.UISlotPage, pageID)
	if !ok {
		return false
	}
	dispatched := false
	if raw, err := htmlhost.MarshalRaw(map[string]any{"focusSessionId": sid}); err == nil {
		dispatched = a.dispatchPageFocus(e, pageID, raw)
	}
	if dispatched {
		delete(a.pendingPageFocus, pageID)
		return true
	}
	if a.pendingPageFocus == nil {
		a.pendingPageFocus = make(map[string]string)
	}
	a.pendingPageFocus[pageID] = sid
	return true
}

func (a *ExternalUIAdapter) dispatchPageFocus(e ExternalSlotEntry, pageID string, raw json.RawMessage) bool {
	const focusEvent = "host.focus_session"
	// 因为页面已上屏后不会再读取初始上下文，所以 TSX 页即使仍在等待插件子进程启动，也必须直接投递，否则本次跳转会丢失。
	if ctrl := a.tsxHost.Load(); ctrl != nil && ctrl.EmitHostEventToSurface(e.PluginID, pageID, focusEvent, raw) {
		return true
	}
	if a.cfg.Manager == nil {
		return false
	}
	instPluginID, instGen, mountSeq, active := a.cfg.Manager.ActiveSurfaceIdentity(pageID)
	if !active || instPluginID != e.PluginID || mountSeq == 0 {
		return false
	}
	return a.cfg.Manager.DispatchHTMLPublishEvent(e.PluginID, instGen, pluginapi.UIPublishBody{
		SurfaceID: pageID, MountSeq: mountSeq, Event: focusEvent, Payload: raw,
	})
}

func (a *ExternalUIAdapter) consumePendingPageFocus(pageID string) string {
	if a == nil || len(a.pendingPageFocus) == 0 {
		return ""
	}
	sid := strings.TrimSpace(a.pendingPageFocus[pageID])
	delete(a.pendingPageFocus, pageID)
	return sid
}

func (a *ExternalUIAdapter) buildRailPageInitialContext(pageID, focusSessionID string, includeShown bool) json.RawMessage {
	sid := strings.TrimSpace(focusSessionID)
	hosted := includeShown && a.HasTSXRailPageHeader(pageID)
	if sid == "" && !hosted {
		if includeShown {
			return json.RawMessage(`{"shown":true}`)
		}
		return nil
	}
	obj := map[string]any{}
	if sid != "" {
		obj["focusSessionId"] = sid
	}
	if hosted {
		obj["hostedHeader"] = true
	}
	if includeShown {
		obj["shown"] = true
	}
	raw, _ := json.Marshal(obj)
	return raw
}

func (a *ExternalUIAdapter) clearPendingPageFocusForPlugin(pluginID string) {
	if a == nil || len(a.pendingPageFocus) == 0 {
		return
	}
	prefix := externalSlotPrefix + strings.TrimSpace(pluginID) + ":"
	for k := range a.pendingPageFocus {
		if strings.HasPrefix(k, prefix) {
			delete(a.pendingPageFocus, k)
		}
	}
}

// BuildRailPage 渲染目标外部插件独立主舞台页面（按契约挂载 tsx/html 视图），
// 并自动将待聚焦的独立会话 ID（focusSessionId）注入初始上下文。
func (a *ExternalUIAdapter) BuildRailPage(pageID string, width, height float32) {
	if e, ok := a.findSlot(pluginapi.UISlotPage, pageID); ok {
		winID := a.resolveWindowID("", false)
		focusSID := a.consumePendingPageFocus(pageID)
		if e.Slot.Presentation == pluginapi.PresentationTSX {
			tsxCtx := a.buildRailPageInitialContext(pageID, focusSID, true)
			if a.mountTSXSlot(e, pageID, uischema.SlotPage, a.cfg.Manager.CurrentSessionID(), winID, false, tsxCtx, true) {
				return
			}
		}
		desc := descriptorFromEntry(e, pageID, uischema.SlotPage, "")
		desc.WindowID = winID
		desc.InitialContext = a.buildRailPageInitialContext(pageID, focusSID, false)
		a.mountPane("ext-rail-page-"+pageID, desc, width, height)
	}
}

// SelectionActions 返回外部插件声明的划选悬浮动作按钮，点击经 ui.rpc "slot.invoke" 路由；子窗格阻断透传防止泄露。
func (a *ExternalUIAdapter) SelectionActions(req stateplugins.SelectionActionReq) (out []stateplugins.SelectionActionItem) {
	if req.IsChild {
		return nil
	}
	snap := a.catalogSnapshot()
	if snap == nil || snap.selectionSlotCount == 0 {
		return nil
	}
	for _, e := range snap.byKind[pluginapi.UISlotQuoteAction] {
		entry, t := e, htmlhost.FirstNonEmptyStr(e.Slot.Title, e.Slot.ID)
		payload := map[string]any{"text": req.SelectedText}
		if from := strings.TrimSpace(req.FromLabel); from != "" {
			payload["fromLabel"] = from
		}
		out = append(out, stateplugins.SelectionActionItem{
			Key: externalSlotKey(entry.PluginID, entry.Slot.ID), Label: t, Tooltip: t, Icon: icons.ByName(entry.Slot.Icon),
			OnClick: func() {
				a.fireAction(entry, "quote", req.SessionID, payload)
			},
		})
	}
	return out
}

// CmdKEntries 返回外部插件静态声明的可执行槽位 Cmd+K 入口，点击统一经 ui.rpc "slot.invoke" 路由而非伪造 Revision。
func (a *ExternalUIAdapter) CmdKEntries(sessionID string) (out []stateplugins.PluginCmdKEntry) {
	if a == nil {
		return nil
	}
	kinds := []pluginapi.UISlotKind{pluginapi.UISlotComposerItem, pluginapi.UISlotSessionToolbar}
	if strings.TrimSpace(sessionID) != "" {
		kinds = append(kinds, pluginapi.UISlotSessionMenuItem)
	}
	for _, kind := range kinds {
		for _, e := range a.slotsByKind(kind, "") {
			entry, title := e, htmlhost.FirstNonEmptyStr(e.Slot.Title, e.Slot.ID)
			out = append(out, stateplugins.PluginCmdKEntry{
				ID: "ext-slot:" + entry.PluginID + ":" + entry.Slot.ID, Group: htmlhost.FirstNonEmptyStr(entry.DisplayName, entry.PluginID),
				Title: title, Subtitle: entry.PluginID, Keywords: []string{entry.Slot.ID, title, entry.PluginID, string(entry.Slot.Kind)},
				Icon: icons.ByName(entry.Slot.Icon),
				Run:  func() { a.fireAction(entry, "cmdk", sessionID, nil) },
			})
		}
	}
	if a.cfg.OpenModalFn != nil {
		for _, e := range a.slotsByKind(pluginapi.UISlotModal, "") {
			entry, title := e, htmlhost.FirstNonEmptyStr(e.Slot.Title, e.DisplayName, e.Slot.ID)
			out = append(out, stateplugins.PluginCmdKEntry{
				ID: "ext-modal:" + entry.PluginID + ":" + entry.Slot.ID, Group: htmlhost.FirstNonEmptyStr(entry.DisplayName, entry.PluginID),
				Title: title, Subtitle: entry.PluginID, Keywords: []string{entry.Slot.ID, title, entry.DisplayName, entry.PluginID, "modal"},
				Icon: icons.ByName(entry.Slot.Icon),
				Run:  func() { a.cfg.OpenModalFn(entry.PluginID, entry.Slot.ID) },
			})
		}
	}
	return out
}

func (a *ExternalUIAdapter) fireAction(e ExternalSlotEntry, actionID, sessionID string, payload map[string]any) {
	if a == nil || a.cfg.Manager == nil || !a.cfg.Manager.HasRuntime() {
		return
	}
	// 发出静态槽位动作前按当前已启用目录重新核对来源、插件、槽位与动作白名单，禁止借空身份或陈旧闭包绕过检查。
	cur, ok := a.findSlot(e.Slot.Kind, externalSlotKey(e.PluginID, e.Slot.ID))
	if !ok || cur.PluginID != e.PluginID || cur.Origin != e.Origin || cur.Slot.ID != e.Slot.ID || cur.Slot.Kind != e.Slot.Kind {
		return
	}
	if !isAllowedStaticSlotAction(cur.Slot.Kind, actionID) {
		return
	}
	a.cfg.Manager.InvokeStaticSlot(cur.PluginID, cur.DisplayName, cur.Slot.ID, cur.Slot.Kind, actionID, sessionID, payload)
}

func isAllowedStaticSlotAction(kind pluginapi.UISlotKind, actionID string) bool {
	aid := strings.TrimSpace(actionID)
	switch kind {
	case pluginapi.UISlotQuoteAction:
		return aid == "quote"
	case pluginapi.UISlotSessionMenuItem:
		return aid == "click" || aid == "cmdk"
	case pluginapi.UISlotComposerItem, pluginapi.UISlotSessionToolbar:
		return aid == "cmdk" || aid == "click"
	case pluginapi.UISlotReplyAction:
		return aid == "cmdk" || aid == "click" || aid == "speak_text" || aid == "stop_speak"
	default:
		return false
	}
}

func buildToolCardContext(req stateplugins.ToolCardReq) json.RawMessage {
	obj := map[string]any{
		"paneId": req.PaneID, "sessionId": req.SessionID, "callId": req.CallID, "toolName": req.ToolName,
		"status": req.Status, "summary": req.Summary, "result": req.Result, "partial": req.Partial,
		"liveOutput": req.LiveOutput, "pending": req.Pending, "done": req.Done, "isError": req.IsError, "durationMs": req.DurationMs,
	}
	if !req.StartedAt.IsZero() {
		obj["startedAt"] = req.StartedAt.UnixMilli()
	}
	if in := bytes.TrimSpace(req.Input); len(in) > 0 && json.Valid(in) {
		obj["input"] = json.RawMessage(in)
	}
	if det := bytes.TrimSpace(req.Details); len(det) > 0 && json.Valid(det) {
		obj["details"] = json.RawMessage(det)
	}
	raw, _ := json.Marshal(obj)
	return raw
}

// BuildComposerItems 渲染左侧 composer_item 原生轻槽位（leading 或未指定停靠区，含休眠静态按钮回落）。
func (a *ExternalUIAdapter) BuildComposerItems(sessionID string) bool {
	return a.buildComposerItemsWithPlacement(sessionID, uischema.ComposerPlacementLeading)
}

// BuildTrailingComposerItems 渲染发送键左侧（trailing）的 composer_item 原生轻槽位（含休眠静态按钮回落）。
func (a *ExternalUIAdapter) BuildTrailingComposerItems(sessionID string) bool {
	return a.buildComposerItemsWithPlacement(sessionID, uischema.ComposerPlacementTrailing)
}

// BuildSessionToolbar 渲染 session_toolbar 原生轻槽位。
func (a *ExternalUIAdapter) BuildSessionToolbar(sessionID string) bool {
	return a.BuildNativeSlotForSession(uischema.SlotSessionToolbar, sessionID)
}

// BuildTurnFooter 渲染 turn_footer 原生轻槽位。
func (a *ExternalUIAdapter) BuildTurnFooter(_ string) bool {
	return a.BuildNativeSlot(uischema.SlotTurnFooter)
}

// BuildReplyActions 按会话作用域渲染 reply_action 原生轻槽位。
func (a *ExternalUIAdapter) BuildReplyActions(sessionID string) bool {
	return a.BuildNativeSlotForSession(uischema.SlotReplyAction, sessionID)
}

// OpenNativeModalForSession 打开目标插件声明的原生模态窗并透传触发来源会话 ID（分屏副窗格不串主会话）。
func (a *ExternalUIAdapter) OpenNativeModalForSession(pluginID, slotID, sessionID string) bool {
	return a != nil && a.nativeSlots != nil && a.nativeSlots.OpenModalForSession(pluginID, slotID, sessionID)
}

// ActiveNativeModalTarget 返回当前打开原生模态窗的插件、槽位与归属会话 ID。
func (a *ExternalUIAdapter) ActiveNativeModalTarget() (pluginID, slotID, sessionID string, ok bool) {
	if a == nil || a.nativeSlots == nil {
		return "", "", "", false
	}
	return a.nativeSlots.ActiveModalTarget()
}

// SettingsNavEntries 返回预编译只读的已启用外部插件设置左侧导航条目（按请求语言返回复用底层数组，已排序去重）；调用方不得修改返回切片。
func (a *ExternalUIAdapter) SettingsNavEntries(m locales.Messages) []stateplugins.SettingsNavEntry {
	surfSnap := a.surfaceSnapshot()
	if surfSnap == nil {
		return nil
	}
	list := surfSnap.settingsNavEntriesZh
	if pluginapi.NormalizeLocale(m.Locale()) == pluginapi.LocaleEn {
		list = surfSnap.settingsNavEntriesEn
	}
	if len(list) == 0 {
		return nil
	}
	return list
}

// BuildComposerHint 渲染 composer_hint 原生轻槽位。
func (a *ExternalUIAdapter) BuildComposerHint(sessionID string) bool {
	return a.BuildNativeSlotForSession(uischema.SlotComposerHint, sessionID)
}

// HasWelcomeLine 基于预编译槽位快照报告当前是否存在已发布或已声明 welcome_line 槽位的插件。
func (a *ExternalUIAdapter) HasWelcomeLine() bool {
	if a == nil {
		return false
	}
	if a.cfg.Surfaces != nil && a.cfg.Surfaces.HasSlot(uischema.SlotWelcomeLine) {
		return true
	}
	snap := a.catalogSnapshot()
	return snap != nil && snap.hasWelcomeSlot
}

// CurrentWelcomeLine 返回优先级最高的插件 welcome_line 文本，供欢迎页窄 Host 槽位渲染；
// 优先返回实时文档，进程休眠或冷启动时回落同日同语持久化缓存，未命中时返回 ("", false) 留占位并按需挂载。
func (a *ExternalUIAdapter) CurrentWelcomeLine(locale string) (string, bool) {
	surfaces := a.nativeSurfacesBySlot(uischema.SlotWelcomeLine, "")
	for _, surf := range surfaces {
		if surf.Document.Disabled {
			continue
		}
		if text := htmlhost.FirstNonEmptyStr(surf.Document.Title, surf.Document.Subtitle, firstNodeSummaryText(surf.Document.Nodes)); text != "" {
			return text, true
		}
	}
	if len(surfaces) > 0 || len(a.slotsByKind(pluginapi.UISlotWelcomeLine, "")) == 0 {
		return "", true
	}
	return a.cachedWelcomeLine(locale)
}

// RefreshWelcomeLine 按 (surfaceID, generation) 去重异步触发声明了 welcome_line 槽位的插件挂载。
func (a *ExternalUIAdapter) RefreshWelcomeLine(_ context.Context, _ string) {
	a.ensureNativeSlotsMounted(a.slotsByKind(pluginapi.UISlotWelcomeLine, ""), pluginapi.UISlotWelcomeLine)
}

// TSXRequestsOptions 等类型重导出外部 TSX 视图工作台原语、只读目录查询、面板作用域与页头栈配置，供主壳窄桥接接线使用。
type (
	TSXRequestsOptions        = tsxhost.RequestsOptions
	TSXTurnToolsOptions       = tsxhost.TurnToolsOptions
	TSXModelCatalogSnapshot   = tsxhost.ModelCatalogSnapshot
	TSXMarkdownOptions        = tsxhost.MarkdownOptions
	TSXHostModelInfo          = tsxhost.HostModelInfo
	TSXHostProjectInfo        = tsxhost.HostProjectInfo
	NativeTSXTerminalSpec     = tsxhost.NativeTerminalSpec
	TSXPanelScopeSpec         = tsxhost.PanelScopeSpec
	TSXPanelScopeProjectInput = tsxhost.PanelScopeProjectInput
	TSXPanelScopeSessionInput = tsxhost.PanelScopeSessionInput
	TSXPageHeaderStackSpec    = tsxhost.PageHeaderStackSpec
)

// BuildTSXTerminalTheme、BuildNativeTSXTerminalView、ValidateTSXSelectedPaths 与 BuildTSXPageHeaderStack 重导出给主壳复用。
var (
	BuildTSXTerminalTheme      = tsxhost.BuildTerminalTheme
	BuildNativeTSXTerminalView = tsxhost.BuildNativeTerminalView
	ValidateTSXSelectedPaths   = tsxhost.ValidateSelectedPaths
	BuildTSXPageHeaderStack    = tsxhost.BuildPageHeaderStack
)
