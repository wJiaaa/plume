// tweak_bar.go 实现 plume.tweak 的原生旋钮栏 UI（支持 slider/number/toggle/select/color/text），
// 调节参数实时推送给预览页重绘，仅当用户主动点击「发送修改」按钮时才将改动摘要发送给模型。
package preview

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/preview"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildTweakBar(
	r ui.Reader[theme.Palette],
	c *ui.Context,
	keyPrefix string,
	snap domain.Snapshot,
	revFn func() [2]uint64,
) {
	if snap.Tweak == nil || len(snap.Tweak.Groups) == 0 {
		return
	}
	appReduced := p.app != nil && p.app.ReduceMotion()

	rt := p.hostMgr.cardSnapshot(snap.ID)
	vals := make(map[string]any, len(rt.tweakValues))
	for k, v := range rt.tweakValues {
		vals[k] = v
	}

	updateValue := func(key string, val any) {
		wasDirty := p.hostMgr.cardSnapshot(snap.ID).tweakDirty
		cp := p.hostMgr.updateTweakValue(snap.ID, key, val)
		p.hostMgr.ApplyTweaksToLiveWebView(snap.ID, cp)
		// 首次变脏时通过信号驱动底部重置/发送按钮的 DisabledFunc，控件本身常驻零失焦。
		if !wasDirty {
			p.bumpUI()
		}
	}

	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	ui.Column().Key(keyPrefix+"-tweak-bar").Style(
		s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space10), s.BorderWidth(1, 0, 0, 0),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Background(cur.Sidebar), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		for _, grp := range snap.Tweak.Groups {
			g := grp
			ui.Column().Key(keyPrefix+"-tg-"+g.ID).Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
				ui.Text(g.Title).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightSemibold), s.TextColor(inkMuted))
				for _, ctrl := range g.Controls {
					ct := ctrl
					curVal := vals[ct.Key]
					if curVal == nil {
						curVal = ct.Value
					}
					p.buildTweakControlRow(r, snap.ID, keyPrefix+"-tc-"+ct.Key, ct, curVal, appReduced, updateValue)
				}
			})
		}

		// 底部操作栏：重置 + 仅点击「发送修改」才把修改摘要发送给模型。
		ui.Row().Key(keyPrefix+"-tweak-actions").Style(
			s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center), s.Gap(theme.Space6),
		).Children(func() {
			action.Button(action.ButtonSpec{
				Key:       keyPrefix + "-tweak-reset",
				LabelFunc: func() string { return locales.In(c.Locale()).PreviewWebTweakReset() },
				Icon:      icons.RotateCcw, Tone: action.ToneGhost, Size: action.SizeXS,
				DisabledFunc: func() bool {
					_ = revFn()
					return !p.hostMgr.cardSnapshot(snap.ID).tweakDirty
				},
				OnClick: func() {
					p.resetTweaks(snap)
					p.bumpUI()
				},
			})
			action.Button(action.ButtonSpec{
				Key:       keyPrefix + "-tweak-send",
				LabelFunc: func() string { return locales.In(c.Locale()).PreviewWebTweakSend() },
				Icon:      icons.Send, Tone: action.TonePrimary, Size: action.SizeXS,
				DisabledFunc: func() bool {
					_ = revFn()
					return !p.hostMgr.cardSnapshot(snap.ID).tweakDirty || p.isSessionReadOnlyMain(snap.SessionID)
				},
				OnClick: func() {
					p.SendTweakChanges(snap, locales.In(ui.Untrack(c.Locale)))
					p.bumpUI()
				},
			})
		})
	})
}

