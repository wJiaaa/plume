// host_action.go 实现 Host.Handle 宿主动作校验与分发、面板归属解析与关闭、草稿受权附件解析与动作载荷编解码。
package actions

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	deskmedia "plume/internal/app/desktop/media"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/plugin/runtime/capext/media"
)

// Handle 统一处理隔离 HTML 视图与原生槽位发起的 HostAction 请求（线程安全，可在后台协程调用）。
// 并发安全的元数据动作（SetBadge/SetTitle/SetUnread/Resize）直接执行避免同步 RPC 互等死锁，
// 其余 UI 操作经 Runtime.CallUI 切回主线程并在宿主关闭时立即取消。
func (h *Host) Handle(ctx context.Context, pluginID string, act uischema.HostAction) (json.RawMessage, error) {
	if h == nil || h.rt == nil {
		return nil, errors.New("host runtime unavailable")
	}
	if h.closed.Load() {
		return nil, context.Canceled
	}
	if err := act.Validate(); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// 将宿主关闭生命周期与调用方 ctx 合并，保证 Close() 可立即中断等待中的 CallUI。
	callCtx, cancelCall := context.WithCancel(ctx)
	stopWatch := context.AfterFunc(h.workCtx(), cancelCall)
	defer func() {
		stopWatch()
		cancelCall()
	}()

	pstr := func(keys ...string) string {
		for _, k := range keys {
			if s, _ := act.Payload[k].(string); strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		return ""
	}

	if act.Kind == uischema.HostActionPickDirectory {
		return h.handlePickDirectory(callCtx, pluginID, pstr("title"))
	}

	target := strings.TrimSpace(act.Target)
	// 元数据更新内部由 pluginUIMgr 互斥锁加异步派发保护，直接执行避免同步 UI RPC（如 panel.beforeClose）期间互等死锁。
	switch act.Kind {
	case uischema.HostActionSetBadge:
		cnt := ParseHostBadgeCount(act.Payload)
		if mgr := h.pluginUIMgr(); mgr != nil {
			mgr.SetSlotBadge(pluginID, target, cnt)
		}
		return MarshalHostActionJSON(map[string]any{"ok": true, "kind": string(act.Kind), "target": target, "count": cnt})
	case uischema.HostActionSetTitle:
		title := pstr("title", "text", "label")
		if mgr := h.pluginUIMgr(); mgr != nil {
			mgr.SetSlotTitle(pluginID, target, title)
		}
		return MarshalHostActionJSON(map[string]any{"ok": true, "kind": string(act.Kind), "target": target, "title": title})
	case uischema.HostActionSetUnread:
		unread := ParseHostBool(act.Payload, "unread", "value")
		if mgr := h.pluginUIMgr(); mgr != nil {
			mgr.SetSlotUnread(pluginID, target, unread)
		}
		return MarshalHostActionJSON(map[string]any{"ok": true, "kind": string(act.Kind), "target": target, "unread": unread})
	case uischema.HostActionResize:
		return MarshalHostActionJSON(map[string]any{"ok": true, "kind": string(act.Kind)})
	}

	res := map[string]any{"ok": true}
	var actErr error
	if !h.rt.CallUI(callCtx, func() {
		actErr = h.handleActionOnUI(pluginID, target, act, pstr, res)
	}) {
		return nil, uiDispatchErr(callCtx)
	}
	if actErr != nil {
		return nil, actErr
	}
	return MarshalHostActionJSON(res)
}

func (h *Host) handlePickDirectory(ctx context.Context, pluginID, title string) (json.RawMessage, error) {
	var dlg func(mygo.OpenDialogOptions) ([]string, error)
	if !h.rt.CallUI(ctx, func() {
		if h.deps.App != nil {
			dlg = h.deps.App.Host.OpenDirDialog
		}
	}) {
		return nil, uiDispatchErr(ctx)
	}
	if dlg == nil {
		return nil, errors.New("directory dialog unavailable")
	}
	paths, err := dlg(mygo.OpenDialogOptions{
		Title:     cmp.Or(title, "Select Directory"),
		Directory: true,
	})
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil || h.closed.Load() {
		return nil, cmp.Or(ctx.Err(), context.Canceled)
	}
	var picked string
	if len(paths) > 0 && strings.TrimSpace(paths[0]) != "" {
		picked = strings.TrimSpace(paths[0])
		if h.deps.AllowExportDir == nil {
			return nil, errors.New("directory authorization unavailable")
		}
		if err := h.deps.AllowExportDir(pluginID, picked); err != nil {
			return nil, err
		}
	}
	return MarshalHostActionJSON(map[string]any{
		"path":      picked,
		"paths":     paths,
		"cancelled": picked == "",
	})
}

func (h *Host) handleActionOnUI(
	pluginID, target string,
	act uischema.HostAction,
	pstr func(...string) string,
	res map[string]any,
) error {
	sid := cmp.Or(target, pstr("sessionId"))
	switch act.Kind {
	case uischema.HostActionNotify:
		toastType := map[string]string{
			"success": "success",
			"warning": "warning",
			"warn":    "warning",
			"error":   "error",
		}[strings.ToLower(pstr("type", "level"))]
		h.pushToastOnUI(ui.Toast{
			Title:       cmp.Or(pstr("title", "message"), target, pluginID),
			Description: pstr("body", "description"),
			Type:        cmp.Or(toastType, "info"),
		})
		return nil
	case uischema.HostActionOpenSession:
		if h.deps.OpenSession == nil {
			return errors.New("session navigation unavailable")
		}
		if sid != "" && h.deps.App != nil {
			resolved, ok := sessionops.ResolveMainStageSessionID(h.deps.App, sid)
			if !ok {
				return fmt.Errorf("session %q is hidden and cannot be opened on main stage: %w", sid, os.ErrNotExist)
			}
			sid = resolved
		}
		h.leavePluginRailPageOnUI()
		h.deps.OpenSession(sid)
		res["sessionId"] = sid
		return nil
	case uischema.HostActionOpenExternal:
		rawURL := cmp.Or(target, pstr("url"))
		res["url"] = rawURL
		return h.OpenURL(rawURL, pstr("sessionId"), true)
	case uischema.HostActionOpenPanel:
		return h.handleOpenPanelOnUI(pluginID, cmp.Or(target, pstr("panel", "kind")), act.Payload, pstr, res)
	case uischema.HostActionClosePanel:
		h.ClosePanel(pluginID, cmp.Or(target, pstr("panel", "kind")), act.Payload)
		return nil
	case uischema.HostActionOpenModal:
		modalSlot := cmp.Or(target, pstr("slotId", "modal"))
		// target 为模态槽位 ID，不可回落为会话 ID；真实归属会话仅取载荷中的 sessionId。
		modalSID := pstr("sessionId")
		res["modal"] = modalSlot
		if extUI := h.extUI(); extUI == nil || !extUI.OpenNativeModalForSession(pluginID, modalSlot, modalSID) {
			return fmt.Errorf("modal slot %q not registered for plugin %q", modalSlot, pluginID)
		}
		if h.deps.App != nil && h.deps.App.Host.FocusMainWindow != nil {
			h.deps.App.Host.FocusMainWindow()
		}
		return nil
	case uischema.HostActionCloseModal:
		if extUI := h.extUI(); extUI != nil {
			extUI.CloseNativeModal(pluginID, cmp.Or(target, pstr("slotId", "modal")))
		}
		return nil
	case uischema.HostActionDraftInSession:
		resolvedSID, err := h.handleDraftInSessionOnUI(pluginID, sid, pstr("text"), act)
		if err != nil {
			return err
		}
		res["sessionId"] = resolvedSID
		return nil
	case uischema.HostActionSend:
		return h.handleSendOnUI(pluginID, sid, pstr("text"), act, res)
	default:
		return fmt.Errorf("unsupported host action %q", act.Kind)
	}
}

func (h *Host) handleOpenPanelOnUI(
	pluginID, panelTarget string,
	payload map[string]any,
	pstr func(...string) string,
	res map[string]any,
) error {
	if handled, err := h.handleCollabOpenPanelOnUI(pluginID, panelTarget, payload, res); handled {
		return err
	}
	if strings.EqualFold(panelTarget, "file_preview") {
		rawPath := pstr("path", "targetPath")
		if rawPath == "" {
			return errors.New("file_preview requires non-empty path")
		}
		if h.deps.ResolveFilePreviewPath == nil {
			return errors.New("file preview path resolver unavailable")
		}
		resolvedPath, err := h.deps.ResolveFilePreviewPath(pstr("sessionId"), rawPath)
		if err != nil {
			return err
		}
		if h.deps.OpenFilePreview == nil {
			return errors.New("file preview unavailable")
		}
		line := parseHostPositiveInt(payload, "line")
		// 因为从设置页内触发文件预览时预览面板位于设置弹窗底层，所以打开前先收起设置浮层。
		if h.deps.App != nil && h.deps.App.Settings.SettingsOpen {
			h.deps.App.CloseSettings()
			h.deps.App.AgentRuntime.LeaveExtensions()
			h.notifySignalsOnUI(kit.DomainSettings, kit.DomainOverlays)
		}
		h.deps.OpenFilePreview(resolvedPath, line)
		if line > 0 {
			res["line"] = line
		}
		res["panel"] = "file_preview"
		res["path"] = resolvedPath
		return nil
	}
	if h.OpenHostRailPageIfRegistered(pluginID, panelTarget) {
		res["panel"] = panelTarget
		return nil
	}
	kind := h.ResolvePanelKind(pluginID, panelTarget)
	if kind == "" {
		return fmt.Errorf("panel target %q not registered for plugin %q", panelTarget, pluginID)
	}
	if h.deps.LaunchPanelKind == nil {
		return errors.New("panel launcher unavailable")
	}
	h.deps.LaunchPanelKind(kind)
	res["panel"] = string(kind)
	return nil
}

func (h *Host) handleCollabOpenPanelOnUI(pluginID, panelTarget string, payload, res map[string]any) (bool, error) {
	if h == nil {
		return false, nil
	}
	strField := func(keys ...string) string {
		for _, k := range keys {
			if v, _ := payload[k].(string); strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}
	if h.deps.HandleCollabSubsessionOpenPanel != nil &&
		h.deps.HandleCollabSubsessionOpenPanel(pluginID, panelTarget, payload, res) {
		return true, nil
	}
	if h.deps.HandleSideChatOpenPanel != nil &&
		h.deps.HandleSideChatOpenPanel(pluginID, panelTarget, payload, res) {
		return true, nil
	}
	if h.deps.HandleBrowserOpenPanel != nil &&
		h.deps.HandleBrowserOpenPanel(pluginID, panelTarget, payload, res) {
		return true, nil
	}
	if strings.EqualFold(panelTarget, "settings") {
		if strings.EqualFold(strField("section"), "worktree") {
			if h.deps.App != nil {
				h.deps.App.OpenSettings(state.SecWorktree)
				h.deps.App.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			}
			res["panel"] = "settings"
			res["section"] = string(state.SecWorktree)
			return true, nil
		}
		if pid := strings.TrimSpace(pluginID); pid != "" {
			if h.deps.OpenPluginSettings != nil {
				h.deps.OpenPluginSettings(pid)
			}
			h.notifySignalsOnUI(kit.DomainSettings, kit.DomainOverlays)
			res["panel"] = "settings"
			res["pluginId"] = pid
			return true, nil
		}
	}
	extKey, ok := qualifyOwnedExtTarget(pluginID, cmp.Or(strings.TrimSpace(panelTarget), strField("pageId")))
	if !ok {
		return false, nil
	}
	extUI := h.extUI()
	if extUI == nil || !extUI.HasRailPage(extKey) {
		return false, nil
	}
	h.OpenRailPage(extKey)
	h.dismissOverlaysAfterRailPageOpen()
	res["panel"] = extKey
	res["page"] = extKey
	return true, nil
}

// qualifyOwnedExtTarget 去空白、将裸槽位限定为 ext:<pluginID>:<slot>，并校验带 ext: 前缀的目标归属当前插件。
func qualifyOwnedExtTarget(pluginID, target string) (string, bool) {
	pid := strings.TrimSpace(pluginID)
	tgt := strings.TrimSpace(target)
	if pid == "" || tgt == "" {
		return "", false
	}
	prefix := "ext:" + pid + ":"
	if strings.HasPrefix(tgt, "ext:") {
		if !strings.HasPrefix(tgt, prefix) || len(tgt) == len(prefix) {
			return "", false
		}
		return tgt, true
	}
	return prefix + tgt, true
}

// ResolvePanelKind 仅放行归属当前 pluginID 且已在启用目录注册的面板槽位，杜绝跨插件伪造或越权拉起核心面板。
// 须在 UI 主线程调用。
func (h *Host) ResolvePanelKind(pluginID, target string) state.PanelTabKind {
	extUI := h.extUI()
	if extUI == nil {
		return ""
	}
	ext, ok := qualifyOwnedExtTarget(pluginID, target)
	if !ok || !extUI.HasPanelKind(ext) {
		return ""
	}
	return state.PanelTabKind(ext)
}

// ClosePanel 关闭归属当前 pluginID 的面板标签页；若 payload 指定精确 tabId/surfaceId，
// 先核对标签实际类型归属当前插件，防止误关闭兄弟标签或跨插件越权关闭。须在 UI 主线程调用。
func (h *Host) ClosePanel(pluginID, target string, payload map[string]any) {
	kind := h.ResolvePanelKind(pluginID, target)
	if kind == "" {
		return
	}
	force := ParseHostBool(payload, "force")
	closeTab := func(id int) {
		if force {
			if h.deps.ForceClosePanelTab != nil {
				h.deps.ForceClosePanelTab(id)
			}
			return
		}
		if h.deps.ClosePanelTab != nil {
			h.deps.ClosePanelTab(id)
		}
	}
	surfID, _ := payload["surfaceId"].(string)
	if wantID := parseHostPanelTabID(string(kind), strings.TrimSpace(surfID), payload); wantID > 0 {
		if h.deps.TabByID != nil {
			if ref, ok := h.deps.TabByID(wantID); ok && ref.Kind == string(kind) {
				closeTab(wantID)
			}
		}
		return
	}
	if h.deps.MainTabIDsByKind == nil {
		return
	}
	for _, id := range h.deps.MainTabIDsByKind(kind) {
		closeTab(id)
	}
}

func (h *Host) handleDraftInSessionOnUI(pluginID, sid, text string, act uischema.HostAction) (string, error) {
	rawRefs, _ := act.Payload["attachMediaRefs"].([]any)
	if err := h.requireAttachMediaCapability(pluginID, rawRefs); err != nil {
		return "", err
	}
	explicitSID := strings.TrimSpace(sid)
	targetSID := cmp.Or(explicitSID, h.activeSessionIDOnUI())
	if ParseHostBool(act.Payload, "openSession") {
		if explicitSID != "" {
			if h.deps.App != nil {
				resolved, ok := sessionops.ResolveMainStageSessionID(h.deps.App, explicitSID)
				if !ok {
					return "", fmt.Errorf("session %q is hidden and cannot be opened on main stage: %w", explicitSID, os.ErrNotExist)
				}
				targetSID = resolved
			}
			if !h.hasKnownSessionOnUI(targetSID) {
				return "", fmt.Errorf("session %q not found: %w", targetSID, os.ErrNotExist)
			}
		}
		h.leavePluginRailPageOnUI()
		if explicitSID != "" && h.deps.OpenSession != nil {
			h.deps.OpenSession(targetSID)
		}
	}
	attachPaths := ResolveAuthorizedAttachMediaPaths(h.workCtx(), h.mediaStoreOnUI(), targetSID, rawRefs)
	if h.deps.ApplyComposerDraft != nil {
		h.deps.ApplyComposerDraft(h.deps.App.DraftTarget(targetSID), text, act.Payload["append"] == true, attachPaths)
	}
	if win := h.mainWindow(); act.Payload["focusWindow"] == true && win != nil {
		win.Show()
		win.Focus()
	}
	return targetSID, nil
}

func (h *Host) handleSendOnUI(pluginID, sid, text string, act uischema.HostAction, res map[string]any) error {
	rawRefs, _ := act.Payload["attachMediaRefs"].([]any)
	if err := h.requireAttachMediaCapability(pluginID, rawRefs); err != nil {
		return err
	}
	hasRawRefs := hasNonEmptyRefItems(rawRefs)
	openSession := ParseHostBool(act.Payload, "openSession")
	focusWindow := ParseHostBool(act.Payload, "focusWindow")
	// 允许用户仅附带批注标绘图而不输入文字直接发送；仅当文本与附件均为空时拒绝。
	if text == "" && !hasRawRefs {
		return errors.New("send requires non-empty text or attachMediaRefs")
	}

	if !hasRawRefs && !openSession {
		if h.deps.SendToSession == nil {
			return errors.New("turn controller unavailable")
		}
		turnID, err := h.deps.SendToSession(sid, text, commands.DeliveryDefault)
		res["sessionId"] = sid
		res["turnId"] = turnID
		if err == nil {
			res["sent"] = true
			res["mode"] = "sent"
		}
		return err
	}

	if h.deps.App == nil {
		return errors.New("host app unavailable")
	}
	targetSID := cmp.Or(strings.TrimSpace(sid), h.activeSessionIDOnUI())
	if targetSID == "" {
		return errors.New("send target session is required")
	}
	if resolved, ok := sessionops.ResolveMainStageSessionID(h.deps.App, targetSID); !ok {
		return fmt.Errorf("session %q is hidden and cannot be opened on main stage: %w", targetSID, os.ErrNotExist)
	} else {
		targetSID = resolved
	}
	if !h.hasKnownSessionOnUI(targetSID) {
		return fmt.Errorf("session %q not found: %w", targetSID, os.ErrNotExist)
	}

	var attachPaths []string
	if hasRawRefs {
		attachPaths = ResolveAuthorizedAttachMediaPaths(h.workCtx(), h.mediaStoreOnUI(), targetSID, rawRefs)
		if len(attachPaths) == 0 {
			return errors.New("media reference unauthorized or unavailable")
		}
	}

	app := h.deps.App
	hasDraft := app.SnapshotSessionDraft(targetSID).HasContent() || app.HasSessionDraft(targetSID)
	if openSession {
		h.leavePluginRailPageOnUI()
		if h.deps.OpenSession != nil {
			h.deps.OpenSession(targetSID)
		}
	}

	targetView := app.Views[targetSID]
	if !hasDraft && targetView != nil && !targetView.Loading && !targetView.Truncating &&
		!targetView.Disposed && targetView.Cancel == nil && h.deps.SendToView != nil {
		atts := make([]state.PendingAttachment, 0, len(attachPaths))
		loadedAll := true
		for _, p := range attachPaths {
			att, err := deskmedia.LoadFileAttachment(app, p)
			if err != nil {
				loadedAll = false
				break
			}
			atts = append(atts, att)
		}
		if loadedAll && h.deps.SendToView(targetView, false, text, atts, nil, commands.DeliveryDefault, false) {
			if win := h.mainWindow(); focusWindow && win != nil {
				win.Show()
				win.Focus()
			}
			res["sent"] = true
			res["mode"] = "sent"
			res["sessionId"] = targetSID
			return nil
		}
	}

	// 会话正在生成、加载中、已有未发草稿或直发未受理时，安全降级为追加写草稿并打开会话，避免打断或漏发。
	if !openSession {
		h.leavePluginRailPageOnUI()
		if h.deps.OpenSession != nil {
			h.deps.OpenSession(targetSID)
		}
	}
	if h.deps.ApplyComposerDraft == nil {
		return errors.New("composer draft target unavailable")
	}
	h.deps.ApplyComposerDraft(app.DraftTarget(targetSID), text, true, attachPaths)
	if win := h.mainWindow(); focusWindow && win != nil {
		win.Show()
		win.Focus()
	}
	res["sent"] = false
	res["mode"] = "drafted"
	res["sessionId"] = targetSID
	return nil
}

func (h *Host) hasKnownSessionOnUI(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if h == nil || h.deps.App == nil || sid == "" {
		return false
	}
	app := h.deps.App
	if _, ok := app.FindSession(sid); ok || app.Views[sid] != nil {
		return true
	}
	if h.rt != nil && h.rt.Data != nil && h.rt.Data.Store != nil {
		_, err := h.rt.Data.Store.Get(context.Background(), sid)
		return err == nil
	}
	return false
}

func hasNonEmptyRefItems(rawRefs []any) bool {
	for _, item := range rawRefs {
		if ref, ok := item.(string); ok && strings.TrimSpace(ref) != "" {
			return true
		}
	}
	return false
}

// ResolveAuthorizedAttachMediaPaths 过滤并解析经跨会话权限与归属校验的 attachMediaRefs，返回受控本地文件绝对路径列表。
func ResolveAuthorizedAttachMediaPaths(ctx context.Context, store sessionops.PluginMediaStore, sessionID string, rawRefs []any) []string {
	refs := make([]string, 0, len(rawRefs))
	for _, item := range rawRefs {
		if ref, ok := item.(string); ok {
			refs = append(refs, ref)
		}
	}
	return media.ResolveAuthorizedAttachMediaPaths(sessionID, refs, func(ref string) (string, string, error) {
		return store.ResolveMediaFile(ctx, ref)
	})
}

// MarshalHostActionJSON 将 HostAction 执行结果编码为 JSON 原始字节。
func MarshalHostActionJSON(v any) (json.RawMessage, error) {
	b, err := json.Marshal(v)
	return json.RawMessage(b), err
}

// ParseHostBadgeCount 从 HostAction 载荷的 count/badge/value 字段解析非负整数角标值。
func ParseHostBadgeCount(payload map[string]any) int {
	for _, k := range []string{"count", "badge", "value"} {
		switch x := payload[k].(type) {
		case float64:
			if !math.IsNaN(x) && !math.IsInf(x, 0) {
				return max(0, int(x))
			}
		case int:
			return max(0, x)
		case int64:
			return max(0, int(x))
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
				return max(0, n)
			}
		}
	}
	return 0
}

// ParseHostBool 检查 HostAction 载荷中指定键列表是否包含布尔真值。
func ParseHostBool(payload map[string]any, keys ...string) bool {
	return slices.ContainsFunc(keys, func(k string) bool { return payload[k] == true })
}

func parseHostPositiveInt(payload map[string]any, keys ...string) int {
	for _, k := range keys {
		switch x := payload[k].(type) {
		case float64:
			if !math.IsNaN(x) && !math.IsInf(x, 0) && x >= 1 {
				return int(x)
			}
		case int:
			if x >= 1 {
				return x
			}
		case int64:
			if x >= 1 {
				return int(x)
			}
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil && n >= 1 {
				return n
			}
		}
	}
	return 0
}

func parseHostPanelTabID(kindStr, surfaceID string, payload map[string]any) int {
	if suffix, ok := strings.CutPrefix(surfaceID, kindStr+":"); ok {
		if id, err := strconv.Atoi(strings.TrimSpace(suffix)); err == nil && id > 0 {
			return id
		}
	}
	for _, k := range []string{"panelTabId", "tabId"} {
		if raw := payload[k]; raw != nil {
			if id, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(raw))); err == nil && id > 0 {
				return id
			}
		}
	}
	return 0
}
