// sidebar_shortcuts_catalog.go 汇总侧栏可自定义功能目录、有序进退场槽位同步算法及圆角虚线/落点线/蓄力条矢量绘制。
package rail

import (
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarext "plume/internal/app/sidebar/extensions"
	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const dashedRectBezierControl = float32(0.55228475)

// sidebarShortcutItem 描述一个可被挂载到双自定义导航入口（顶部胶囊栏 / 快捷列表）的顶层功能入口。
type sidebarShortcutItem struct {
	ID             string
	Title          string
	Description    string
	Tooltip        string
	Icon           *ui.SVG
	BadgeCount     int
	BadgeDanger    bool
	IsBuiltin      bool
	Locked         bool
	NavPlacement   state.RailNavPlacement
	DefaultNavSlot state.RailNavSlot
}

// buildShortcutCatalog 汇总当前全部导航入口：常驻「主页」+ 内置「插件市场」+ 已启用插件注册的动态 RailPages。
func (a *view) buildShortcutCatalog(m locales.Messages) []sidebarShortcutItem {
	extLabels := (sidebarext.Labels{}).Resolve()
	extBadge := a.AgentRuntime.PendingHooks.PendingCount()
	items := []sidebarShortcutItem{
		{
			ID:             state.SidebarTopNavHome,
			Title:          "主页",
			Description:    "返回对话主舞台",
			Tooltip:        "主页 · 返回对话",
			Icon:           icons.House,
			IsBuiltin:      true,
			Locked:         true,
			NavPlacement:   state.RailNavPlacementTopBar,
			DefaultNavSlot: state.RailNavSlotTopBar,
		},
		{
			ID:           state.SidebarShortcutExtensions,
			Title:        extLabels.RailExtensions,
			Description:  "技能、连接器与插件市场",
			Tooltip:      extLabels.RailExtensions,
			Icon:         icons.Puzzle,
			BadgeCount:   extBadge,
			BadgeDanger:  true,
			IsBuiltin:    true,
			NavPlacement: state.RailNavPlacementAny,
		},
	}
	if a.RT == nil || a.RT.Plugins == nil {
		return items
	}
	seen := map[string]struct{}{
		state.SidebarTopNavHome:         {},
		state.SidebarShortcutExtensions: {},
	}
	for _, spec := range a.RT.Plugins.RailPages(m) {
		id := strings.TrimSpace(spec.ID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		title := strings.TrimSpace(spec.Title)
		if title == "" {
			title = id
		}
		tip := strings.TrimSpace(spec.Tooltip)
		if tip == "" {
			tip = title
		}
		ic := spec.Icon
		if ic == nil {
			ic = icons.Layers
		}
		items = append(items, sidebarShortcutItem{
			ID:             id,
			Title:          title,
			Description:    shortcutDescriptionFor(id, title, tip),
			Tooltip:        tip,
			Icon:           ic,
			BadgeCount:     spec.BadgeCount,
			BadgeDanger:    true,
			NavPlacement:   state.NormalizedRailNavPlacement(spec.NavPlacement),
			DefaultNavSlot: spec.DefaultNavSlot,
		})
	}
	return items
}

func shortcutDescriptionFor(id, title, tip string) string {
	switch id {
	case state.SidebarShortcutScheduled:
		return "定时自动化任务与执行记录"
	case state.SidebarShortcutGallery:
		return "AI 生图作品相册与改图"
	case "pull-requests", "pullrequests":
		return "代码托管 PR 列表与审查"
	case "ssh":
		return "远程服务器监控与终端会话"
	default:
		if tip != "" && tip != title {
			return tip
		}
		return "插件独立工作台页面"
	}
}

// resolveDualNavPinned 解析双自定义导航入口（入口一顶部胶囊栏 + 入口二快捷列表）的最终可见条目，
// 严格落实插件声明的唯一入口位置约束（NavPlacement）、默认落点（DefaultNavSlot）与双入口全局互斥去重。
func (a *view) resolveDualNavPinned(catalog []sidebarShortcutItem) (topNav, shortcuts []sidebarShortcutItem) {
	byID := make(map[string]sidebarShortcutItem, len(catalog))
	for _, item := range catalog {
		byID[item.ID] = item
	}

	topIDs := a.Prefs.ResolvedSidebarTopNav()
	listIDs := a.Prefs.ResolvedSidebarShortcuts()
	listExplicit := make(map[string]struct{}, len(listIDs))
	for _, id := range listIDs {
		listExplicit[id] = struct{}{}
	}

	topSeen := make(map[string]struct{}, len(topIDs)+2)
	if home, ok := byID[state.SidebarTopNavHome]; ok {
		topNav = append(topNav, home)
		topSeen[home.ID] = struct{}{}
	}
	for _, id := range topIDs {
		if _, dup := topSeen[id]; dup {
			continue
		}
		item, ok := byID[id]
		if !ok || !item.NavPlacement.AllowsSlot(state.RailNavSlotTopBar) {
			continue
		}
		topSeen[id] = struct{}{}
		topNav = append(topNav, item)
	}
	if a.Prefs.SidebarTopNav == nil {
		for _, item := range catalog {
			if _, dup := topSeen[item.ID]; dup {
				continue
			}
			if _, inList := listExplicit[item.ID]; inList && item.NavPlacement != state.RailNavPlacementTopBar {
				continue
			}
			if state.EffectiveRailNavDefaultSlot(item.NavPlacement, item.DefaultNavSlot) == state.RailNavSlotTopBar {
				topSeen[item.ID] = struct{}{}
				topNav = append(topNav, item)
			}
		}
	}

	listSeen := make(map[string]struct{}, len(listIDs)+2)
	for _, id := range listIDs {
		if _, inTop := topSeen[id]; inTop {
			continue
		}
		if _, dup := listSeen[id]; dup {
			continue
		}
		item, ok := byID[id]
		if !ok || !item.NavPlacement.AllowsSlot(state.RailNavSlotShortcutList) {
			continue
		}
		listSeen[id] = struct{}{}
		shortcuts = append(shortcuts, item)
	}
	if a.Prefs.SidebarShortcuts == nil {
		for _, item := range catalog {
			if _, inTop := topSeen[item.ID]; inTop {
				continue
			}
			if _, dup := listSeen[item.ID]; dup {
				continue
			}
			if state.EffectiveRailNavDefaultSlot(item.NavPlacement, item.DefaultNavSlot) == state.RailNavSlotShortcutList {
				listSeen[item.ID] = struct{}{}
				shortcuts = append(shortcuts, item)
			}
		}
	}
	return topNav, shortcuts
}

func (a *view) resolvedPinnedShortcuts(catalog []sidebarShortcutItem) []sidebarShortcutItem {
	_, shortcuts := a.resolveDualNavPinned(catalog)
	return shortcuts
}

func (a *view) isHomeActive() bool {
	return a.Overlays.ActivePluginRailPage == "" && !a.AgentRuntime.SidebarNav.IsExtensions()
}

func (a *view) isShortcutActive(id string) bool {
	if a.Settings.SettingsOpen {
		return false
	}
	if id == state.SidebarShortcutExtensions {
		return a.Overlays.ActivePluginRailPage == "" && a.AgentRuntime.SidebarNav.IsExtensions()
	}
	return a.Overlays.ActivePluginRailPage == id
}

func (a *view) isTopNavItemActive(id string) bool {
	if id == state.SidebarTopNavHome {
		return a.isHomeActive()
	}
	return a.isShortcutActive(id)
}

func (a *view) activeTopNavID() string {
	switch {
	case a.isHomeActive():
		return state.SidebarTopNavHome
	case a.Overlays.ActivePluginRailPage != "":
		return a.Overlays.ActivePluginRailPage
	case a.AgentRuntime.SidebarNav.IsExtensions():
		return state.SidebarShortcutExtensions
	default:
		return ""
	}
}

// drawTopNavVerticalDropLine 绘制顶部横向胶囊导航拖拽重排时的竖向落点指示线。
func drawTopNavVerticalDropLine(key string, col s.Color) {
	ui.Box().Key(key).Style(s.Width(6), s.Height(30), s.NoShrink(true)).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
		if r.H <= 8 {
			return
		}
		cx := r.X + r.W/2
		painter.Fill(ui.Rect{X: cx - 1, Y: r.Y + 4, W: 2, H: r.H - 8}, col, 1)
		painter.Fill(ui.Rect{X: cx - 2.5, Y: r.Y + 2, W: 5, H: 5}, col, 2.5)
		painter.Fill(ui.Rect{X: cx - 2.5, Y: r.Y + r.H - 7, W: 5, H: 5}, col, 2.5)
	})
}

