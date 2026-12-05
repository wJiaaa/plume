// ext_hub_plugins.go 渲染插件市场「插件 › 已安装」页（1/2/3 列卡片网格展示已保留 plugins 配置与 Phase 10 说明）
// 以及 Magpie 资源库接管摘要卡片。
package extensions

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/theme"
)

func buildMagpieSummaryCard(c *ui.Context, p theme.Palette, mag stateext.MagpieSummary, lbl Labels, ic Icons) {
	ui.Column(c.Key("ext-magpie-card")).FillWidth().Padding(theme.Space12, theme.Space16).Gap(theme.Space8).
		Radius(p.RCard).Background(p.Card.Alpha(theme.Lerp(0.55, 0.45, p.DarkMix))).Border(1, p.LineSoft).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Icon(c, ic.Globe).Size(15, 15).TextColor(p.Accent).Shrink(0)
			ui.Text(c, lbl.MagpieTitle).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			display.Badge(c, p, display.BadgeSpec{Text: "只读接管", Tone: display.BadgeInfo, Dot: true})
			ui.Spacer(c)
			if mag.RootDir != "" {
				ui.Text(c, shortPath(mag.RootDir)).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine()
			}
		})

		instStatus := "未配置全局指令"
		if mag.GlobalInstructionPresent {
			instStatus = "全局指令已加载"
			if mag.GlobalInstructionTrunc {
				instStatus += "（已按 100KiB 截断）"
			}
		}
		syncStatus := strings.TrimSpace(mag.MCPSyncStatus)
		if syncStatus == "" {
			syncStatus = fmt.Sprintf("已同步 %d 台连接器", mag.MCPServerCount)
		}

		ui.Row(c).FillWidth().Wrap().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			display.Badge(c, p, display.BadgeSpec{Text: fmt.Sprintf("技能 %d 项", mag.SkillCount), Tone: display.BadgeNeutral})
			display.Badge(c, p, display.BadgeSpec{Text: instStatus, Tone: display.BadgeNeutral})
			display.Badge(c, p, display.BadgeSpec{Text: syncStatus, Tone: display.BadgeSuccess})
		})
	})
}

func buildPluginsReserveTab(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, cols int, lbl Labels, ic Icons) {
	ui.Column(c.Key("ext-plugins-installed")).FillWidth().Padding(theme.Space20, 0, 0, 0).Gap(theme.Space20).Children(func() {
		ui.Row(c.Key("ext-plugins-roadmap")).FillWidth().Padding(theme.Space12, theme.Space16).Gap(theme.Space12).
			Radius(p.RCard).Background(p.Card.Alpha(theme.Lerp(0.55, 0.45, p.DarkMix))).Border(1, p.LineSoft).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(36, 36).Radius(p.RBtn).Background(p.AccentDim).Center().Shrink(0).Children(func() {
				ui.Icon(c, ic.Plugins).Size(18, 18).TextColor(p.Accent)
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Text(c, lbl.PluginsPhaseTitle).FontSize(theme.FontControl).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
					display.Badge(c, p, display.BadgeSpec{Key: "ext-plugins-p10-badge", Text: "OS 沙箱已就绪", Tone: display.BadgeSuccess})
				})
				ui.Text(c, lbl.PluginsPhaseDetail).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
			})
		})

		if len(host.PluginSources) > 0 {
			ui.Column(c.Key("ext-plugins-sources-sec")).FillWidth().Children(func() {
				extmarket.BuildShelfHeader(c, p, "ext-plugins-src-hd", "已安装原生插件", len(host.PluginSources), "", false, nil)
				extmarket.BuildCardGrid(c, "ext-plugins-src-grid", cols, len(host.PluginSources), func(idx int) {
					buildInstalledPluginSourceCard(c, p, st, host.PluginSources[idx])
				})
			})
		}

		entries := stateext.FilterPlugins(host.Plugins, st.PluginsQuery)
		ui.Column(c.Key("ext-plugins-reserved-sec")).FillWidth().Children(func() {
			extmarket.BuildShelfHeader(c, p, "ext-plugins-hd", lbl.PluginsSavedTitle, len(entries), "", false, nil)
			if len(host.Plugins) == 0 {
				feedback.EmptyState(c, p, feedback.EmptySpec{
					Key: "ext-plugins-empty", Icon: ic.Plugins, Title: lbl.PluginsSavedEmpty,
					Subtitle: "后续在 Phase 10 启用外部原生插件沙箱后，原有配置会自动延续生效。",
				})
				return
			}
			if len(entries) == 0 {
				feedback.EmptyState(c, p, feedback.EmptySpec{
					Key: "ext-plugins-nomatch", Icon: ic.Search, Title: "未找到匹配的已保留插件配置",
					Subtitle: fmt.Sprintf("当前关键词：%q", strings.TrimSpace(st.PluginsQuery)),
				})
				return
			}
			extmarket.BuildCardGrid(c, "ext-plugins-grid", cols, len(entries), func(idx int) {
				buildPluginReserveCard(c, p, st, entries[idx])
			})
		})
	})
}

