// settings.go 实现 plume.split-view 的 SettingsContributor，在「设置 › 插件」呈现默认分屏比例、快捷预设、一键重置与快捷键提示。
package splitview

import (
	"math"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	splitdomain "plume/internal/plugin/builtin/splitview"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type splitRatioPreset struct {
	key   string
	share float32
	label func(locales.Messages) string
}

var splitRatioPresets = []splitRatioPreset{
	{key: "4060", share: 0.4, label: func(m locales.Messages) string { return m.SplitSettingsPreset4060() }},
	{key: "5050", share: 0.5, label: func(m locales.Messages) string { return m.SplitSettingsPreset5050() }},
	{key: "6040", share: 0.6, label: func(m locales.Messages) string { return m.SplitSettingsPreset6040() }},
}

// BuildSettingsBody 在「设置 › 插件 › 双会话分屏」内联渲染原生比例配置、预设切换与快捷键提示。
func (p *Plugin) BuildSettingsBody(c *ui.Context, pal theme.Palette, m locales.Messages) {
	curShare := p.ctrl.Share()
	if p.app != nil {
		curShare = p.app.Prefs.ResolvedChatSplitRatio()
	}
	leftPct := int(math.Round(float64(curShare * 100)))
	rightPct := 100 - leftPct

	ui.Column(c.Key("splitview-settings")).FillWidth().Gap(theme.Space12).Children(func() {
		// 1. 当前默认分屏比例 + 预设按钮 + 重置 50/50。
		ui.Row(c.Key("splitview-settings-ratio")).FillWidth().AlignItems(ui.Center).Gap(theme.Space10).Wrap().Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, m.SplitSettingsRatioLabel()).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
				display.Badge(c, pal, display.BadgeSpec{
					Key:  "splitview-ratio-badge",
					Text: m.SplitSettingsRatioValue(leftPct, rightPct),
					Tone: display.BadgeNeutral,
				})
			})

			ui.Row(c.Key("splitview-ratio-presets")).AlignItems(ui.Center).Gap(theme.Space6).Shrink(0).Children(func() {
				for _, preset := range splitRatioPresets {
					pr := preset
					active := math.Abs(float64(curShare-pr.share)) < 0.01
					tone := action.ToneOutline
					if active {
						tone = action.ToneSecondary
					}
					action.Button(c, pal, action.ButtonSpec{
						Key:   "splitview-preset-" + pr.key,
						Label: pr.label(m),
						Tone:  tone,
						Size:  action.SizeSM,
						OnClick: func() {
							p.persistShare(pr.share)
						},
					})
				}

				isDefault := math.Abs(float64(curShare-splitdomain.DefaultShare)) < 0.005
				action.Button(c, pal, action.ButtonSpec{
					Key:      "splitview-reset-ratio",
					Label:    m.SplitSettingsReset(),
					Icon:     icons.RotateCcw,
					Tone:     action.ToneGhost,
					Size:     action.SizeSM,
					Disabled: isDefault,
					OnClick: func() {
						p.persistShare(splitdomain.DefaultShare)
					},
				})
			})
		})

		// 2. 快捷键与侧栏修饰键提示。
		ui.Column(c.Key("splitview-settings-shortcuts")).FillWidth().Gap(theme.Space6).
			Padding(theme.Space8, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space10).Wrap().Children(func() {
				ui.Text(c, m.SplitSettingsShortcutsLabel()).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(pal.InkMuted)
				buildShortcutHint(c, pal, m.SplitSettingsShortcutToggle(), kit.ShortcutLabel("\\"))
				buildShortcutHint(c, pal, m.SplitSettingsShortcutFocus(), focusShortcutLabel())
			})
			ui.Text(c, m.SplitSettingsShortcutClick()).FontSize(theme.FontLabel).LineHeight(1.4).TextColor(pal.InkFaint)
		})
	})
}

func buildShortcutHint(c *ui.Context, pal theme.Palette, label, keys string) {
	ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Shrink(0).Children(func() {
		ui.Text(c, label).FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine()
		ui.Box(c).Height(theme.HeightXS).Padding(0, theme.Space6).Radius(pal.RXS).
			Background(pal.Card).Border(1, pal.LineSoft).Center().Shrink(0).Children(func() {
			ui.Text(c, keys).Font("monospace").FontSize(theme.FontMicro).TextColor(pal.Ink).SingleLine()
		})
	})
}
