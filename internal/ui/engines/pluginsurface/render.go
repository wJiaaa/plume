// render.go 实现 12 类原生轻槽位的零 WebView 自适应 Retained 渲染入口（紧凑行、轻条幅、轻徽标、轻卡片与侧栏）。
package pluginsurface

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

func (st *State) mountScopedSurfaceList(scopeKey string, fetch func() []Surface, container func(children func()), renderOne func(Surface)) {
	scopeRev := st.watchScope(scopeKey, fetch)
	docKeys := ui.NewMemoFunc(func() []string {
		_ = scopeRev.Get()
		cur := fetch()
		if len(cur) == 0 {
			return nil
		}
		out := make([]string, len(cur))
		for i, surf := range cur {
			out[i] = surfaceDocKey(surf)
		}
		return out
	}, slices.Equal)
	ui.Show(func() bool { return len(docKeys.Get()) > 0 }, func() {
		container(func() {
			ui.For(docKeys, func(k string) string { return k }, func(dk string) {
				docRev := st.watchScope("doc:"+scopeKey+"\x00"+dk, func() []Surface {
					return findSurfaceByDocKey(fetch(), dk)
				})
				ui.DynamicOn(docRev.Get, func(_ uint64) {
					if found := findSurfaceByDocKey(fetch(), dk); len(found) > 0 {
						renderOne(found[0])
					}
				})
			})
		})
	})
}

// BuildSlot 按原生轻槽位类型挂载全局作用域响应式 Retained 渲染器，并在 SetSurfaces 更新时自动增量重绘；
// 返回挂载时刻该槽位是否已有活跃快照，空槽位时不产出任何可见元素。
func (st *State) BuildSlot(slot uischema.SlotKind) bool {
	return st.BuildSlotForSession(slot, "")
}

// BuildSlotForSession 按原生轻槽位类型与可选会话作用域挂载响应式 Retained 渲染器，
// 全局文档（SessionID == ""）与匹配 sessionID 的会话私有文档同时可见。
func (st *State) BuildSlotForSession(slot uischema.SlotKind, sessionID string) bool {
	if st == nil || !slot.IsNativeSlot() {
		return false
	}
	isInline := slot == uischema.SlotComposerChip ||
		slot == uischema.SlotComposerItem ||
		slot == uischema.SlotSessionToolbar ||
		slot == uischema.SlotTurnFooter ||
		slot == uischema.SlotReplyAction
	fetch := func() []Surface {
		cur := st.slotSurfacesForSession(slot, sessionID)
		if isInline {
			return visibleInlineSurfaces(cur)
		}
		return cur
	}
	has := len(fetch()) > 0
	scopeKey := "slot:" + string(slot) + "\x00" + sessionID
	switch {
	case isInline:
		st.mountScopedSurfaceList(scopeKey, fetch, func(children func()) {
			ui.Row().Key("pslot-"+string(slot)).Style(s.Wrap(true), s.Align(s.Center), s.Gap(theme.Space6)).Children(children)
		}, func(surf Surface) { st.buildInlineSurface(surf) })
	case slot == uischema.SlotSessionMark:
		st.mountScopedSurfaceList(scopeKey, fetch, func(children func()) {
			ui.Row().Key("pslot-"+string(slot)).Style(s.Wrap(true), s.Align(s.Center), s.Gap(theme.Space4)).Children(children)
		}, func(surf Surface) { st.buildMarkSurface(surf) })
	case slot == uischema.SlotWelcomeLine || slot == uischema.SlotComposerHint || slot == uischema.SlotDeleteNote:
		st.mountScopedSurfaceList(scopeKey, fetch, func(children func()) {
			ui.Column().Key("pslot-"+string(slot)).Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(children)
		}, func(surf Surface) { st.buildBannerSurface(surf) })
	case slot == uischema.SlotPageSidebar:
		st.mountScopedSurfaceList(scopeKey, fetch, func(children func()) {
			ui.Column().Key("pslot-"+string(slot)).Style(s.Width(s.Fill), s.Gap(theme.Space10)).Children(children)
		}, func(surf Surface) { st.BuildPageSidebar("", surf) })
	default:
		st.mountScopedSurfaceList(scopeKey, fetch, func(children func()) {
			ui.Column().Key("pslot-"+string(slot)).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(children)
		}, func(surf Surface) { st.BuildSurfaceCard(surf) })
	}
	return has
}

// BuildEnvSections 挂载指定会话环境卡片位置（EnvPosition）的响应式环境区块渲染器；
// 返回挂载时刻是否存在文档，空态时零节点输出并在快照更新后自动呈现。
func (st *State) BuildEnvSections(pos uischema.EnvPosition) bool {
	if st == nil || !pos.Valid() {
		return false
	}
	fetch := func() []Surface { return st.envSectionSurfaces(pos) }
	has := len(fetch()) > 0
	st.mountScopedSurfaceList("env:"+string(pos), fetch, func(children func()) {
		ui.Column().Key("pslot-env-"+string(pos)).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(children)
	}, func(surf Surface) { st.BuildSurfaceCard(surf) })
	return has
}

