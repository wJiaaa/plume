// popover.go 提供全应用共用的锚点浮层容器（零 *app 耦合），与 menu_shell.go 共享唯一两层视觉底座（panel + card），
// 支持完整内容零空壳退场、自动翻边、宽度模式、列边界约束与 Esc/外侧关闭。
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
	Key                  string
	Open                 func() bool    // 可选受控开关；非空时内部托管打开与关闭生命周期
	Anchor               ui.Element     // 锚点元素（直接传持久 Element 或 .Ref 捕获值）
	AnchorRect           func() ui.Rect // 可选矩形锚点读取器（nil 表示使用元素 Anchor；供常驻浮层跟踪锚点几何变化）
	FromPoint            bool
	Point                ui.Point
	Placement            PopoverPlacement
	Align                PopoverAlign
	NoGap                bool
	WidthMode            WidthMode
	Width                float32
	MinWidth             float32
	MaxWidth             float32
	Height               float32
	MaxHeight            float32
	Column               ui.Element // 可选水平列边界约束容器
	Surface              PopoverSurface
	NoScroll             bool
	Role                 ui.AccessRole
	Label                func() string // 可选无障碍标签读取器（nil 视为空串；支持语言切换原地更新）
	MotionPreset         MotionPreset
	ScrollState          *ui.ScrollState
	Header               func()
	NoHeaderDivider      bool // 为 true 时隐藏 Header 下方 1px 分隔线，用于清爽轻量菜单标题
	Search               func()
	ScrollEdgeFade       bool // 为 true 时即便带有 Header/Footer 仍在滚动溢出边绘制柔和渐隐，防止文字被边线硬切
	Aside                func()
	Body                 func(card ui.Element)
	Footer               func()
	NoFooterDivider      bool        // 为 true 时隐藏 Footer 上方 1px 分隔线，供按条件显隐底部区域时避免残留空线
	SwallowOutside       bool        // 为 true 时点击浮层外部仅关闭本浮层并吞掉该点击，避免误触底层按钮或误关父级模态弹窗
	DisableDefaultEscape bool        // 为 true 时跳过默认 OverlayShortcut(KeyEscape)；仅用于由关联输入框/IME 独占处理 Esc 的非抢焦补全浮层
	OnEscape             func() bool // 可选自定义 Esc 拦截钩子；返回 true 表示已消费且不执行默认关闭（如先清空搜索词或自行关闭并还焦），返回 false 或 nil 则执行默认关闭
	CustomChrome         bool        // 为 true 时跳过默认浮层描边与阴影，由 OnCard 声明定制极简外框，避免双重响应式绑定
	OnClose              func()
	OnCard               func(card ui.Element)
}

// popoverSurfaceSpec 描述两层浮层视觉底座（panel + card）的统一装配参数，供 Popover 与 RenderMenuPopup 共用。
type popoverSurfaceSpec struct {
	key             string
	role            ui.AccessRole
	label           func() string
	preset          MotionPreset
	customChrome    bool
	matchWidth      bool
	widthFn         func() style.Length
	minWidthFn      func() style.Length
	maxWidthFn      func() style.Length
	heightFn        func() style.Length
	maxHeightFn     func() style.Length
	hasColumnClamp  bool
	columnClampAttr style.Attr
}

