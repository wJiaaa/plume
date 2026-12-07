// adapter.go 提供 ExternalUIAdapter 连接隔离 HTML 宿主 Manager 与原生轻槽位 pluginsurface.State，
// 维护按 SlotKind 索引的无锁目录快照缓存，并实现主视图挂载、独立页与右侧面板（含副窗）接入。
package pluginui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/state/environment"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const externalSlotPrefix, defaultCardHeight, defaultSettingsHeight = "ext:", float32(280), float32(320)

var (
	_ stateplugins.RailPageContributor              = (*ExternalUIAdapter)(nil)
	_ stateplugins.PanelTabContributor              = (*ExternalUIAdapter)(nil)
	_ stateplugins.PanelTabMetaProvider             = (*ExternalUIAdapter)(nil)
	_ stateplugins.PanelTabCloseGuard               = (*ExternalUIAdapter)(nil)
	_ stateplugins.SettingsContributor              = (*ExternalUIAdapter)(nil)
	_ stateplugins.ExternalSettingsProvider         = (*ExternalUIAdapter)(nil)
	_ stateplugins.ComposerAboveContributor         = (*ExternalUIAdapter)(nil)
	_ stateplugins.ComposerChipContributor          = (*ExternalUIAdapter)(nil)
	_ stateplugins.EnvironmentSectionContributor    = (*ExternalUIAdapter)(nil)
	_ stateplugins.SidebarContributor               = (*ExternalUIAdapter)(nil)
	_ stateplugins.ChatCardContributor              = (*ExternalUIAdapter)(nil)
	_ stateplugins.SelectionActionContributor       = (*ExternalUIAdapter)(nil)
	_ stateplugins.QueueActionContributor           = (*ExternalUIAdapter)(nil)
	_ stateplugins.LinkOpenerContributor            = (*ExternalUIAdapter)(nil)
	_ stateplugins.DeleteNoteContributor            = (*ExternalUIAdapter)(nil)
	_ stateplugins.WelcomeLineContributor           = (*ExternalUIAdapter)(nil)
	_ stateplugins.CodeBlockContributor             = (*ExternalUIAdapter)(nil)
	_ stateplugins.DocumentViewerContributor        = (*ExternalUIAdapter)(nil)
	_ stateplugins.DocumentViewerCleanupContributor = (*ExternalUIAdapter)(nil)
	_ stateplugins.RequestCardContributor           = (*ExternalUIAdapter)(nil)
	_ stateplugins.RequestCardCleanupContributor    = (*ExternalUIAdapter)(nil)
	_ stateplugins.ConversationCardContributor      = (*ExternalUIAdapter)(nil)
	_ stateplugins.ComposerSlotContributor          = (*ExternalUIAdapter)(nil)
	_ stateplugins.TurnSlotContributor              = (*ExternalUIAdapter)(nil)
	_ stateplugins.TerminalOpenerContributor        = (*ExternalUIAdapter)(nil)
	_ stateplugins.TerminalRunnerContributor        = (*ExternalUIAdapter)(nil)
	_ stateplugins.RailMeterContributor             = (*ExternalUIAdapter)(nil)
	_ stateplugins.RailPageSidebarContributor       = (*ExternalUIAdapter)(nil)

	slotIconMap = map[string]*ui.SVG{
		"grid": icons.LayoutGrid, "code": icons.Code2, "terminal": icons.Terminal, "git": icons.GitBranch, "camera": icons.Camera, "scissors": icons.Scissors,
		"settings": icons.Settings, "search": icons.Search, "bell": icons.Bell, "clock": icons.Clock, "folder": icons.FolderOpen, "pin": icons.Pin,
		"file": icons.FileText, "globe": icons.Globe, "sparkles": icons.Sparkles, "wrench": icons.Wrench, "download": icons.Download, "eraser": icons.Eraser,
		"house": icons.House, "home": icons.House, "server": icons.Server, "images": icons.Images, "rotate-ccw": icons.RotateCcw,
	}
	envPositionMap = map[uischema.EnvPosition]environment.Place{
		uischema.EnvPositionTop: environment.PlaceHead, uischema.EnvPositionBeforeTools: environment.PlaceVCS,
		uischema.EnvPositionAfterTools: environment.PlaceBackground, uischema.EnvPositionInline: environment.PlaceOutput,
		uischema.EnvPositionFooter: environment.PlaceFoot,
	}
)

