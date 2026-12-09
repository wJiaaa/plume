// adapter_slots.go 实现 ExternalUIAdapter 面向桌面壳层的交互 Contributor 扩展槽：
// PanelTabMetaProvider、PanelTabCloseGuard、LinkOpenerContributor、DeleteNoteContributor、
// ChatCard/Selection/Queue/Cmd+K，并将静态槽位点击统一路由至 ui.rpc "slot.invoke"。
package pluginui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

const (
	panelCloseGuardTimeout = 300 * time.Millisecond
	linkOpenerRPCTimeout   = 500 * time.Millisecond
	deleteNoteRPCTimeout   = 300 * time.Millisecond
)

// PanelTabMeta 返回外部插件通过 setTitle/setUnread 设置的面板动态标题与未读红点。
func (a *ExternalUIAdapter) PanelTabMeta(tabID int, kind string, _ locales.Messages) (stateplugins.PanelTabMeta, bool) {
	if a == nil || a.cfg.Manager == nil || !strings.HasPrefix(kind, externalSlotPrefix) {
		return stateplugins.PanelTabMeta{}, false
	}
	meta, ok := a.cfg.Manager.PanelMeta(tabID, kind)
	if !ok || (!meta.HasTitle && !meta.HasUnread) {
		return stateplugins.PanelTabMeta{}, false
	}
	return stateplugins.PanelTabMeta{Title: meta.Title, Unread: meta.Unread}, true
}

// InterceptClosePanelTab 向运行中的外部插件面板触发 ui.rpc "panel.beforeClose"，按其返回决定拦截或放行关闭。
func (a *ExternalUIAdapter) InterceptClosePanelTab(tabID int, kind string, confirmClose func()) bool {
	if a == nil || a.cfg.Manager == nil || !a.cfg.Manager.HasRuntime() || !strings.HasPrefix(kind, externalSlotPrefix) {
		return false
	}
	e, ok := a.findSlot(pluginapi.UISlotPanel, kind)
	if !ok {
		return false
	}
	sid := panelSurfaceID(kind, tabID, e.Slot.MultiInstance)
	if _, active := a.cfg.Manager.Instance(sid); !active {
		return false
	}
	args, err := marshalRaw(map[string]any{"tabId": tabID, "kind": kind, "surfaceId": sid})
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), panelCloseGuardTimeout)
	defer cancel()
	resp, rpcErr := a.cfg.Manager.InvokeUIRPCSync(ctx, e.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: sid, Method: "panel.beforeClose", Args: args,
	})
	if rpcErr != nil {
		return false
	}
	var res struct {
		PreventClose bool   `json:"preventClose"`
		Cancel       bool   `json:"cancel"`
		Allow        *bool  `json:"allow"`
		Message      string `json:"message"`
		Reason       string `json:"reason"`
	}
	if len(bytes.TrimSpace(resp.Result)) == 0 || json.Unmarshal(resp.Result, &res) != nil {
		return false
	}
	if !res.PreventClose && !res.Cancel && (res.Allow == nil || *res.Allow) {
		return false
	}
	a.closePrompt.Store(&panelClosePrompt{
		pluginID: e.PluginID, surfaceID: sid, tabID: tabID, kind: kind,
		title:        firstNonEmptyStr(e.Slot.Title, e.DisplayName, e.PluginID),
		message:      firstNonEmptyStr(res.Message, res.Reason, "该插件面板存在未保存更改，确认关闭吗？"),
		confirmClose: confirmClose,
	})
	a.promptNotif.Notify()
	a.cfg.Manager.DispatchHTMLEvent(e.PluginID, sid, "beforeClose", map[string]any{"tabId": tabID, "surfaceId": sid})
	return true
}