// mountPopoverSurface 将 MyGo 浮层根层 panel 装配为全站唯一的两层零 ClipMask 视觉底座：
//  1. panel（l.root，无 Radius/Clip）：统一承载定位、尺寸、列边界约束与零位移入退场（Enter/Exit 均复用 attachedOrigin，
//     退场由 MyGo leaveLayer 保留完整 card 内容零空壳淡出且自动穿透点击）；
//  2. card（panel 唯一直接子节点）：独立承载圆角、底色、描边、阴影与 Overflow(Clip)，彻底避免圆角+缩放触发 CPU ClipMask。
func mountPopoverSurface(panel ui.Element, spec popoverSurfaceSpec, setupCard func(card ui.Element), buildBody func(card ui.Element)) {
	pal := theme.Reader()
	panelAttrs := []style.Attr{
		style.Direction(style.Vertical),
		style.Align(style.Stretch),
		style.Overflow(style.Visible),
	}
	if spec.widthFn != nil {
		panelAttrs = append(panelAttrs, style.Width(spec.widthFn))
	} else if !spec.matchWidth {
		if spec.minWidthFn != nil {
			panelAttrs = append(panelAttrs, style.MinWidth(spec.minWidthFn))
		}
		if spec.maxWidthFn != nil {
			panelAttrs = append(panelAttrs, style.MaxWidth(spec.maxWidthFn))
		}
	}
	if spec.heightFn != nil {
		panelAttrs = append(panelAttrs, style.Height(spec.heightFn))
	} else if spec.maxHeightFn != nil {
		panelAttrs = append(panelAttrs, style.MaxHeight(spec.maxHeightFn))
	}
	if spec.hasColumnClamp {
		panelAttrs = append(panelAttrs, spec.columnClampAttr)
	}
	panelAttrs = append(panelAttrs, PopoverMotionAttr(spec.preset))
	panel.Key(spec.key + "-layer").FocusRing(false).Style(panelAttrs...)

	cardAttrs := []style.Attr{
		style.Direction(style.Vertical),
		style.Align(style.Stretch),
		style.Shrink(1),
		style.MinHeight(0),
		style.Radius(func() float32 { return pal.Get().RCard }),
		style.Background(func() style.Color { return pal.Get().Float }),
		style.Overflow(style.Clip),
	}
	if spec.widthFn != nil || spec.matchWidth {
		cardAttrs = append(cardAttrs, style.Width(style.Fill))
	}
	if spec.heightFn != nil {
		cardAttrs = append(cardAttrs, style.Height(style.Fill))
	} else if spec.maxHeightFn != nil {
		cardAttrs = append(cardAttrs, style.MaxHeight(spec.maxHeightFn))
	}
	if !spec.customChrome {
		cardAttrs = append(cardAttrs,
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { return pal.Get().LineFloat }),
			style.Dynamic(func() style.Attr { return theme.PopoverShadowAttr(pal.Get().DarkMix) }),
		)
	}

	card := ui.Box().Key(spec.key).Style(cardAttrs...)
	if spec.role != 0 {
		card.Role(spec.role)
	}
	if spec.label != nil {
		card.Label(spec.label)
	} else if spec.role != 0 {
		card.Label("")
	}
	if setupCard != nil {
		setupCard(card)
	}
	card.Children(func() {
		if buildBody != nil {
			buildBody(card)
		}
	})
}

// PopoverRowRadius 返回与浮层卡片同心的响应式行圆角读取器（卡片圆角减去 4px 内衬）。
func PopoverRowRadius() func() float32 {
	r := theme.Reader()
	return func() float32 { return max(float32(0), r.Get().RCard-PopoverMenuInset) }
}

// Popover 在顶层 Overlay 中渲染并精确定位一个锚点浮层。
// 复用全站唯一的两层零 ClipMask 视觉底座（panel 承定位/列约束/入退场 + card 承圆角/裁切/描边/阴影）。
func Popover(spec PopoverSpec) {
	if spec.Open != nil {
		openFn := spec.Open
		spec.Open = nil
		PopoverHost(openFn, func() {
			renderPopover(spec)
		})
		return
	}
	renderPopover(spec)
}

