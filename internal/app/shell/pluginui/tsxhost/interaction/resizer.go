// resizer.go 实现跨轴分栏拖拽热区 <PlumeResizer>（基于窗口绝对坐标，支持贴边叠加、双击复位与松手提交）。
package interaction

import (
	"math"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const (
	defaultResizerHitSize float32 = 6
	minResizerHitSize     float32 = 4
	maxResizerHitSize     float32 = 16
	defaultResizerMin     float64 = 120
	defaultResizerMax     float64 = 1200
)

type plumeResizerProps struct {
	Key         string  `json:"key,omitempty"`
	Axis        string  `json:"axis,omitempty"`
	Edge        string  `json:"edge,omitempty"`
	Value       float64 `json:"value"`
	Min         float64 `json:"min,omitempty"`
	Max         float64 `json:"max,omitempty"`
	DefaultSize float64 `json:"defaultSize,omitempty"`
	Invert      bool    `json:"invert,omitempty"`
	HitSize     float64 `json:"hitSize,omitempty"`
	Label       string  `json:"label,omitempty"`
	Disabled    bool    `json:"disabled,omitempty"`
}

func parseResizerEdge(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "left", "right", "top", "bottom":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

func parseResizerVertical(rawAxis, edge string) bool {
	switch strings.ToLower(strings.TrimSpace(rawAxis)) {
	case "vertical", "y", "row", "ns":
		return true
	case "horizontal", "x", "col", "column", "ew":
		return false
	default:
		return edge == "top" || edge == "bottom"
	}
}

func mountPlumeResizer(p tsx.Props, h Hooks) {
	if h.isClosed() {
		return
	}
	pal := theme.Reader()
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-resizer")
	}
	edge := parseResizerEdge(p.String("edge"))
	isVertical := parseResizerVertical(p.String("axis"), edge)

	hit := float32(p.Float("hitSize", float64(defaultResizerHitSize)))
	if hit < minResizerHitSize {
		hit = minResizerHitSize
	} else if hit > maxResizerHitSize {
		hit = maxResizerHitSize
	}

	valFn := p.FloatFunc("value", 0)
	minFn := p.FloatFunc("min", defaultResizerMin)
	maxFn := p.FloatFunc("max", 0)
	defFn := p.FloatFunc("defaultSize", 0)
	invert := p.Bool("invert", false)
	disabledFn := p.BoolFunc("disabled", false)
	onChange := p.Callback("onChange")
	onCommit := p.Callback("onCommit")
	onDragState := p.Callback("onDragState")

	resolveBounds := func() (float64, float64) {
		lo := ui.Untrack(minFn)
		if lo < 0 {
			lo = 0
		}
		hi := ui.Untrack(maxFn)
		if hi <= 0 {
			hi = max(lo, defaultResizerMax)
		}
		if hi < lo {
			hi = lo
		}
		return lo, hi
	}

	cursor := s.CursorResizeColumn
	if isVertical {
		cursor = s.CursorResizeRow
	}

	var attrs []s.Attr
	switch edge {
	case "left":
		attrs = []s.Attr{s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Width(hit), s.ZIndex(25)}
	case "right":
		attrs = []s.Attr{s.Position(s.Absolute), s.Right(0), s.Top(0), s.Bottom(0), s.Width(hit), s.ZIndex(25)}
	case "top":
		attrs = []s.Attr{s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(hit), s.ZIndex(25)}
	case "bottom":
		attrs = []s.Attr{s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.Height(hit), s.ZIndex(25)}
	default:
		if isVertical {
			attrs = []s.Attr{s.Width(s.Fill), s.Height(hit), s.NoShrink(true)}
		} else {
			attrs = []s.Attr{s.Width(hit), s.Height(s.Fill), s.NoShrink(true)}
		}
	}
	attrs = append(attrs, s.Dynamic(func() s.Attr {
		if disabledFn() {
			return s.Cursor(s.CursorDefault)
		}
		return s.Cursor(cursor)
	}))

	handle := ui.Box().Key(key).Role(ui.RoleSplitter).Style(attrs...)
	if p.Has("label") {
		handle.Label(p.StringFunc("label"))
	} else {
		handle.Label("")
	}
	p.ApplyStyle(handle)
	theme.RepaintOn(handle, pal)

	var (
		hovered       bool
		dragging      bool
		dirty         bool
		dragStartAxis float64
		dragStartSize float64
		lastSize      float64
	)

	axisCoord := func(ev ui.PointerEvent) float64 {
		if isVertical {
			return float64(ev.Window.Y)
		}
		return float64(ev.Window.X)
	}
	notifyDrag := func(active bool) {
		if onDragState != nil {
			onDragState(active)
		}
	}
	emitChange := func(next float64) {
		lastSize = next
		if onChange != nil {
			onChange(next)
		}
	}

	handle.DrawOver(func(painter *ui.Painter, rect ui.Rect) {
		if ui.Untrack(disabledFn) {
			return
		}
		cur := pal.Peek()
		if dragging || hovered {
			col := cur.InkFaint.Alpha(0.45)
			if dragging {
				col = cur.Accent
			}
			painter.Fill(resizerBarRect(rect, edge, isVertical, 2), col, 0)
			return
		}
		// 贴边叠加模式在静息态不额外绘线，让宿主面板既有 1px 描边无缝衔接顶栏横线。
		if edge == "" {
			painter.Fill(resizerBarRect(rect, edge, isVertical, 1), cur.LineSoft, 0)
		}
	})

	handle.OnHover(func(in bool) {
		hovered = in
		handle.Repaint()
	})

	handle.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 || ui.Untrack(disabledFn) {
				return
			}
			h.markTrustedInput()
			if ev.Clicks >= 2 {
				if def := ui.Untrack(defFn); def > 0 {
					lo, hi := resolveBounds()
					target := math.Round(min(max(def, lo), hi))
					if dragging {
						dragging = false
						dirty = false
						notifyDrag(false)
					}
					if math.Round(ui.Untrack(valFn)) != target {
						emitChange(target)
						if onCommit != nil {
							onCommit(target)
						}
					}
					handle.Repaint()
					return
				}
			}
			// 因为分隔条自身会随面板尺寸变化而位移，所以必须以窗口绝对坐标 ev.Window 计算增量，避免抖动。
			dragging = true
			dirty = false
			dragStartAxis = axisCoord(ev)
			dragStartSize = ui.Untrack(valFn)
			lastSize = dragStartSize
			notifyDrag(true)
			handle.Repaint()

		case ui.PointerMove:
			if !dragging {
				return
			}
			delta := axisCoord(ev) - dragStartAxis
			if invert {
				delta = -delta
			}
			lo, hi := resolveBounds()
			next := math.Round(min(max(dragStartSize+delta, lo), hi))
			if next != lastSize {
				dirty = true
				emitChange(next)
			}

		case ui.PointerRelease:
			if !dragging {
				return
			}
			wasDirty := dirty
			finalSize := lastSize
			dragging = false
			dirty = false
			notifyDrag(false)
			handle.Repaint()
			if wasDirty && onCommit != nil {
				h.markTrustedInput()
				onCommit(finalSize)
			}

		case ui.PointerCancel:
			if !dragging {
				return
			}
			wasDirty := dirty
			startSize := dragStartSize
			dragging = false
			dirty = false
			notifyDrag(false)
			handle.Repaint()
			if wasDirty {
				emitChange(startSize)
			}
		}
	})

	ui.OnCleanup(func() {
		hovered = false
		if !dragging {
			return
		}
		wasDirty := dirty
		finalSize := lastSize
		dragging = false
		dirty = false
		notifyDrag(false)
		if wasDirty && onCommit != nil {
			onCommit(finalSize)
		}
	})
}

func resizerBarRect(rect ui.Rect, edge string, isVertical bool, thickness float32) ui.Rect {
	switch edge {
	case "left":
		return ui.Rect{X: rect.X, Y: rect.Y, W: thickness, H: rect.H}
	case "right":
		return ui.Rect{X: rect.X + rect.W - thickness, Y: rect.Y, W: thickness, H: rect.H}
	case "top":
		return ui.Rect{X: rect.X, Y: rect.Y, W: rect.W, H: thickness}
	case "bottom":
		return ui.Rect{X: rect.X, Y: rect.Y + rect.H - thickness, W: rect.W, H: thickness}
	default:
		if isVertical {
			return ui.Rect{X: rect.X, Y: rect.Y + (rect.H-thickness)/2, W: rect.W, H: thickness}
		}
		return ui.Rect{X: rect.X + (rect.W-thickness)/2, Y: rect.Y, W: thickness, H: rect.H}
	}
}