// BuildPanelTabOverlay 挂载外部插件面板关闭守卫的响应式原生确认对话框，遵循主题四红线与暗幕防误关契约。
func (a *ExternalUIAdapter) BuildPanelTabOverlay(_ locales.Messages) {
	if a == nil {
		return
	}
	ver := ui.NewSignal(a.promptNotif.Version())
	ui.OnCleanup(a.promptNotif.Watch(ui.Current(), func() { ver.Set(a.promptNotif.Version()) }))
	ui.DynamicOn(ver.Get, func(uint64) {
		if prompt := a.closePrompt.Load(); prompt != nil {
			a.renderPanelCloseOverlay(prompt)
		}
	})
}

func (a *ExternalUIAdapter) renderPanelCloseOverlay(prompt *panelClosePrompt) {
	winSize, r := ui.Current().Size(), theme.Reader()
	reducedFn := theme.ReducedOf(r)
	dismiss := func() {
		if a.closePrompt.CompareAndSwap(prompt, nil) {
			a.promptNotif.Notify()
		}
	}
	ui.Overlay(func() {
		backdrop := ui.Box().Key("ext-panel-close-backdrop").Style(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Background(s.RGBA(0, 0, 0, theme.Lerp(0.40, 0.50, cur.DarkMix))), theme.DialogBackdropAttr(cur.Reduced))
			}),
		)
		backdrop.OnPress(func(down bool) {
			if down {
				dismiss()
			}
		})
		ui.Box().Key("ext-panel-close-host").Style(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.Align(s.Center), s.Justify(s.Center),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr { return theme.DialogBackdropAttr(cur.Reduced) }),
		).PassThrough(true).Children(func() {
			card := ui.Column().Key("ext-panel-close-dialog").Style(
				s.Width(func() s.Length { return s.Px(min(float32(380), max(float32(280), winSize.Get().Width-32))) }),
				s.MaxHeight(func() s.Length { return s.Px(max(float32(180), winSize.Get().Height-32)) }),
				s.Padding(theme.Space16), s.Gap(theme.Space12), s.BorderWidth(1), s.Overflow(s.Clip),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RDialog), s.Background(cur.Float), s.BorderColor(cur.LineFloat), theme.DialogShadowAttr(cur.DarkMix))
				}),
			).Modal().Role(ui.RoleDialog).Label(prompt.title)
			theme.AttachDialogEnterScale(card, ui.Untrack(reducedFn))
			card.OverlayShortcut(0, ui.KeyEscape, dismiss)
			card.Children(func() {
				ui.Text(prompt.title).Style(s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightSemibold), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })))
				ui.Text(prompt.message).Style(s.FontSize(theme.FontControl), s.LineHeight(1.45), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })))
				ui.Row().Key("ext-panel-close-actions").Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					buildCloseDialogBtn(r, "ext-panel-close-cancel", "取消", false, dismiss)
					buildCloseDialogBtn(r, "ext-panel-close-confirm", "仍然关闭", true, func() {
						dismiss()
						if prompt.confirmClose != nil {
							prompt.confirmClose()
						}
					})
				})
			})
		})
	})
}

func buildCloseDialogBtn(r ui.Reader[theme.Palette], key, label string, danger bool, onClick func()) {
	weight := theme.WeightRegular
	if danger {
		weight = theme.WeightMedium
	}
	btn := ui.ButtonBase().Key(key).Style(
		s.Height(theme.HeightDefault), s.Padding(0, theme.Space12), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			if danger {
				return s.Of(s.Radius(cur.RBtn), s.Background(cur.Danger), s.Hover(s.Background(cur.Danger.Mix(s.RGB(0, 0, 0), 0.12))))
			}
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.Hover(s.Background(cur.CardHover)), s.BorderWidth(1), s.BorderColor(cur.LineSoft))
		}),
		theme.HoverOf(r),
	).Label(label)
	btn.Children(func() {
		ui.Text(label).Style(s.FontSize(theme.FontControl), s.FontWeight(weight), s.SingleLine(true), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
			if danger {
				return cur.OnAccent
			}
			return cur.Ink
		})))
	})
	btn.OnClick(onClick)
}

