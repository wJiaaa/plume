// panel_close_modal.go 承载外部插件面板关闭确认弹窗（含「不再询问」开关与确认删除 RPC 闭环）、
// 标签真实关闭时的 SlotMeta/UnmountUI 清理，以及插件独立页/面板的双语标题预编译与快捷键元数据。
package pluginui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/pluginui/htmlhost"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type closeCheckKey struct {
	tabID int
	kind  string
}

type pendingCloseCheckEntry struct {
	tok      uint64
	windowID string
}

type panelCloseCheckOutcome uint8

const (
	panelCloseAllow panelCloseCheckOutcome = iota
	panelCloseConfirm
	panelCloseFailed
)

type panelClosePrompt struct {
	pluginID, surfaceID, kind, windowID, instanceGen, title, message string
	confirmLabel, dontAskLabel                                       string
	showDontAsk, hadActiveSurface                                    bool
	tabID                                                            int
	mountSeq                                                         uint64
	confirmClose                                                     func()
}

func (a *ExternalUIAdapter) cleanupPanelTab(tabID int, kind string) {
	if a == nil || !strings.HasPrefix(kind, externalSlotPrefix) {
		return
	}
	a.clearCloseCheck(closeCheckKey{tabID: tabID, kind: kind})
	if a.deleteClosePromptsMatching(func(cur *panelClosePrompt) bool {
		return cur.tabID == tabID && cur.kind == kind
	}) {
		a.notifyClosePromptChanged()
	}
	mgr := a.cfg.Manager
	if mgr == nil {
		return
	}
	e, found := a.findSlot(pluginapi.UISlotPanel, kind)
	multi := found && e.Slot.MultiInstance
	tabSID := fmt.Sprintf("%s:%d", kind, tabID)
	canonicalSID := htmlhost.PanelSurfaceID(kind, tabID, multi)

	unmountedCanonical := false
	if _, _, _, active := mgr.ActiveSurfaceIdentity(canonicalSID); active {
		unmountedCanonical = true
	}
	mgr.UnmountSurface(tabSID, "panel_closed")
	if !multi {
		mgr.UnmountSurface(kind, "panel_closed")
	}
	if found && e.Slot.Presentation == pluginapi.PresentationTSX {
		a.cleanupTSXSurface(canonicalSID, "panel_closed")
		unmountedCanonical = true
	}
	// 仅在真正关闭标签时清理动态标题与未读点，确保普通切标签卸载后后台标签元信息仍保留。
	mgr.ClearSurfaceSlotMeta(tabSID)
	if !multi {
		mgr.ClearSurfaceSlotMeta(kind)
	}
	if found && !unmountedCanonical {
		// 后台标签视图在切走时已释放挂载，此处补发一次带真实代际与序号的 UnmountUI(panel_closed) 通知插件回收会话/资源。
		mgr.NotifyUnmountedPanelClosed(e.PluginID, canonicalSID)
	} else {
		mgr.ClearLastPanelMount(tabSID)
		if !multi {
			mgr.ClearLastPanelMount(kind)
		}
	}
}

