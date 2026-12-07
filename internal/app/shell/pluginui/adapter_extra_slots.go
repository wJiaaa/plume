// adapter_extra_slots.go 补齐设置页、环境分区、侧栏扩展、四类额外 HTML 槽位（request_card/code_block/document_viewer/conversation_card）
// 以及全部原生轻槽位（composer_item/composer_chip/composer_above/session_toolbar/turn_footer/reply_action/welcome_line/composer_hint/delete_note）。
package pluginui

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/state/environment"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// BuildSettingsBody 渲染全部已启用外部插件的 HTML 设置视图与原生轻设置表单；无声明时零输出。
func (a *ExternalUIAdapter) BuildSettingsBody(c *ui.Context, p theme.Palette, _ locales.Messages) {
	a.BuildPluginSettingsBody(c, p, "")
}

// HasPluginSettings 报告目标外部插件是否声明了 HTML 设置槽位、原生设置槽位或已发布原生轻设置表单。
func (a *ExternalUIAdapter) HasPluginSettings(pluginID string) bool {
	return len(a.slotsByKind(pluginapi.UISlotSettings, pluginID)) > 0 ||
		len(a.slotsByKind(pluginapi.UISlotNativeSettings, pluginID)) > 0 ||
		len(a.nativeSurfacesBySlot(uischema.SlotNativeSettings, pluginID)) > 0
}

// BuildPluginSettingsBody 渲染指定外部插件（pluginID 为空则全部）的 HTML 设置页与原生轻设置表单。
func (a *ExternalUIAdapter) BuildPluginSettingsBody(c *ui.Context, p theme.Palette, pluginID string) {
	htmlSlots := a.slotsByKind(pluginapi.UISlotSettings, pluginID)
	nativeSlots := a.slotsByKind(pluginapi.UISlotNativeSettings, pluginID)
	nativeDocs := a.nativeSurfacesBySlot(uischema.SlotNativeSettings, pluginID)
	if c == nil || (len(htmlSlots) == 0 && len(nativeSlots) == 0 && len(nativeDocs) == 0) {
		return
	}
	a.ensureNativeSettingsMounted(nativeSlots)
	ui.Column(c.Key("ext-settings-" + pluginID)).FillWidth().Gap(theme.Space12).Children(func() {
		a.renderNativeSettingsSection(c, p, pluginID, nativeSlots, nativeDocs)
		for _, e := range htmlSlots {
			sid := externalSlotKey(e.PluginID, e.Slot.ID)
			a.BuildHTMLSurface(c, p, descriptorFromEntry(e, sid, uischema.SlotSettings, ""), 0, a.cfg.Manager.SurfaceHeight(sid, defaultSettingsHeight))
		}
	})
}

// EnvironmentSections 将外部插件发布的 env_section 原生快照映射为环境卡片标准分区列表。
func (a *ExternalUIAdapter) EnvironmentSections(_ stateplugins.EnvironmentSectionReq, _ locales.Messages) (out []environment.SectionSnapshot) {
	for _, s := range a.nativeSurfacesBySlot(uischema.SlotEnvSection, "") {
		surf, place := s, cmp.Or(envPositionMap[s.Document.EffectivePosition()], environment.PlaceBackground)
		out = append(out, environment.SectionSnapshot{
			ID: environment.SectionID(externalSlotKey(surf.Owner, surf.Document.ID)), Place: place,
			Order: surf.Document.Priority, Label: firstNonEmptyStr(surf.Document.Title, surf.OwnerName, surf.Owner),
			HasContent: len(surf.Document.Nodes) > 0 || strings.TrimSpace(surf.Document.Subtitle) != "",
			Render: func(c *ui.Context, p theme.Palette) {
				if a.cfg.Surfaces != nil {
					a.cfg.Surfaces.BuildSurfaceCard(c, p, surf)
				}
			},
		})
	}
	return out
}

