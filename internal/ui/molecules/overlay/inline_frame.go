// inline_frame.go 提供嵌入正文的智能界面容器：内容无边框、与正文同宽，悬停时在上方预留的窄边右端给出操作按钮。
package overlay

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	// InlineFrameBar 是内容上方固定预留的高度；按钮只在这条窄边里出现，不压内容也不顶动排版。
	InlineFrameBar float32 = 34

	inlineFrameButton     = theme.HeightSM
	inlineFrameLinger     = 280 * time.Millisecond
	inlineFrameDoneHold   = 1400 * time.Millisecond
	inlineFrameInkRatio   = 7.0
	inlineFrameEdgeRatio  = 1.6
	inlineFrameMenuWidth  = float32(168)
	inlineFrameButtonsGap = float32(2)
)

// InlineAction 是悬停工具条中的一个按钮；Run 完成后调用 done，成功时按钮短暂显示对勾。
type InlineAction struct {
	Key       string
	Icon      *ui.SVG
	Label     func() string
	DoneLabel func() string
	Run       func(done func(ok bool))
}

// InlineMenuItem 是「更多」菜单中的一项；Shown 为假时不出现。
type InlineMenuItem struct {
	Key   string
	Icon  *ui.SVG
	Title func() string
	Shown func() bool
	Run   func()
}

// InlineFrameSpec 描述一块嵌入正文的内容及其操作。
type InlineFrameSpec struct {
	Key       string
	Ready     func() bool // 内容写完前不出现按钮，但窄边始终预留，避免写完时跳动
	Hovered   func() bool // 可选：内容由系统网页承载时，由网页回报指针是否在其上
	Actions   []InlineAction
	More      []InlineMenuItem
	MoreLabel func() string
	Body      func()
}

// InlineFrame 渲染嵌入正文的内容容器，返回内容元素供调用方读取实际尺寸。
func InlineFrame(spec InlineFrameSpec) ui.Element {
	c := ui.Current()
	pal := theme.Reader()
	hover, menuOpen := ui.NewSignal(false), ui.NewSignal(false)
	var cancelHide func()
	stopHide := func() {
		if cancelHide != nil {
			cancelHide()
			cancelHide = nil
		}
	}
	ui.OnCleanup(stopHide)
	setHover := func(in bool) {
		stopHide()
		if in {
			hover.Set(true)
			return
		}
		// 指针从内容移向按钮时可能短暂离开，稍等再收起。
		cancelHide = c.After(inlineFrameLinger, func() {
			cancelHide = nil
			hover.Set(false)
		})
	}
	if spec.Hovered != nil {
		first := true
		ui.Watch(spec.Hovered, func(in, _ bool) {
			if first {
				first = false
				return
			}
			c.Post(func() { setHover(in) })
		})
	}

	var body ui.Element
	frame := ui.Column().Key(spec.Key+"-frame").Style(s.Width(s.Fill), s.MinWidth(0)).OnHover(setHover)
	frame.Children(func() {
		ui.Row().Key(spec.Key+"-bar").Style(
			s.Width(s.Fill), s.Height(InlineFrameBar), s.NoShrink(true), s.Justify(s.End), s.Align(s.Center),
		).Children(func() {
			ui.Show(func() bool { return spec.Ready == nil || spec.Ready() }, func() {
				buildInlineToolbar(spec, pal, hover, menuOpen)
			})
		})
		body = ui.Column().Key(spec.Key+"-body").Style(s.Width(s.Fill), s.MinWidth(0))
		body.Children(spec.Body)
	})
	return body
}

func buildInlineToolbar(spec InlineFrameSpec, pal ui.Reader[theme.Palette], hover, menuOpen *ui.Signal[bool]) {
	bar := ui.Row().Key(spec.Key+"-tools").Role(ui.RoleToolbar).Style(
		s.Gap(inlineFrameButtonsGap), s.Padding(2), s.BorderWidth(1), s.Align(s.Center),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			bg, _, edge := InlineToolbarColors(cur)
			return s.Of(s.Radius(cur.RBtn), s.Background(bg), s.BorderColor(edge))
		}),
	)
	shown := func() bool { return hover.Get() || menuOpen.Get() || bar.FocusWithin() }
	opacity := theme.AnimateToOrJump(func() float32 {
		if shown() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut, NonMotion: true}, theme.ReducedOf(pal))
	bar.Style(ui.LiveOpacity(opacity))

	ink := func(cur theme.Palette) s.Color {
		_, fg, _ := InlineToolbarColors(cur)
		return fg
	}
	bar.Children(func() {
		for _, act := range spec.Actions {
			buildInlineAction(spec.Key, act, ink)
		}
		if len(spec.More) > 0 {
			buildInlineMore(spec, menuOpen, ink)
		}
	})
}