// BuildNativeSettings 挂载指定纯 Go 插件的 native_settings 原生配置表单响应式渲染器；
// 返回挂载时刻是否存在文档，空态时零节点输出并在快照更新后自动呈现。
func (st *State) BuildNativeSettings(owner string) bool {
	if st == nil || owner == "" {
		return false
	}
	fetch := func() []Surface { return st.nativeSettingsSurfaces(owner) }
	has := len(fetch()) > 0
	st.mountScopedSurfaceList("settings:"+owner, fetch, func(children func()) {
		ui.Column().Key("pslot-settings-"+owner).Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(children)
	}, func(surf Surface) { st.buildNativeSettingsSurface(surf) })
	return has
}

// BuildSurfaceCard 渲染单份原生轻文档卡片，完整呈现来源标识、标题副标题、12 类声明式节点及校验反馈。
func (st *State) BuildSurfaceCard(surf Surface) {
	r := theme.Reader()
	doc := surf.Document
	keyPrefix := surfaceKeyPrefix(surf)
	ownerLabel := surfaceOwnerLabel(surf)

	variant := display.CardSurface
	if doc.Slot == uischema.SlotNativeSettings || doc.Slot == uischema.SlotEnvSection {
		variant = display.CardElevated
	}

	card := display.Card(display.CardSpec{
		Key:     keyPrefix,
		Variant: variant,
		PadY:    theme.Space10,
		PadX:    theme.Space12,
		Gap:     theme.Space8,
	}, func() {
		ui.Row().Key(keyPrefix+"-meta").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Text("插件 · "+ownerLabel).Style(
				s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium),
				s.TextColor(theme.ColorOf(r, colorInkMuted)), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
			if badge := strings.TrimSpace(doc.Badge); badge != "" {
				display.Badge(display.BadgeSpec{
					Key:      keyPrefix + "-badge",
					Text:     func() string { return badge },
					Tone:     display.BadgeNeutral,
					FontSize: theme.FontMicro,
				})
			}
		})
		if title := strings.TrimSpace(doc.Title); title != "" {
			ui.Text(title).Style(s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightSemibold), s.TextColor(theme.ColorOf(r, colorInk)))
		}
		if sub := strings.TrimSpace(doc.Subtitle); sub != "" {
			ui.Text(sub).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(theme.ColorOf(r, colorInkMuted)))
		}
		st.buildNodes(keyPrefix, surf, doc.Nodes, false)
		st.buildValidationSummary(surf)
	})
	if doc.Disabled {
		card.Style(s.Opacity(0.55))
	}
	if tip := strings.TrimSpace(doc.Tooltip); tip != "" {
		card.Tooltip(tip)
	}
}

func (st *State) buildInlineSurface(surf Surface) {
	doc := surf.Document
	keyPrefix := surfaceKeyPrefix(surf)
	if len(doc.Nodes) == 0 {
		if isIconOnlySurface(doc) {
			st.renderIconOnlyComposerButton(keyPrefix, surf)
			return
		}
		label := inlineLabel(doc)
		if label == "" {
			return
		}
		owner, gen, docID, rev := surf.Owner, surf.Generation, doc.ID, surf.Revision
		action.Chip(action.ChipSpec{
			Key:      keyPrefix + "-chip",
			Label:    label,
			Tooltip:  inlineTooltip(surf),
			Height:   theme.HeightXS,
			PadX:     theme.Space8,
			FontSize: theme.FontLabel,
			Disabled: doc.Disabled,
			OnClick: func() {
				_ = st.submitUIAction(owner, gen, docID, rev, docID, false)
			},
		})
		return
	}

	r := theme.Reader()
	attrs := []s.Attr{s.Align(s.Center), s.Wrap(true), s.Gap(theme.Space6)}
	if doc.Disabled {
		attrs = append(attrs, s.Opacity(0.55))
	}
	row := ui.Row().Key(keyPrefix).Style(attrs...)
	if tip := inlineTooltip(surf); tip != "" {
		row.Tooltip(tip)
	}
	row.Children(func() {
		if title := strings.TrimSpace(doc.Title); title != "" {
			ui.Text(title).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(theme.ColorOf(r, colorInkMuted)), s.SingleLine(true))
		}
		if badge := strings.TrimSpace(doc.Badge); badge != "" {
			display.Badge(display.BadgeSpec{
				Key:      keyPrefix + "-badge",
				Text:     func() string { return badge },
				Tone:     display.BadgeNeutral,
				FontSize: theme.FontMicro,
			})
		}
		st.buildNodes(keyPrefix, surf, doc.Nodes, true)
		st.buildValidationSummary(surf)
	})
}

