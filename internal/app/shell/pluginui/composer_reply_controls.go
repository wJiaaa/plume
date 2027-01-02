// composer_reply_controls.go 提供按停靠区分流的 composer_item、按消息目标定向的 reply_action（含休眠冷启回落）与输入框快捷键解析触发。
package pluginui

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/app/shell/pluginui/nativeslots"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/ui/engines/pluginsurface"
)

func composerSurfacePlacement(surf pluginsurface.Surface) uischema.ComposerPlacement {
	if surf.Document.ComposerControl != nil {
		return surf.Document.ComposerControl.EffectivePlacement()
	}
	return uischema.ComposerPlacementLeading
}

func composerSlotDeclPlacement(decl pluginapi.UISlotDecl, cached *uischema.Document) uischema.ComposerPlacement {
	if cached != nil && cached.ComposerControl != nil {
		return cached.ComposerControl.EffectivePlacement()
	}
	if strings.EqualFold(strings.TrimSpace(decl.Placement), string(uischema.ComposerPlacementTrailing)) {
		return uischema.ComposerPlacementTrailing
	}
	return uischema.ComposerPlacementLeading
}

func appendStaticShortcutHint(tip, rawShortcut string) string {
	rawShortcut = strings.TrimSpace(rawShortcut)
	if rawShortcut == "" {
		return tip
	}
	if _, _, hint, ok := resolvePanelShortcut(rawShortcut, runtime.GOOS); ok && hint != "" && !strings.Contains(tip, hint) {
		return tip + " " + hint
	}
	return tip
}

func (a *ExternalUIAdapter) buildComposerItemsWithPlacement(sessionID string, want uischema.ComposerPlacement) bool {
	if a == nil {
		return false
	}
	var hasLive bool
	if a.cfg.Surfaces != nil {
		hasLive = a.cfg.Surfaces.BuildSlotForSessionFiltered(uischema.SlotComposerItem, sessionID, func(surf pluginsurface.Surface) bool {
			return composerSurfacePlacement(surf) == want
		})
	}
	hasStatic := nativeslots.BuildStaticComposerButtons(func() []nativeslots.StaticComposerButton {
		if a.cfg.Surfaces != nil {
			_ = a.cfg.Surfaces.Rev()
		}
		if a.cfg.CatalogVersionFn != nil {
			_ = a.cfg.CatalogVersionFn()
		}
		loc := pluginapi.NormalizeLocale(i18n.Locale())
		slots := a.slotsByKind(pluginapi.UISlotComposerItem, "")
		if len(slots) == 0 {
			return nil
		}
		liveOwned := make(map[string]struct{})
		for _, surf := range a.nativeSurfacesBySlot(uischema.SlotComposerItem, "") {
			if surf.SessionID != "" && surf.SessionID != sessionID {
				continue
			}
			liveOwned[surf.Owner+"\x00"+surf.Document.ID] = struct{}{}
		}
		var out []nativeslots.StaticComposerButton
		for _, e := range slots {
			if strings.TrimSpace(e.Slot.Icon) == "" {
				continue
			}
			if _, has := liveOwned[e.PluginID+"\x00"+e.Slot.ID]; has {
				continue
			}
			iconName := strings.TrimSpace(e.Slot.Icon)
			tip := htmlhost.FirstNonEmptyStr(e.Slot.Text(loc).Title, e.DisplayName, e.Slot.ID)
			var cachedPtr *uischema.Document
			if a.cfg.Manager != nil {
				if cached, cachedLoc, ok := a.cfg.Manager.CachedComposerItem(e.PluginID, e.Slot.ID, e.Generation); ok {
					cachedPtr = &cached
					if cached.Disabled && cached.ComposerControl == nil {
						continue
					}
					if ic := strings.TrimSpace(cached.Icon); ic != "" {
						iconName = ic
					}
					if tt := strings.TrimSpace(cached.Tooltip); tt != "" && pluginapi.NormalizeLocale(cachedLoc) == loc {
						tip = tt
					}
				}
			}
			if composerSlotDeclPlacement(e.Slot, cachedPtr) != want {
				continue
			}
			tip = appendStaticShortcutHint(tip, e.Slot.Shortcut)
			out = append(out, nativeslots.StaticComposerButton{
				Key:        externalSlotKey(e.PluginID, e.Slot.ID),
				PluginID:   e.PluginID,
				SlotID:     e.Slot.ID,
				Generation: e.Generation,
				Icon:       iconName,
				Tooltip:    tip,
			})
		}
		return out
	}, func(btn nativeslots.StaticComposerButton) {
		if e, ok := a.findSlot(pluginapi.UISlotComposerItem, btn.Key); ok {
			a.fireAction(e, "click", sessionID, nil)
		}
	})
	return hasLive || hasStatic
}