// syncShortcutOrderTrack 计算兼顾「新增从 0 展开」「移出原地收拢」「拖拽即时重排」的稳定渲染序列。
// 所有 catalog 项均常驻其 Collapse 槽位（收起时 0px 零渲染开销），确保新增项能从 grow=0 平滑展开，
// 刚移出项在退场动画结束前留在原位原地收拢，而不会先跳到末尾再消失。
func syncShortcutOrderTrack(prev []string, pinnedIDs []string, catalog []sidebarShortcutItem, leaving map[string]bool) []string {
	catSet := make(map[string]struct{}, len(catalog))
	for _, it := range catalog {
		catSet[it.ID] = struct{}{}
	}
	pinnedSet := make(map[string]struct{}, len(pinnedIDs))
	for _, id := range pinnedIDs {
		pinnedSet[id] = struct{}{}
	}
	if len(prev) == 0 {
		out := make([]string, 0, len(catalog))
		out = append(out, pinnedIDs...)
		for _, it := range catalog {
			if _, ok := pinnedSet[it.ID]; !ok {
				out = append(out, it.ID)
			}
		}
		return out
	}

	// 将活跃 pinned 项按最新 pinnedIDs 顺序填入，同时保留仍在退场动画中的原位离开项，
	// 已经完全收起（不在 pinned 且不在 leaving）的隐身项归入末尾待命。
	out := make([]string, 0, len(catalog))
	seen := make(map[string]struct{}, len(catalog))
	pinIdx := 0
	for _, id := range prev {
		if _, exists := catSet[id]; !exists {
			continue
		}
		if _, isPinned := pinnedSet[id]; isPinned {
			if pinIdx < len(pinnedIDs) {
				nextID := pinnedIDs[pinIdx]
				pinIdx++
				if _, dup := seen[nextID]; !dup {
					seen[nextID] = struct{}{}
					out = append(out, nextID)
				}
			}
			continue
		}
		if leaving[id] {
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				out = append(out, id)
			}
		}
	}
	for pinIdx < len(pinnedIDs) {
		id := pinnedIDs[pinIdx]
		pinIdx++
		if _, dup := seen[id]; !dup {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	for _, it := range catalog {
		if _, dup := seen[it.ID]; !dup {
			seen[it.ID] = struct{}{}
			out = append(out, it.ID)
		}
	}
	if slices.Equal(prev, out) {
		return prev
	}
	return out
}

// dashedRoundedRectPath 构造内缩 0.5px 的平滑圆角虚线矩形路径，圆角与侧栏胶囊按钮保持一致。
func dashedRoundedRectPath(r ui.Rect, radius float32) *ui.Path {
	x, y := r.X+0.5, r.Y+0.5
	w, h := max(float32(1), r.W-1), max(float32(1), r.H-1)
	rad := min(radius, min(w, h)/2)
	k, x1, y1 := rad*dashedRectBezierControl, x+w, y+h
	p := &ui.Path{}
	p.MoveTo(x+rad, y)
	p.LineTo(x1-rad, y)
	p.CubeTo(x1-rad+k, y, x1, y+rad-k, x1, y+rad)
	p.LineTo(x1, y1-rad)
	p.CubeTo(x1, y1-rad+k, x1-rad+k, y1, x1-rad, y1)
	p.LineTo(x+rad, y1)
	p.CubeTo(x+rad-k, y1, x, y1-rad+k, x, y1-rad)
	p.LineTo(x, y+rad)
	p.CubeTo(x, y+rad-k, x+rad-k, y, x+rad, y)
	p.Close()
	return p.Cap(ui.RoundCap).Dash(0, 4, 3.5)
}

// drawShortcutDropLine 绘制带两端细圆锚点的拖拽插入线，提升排序落点的清晰度与精致感。
func drawShortcutDropLine(key string, col s.Color) {
	ui.Box().Key(key).Style(s.Width(s.Fill), s.Height(6), s.NoShrink(true)).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
		if r.W <= 8 {
			return
		}
		cy := r.Y + r.H/2
		painter.Fill(ui.Rect{X: r.X + 4, Y: cy - 1, W: r.W - 8, H: 2}, col, 1)
		painter.Fill(ui.Rect{X: r.X + 2, Y: cy - 2.5, W: 5, H: 5}, col, 2.5)
		painter.Fill(ui.Rect{X: r.X + r.W - 7, Y: cy - 2.5, W: 5, H: 5}, col, 2.5)
	})
}

