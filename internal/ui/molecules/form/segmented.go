// segmented.go 提供液态双沿差速分段选择器（Segmented），用于 2~5 个互斥选项的即时切换。
package form

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// SegmentedOption 描述分段选择器中的单个选项（支持纯文字、图标+文字或纯图标紧凑模式）。
type SegmentedOption struct {
	Key      string        // 可选稳定后缀键（与 ItemKeyPrefix 拼装；为空时默认使用索引）
	Label    func() string // 选项文案读取器（nil 视为空串）
	Tooltip  func() string // 可选悬停提示读取器（nil 且 IconOnly 时回退 Label）
	Icon     *ui.SVG
	IconSize float32
	IconOnly bool
}

// SegmentedSpec 描述统一液态滑块分段选择器的完整配置。
// 同时支持外部信号（Selected）或只读外部状态源（ReadIndex，内部通过 ui.Watch 跳过首帧同步，零 OwnedWrites）。
type SegmentedSpec struct {
	Key              string
	Label            func() string // 可选无障碍组名
	ItemKeyPrefix    string        // 可选子项 Key 前缀（空时默认 "<Key>-opt-"）
	Selected         *ui.Signal[int]
	ReadIndex        func() int // 可选外部索引读取器；提供时与内部选中信号单向同步
	Options          []SegmentedOption
	Compact          bool
	FillWidth        bool // 为 true 时横跨父容器且所有选项等宽均分
	Grow             bool // 为 true 时在 Row 中以 Grow(1) 弹性占满剩余宽度并等宽均分
	AccentActiveIcon bool // 为 true 时激活项图标使用主题强调色 cur.Accent
	OnChange         func(int)
	OnReselect       func(int) // 可选：再次点击已激活选项时触发（如重播流式预览）
}

// Segmented 渲染无外描边、2px 同心内衬的纯文字分段选择器（compact=true 为 24px 紧凑档，false 为 30px 常规档）。
func Segmented(key string, selected *ui.Signal[int], labels []string, compact bool, onChange ...func(int)) ui.Element {
	opts := make([]SegmentedOption, len(labels))
	for i, l := range labels {
		lbl := l
		opts[i] = SegmentedOption{Label: func() string { return lbl }}
	}
	return SegmentedOptions(key, selected, opts, compact, onChange...)
}

// SegmentedOptions 基于 MyGo 1.0 原生 ui.SegmentedBase 渲染支持图标与文字选项的分段选择器：
// 自带单选组无障碍（RoleRadioGroup/RoleRadio）、方向键/Home/End 键盘导航与 NewSelector 精准响应；
// 液态指示块通过 motion.EdgeTrack 在 Draw 阶段基于无 Pose 布局相对坐标按 painter.Now() 推进，免疫离屏 Effect/Cache 与外层缩放偏移。
func SegmentedOptions(key string, selected *ui.Signal[int], opts []SegmentedOption, compact bool, onChange ...func(int)) ui.Element {
	var cb func(int)
	if len(onChange) > 0 {
		cb = func(idx int) {
			for _, fn := range onChange {
				if fn != nil {
					fn(idx)
				}
			}
		}
	}
	return SegmentedWithSpec(SegmentedSpec{
		Key:      key,
		Selected: selected,
		Options:  opts,
		Compact:  compact,
		OnChange: cb,
	})
}