// ExternalUIAdapterConfig 配置外部插件双层 UI 适配器所需的宿主管理器、原生轻槽位状态与目录快照源。
type ExternalUIAdapterConfig struct {
	Manager          *Manager
	Surfaces         *pluginsurface.State
	WindowFn         func() *mygo.Window
	CatalogFn        func() []ExternalSlotEntry
	CatalogVersionFn func() uint64
	OnSlotAction     func(pluginID, slotID, actionID, sessionID string, payload map[string]any)
}

type panelClosePrompt struct {
	pluginID, surfaceID, kind, title, message string
	tabID                                     int
	confirmClose                              func(c *ui.Context)
}

// ExternalUIAdapter 统一承接外部插件第一层隔离 HTML 视图与第二层原生轻槽位，按标准 Contributor 契约接入桌面壳层。
type ExternalUIAdapter struct {
	cfg         ExternalUIAdapterConfig
	catalog     atomic.Pointer[slotCatalogCache]
	closePrompt atomic.Pointer[panelClosePrompt]
}

// NewExternalUIAdapter 构造外部插件双层 UI Contributor 适配器。
func NewExternalUIAdapter(cfg ExternalUIAdapterConfig) *ExternalUIAdapter {
	return &ExternalUIAdapter{cfg: cfg}
}

// InvalidateCatalogCache 主动清空按 SlotKind 索引的目录快照缓存，强制下次查询重建。
func (a *ExternalUIAdapter) InvalidateCatalogCache() {
	if a != nil {
		a.catalog.Store(nil)
	}
}

// BuildHTMLSurface 挂载并渲染单个外部插件隔离 HTML 视图；按槽位分层判断遮挡（设置页不受自身弹窗遮挡）。
func (a *ExternalUIAdapter) BuildHTMLSurface(c *ui.Context, p theme.Palette, desc SurfaceDescriptor, width, height float32) {
	a.BuildHTMLSurfaceWithFallback(c, p, desc, width, height, nil)
}

// BuildHTMLSurfaceWithFallback 挂载并渲染单个隔离 HTML 视图；若挂载失败且提供 fallback，则清晰回退至宿主原生视图。
func (a *ExternalUIAdapter) BuildHTMLSurfaceWithFallback(c *ui.Context, p theme.Palette, desc SurfaceDescriptor, width, height float32, fallback func()) bool {
	if c == nil || a == nil || a.cfg.Manager == nil {
		if fallback != nil {
			fallback()
		}
		return false
	}
	a.cfg.Manager.SyncTheme(p)
	title := firstNonEmptyStr(desc.Title, desc.DisplayName, desc.PluginID)
	if !desc.Popout && a.cfg.Manager.IsOccludedFor(desc.Slot) {
		box := p.CacheLayer(ui.Column(c.Key("ext-wv-occ-"+desc.SurfaceID)).FillWidth().
			Background(p.Sidebar).Border(1, p.LineSoft).Radius(p.RCard).Center())
		setBoxHeight(box, height).Children(func() {
			ui.Text(c, title).FontSize(theme.FontCaption).
				TextColor(p.InkMuted.Alpha(theme.Lerp(0.75, 0.85, p.DarkMix)))
		})
		return true
	}
	var win *mygo.Window
	if !desc.Popout && a.cfg.WindowFn != nil {
		win = a.cfg.WindowFn()
	}
	inst, err := a.cfg.Manager.EnsureMounted(win, desc)
	if err == nil && inst != nil && inst.WebView() != nil {
		el := ui.WebView(c.Key("ext-wv-"+desc.SurfaceID), inst.WebView()).FillWidth()
		if width > 0 {
			el.Width(width)
		}
		setBoxHeight(el, height)
		return true
	}
	if fallback != nil {
		fallback()
		return false
	}
	sub := "隔离视图就绪"
	if err != nil {
		sub = err.Error()
	}
	box := ui.Column(c.Key("ext-wv-fb-"+desc.SurfaceID)).FillWidth().
		Background(p.Card).Border(1, p.LineSoft).Radius(p.RCard).Clip()
	setBoxHeight(box, height).Children(func() {
		feedback.EmptyState(c, p, feedback.EmptySpec{
			Key: "ext-wv-empty-" + desc.SurfaceID, Icon: resolveSlotIcon(desc.Icon), Title: title, Subtitle: sub,
		})
	})
	return false
}

