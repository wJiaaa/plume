// Package splitview 实现 plume.split-view 双会话分屏内置插件的 L3 原生 MyGo UI 贡献与宿主状态联动。
// 本包严禁反向导入 plume/internal/app/shell，亦严禁直引 internal/plugin/host 或 pkg/pluginsdk。
// plugin.go 定义插件主结构体、清单声明、生命周期 Activate/Deactivate 及可见性与窗格同步辅助。
package splitview

import (
	"context"
	"sync/atomic"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	splitdomain "plume/internal/plugin/builtin/splitview"
	"plume/internal/ui/tokens/icons"
)

const splitPluginPriority = 10

var (
	_ stateplugins.BuiltinPlugin          = (*Plugin)(nil)
	_ stateplugins.Prioritized            = (*Plugin)(nil)
	_ stateplugins.StageLayoutContributor = (*Plugin)(nil)
	_ stateplugins.StageTopRowContributor = (*Plugin)(nil)
	_ stateplugins.SidebarContributor     = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber = (*Plugin)(nil)
)

type dividerDragState struct {
	active      bool
	started     bool
	dirty       bool
	startWinX   float32
	startLeftW  float32
	startShare  float32
	deltaX      float32
	pointerY    float32
	hasPointerY bool
	handle      ui.Element
}

func (d *dividerDragState) reset() {
	d.active = false
	d.started = false
	d.dirty = false
	d.startWinX = 0
	d.startLeftW = 0
	d.startShare = 0
	d.deltaX = 0
}

// Host 定义双会话分屏插件对主壳层的显式回调依赖。
type Host struct {
	OnWorkspaceChanged                func()
	RestoreDraft                      func(sessionID string)
	RestoreSessionPanelState          func(sessionID string)
	SessionTitleByID                  func(id string) string
	SetSessionActivity                func(sessionID string, activity state.SessionActivity)
	ShowSession                       func(id string)
	SyncOpenPanelsWorkspace           func(force bool)
	SyncSessionModelAndEffortOnSwitch func()
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

// Plugin 是 plume.split-view 内置插件的 L3 原生宿主适配器（纯主线程 UI 布局插件，零锁）。
type Plugin struct {
	app        *state.App
	shellHost  *Host
	ctrl       *splitdomain.Controller
	host       stateplugins.HostContext
	lastStageW float32
	enabled    atomic.Bool
	drag       dividerDragState
	uiRev      *ui.Signal[uint64]
}

func (p *Plugin) ensureRev() *ui.Signal[uint64] {
	if p.uiRev == nil {
		p.uiRev = ui.NewSignal[uint64](0)
	}
	return p.uiRev
}

func (p *Plugin) bumpUI() {
	if p == nil {
		return
	}
	if p.uiRev != nil {
		p.uiRev.Set(p.uiRev.Peek() + 1)
	}
	if p.app != nil {
		p.app.Signals.Notify(kit.DomainLayout, kit.DomainChat)
	}
}

// New 构造绑定指定应用状态内核的双会话分屏内置插件实例（比例仅驻留内存，默认 0.5）。
func New(a *state.App, h *Host) *Plugin {
	return &Plugin{
		app:       a,
		shellHost: h.orEmpty(),
		ctrl:      splitdomain.NewController(splitdomain.DefaultShare),
	}
}

// Controller 返回底层 L1 纯领域分屏状态机（供同包测试与集成诊断核验）。
func (p *Plugin) Controller() *splitdomain.Controller {
	return p.ctrl
}

// Manifest 声明 plume.split-view 的保留 ID、双语展示文案、分类、图标与热停用元数据。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             splitdomain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return m.SplitPluginName() },
		Desc:           func(m locales.Messages) string { return m.SplitPluginDesc() },
		Category:       stateplugins.CategoryWorkspace,
		Icon:           icons.Columns,
		DefaultEnabled: true,
		CanDisable:     true,
		Capabilities:   []string{"stage.layout", "sidebar.menu"},
	}
}

// Priority 返回双会话分屏插件的确定性贡献派发优先级。
func (p *Plugin) Priority() int {
	return splitPluginPriority
}

// Activate 激活双会话分屏插件：重置内存分屏比例并向 desktop/windows 注册双屏可见性查询。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	p.host = ctx

	p.setMemoryShare(splitdomain.DefaultShare)
	if p.app != nil {
		deskwin.SetExtraSessionVisibilityCheck(p.app, p.isSessionVisibleInSplit)
	}
	p.enabled.Store(true)
	return nil
}

