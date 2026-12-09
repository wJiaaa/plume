// popover.go 提供全应用共用的锚点浮层容器（零 *app 耦合，支持完整内容零空壳退场、自动翻边、宽度模式、列边界约束与 Esc/外侧关闭）。
package overlay

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// 浮层布局与标准宽度四档（对齐 Satin Popover 规范）。
const (
	PopoverGap        float32 = 8   // 弹层与锚点控件之间的呼吸缝
	PopoverEdgeMargin float32 = 12  // 弹层与窗口四边的最小留白
	PopoverMenuInset  float32 = 4   // 菜单正文四边内衬
	PopoverMenuRowH   float32 = 28  // 标准菜单行高
	PopoverMaxHeight  float32 = 340 // 普通列表菜单默认上限

	PopoverWidthCompact float32 = 190
	PopoverWidthDefault float32 = 224
	PopoverWidthWide    float32 = 272
	PopoverWidthPanel   float32 = 300
)

// PopoverPlacement、PopoverAlign、PopoverSurface 分别定义浮层展开方向、对齐方式与正文内衬样式。
type (
	PopoverPlacement uint8
	PopoverAlign     uint8
	PopoverSurface   uint8
)

const (
	PlacementTop PopoverPlacement = iota
	PlacementBottom
	PlacementRight
)
const (
	AlignStart PopoverAlign = iota
	AlignCenter
	AlignEnd
)
const (
	SurfaceMenu  PopoverSurface = iota // 四边 4px 内衬 + 细滚动条 + 上下渐隐边
	SurfacePanel                       // 整块交给内容，不加外圈内衬与渐隐
)

// PopoverSpec 描述锚点浮层的受控开关、定位、尺寸、动效预设、槽位与关闭行为。
type PopoverSpec struct {
	Key             string
	Open            func() bool // 可选受控开关；非空时内部托管打开与关闭生命周期
	Anchor          ui.Element  // 锚点元素（直接传持久 Element 或 .Ref 捕获值）
	AnchorRect      ui.Rect
	AnchorRectFn    func() ui.Rect // 可选响应式矩形锚点（供常驻浮层跟踪锚点几何变化）
	FromPoint       bool
	Point           ui.Point
	Placement       PopoverPlacement
	Align           PopoverAlign
	NoGap           bool
	WidthMode       WidthMode
	Width           float32
	MinWidth        float32
	MaxWidth        float32
	Height          float32
	MaxHeight       float32
	Column          ui.Element // 可选水平列边界约束容器
	Surface         PopoverSurface
	NoScroll        bool
	Role            ui.AccessRole
	Label           string
	LabelFunc       func() string // 可选响应式无障碍标签（非空时优先于 Label），供拼接后的文案随语言原地更新
	MotionPreset    MotionPreset
	CustomMotion    *DropdownMotionConfig
	ClosePolicy     ClosePolicy
	ScrollState     *ui.ScrollState
	Header          func()
	NoHeaderDivider bool // 为 true 时隐藏 Header 下方 1px 分隔线，用于清爽轻量菜单标题
	Search          func()
	ScrollEdgeFade  bool // 为 true 时即便带有 Header/Footer 仍在滚动溢出边绘制柔和渐隐，防止文字被边线硬切
	Aside           func()
	Body            func(card ui.Element)
	Footer          func()
	NoExit          bool // 兼容字段：为 true 时关闭当帧立刻卸载（0ms 退场）
	HandleEscape    bool
	CustomChrome    bool // 为 true 时跳过默认浮层描边与阴影，由 OnCard 声明定制极简外框，避免双重响应式绑定
	OnClose         func()
	OnCard          func(card ui.Element)
}

// PopoverRowRadius 返回与浮层卡片同心的响应式行圆角读取器（卡片圆角减去 4px 内衬）。
func PopoverRowRadius() func() float32 {
	r := theme.Reader()
	return func() float32 { return max(float32(0), r.Get().RCard-PopoverMenuInset) }
}