func (a *ExternalUIAdapter) renderPanelCloseOverlayModal(prompt *panelClosePrompt) {
	dismiss := func() {
		if a.deleteClosePrompt(prompt) {
			a.notifyClosePromptChanged()
		}
	}
	dontAskSig := ui.NewSignal(false)
	titleFn := func() string { return htmlhost.FirstNonEmptyStr(prompt.title, locales.BrowserCloseTab()) }
	detailFn := func() string { return htmlhost.FirstNonEmptyStr(prompt.message, locales.PromptPresetDiscardTitle()) }
	confirmLabelFn := func() string { return htmlhost.FirstNonEmptyStr(prompt.confirmLabel, locales.BrowserCloseTab()) }
	dontAskLabelFn := func() string {
		return htmlhost.FirstNonEmptyStr(prompt.dontAskLabel, locales.ApprovalAllowAlwaysTooltip())
	}

	var bodyFn func()
	if prompt.showDontAsk {
		bodyFn = func() {
			toggleDontAsk := func(next bool) { dontAskSig.Set(next) }
			ui.Row().Key("ext-panel-close-dontask-row").Style(
				s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8), s.Padding(theme.Space4, 0, 0, 0),
			).Children(func() {
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:        "ext-panel-close-dontask-lbl",
					Label:      dontAskLabelFn,
					Tone:       primitive.ToneBare,
					Align:      s.Center,
					ExtraStyle: []s.Attr{s.Grow(1), s.MinWidth(0)},
					OnClick:    func() { toggleDontAsk(!dontAskSig.Peek()) },
					Children: func(_ primitive.InteractiveState) {
						ui.Row().Style(s.Width(s.Fill)).Children(func() {
							ui.Text(dontAskLabelFn).Style(
								s.FontSize(theme.FontSmall),
								s.TextColor(s.Palette.TextMuted),
							)
						})
					},
				})
				form.Switch("ext-panel-close-dontask-sw", dontAskLabelFn, dontAskSig, toggleDontAsk)
			})
		}
	}

	kit.ConfirmDialog(overlay.ConfirmDialogSpec{
		BackdropKey:  "ext-panel-close-backdrop",
		DialogKey:    "ext-panel-close-dialog",
		Label:        titleFn,
		Icon:         icons.Trash2,
		Width:        380,
		MinWidth:     280,
		Title:        titleFn,
		Detail:       detailFn,
		Body:         bodyFn,
		CancelKey:    "ext-panel-close-cancel",
		CancelLabel:  locales.CommonCancel,
		ConfirmKey:   "ext-panel-close-confirm",
		ConfirmLabel: confirmLabelFn,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel:     dismiss,
		OnConfirm: func() {
			dontAsk := dontAskSig.Peek()
			dismiss()
			if a.cfg.RunAsyncUI != nil {
				key := closeCheckKey{tabID: prompt.tabID, kind: prompt.kind}
				tok, acquired := a.beginCloseCheck(key, htmlhost.NormalizeModalWindowID(prompt.windowID))
				if !acquired {
					return
				}
				if a.cfg.RunAsyncUI(func() func() {
					proceed := a.confirmPanelCloseRPC(prompt, dontAsk)
					return func() {
						if !a.finishCloseCheck(key, tok) || !proceed {
							return
						}
						if prompt.confirmClose != nil {
							prompt.confirmClose()
						}
					}
				}) {
					return
				}
				a.finishCloseCheck(key, tok)
			}
			if a.confirmPanelCloseRPC(prompt, dontAsk) && prompt.confirmClose != nil {
				prompt.confirmClose()
			}
		},
	})
}

func (a *ExternalUIAdapter) confirmPanelCloseRPC(prompt *panelClosePrompt, dontAsk bool) bool {
	if a == nil || a.cfg.Manager == nil || prompt == nil {
		return false
	}
	instGen, mountSeq, valid := a.cfg.Manager.VerifyPanelCloseIdentity(
		prompt.pluginID, prompt.surfaceID, prompt.instanceGen, prompt.mountSeq, prompt.hadActiveSurface,
	)
	if !valid {
		return false
	}
	if raw, err := htmlhost.MarshalRaw(map[string]any{
		"tabId": prompt.tabID, "surfaceId": prompt.surfaceID, "dontAskAgain": dontAsk,
	}); err == nil && mountSeq > 0 {
		evBody := pluginapi.UIPublishBody{
			SurfaceID: prompt.surfaceID, MountSeq: mountSeq, Event: "closeConfirmed", Payload: raw,
		}
		a.cfg.Manager.DispatchHTMLPublishEvent(prompt.pluginID, instGen, evBody)
		a.cfg.Manager.DispatchTSXPublishEvent(prompt.pluginID, instGen, evBody)
	}
	if !a.cfg.Manager.HasRuntime() {
		return true
	}
	args, err := htmlhost.MarshalRaw(map[string]any{
		"tabId": prompt.tabID, "kind": prompt.kind, "surfaceId": prompt.surfaceID,
		"phase": "confirm", "confirmed": true, "delete": true, "dontAskAgain": dontAsk,
	})
	if err != nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), panelCloseGuardTimeout)
	defer cancel()
	if _, rpcErr := a.cfg.Manager.InvokeUIRPCSync(ctx, prompt.pluginID, instGen, mountSeq, pluginapi.UIRPCRequest{
		SurfaceID: prompt.surfaceID, Method: "panel.beforeClose", Args: args,
	}); rpcErr != nil && !isBeforeCloseUnsupportedError(rpcErr) {
		a.cfg.Manager.ReportError(prompt.pluginID, rpcErr)
	}
	return true
}