// BuildReplyActionsForTarget 按会话与单条回复目标渲染 reply_action（优先实时文档，未运行插件回落清单静态图标按钮并在点击时按需唤醒）。
func (a *ExternalUIAdapter) BuildReplyActionsForTarget(sessionID, targetID string) bool {
	if a == nil {
		return false
	}
	var hasLive bool
	if a.cfg.Surfaces != nil {
		hasLive = a.cfg.Surfaces.BuildReplyActionsForTarget(sessionID, targetID)
	}
	hasStatic := nativeslots.BuildStaticReplyActionButtons(targetID, func() []nativeslots.StaticComposerButton {
		if a.cfg.Surfaces != nil {
			_ = a.cfg.Surfaces.Rev()
		}
		if a.cfg.CatalogVersionFn != nil {
			_ = a.cfg.CatalogVersionFn()
		}
		loc := pluginapi.NormalizeLocale(i18n.Locale())
		slots := a.slotsByKind(pluginapi.UISlotReplyAction, "")
		if len(slots) == 0 {
			return nil
		}
		liveOwned := make(map[string]struct{})
		for _, surf := range a.nativeSurfacesBySlot(uischema.SlotReplyAction, "") {
			if surf.SessionID != "" && surf.SessionID != sessionID {
				continue
			}
			liveOwned[surf.Owner+"\x00"+surf.Document.ID] = struct{}{}
		}
		var out []nativeslots.StaticComposerButton
		for _, e := range slots {
			if strings.TrimSpace(e.Slot.Icon) == "" {
				continue
			}
			if _, has := liveOwned[e.PluginID+"\x00"+e.Slot.ID]; has {
				continue
			}
			out = append(out, nativeslots.StaticComposerButton{
				Key:        externalSlotKey(e.PluginID, e.Slot.ID),
				PluginID:   e.PluginID,
				SlotID:     e.Slot.ID,
				Generation: e.Generation,
				Icon:       strings.TrimSpace(e.Slot.Icon),
				Tooltip:    htmlhost.FirstNonEmptyStr(e.Slot.Text(loc).Title, e.DisplayName, e.Slot.ID),
			})
		}
		return out
	}, func(btn nativeslots.StaticComposerButton) {
		if e, ok := a.findSlot(pluginapi.UISlotReplyAction, btn.Key); ok {
			var payload map[string]any
			if strings.TrimSpace(targetID) != "" {
				payload = map[string]any{"target": strings.TrimSpace(targetID)}
			}
			a.fireAction(e, "click", sessionID, payload)
		}
	})
	return hasLive || hasStatic
}

// HasActiveReplyActionForTarget 响应式判断目标回复是否命中任何要求保持底栏常显的激活态插件动作。
func (a *ExternalUIAdapter) HasActiveReplyActionForTarget(sessionID, targetID string) bool {
	if a == nil || a.cfg.Surfaces == nil {
		return false
	}
	return a.cfg.Surfaces.HasActiveReplyActionForTarget(sessionID, targetID)
}

