// market_catalog_state.go 合并在线目录安装记录、本机多来源插件发现与宿主运行时状态，
// 提供目录卡片/过期计数事实源，并渲染已安装插件来源卡片（市场 / 本地上传 / 开发路径 / 内置）。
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

// CatalogItemState 描述单张市场目录卡片合并市场记录、本机来源与运行态后的生效状态。
type CatalogItemState struct {
	Installed    bool
	Origin       coremarket.PluginOrigin
	CanUpdate    bool
	Disabled     bool
	PendingTrust bool
	Failed       bool
}

// ResolveCatalogItemState 合并在线市场 installed.json、ResolvePluginSources 与宿主 PluginMeta，
// 返回目录卡片应展示的安装、更新与启停/加载失败状态。
func ResolveCatalogItemState(
	snap coremarket.CatalogSnapshot,
	entry coremarket.Entry,
	sources []coremarket.ResolvedPluginSource,
	pluginMeta map[string]stateext.InstalledPluginMeta,
) CatalogItemState {
	_, marketInstalled := snap.IsInstalled(entry.ID)
	if entry.Kind != coremarket.KindPlugin {
		if !marketInstalled {
			return CatalogItemState{}
		}
		return CatalogItemState{
			Installed: true,
			Origin:    coremarket.OriginMarket,
			CanUpdate: snap.IsOutdated(entry) && entry.CanDirectInstall(),
		}
	}

	src, hasSrc := findResolvedPluginSource(sources, entry.ID)
	meta, hasMeta := pluginMeta[entry.ID]
	metaPresent := hasMeta && (strings.TrimSpace(meta.Dir) != "" || strings.TrimSpace(meta.Origin) != "" || strings.TrimSpace(meta.Status) != "")
	if !marketInstalled && !hasSrc && !metaPresent {
		return CatalogItemState{}
	}

	origin := resolveActivePluginOrigin(src, hasSrc, meta, hasMeta, marketInstalled)
	marketActive := origin == "" || origin == coremarket.OriginMarket
	out := CatalogItemState{
		Installed: true,
		Origin:    origin,
		CanUpdate: marketInstalled && marketActive && snap.IsOutdated(entry) && entry.CanDirectInstall(),
	}
	if hasMeta {
		switch strings.ToLower(strings.TrimSpace(meta.Status)) {
		case "disabled":
			out.Disabled = true
		case "unavailable":
			if meta.LocalTrustPending {
				out.PendingTrust = true
			} else {
				out.Failed = true
			}
		case "":
			if meta.LocalTrustPending {
				out.PendingTrust = true
			}
		}
	}
	return out
}

// CountOutdatedEntriesForSources 统计目录快照中存在可用更新的条目数，排除已被本地/开发/内置来源覆盖的市场插件。
func CountOutdatedEntriesForSources(snap coremarket.CatalogSnapshot, sources []coremarket.ResolvedPluginSource) int {
	n := 0
	for _, e := range snap.Entries {
		if !snap.IsOutdated(e) {
			continue
		}
		if e.Kind == coremarket.KindPlugin && isShadowedByNonMarket(sources, e.ID) {
			continue
		}
		n++
	}
	return n
}

// CatalogOriginLabel 返回非市场来源在目录卡片上的区分徽标文案；市场版或未知来源返回空字符串。
func CatalogOriginLabel(origin coremarket.PluginOrigin) string {
	switch origin {
	case coremarket.OriginLocal:
		return "本地版"
	case coremarket.OriginEnvPath:
		return "开发版"
	case coremarket.OriginBuiltin:
		return "内置"
	default:
		return ""
	}
}

// DetailInstalledBannerText 返回详情页已安装状态条的简洁来源说明。
func DetailInstalledBannerText(origin coremarket.PluginOrigin) string {
	switch origin {
	case coremarket.OriginLocal:
		return "本地版本"
	case coremarket.OriginEnvPath:
		return "开发路径版本"
	case coremarket.OriginBuiltin:
		return "内置版本"
	default:
		return "已安装到本地"
	}
}

func resolveActivePluginOrigin(
	src coremarket.ResolvedPluginSource, hasSrc bool,
	meta stateext.InstalledPluginMeta, hasMeta bool,
	marketInstalled bool,
) coremarket.PluginOrigin {
	if hasSrc && src.Origin != "" {
		return src.Origin
	}
	if hasMeta {
		if orig := coremarket.PluginOrigin(strings.TrimSpace(meta.Origin)); orig != "" {
			return orig
		}
	}
	if marketInstalled {
		return coremarket.OriginMarket
	}
	return ""
}

func isShadowedByNonMarket(sources []coremarket.ResolvedPluginSource, id string) bool {
	src, ok := findResolvedPluginSource(sources, id)
	return ok && src.Origin != "" && src.Origin != coremarket.OriginMarket
}

func findResolvedPluginSource(sources []coremarket.ResolvedPluginSource, id string) (coremarket.ResolvedPluginSource, bool) {
	for _, src := range sources {
		if src.ID == id {
			return src, true
		}
	}
	return coremarket.ResolvedPluginSource{}, false
}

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