// OpenLink 将非强制外链路由至声明了 link_opener 槽位的外部插件（forceExternal 为真时始终让渡系统浏览器以防循环）。
func (a *ExternalUIAdapter) OpenLink(rawURL, sessionID string, forceExternal bool) (bool, error) {
	if forceExternal || a == nil || a.cfg.Manager == nil || !a.cfg.Manager.HasRuntime() {
		return false, nil
	}
	entries := a.slotsByKind(pluginapi.UISlotLinkOpener, "")
	args, err := marshalRaw(map[string]any{"url": rawURL, "sessionId": sessionID, "forceExternal": false})
	if len(entries) == 0 || err != nil {
		return false, nil
	}
	for _, e := range entries {
		ctx, cancel := context.WithTimeout(context.Background(), linkOpenerRPCTimeout)
		resp, rpcErr := a.cfg.Manager.InvokeUIRPCSync(ctx, e.PluginID, pluginapi.UIRPCRequest{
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

// SessionDeleteNote 汇总外部插件通过 delete_note 原生轻槽位或静态声明贡献的会话删除风险提示。
func (a *ExternalUIAdapter) SessionDeleteNote(sessionID string) (stateplugins.SessionDeleteNote, bool) {
	if a == nil {
		return stateplugins.SessionDeleteNote{}, false
	}
	for _, surf := range a.nativeSurfacesBySlot(uischema.SlotDeleteNote, "") {
		title, detail := firstNonEmptyStr(surf.Document.Title, surf.OwnerName, surf.Owner), firstNonEmptyStr(surf.Document.Subtitle, firstNodeSummaryText(surf.Document.Nodes))
		if title != "" || detail != "" {
			return stateplugins.SessionDeleteNote{PluginID: surf.Owner, Title: title, Detail: detail}, true
		}
	}
	entries := a.slotsByKind(pluginapi.UISlotDeleteNote, "")
	args, err := marshalRaw(map[string]any{"sessionId": sessionID})
	if len(entries) == 0 || a.cfg.Manager == nil || !a.cfg.Manager.HasRuntime() || err != nil {
		return stateplugins.SessionDeleteNote{}, false
	}
	for _, e := range entries {
		ctx, cancel := context.WithTimeout(context.Background(), deleteNoteRPCTimeout)
		resp, rpcErr := a.cfg.Manager.InvokeUIRPCSync(ctx, e.PluginID, pluginapi.UIRPCRequest{
			SurfaceID: e.Slot.ID, Method: "session.deleteNote", SessionID: sessionID, Args: args,
		})
		cancel()
		var res struct {
			Show        bool     `json:"show"`
			Title       string   `json:"title"`
			Detail      string   `json:"detail"`
			Branch      string   `json:"branch"`
			Uncommitted []string `json:"uncommitted"`
			Unmerged    int      `json:"unmerged"`
		}
		if rpcErr == nil && len(bytes.TrimSpace(resp.Result)) > 0 && json.Unmarshal(resp.Result, &res) == nil &&
			(res.Show || res.Title != "" || res.Detail != "" || len(res.Uncommitted) > 0 || res.Unmerged > 0) {
			return stateplugins.SessionDeleteNote{
				PluginID: e.PluginID, Title: firstNonEmptyStr(res.Title, e.Slot.Title, e.DisplayName, e.PluginID),
				Detail: res.Detail, Branch: res.Branch, Uncommitted: res.Uncommitted, Unmerged: res.Unmerged,
			}, true
		}
	}
	return stateplugins.SessionDeleteNote{}, false
}

// MatchToolCard 报告是否有外部插件声明接管目标工具调用卡片。
func (a *ExternalUIAdapter) MatchToolCard(req stateplugins.ToolCardReq) bool {
	_, ok := a.matchToolCard(req.ToolName)
	return ok
}

// BuildToolCard 渲染外部插件自定义工具调用 HTML 卡片，将 Input/Result/Details/Status 透传给 MountUI，挂载失败回退 BuildFallback。
func (a *ExternalUIAdapter) BuildToolCard(_ locales.Messages, req stateplugins.ToolCardReq) {
	e, ok := a.matchToolCard(req.ToolName)
	if !ok {
		if req.BuildFallback != nil {
			req.BuildFallback()
		}
		return
	}
	sid := fmt.Sprintf("%s:%s", externalSlotKey(e.PluginID, e.Slot.ID), req.CallID)
	a.mountExtraHTML(e, sid, uischema.SlotToolCard, req.SessionID, "", req.Popout, req.WindowID, req.NewWebView,
		buildToolCardContext(req), req.Width, 0, defaultCardHeight, req.BuildFallback)
}

// MatchDeliveryRow 报告是否有外部插件声明接管后台投递行。
func (a *ExternalUIAdapter) MatchDeliveryRow(_ stateplugins.DeliveryRowReq) bool {
	return len(a.slotsByKind(pluginapi.UISlotAgentDelivery, "")) > 0
}

// BuildDeliveryRow 渲染外部插件自定义后台投递 HTML 卡片并透传初始上下文载荷。
func (a *ExternalUIAdapter) BuildDeliveryRow(_ locales.Messages, req stateplugins.DeliveryRowReq) {
	if entries := a.slotsByKind(pluginapi.UISlotAgentDelivery, ""); len(entries) > 0 {
		e := entries[0]
		sid := fmt.Sprintf("%s:%s:%d", externalSlotKey(e.PluginID, e.Slot.ID), req.SessionID, req.MessageSeq)
		a.mountExtraHTML(e, sid, uischema.SlotAgentDelivery, req.SessionID, "", false, "", nil,
			buildDeliveryRowContext(req), req.Width, 0, defaultCardHeight, nil)
	}
}

// SelectionActions 返回外部插件声明的划选悬浮动作按钮，点击经 ui.rpc "slot.invoke" 路由。
func (a *ExternalUIAdapter) SelectionActions(req stateplugins.SelectionActionReq, _ locales.Messages) (out []stateplugins.SelectionActionItem) {
	for _, e := range a.slotsByKind(pluginapi.UISlotQuoteAction, "") {
		entry, t := e, firstNonEmptyStr(e.Slot.Title, e.Slot.ID)
		out = append(out, stateplugins.SelectionActionItem{
			Key: externalSlotKey(entry.PluginID, entry.Slot.ID), Label: t, Tooltip: t, Icon: resolveSlotIcon(entry.Slot.Icon),
			OnClick: func() {
				a.fireAction(entry, "quote", req.SessionID, map[string]any{"text": req.SelectedText})
			},
		})
	}
	return out
}

// QueueActions 返回外部插件声明的排队条扩展动作，点击经 ui.rpc "slot.invoke" 路由。
func (a *ExternalUIAdapter) QueueActions(req stateplugins.QueueActionReq, _ locales.Messages) (out []stateplugins.QueueActionItem) {
	for _, e := range a.slotsByKind(pluginapi.UISlotQueueAction, "") {
		entry := e
		out = append(out, stateplugins.QueueActionItem{
			Key: externalSlotKey(entry.PluginID, entry.Slot.ID), Label: firstNonEmptyStr(entry.Slot.Title, entry.Slot.ID), Icon: resolveSlotIcon(entry.Slot.Icon),
			OnClick: func() {
				a.fireAction(entry, "queue", req.SessionID, map[string]any{"itemId": req.ItemID, "text": req.ItemText})
			},
		})
	}
	return out
}

// CmdKEntries 返回外部插件静态声明的可执行槽位 Cmd+K 入口，点击统一经 ui.rpc "slot.invoke" 路由而非伪造 Revision。
func (a *ExternalUIAdapter) CmdKEntries(sessionID string, _ locales.Messages) (out []stateplugins.PluginCmdKEntry) {
	kinds := []pluginapi.UISlotKind{pluginapi.UISlotComposerItem, pluginapi.UISlotSessionToolbar}
	if strings.TrimSpace(sessionID) != "" {
		kinds = append(kinds, pluginapi.UISlotSessionMenuItem)
	}
	for _, kind := range kinds {
		for _, e := range a.slotsByKind(kind, "") {
			entry, title := e, firstNonEmptyStr(e.Slot.Title, e.Slot.ID)
			out = append(out, stateplugins.PluginCmdKEntry{
				ID: "ext-slot:" + entry.PluginID + ":" + entry.Slot.ID, Group: firstNonEmptyStr(entry.DisplayName, entry.PluginID),
				Title: title, Subtitle: entry.PluginID, Keywords: []string{entry.Slot.ID, title, entry.PluginID, string(entry.Slot.Kind)},
				Icon: resolveSlotIcon(entry.Slot.Icon),
				Run:  func() { a.fireAction(entry, "cmdk", sessionID, nil) },
			})
		}
	}
	return out
}

func (a *ExternalUIAdapter) fireAction(e ExternalSlotEntry, actionID, sessionID string, payload map[string]any) {
	if a == nil {
		return
	}
	if a.cfg.Manager != nil && a.cfg.Manager.HasRuntime() {
		a.cfg.Manager.InvokeStaticSlot(e.PluginID, e.DisplayName, e.Slot.ID, e.Slot.Kind, actionID, sessionID, payload)
		return
	}
	if a.cfg.OnSlotAction != nil {
		a.cfg.OnSlotAction(e.PluginID, e.Slot.ID, actionID, sessionID, payload)
	}
}

func buildToolCardContext(req stateplugins.ToolCardReq) json.RawMessage {
	obj := map[string]any{
		"paneId": req.PaneID, "sessionId": req.SessionID, "callId": req.CallID, "toolName": req.ToolName,
		"status": req.Status, "summary": req.Summary, "result": req.Result, "partial": req.Partial,
		"liveOutput": req.LiveOutput, "pending": req.Pending, "done": req.Done, "isError": req.IsError, "durationMs": req.DurationMs,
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

func buildDeliveryRowContext(req stateplugins.DeliveryRowReq) json.RawMessage {
	obj := map[string]any{
		"paneId": req.PaneID, "sessionId": req.SessionID, "messageSeq": req.MessageSeq, "deliveryKind": req.DeliveryKind,
		"sourceSession": req.SourceSession, "targetSession": req.TargetSession, "toolCallId": req.ToolCallID,
		"status": req.Status, "summary": req.Summary, "body": req.Body,
	}
	if det := bytes.TrimSpace(req.Details); len(det) > 0 && json.Valid(det) {
		obj["details"] = json.RawMessage(det)
	}
	raw, _ := json.Marshal(obj)
	return raw
}

// DecorateSidebarRow 将外部插件按会话 ID 发布的 session_mark 文档（ID 为 "row:<sessionID>" 或 Subtitle 等于 sessionID）映射为侧栏行装饰。
func (a *ExternalUIAdapter) DecorateSidebarRow(req stateplugins.SidebarRowStyleReq, _ locales.Messages) stateplugins.SidebarRowDecoration {
	if req.SessionID == "" {
		return stateplugins.SidebarRowDecoration{}
	}
	for _, s := range a.nativeSurfacesBySlot(uischema.SlotSessionMark, "") {
		if s.Document.ID != "row:"+req.SessionID && strings.TrimSpace(s.Document.Subtitle) != req.SessionID {
			continue
		}
		return buildExternalSidebarRowDecoration(s.Document)
	}
	return stateplugins.SidebarRowDecoration{}
}