func (a *ExternalUIAdapter) speechReplySlots(sessionID string) []ExternalSlotEntry {
	if a == nil {
		return nil
	}
	slots := a.slotsByKind(pluginapi.UISlotReplyAction, "")
	if len(slots) == 0 {
		return nil
	}
	hidden := make(map[string]struct{})
	for _, surf := range a.nativeSurfacesBySlot(uischema.SlotReplyAction, "") {
		if surf.SessionID != "" && sessionID != "" && surf.SessionID != sessionID {
			continue
		}
		if surf.Document.Disabled && len(surf.Document.Nodes) == 0 {
			hidden[surf.Owner+"\x00"+surf.Document.ID] = struct{}{}
		}
	}
	var out []ExternalSlotEntry
	for _, e := range slots {
		if !e.HasAudioIO {
			continue
		}
		if _, hide := hidden[e.PluginID+"\x00"+e.Slot.ID]; hide {
			continue
		}
		out = append(out, e)
	}
	return out
}

// HasReplySpeech 响应式报告是否存在已启用、具备 audio.io 能力且声明了 reply_action 槽位的外部发音插件。
func (a *ExternalUIAdapter) HasReplySpeech() bool {
	if a == nil {
		return false
	}
	if a.cfg.Surfaces != nil {
		_ = a.cfg.Surfaces.Rev()
	}
	if a.cfg.CatalogVersionFn != nil {
		_ = a.cfg.CatalogVersionFn()
	}
	return len(a.speechReplySlots("")) > 0
}

func (a *ExternalUIAdapter) activeReplySpeechTargetLocked(sessionID string, reactive bool) string {
	if a == nil || a.cfg.Surfaces == nil {
		return ""
	}
	if reactive {
		_ = a.cfg.Surfaces.Rev()
	}
	slots := a.speechReplySlots(sessionID)
	if len(slots) == 0 {
		return ""
	}
	allowed := make(map[string]struct{}, len(slots))
	for _, e := range slots {
		allowed[e.PluginID+"\x00"+e.Slot.ID] = struct{}{}
	}
	for _, surf := range a.nativeSurfacesBySlot(uischema.SlotReplyAction, "") {
		if surf.SessionID != "" && sessionID != "" && surf.SessionID != sessionID {
			continue
		}
		if _, ok := allowed[surf.Owner+"\x00"+surf.Document.ID]; !ok {
			continue
		}
		ra := surf.Document.ReplyAction
		if ra != nil && ra.KeepVisibleWhenActive {
			if target := strings.TrimSpace(ra.ActiveTarget); target != "" {
				return target
			}
		}
	}
	return ""
}

// ActiveReplySpeechTarget 响应式返回当前正在播放的外部发音条目目标标识；无播放或暂停态返回空串。
func (a *ExternalUIAdapter) ActiveReplySpeechTarget(sessionID string) string {
	return a.activeReplySpeechTargetLocked(strings.TrimSpace(sessionID), true)
}

