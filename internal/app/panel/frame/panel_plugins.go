// panel_plugins.go 接入 PanelTabContributor 动态插件面板目录、显式上下文渲染、Escape 派发、清理与热停用退场。
package frame

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) rememberPluginPanelMeta(spec stateplugins.PluginPanelSpec) {
	if a == nil || a.App == nil || spec.Kind == "" {
		return
	}
	if a.Panels.PluginMeta == nil {
		a.Panels.PluginMeta = map[string]state.PluginPanelMeta{}
	}
	cur := a.Panels.PluginMeta[spec.Kind]
	if strings.TrimSpace(spec.Title) != "" {
		cur.Title = strings.TrimSpace(spec.Title)
	}
	if spec.Icon != nil {
		cur.Icon = spec.Icon
	}
	a.Panels.PluginMeta[spec.Kind] = cur
}

func (a *view) cachedPluginPanelMeta(kind string) (state.PluginPanelMeta, bool) {
	if a == nil || a.App == nil || a.Panels.PluginMeta == nil {
		return state.PluginPanelMeta{}, false
	}
	meta, ok := a.Panels.PluginMeta[kind]
	return meta, ok
}

func (a *view) syncPanelPersistence() {
	if a != nil && a.App != nil && a.host.SyncCurrentSessionPanelPersistence != nil {
		a.host.SyncCurrentSessionPanelPersistence()
	}
}

func isBuiltinPanelKind(kind state.PanelTabKind) bool {
	switch kind {
	case "", state.PanelStart, state.PanelTerminal, state.PanelFiles, state.PanelPreview,
		state.PanelGit, state.PanelSkinStudio, state.PanelReview, state.PanelPlan,
		state.PanelTasks, state.PanelTrace:
		return true
	default:
		return false
	}
}

func (a *view) fallbackPluginPanelLabel(tab *state.PanelTab) string {
	if tab == nil {
		return ""
	}
	if title := strings.TrimSpace(tab.Title); title != "" {
		return title
	}
	if meta, ok := a.cachedPluginPanelMeta(string(tab.Kind)); ok && meta.Title != "" {
		return meta.Title
	}
	return string(tab.Kind)
}

func (a *view) fallbackPluginPanelIcon(tab *state.PanelTab) *ui.SVG {
	if tab != nil {
		if meta, ok := a.cachedPluginPanelMeta(string(tab.Kind)); ok && meta.Icon != nil {
			return meta.Icon
		}
	}
	return icons.Puzzle
}