// SegmentedWithSpec 渲染支持等宽撑满、外部响应式索引同步、激活图标强调色与复点回调的统一液态滑块分段选择器。
func SegmentedWithSpec(spec SegmentedSpec) ui.Element {
	controlCursor := theme.ControlCursor()
	key := spec.Key
	opts := spec.Options
	compact := spec.Compact

	n := len(opts)
	if n == 0 {
		return ui.Element{}
	}
	selected := spec.Selected
	if selected == nil {
		initIdx := -1
		if spec.ReadIndex != nil {
			initIdx = ui.Untrack(spec.ReadIndex)
		}
		selected = ui.NewSignal(initIdx)
	}
	if spec.ReadIndex != nil {
		first := true
		ui.Watch(spec.ReadIndex, func(next, _ int) {
			if first {
				first = false
				return
			}
			if next != selected.Peek() {
				selected.Set(next)
			}
		})
	}
	pal := theme.Reader()
	isReducedFn := theme.ReducedOf(pal)
	sel := ui.NewSelector(selected)

	trackH := theme.HeightDefault
	cellH := theme.HeightCompact
	padX := theme.Space12
	fontSize := theme.FontSmall
	defaultIconSize := float32(13.5)
	if compact {
		trackH = theme.HeightSM
		cellH = 20
		padX = theme.Space8
		fontSize = theme.FontLabel
		defaultIconSize = 12.5
	}
	outerRadius := func(cur theme.Palette) float32 {
		if compact {
			return primitive.ResolveRadius(cur, primitive.RadiusSM)
		}
		return primitive.ResolveRadius(cur, primitive.RadiusBtn)
	}
	railRadius := func(cur theme.Palette) float32 {
		return max(float32(0), outerRadius(cur)-2)
	}

	parts := ui.SegmentedBase(selected)
	edge := &motion.EdgeTrack{}
	trackAttrs := []s.Attr{
		s.Height(trackH), s.Padding(2), s.Gap(2), s.Align(s.Center), s.BorderWidth(0.5),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			d := cur.DarkMix
			return s.Of(
				s.Radius(outerRadius(cur)),
				s.Background(cur.Ink.Alpha(theme.Lerp(0.065, 0.09, d))),
				s.BorderColor(cur.Ink.Alpha(theme.Lerp(0.05, 0.06, d))),
			)
		}),
	}
	switch {
	case spec.FillWidth:
		trackAttrs = append(trackAttrs, s.Width(s.Fill))
	case spec.Grow:
		trackAttrs = append(trackAttrs, s.Grow(1), s.MinWidth(0))
	default:
		// 因为非满宽模式的选项按内容排版，所以外轨显式声明 s.Width(s.Fit) 阻断父 Column 默认 Stretch，避免右侧拉出空白轨道。
		trackAttrs = append(trackAttrs, s.Width(s.Fit), s.NoShrink(true))
	}
	track := parts.Group.Key(key).Style(trackAttrs...)
	if spec.Label != nil {
		track.Label(spec.Label)
	}
	if spec.OnChange != nil {
		track.OnChange(func() {
			spec.OnChange(selected.Peek())
		})
	}

	equalCells := spec.FillWidth || spec.Grow
	itemPrefix := spec.ItemKeyPrefix
	if itemPrefix == "" {
		itemPrefix = key + "-opt-"
	}
	segs := make([]ui.Element, n)
	track.Children(func() {
		for i, opt := range opts {
			idx := i
			cellPadX := padX
			if opt.IconOnly && opt.Icon != nil {
				cellPadX = 6
			} else if equalCells {
				cellPadX = theme.Space6
			}
			itemKey := fmt.Sprintf("%s%d", itemPrefix, idx)
			if opt.Key != "" {
				itemKey = itemPrefix + opt.Key
			}
			segAttrs := []s.Attr{
				s.Height(cellH), s.Padding(0, cellPadX),
				s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(controlCursor),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Radius(railRadius(cur)),
						s.TextColor(cur.Icon),
						s.Hover(s.TextColor(cur.Ink)),
						s.Checked(s.TextColor(cur.Ink)),
						theme.HoverAttr(cur.Animating),
					)
				}),
			}
			if equalCells {
				segAttrs = append(segAttrs, s.Grow(1), s.Basis(0), s.MinWidth(0))
			}
			seg := parts.Segment().Key(itemKey).Group().Style(segAttrs...)
			if spec.OnReselect != nil {
				seg.OnClick(func() {
					if selected.Peek() == idx {
						spec.OnReselect(idx)
						return
					}
					selected.Set(idx)
					if spec.OnChange != nil {
						spec.OnChange(idx)
					}
				})
			}
			primitive.ApplyFocusRing(seg, primitive.FocusRingSpec{})
			if opt.Label != nil {
				seg.Label(opt.Label)
			} else {
				seg.Label("")
			}
			if opt.Tooltip != nil {
				seg.Tooltip(opt.Tooltip)
			} else if opt.IconOnly && opt.Label != nil {
				seg.Tooltip(opt.Label)
			}
			icSize := opt.IconSize
			if icSize <= 0 {
				icSize = defaultIconSize
			}
			renderLabel := func() {
				if opt.Label != nil {
					ui.Text(opt.Label).Style(s.FontSize(fontSize), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
					return
				}
				ui.Text("").Style(s.FontSize(fontSize), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
			}
			renderIcon := func(icoKey string) {
				if !spec.AccentActiveIcon {
					action.AnimatedIconGroup(icoKey, opt.Icon, icSize, s.Color{})
					return
				}
				ui.Box().Style(s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.TextColor(func() s.Color {
					cur := pal.Get()
					if sel.Is(idx) {
						return cur.Accent
					}
					return cur.IconMuted
				})).Children(func() {
					action.AnimatedIconGroup(icoKey, opt.Icon, icSize, s.Color{})
				})
			}
			seg.Children(func() {
				icoKey := itemKey + "-ico"
				switch {
				case opt.Icon != nil && opt.IconOnly:
					renderIcon(icoKey)
				case opt.Icon != nil:
					ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
						renderIcon(icoKey)
						renderLabel()
					})
				default:
					renderLabel()
				}
			})
			segs[idx] = seg
		}
	})

	trackSize := track.Size()
	ui.Effect(func() {
		_ = selected.Get()
		_ = trackSize.Get()
		track.Repaint()
	})

	track.Draw(func(painter *ui.Painter, tr ui.Rect) {
		cur := selected.Peek()
		if cur < 0 || cur >= n {
			*edge = motion.EdgeTrack{}
			return
		}
		origin := track.LayoutBounds()
		target := segs[cur].LayoutBounds()
		if target.W <= 0 || origin.W <= 0 || tr.W <= 0 {
			return
		}
		left := target.X - origin.X
		right := left + target.W
		now := painter.Now()
		edge.Sync(now, cur, left, right, ui.Untrack(isReducedFn), true)
		l, r, scaleY, moving := edge.Sample(now)
		if moving {
			painter.RepaintNext()
		}
		if r-l < 2 {
			return
		}
		h := (tr.H - 4) * scaleY
		kr := ui.Rect{X: tr.X + l, Y: tr.Y + (tr.H-h)/2, W: r - l, H: h}
		curPal := pal.Peek()
		d := curPal.DarkMix
		railR := railRadius(curPal)
		if shadowAlpha := 0.15 * (1 - d); shadowAlpha > 0.005 {
			painter.Shadow(kr, railR, 0, 1, 3, 0, s.RGBA(0, 0, 0, shadowAlpha))
		}
		painter.Fill(kr, curPal.Shell.MixOklab(curPal.Elevated, d), railR)
		if strokeAlpha := 0.08 * (1 - d); strokeAlpha > 0.005 {
			painter.Border(kr, curPal.Ink.Alpha(strokeAlpha), 0.5, railR)
		}
	})
	theme.RepaintOn(track, pal)
	return track
}