// RailPages 汇总外部插件声明的 page 槽位并透传实时动态角标计数，无声明时返回 nil。
func (a *ExternalUIAdapter) RailPages(_ locales.Messages) (out []stateplugins.RailPageSpec) {
	entries := a.slotsByKind(pluginapi.UISlotPage, "")
	if len(entries) == 0 {
		return nil
	}
	out = make([]stateplugins.RailPageSpec, 0, len(entries))
	for _, e := range entries {
		t := firstNonEmptyStr(e.Slot.Title, e.DisplayName, e.PluginID)
		out = append(out, stateplugins.RailPageSpec{
			ID: externalSlotKey(e.PluginID, e.Slot.ID), Title: t, Tooltip: t,
			Icon: resolveSlotIcon(e.Slot.Icon), BadgeCount: e.BadgeCount, Order: e.Slot.Order,
			NavPlacement:   stateplugins.RailNavPlacement(e.Slot.NavPlacement),
			DefaultNavSlot: stateplugins.RailNavSlot(e.Slot.DefaultNavSlot),
		})
	}
	return out
}

// BuildRailPage 渲染目标外部插件独立主舞台 HTML 页面。
func (a *ExternalUIAdapter) BuildRailPage(c *ui.Context, p theme.Palette, _ locales.Messages, pageID string, width, height float32) {
	if e, ok := a.findSlot(pluginapi.UISlotPage, pageID); ok && c != nil {
		a.mountPane(c, p, "ext-rail-page-"+pageID, descriptorFromEntry(e, pageID, uischema.SlotPage, ""), width, height)
	}
}

// PanelSpecs 汇总外部插件声明的 panel 槽位，无声明时返回 nil。
func (a *ExternalUIAdapter) PanelSpecs(_ locales.Messages) (out []stateplugins.PluginPanelSpec) {
	entries := a.slotsByKind(pluginapi.UISlotPanel, "")
	if len(entries) == 0 {
		return nil
	}
	out = make([]stateplugins.PluginPanelSpec, 0, len(entries))
	for _, e := range entries {
		out = append(out, stateplugins.PluginPanelSpec{
			Kind: externalSlotKey(e.PluginID, e.Slot.ID), Title: firstNonEmptyStr(e.Slot.Title, e.DisplayName, e.PluginID),
			Description: e.DisplayName, Icon: resolveSlotIcon(e.Slot.Icon), Multiple: e.Slot.MultiInstance, Order: e.Slot.Order,
		})
	}
	return out
}

// BuildPanelBody 渲染右侧面板或独立副窗中的外部插件 HTML 标签页内容，尊重 req.Popout 与 req.NewWebView 工厂。
func (a *ExternalUIAdapter) BuildPanelBody(c *ui.Context, p theme.Palette, _ locales.Messages, req stateplugins.PanelBodyReq) {
	if e, ok := a.findSlot(pluginapi.UISlotPanel, req.Kind); ok && c != nil && req.Shown {
		sid := panelSurfaceID(req.Kind, req.TabID, e.Slot.MultiInstance)
		desc := descriptorFromEntry(e, sid, uischema.SlotPanel, firstNonEmptyStr(req.SessionID, req.OwnerSessionID))
		desc.Popout, desc.WindowID, desc.NewWebView = req.Popout, strings.TrimSpace(req.WindowID), req.NewWebView
		a.mountPane(c, p, "ext-panel-body-"+sid, desc, 0, req.PanelH)
	}
}