func parseShortcutHintKeys(hint string) []string {
	trimmed := strings.TrimSpace(hint)
	if trimmed == "" {
		return nil
	}
	if strings.Contains(trimmed, " ") {
		return strings.Fields(trimmed)
	}
	parts := strings.Split(trimmed, "+")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// listedPanelCatalog 返回内建面板与已启用插件动态面板合并后的完整面板目录。
func (a *view) listedPanelCatalog(m locales.Messages) []panelCatalogEntry {
	entries := listedPanelCatalog(m)
	if a == nil || a.App == nil || (a.RT == nil || a.RT.Plugins == nil) {
		return entries
	}
	seen := make(map[state.PanelTabKind]struct{}, len(entries))
	for _, e := range entries {
		seen[e.kind] = struct{}{}
	}
	for _, spec := range a.RT.Plugins.PanelSpecs(m) {
		kind := state.PanelTabKind(strings.TrimSpace(spec.Kind))
		if kind == "" {
			continue
		}
		if _, dup := seen[kind]; dup {
			continue
		}
		seen[kind] = struct{}{}
		a.rememberPluginPanelMeta(spec)
		icon := spec.Icon
		if icon == nil {
			icon = icons.Puzzle
		}
		title := strings.TrimSpace(spec.Title)
		if title == "" {
			title = string(kind)
		}
		entries = append(entries, panelCatalogEntry{
			kind:         kind,
			title:        title,
			description:  strings.TrimSpace(spec.Description),
			icon:         icon,
			shortcutKeys: parseShortcutHintKeys(spec.ShortcutHint),
			shortcutHint: strings.TrimSpace(spec.ShortcutHint),
			tailKey:      spec.TailKey,
			multiple:     spec.Multiple,
			available:    spec.Available,
		})
	}
	return entries
}

func (a *view) findPluginPanel(kind string, m locales.Messages) (stateplugins.PanelTabContributor, stateplugins.PluginPanelSpec, bool) {
	if a == nil || a.App == nil || (a.RT == nil || a.RT.Plugins == nil) || strings.TrimSpace(kind) == "" {
		return nil, stateplugins.PluginPanelSpec{}, false
	}
	for _, pc := range a.RT.Plugins.PanelTabContributors() {
		for _, spec := range pc.PanelSpecs(m) {
			if spec.Kind == kind {
				a.rememberPluginPanelMeta(spec)
				return pc, spec, true
			}
		}
	}
	return nil, stateplugins.PluginPanelSpec{}, false
}

func (a *view) panelTabLabelFor(tab *state.PanelTab, m locales.Messages) string {
	if tab == nil {
		return ""
	}
	if isBuiltinPanelKind(tab.Kind) {
		return PanelTabLabelFor(tab, m)
	}
	if meta, ok := a.panelTabMeta(tab, m); ok && strings.TrimSpace(meta.Title) != "" {
		tab.Title = strings.TrimSpace(meta.Title)
		return tab.Title
	}
	if _, spec, ok := a.findPluginPanel(string(tab.Kind), m); ok && strings.TrimSpace(spec.Title) != "" {
		tab.Title = strings.TrimSpace(spec.Title)
		return tab.Title
	}
	return a.fallbackPluginPanelLabel(tab)
}

func (a *view) panelTabIcon(tab *state.PanelTab) *ui.SVG {
	if tab == nil {
		return icons.Puzzle
	}
	if isBuiltinPanelKind(tab.Kind) {
		return PanelTabIcon(tab)
	}
	if _, spec, ok := a.findPluginPanel(string(tab.Kind), locales.Messages{}); ok && spec.Icon != nil {
		tab.Icon = spec.Icon
		return spec.Icon
	}
	return a.fallbackPluginPanelIcon(tab)
}

func (a *view) panelTabTooltipFor(tab *state.PanelTab, m locales.Messages) string {
	if tab == nil {
		return ""
	}
	if isBuiltinPanelKind(tab.Kind) {
		return panelTabTooltip(tab, m)
	}
	if _, spec, ok := a.findPluginPanel(string(tab.Kind), m); ok {
		if desc := strings.TrimSpace(spec.Description); desc != "" {
			return desc
		}
		if title := strings.TrimSpace(spec.Title); title != "" {
			return title
		}
	}
	return a.fallbackPluginPanelLabel(tab)
}

func (a *view) launchPluginPanelKind(c *ui.Context, kind state.PanelTabKind) {
	loc := ""
	if c != nil {
		loc = c.Locale()
	}
	m := locales.In(loc)
	_, spec, ok := a.findPluginPanel(string(kind), m)
	if !ok {
		return
	}
	title := strings.TrimSpace(spec.Title)
	if title == "" {
		title = string(kind)
	}
	if !spec.Multiple {
		if existing := a.FindPanelTabByKind(kind); existing != nil {
			a.DropActiveStartTab()
			a.Panels.PanelOpen = true
			a.Panels.ActivePanelTabID = existing.Id
			existing.Title = title
			if spec.Icon != nil {
				existing.Icon = spec.Icon
			}
			if a.host.SyncCurrentSessionPanelPersistence != nil {
				a.host.SyncCurrentSessionPanelPersistence()
			}
			if c != nil {
				c.Invalidate()
			}
			return
		}
	}
	a.Panels.NextPanelTabID++
	tab := &state.PanelTab{
		Id:    a.Panels.NextPanelTabID,
		Kind:  kind,
		Title: title,
		Icon:  spec.Icon,
	}
	a.Panels.PanelOpen = true
	a.InsertPanelTab(tab)
	if a.host.SyncCurrentSessionPanelPersistence != nil {
		a.host.SyncCurrentSessionPanelPersistence()
	}
	if c != nil {
		c.Invalidate()
	}
}

func (a *view) resolvePanelSessionContext(tab *state.PanelTab) (sessionID string, popout bool) {
	for _, pw := range a.Panels.PanelWindows {
		if pw != nil && pw.Tab == tab {
			popout = true
			sessionID = pw.OwnerSessionID
			break
		}
	}
	if sessionID == "" && a.Overlays.RenderPane != nil && a.Overlays.RenderPane.SessionID != "" {
		sessionID = a.Overlays.RenderPane.SessionID
	}
	if sessionID == "" && a.RT != nil && a.RT.Plugins != nil {
		sessionID = a.RT.Plugins.ActiveStageSessionID()
	}
	if sessionID == "" {
		sessionID = a.ActiveSessionID()
	}
	return sessionID, popout
}

func (a *view) buildPluginPanelTabContent(c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	m := locales.In(c.Locale())
	sessionID, popout := a.resolvePanelSessionContext(tab)
	cwd := a.SessionCWD(sessionID)

	host := ui.Column(c.Key(fmt.Sprintf("panel-plugin-host-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().MinWidth(0)
	rect := host.Bounds()
	panelW := rect.W
	if panelW <= 0 {
		if popout {
			winW, _ := c.Size()
			panelW = winW
		} else if a.Panels.PanelLastBodyW > 0 {
			panelW = a.Panels.PanelLastBodyW
		} else if a.Panels.PanelRect.W > 0 {
			panelW = max(float32(0), a.Panels.PanelRect.W-1)
		} else {
			panelW = state.NormalizePanelWidth(a.Prefs.PanelWidth)
		}
	}
	panelH := rect.H
	if panelH <= 0 {
		_, winH := c.Size()
		if popout {
			panelH = max(float32(0), winH-40)
		} else if a.Panels.PanelRect.H > kit.MainToolbarHeight {
			panelH = a.Panels.PanelRect.H - kit.MainToolbarHeight
		} else if winH > kit.MainToolbarHeight+kit.CardInset*2 {
			panelH = winH - kit.MainToolbarHeight - kit.CardInset*2
		}
	}

	contrib, spec, ok := a.findPluginPanel(string(tab.Kind), m)
	host.Children(func() {
		if !ok || contrib == nil {
			ui.Box(c.Key(fmt.Sprintf("panel-plugin-disabled-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth()
			return
		}
		if title := strings.TrimSpace(spec.Title); title != "" {
			tab.Title = title
		}
		contrib.BuildPanelBody(c, p, m, stateplugins.PanelBodyReq{
			TabID:     tab.Id,
			Kind:      string(tab.Kind),
			SessionID: sessionID,
			CWD:       cwd,
			PanelW:    panelW,
			PanelH:    panelH,
			Popout:    popout,
			Shown:     popout || a.Panels.PanelOpen || a.Overlays.RenderPane != nil,
		})
	})
}

// pruneDisabledPluginTabs 在插件热停用后平滑退场对应动态标签页，避免残余空标签或错误回落终端。
func (a *view) pruneDisabledPluginTabs(c *ui.Context) {
	if a == nil || a.App == nil || len(a.Panels.PanelTabs) == 0 {
		return
	}
	var kept []*state.PanelTab
	removedActive := false
	removedAny := false
	for _, tab := range a.Panels.PanelTabs {
		if tab == nil || isBuiltinPanelKind(tab.Kind) {
			kept = append(kept, tab)
			continue
		}
		if a.RT != nil && a.RT.Plugins != nil && a.RT.Plugins.PanelTabContributorFor(string(tab.Kind), locales.Messages{}) != nil {
			kept = append(kept, tab)
			continue
		}
		removedAny = true
		if tab.Id == a.Panels.ActivePanelTabID {
			removedActive = true
		}
		if c != nil {
			tab.Handle.CancelFocus(c)
		}
	}
	if !removedAny {
		return
	}
	wasFocused := c != nil && a.panelFocusWithin(c)
	a.Panels.PanelTabs = kept
	if len(a.Panels.PanelTabs) == 0 {
		a.Panels.ActivePanelTabID = 0
		a.Panels.PanelOpen = false
		a.Panels.PanelHeader.Maximized = false
		if a.host.SyncCurrentSessionPanelPersistence != nil {
			a.host.SyncCurrentSessionPanelPersistence()
		}
		if c != nil {
			if wasFocused && !a.Settings.SettingsOpen && !a.Overlays.ModelMenuOpen && !a.HasSessionDialog() && !a.HasProjectDialog() {
				a.focusActivePaneComposer(c)
			}
			c.Invalidate()
		}
		return
	}
	if removedActive {
		a.Panels.ActivePanelTabID = a.Panels.PanelTabs[0].Id
	}
	if a.host.SyncCurrentSessionPanelPersistence != nil {
		a.host.SyncCurrentSessionPanelPersistence()
	}
	if c != nil {
		c.Invalidate()
	}
}