func (a *ExternalUIAdapter) runPanelBeforeCloseCheck(
	e ExternalSlotEntry, tabID int, kind, sid, windowID string, useActiveSurface bool,
) (*panelClosePrompt, panelCloseCheckOutcome, error) {
	var instGen string
	var mountSeq uint64
	ctx, cancel := context.WithTimeout(context.Background(), panelCloseGuardTimeout)
	defer cancel()
	if useActiveSurface {
		var waitErr error
		instGen, mountSeq, waitErr = a.cfg.Manager.WaitSurfaceIdentity(ctx, e.PluginID, sid)
		if waitErr != nil {
			return nil, panelCloseFailed, waitErr
		}
	}
	args, err := htmlhost.MarshalRaw(map[string]any{"tabId": tabID, "kind": kind, "surfaceId": sid, "phase": "check"})
	if err != nil {
		return nil, panelCloseFailed, err
	}
	resp, rpcErr := a.cfg.Manager.InvokeUIRPCSync(ctx, e.PluginID, instGen, mountSeq, pluginapi.UIRPCRequest{
		SurfaceID: sid, Method: "panel.beforeClose", Args: args,
	})
	if rpcErr != nil {
		if isBeforeCloseUnsupportedError(rpcErr) {
			return nil, panelCloseAllow, nil
		}
		return nil, panelCloseFailed, rpcErr
	}
	var res struct {
		PreventClose     bool   `json:"preventClose"`
		Cancel           bool   `json:"cancel"`
		Allow            *bool  `json:"allow"`
		Title            string `json:"title"`
		Message          string `json:"message"`
		Reason           string `json:"reason"`
		ConfirmLabel     string `json:"confirmLabel"`
		DontAskLabel     string `json:"dontAskLabel"`
		ShowDontAskAgain *bool  `json:"showDontAskAgain"`
	}
	if len(bytes.TrimSpace(resp.Result)) == 0 {
		return nil, panelCloseFailed, errors.New("panel.beforeClose returned empty response")
	}
	if err := json.Unmarshal(resp.Result, &res); err != nil {
		return nil, panelCloseFailed, err
	}
	if !res.PreventClose && !res.Cancel && (res.Allow == nil || *res.Allow) {
		return nil, panelCloseAllow, nil
	}
	showDontAsk := res.ShowDontAskAgain == nil || *res.ShowDontAskAgain
	promptSeq := mountSeq
	if promptSeq == 0 && a.cfg.Manager != nil {
		promptSeq = a.cfg.Manager.CurrentMountSeq()
	}
	return &panelClosePrompt{
		pluginID: e.PluginID, surfaceID: sid, tabID: tabID, kind: kind,
		windowID: htmlhost.NormalizeModalWindowID(windowID), instanceGen: instGen,
		hadActiveSurface: useActiveSurface, mountSeq: promptSeq,
		title:        htmlhost.FirstNonEmptyStr(res.Title, e.Slot.Title, e.DisplayName, e.PluginID),
		message:      htmlhost.FirstNonEmptyStr(res.Message, res.Reason),
		confirmLabel: strings.TrimSpace(res.ConfirmLabel), dontAskLabel: strings.TrimSpace(res.DontAskLabel),
		showDontAsk: showDontAsk,
	}, panelCloseConfirm, nil
}

func (a *ExternalUIAdapter) activatePanelClosePrompt(prompt *panelClosePrompt) {
	a.setClosePrompt(prompt)
	a.notifyClosePromptChanged()
	a.cfg.Manager.DispatchHTMLEvent(prompt.pluginID, prompt.surfaceID, "beforeClose", map[string]any{"tabId": prompt.tabID, "surfaceId": prompt.surfaceID})
}

