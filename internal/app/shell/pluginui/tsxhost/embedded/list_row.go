// list_row.go 1:1 封装与主对话会话列表同款的侧栏行组件 <PlumeListRow>，
// 直接委托宿主 sidebarrail.ListRow 渲染底色、状态点、前导头像槽、相对时间、悬停卡片、置顶/归档、右键菜单与组内拖拽排序。
package embedded

import (
	"encoding/json"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/pluginsurface"
)

type plumeListRowProps struct {
	Key       string         `json:"key,omitempty"`
	Title     string         `json:"title"`
	Tooltip   string         `json:"tooltip,omitempty"`
	Status    string         `json:"status,omitempty"`
	UpdatedAt float64        `json:"updatedAt,omitempty"`
	Selected  bool           `json:"selected,omitempty"`
	Pinned    bool           `json:"pinned,omitempty"`
	Archived  bool           `json:"archived,omitempty"`
	Card      string         `json:"card,omitempty"`
	DragGroup string         `json:"dragGroup,omitempty"`
	DragID    string         `json:"dragId,omitempty"`
	DragIDs   string         `json:"dragIds,omitempty"`
	OnClick   func()         `json:"onClick,omitempty"`
	OnMenu    func(any)      `json:"onMenu,omitempty"`
	OnPin     func(bool)     `json:"onPin,omitempty"`
	OnArchive func(bool)     `json:"onArchive,omitempty"`
	OnReorder func([]string) `json:"onReorder,omitempty"`
}

type listRowCardPayload struct {
	Title     string `json:"title,omitempty"`
	UpdatedAt int64  `json:"updatedAt,omitempty"`
	Folder    string `json:"folder,omitempty"`
	Summary   string `json:"summary,omitempty"`
}

type listRowMenuPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

func parseRowStatus(raw string) pluginsurface.RowStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "unread":
		return pluginsurface.RowUnread
	case "running":
		return pluginsurface.RowRunning
	case "waiting", "awaiting":
		return pluginsurface.RowWaiting
	case "failed":
		return pluginsurface.RowFailed
	default:
		return pluginsurface.RowIdle
	}
}

func parseListRowCard(raw string) pluginsurface.ListRowCard {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return pluginsurface.ListRowCard{}
	}
	var p listRowCardPayload
	if json.Unmarshal([]byte(trimmed), &p) != nil {
		return pluginsurface.ListRowCard{}
	}
	return pluginsurface.ListRowCard{
		Title:     p.Title,
		UpdatedAt: p.UpdatedAt,
		Folder:    p.Folder,
		Summary:   p.Summary,
	}
}

func parseListRowDragIDs(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var src []string
	if strings.HasPrefix(trimmed, "[") {
		if json.Unmarshal([]byte(trimmed), &src) != nil {
			src = nil
		}
	}
	if src == nil {
		src = strings.Split(trimmed, ",")
	}
	out := make([]string, 0, len(src))
	seen := make(map[string]struct{}, len(src))
	for _, item := range src {
		clean := strings.TrimSpace(item)
		if clean == "" {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

func mountPlumeListRow(p tsx.Props, h Hooks) {
	if h.isClosed() || h.BuildListRow == nil {
		return
	}
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-list-row")
	}
	spec := pluginsurface.ListRowSpec{
		Key:   key,
		Title: p.StringFunc("title"),
		Leading: func() {
			p.MountChildren()
		},
	}
	if p.Has("tooltip") {
		spec.Tooltip = p.StringFunc("tooltip")
	}
	if p.Has("status") {
		stFn := p.StringFunc("status")
		spec.Status = func() pluginsurface.RowStatus { return parseRowStatus(stFn()) }
	}
	if p.Has("updatedAt") {
		atFn := p.FloatFunc("updatedAt", 0)
		spec.UpdatedAt = func() int64 { return int64(atFn()) }
	}
	if p.Has("selected") {
		spec.Selected = p.BoolFunc("selected", false)
	}
	if p.Has("card") {
		cardFn := p.StringFunc("card")
		spec.Card = func() pluginsurface.ListRowCard { return parseListRowCard(cardFn()) }
	}
	if onClick := p.Callback("onClick"); onClick != nil {
		spec.OnClick = func() {
			h.markTrustedInput()
			onClick()
		}
	}
	if onMenu := p.Callback("onMenu"); onMenu != nil {
		spec.OnMenu = func(at ui.Point) {
			h.markTrustedInput()
			onMenu(listRowMenuPoint{X: float64(at.X), Y: float64(at.Y)})
		}
	}
	if onPin := p.Callback("onPin"); onPin != nil && p.Has("pinned") {
		spec.Pinned = p.BoolFunc("pinned", false)
		spec.OnPin = func(pinned bool) {
			h.markTrustedInput()
			onPin(pinned)
		}
	}
	if onArchive := p.Callback("onArchive"); onArchive != nil && p.Has("archived") {
		spec.Archived = p.BoolFunc("archived", false)
		spec.OnArchive = func(archived bool) {
			h.markTrustedInput()
			onArchive(archived)
		}
	}
	if dragGroup := strings.TrimSpace(p.String("dragGroup")); dragGroup != "" {
		dragID := strings.TrimSpace(p.String("dragId"))
		dragIDsFn := p.StringFunc("dragIds")
		onReorder := p.Callback("onReorder")
		spec.Drag = &pluginsurface.ListRowDrag{
			Group: dragGroup,
			ID:    dragID,
			IDs:   func() []string { return parseListRowDragIDs(dragIDsFn()) },
			OnReorder: func(ids []string) {
				h.markTrustedInput()
				if onReorder != nil {
					onReorder(ids)
				}
			},
		}
	}
	h.BuildListRow(spec)
}