func buildPluginReserveCard(c *ui.Context, p theme.Palette, st *stateext.HubState, entry stateext.PluginReserveEntry) {
	statusText, tone := "默认状态", display.BadgeNeutral
	if entry.Enabled != nil {
		if *entry.Enabled {
			statusText, tone = "已保留启用", display.BadgeSuccess
		} else {
			statusText, tone = "已保留停用", display.BadgeWarning
		}
	}
	meta := fmt.Sprintf("环境变量 %d 项", entry.EnvCount)
	if len(entry.ExtraKeys) > 0 {
		meta += " · " + strings.Join(entry.ExtraKeys, ", ")
	}
	card := ui.Row(c.Key("ext-plugin-card-"+entry.PluginID)).FillWidth().FillHeight().MinHeight(84).
		Padding(theme.Space12, theme.Space12+2).Gap(theme.Space12).Radius(p.RCard).AlignItems(ui.Start)
	bg, border := extmarket.CardSurfaceColors(p, card.Hovered(), false)
	p.Hover(card.Background(bg).Border(1, border))
	card.Children(func() {
		extmarket.BuildEntryIcon(c, p, entry.PluginID, st.Market.IconForEntryOrID(entry.PluginID, "", ""), 40, p.RBtn, false)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Text(c, entry.PluginID).Font("monospace").FontSize(theme.FontControl).
					FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
				display.Badge(c, p, display.BadgeSpec{Text: statusText, Tone: tone, Dot: true})
			})
			ui.Text(c, meta).FontSize(theme.FontCaption).TextColor(p.InkFaint).MaxLines(2)
		})
	})
}

func buildInstalledPluginSourceCard(c *ui.Context, p theme.Palette, st *stateext.HubState, src coremarket.ResolvedPluginSource) {
	originText := "市场"
	switch src.Origin {
	case coremarket.OriginLocal:
		originText = "本地"
	case coremarket.OriginEnvPath:
		originText = "开发路径"
	case coremarket.OriginBuiltin:
		originText = "内置"
	}
	card := ui.Row(c.Key("ext-plugin-src-"+src.ID)).FillWidth().FillHeight().MinHeight(84).
		Padding(theme.Space12, theme.Space12+2).Gap(theme.Space12).Radius(p.RCard).AlignItems(ui.Start)
	bg, border := extmarket.CardSurfaceColors(p, card.Hovered(), false)
	p.Hover(card.Background(bg).Border(1, border))
	card.Children(func() {
		extmarket.BuildEntryIcon(c, p, src.ID, st.Market.IconForEntryOrID(src.ID, src.Dir, ""), 40, p.RBtn, false)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Text(c, src.ID).Font("monospace").FontSize(theme.FontControl).
					FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
				display.Badge(c, p, display.BadgeSpec{Text: originText, Tone: display.BadgeInfo})
			})
			detail := src.Dir
			if src.SDKCompat.Notice != "" {
				detail = src.SDKCompat.Notice
			}
			if detail != "" {
				ui.Text(c, detail).FontSize(theme.FontCaption).TextColor(p.InkFaint).MaxLines(2)
			}
		})
	})
}
