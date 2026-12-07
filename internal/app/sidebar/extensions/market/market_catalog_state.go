// market_catalog_state.go 合并在线目录安装记录、本机多来源插件发现与宿主运行时状态，
// 为市场卡片与顶栏过期计数提供单一事实源（对齐 Electron 合并逻辑：本地/开发/内置覆盖市场时不提示市场更新）。
package market

import (
	"strings"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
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
