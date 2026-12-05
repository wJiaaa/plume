// Package splitview 实现 plume.split-view 双会话分屏内置插件的 L3 原生 MyGo UI 贡献与宿主状态联动。
// 本包严禁反向导入 plume/internal/app/shell，亦严禁直引 internal/plugin/host 或 pkg/pluginsdk。
// plugin.go 定义插件主结构体、清单声明、生命周期 Activate/Deactivate 及可见性与窗格同步辅助。
package splitview

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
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
	_ stateplugins.SidebarContributor     = (*Plugin)(nil)
	_ stateplugins.CommandContributor     = (*Plugin)(nil)
	_ stateplugins.SettingsContributor    = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber = (*Plugin)(nil)
)

type dividerDragState struct {
	active      bool
	started     bool
	dirty       bool
	startLeftW  float32
	startShare  float32
	deltaX      float32
	pointerY    float32
	hasPointerY bool
	handle      ui.Handle
}

func (d *dividerDragState) reset() {
	d.active = false
	d.started = false
	d.dirty = false
	d.startLeftW = 0
	d.startShare = 0
	d.deltaX = 0
}

// Plugin 是 plume.split-view 内置插件的 L3 原生宿主适配器。
type Plugin struct {
	app        *state.App
	ctrl       *splitdomain.Controller
	mu         sync.RWMutex
	host       stateplugins.HostContext
	lastStageW float32
	enabled    atomic.Bool
	drag       dividerDragState
}

// New 构造绑定指定应用状态内核的双会话分屏内置插件实例。
func New(a *state.App) *Plugin {
	initialShare := splitdomain.DefaultShare
	if a != nil {
		initialShare = a.Prefs.ResolvedChatSplitRatio()
	}
	return &Plugin{
		app:  a,
		ctrl: splitdomain.NewController(initialShare),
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
		Capabilities:   []string{"stage.layout", "sidebar.menu", "sidebar.badges", "commands", "settings"},
	}
}

// Priority 返回双会话分屏插件的确定性贡献派发优先级。
func (p *Plugin) Priority() int {
	return splitPluginPriority
}

// Activate 激活双会话分屏插件：恢复持久化分屏比例并向 desktop/windows 注册双屏可见性查询。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	p.mu.Lock()
	p.host = ctx
	p.mu.Unlock()

	if p.app != nil {
		p.ctrl.SetShare(p.app.Prefs.ResolvedChatSplitRatio())
		deskwin.SetExtraSessionVisibilityCheck(p.app, p.isSessionVisibleInSplit)
	}
	p.enabled.Store(true)
	return nil
}

// Deactivate 热停用双会话分屏插件：优雅收拢双屏回当前激活会话、重置 a.Panes 并注销可见性回调。
func (p *Plugin) Deactivate(_ context.Context) error {
	p.enabled.Store(false)
	p.drag.reset()

	p.mu.Lock()
	host := p.host
	p.host = nil
	p.lastStageW = 0
	p.mu.Unlock()

	if p.app != nil {
		deskwin.SetExtraSessionVisibilityCheck(p.app, nil)
		p.collapseToActiveSinglePane()
	}
	p.ctrl.Reset()
	if host != nil {
		host.RequestRepaint()
	}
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
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.EmitEvent(ev)
		return
	}
	if p.app != nil && p.app.AgentRuntime.Plugins != nil {
		p.app.AgentRuntime.Plugins.PublishEvent(ev)
	}
}

func (p *Plugin) messages(c *ui.Context) locales.Messages {
	if c != nil {
		return locales.In(c.Locale())
	}
	return locales.In(i18n.Locale())
}

func (p *Plugin) windowWidth(c *ui.Context) float32 {
	if c != nil {
		if w, _ := c.Size(); w > 0 {
			return w
		}
	}
	if p.app != nil {
		if p.app.LastWinW > 0 {
			return p.app.LastWinW
		}
		if p.app.MainWindowBounds != nil {
			if b := p.app.MainWindowBounds(); b.Width > 0 {
				return float32(b.Width)
			}
		}
	}
	return 0
}

func (p *Plugin) recordedStageW() float32 {
	p.mu.RLock()
	w := p.lastStageW
	p.mu.RUnlock()
	return w
}

func (p *Plugin) setRecordedStageW(w float32) {
	p.mu.Lock()
	p.lastStageW = w
	p.mu.Unlock()
}

func (p *Plugin) persistShare(share float32) float32 {
	norm := p.ctrl.SetShare(share)
	if p.app != nil {
		p.app.Prefs.ChatSplitRatio = norm
		p.app.SavePreferences()
	}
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
