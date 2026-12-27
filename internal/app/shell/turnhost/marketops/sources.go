// sources.go 承载多源插件市场的后台异步增删、启停、单源刷新与官方源镜像设置流水线，
// 所有网络与磁盘 I/O 均在后台协程执行并经 postUI 回到主线程提交 UI 状态。
package marketops

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
)

// AddSourceAsync 后台探测并校验自定义市场源地址，成功后写入配置、聚合目录并异步补全图标。
func AddSourceAsync(s *state.App, deps Deps, rawInput, displayName string) {
	if s == nil || s.RT == nil || s.RT.Ext == nil || s.RT.Ext.MarketManager == nil {
		return
	}
	modal := &s.AgentRuntime.ExtensionsHub.Market.SourcesModal
	if modal.Adding {
		return
	}
	modal.Adding = true
	modal.Error = ""
	notifyMarketUI(s, deps)

	mgr, pctx := s.RT.Ext.MarketManager, lifeCtxOrBg(s)
	spawnBG(s, func() {
		saved, snap, err := mgr.ProbeAndAddSource(pctx, rawInput, displayName)
		postUI(s, func() {
			m := &s.AgentRuntime.ExtensionsHub.Market
			m.SourcesModal.Adding = false
			if err != nil {
				m.SourcesModal.Error = err.Error()
				notifyMarketUI(s, deps)
				return
			}
			m.SourcesModal.InputURL = ""
			m.SourcesModal.InputName = ""
			m.SourcesModal.Error = ""
			m.Catalog = snap
			notifyMarketUI(s, deps)
			EnsureMissingIconsAsync(s, snap.Entries, deps.SyncHubState)
			s.PushToast(ui.Toast{Title: locales.ExtMarketSourceAddedToast(saved.Name), Type: "info"})
		})
	})
}

// RemoveSourceAsync 删除指定自定义市场源配置并重建目录（严格保留已安装扩展进入孤立态）。
func RemoveSourceAsync(s *state.App, deps Deps, sourceID string) {
	if s == nil || s.RT == nil || s.RT.Ext == nil || s.RT.Ext.MarketManager == nil {
		return
	}
	mgr := s.RT.Ext.MarketManager
	spawnBG(s, func() {
		snap, err := mgr.RemoveSource(sourceID)
		postUI(s, func() {
			m := &s.AgentRuntime.ExtensionsHub.Market
			if err != nil {
				m.SourcesModal.Error = err.Error()
				notifyMarketUI(s, deps)
				return
			}
			m.SourcesModal.Error = ""
			if m.SelectedSourceID == sourceID {
				m.SelectedSourceID = ""
			}
			if m.FocusedSourceID == sourceID {
				m.FocusedSourceID = ""
			}
			m.Catalog = snap
			notifyMarketUI(s, deps)
			s.PushToast(ui.Toast{Title: locales.ExtMarketSourceRemovedToast(), Type: "info"})
		})
	})
}

// ToggleSourceAsync 切换指定市场源（含官方源）的启用态，重新启用时自动触发后台拉取。
func ToggleSourceAsync(s *state.App, deps Deps, sourceID string, enabled bool) {
	if s == nil || s.RT == nil || s.RT.Ext == nil || s.RT.Ext.MarketManager == nil {
		return
	}
	mgr, pctx := s.RT.Ext.MarketManager, lifeCtxOrBg(s)
	spawnBG(s, func() {
		snap, err := mgr.SetSourceEnabled(sourceID, enabled)
		if err == nil && enabled {
			snap, _ = mgr.RefreshSource(pctx, sourceID)
		}
		postUI(s, func() {
			m := &s.AgentRuntime.ExtensionsHub.Market
			if err != nil {
				m.SourcesModal.Error = err.Error()
				notifyMarketUI(s, deps)
				return
			}
			m.SourcesModal.Error = ""
			if !enabled && m.SelectedSourceID == sourceID {
				m.SelectedSourceID = ""
			}
			m.Catalog = snap
			notifyMarketUI(s, deps)
			EnsureMissingIconsAsync(s, snap.Entries, deps.SyncHubState)
		})
	})
}

// RefreshSourceAsync 强制刷新指定市场源（空串刷新全部启用源）并清理图标负缓存。
func RefreshSourceAsync(s *state.App, deps Deps, sourceID string) {
	if s == nil || s.RT == nil || s.RT.Ext == nil || s.RT.Ext.MarketManager == nil {
		return
	}
	modal := &s.AgentRuntime.ExtensionsHub.Market.SourcesModal
	if modal.RefreshingID != "" {
		return
	}
	target := strings.TrimSpace(sourceID)
	if target == "" {
		modal.RefreshingID = "__all__"
	} else {
		modal.RefreshingID = target
	}
	modal.Error = ""
	ClearIconNegativeCache(s, false, deps.SyncHubState)
	notifyMarketUI(s, deps)

	mgr, pctx := s.RT.Ext.MarketManager, lifeCtxOrBg(s)
	spawnBG(s, func() {
		snap, err := mgr.RefreshSource(pctx, target)
		postUI(s, func() {
			m := &s.AgentRuntime.ExtensionsHub.Market
			m.SourcesModal.RefreshingID = ""
			if err != nil {
				m.SourcesModal.Error = err.Error()
			}
			m.Catalog = snap
			notifyMarketUI(s, deps)
			EnsureMissingIconsAsync(s, snap.Entries, deps.SyncHubState)
		})
	})
}

// SetOfficialURLAsync 设置或重置内置官方源的自定义镜像 URL（空串恢复默认），随后强制刷新官方目录。
func SetOfficialURLAsync(s *state.App, deps Deps, rawURL string) {
	if s == nil || s.RT == nil || s.RT.Ext == nil || s.RT.Ext.MarketManager == nil {
		return
	}
	modal := &s.AgentRuntime.ExtensionsHub.Market.SourcesModal
	modal.RefreshingID = "official"
	modal.Error = ""
	notifyMarketUI(s, deps)

	mgr, pctx := s.RT.Ext.MarketManager, lifeCtxOrBg(s)
	spawnBG(s, func() {
		snap, err := mgr.SetOfficialURL(rawURL)
		if err == nil {
			snap, err = mgr.RefreshSource(pctx, "official")
		}
		override := mgr.OfficialURLOverride()
		postUI(s, func() {
			m := &s.AgentRuntime.ExtensionsHub.Market
			m.SourcesModal.RefreshingID = ""
			m.SourcesModal.OfficialURLDraft = override
			if err != nil {
				m.SourcesModal.Error = err.Error()
				m.Catalog = snap
				notifyMarketUI(s, deps)
				return
			}
			m.SourcesModal.EditingOfficial = false
			m.SourcesModal.Error = ""
			m.Catalog = snap
			notifyMarketUI(s, deps)
			EnsureMissingIconsAsync(s, snap.Entries, deps.SyncHubState)
			s.PushToast(ui.Toast{Title: locales.ExtMarketOfficialURLUpdatedToast(), Type: "info"})
		})
	})
}