// SpeakReplyText 通过标准 slot.invoke 契约触发外置语音插件朗读短文本（支持运行态直接切播与休眠态一步冷启唤醒）。
func (a *ExternalUIAdapter) SpeakReplyText(sessionID, targetID, text, kind string) bool {
	target := strings.TrimSpace(targetID)
	cleanText := strings.TrimSpace(text)
	if target == "" || cleanText == "" {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	slots := a.speechReplySlots(sid)
	if len(slots) == 0 {
		return false
	}
	payload := map[string]any{
		"target": target,
		"text":   cleanText,
	}
	if cleanKind := strings.TrimSpace(kind); cleanKind != "" {
		payload["kind"] = cleanKind
	}
	a.fireAction(slots[0], "speak_text", sid, payload)
	return true
}

// StopReplySpeech 仅当外部语音插件当前存在匹配目标或前缀的活跃播放时发送 stop_speak，避免切卡或卸载误唤醒休眠插件。
func (a *ExternalUIAdapter) StopReplySpeech(sessionID, targetID, targetPrefix string) bool {
	sid := strings.TrimSpace(sessionID)
	target := strings.TrimSpace(targetID)
	prefix := strings.TrimSpace(targetPrefix)
	active := a.activeReplySpeechTargetLocked(sid, false)
	if active == "" {
		return false
	}
	if target != "" && active != target {
		return false
	}
	if prefix != "" && !strings.HasPrefix(active, prefix) {
		return false
	}
	slots := a.speechReplySlots(sid)
	if len(slots) == 0 {
		return false
	}
	payload := map[string]any{}
	if target != "" {
		payload["target"] = target
	}
	if prefix != "" {
		payload["targetPrefix"] = prefix
	}
	a.fireAction(slots[0], "stop_speak", sid, payload)
	return true
}

// ComposerShortcutSpecs 汇总已启用插件声明的 composer_item 应用内快捷键（实时文档 ComposerControl.Shortcut 优先于清单默认值）。
func (a *ExternalUIAdapter) ComposerShortcutSpecs() []stateplugins.PluginComposerShortcutSpec {
	if a == nil {
		return nil
	}
	slots := a.slotsByKind(pluginapi.UISlotComposerItem, "")
	if len(slots) == 0 {
		return nil
	}
	liveShortcut := make(map[string]string)
	for _, surf := range a.nativeSurfacesBySlot(uischema.SlotComposerItem, "") {
		if surf.Document.ComposerControl != nil && strings.TrimSpace(surf.Document.ComposerControl.Shortcut) != "" {
			liveShortcut[surf.Owner+"\x00"+surf.Document.ID] = strings.TrimSpace(surf.Document.ComposerControl.Shortcut)
		}
	}
	var out []stateplugins.PluginComposerShortcutSpec
	for _, e := range slots {
		raw := strings.TrimSpace(e.Slot.Shortcut)
		if override, ok := liveShortcut[e.PluginID+"\x00"+e.Slot.ID]; ok {
			raw = override
		}
		if raw == "" {
			continue
		}
		mods, key, hint, ok := resolvePanelShortcut(raw, runtime.GOOS)
		if !ok {
			continue
		}
		out = append(out, stateplugins.PluginComposerShortcutSpec{
			PluginID:     e.PluginID,
			SlotID:       e.Slot.ID,
			ShortcutHint: hint,
			ShortcutMods: mods,
			ShortcutKey:  key,
		})
	}
	return out
}

// TriggerComposerItemShortcut 触发指定插件 composer_item 槽位动作：在线态经真实手势提交实时文档动作，休眠态自动按需唤醒。
func (a *ExternalUIAdapter) TriggerComposerItemShortcut(pluginID, slotID, sessionID string) bool {
	if a == nil {
		return false
	}
	pid := strings.TrimSpace(pluginID)
	sid := strings.TrimSpace(slotID)
	if pid == "" || sid == "" {
		return false
	}
	if a.cfg.Surfaces != nil {
		var chosen *pluginsurface.Surface
		for _, surf := range a.nativeSurfacesBySlot(uischema.SlotComposerItem, "") {
			if surf.Owner != pid || surf.Document.ID != sid {
				continue
			}
			if surf.SessionID == sessionID {
				cp := surf
				chosen = &cp
				break
			}
			if surf.SessionID == "" && chosen == nil {
				cp := surf
				chosen = &cp
			}
		}
		if chosen != nil && !chosen.Document.Disabled {
			return a.cfg.Surfaces.SubmitActionForRevisionTargetInSession(*chosen, "shortcut", chosen.Document.ID, "", sessionID) == nil
		}
	}
	if e, ok := a.findSlot(pluginapi.UISlotComposerItem, externalSlotKey(pid, sid)); ok {
		a.fireAction(e, "click", sessionID, nil)
		return true
	}
	return false
}