// SessionBadges 返回外部插件通过 session_mark 轻槽位发布的会话角标（row:<sessionID> 交由 DecorateSidebarRow 渲染）。
func (a *ExternalUIAdapter) SessionBadges(_ stateplugins.SidebarSessionReq, p theme.Palette, _ locales.Messages) (out []stateplugins.SidebarBadge) {
	for _, s := range a.nativeSurfacesBySlot(uischema.SlotSessionMark, "") {
		if strings.HasPrefix(s.Document.ID, "row:") {
			continue
		}
		if lbl := firstNonEmptyStr(s.Document.Badge, s.Document.Title); lbl != "" {
			out = append(out, stateplugins.SidebarBadge{
				Key: externalSlotKey(s.Owner, s.Document.ID), Label: lbl, Tooltip: s.Document.Tooltip,
				Icon: resolveSlotIcon(s.Document.Icon), Color: p.Accent,
			})
		}
	}
	return out
}

// SessionMenuItems 返回外部插件声明的 session_menu_item 上下文菜单条目，点击经 ui.rpc "slot.invoke" 路由。
func (a *ExternalUIAdapter) SessionMenuItems(req stateplugins.SidebarSessionReq, _ locales.Messages) (out []stateplugins.SidebarMenuItem) {
	for _, e := range a.slotsByKind(pluginapi.UISlotSessionMenuItem, "") {
		entry := e
		out = append(out, stateplugins.SidebarMenuItem{
			Key: externalSlotKey(entry.PluginID, entry.Slot.ID), Placement: stateplugins.SidebarMenuMain,
			Icon: resolveSlotIcon(entry.Slot.Icon), Title: firstNonEmptyStr(entry.Slot.Title, entry.Slot.ID),
			OnClick: func(_ *ui.Context) { a.fireAction(entry, "click", req.SessionID, nil) },
		})
	}
	return out
}

// InterceptSessionClick 外部插件默认不拦截侧栏会话点击。
func (*ExternalUIAdapter) InterceptSessionClick(_ *ui.Context, _ string, _ ui.Modifiers) bool {
	return false
}

// MatchRequestCard 报告是否有外部插件声明接管目标审批/人工提问卡片（request_card）。
func (a *ExternalUIAdapter) MatchRequestCard(req stateplugins.RequestCardReq) bool {
	_, ok := a.matchRequestCard(req)
	return ok
}

// BuildRequestCard 渲染外部插件接管的 request_card 隔离 HTML 卡片，挂载失败时回退至 BuildFallback。
func (a *ExternalUIAdapter) BuildRequestCard(c *ui.Context, p theme.Palette, req stateplugins.RequestCardReq) bool {
	e, ok := a.matchRequestCard(req)
	if !ok || c == nil {
		if req.BuildFallback != nil {
			req.BuildFallback()
		}
		return false
	}
	sid := fmt.Sprintf("%s:%s", externalSlotKey(e.PluginID, e.Slot.ID), sanitizeSurfaceSegment(firstNonEmptyStr(req.RequestID, req.CallID, "req")))
	obj := map[string]any{
		"sessionId": req.SessionID, "requestId": req.RequestID, "callId": req.CallID,
		"kind": req.Kind, "toolName": req.ToolName, "title": req.Title, "summary": req.Summary,
	}
	if raw := bytes.TrimSpace(req.Payload); len(raw) > 0 && json.Valid(raw) {
		obj["payload"] = json.RawMessage(raw)
	}
	ctxRaw, _ := json.Marshal(obj)
	return a.mountExtraHTML(c, p, e, sid, uischema.SlotRequestCard, req.SessionID, "", req.Popout, req.WindowID, req.NewWebView,
		ctxRaw, req.Width, req.Height, defaultCardHeight, req.BuildFallback)
}

// MatchCodeBlock 报告是否有外部插件声明接管目标围栏语言的代码块 HTML 渲染（code_block）。
func (a *ExternalUIAdapter) MatchCodeBlock(req stateplugins.CodeBlockReq) bool {
	_, ok := a.matchCodeBlock(req.Language)
	return ok
}