func (p *Plugin) buildTweakControlRow(
	r ui.Reader[theme.Palette],
	snapID string,
	key string,
	ctrl domain.TweakControl,
	curVal any,
	appReduced bool,
	onChange func(string, any),
) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
		ui.Text(ctrl.Label).Style(
			s.FontSize(theme.FontCaption), s.TextColor(ink), s.Width(112),
			s.SingleLine(true), s.Ellipsis("…"), s.NoShrink(true),
		)
		switch ctrl.Type {
		case domain.TweakToggle:
			checked, _ := curVal.(bool)
			sig := p.tweakBoolSig(snapID, ctrl.Key, checked)
			form.Switch(key+"-sw", ctrl.Label, sig, appReduced, func(v bool) { onChange(ctrl.Key, v) })
		case domain.TweakSlider:
			fv := toFloat64(curVal, ctrl.Min)
			sig := p.tweakFloatSig(snapID, ctrl.Key, fv)
			form.Slider(form.SliderSpec{
				Key: key + "-sl", Label: ctrl.Label, Value: sig, Min: ctrl.Min, Max: ctrl.Max, Width: 148,
				OnChange: func(v float64) { onChange(ctrl.Key, v) },
			})
			ui.Text(func() string { return fmt.Sprintf("%.2g", sig.Get()) }).Style(s.FontSize(theme.FontLabel), s.TextColor(inkMuted))
		case domain.TweakNumber:
			fv := toFloat64(curVal, ctrl.Min)
			sig := p.tweakFloatSig(snapID, ctrl.Key, fv)
			form.NumberField(form.NumberFieldSpec{
				Key: key + "-num", Label: ctrl.Label, Value: sig, Min: ctrl.Min, Max: ctrl.Max, Step: ctrl.Step,
				OnChange: func(v float64) { onChange(ctrl.Key, v) },
			})
		case domain.TweakSelect:
			curStr := fmt.Sprint(curVal)
			sig := p.tweakTextSig(snapID, ctrl.Key, curStr)
			ui.Row().Style(s.Grow(1), s.Wrap(true), s.Gap(theme.Space4)).Children(func() {
				for _, opt := range ctrl.Options {
					o := opt
					action.Chip(action.ChipSpec{
						Key:          key + "-opt-" + o.Value,
						Label:        o.Label,
						SelectedFunc: func() bool { return sig.Get() == o.Value },
						OnClick: func() {
							sig.Set(o.Value)
							onChange(ctrl.Key, o.Value)
						},
					})
				}
			})
		case domain.TweakColor, domain.TweakText:
			strVal := ""
			if curVal != nil {
				strVal = fmt.Sprint(curVal)
			}
			sig := p.tweakTextSig(snapID, ctrl.Key, strVal)
			ui.Row().Style(s.Grow(1), s.MinWidth(100)).Children(func() {
				_, _ = form.TextField(form.TextFieldSpec{
					BoxKey: key + "-box", InputKey: key + "-in", Value: sig, Label: ctrl.Label,
					Height: theme.HeightSM, FontSize: theme.FontCaption,
					OnChange: func(v string) { onChange(ctrl.Key, v) },
				})
			})
		}
	})
}

func (p *Plugin) resetTweaks(snap domain.Snapshot) {
	if snap.Tweak == nil {
		return
	}
	defaults := map[string]any{}
	for _, g := range snap.Tweak.Groups {
		for _, ct := range g.Controls {
			defaults[ct.Key] = ct.Value
		}
	}
	p.hostMgr.resetTweakValues(snap.ID, defaults)
	p.syncTweakSignalsOnEvent(snap)
	p.hostMgr.ApplyTweaksToLiveWebView(snap.ID, defaults)
}

