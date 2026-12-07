// render.go 实现 12 类原生轻槽位的零 WebView 自适应渲染入口（紧凑行、轻条幅、轻徽标与轻卡片）。
package pluginsurface

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

// BuildSlot 按原生轻槽位类型自适应渲染当前活跃快照；对应槽位为空时零节点输出并返回 false。
func (st *State) BuildSlot(c *ui.Context, p Palette, slot uischema.SlotKind) bool {
	if st == nil || !slot.IsNativeSlot() {
		return false
	}
	items := st.slotSurfaces(slot)
	if len(items) == 0 {
		return false
	}
	switch slot {
	case uischema.SlotComposerChip, uischema.SlotComposerItem, uischema.SlotSessionToolbar, uischema.SlotTurnFooter, uischema.SlotReplyAction:
		visible := visibleInlineSurfaces(items)
		if len(visible) == 0 {
			return false
		}
		ui.Row(c.Key("pslot-" + string(slot))).Wrap().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			for _, s := range visible {
				st.buildInlineSurface(c, p, s)
			}
		})
	case uischema.SlotSessionMark:
		ui.Row(c.Key("pslot-" + string(slot))).Wrap().AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
			for _, s := range items {
				st.buildMarkSurface(c, p, s)
			}
		})
	case uischema.SlotWelcomeLine, uischema.SlotComposerHint, uischema.SlotDeleteNote:
		ui.Column(c.Key("pslot-" + string(slot))).FillWidth().Gap(theme.Space6).Children(func() {
			for _, s := range items {
				st.buildBannerSurface(c, p, s)
			}
		})
	case uischema.SlotPageSidebar:
		ui.Column(c.Key("pslot-" + string(slot))).FillWidth().Gap(theme.Space10).Children(func() {
			for _, s := range items {
				st.BuildPageSidebar(c, p, "", s)
			}
		})
	default:
		ui.Column(c.Key("pslot-" + string(slot))).FillWidth().Gap(theme.Space8).Children(func() {
			for _, s := range items {
				st.BuildSurfaceCard(c, p, s)
			}
		})
	}
	return true
}

// BuildEnvSections 渲染挂载在指定会话环境卡片位置（EnvPosition）的环境区块；为空时零节点输出并返回 false。
func (st *State) BuildEnvSections(c *ui.Context, p Palette, pos uischema.EnvPosition) bool {
	if st == nil || !pos.Valid() {
		return false
	}
	items := st.envSectionSurfaces(pos)
	if len(items) == 0 {
		return false
	}
	ui.Column(c.Key("pslot-env-" + string(pos))).FillWidth().Gap(theme.Space8).Children(func() {
		for _, s := range items {
			st.BuildSurfaceCard(c, p, s)
		}
	})
	return true
}

// BuildNativeSettings 渲染指定纯 Go 插件的 native_settings 原生配置表单；为空时零节点输出并返回 false。
func (st *State) BuildNativeSettings(c *ui.Context, p Palette, owner string) bool {
	if st == nil || owner == "" {
		return false
	}
	items := st.nativeSettingsSurfaces(owner)
	if len(items) == 0 {
		return false
	}
	ui.Column(c.Key("pslot-settings-" + owner)).FillWidth().Gap(theme.Space12).Children(func() {
		for _, s := range items {
			st.buildNativeSettingsSurface(c, p, s)
		}
	})
	return true
}

// BuildSurfaceCard 渲染单份原生轻文档卡片，完整呈现来源标识、标题副标题、12 类声明式节点及校验反馈。
func (st *State) BuildSurfaceCard(c *ui.Context, p Palette, s Surface) {
	doc := s.Document
	keyPrefix := surfaceKeyPrefix(s)
	ownerLabel := surfaceOwnerLabel(s)

	variant := display.CardSurface
	if doc.Slot == uischema.SlotNativeSettings || doc.Slot == uischema.SlotEnvSection {
		variant = display.CardElevated
	}

	card := display.Card(c, p, display.CardSpec{
		Key:     keyPrefix,
		Variant: variant,
		PadY:    theme.Space10,
		PadX:    theme.Space12,
		Gap:     theme.Space8,
	}, func() {
		ui.Row(c.Key(keyPrefix + "-meta")).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, "插件 · "+ownerLabel).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).
				TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0)
			if badge := strings.TrimSpace(doc.Badge); badge != "" {
				display.Badge(c, p, display.BadgeSpec{
					Key:      keyPrefix + "-badge",
					Text:     badge,
					Tone:     display.BadgeNeutral,
					FontSize: theme.FontMicro,
				})
			}
		})
		if title := strings.TrimSpace(doc.Title); title != "" {
			ui.Text(c, title).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
		}
		if sub := strings.TrimSpace(doc.Subtitle); sub != "" {
			ui.Text(c, sub).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkMuted)
		}
		st.buildNodes(c, p, keyPrefix, s, doc.Nodes, false)
		st.buildValidationSummary(c, p, s)
	})
	if doc.Disabled {
		card.Opacity(0.55)
	}
	if tip := strings.TrimSpace(doc.Tooltip); tip != "" {
		card.Tooltip(tip)
	}
}