func applyPanelSpecShortcut(e ExternalSlotEntry, spec *stateplugins.PluginPanelSpec) {
	if spec == nil {
		return
	}
	if raw := strings.TrimSpace(e.Slot.Shortcut); raw != "" {
		applyPanelShortcut(spec, raw, runtime.GOOS)
	}
}

func applyPanelShortcut(spec *stateplugins.PluginPanelSpec, raw, goos string) {
	if mods, key, hint, ok := resolvePanelShortcut(raw, goos); ok {
		spec.ShortcutMods = mods
		spec.ShortcutKey = key
		spec.TailKey = key
		spec.ShortcutHint = hint
	}
}

func resolvePanelShortcut(raw, goos string) (ui.Modifiers, ui.Key, string, bool) {
	p, err := pluginapi.ParsePanelShortcut(raw)
	if err != nil {
		return 0, 0, "", false
	}
	var key ui.Key
	switch {
	case p.Key == "Backquote":
		key = ui.KeyBackquote
	case len(p.Key) == 1 && p.Key[0] >= 'A' && p.Key[0] <= 'Z':
		key = ui.KeyA + ui.Key(p.Key[0]-'A')
	case len(p.Key) == 1 && p.Key[0] >= '0' && p.Key[0] <= '9':
		key = ui.Key0 + ui.Key(p.Key[0]-'0')
	default:
		return 0, 0, "", false
	}
	var mods ui.Modifiers
	parts := make([]string, 0, 5)
	add := func(on bool, m ui.Modifiers, sym string) {
		if on {
			mods |= m
			parts = append(parts, sym)
		}
	}
	sep := "+"
	if goos == "darwin" {
		sep = ""
		add(p.Ctrl, ui.Ctrl, "⌃")
		add(p.Alt, ui.Alt, "⌥")
		add(p.Mod, ui.Cmd, "⌘")
		add(p.Shift, ui.Shift, "⇧")
	} else {
		add(p.Mod || p.Ctrl, ui.Ctrl, "Ctrl")
		add(p.Alt, ui.Alt, "Alt")
		add(p.Shift, ui.Shift, "Shift")
	}
	keyLabel := p.Key
	if keyLabel == "Backquote" {
		keyLabel = "`"
	}
	parts = append(parts, keyLabel)
	return mods, key, strings.Join(parts, sep), true
}

func isEnglishMessages(m locales.Messages) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(m.Locale())), "en")
}

func (c *slotCatalogCache) railPagesFor(m locales.Messages) []stateplugins.RailPageSpec {
	if c == nil || len(c.railPages) == 0 {
		return nil
	}
	if isEnglishMessages(m) && len(c.railPagesEN) > 0 {
		return c.railPagesEN
	}
	return c.railPages
}

func (c *slotCatalogCache) panelSpecsFor(m locales.Messages) []stateplugins.PluginPanelSpec {
	if c == nil || len(c.panelSpecs) == 0 {
		return nil
	}
	if isEnglishMessages(m) && len(c.panelSpecsEN) > 0 {
		return c.panelSpecsEN
	}
	return c.panelSpecs
}

// slotCopy 返回入口在 locale 下的标题与说明：先取清单的入口文案，标题缺省用插件显示名再用插件 ID，说明缺省用插件显示名。
func slotCopy(e ExternalSlotEntry, locale string) (title, desc string) {
	t := e.Slot.Text(locale)
	return htmlhost.FirstNonEmptyStr(t.Title, e.DisplayName, e.PluginID), htmlhost.FirstNonEmptyStr(t.Description, e.DisplayName)
}

