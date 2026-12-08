// detail.go 渲染单个插件的二级配置详情页：返回操作、插件概览卡片、完整权限与诊断信息，以及全宽原生/外部配置主体。
package plugins

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func buildPluginDetailPage(p theme.Palette, m locales.Messages, st *State, host Host, item stateplugins.PluginOverview) {
	ui.Column().Key("plugin-detail-page-"+item.ID).Style(s.Width(s.Fill), s.Gap(theme.Space20)).Children(func() {
		// 1. 返回列表操作栏（左侧 2px 内边距与下方概览卡片及小节标题对齐）
		ui.Row().Key("plugin-detail-back-bar").Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			hovered := ui.NewSignal(false)
			back := ui.ButtonBase().Key("plugin-detail-back").Style(
				s.Height(theme.HeightSM), s.Padding(0, theme.Space8, 0, theme.Space2), s.Radius(p.RSM),
				s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)), s.Pressed(s.Background(p.Elevated)),
				theme.HoverAttr(p.Animating),
			).Label(m.CommonBack()).OnHover(func(in bool) { hovered.Set(in) })
			fg := func() s.Color {
				if hovered.Get() {
					return p.Ink
				}
				return p.InkMuted
			}
			back.Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
					ui.Icon(icons.ArrowLeft).Style(s.Width(13), s.Height(13), s.TextColor(fg))
					ui.Text(m.CommonBack()).Style(
						s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
						s.TextColor(fg), s.SingleLine(true),
					)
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
		ui.Column().Key("plugin-detail-summary-"+item.ID).Style(
			s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space12),
			s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Start), s.GapX(theme.Space12), s.GapY(theme.Space10)).Children(func() {
				ui.Row().Style(
					s.Grow(1), s.Basis(240), s.MinWidth(0), s.MaxWidth(s.Percent(100)),
					s.Align(s.Start), s.Gap(theme.Space12),
				).Children(func() {
					buildPluginDetailIcon(p, item.Icon)
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space6)).Children(func() {
						buildPluginDetailTitleLine(p, m, item)
						if desc := strings.TrimSpace(item.Desc); desc != "" {
							ui.Text(desc).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.5), s.TextColor(p.InkMuted))
						}
						if item.Source == stateplugins.SourceExternal {
							buildCapabilityBadges(p, item.ID+"-detail", item.Capabilities, 0)
							buildExternalDiagnosticLine(p, m, item)
						} else if reason := strings.TrimSpace(item.Reason); reason != "" {
							ui.Text(reason).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(p.Danger))
						}
					})
				})

				ui.Row().Key("plugin-detail-acts-"+item.ID).Style(s.Align(s.Center), s.Gap(theme.Space8), s.NoShrink(true)).Children(func() {
					if item.CanDisable {
						buildPluginToggleSwitch(p, m, st, host, item)
					} else if item.Source == stateplugins.SourceBuiltin {
						display.Badge(p, display.BadgeSpec{
							Text: m.SettingsPluginsAlwaysOn(),
							Tone: display.BadgeNeutral,
						})
					}
				})
			})
		})

		ui.DynamicOn(st.errSig.Get, func(errMsg string) {
			if errMsg == "" {
				return
			}
			feedback.Banner(p, feedback.BannerSpec{
				Key:    "plugins-error",
				Tone:   feedback.BannerDanger,
				Icon:   icons.CircleAlert,
				Detail: errMsg,
			})
		})

		buildPluginEnginesSection(p, m, st, item, true)

		// 3. 插件配置主体（与独立设置页共享完整 720px 容器宽度，不再嵌套在列表卡片内部）
		ui.Column().Key("plugin-settings-"+item.ID).Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.Padding(0, theme.Space2)).Children(func() {
				ui.Icon(icons.Sliders).Style(s.Width(13), s.Height(13), s.TextColor(p.InkMuted))
				ui.Text(m.SettingsPluginsConfigTitle()).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted))
			})
			if item.Source == stateplugins.SourceBuiltin && item.Status != stateplugins.StatusEnabled {
				buildPluginDetailDisabledHint(p, m, item)
				return
			}
			host.BuildSettingsBody(item.ID, p, m)
		})
	})
}

func buildPluginDetailIcon(p theme.Palette, icon *ui.SVG) {
	if icon == nil {
		icon = icons.Box
	}
	ui.Box().Style(
		s.Width(36), s.Height(36), s.Radius(p.RBtn), s.Background(p.Elevated),
		s.BorderWidth(1), s.BorderColor(p.LineSoft),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Icon(icon).Style(s.Width(18), s.Height(18), s.TextColor(p.InkMuted))
	})
}

func buildPluginDetailTitleLine(p theme.Palette, m locales.Messages, item stateplugins.PluginOverview) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
		ui.Text(item.Name).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
		if ver := strings.TrimSpace(item.Version); ver != "" {
			if !strings.HasPrefix(ver, "v") {
				ver = "v" + ver
			}
			ui.Text(ver).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))
		}
		statusLabel, statusTone := pluginStatusBadge(item.Status, m)
		display.Badge(p, display.BadgeSpec{Text: statusLabel, Tone: statusTone, Dot: true})
		if item.Source == stateplugins.SourceBuiltin {
			if cat := pluginCategoryLabel(item.Category, m); cat != "" {
				display.Badge(p, display.BadgeSpec{Text: cat, Tone: display.BadgeNeutral})
			}
		} else {
			if rtLabel := externalRuntimeLabel(item.Runtime); rtLabel != "" {
				display.Badge(p, display.BadgeSpec{Key: "plugin-detail-runtime-" + item.ID, Text: rtLabel, Tone: display.BadgeNeutral})
			}
			if originLabel := externalOriginLabel(item.Origin); originLabel != "" {
				display.Badge(p, display.BadgeSpec{Key: "plugin-detail-origin-" + item.ID, Text: originLabel, Tone: display.BadgeNeutral, Outlined: true})
			}
		}
		if item.ToolCount > 0 {
			display.Badge(p, display.BadgeSpec{Text: m.SettingsPluginsToolCount(item.ToolCount), Tone: display.BadgeNeutral})
		}
	})
}

func buildPluginDetailDisabledHint(p theme.Palette, m locales.Messages, item stateplugins.PluginOverview) {
	icon := item.Icon
	if icon == nil {
		icon = icons.Box
	}
	ui.Row().Key("plugin-detail-disabled-"+item.ID).Style(
		s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space12),
		s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Align(s.Center),
	).Children(func() {
		ui.Icon(icon).Style(s.Width(18), s.Height(18), s.TextColor(p.InkFaint), s.NoShrink(true))
		ui.Text(m.SettingsPluginDisabledGeneric()).Style(
			s.FontSize(theme.FontCaption), s.LineHeight(1.45),
			s.TextColor(p.InkMuted), s.Grow(1), s.MinWidth(0),
		)
	})
}
