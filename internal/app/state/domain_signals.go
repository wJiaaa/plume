// domain_signals.go 定义插件域（PluginsReactiveSignals）、右侧面板域（PanelReactiveSignals）与工作区弹层的细粒度主线程响应式信号。
package state

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/pane"
)

// DraftSyncCommand 与 PaneComposerSignals 透传 state/kit/pane 窗格输入框细粒度响应式信号类型。
type (
	DraftSyncCommand    = pane.DraftSyncCommand
	PaneComposerSignals = pane.PaneComposerSignals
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
func (p *PluginsReactiveSignals) WatchCatalog() uint64 { return watchExistingRev(p.CatalogRev) }

// BumpCatalog 在主线程递增插件目录修订号。
func (p *PluginsReactiveSignals) BumpCatalog() { bumpExistingRev(p.CatalogRev) }

// WatchUIMount 响应式订阅插件原生/WebView 槽位挂载与浮层态修订号。
func (p *PluginsReactiveSignals) WatchUIMount() uint64 { return watchExistingRev(p.UIMountRev) }

// BumpUIMount 在主线程递增插件 UI 挂载修订号。
func (p *PluginsReactiveSignals) BumpUIMount() { bumpExistingRev(p.UIMountRev) }

// WatchRules 响应式订阅插件注入规则索引修订号。
func (p *PluginsReactiveSignals) WatchRules() uint64 { return watchExistingRev(p.RulesRev) }

// BumpRules 在主线程递增插件规则索引修订号。
func (p *PluginsReactiveSignals) BumpRules() { bumpExistingRev(p.RulesRev) }

// WatchSteward 响应式订阅插件代管会话横幅与状态修订号。
func (p *PluginsReactiveSignals) WatchSteward() uint64 { return watchExistingRev(p.StewardRev) }

// BumpSteward 在主线程递增插件代管状态修订号。
func (p *PluginsReactiveSignals) BumpSteward() { bumpExistingRev(p.StewardRev) }

// WatchEngineModels 响应式订阅外部引擎动态模型列表修订号。
func (p *PluginsReactiveSignals) WatchEngineModels() uint64 {
	return watchExistingRev(p.EngineModelsRev)
}

// BumpEngineModels 在主线程递增外部引擎模型列表修订号。
func (p *PluginsReactiveSignals) BumpEngineModels() { bumpExistingRev(p.EngineModelsRev) }

// WatchExtHub 响应式订阅扩展与插件市场中心页修订号。
func (p *PluginsReactiveSignals) WatchExtHub() uint64 { return watchExistingRev(p.ExtHubRev) }

// BumpExtHub 在主线程递增扩展中心页修订号。
func (p *PluginsReactiveSignals) BumpExtHub() { bumpExistingRev(p.ExtHubRev) }

// WatchNotifs 响应式订阅插件通知列表与未读数修订号。
func (p *PluginsReactiveSignals) WatchNotifs() uint64 { return watchExistingRev(p.NotifsRev) }

// BumpNotifs 在主线程递增插件通知修订号。
func (p *PluginsReactiveSignals) BumpNotifs() { bumpExistingRev(p.NotifsRev) }

// WatchSessionMark 响应式订阅会话行插件角标修订号。
func (p *PluginsReactiveSignals) WatchSessionMark() uint64 {
	return watchExistingRev(p.SessionMarkRev)
}

// BumpSessionMark 在主线程递增会话行插件角标修订号。
func (p *PluginsReactiveSignals) BumpSessionMark() { bumpExistingRev(p.SessionMarkRev) }

// WatchStartPane 响应式订阅开始页插件卡片修订号。
func (p *PluginsReactiveSignals) WatchStartPane() uint64 { return watchExistingRev(p.StartPaneRev) }

// BumpStartPane 在主线程递增开始页插件卡片修订号。
func (p *PluginsReactiveSignals) BumpStartPane() { bumpExistingRev(p.StartPaneRev) }

// WatchLightSlots 响应式订阅顶栏/底栏轻槽位修订号。
func (p *PluginsReactiveSignals) WatchLightSlots() uint64 { return watchExistingRev(p.LightSlotsRev) }

// BumpLightSlots 在主线程递增轻槽位修订号。
func (p *PluginsReactiveSignals) BumpLightSlots() { bumpExistingRev(p.LightSlotsRev) }

// PluginsSignals 惰性创建并返回插件域细粒度主线程响应式信号集合。
func (a *App) PluginsSignals() *PluginsReactiveSignals {
	if a == nil {
		return nil
	}
	if a.AgentRuntime.PluginsReactive == nil {
		a.AgentRuntime.PluginsReactive = NewPluginsReactiveSignals()
	}
	return a.AgentRuntime.PluginsReactive
}

// SetStewardBanner 在主线程差量更新插件代管横幅快照，并精准推进 StewardRev 信号。
func (a *App) SetStewardBanner(next StewardBannerState) {
	if a == nil || a.AgentRuntime.Steward == next {
		return
	}
	a.AgentRuntime.Steward = next
	if ps := a.AgentRuntime.PluginsReactive; ps != nil {
		ps.BumpSteward()
	}
}

// PanelReactiveSignals 封装右侧面板框架、标签元数据、五大内置子面板与面板内浮层的 8 个细粒度主线程响应式信号。
type PanelReactiveSignals struct {
	FrameRev      *ui.Signal[uint64]
	TabMetaRev    *ui.Signal[uint64]
	FilesRev      *ui.Signal[uint64]
	GitRev        *ui.Signal[uint64]
	TerminalRev   *ui.Signal[uint64]
	PreviewRev    *ui.Signal[uint64]
	PlanRev       *ui.Signal[uint64]
	PanelModalRev *ui.Signal[uint64]
}

// NewPanelReactiveSignals 创建全部面板域细粒度响应式信号。
func NewPanelReactiveSignals() *PanelReactiveSignals {
	return &PanelReactiveSignals{
		FrameRev:      ui.NewSignal(uint64(0)),
		TabMetaRev:    ui.NewSignal(uint64(0)),
		FilesRev:      ui.NewSignal(uint64(0)),
		GitRev:        ui.NewSignal(uint64(0)),
		TerminalRev:   ui.NewSignal(uint64(0)),
		PreviewRev:    ui.NewSignal(uint64(0)),
		PlanRev:       ui.NewSignal(uint64(0)),
		PanelModalRev: ui.NewSignal(uint64(0)),
	}
}

// WatchFrame 响应式订阅右侧面板外壳与标签页布局修订号。
func (p *PanelReactiveSignals) WatchFrame() uint64 { return watchExistingRev(p.FrameRev) }

// BumpFrame 在主线程递增右侧面板外壳修订号。
func (p *PanelReactiveSignals) BumpFrame() { bumpExistingRev(p.FrameRev) }

// WatchTabMeta 响应式订阅右侧面板标签标题与角标元数据修订号。
func (p *PanelReactiveSignals) WatchTabMeta() uint64 { return watchExistingRev(p.TabMetaRev) }

// BumpTabMeta 在主线程递增右侧面板标签元数据修订号。
func (p *PanelReactiveSignals) BumpTabMeta() { bumpExistingRev(p.TabMetaRev) }

// WatchFiles 响应式订阅文件树面板修订号。
func (p *PanelReactiveSignals) WatchFiles() uint64 { return watchExistingRev(p.FilesRev) }

// BumpFiles 在主线程递增文件树面板修订号。
func (p *PanelReactiveSignals) BumpFiles() { bumpExistingRev(p.FilesRev) }

// WatchGit 响应式订阅 Git 面板修订号。
func (p *PanelReactiveSignals) WatchGit() uint64 { return watchExistingRev(p.GitRev) }

// BumpGit 在主线程递增 Git 面板修订号。
func (p *PanelReactiveSignals) BumpGit() { bumpExistingRev(p.GitRev) }

// WatchTerminal 响应式订阅终端面板修订号。
func (p *PanelReactiveSignals) WatchTerminal() uint64 { return watchExistingRev(p.TerminalRev) }

// BumpTerminal 在主线程递增终端面板修订号。
func (p *PanelReactiveSignals) BumpTerminal() { bumpExistingRev(p.TerminalRev) }

// WatchPreview 响应式订阅预览面板修订号。
func (p *PanelReactiveSignals) WatchPreview() uint64 { return watchExistingRev(p.PreviewRev) }

// BumpPreview 在主线程递增预览面板修订号。
func (p *PanelReactiveSignals) BumpPreview() { bumpExistingRev(p.PreviewRev) }

// BumpPlan 在主线程递增计划面板修订号。
func (p *PanelReactiveSignals) BumpPlan() { bumpExistingRev(p.PlanRev) }

// WatchPanelModal 响应式订阅面板内弹窗与浮层菜单修订号。
func (p *PanelReactiveSignals) WatchPanelModal() uint64 { return watchExistingRev(p.PanelModalRev) }

// BumpPanelModal 在主线程递增面板内弹窗修订号。
func (p *PanelReactiveSignals) BumpPanelModal() { bumpExistingRev(p.PanelModalRev) }

// PanelSignals 惰性创建并返回右侧面板域 8 个细粒度主线程响应式信号集合。
func (a *App) PanelSignals() *PanelReactiveSignals {
	if a == nil {
		return nil
	}
	if a.AgentRuntime.PanelReactive == nil {
		a.AgentRuntime.PanelReactive = NewPanelReactiveSignals()
	}
	return a.AgentRuntime.PanelReactive
}

// WatchProjectPickerRev 响应式订阅项目选择器弹层的开关与过滤修订号。
func (w *WorkspaceUIState) WatchProjectPickerRev() uint64 {
	if w == nil {
		return 0
	}
	return ensureRevSignal(&w.projectPickerRev).Get()
}

// BumpProjectPicker 递增项目选择器弹层修订号。
func (w *WorkspaceUIState) BumpProjectPicker() {
	if w != nil {
		bumpRevSignal(&w.projectPickerRev)
	}
}

// WatchBranchMenuRev 响应式订阅分支切换菜单弹层的开关、搜索与列表修订号。
func (w *WorkspaceUIState) WatchBranchMenuRev() uint64 {
	if w == nil {
		return 0
	}
	return ensureRevSignal(&w.branchMenuRev).Get()
}

// BumpBranchMenu 递增分支切换菜单弹层修订号。
func (w *WorkspaceUIState) BumpBranchMenu() {
	if w != nil {
		bumpRevSignal(&w.branchMenuRev)
	}
}

// WatchWorkspaceRev 响应式订阅工作区栏、Git 忙碌态、工作树勾选与默认模型相关修订号。
func (w *WorkspaceUIState) WatchWorkspaceRev() uint64 {
	if w == nil {
		return 0
	}
	return ensureRevSignal(&w.workspaceRev).Get()
}

// BumpWorkspace 递增工作区栏与工作树状态修订号。
func (w *WorkspaceUIState) BumpWorkspace() {
	if w != nil {
		bumpRevSignal(&w.workspaceRev)
	}
}