// BuildCodeBlock 渲染外部插件接管的 code_block 隔离 HTML 视图，挂载失败时回退至 BuildFallback。
func (a *ExternalUIAdapter) BuildCodeBlock(c *ui.Context, p theme.Palette, req stateplugins.CodeBlockReq) bool {
	e, ok := a.matchCodeBlock(req.Language)
	if !ok || c == nil {
		if req.BuildFallback != nil {
			req.BuildFallback()
		}
		return false
	}
	sid := fmt.Sprintf("%s:%s", externalSlotKey(e.PluginID, e.Slot.ID), sanitizeSurfaceSegment(firstNonEmptyStr(req.BlockID, strings.ToLower(strings.TrimSpace(req.Language)), "code")))
	ctxRaw, _ := json.Marshal(map[string]any{
		"sessionId": req.SessionID, "blockId": req.BlockID, "language": req.Language, "code": req.Code,
	})
	return a.mountExtraHTML(c, p, e, sid, uischema.SlotCodeBlock, req.SessionID, "", req.Popout, req.WindowID, req.NewWebView,
		ctxRaw, req.Width, req.Height, defaultCardHeight, req.BuildFallback)
}

// MatchDocumentViewer 报告是否有外部插件声明接管目标文件扩展名的只读文档查看器（document_viewer）。
func (a *ExternalUIAdapter) MatchDocumentViewer(req stateplugins.DocumentViewerReq) bool {
	_, ok := a.matchDocumentViewer(req.FilePath)
	return ok
}

// BuildDocumentViewer 渲染外部插件只读文档查看器 HTML 视图，严格绑定 DocumentPath 供 ResolveDocumentFile 校验。
func (a *ExternalUIAdapter) BuildDocumentViewer(c *ui.Context, p theme.Palette, req stateplugins.DocumentViewerReq) bool {
	e, ok := a.matchDocumentViewer(req.FilePath)
	if !ok || c == nil {
		if req.BuildFallback != nil {
			req.BuildFallback()
		}
		return false
	}
	cleanPath := filepath.Clean(strings.TrimSpace(req.FilePath))
	seg := sanitizeSurfaceSegment(firstNonEmptyStr(req.ViewerID, filepath.Base(cleanPath), "doc"))
	sid := fmt.Sprintf("%s:%s", externalSlotKey(e.PluginID, e.Slot.ID), seg)
	if strings.TrimSpace(req.ViewerID) != "" && a.cfg.Manager != nil {
		suffix := ":" + seg
		a.cfg.Manager.UnmountMatching(func(d SurfaceDescriptor) bool {
			return d.Slot == uischema.SlotDocumentViewer && strings.HasSuffix(d.SurfaceID, suffix) && d.SurfaceID != sid
		}, "viewer_switched")
	}
	fileURL := "/" + url.PathEscape(sid) + "/__plume_file?path=" + url.QueryEscape(cleanPath)
	ctxRaw, _ := json.Marshal(map[string]any{
		"sessionId": req.SessionID, "viewerId": req.ViewerID,
		"filePath": cleanPath, "fileName": filepath.Base(cleanPath), "fileUrl": fileURL,
	})
	return a.mountExtraHTML(c, p, e, sid, uischema.SlotDocumentViewer, req.SessionID, cleanPath, req.Popout, req.WindowID, req.NewWebView,
		ctxRaw, req.Width, req.Height, 0, req.BuildFallback)
}

// HasConversationCards 报告当前是否存在已启用的外部插件 conversation_card 对话流富卡片槽位。
func (a *ExternalUIAdapter) HasConversationCards(_ string) bool {
	return len(a.slotsByKind(pluginapi.UISlotConversationCard, "")) > 0
}

// BuildConversationCards 依次渲染全部已启用外部插件声明的 conversation_card 隔离 HTML 卡片。
func (a *ExternalUIAdapter) BuildConversationCards(c *ui.Context, p theme.Palette, req stateplugins.ConversationCardReq) bool {
	entries := a.slotsByKind(pluginapi.UISlotConversationCard, strings.TrimSpace(req.PluginID))
	if len(entries) == 0 || c == nil {
		if req.BuildFallback != nil {
			req.BuildFallback()
		}
		return false
	}
	rendered := false
	ui.Column(c.Key("ext-conv-cards-" + sanitizeSurfaceSegment(firstNonEmptyStr(req.CardID, req.SessionID, "cards")))).FillWidth().Gap(theme.Space8).Children(func() {
		for _, e := range entries {
			if req.SlotID != "" && e.Slot.ID != req.SlotID {
				continue
			}
			itemReq := req
			itemReq.PluginID, itemReq.SlotID, itemReq.BuildFallback = e.PluginID, e.Slot.ID, nil
			if a.BuildConversationCard(c, p, itemReq) {
				rendered = true
			}
		}
	})
	if !rendered && req.BuildFallback != nil {
		req.BuildFallback()
	}
	return rendered
}