func compileRailPageSpecs(list []ExternalSlotEntry) (zhPages, enPages []stateplugins.RailPageSpec, pageSet map[string]struct{}) {
	zhPages = make([]stateplugins.RailPageSpec, 0, len(list))
	enPages = make([]stateplugins.RailPageSpec, 0, len(list))
	pageSet = make(map[string]struct{}, len(list))
	anyENOverride := false
	for _, e := range list {
		id := externalSlotKey(e.PluginID, e.Slot.ID)
		zhTitle, _ := slotCopy(e, pluginapi.LocaleZhHans)
		enTitle, _ := slotCopy(e, pluginapi.LocaleEn)
		// 页面入口的说明只用清单声明的值，不回落到插件显示名，没声明时侧栏用通用说明。
		zhDesc, enDesc := e.Slot.Text(pluginapi.LocaleZhHans).Description, e.Slot.Text(pluginapi.LocaleEn).Description
		if enTitle != zhTitle || enDesc != zhDesc {
			anyENOverride = true
		}
		ic := icons.ByName(e.Slot.Icon)
		zhPages = append(zhPages, stateplugins.RailPageSpec{
			ID:             id,
			Title:          zhTitle,
			Tooltip:        zhTitle,
			Description:    zhDesc,
			Icon:           ic,
			BadgeCount:     e.BadgeCount,
			Order:          e.Slot.Order,
			NavPlacement:   stateplugins.RailNavPlacement(e.Slot.NavPlacement),
			DefaultNavSlot: stateplugins.RailNavSlot(e.Slot.DefaultNavSlot),
		})
		enPages = append(enPages, stateplugins.RailPageSpec{
			ID:             id,
			Title:          enTitle,
			Tooltip:        enTitle,
			Description:    enDesc,
			Icon:           ic,
			BadgeCount:     e.BadgeCount,
			Order:          e.Slot.Order,
			NavPlacement:   stateplugins.RailNavPlacement(e.Slot.NavPlacement),
			DefaultNavSlot: stateplugins.RailNavSlot(e.Slot.DefaultNavSlot),
		})
		pageSet[id] = struct{}{}
	}
	zhPages = slices.Clip(zhPages)
	if !anyENOverride {
		return zhPages, zhPages, pageSet
	}
	return zhPages, slices.Clip(enPages), pageSet
}

func compilePanelSpecs(list []ExternalSlotEntry) (zhSpecs, enSpecs []stateplugins.PluginPanelSpec, kindSet map[string]struct{}) {
	zhSpecs = make([]stateplugins.PluginPanelSpec, 0, len(list))
	enSpecs = make([]stateplugins.PluginPanelSpec, 0, len(list))
	kindSet = make(map[string]struct{}, len(list))
	anyENOverride := false
	for _, e := range list {
		kindID := externalSlotKey(e.PluginID, e.Slot.ID)
		zhTitle, zhDesc := slotCopy(e, pluginapi.LocaleZhHans)
		enTitle, enDesc := slotCopy(e, pluginapi.LocaleEn)
		if enTitle != zhTitle || enDesc != zhDesc {
			anyENOverride = true
		}
		ic := icons.ByName(e.Slot.Icon)
		zhSpec := stateplugins.PluginPanelSpec{
			Kind:        kindID,
			Title:       zhTitle,
			Description: zhDesc,
			Icon:        ic,
			Multiple:    e.Slot.MultiInstance,
			Order:       e.Slot.Order,
		}
		applyPanelSpecShortcut(e, &zhSpec)
		enSpec := zhSpec
		enSpec.Title = enTitle
		enSpec.Description = enDesc
		zhSpecs = append(zhSpecs, zhSpec)
		enSpecs = append(enSpecs, enSpec)
		kindSet[kindID] = struct{}{}
	}
	zhSpecs = slices.Clip(zhSpecs)
	if !anyENOverride {
		return zhSpecs, zhSpecs, kindSet
	}
	return zhSpecs, slices.Clip(enSpecs), kindSet
}

