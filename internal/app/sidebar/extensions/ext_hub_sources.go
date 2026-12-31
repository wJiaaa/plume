// ext_hub_sources.go 定义多源插件市场管理的正交子契约 MarketSourcesHost，
// 并承接「管理插件源」弹窗与第三方插件权限确认弹窗，保持主入口文件精简。
package extensions

import (
	"strings"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
)

// MarketSourcesHost 描述插件市场多源增删、启停、单源刷新、官方镜像配置与第三方插件确认结果的回调（7 字段）。
type MarketSourcesHost struct {
	OfficialURLOverride       func() string
	OnAddMarketSource         func(rawInput, displayName string)
	OnRemoveMarketSource      func(sourceID string)
	OnToggleMarketSource      func(sourceID string, enabled bool)
	OnRefreshMarketSource     func(sourceID string)
	OnSetOfficialMarketURL    func(rawURL string)
	OnResolveCommunityInstall func(staged *coremarket.StagedInstall, accepted bool)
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
	extmarket.BuildCommunityConfirmDialog(st, host.OnResolveCommunityInstall)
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