// MatchConversationCard 报告是否有外部插件声明提供 conversation_card 对话流富卡片。
func (a *ExternalUIAdapter) MatchConversationCard(req stateplugins.ConversationCardReq) bool {
	_, ok := a.matchConversationCard(req)
	return ok
}

// BuildConversationCard 渲染外部插件声明的 conversation_card 隔离 HTML 卡片，挂载失败时回退至 BuildFallback。
func (a *ExternalUIAdapter) BuildConversationCard(c *ui.Context, p theme.Palette, req stateplugins.ConversationCardReq) bool {
	e, ok := a.matchConversationCard(req)
	if !ok || c == nil {
		if req.BuildFallback != nil {
			req.BuildFallback()
		}
		return false
	}
	sid := fmt.Sprintf("%s:%s", externalSlotKey(e.PluginID, e.Slot.ID), sanitizeSurfaceSegment(firstNonEmptyStr(req.CardID, "card")))
	obj := map[string]any{"sessionId": req.SessionID, "cardId": req.CardID}
	if raw := bytes.TrimSpace(req.Payload); len(raw) > 0 && json.Valid(raw) {
		obj["payload"] = json.RawMessage(raw)
	}
	ctxRaw, _ := json.Marshal(obj)
	return a.mountExtraHTML(c, p, e, sid, uischema.SlotConversationCard, req.SessionID, "", req.Popout, req.WindowID, req.NewWebView,
		ctxRaw, req.Width, req.Height, defaultCardHeight, req.BuildFallback)
}

// BuildNativeSlot 按原生轻槽位类型零 WebView 渲染已投影快照；无活跃快照时零输出返回 false。
func (a *ExternalUIAdapter) BuildNativeSlot(c *ui.Context, p theme.Palette, slot uischema.SlotKind) bool {
	if c == nil || a == nil || a.cfg.Surfaces == nil || !slot.IsNativeSlot() {
		return false
	}
	return a.cfg.Surfaces.BuildSlot(c, p, slot)
}

// BuildComposerChips 渲染 composer_chip 原生状态小签（实现 ComposerChipContributor）。
func (a *ExternalUIAdapter) BuildComposerChips(c *ui.Context, p theme.Palette, _ string) {
	a.BuildNativeSlot(c, p, uischema.SlotComposerChip)
}

// BuildComposerAbove 渲染 composer_above 原生轻状态条（实现 ComposerAboveContributor）。
func (a *ExternalUIAdapter) BuildComposerAbove(c *ui.Context, p theme.Palette, _ locales.Messages, _ stateplugins.ComposerAboveReq) {
	a.BuildNativeSlot(c, p, uischema.SlotComposerAbove)
}

// BuildComposerItems 渲染 composer_item 原生轻槽位。
func (a *ExternalUIAdapter) BuildComposerItems(c *ui.Context, p theme.Palette, _ string) bool {
	return a.BuildNativeSlot(c, p, uischema.SlotComposerItem)
}

// BuildSessionToolbar 渲染 session_toolbar 原生轻槽位。
func (a *ExternalUIAdapter) BuildSessionToolbar(c *ui.Context, p theme.Palette, _ string) bool {
	return a.BuildNativeSlot(c, p, uischema.SlotSessionToolbar)
}

// BuildTurnFooter 渲染 turn_footer 原生轻槽位。
func (a *ExternalUIAdapter) BuildTurnFooter(c *ui.Context, p theme.Palette, _ string) bool {
	return a.BuildNativeSlot(c, p, uischema.SlotTurnFooter)
}

// BuildReplyActions 渲染 reply_action 原生轻槽位。
func (a *ExternalUIAdapter) BuildReplyActions(c *ui.Context, p theme.Palette, _ string) bool {
	return a.BuildNativeSlot(c, p, uischema.SlotReplyAction)
}

// BuildWelcomeLine 渲染 welcome_line 原生轻槽位。
func (a *ExternalUIAdapter) BuildWelcomeLine(c *ui.Context, p theme.Palette) bool {
	return a.BuildNativeSlot(c, p, uischema.SlotWelcomeLine)
}