func buildInlineAction(key string, act InlineAction, ink func(theme.Palette) s.Color) {
	c := ui.Current()
	done := ui.NewSignal(false)
	var cancelDone func()
	stopDone := func() {
		if cancelDone != nil {
			cancelDone()
			cancelDone = nil
		}
	}
	ui.OnCleanup(stopDone)
	run := func() {
		act.Run(func(ok bool) {
			if !ok {
				return
			}
			// 二次点击先取消旧定时器，避免旧回调提前把新对勾清零。
			stopDone()
			done.Set(true)
			cancelDone = c.After(inlineFrameDoneHold, func() {
				cancelDone = nil
				done.Set(false)
			})
		})
	}
	ui.DynamicOn(done.Get, func(finished bool) {
		icon, label := act.Icon, act.Label
		if finished {
			icon = icons.Check
			if act.DoneLabel != nil {
				label = act.DoneLabel
			}
		}
		action.IconButton(action.IconSpec{
			Key: key + "-" + act.Key, Icon: icon, Label: label, Size: inlineFrameButton, IconSize: 14, Ink: ink, OnClick: run,
		})
	})
}

func buildInlineMore(spec InlineFrameSpec, menuOpen *ui.Signal[bool], ink func(theme.Palette) s.Color) {
	var anchor ui.Element
	action.IconButton(action.IconSpec{
		Key: spec.Key + "-more", Icon: icons.MoreHorizontal, Label: spec.MoreLabel, Size: inlineFrameButton, IconSize: 14,
		Ink: ink, Ref: &anchor, HasExpanded: true, Expanded: menuOpen.Get,
		OnClick: func() { menuOpen.Set(!menuOpen.Peek()) },
	})
	closeMenu := func() { menuOpen.Set(false) }
	PopoverHost(menuOpen.Get, func() {
		Popover(PopoverSpec{
			Key: spec.Key + "-menu", Anchor: anchor, Placement: PlacementBottom, Align: AlignEnd, Width: inlineFrameMenuWidth,
			Role: ui.RoleMenu, Label: spec.MoreLabel, OnClose: closeMenu,
			Body: func(ui.Element) {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					for _, item := range spec.More {
						if item.Shown != nil && !ui.Untrack(item.Shown) {
							continue
						}
						MenuItem(MenuItemSpec{
							Key: spec.Key + "-menu-" + item.Key, Icon: item.Icon, Title: item.Title,
							OnClick: func() {
								closeMenu()
								item.Run()
							},
						})
					}
				})
			},
		})
	})
}

// InlinePageColor 返回内容所在页面的不透明底色；皮肤或毛玻璃让底色半透明时，按明暗垫一层实色。
func InlinePageColor(cur theme.Palette) s.Color {
	base := s.RGB(255, 255, 255)
	if cur.DarkMix > 0.5 {
		base = s.RGB(24, 24, 24)
	}
	return cur.Shell.Over(cur.WindowBg.Over(base))
}

// InlineToolbarColors 按当前主题或皮肤算出工具条的底色、图标色与描边色：底色一律不透明，
// 图标与底色、描边与页面底色的对比不足时自动加深，任何皮肤下都看得清。
func InlineToolbarColors(cur theme.Palette) (bg, ink, edge s.Color) {
	page := InlinePageColor(cur)
	bg = cur.Card.Over(page)
	ink = theme.EnsureContrast(cur.Ink.Over(bg).Mix(bg, 0.12), bg, inlineFrameInkRatio)
	edge = theme.EnsureContrast(cur.Line.Over(page), page, inlineFrameEdgeRatio)
	return bg, ink, edge
}
