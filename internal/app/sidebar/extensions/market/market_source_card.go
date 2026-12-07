// market_source_card.go 渲染已安装插件来源卡片（市场 / 本地上传 / 开发路径 / 内置）与卸载本地版操作。
package market

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// PluginSourceCardCallbacks 聚合已安装插件来源卡片触发的详情跳转与本地卸载回调。
type PluginSourceCardCallbacks struct {
	OnOpenDetail     func(id string)
	OnUninstallLocal func(pluginID string) error
}

// BuildPluginSourceCard 渲染已安装插件来源卡片，支持点击进入详情页，对本地上传插件提供卸载本地版（及恢复市场版）操作按钮。
func BuildPluginSourceCard(
	p theme.Palette, st *stateext.HubState,
	src coremarket.ResolvedPluginSource, cb PluginSourceCardCallbacks,
) {
	originText := "市场"
	switch src.Origin {
	case coremarket.OriginLocal:
		originText = "本地"
	case coremarket.OriginEnvPath:
		originText = "开发路径"
	case coremarket.OriginBuiltin:
		originText = "内置"
	}
	shadowsMarket := false
	for _, sh := range src.Shadows {
		if strings.HasPrefix(sh, string(coremarket.OriginMarket)+":") {
			shadowsMarket = true
			break
		}
	}

	id := src.ID
	card := ui.Row().Key("ext-plugin-src-"+id).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(92),
		s.Padding(theme.Space12, theme.Space12+2), s.Gap(theme.Space12),
		s.Radius(p.RCard), s.Align(s.Start),
		CardInteractiveStyle(p, false),
	)
	card.Children(func() {
		BuildEntryIcon(p, id, st.Market.IconForEntryOrID(id, src.Dir, ""), 40, p.RBtn, false)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				titleAttrs := []s.Attr{s.Grow(1), s.MinWidth(0)}
				if cb.OnOpenDetail != nil {
					titleAttrs = append(titleAttrs, s.Cursor(s.CursorPointer))
				}
				titleBtn := ui.ButtonBase().Key("ext-plugin-src-open-" + id).Style(titleAttrs...).Label(id)
				if cb.OnOpenDetail != nil {
					titleBtn.OnClick(func() { cb.OnOpenDetail(id) })
				}
				titleBtn.Children(func() {
					ui.Text(id).Style(s.Font("monospace"), s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink), s.SingleLine(true), s.Width(s.Fill))
				})
				display.Badge(p, display.BadgeSpec{Text: originText, Tone: display.BadgeInfo})
				if shadowsMarket {
					display.Badge(p, display.BadgeSpec{Text: "覆盖市场版", Tone: display.BadgeWarning})
				}
			})
			detail := src.Dir
			if src.SDKCompat.Notice != "" {
				detail = src.SDKCompat.Notice
			}
			if detail != "" {
				if cb.OnOpenDetail != nil {
					descBtn := ui.ButtonBase().Key("ext-plugin-src-desc-"+id).Style(s.Width(s.Fill), s.Cursor(s.CursorPointer)).Label("查看详情 " + id)
					descBtn.OnClick(func() { cb.OnOpenDetail(id) })
					descBtn.Children(func() {
						ui.Text(detail).Style(s.FontSize(theme.FontControl), s.TextColor(p.InkFaint), s.MaxLines(2), s.Width(s.Fill))
					})
				} else {
					ui.Text(detail).Style(s.FontSize(theme.FontControl), s.TextColor(p.InkFaint), s.MaxLines(2))
				}
			}
			if src.Origin == coremarket.OriginLocal && cb.OnUninstallLocal != nil {
				btnLabel, btnIcon := "卸载本地版", icons.Trash2
				if shadowsMarket {
					btnLabel, btnIcon = "卸载本地版并恢复市场版", icons.RotateCcw
				}
				ui.Row().Style(s.Width(s.Fill), s.Padding(theme.Space4, 0, 0, 0)).Children(func() {
					action.Button(p, action.ButtonSpec{
						Key: "ext-plugin-uninstall-local-" + id, Label: btnLabel, Icon: btnIcon,
						Tone: action.ToneDangerOutline, Size: action.SizeSM,
						OnClick: func() {
							if err := cb.OnUninstallLocal(id); err != nil {
								st.ActionError = err.Error()
							}
							SyncHubState(st)
						},
					})
				})
			}
		})
	})
}