func (a *ExternalUIAdapter) applyPanelCloseCheckOutcome(
	e ExternalSlotEntry, prompt *panelClosePrompt, outcome panelCloseCheckOutcome, checkErr error, confirmClose func(),
) {
	switch outcome {
	case panelCloseConfirm:
		if prompt != nil {
			prompt.confirmClose = confirmClose
			a.activatePanelClosePrompt(prompt)
		}
	case panelCloseFailed:
		// 关闭前校验超时或异常时绝不默认放行销毁，保留标签并提示用户重试。
		if a.cfg.Manager != nil {
			a.cfg.Manager.NotifyErrorToast(htmlhost.FirstNonEmptyStr(e.Slot.Title, e.DisplayName, e.PluginID), checkErr)
		}
	default:
		if confirmClose != nil {
			confirmClose()
		}
	}
}

func (a *ExternalUIAdapter) deleteClosePromptsMatching(pred func(*panelClosePrompt) bool) bool {
	if pred == nil {
		return false
	}
	return a.updateClosePrompts(func(next map[string]*panelClosePrompt) bool {
		changed := false
		for k, p := range next {
			if p != nil && pred(p) {
				delete(next, k)
				changed = true
			}
		}
		return changed
	})
}

func (a *ExternalUIAdapter) beginCloseCheck(key closeCheckKey, windowID string) (uint64, bool) {
	if a.pendingCloseCheck == nil {
		a.pendingCloseCheck = make(map[closeCheckKey]pendingCloseCheckEntry)
	}
	if _, exists := a.pendingCloseCheck[key]; exists {
		return 0, false
	}
	a.closeCheckSeq++
	tok := a.closeCheckSeq
	a.pendingCloseCheck[key] = pendingCloseCheckEntry{tok: tok, windowID: htmlhost.NormalizeModalWindowID(windowID)}
	return tok, true
}

func (a *ExternalUIAdapter) finishCloseCheck(key closeCheckKey, tok uint64) bool {
	if cur, exists := a.pendingCloseCheck[key]; !exists || cur.tok != tok {
		return false
	}
	delete(a.pendingCloseCheck, key)
	return true
}

func (a *ExternalUIAdapter) clearCloseCheck(key closeCheckKey) {
	delete(a.pendingCloseCheck, key)
}

func (a *ExternalUIAdapter) clearStaleCloseStateForWindow(tabID int, kind, targetWinID string) {
	key := closeCheckKey{tabID: tabID, kind: kind}
	if cur, exists := a.pendingCloseCheck[key]; exists && cur.windowID != targetWinID {
		delete(a.pendingCloseCheck, key)
	}
	if a.deleteClosePromptsMatching(func(cur *panelClosePrompt) bool {
		return cur.tabID == tabID && cur.kind == kind && htmlhost.NormalizeModalWindowID(cur.windowID) != targetWinID
	}) {
		a.notifyClosePromptChanged()
	}
}

func (a *ExternalUIAdapter) updateClosePrompts(mutate func(next map[string]*panelClosePrompt) bool) bool {
	if a == nil {
		return false
	}
	for {
		oldPtr := a.closePrompts.Load()
		next := make(map[string]*panelClosePrompt)
		if oldPtr != nil {
			for k, v := range *oldPtr {
				next[k] = v
			}
		}
		if !mutate(next) {
			return false
		}
		var nextPtr *map[string]*panelClosePrompt
		if len(next) > 0 {
			nextPtr = &next
		}
		if a.closePrompts.CompareAndSwap(oldPtr, nextPtr) {
			return true
		}
	}
}

func isBeforeCloseUnsupportedError(err error) bool {
	var pe *pluginapi.Error
	if !errors.As(err, &pe) || pe == nil {
		return false
	}
	if pe.Code == pluginapi.CodeUnsupported {
		return !strings.Contains(strings.ToLower(pe.Message), "runtime unavailable")
	}
	if pe.Code == pluginapi.CodeNotFound {
		msg := strings.ToLower(strings.TrimSpace(pe.Message))
		return strings.Contains(msg, "method") || strings.Contains(msg, "beforeclose")
	}
	return false
}

func (a *ExternalUIAdapter) hasClosePromptMatching(pred func(*panelClosePrompt) bool) bool {
	if a == nil || pred == nil {
		return false
	}
	cur := a.closePrompts.Load()
	if cur == nil {
		return false
	}
	for _, p := range *cur {
		if p != nil && pred(p) {
			return true
		}
	}
	return false
}
