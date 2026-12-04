// ext_hub_plugins.go 渲染扩展中心的生态与预留卡片：
// 1. 「插件」预留子页（标注 Phase 10 开放插件市场并展示配置文件中已无损保留的 `plugins` 段摘要）；
// 2. Magpie 资源库接管摘要卡片（展示只读技能数、全局指令加载状态与 MCP 连接器同步状态）。
package extensions

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/theme"
)

func buildMagpieSummaryCard(c *ui.Context, p theme.Palette, mag stateext.MagpieSummary, lbl Labels, ic Icons) {
	ui.Column(c.Key("ext-magpie-card")).FillWidth().Padding(theme.Space12, theme.Space16).Gap(theme.Space8).
		Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Children(func() {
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

func buildPluginsReserveTab(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, lbl Labels, ic Icons) {
	ui.Row(c.Key("ext-plugins-roadmap")).FillWidth().Padding(theme.Space16).Gap(theme.Space12).
		Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(36, 36).Radius(p.RBtn).Background(p.AccentDim).Center().Shrink(0).Children(func() {
			ui.Icon(c, ic.Plugins).Size(18, 18).TextColor(p.Accent)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				ui.Text(c, lbl.PluginsPhaseTitle).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				display.Badge(c, p, display.BadgeSpec{Key: "ext-plugins-p10-badge", Text: "Phase 10", Tone: display.BadgeInfo})
			})
			ui.Text(c, lbl.PluginsPhaseDetail).FontSize(theme.FontSmall).LineHeight(1.45).TextColor(p.InkMuted)
		})
	})

	entries := stateext.FilterPlugins(host.Plugins, st.PluginsQuery)
	ui.Column(c.Key("ext-plugins-reserved-sec")).FillWidth().Gap(theme.Space8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, lbl.PluginsSavedTitle).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			display.Badge(c, p, display.BadgeSpec{Text: fmt.Sprintf("%d 项", len(entries)), Tone: display.BadgeNeutral})
		})

		if len(host.Plugins) == 0 {
			feedback.EmptyState(c, p, feedback.EmptySpec{
				Key: "ext-plugins-empty", Icon: ic.Plugins, Title: lbl.PluginsSavedEmpty,
				Subtitle: "后续在 Phase 10 启用插件后，原有配置会自动延续生效。",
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

		ui.Column(c.Key("ext-plugins-list")).FillWidth().Radius(p.RCard).Background(p.Card).
			Border(1, p.LineSoft).Clip().Children(func() {
			for i, entry := range entries {
				buildPluginReserveRow(c, p, entry, i > 0)
			}
		})
	})
}

func buildPluginReserveRow(c *ui.Context, p theme.Palette, entry stateext.PluginReserveEntry, topDivider bool) {
	row := ui.Row(c.Key("ext-plugin-row-"+entry.PluginID)).FillWidth().
		Padding(theme.Space10, theme.Space12).AlignItems(ui.Center).Gap(theme.Space12)
	if topDivider {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Text(c, entry.PluginID).Font("monospace").FontSize(theme.FontControl).
				FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine()
			meta := fmt.Sprintf("环境变量 %d 项", entry.EnvCount)
			if len(entry.ExtraKeys) > 0 {
				meta += " · 保留扩展字段：" + strings.Join(entry.ExtraKeys, ", ")
			}
			ui.Text(c, meta).FontSize(theme.FontCaption).TextColor(p.InkFaint).SingleLine()
		})

		statusText, tone := "默认状态", display.BadgeNeutral
		if entry.Enabled != nil {
			if *entry.Enabled {
				statusText, tone = "已保留启用", display.BadgeSuccess
			} else {
				statusText, tone = "已保留停用", display.BadgeWarning
			}
		}
		display.Badge(c, p, display.BadgeSpec{Text: statusText, Tone: tone, Dot: true})
	})
}