// CleanupPanelTab 在关闭外部插件面板标签页时立即销毁对应 WebView、清理关闭守卫状态并通知 UnmountUI。
func (a *ExternalUIAdapter) CleanupPanelTab(tabID int, kind string) {
	if a == nil || !strings.HasPrefix(kind, externalSlotPrefix) {
		return
	}
	if cur := a.closePrompt.Load(); cur != nil && cur.tabID == tabID && cur.kind == kind {
		a.closePrompt.CompareAndSwap(cur, nil)
	}
	if a.cfg.Manager != nil {
		a.cfg.Manager.UnmountSurface(fmt.Sprintf("%s:%d", kind, tabID), "panel_closed")
		a.cfg.Manager.UnmountSurface(kind, "panel_closed")
	}
}

// PanelConsumesEscape 在存在挂起关闭确认框时优先消费 Escape，避免直接关窗。
func (a *ExternalUIAdapter) PanelConsumesEscape(_ *ui.Context, tabID int, kind string) bool {
	if a == nil || !strings.HasPrefix(kind, externalSlotPrefix) {
		return false
	}
	cur := a.closePrompt.Load()
	return cur != nil && cur.tabID == tabID && cur.kind == kind
}

func (a *ExternalUIAdapter) mountPane(c *ui.Context, p theme.Palette, key string, desc SurfaceDescriptor, w, h float32) {
	ui.Column(c.Key(key)).FillWidth().Grow(1).MinHeight(0).Background(p.Shell).Clip().Children(func() {
		a.BuildHTMLSurface(c, p, desc, w, h)
	})
}

func (a *ExternalUIAdapter) mountExtraHTML(
	c *ui.Context, p theme.Palette, e ExternalSlotEntry, sid string, slot uischema.SlotKind,
	sessionID, docPath string, popout bool, windowID string, newWV func(mygo.WebViewOptions) *mygo.WebView,
	initCtx json.RawMessage, width, height, fallbackH float32, fallback func(),
) bool {
	desc := descriptorFromEntry(e, sid, slot, sessionID)
	desc.DocumentPath, desc.Popout, desc.WindowID = docPath, popout, strings.TrimSpace(windowID)
	desc.NewWebView, desc.InitialContext = newWV, initCtx
	if height <= 0 && a.cfg.Manager != nil {
		height = a.cfg.Manager.SurfaceHeight(sid, fallbackH)
	}
	return a.BuildHTMLSurfaceWithFallback(c, p, desc, width, height, fallback)
}

func (a *ExternalUIAdapter) catalogSnapshot() *slotCatalogCache {
	if a == nil || a.cfg.CatalogFn == nil {
		return nil
	}
	cur := a.catalog.Load()
	if a.cfg.CatalogVersionFn != nil {
		ver := a.cfg.CatalogVersionFn()
		if cur != nil && cur.hasVersion && cur.version == ver {
			return cur
		}
		raw := a.cfg.CatalogFn()
		next := buildSlotCatalogCache(raw, true, ver, catalogFingerprint(raw))
		a.catalog.Store(next)
		return next
	}
	raw := a.cfg.CatalogFn()
	if len(raw) == 0 {
		if cur != nil && cur.rawLen == 0 {
			return cur
		}
		empty := &slotCatalogCache{}
		a.catalog.Store(empty)
		return empty
	}
	fp := catalogFingerprint(raw)
	if cur != nil && !cur.hasVersion && cur.rawLen == len(raw) && cur.fingerprint == fp {
		return cur
	}
	next := buildSlotCatalogCache(raw, false, 0, fp)
	a.catalog.Store(next)
	return next
}

func (a *ExternalUIAdapter) slotsByKind(kind pluginapi.UISlotKind, pluginID string) []ExternalSlotEntry {
	snap := a.catalogSnapshot()
	if snap == nil {
		return nil
	}
	all := snap.byKind[kind]
	if len(all) == 0 {
		return nil
	}
	if pluginID == "" {
		return a.withLiveBadges(all)
	}
	var out []ExternalSlotEntry
	for _, e := range all {
		if e.PluginID == pluginID {
			out = append(out, a.applyLiveBadge(e))
		}
	}
	return out
}