func (st *State) buildInlineSurface(c *ui.Context, p Palette, s Surface) {
	doc := s.Document
	keyPrefix := surfaceKeyPrefix(s)
	if len(doc.Nodes) == 0 {
		if isIconOnlySurface(doc) {
			st.renderIconOnlyComposerButton(c, p, keyPrefix, s)
			return
		}
		label := inlineLabel(doc)
		if label == "" {
			return
		}
		owner, gen, docID, rev := s.Owner, s.Generation, doc.ID, s.Revision
		action.Chip(c, p, action.ChipSpec{
			Key:      keyPrefix + "-chip",
			Label:    label,
			Tooltip:  inlineTooltip(s),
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

	row := ui.Row(c.Key(keyPrefix)).AlignItems(ui.Center).Wrap().Gap(theme.Space6)
	if doc.Disabled {
		row.Opacity(0.55)
	}
	if tip := inlineTooltip(s); tip != "" {
		row.Tooltip(tip)
	}
	row.Children(func() {
		if title := strings.TrimSpace(doc.Title); title != "" {
			ui.Text(c, title).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(p.InkMuted).SingleLine()
		}
		if badge := strings.TrimSpace(doc.Badge); badge != "" {
			display.Badge(c, p, display.BadgeSpec{
				Key:      keyPrefix + "-badge",
				Text:     badge,
				Tone:     display.BadgeNeutral,
				FontSize: theme.FontMicro,
			})
		}
		st.buildNodes(c, p, keyPrefix, s, doc.Nodes, true)
		st.buildValidationSummary(c, p, s)
	})
}

func (st *State) buildMarkSurface(c *ui.Context, p Palette, s Surface) {
	doc := s.Document
	keyPrefix := surfaceKeyPrefix(s)
	if len(doc.Nodes) == 0 {
		label := inlineLabel(doc)
		if label == "" {
			return
		}
		el := display.Badge(c, p, display.BadgeSpec{
			Key:      keyPrefix + "-mark",
			Text:     label,
			Tone:     display.BadgeInfo,
			Dot:      true,
			FontSize: theme.FontMicro,
		})
		if tip := inlineTooltip(s); tip != "" {
			el.Tooltip(tip)
		}
		return
	}
	row := ui.Row(c.Key(keyPrefix)).AlignItems(ui.Center).Wrap().Gap(theme.Space4)
	if tip := inlineTooltip(s); tip != "" {
		row.Tooltip(tip)
	}
	row.Children(func() {
		if label := inlineLabel(doc); label != "" {
			display.Badge(c, p, display.BadgeSpec{
				Key:      keyPrefix + "-mark",
				Text:     label,
				Tone:     display.BadgeInfo,
				Dot:      true,
				FontSize: theme.FontMicro,
			})
		}
		st.buildNodes(c, p, keyPrefix, s, doc.Nodes, true)
	})
}

func (st *State) buildBannerSurface(c *ui.Context, p Palette, s Surface) {
	doc := s.Document
	keyPrefix := surfaceKeyPrefix(s)
	bg := p.Card
	border := p.LineSoft
	if doc.Slot == uischema.SlotDeleteNote {
		bg = p.Danger.Alpha(theme.Lerp(0.06, 0.10, p.DarkMix))
		border = p.Danger.Alpha(theme.Lerp(0.24, 0.34, p.DarkMix))
	}
	banner := ui.Column(c.Key(keyPrefix)).FillWidth().Padding(theme.Space8, theme.Space10).Gap(theme.Space4).
		Radius(p.RBtn).Background(bg).Border(1, border)
	if doc.Disabled {
		banner.Opacity(0.55)
	}
	if tip := strings.TrimSpace(doc.Tooltip); tip != "" {
		banner.Tooltip(tip)
	}
	banner.Children(func() {
		title := strings.TrimSpace(doc.Title)
		badge := strings.TrimSpace(doc.Badge)
		if title != "" || badge != "" {
			ui.Row(c.Key(keyPrefix + "-hd")).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				if title != "" {
					titleCol := p.Ink
					if doc.Slot == uischema.SlotDeleteNote {
						titleCol = p.Danger
					}
					ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
						TextColor(titleCol).Grow(1).MinWidth(0)
				}
				if badge != "" {
					tone := display.BadgeNeutral
					if doc.Slot == uischema.SlotDeleteNote {
						tone = display.BadgeDanger
					}
					display.Badge(c, p, display.BadgeSpec{
						Key:      keyPrefix + "-badge",
						Text:     badge,
						Tone:     tone,
						FontSize: theme.FontMicro,
					})
				}
			})
		}
		if sub := strings.TrimSpace(doc.Subtitle); sub != "" {
			ui.Text(c, sub).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkMuted)
		}
		st.buildNodes(c, p, keyPrefix, s, doc.Nodes, false)
		st.buildValidationSummary(c, p, s)
	})
}

