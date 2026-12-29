// plugins_signals.go 定义插件域窄职责修订信号与声明式轻槽位修订信号（PluginsReactiveSignals），核心入口为 NewPluginsReactiveSignals。
package extensions

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

// PluginsReactiveSignals 封装插件域窄职责修订信号与声明式轻槽位修订信号（主线程独占、零锁）。
type PluginsReactiveSignals struct {
	CatalogRev      *ui.Signal[uint64]
	UIMountRev      *ui.Signal[uint64]
	RulesRev        *ui.Signal[uint64]
	StewardRev      *ui.Signal[uint64]
	EngineModelsRev *ui.Signal[uint64]
	ExtHubRev       *ui.Signal[uint64]
	NotifsRev       *ui.Signal[uint64]

	SessionMarkRev *ui.Signal[uint64]
	StartPaneRev   *ui.Signal[uint64]
	LightSlotsRev  *ui.Signal[uint64]
}

// NewPluginsReactiveSignals 创建全部插件域细粒度响应式信号。
func NewPluginsReactiveSignals() *PluginsReactiveSignals {
	return &PluginsReactiveSignals{
		CatalogRev:      ui.NewSignal(uint64(0)),
		UIMountRev:      ui.NewSignal(uint64(0)),
		RulesRev:        ui.NewSignal(uint64(0)),
		StewardRev:      ui.NewSignal(uint64(0)),
		EngineModelsRev: ui.NewSignal(uint64(0)),
		ExtHubRev:       ui.NewSignal(uint64(0)),
		NotifsRev:       ui.NewSignal(uint64(0)),
		SessionMarkRev:  ui.NewSignal(uint64(0)),
		StartPaneRev:    ui.NewSignal(uint64(0)),
		LightSlotsRev:   ui.NewSignal(uint64(0)),
	}
}

// WatchCatalog 响应式订阅插件目录与启停态修订号。
func (p *PluginsReactiveSignals) WatchCatalog() uint64 { return kit.WatchExistingRev(p.CatalogRev) }

// BumpCatalog 在主线程递增插件目录修订号。
func (p *PluginsReactiveSignals) BumpCatalog() { kit.BumpExistingRev(p.CatalogRev) }

// WatchUIMount 响应式订阅插件原生/WebView 槽位挂载与浮层态修订号。
func (p *PluginsReactiveSignals) WatchUIMount() uint64 { return kit.WatchExistingRev(p.UIMountRev) }

// BumpUIMount 在主线程递增插件 UI 挂载修订号。
func (p *PluginsReactiveSignals) BumpUIMount() { kit.BumpExistingRev(p.UIMountRev) }

// WatchRules 响应式订阅插件注入规则索引修订号。
func (p *PluginsReactiveSignals) WatchRules() uint64 { return kit.WatchExistingRev(p.RulesRev) }

// BumpRules 在主线程递增插件规则索引修订号。
func (p *PluginsReactiveSignals) BumpRules() { kit.BumpExistingRev(p.RulesRev) }

// WatchSteward 响应式订阅插件代管会话横幅与状态修订号。
func (p *PluginsReactiveSignals) WatchSteward() uint64 { return kit.WatchExistingRev(p.StewardRev) }

// BumpSteward 在主线程递增插件代管状态修订号。
func (p *PluginsReactiveSignals) BumpSteward() { kit.BumpExistingRev(p.StewardRev) }

// WatchEngineModels 响应式订阅外部引擎动态模型列表修订号。
func (p *PluginsReactiveSignals) WatchEngineModels() uint64 {
	return kit.WatchExistingRev(p.EngineModelsRev)
}

// BumpEngineModels 在主线程递增外部引擎模型列表修订号。
func (p *PluginsReactiveSignals) BumpEngineModels() { kit.BumpExistingRev(p.EngineModelsRev) }

// WatchExtHub 响应式订阅扩展与插件市场中心页修订号。
func (p *PluginsReactiveSignals) WatchExtHub() uint64 { return kit.WatchExistingRev(p.ExtHubRev) }

// BumpExtHub 在主线程递增扩展中心页修订号。
func (p *PluginsReactiveSignals) BumpExtHub() { kit.BumpExistingRev(p.ExtHubRev) }

// WatchNotifs 响应式订阅插件通知列表与未读数修订号。
func (p *PluginsReactiveSignals) WatchNotifs() uint64 { return kit.WatchExistingRev(p.NotifsRev) }

// BumpNotifs 在主线程递增插件通知修订号。
func (p *PluginsReactiveSignals) BumpNotifs() { kit.BumpExistingRev(p.NotifsRev) }

// WatchSessionMark 响应式订阅会话行插件角标修订号。
func (p *PluginsReactiveSignals) WatchSessionMark() uint64 {
	return kit.WatchExistingRev(p.SessionMarkRev)
}

// BumpSessionMark 在主线程递增会话行插件角标修订号。
func (p *PluginsReactiveSignals) BumpSessionMark() { kit.BumpExistingRev(p.SessionMarkRev) }

// WatchStartPane 响应式订阅开始页插件卡片修订号。
func (p *PluginsReactiveSignals) WatchStartPane() uint64 {
	return kit.WatchExistingRev(p.StartPaneRev)
}

// BumpStartPane 在主线程递增开始页插件卡片修订号。
func (p *PluginsReactiveSignals) BumpStartPane() { kit.BumpExistingRev(p.StartPaneRev) }

// WatchLightSlots 响应式订阅顶栏/底栏轻槽位修订号。
func (p *PluginsReactiveSignals) WatchLightSlots() uint64 {
	return kit.WatchExistingRev(p.LightSlotsRev)
}

// BumpLightSlots 在主线程递增轻槽位修订号。
func (p *PluginsReactiveSignals) BumpLightSlots() { kit.BumpExistingRev(p.LightSlotsRev) }
