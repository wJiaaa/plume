// sidebar_shortcuts_catalog.go 汇总侧栏可自定义功能目录、有序进退场槽位同步算法及圆角虚线/落点线/蓄力条矢量绘制。
package rail

import (
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	sidebarext "plume/internal/app/sidebar/extensions"
	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const dashedRectBezierControl = float32(0.55228475)

// sidebarShortcutItem 描述一个可被用户固定到「新对话」下方的顶层功能入口。
type sidebarShortcutItem struct {
	ID          string
	Title       string
	Description string
	Tooltip     string
	Icon        *ui.SVG
	BadgeCount  int
	BadgeDanger bool
	IsBuiltin   bool
}

// buildShortcutCatalog 汇总当前全部可固定到侧栏的功能入口：内置「插件市场」+ 已启用插件注册的动态 RailPages。
func (a *view) buildShortcutCatalog(m locales.Messages) []sidebarShortcutItem {
	extLabels := (sidebarext.Labels{}).Resolve()
	extBadge := a.AgentRuntime.PendingHooks.PendingCount()
	items := []sidebarShortcutItem{
		{
			ID:          state.SidebarShortcutExtensions,
			Title:       extLabels.RailExtensions,
			Description: "技能、连接器与插件市场",
			Tooltip:     extLabels.RailExtensions,
			Icon:        icons.Puzzle,
			BadgeCount:  extBadge,
			BadgeDanger: true,
			IsBuiltin:   true,
		},
	}
	if a.RT == nil || a.RT.Plugins == nil {
		return items
	}
	seen := map[string]struct{}{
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
			ID:          id,
			Title:       title,
			Description: shortcutDescriptionFor(id, title, tip),
			Tooltip:     tip,
			Icon:        ic,
			BadgeCount:  spec.BadgeCount,
			BadgeDanger: true,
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

func (a *view) resolvedPinnedShortcuts(catalog []sidebarShortcutItem) []sidebarShortcutItem {
	byID := make(map[string]sidebarShortcutItem, len(catalog))
	for _, item := range catalog {
		byID[item.ID] = item
	}
	ids := a.Prefs.ResolvedSidebarShortcuts()
	out := make([]sidebarShortcutItem, 0, len(ids))
	for _, id := range ids {
		if item, ok := byID[id]; ok {
			out = append(out, item)
		}
	}
	return out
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
	x := r.X + 0.5
	y := r.Y + 0.5
	w := max(float32(1), r.W-1)
	h := max(float32(1), r.H-1)
	rad := min(radius, min(w, h)/2)
	k := rad * dashedRectBezierControl
	x1 := x + w
	y1 := y + h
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
func drawShortcutDropLine(c *ui.Context, key string, col ui.Color) {
	ui.Box(c.Key(key)).FillWidth().Height(6).Shrink(0).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
		if r.W <= 8 {
			return
		}
		cy := r.Y + r.H/2
		painter.Fill(ui.Rect{X: r.X + 4, Y: cy - 1, W: r.W - 8, H: 2}, col, 1)
		painter.Fill(ui.Rect{X: r.X + 2, Y: cy - 2.5, W: 5, H: 5}, col, 2.5)
		painter.Fill(ui.Rect{X: r.X + r.W - 7, Y: cy - 2.5, W: 5, H: 5}, col, 2.5)
	})
}

// drawLongPressChargeOverlay 在长按蓄力超过 100ms 时于按钮底部绘制柔和渐进强调色进度线。
func drawLongPressChargeOverlay(painter *ui.Painter, r ui.Rect, progress float32, col ui.Color) {
	if progress <= 0.01 || r.W <= 12 {
		return
	}
	inset := float32(6)
	barW := (r.W - inset*2) * min(float32(1), progress)
	alpha := min(float32(0.85), 0.35+0.5*progress)
	painter.Fill(ui.Rect{X: r.X + inset, Y: r.Y + r.H - 2.5, W: max(float32(4), barW), H: 2}, col.Alpha(alpha), 1)
}

func formatShortcutBadgeCount(n int) string {
	if n <= 0 {
		return ""
	}
	if n > 99 {
		return "99+"
	}
	return strconv.Itoa(n)
}

func buildShortcutBadgePill(c *ui.Context, key string, count int, danger bool, p theme.Palette) {
	label := formatShortcutBadgeCount(count)
	if label == "" {
		return
	}
	bg := p.Accent
	if danger {
		bg = p.Danger
	}
	ui.Box(c.Key(key)).MinWidth(16).Height(16).Padding(0, 4).Radius(8).
		Background(bg).Center().Shrink(0).IgnoreInput(true).Children(func() {
		ui.Text(c, label).Font("monospace").FontSize(9.5).FontWeight(600).LineHeight(1).
			FontFeatures("tnum").TextColor(p.OnAccent).SingleLine()
	})
}
