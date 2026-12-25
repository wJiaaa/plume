// ext_hub_sources.go 定义多源插件市场管理的正交子契约 MarketSourcesHost，
// 并承接「管理插件源」弹窗、第三方插件权限确认弹窗与首次安装拦截分流逻辑，保持主入口文件精简。
package extensions

import (
	"strings"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
)

// MarketSourcesHost 描述插件市场多源增删、启停、单源刷新、官方镜像配置与第三方插件确认安装的回调（7 字段）。
type MarketSourcesHost struct {
	OfficialURLOverride       func() string
	OnAddMarketSource         func(rawInput, displayName string)
	OnRemoveMarketSource      func(sourceID string)
	OnToggleMarketSource      func(sourceID string, enabled bool)
	OnRefreshMarketSource     func(sourceID string)
	OnSetOfficialMarketURL    func(rawURL string)
	OnConfirmCommunityInstall func(entry coremarket.Entry)
}

func (h HubHost) hasSourcesManager() bool {
	return h.OnAddMarketSource != nil ||
		h.OnRefreshMarketSource != nil ||
		h.OnToggleMarketSource != nil ||
		h.OnSetOfficialMarketURL != nil
}

func openMarketSourcesModal(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost) {
	if st == nil {
		return
	}
	override := ""
	if host.OfficialURLOverride != nil {
		override = host.OfficialURLOverride()
	}
	st.Market.OpenSourcesModal(override)
	sig.SyncFromState()
}

func buildSourcesOverlays(st *stateext.HubState, host HubHost) {
	extmarket.BuildSourcesModal(st, extmarket.SourcesModalCallbacks{
		OnAdd:            host.OnAddMarketSource,
		OnRemove:         host.OnRemoveMarketSource,
		OnToggle:         host.OnToggleMarketSource,
		OnRefresh:        host.OnRefreshMarketSource,
		OnSetOfficialURL: host.OnSetOfficialMarketURL,
	})
	confirmFn := host.OnConfirmCommunityInstall
	if confirmFn == nil {
		confirmFn = host.OnInstallMarketEntry
	}
	extmarket.BuildCommunityConfirmDialog(st, confirmFn)
}

// handleMarketInstallClick 统一处理市场条目安装点击：
// 第三方源首次安装可执行插件（kind="plugin"）先弹出权限与来源确认框；
// 官方源、已装同源手动更新以及技能/连接器直接触发安装。
func handleMarketInstallClick(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, entry coremarket.Entry) {
	if st != nil && entry.Kind == coremarket.KindPlugin && !entry.IsOfficial() {
		if _, alreadyInstalled := st.Market.Catalog.IsInstalled(entry.ID); !alreadyInstalled {
			st.Market.OpenCommunityConfirm(entry)
			sig.SyncFromState()
			return
		}
	}
	if host.OnInstallMarketEntry != nil {
		host.OnInstallMarketEntry(entry)
	}
}

func filterPluginSources(sources []coremarket.ResolvedPluginSource, query string) []coremarket.ResolvedPluginSource {
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return sources
	}
	out := make([]coremarket.ResolvedPluginSource, 0, len(sources))
	for _, src := range sources {
		if strings.Contains(strings.ToLower(src.ID), needle) || strings.Contains(strings.ToLower(string(src.Origin)), needle) || strings.Contains(strings.ToLower(src.Dir), needle) {
			out = append(out, src)
		}
	}
	return out
}