// Popover 在顶层 Overlay 中渲染并精确定位一个锚点浮层。
// 外层 AttachTo 面板仅作为无 Exit 透明定位壳，真正卡片作为其唯一直接子节点承载 Enter/Exit，
// 关闭时 MyGo leaveLayer 直接对 card 启动退场并保留完整内容，同时转为 layerNoInput ghost 层零阻塞穿透底层点击。
func Popover(spec PopoverSpec) {
	if spec.Open != nil {
		openFn := spec.Open
		spec.Open = nil
		PopoverHost(openFn, PopoverHostOptions{
			MotionPreset: spec.MotionPreset,
			CustomMotion: spec.CustomMotion,
			NoExit:       spec.NoExit,
		}, func() {
			renderPopover(spec)
		})
		return
	}
	renderPopover(spec)
}

func renderPopover(spec PopoverSpec) {
	c := ui.Current()
	pal := theme.Reader()
	host := currentPopoverHost()
	reducedMemo := ui.NewMemo(func() bool { return pal.Get().Reduced })
	initCfg := host.resolve(spec, ui.Untrack(reducedMemo.Get))

	hasRectAnchor := !spec.FromPoint && (spec.AnchorRectFn != nil || (spec.AnchorRect.W > 0 && spec.AnchorRect.H > 0))
	anchorEl := spec.Anchor
	if !spec.FromPoint && !hasRectAnchor && !anchorEl.Valid() {
		if spec.OnClose != nil {
			onClose := spec.OnClose
			c.Post(onClose)
		}
		return
	}

	winSize := c.Size()
	gap := PopoverGap
	if spec.FromPoint || spec.NoGap {
		gap = 0
	}
	role := spec.Role
	if role == 0 {
		role = ui.RoleMenu
	}
	place := popoverPlacement(spec.Placement, spec.Align, gap)
	readAnchorRect := func() ui.Rect {
		if spec.FromPoint {
			return ui.Rect{X: spec.Point.X, Y: spec.Point.Y}
		}
		if spec.AnchorRectFn != nil {
			return spec.AnchorRectFn()
		}
		return spec.AnchorRect
	}

	// 坐标点或显式矩形锚点：先在独立 Overlay 放置不可交互锚盒，供紧随其后的 ui.AttachTo 统一自动翻边与贴边。
	target := anchorEl
	if spec.FromPoint || hasRectAnchor {
		anchorKey := spec.Key + "-rect"
		if spec.FromPoint {
			anchorKey = spec.Key + "-pt"
		}
		ui.Overlay(func() {
			target = ui.Box().Key(anchorKey).Style(
				style.Position(style.Absolute),
				style.Left(func() style.Length {
					r := readAnchorRect()
					return style.Px(min(max(float32(0), r.X), max(float32(0), winSize.Get().Width)))
				}),
				style.Top(func() style.Length {
					r := readAnchorRect()
					return style.Px(min(max(float32(0), r.Y), max(float32(0), winSize.Get().Height)))
				}),
				style.Width(func() style.Length { return style.Px(max(float32(0), readAnchorRect().W)) }),
				style.Height(func() style.Length { return style.Px(max(float32(0), readAnchorRect().H)) }),
			).IgnoreInput(true)
		})
	}

	var targetSize ui.Reader[ui.Size]
	if spec.WidthMode == WidthMatchAnchor && !spec.FromPoint && !hasRectAnchor && target.Valid() {
		targetSize = target.Size()
	}
	calcWantWidth, useFixedWidth := makePopoverWidthSolver(spec, hasRectAnchor, readAnchorRect, target, targetSize)

	enterSide := place.Side
	if enterSide == 0 {
		enterSide = ui.SideBottom
	}

	ui.AttachTo(target, place, func(panel ui.Element) {
		// panel（l.root）保持透明且不挂 Exit，使 popLayer -> leaveLayer 仅对唯一直接子节点 card 触发 startExit，
		// 从而完整保留 card 内部全部内容并以 layerNoInput ghost 层丝滑淡出，彻底根治惨白空壳与点击拦截。
		panelAttrs := []style.Attr{
			style.Direction(style.Vertical),
			style.Align(style.Stretch),
			style.Overflow(style.Visible),
		}
		if gap > 0 && spec.Placement == PlacementRight && spec.Align == AlignStart && spec.Surface == SurfaceMenu && spec.Header == nil && spec.Search == nil {
			panelAttrs = append(panelAttrs, style.Y(-(PopoverMenuInset + 1)))
		}
		if !spec.FromPoint && spec.Placement != PlacementRight && spec.Column.Valid() {
			panelAttrs = append(panelAttrs, popoverColumnClampAttr(spec, winSize, target, hasRectAnchor, readAnchorRect, calcWantWidth))
		}
		panel.Key(spec.Key + "-layer").Style(panelAttrs...)

		attrs := []style.Attr{
			style.Direction(style.Vertical),
			style.Align(style.Stretch),
			style.Shrink(1),
			style.MinHeight(0),
			style.Radius(func() float32 { return pal.Get().RCard }),
			style.Background(func() style.Color { return pal.Get().Float }),
			style.Overflow(style.Clip),
		}
		if !spec.CustomChrome {
			attrs = append(attrs,
				style.BorderWidth(1),
				style.BorderColor(func() style.Color { return pal.Get().LineFloat }),
				style.Dynamic(func() style.Attr { return theme.PopoverShadowAttr(pal.Get().DarkMix) }),
			)
		}
		if useFixedWidth {
			attrs = append(attrs, style.Width(func() style.Length {
				availW := max(float32(160), winSize.Get().Width-PopoverEdgeMargin*2)
				w, _ := calcWantWidth(availW)
				return style.Px(w)
			}))
		} else {
			if spec.MinWidth > 0 {
				attrs = append(attrs, style.MinWidth(func() style.Length {
					availW := max(float32(160), winSize.Get().Width-PopoverEdgeMargin*2)
					return style.Px(min(spec.MinWidth, availW))
				}))
			}
			attrs = append(attrs, style.MaxWidth(func() style.Length {
				availW := max(float32(160), winSize.Get().Width-PopoverEdgeMargin*2)
				if spec.MaxWidth > 0 {
					return style.Px(min(spec.MaxWidth, availW))
				}
				return style.Px(availW)
			}))
		}
		if spec.Height > 0 {
			attrs = append(attrs, style.Height(func() style.Length {
				availH := max(float32(120), winSize.Get().Height-PopoverEdgeMargin*2)
				return style.Px(min(spec.Height, availH))
			}))
		} else if spec.MaxHeight > 0 {
			attrs = append(attrs, style.MaxHeight(func() style.Length {
				availH := max(float32(120), winSize.Get().Height-PopoverEdgeMargin*2)
				return style.Px(min(spec.MaxHeight, availH))
			}))
		}

		card := ui.Box().Key(spec.Key).Style(attrs...).Role(role)
		if spec.LabelFunc != nil {
			card.Label(spec.LabelFunc)
		} else {
			card.Label(spec.Label)
		}
		_, isStaticScope := theme.Scoped()
		needMotion := (!isStaticScope && theme.IsBound()) || (!initCfg.Instant && (initCfg.EnterDuration > 0 || initCfg.ExitDuration > 0))
		if needMotion && spec.MotionPreset != MotionInstant && (spec.CustomMotion == nil || !spec.CustomMotion.Instant) {
			firstRead := true
			card.Style(style.Dynamic(func() style.Attr {
				cfg := host.resolve(spec, reducedMemo.Get())
				if cfg.Instant || (cfg.EnterDuration <= 0 && cfg.ExitDuration <= 0) {
					return style.Attr{}
				}
				pl := panel.AttachedPlacement()
				side := pl.Side
				if firstRead {
					firstRead = false
					side = enterSide
				} else if side == 0 {
					side = enterSide
				}
				return theme.MotionAttr(popoverCardMotionSpec(cfg, side))
			}))
		}
		if spec.OnClose != nil {
			closed := false
			closeOnce := func() {
				if !closed {
					closed = true
					spec.OnClose()
				}
			}
			card.OnPressOutside(closeOnce)
			if !spec.HandleEscape {
				card.OverlayShortcut(0, ui.KeyEscape, closeOnce)
			}
		}
		// 内容与 OnCard 均挂载于 card 内部，确保 panel 下始终只有 card 这唯一一个直接子节点。
		card.Children(func() {
			if spec.OnCard != nil {
				spec.OnCard(card)
			}
			buildPopoverContent(spec, card)
		})
	})
}