// BuildPageSidebarPane 在宿主左侧主侧栏主体区内提供原生滚动容器并渲染目标插件的 page_sidebar 文档；
// 当插件尚未推送文档时调用 fallback 展示极简占位，保持外置毛玻璃侧栏与窄窗抽屉滚动态隔离。
func (st *State) BuildPageSidebarPane(c *ui.Context, p Palette, scrollKey, keyPrefix, owner, slotID string, reduced bool, fallback func()) {
	if c == nil {
		return
	}
	host := ui.Column(c.Key(scrollKey + "-host")).Grow(1).MinHeight(0).FillWidth()
	scroll := ui.Local(host, "scroll", func() ui.ScrollState { return ui.ScrollState{} })
	host.Children(func() {
		layout.NativeScroll(c, p, scrollKey, scroll, layout.NativeScrollOptions{
			Reduced:     reduced,
			TopInset:    4,
			BottomInset: 4,
		}, func() {
			ui.Column(c).FillWidth().Padding(8, 10, 8, 10).Gap(theme.Space8).Children(func() {
				if st != nil {
					if surf, found := st.PageSidebarSurface(owner, slotID); found {
						st.BuildPageSidebar(c, p, keyPrefix, surf)
						return
					}
				}
				if fallback != nil {
					fallback()
				}
			})
		})
	})
}

// BuildPageSidebar 以与 Plume 左侧主侧栏一致的极简无框通透风格渲染独立页插件自定义的 page_sidebar 文档。
func (st *State) BuildPageSidebar(c *ui.Context, p Palette, keyPrefix string, s Surface) {
	doc := s.Document
	kp := keyPrefix + surfaceKeyPrefix(s)
	col := ui.Column(c.Key(kp + "-sidebar")).FillWidth().Gap(theme.Space8)
	if doc.Disabled {
		col.Opacity(0.55)
	}
	if tip := strings.TrimSpace(doc.Tooltip); tip != "" {
		col.Tooltip(tip)
	}
	col.Children(func() {
		title := strings.TrimSpace(doc.Title)
		badge := strings.TrimSpace(doc.Badge)
		if title != "" || badge != "" {
			ui.Row(c.Key(kp+"-hd")).FillWidth().Height(24).Padding(0, 4).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				if title != "" {
					ui.Text(c, title).FontSize(13).FontWeight(theme.WeightMedium).
						TextColor(p.InkMuted).Grow(1).MinWidth(0).SingleLine()
				}
				if badge != "" {
					display.Badge(c, p, display.BadgeSpec{
						Key:      kp + "-badge",
						Text:     badge,
						Tone:     display.BadgeNeutral,
						FontSize: theme.FontMicro,
					})
				}
			})
		}
		if sub := strings.TrimSpace(doc.Subtitle); sub != "" {
			ui.Text(c, sub).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkFaint).Padding(0, 4)
		}
		st.buildNodes(c, p, kp, s, doc.Nodes, false)
		st.buildValidationSummary(c, p, s)
	})
}

func (st *State) buildValidationSummary(c *ui.Context, p Palette, s Surface) {
	if st == nil {
		return
	}
	if draft := st.drafts[draftKey(s.Owner, s.Document.ID)]; draft != nil && draft.validationError != "" {
		ui.Text(c, draft.validationError).FontSize(theme.FontCaption).TextColor(p.Danger)
	}
}

func surfaceKeyPrefix(s Surface) string {
	return fmt.Sprintf("psurf-%s-%s-%s-r%d", s.Owner, s.Generation, s.Document.ID, s.Revision)
}

func surfaceOwnerLabel(s Surface) string {
	if label := strings.TrimSpace(s.OwnerName); label != "" {
		return label
	}
	return s.Owner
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

func inlineTooltip(s Surface) string {
	if tip := strings.TrimSpace(s.Document.Tooltip); tip != "" {
		return tip
	}
	if owner := surfaceOwnerLabel(s); owner != "" {
		return "插件 · " + owner
	}
	return ""
}
