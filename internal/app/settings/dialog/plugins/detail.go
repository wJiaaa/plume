// detail.go 渲染单个插件的二级配置详情页：返回操作、插件概览卡片、完整权限与诊断信息，以及全宽原生/外部配置主体。
package plugins

import (
	"strings"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func buildPluginDetailPage(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host, item stateplugins.PluginOverview) {
	ui.Column(c.Key("plugin-detail-page-" + item.ID)).FillWidth().Gap(theme.Space20).Children(func() {
		// 1. 返回列表操作栏（左侧 2px 内边距与下方概览卡片及小节标题对齐）
		ui.Row(c.Key("plugin-detail-back-bar")).FillWidth().AlignItems(ui.Center).Children(func() {
			back := ui.ButtonBase(c.Key("plugin-detail-back")).Height(theme.HeightSM).
				Padding(0, theme.Space8, 0, theme.Space2).Radius(p.RSM).
				Center().Cursor(ui.CursorPointer).Label(m.CommonBack())
			bg, fg := ui.Transparent, p.InkMuted
			if back.Pressed() {
				bg, fg = p.Elevated, p.Ink
			} else if back.Hovered() {
				bg, fg = p.CardHover, p.Ink
			}
			p.Hover(back.Background(bg))
			back.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					ui.Icon(c, icons.ArrowLeft).Size(13, 13).TextColor(fg)
					ui.Text(c, m.CommonBack()).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
				})
			})
			back.OnClick(func() {
				st.CloseDetail()
				if host.OnCloseDetail != nil {
					host.OnCloseDetail()
				}
			})
		})

		// 2. 插件概览头卡片（图标、标题/版本/状态/标签、描述、完整权限清单、外部诊断与启停开关）
		ui.Column(c.Key("plugin-detail-summary-"+item.ID)).FillWidth().
			Padding(theme.Space16).Gap(theme.Space12).
			Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Children(func() {
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Start).GapX(theme.Space12).GapY(theme.Space10).Children(func() {
				ui.Row(c).Grow(1).Basis(240).MinWidth(0).MaxWidthPercent(100).AlignItems(ui.Start).Gap(theme.Space12).Children(func() {
					buildPluginDetailIcon(c, p, item.Icon)
					ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space6).Children(func() {
						buildPluginDetailTitleLine(c, p, m, item)
						if desc := strings.TrimSpace(item.Desc); desc != "" {
							ui.Text(c, desc).FontSize(theme.FontCaption).LineHeight(1.5).TextColor(p.InkMuted)
						}
						if item.Source == stateplugins.SourceExternal {
							buildCapabilityBadges(c, p, item.ID+"-detail", item.Capabilities, 0)
							buildExternalDiagnosticLine(c, p, m, item)
						} else if reason := strings.TrimSpace(item.Reason); reason != "" {
							ui.Text(c, reason).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.Danger)
						}
					})
				})

				ui.Row(c.Key("plugin-detail-acts-" + item.ID)).AlignItems(ui.Center).Gap(theme.Space8).Shrink(0).Children(func() {
					if item.CanDisable {
						buildPluginToggleSwitch(c, p, m, st, host, item)
					} else if item.Source == stateplugins.SourceBuiltin {
						display.Badge(c, p, display.BadgeSpec{
							Text: m.SettingsPluginsAlwaysOn(),
							Tone: display.BadgeNeutral,
						})
					}
				})
			})
		})

		if st.Error != "" {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "plugins-error",
				Tone:   feedback.BannerDanger,
				Icon:   icons.CircleAlert,
				Detail: st.Error,
			})
		}

		// 3. 插件配置主体（与独立设置页共享完整 720px 容器宽度，不再嵌套在列表卡片内部）
		ui.Column(c.Key("plugin-settings-" + item.ID)).FillWidth().Gap(theme.Space12).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Padding(0, theme.Space2).Children(func() {
				ui.Icon(c, icons.Sliders).Size(13, 13).TextColor(p.InkMuted)
				ui.Text(c, m.SettingsPluginsConfigTitle()).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.InkMuted)
			})
			if item.Source == stateplugins.SourceBuiltin && item.Status != stateplugins.StatusEnabled {
				buildPluginDetailDisabledHint(c, p, m, item)
				return
			}
			host.BuildSettingsBody(item.ID, c, p, m)
		})
	})
}

func buildPluginDetailIcon(c *ui.Context, p theme.Palette, icon *ui.SVG) {
	if icon == nil {
		icon = icons.Box
	}
	ui.Box(c).Size(36, 36).Radius(p.RBtn).Background(p.Elevated).Border(1, p.LineSoft).
		Center().Shrink(0).Children(func() {
		ui.Icon(c, icon).Size(18, 18).TextColor(p.InkMuted)
	})
}

func buildPluginDetailTitleLine(c *ui.Context, p theme.Palette, m locales.Messages, item stateplugins.PluginOverview) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Wrap().Children(func() {
		ui.Text(c, item.Name).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
		if ver := strings.TrimSpace(item.Version); ver != "" {
			if !strings.HasPrefix(ver, "v") {
				ver = "v" + ver
			}
			ui.Text(c, ver).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint)
		}
		statusLabel, statusTone := pluginStatusBadge(item.Status, m)
		display.Badge(c, p, display.BadgeSpec{Text: statusLabel, Tone: statusTone, Dot: true})
		if item.Source == stateplugins.SourceBuiltin {
			if cat := pluginCategoryLabel(item.Category, m); cat != "" {
				display.Badge(c, p, display.BadgeSpec{Text: cat, Tone: display.BadgeNeutral})
			}
		} else {
			if rtLabel := externalRuntimeLabel(item.Runtime); rtLabel != "" {
				display.Badge(c, p, display.BadgeSpec{Key: "plugin-detail-runtime-" + item.ID, Text: rtLabel, Tone: display.BadgeNeutral})
			}
			if originLabel := externalOriginLabel(item.Origin); originLabel != "" {
				display.Badge(c, p, display.BadgeSpec{Key: "plugin-detail-origin-" + item.ID, Text: originLabel, Tone: display.BadgeNeutral, Outlined: true})
			}
		}
		if item.ToolCount > 0 {
			display.Badge(c, p, display.BadgeSpec{Text: m.SettingsPluginsToolCount(item.ToolCount), Tone: display.BadgeNeutral})
		}
	})
}

func buildPluginDetailDisabledHint(c *ui.Context, p theme.Palette, m locales.Messages, item stateplugins.PluginOverview) {
	icon := item.Icon
	if icon == nil {
		icon = icons.Box
	}
	ui.Row(c.Key("plugin-detail-disabled-"+item.ID)).FillWidth().Padding(theme.Space16).Gap(theme.Space12).
		Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icon).Size(18, 18).TextColor(p.InkFaint).Shrink(0)
		ui.Text(c, m.SettingsPluginDisabledGeneric()).FontSize(theme.FontCaption).LineHeight(1.45).
			TextColor(p.InkMuted).Grow(1).MinWidth(0)
	})
}