func renderPopover(spec PopoverSpec) {
	c := ui.Current()
	anchorEl := spec.Anchor
	hasRectAnchor := false
	if !spec.FromPoint && spec.AnchorRect != nil {
		if !anchorEl.Valid() {
			hasRectAnchor = true
		} else {
			initR := ui.Untrack(spec.AnchorRect)
			hasRectAnchor = initR.W > 0 && initR.H > 0
		}
	}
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
	place.SwallowOutside = spec.SwallowOutside
	readAnchorRect := func() ui.Rect {
		if spec.FromPoint {
			return ui.Rect{X: spec.Point.X, Y: spec.Point.Y}
		}
		if spec.AnchorRect != nil {
			return spec.AnchorRect()
		}
		return ui.Rect{}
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

	closed := false
	closeOnce := func() {
		if !closed && spec.OnClose != nil {
			closed = true
			spec.OnClose()
		}
	}
	useSwallowPopover := spec.SwallowOutside && spec.OnClose != nil
	mountLayer := func(build func(panel ui.Element)) {
		if !useSwallowPopover {
			ui.AttachTo(target, place, build)
			return
		}
		// 因为 Placement.SwallowOutside 仅在带 layerOutside 标志的 ui.PopoverBase 图层生效，
		// 所以开启 SwallowOutside 时改由 PopoverBase 承载外侧点击吞没与关闭通知。
		localOpen := ui.NewSignal(true)
		alive := true
		ui.OnCleanup(func() { alive = false })
		firstOpen := true
		ui.Watch(localOpen.Get, func(curOpen, _ bool) {
			if firstOpen {
				firstOpen = false
				return
			}
			if !curOpen {
				// 因为 MyGo 的 OnPressOutside 监听在 pointerDown 之前就已入队 defer runAfterEvent，
				// 若此处同步执行 OnClose 清空子浮层状态，外层依赖 OnPressOutside 守卫的父容器（如窄屏悬浮环境卡片）
				// 会在同一次点击内被连带误关；改经 c.Post 延后到本次事件结束后通知关闭，并用 alive 拦截卸载后的过期回调。
				c.Post(func() {
					if alive {
						closeOnce()
					}
				})
			}
		})
		ui.PopoverBase(target, localOpen, build, place)
	}

	mountLayer(func(panel ui.Element) {
		surf := popoverSurfaceSpec{
			key:          spec.Key,
			role:         role,
			label:        spec.Label,
			preset:       spec.MotionPreset,
			customChrome: spec.CustomChrome,
		}
		if useFixedWidth {
			surf.widthFn = func() style.Length {
				availW := max(float32(160), winSize.Get().Width-PopoverEdgeMargin*2)
				w, _ := calcWantWidth(availW)
				return style.Px(w)
			}
		} else {
			if spec.MinWidth > 0 {
				surf.minWidthFn = func() style.Length {
					availW := max(float32(160), winSize.Get().Width-PopoverEdgeMargin*2)
					return style.Px(min(spec.MinWidth, availW))
				}
			}
			surf.maxWidthFn = func() style.Length {
				availW := max(float32(160), winSize.Get().Width-PopoverEdgeMargin*2)
				if spec.MaxWidth > 0 {
					return style.Px(min(spec.MaxWidth, availW))
				}
				return style.Px(availW)
			}
		}
		if spec.Height > 0 {
			surf.heightFn = func() style.Length {
				availH := max(float32(120), winSize.Get().Height-PopoverEdgeMargin*2)
				return style.Px(min(spec.Height, availH))
			}
		} else if spec.MaxHeight > 0 {
			surf.maxHeightFn = func() style.Length {
				availH := max(float32(120), winSize.Get().Height-PopoverEdgeMargin*2)
				return style.Px(min(spec.MaxHeight, availH))
			}
		}
		if !spec.FromPoint && spec.Placement != PlacementRight && spec.Column.Valid() {
			surf.hasColumnClamp = true
			surf.columnClampAttr = popoverColumnClampAttr(spec, winSize, target, hasRectAnchor, readAnchorRect, calcWantWidth)
		}

		mountPopoverSurface(panel, surf, func(card ui.Element) {
			bindPopoverCardDismiss(card, spec, useSwallowPopover, closeOnce)
		}, func(card ui.Element) {
			if spec.OnCard != nil {
				spec.OnCard(card)
			}
			buildPopoverContent(spec, card)
		})
	})
}

func bindPopoverCardDismiss(card ui.Element, spec PopoverSpec, useSwallowPopover bool, closeOnce func()) {
	if spec.OnClose != nil && !useSwallowPopover {
		card.OnPressOutside(closeOnce)
	}
	// 因为 OverlayShortcut 位于 Layer 2（先于 PopoverBase 的 Layer 3 layerEscape 与 Layer 4 全局 Shortcut），
	// 所以无论是否开启 SwallowOutside 均统一由此处承接 Esc，保证默认关闭、自定义拦截与外点吞没完全正交。
	if !spec.DisableDefaultEscape && (spec.OnClose != nil || spec.OnEscape != nil) {
		card.OverlayShortcut(0, ui.KeyEscape, func() {
			if spec.OnEscape != nil && spec.OnEscape() {
				return
			}
			closeOnce()
		})
	}
}