func (st *State) buildMarkSurface(surf Surface) {
	doc := surf.Document
	keyPrefix := surfaceKeyPrefix(surf)
	if len(doc.Nodes) == 0 {
		label := inlineLabel(doc)
		if label == "" {
			return
		}
		el := display.Badge(display.BadgeSpec{
			Key:      keyPrefix + "-mark",
			Text:     func() string { return label },
			Tone:     display.BadgeInfo,
			Dot:      true,
			FontSize: theme.FontMicro,
		})
		if tip := inlineTooltip(surf); tip != "" {
			el.Tooltip(tip)
		}
		return
	}
	row := ui.Row().Key(keyPrefix).Style(s.Align(s.Center), s.Wrap(true), s.Gap(theme.Space4))
	if tip := inlineTooltip(surf); tip != "" {
		row.Tooltip(tip)
	}
	row.Children(func() {
		if label := inlineLabel(doc); label != "" {
			display.Badge(display.BadgeSpec{
				Key:      keyPrefix + "-mark",
				Text:     func() string { return label },
				Tone:     display.BadgeInfo,
				Dot:      true,
				FontSize: theme.FontMicro,
			})
		}
		st.buildNodes(keyPrefix, surf, doc.Nodes, true)
	})
}

func (st *State) buildBannerSurface(surf Surface) {
	r := theme.Reader()
	doc := surf.Document
	keyPrefix := surfaceKeyPrefix(surf)
	isDelete := doc.Slot == uischema.SlotDeleteNote
	attrs := []s.Attr{
		s.Width(s.Fill),
		s.Padding(theme.Space8, theme.Space10),
		s.Gap(theme.Space4),
		s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			bg, border := cur.Card, cur.LineSoft
			if isDelete {
				bg = cur.Danger.Alpha(theme.Lerp(0.06, 0.10, cur.DarkMix))
				border = cur.Danger.Alpha(theme.Lerp(0.24, 0.34, cur.DarkMix))
			}
			return s.Of(s.Radius(cur.RBtn), s.Background(bg), s.BorderColor(border))
		}),
	}
	if doc.Disabled {
		attrs = append(attrs, s.Opacity(0.55))
	}
	banner := ui.Column().Key(keyPrefix).Style(attrs...)
	if tip := strings.TrimSpace(doc.Tooltip); tip != "" {
		banner.Tooltip(tip)
	}
	banner.Children(func() {
		title := strings.TrimSpace(doc.Title)
		badge := strings.TrimSpace(doc.Badge)
		if title != "" || badge != "" {
			ui.Row().Key(keyPrefix+"-hd").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				if title != "" {
					titleColFn := colorInk
					if isDelete {
						titleColFn = colorDanger
					}
					ui.Text(title).Style(
						s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
						s.TextColor(theme.ColorOf(r, titleColFn)), s.Grow(1), s.MinWidth(0),
					)
				}
				if badge != "" {
					tone := display.BadgeNeutral
					if isDelete {
						tone = display.BadgeDanger
					}
					display.Badge(display.BadgeSpec{
						Key:      keyPrefix + "-badge",
						Text:     func() string { return badge },
						Tone:     tone,
						FontSize: theme.FontMicro,
					})
				}
			})
		}
		if sub := strings.TrimSpace(doc.Subtitle); sub != "" {
			ui.Text(sub).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(theme.ColorOf(r, colorInkMuted)))
		}
		st.buildNodes(keyPrefix, surf, doc.Nodes, false)
		st.buildValidationSummary(surf)
	})
}

func (st *State) buildValidationSummary(surf Surface) {
	if st == nil {
		return
	}
	draft := st.drafts[draftKey(surf.Owner, surf.Document.ID)]
	if draft == nil || draft.validationError == nil {
		return
	}
	r := theme.Reader()
	errSig := draft.validationError
	ui.Show(func() bool { return errSig.Get() != "" }, func() {
		ui.Text(errSig).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(r, colorDanger)))
	})
}

func surfaceKeyPrefix(surf Surface) string {
	if surf.SessionID != "" {
		return fmt.Sprintf("psurf-%s-%s-%s-%s-r%d", surf.Owner, surf.Generation, surf.SessionID, surf.Document.ID, surf.Revision)
	}
	return fmt.Sprintf("psurf-%s-%s-%s-r%d", surf.Owner, surf.Generation, surf.Document.ID, surf.Revision)
}

func surfaceOwnerLabel(surf Surface) string {
	if label := strings.TrimSpace(surf.OwnerName); label != "" {
		return label
	}
	return surf.Owner
}

func inlineLabel(doc uischema.Document) string {
	title := strings.TrimSpace(doc.Title)
	badge := strings.TrimSpace(doc.Badge)
	switch {
	case title != "" && badge != "":
		return title + " · " + badge
	case title != "":
		return title
	default:
		return badge
	}
}

func inlineTooltip(surf Surface) string {
	if tip := strings.TrimSpace(surf.Document.Tooltip); tip != "" {
		return tip
	}
	if owner := surfaceOwnerLabel(surf); owner != "" {
		return "插件 · " + owner
	}
	return ""
}