// SendTweakChanges 仅在用户点击「发送修改」时将旋钮栏改动摘要发送给当前会话模型。
func (p *Plugin) SendTweakChanges(snap domain.Snapshot, m locales.Messages) {
	rt := p.hostMgr.cardSnapshot(snap.ID)
	if !rt.tweakDirty {
		return
	}
	vals := make(map[string]any, len(rt.tweakValues))
	for k, v := range rt.tweakValues {
		vals[k] = v
	}

	// 同步持久化最新旋钮值，并组装简洁可读的参数修改消息发给模型。
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var lines []string
	for _, k := range keys {
		lines = append(lines, fmt.Sprintf("- %s = %v", k, vals[k]))
	}
	msgText := fmt.Sprintf("我调整了交互预览「%s」(%s) 的参数，请按这些参数更新实现：\n%s", snap.Title, snap.ID, strings.Join(lines, "\n"))
	existingState := snap.State
	if latest, ok := p.store.Get(snap.ID); ok && len(latest.State) > 0 {
		existingState = latest.State
	}
	if mergedRaw, err := mergeTweakValuesIntoState(existingState, vals); err == nil {
		_, _ = p.store.UpdateState(snap.ID, mergedRaw, false)
	}
	if err := p.sendMessageToSessionOnMain(snap.SessionID, msgText); err != nil {
		p.notifyToast(err.Error(), true)
		return
	}
	p.hostMgr.clearTweakDirty(snap.ID)
	p.notifyToast(m.PreviewWebTweakSent(), false)
}

// mergeTweakValuesIntoState 将旋钮栏键值合并进现有 plume.state JSON 对象中，保留页面其他非旋钮状态字段。
func mergeTweakValuesIntoState(existing json.RawMessage, tweaks map[string]any) (json.RawMessage, error) {
	merged := map[string]any{}
	if trimmed := strings.TrimSpace(string(existing)); trimmed != "" {
		_ = json.Unmarshal([]byte(trimmed), &merged)
		if merged == nil {
			merged = map[string]any{}
		}
	}
	for k, v := range tweaks {
		merged[k] = v
	}
	raw, err := json.Marshal(merged)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

func toFloat64(v any, fallback float64) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	default:
		return fallback
	}
}

func (h *WebViewHost) setTweakOpen(snapID string, open bool) {
	h.mutate(func(next *hostState) bool {
		rt := next.ensureCard(snapID)
		rt.tweakOpen = open
		next.cards[snapID] = rt
		return true
	})
}

func (h *WebViewHost) mergeTweakDefaults(snapID string, snap domain.Snapshot) {
	h.mutate(func(next *hostState) bool {
		rt := next.ensureCard(snapID)
		vals := maps.Clone(rt.tweakValues)
		if vals == nil {
			vals = map[string]any{}
		}
		for _, g := range snap.Tweak.Groups {
			for _, ctrl := range g.Controls {
				if _, exists := vals[ctrl.Key]; !exists {
					vals[ctrl.Key] = ctrl.Value
				}
			}
		}
		rt.tweakValues = vals
		next.cards[snapID] = rt
		return true
	})
}

func (h *WebViewHost) setLastError(snapID, msg string) {
	h.mutate(func(next *hostState) bool {
		rt := next.ensureCard(snapID)
		rt.lastErr = msg
		next.cards[snapID] = rt
		return true
	})
}

func (h *WebViewHost) updateTweakValue(snapID, key string, val any) map[string]any {
	var cp map[string]any
	h.mutate(func(next *hostState) bool {
		rt := next.ensureCard(snapID)
		vals := maps.Clone(rt.tweakValues)
		if vals == nil {
			vals = map[string]any{}
		}
		vals[key] = val
		rt.tweakValues = vals
		rt.tweakDirty = true
		next.cards[snapID] = rt
		cp = maps.Clone(vals)
		return true
	})
	return cp
}

func (h *WebViewHost) resetTweakValues(snapID string, defaults map[string]any) {
	h.mutate(func(next *hostState) bool {
		rt := next.ensureCard(snapID)
		rt.tweakValues = maps.Clone(defaults)
		rt.tweakDirty = false
		next.cards[snapID] = rt
		return true
	})
}

func (h *WebViewHost) clearTweakDirty(snapID string) {
	h.mutate(func(next *hostState) bool {
		rt, ok := next.cards[snapID]
		if !ok || !rt.tweakDirty {
			return false
		}
		rt.tweakDirty = false
		next.cards[snapID] = rt
		return true
	})
}