// BuildComposerHint 渲染 composer_hint 原生轻槽位。
func (a *ExternalUIAdapter) BuildComposerHint(c *ui.Context, p theme.Palette, _ string) bool {
	return a.BuildNativeSlot(c, p, uischema.SlotComposerHint)
}

// BuildDeleteNote 渲染 delete_note 原生轻槽位。
func (a *ExternalUIAdapter) BuildDeleteNote(c *ui.Context, p theme.Palette, _ string) bool {
	return a.BuildNativeSlot(c, p, uischema.SlotDeleteNote)
}

// HasWelcomeLine 实现 WelcomeLineContributor：报告当前是否存在外部插件发布的 welcome_line 原生文案。
func (a *ExternalUIAdapter) HasWelcomeLine() bool {
	return len(a.nativeSurfacesBySlot(uischema.SlotWelcomeLine, "")) > 0
}

// CurrentWelcomeLine 实现 WelcomeLineContributor：返回优先级最高的外部 welcome_line 文本。
func (a *ExternalUIAdapter) CurrentWelcomeLine(_ string) (string, bool) {
	for _, s := range a.nativeSurfacesBySlot(uischema.SlotWelcomeLine, "") {
		if text := firstNonEmptyStr(s.Document.Title, s.Document.Subtitle, firstNodeSummaryText(s.Document.Nodes)); text != "" {
			return text, true
		}
	}
	return "", false
}

// RefreshWelcomeLine 实现 WelcomeLineContributor（外部原生轻槽位由插件按需主动 ui.publish，宿主无需轮询）。
func (*ExternalUIAdapter) RefreshWelcomeLine(_ context.Context, _ string) {}

func (a *ExternalUIAdapter) matchRequestCard(req stateplugins.RequestCardReq) (ExternalSlotEntry, bool) {
	entries := a.slotsByKind(pluginapi.UISlotRequestCard, "")
	tool, kind := strings.TrimSpace(req.ToolName), strings.TrimSpace(req.Kind)
	for _, e := range entries {
		if len(e.Slot.Tools) == 0 {
			return e, true
		}
		for _, t := range e.Slot.Tools {
			if (tool != "" && t == tool) || (kind != "" && t == kind) {
				return e, true
			}
		}
	}
	return ExternalSlotEntry{}, false
}

func (a *ExternalUIAdapter) matchCodeBlock(lang string) (ExternalSlotEntry, bool) {
	target := strings.ToLower(strings.TrimSpace(lang))
	if target == "" {
		return ExternalSlotEntry{}, false
	}
	for _, e := range a.slotsByKind(pluginapi.UISlotCodeBlock, "") {
		for _, item := range e.Slot.Languages {
			if strings.EqualFold(strings.TrimSpace(item), target) {
				return e, true
			}
		}
	}
	return ExternalSlotEntry{}, false
}

func (a *ExternalUIAdapter) matchDocumentViewer(filePath string) (ExternalSlotEntry, bool) {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.TrimSpace(filePath)), "."))
	if ext == "" {
		return ExternalSlotEntry{}, false
	}
	for _, e := range a.slotsByKind(pluginapi.UISlotDocumentViewer, "") {
		for _, item := range e.Slot.Extensions {
			if strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(item), "."), ext) {
				return e, true
			}
		}
	}
	return ExternalSlotEntry{}, false
}

func (a *ExternalUIAdapter) matchConversationCard(req stateplugins.ConversationCardReq) (ExternalSlotEntry, bool) {
	entries := a.slotsByKind(pluginapi.UISlotConversationCard, strings.TrimSpace(req.PluginID))
	if len(entries) == 0 {
		return ExternalSlotEntry{}, false
	}
	slotID := strings.TrimSpace(req.SlotID)
	if slotID == "" {
		return entries[0], true
	}
	for _, e := range entries {
		if e.Slot.ID == slotID {
			return e, true
		}
	}
	return ExternalSlotEntry{}, false
}

func sanitizeSurfaceSegment(s string) string {
	var b strings.Builder
	b.Grow(min(len(s), 48))
	for i := 0; i < len(s) && b.Len() < 48; i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), ".")
	if out == "" || out == "." || out == ".." || strings.Contains(out, "..") {
		return "item"
	}
	return out
}