// Deactivate 热停用双会话分屏插件：优雅收拢双屏回当前激活会话、重置 a.Panes 并注销可见性回调。
func (p *Plugin) Deactivate(_ context.Context) error {
	p.enabled.Store(false)
	p.drag.reset()

	host := p.host
	p.host = nil
	p.lastStageW = 0

	if p.app != nil {
		deskwin.SetExtraSessionVisibilityCheck(p.app, nil)
		p.collapseToActiveSinglePane()
	}
	p.ctrl.Reset()
	if p.app != nil {
		p.app.ChatSplit.Share = splitdomain.DefaultShare
	}
	if host != nil {
		host.RequestRepaint()
	}
	p.bumpUI()
	return nil
}

// collapseToActiveSinglePane 在停用分屏时保留当前激活窗格及其草稿/历史，安全收回单屏。
func (p *Plugin) collapseToActiveSinglePane() {
	a := p.app
	if a == nil {
		return
	}
	mgr := a.EnsurePanes()
	if mgr == nil {
		return
	}
	snap := p.captureDraftSnapshot()
	if mgr.IsSplit() {
		if mgr.ActiveID == pane.SecondaryID {
			mgr.ClosePane(pane.PrimaryID)
		} else {
			mgr.ClosePane(pane.SecondaryID)
		}
	}
	if mgr.Primary != nil {
		mgr.Primary.SessionID = a.CurrentID
		mgr.ActiveID = mgr.Primary.ID
	}
	p.restoreDraftsAfterTransition(snap)
}

func (p *Plugin) isSessionVisibleInSplit(sessionID string) bool {
	if !p.enabled.Load() || sessionID == "" {
		return false
	}
	for _, id := range p.VisibleSessionIDs() {
		if id == sessionID {
			return true
		}
	}
	return false
}

func (p *Plugin) emitEvent(ev stateplugins.SessionEvent) {
	if p.host != nil {
		p.host.EmitEvent(ev)
		return
	}
	if p.app != nil && p.app.RT.Ext.Plugins != nil {
		p.app.RT.Ext.Plugins.PublishEvent(ev)
	}
}

func tryCurrentUI() (c *ui.Context) {
	defer func() { _ = recover() }()
	return ui.Current()
}

func (p *Plugin) messages() locales.Messages {
	if c := tryCurrentUI(); c != nil {
		return locales.In(ui.Untrack(c.Locale))
	}
	return locales.In(i18n.Locale())
}

func (p *Plugin) messagesReader() func() locales.Messages {
	if c := tryCurrentUI(); c != nil {
		return func() locales.Messages { return locales.In(c.Locale()) }
	}
	return func() locales.Messages { return locales.In(i18n.Locale()) }
}

func (p *Plugin) windowWidth() float32 {
	if c := tryCurrentUI(); c != nil {
		if sz := ui.Untrack(c.Size().Get); sz.Width > 0 {
			return sz.Width
		}
	}
	if p.app != nil {
		if p.app.Overlays.LastWinW > 0 {
			return p.app.Overlays.LastWinW
		}
		if p.app.Host.MainWindowBounds != nil {
			if b := p.app.Host.MainWindowBounds(); b.Width > 0 {
				return float32(b.Width)
			}
		}
	}
	return 0
}

func (p *Plugin) recordedStageW() float32 {
	return p.lastStageW
}

func (p *Plugin) setRecordedStageW(w float32) {
	p.lastStageW = w
}

func (p *Plugin) setMemoryShare(share float32) float32 {
	norm := p.ctrl.SetShare(share)
	if p.app != nil {
		p.app.ChatSplit.Share = norm
	}
	p.bumpUI()
	return norm
}

func sideToPaneID(side splitdomain.Side) string {
	if side == splitdomain.SideRight {
		return pane.SecondaryID
	}
	return pane.PrimaryID
}

func parseSideFromPaneID(paneID string) (splitdomain.Side, bool) {
	switch paneID {
	case splitdomain.PaneLeftID, pane.PrimaryID:
		return splitdomain.SideLeft, true
	case splitdomain.PaneRightID, pane.SecondaryID:
		return splitdomain.SideRight, true
	default:
		return splitdomain.SideLeft, false
	}
}