func (a *ExternalUIAdapter) withLiveBadges(items []ExternalSlotEntry) []ExternalSlotEntry {
	if a == nil || a.cfg.Manager == nil || len(a.cfg.Manager.loadState().slotMeta) == 0 {
		return items
	}
	out := make([]ExternalSlotEntry, len(items))
	for i, e := range items {
		out[i] = a.applyLiveBadge(e)
	}
	return out
}

func (a *ExternalUIAdapter) applyLiveBadge(e ExternalSlotEntry) ExternalSlotEntry {
	if a != nil && a.cfg.Manager != nil {
		e.BadgeCount = a.cfg.Manager.SlotBadgeCount(e.PluginID, e.Slot.ID, e.BadgeCount)
	}
	return e
}

func (a *ExternalUIAdapter) findSlot(kind pluginapi.UISlotKind, key string) (ExternalSlotEntry, bool) {
	if snap := a.catalogSnapshot(); snap != nil {
		if e, ok := snap.byKey[kind][key]; ok {
			return a.applyLiveBadge(e), true
		}
	}
	return ExternalSlotEntry{}, false
}

func (a *ExternalUIAdapter) matchToolCard(toolName string) (ExternalSlotEntry, bool) {
	if toolName = strings.TrimSpace(toolName); toolName != "" {
		if snap := a.catalogSnapshot(); snap != nil {
			e, ok := snap.toolIndex[toolName]
			return e, ok
		}
	}
	return ExternalSlotEntry{}, false
}

func (a *ExternalUIAdapter) nativeSurfacesBySlot(slot uischema.SlotKind, pluginID string) (out []pluginsurface.Surface) {
	if a == nil || a.cfg.Surfaces == nil {
		return nil
	}
	if slot == uischema.SlotNativeSettings && pluginID != "" {
		return a.cfg.Surfaces.NativeSettingsFor(pluginID)
	}
	items := a.cfg.Surfaces.SurfacesForSlot(slot)
	if pluginID == "" {
		return items
	}
	for _, s := range items {
		if s.Owner == pluginID {
			out = append(out, s)
		}
	}
	return out
}

func setBoxHeight(el ui.Element, height float32) ui.Element {
	if height > 0 {
		return el.Height(height)
	}
	return el.Grow(1).MinHeight(0)
}

func resolveSlotIcon(name string) *ui.SVG {
	return cmp.Or(slotIconMap[strings.ToLower(strings.TrimSpace(name))], icons.Puzzle)
}

func buildExternalSidebarRowDecoration(doc uischema.Document, p theme.Palette) stateplugins.SidebarRowDecoration {
	col := p.Accent
	if len(doc.Nodes) > 0 {
		switch doc.Nodes[0].EffectiveTone() {
		case uischema.ToneSuccess:
			col = p.Ok
		case uischema.ToneWarning:
			col = p.Warning
		case uischema.ToneDanger:
			col = p.Danger
		}
	}
	var pill *stateplugins.SidebarRowPill
	if lbl := firstNonEmptyStr(doc.Badge, doc.Title); lbl != "" {
		pill = &stateplugins.SidebarRowPill{
			Text: lbl, Tooltip: doc.Tooltip, Icon: resolveSlotIcon(doc.Icon), TextColor: col,
			BgColor: col.Alpha(theme.Lerp(0.10, 0.16, p.DarkMix)), BorderColor: col.Alpha(theme.Lerp(0.36, 0.48, p.DarkMix)), Mono: true,
		}
	}
	return stateplugins.SidebarRowDecoration{
		Active: true, HasBackground: true, Background: col.Alpha(theme.Lerp(0.08, 0.14, p.DarkMix)),
		BorderColor: col.Alpha(theme.Lerp(0.30, 0.42, p.DarkMix)), BorderWidth: 1, Radius: p.RBtn, HideLeadingStatus: true, HideUpdatedAt: true, Pill: pill,
	}
}