// drawLongPressChargeOverlay 在长按蓄力超过 100ms 时于按钮底部绘制贴合圆角内缩的柔和渐进强调色进度线。
func drawLongPressChargeOverlay(painter *ui.Painter, r ui.Rect, progress float32, col s.Color) {
	if progress <= 0.01 || r.W <= 20 {
		return
	}
	inset := min(float32(10), r.W/4)
	barW := (r.W - inset*2) * min(float32(1), progress)
	alpha := min(float32(0.85), 0.35+0.5*progress)
	painter.Fill(ui.Rect{X: r.X + inset, Y: r.Y + r.H - 2.5, W: max(float32(4), barW), H: 2}, col.Alpha(alpha), 1)
}

func formatShortcutBadgeCount(n int) string {
	switch {
	case n <= 0:
		return ""
	case n > 99:
		return "99+"
	default:
		return strconv.Itoa(n)
	}
}

func buildShortcutBadgePill(key string, count int, danger bool, p theme.Palette) {
	label := formatShortcutBadgeCount(count)
	if label == "" {
		return
	}
	bg := p.Accent
	if danger {
		bg = p.Danger
	}
	ui.Box().Key(key).Style(
		s.MinWidth(16), s.Height(16), s.Padding(0, 4), s.Radius(8),
		s.Background(bg), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true),
	).IgnoreInput(true).Children(func() {
		ui.Text(label).Style(
			s.Font("monospace"), s.FontSize(9.5), s.FontWeight(theme.WeightSemibold),
			s.LineHeight(1), s.FontFeatures("tnum"), s.TextColor(p.OnAccent), s.SingleLine(true),
		)
	})
}
