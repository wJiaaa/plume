// virtual_list.go 实现面向多 Agent 与群聊时间线的 <PlumeVirtualList>：
// 采用 children 组合模式集成原生滚动物理、FollowEnd 贴底跟随（严格守住 followBottom=false 不误启）、
// 上下边缘渐隐、视口窗口化范围通知与主对话同款「回到底部」浮钮。
package basic

import (
	"math"
	"strings"
	"time"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	virtualListFollowSlack        float32 = 48
	virtualListBackToBottomThresh float32 = 120
	virtualListReturnGlideDur             = 420 * time.Millisecond
)

type plumeVirtualListProps struct {
	Key                string     `json:"key,omitempty"`
	Label              string     `json:"label,omitempty"`
	FollowEnd          bool       `json:"followEnd,omitempty"`
	FollowBottom       bool       `json:"followBottom,omitempty"`
	ShowBackToBottom   bool       `json:"showBackToBottom,omitempty"`
	Unread             bool       `json:"unread,omitempty"`
	EdgeFade           string     `json:"edgeFade,omitempty"`
	ShowBarOnHover     bool       `json:"showBarOnHover,omitempty"`
	TopInset           float64    `json:"topInset,omitempty"`
	BottomInset        float64    `json:"bottomInset,omitempty"`
	PaddingTop         float64    `json:"paddingTop,omitempty"`
	PaddingBottom      float64    `json:"paddingBottom,omitempty"`
	ItemCount          float64    `json:"itemCount,omitempty"`
	EstimatedRowHeight float64    `json:"estimatedRowHeight,omitempty"`
	Overscan           int        `json:"overscan,omitempty"`
	ScrollToY          float64    `json:"scrollToY,omitempty"`
	ScrollSeq          int        `json:"scrollSeq,omitempty"`
	ReturnToBottomSeq  int        `json:"returnToBottomSeq,omitempty"`
	OnScroll           func(any)  `json:"onScroll,omitempty"`
	OnFollowChange     func(bool) `json:"onFollowChange,omitempty"`
	OnReturnToBottom   func()     `json:"onReturnToBottom,omitempty"`
	OnVisibleRange     func(any)  `json:"onVisibleRange,omitempty"`
}

type virtualListScrollEvent struct {
	DX       float64 `json:"dx"`
	DY       float64 `json:"dy"`
	Y        float64 `json:"y"`
	MaxY     float64 `json:"maxY"`
	AtBottom bool    `json:"atBottom"`
}

type virtualListRangeEvent struct {
	Start        int     `json:"start"`
	End          int     `json:"end"`
	TopSpacer    float64 `json:"topSpacer"`
	BottomSpacer float64 `json:"bottomSpacer"`
}

type virtualRangeSnap struct {
	start        int
	end          int
	topSpacer    float32
	bottomSpacer float32
}

type virtualListCtrl struct {
	key              string
	scroll           *ui.ScrollState
	followSig        *ui.Signal[bool]
	returning        bool
	hasFollowProp    bool
	followPropFn     func() bool
	onFollowChange   func(...any)
	onReturnToBottom func(...any)
}

func (v *virtualListCtrl) setFollow(next bool) {
	if v.followSig.Peek() == next {
		return
	}
	v.followSig.Set(next)
	if v.onFollowChange != nil {
		v.onFollowChange(next)
	}
}

func (v *virtualListCtrl) effectiveFollow() bool {
	if v.hasFollowProp {
		return v.followPropFn()
	}
	return v.followSig.Get()
}

func mountPlumeVirtualList(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-vlist")
	}
	followEnd := p.Bool("followEnd", false)
	hasFollowProp := p.Has("followBottom")
	followPropFn := p.BoolFunc("followBottom", false)
	// 仅在显式开启 followEnd 或初始 followBottom=true 时启用原生 FollowEnd，绝不对 followBottom=false 误启贴底。
	initialFollow := followEnd || (hasFollowProp && ui.Untrack(followPropFn))
	showBack := p.Bool("showBackToBottom", false)
	unreadFn := p.BoolFunc("unread", false)
	showBarOnHover := p.Bool("showBarOnHover", true)
	edgeFadeMode := resolveVirtualListEdgeFade(p, showBack || initialFollow)
	padTop := float32(max(0, p.Float("paddingTop", 0)))
	padBottom := float32(max(0, p.Float("paddingBottom", 0)))
	topInset := float32(max(0, p.Float("topInset", 0)))
	bottomInset := float32(max(0, p.Float("bottomInset", 0)))

	onScroll := p.Callback("onScroll")
	onFollowChange := p.Callback("onFollowChange")
	onReturnToBottom := p.Callback("onReturnToBottom")
	onVisibleRange := p.Callback("onVisibleRange")

	ctrl := &virtualListCtrl{
		key:              key,
		scroll:           ui.NewScrollState(),
		followSig:        ui.NewSignal(initialFollow),
		hasFollowProp:    hasFollowProp,
		followPropFn:     followPropFn,
		onFollowChange:   onFollowChange,
		onReturnToBottom: onReturnToBottom,
	}

	opts := layout.NativeScrollOptions{
		Label:          strings.TrimSpace(p.String("label")),
		FollowEnd:      initialFollow,
		ShowBarOnHover: showBarOnHover,
		TopInset:       topInset,
		BottomInset:    func() float32 { return bottomInset },
		OnScrollEvent: func(ev ui.ScrollEvent) {
			y := ui.Untrack(ctrl.scroll.Y)
			maxY := ui.Untrack(ctrl.scroll.MaxY)
			atBottom := maxY-y <= virtualListFollowSlack
			if ev.DY < 0 {
				ctrl.returning = false
				ctrl.setFollow(false)
			} else if ev.DY > 0 && atBottom {
				ctrl.setFollow(true)
			}
			if onScroll != nil {
				onScroll(virtualListScrollEvent{
					DX:       float64(ev.DX),
					DY:       float64(ev.DY),
					Y:        float64(y),
					MaxY:     float64(maxY),
					AtBottom: atBottom,
				})
			}
		},
		OnUserDrag: func() {
			ctrl.returning = false
			ctrl.setFollow(false)
		},
	}
	var scrollEl ui.Element
	opts.OnScrollElement = func(sc ui.Element) {
		scrollEl = sc
		if padTop > 0 || padBottom > 0 {
			sc.Style(s.Padding(padTop, 0, padBottom, 0))
		}
	}

	frame := ui.Column().Key(key+"-frame").Style(
		s.Width(s.Fill), s.Grow(1), s.Shrink(1), s.MinHeight(0), s.Position(s.Relative),
	)
	p.ApplyStyle(frame)
	frame.Children(func() {
		layout.NativeScroll(key, ctrl.scroll, opts, func() {
			p.MountChildren()
		})
		if edgeFadeMode != "" {
			bottomMode := layout.BottomEdgeFadeDeep
			if edgeFadeMode == "compact" {
				bottomMode = layout.BottomEdgeFadeCompact
			}
			layout.BuildScrollEdgeFades(layout.ScrollEdgeFadeSpec{
				Key:          key,
				ScrollOffset: ctrl.scroll.Y,
				ContentBelow: func() float32 { return max(0, ctrl.scroll.MaxY()-ctrl.scroll.Y()) },
				AtEnd:        func() bool { return ctrl.effectiveFollow() || ctrl.scroll.MaxY()-ctrl.scroll.Y() <= 1 },
				BottomMode:   func() layout.BottomEdgeFadeMode { return bottomMode },
			})
		}
		if showBack {
			mountVirtualListBackToBottom(h, ctrl, unreadFn)
		}
	})

	attachVirtualListWatchers(p, h, ctrl, frame, scrollEl, onVisibleRange)
}

func resolveVirtualListEdgeFade(p tsx.Props, defaultDeep bool) string {
	if p.Has("edgeFade") {
		if raw, ok := p.Any("edgeFade"); ok {
			if b, isBool := raw.(bool); isBool {
				if b {
					return "deep"
				}
				return ""
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(p.String("edgeFade"))) {
	case "none", "off", "false":
		return ""
	case "compact":
		return "compact"
	case "deep", "true":
		return "deep"
	default:
		if defaultDeep {
			return "deep"
		}
		return ""
	}
}

func mountVirtualListBackToBottom(h Hooks, ctrl *virtualListCtrl, unreadFn func() bool) {
	onReturn := func() {
		h.markTrustedInput()
		ctrl.returning = true
		ctrl.setFollow(true)
		if ctrl.onReturnToBottom != nil {
			ctrl.onReturnToBottom()
		}
	}
	if h.BuildBackToBottom != nil && h.BuildBackToBottom(ctrl.key+"-bottom", ctrl.scroll, unreadFn, onReturn) {
		return
	}
	// 无头单测或未装配 shell 回调时使用与主对话一致的圆形浮钮与 420ms 滑行回底。
	pal := theme.Reader()
	away := func() bool { return ctrl.scroll.MaxY()-ctrl.scroll.Y() > virtualListBackToBottomThresh }
	goBottom := func() {
		if h.reducedMotion() {
			ctrl.scroll.ScrollTo(0, math.MaxFloat32)
		} else {
			ctrl.scroll.ScrollTo(0, math.MaxFloat32, ui.Animation{Duration: virtualListReturnGlideDur, Ease: ui.EaseOut})
		}
		onReturn()
	}
	ui.Row().Key(ctrl.key+"-bottom-wrap").Style(
		s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(theme.Space12),
		s.Height(32), s.Justify(s.Center), s.ZIndex(30),
	).PassThrough(true).Children(func() {
		ui.Show(away, func() {
			tip := func() string {
				if unreadFn() {
					return h.messages().ChatScrollNewContent()
				}
				return h.messages().ChatScrollLatest()
			}
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:          ctrl.key + "-bottom",
				Label:        func() string { return h.messages().ChatScrollBottomLabel() },
				Tooltip:      tip,
				Tone:         primitive.ToneBare,
				Width:        32,
				Height:       32,
				CustomRadius: 16,
				Justify:      s.Center,
				OnClick:      goBottom,
				ExtraStyle: []s.Attr{
					s.BorderWidth(1),
					s.Shadow(
						s.BoxShadow{Y: 20, Blur: 25, Spread: -5, Color: s.RGBA(0, 0, 0, 0.05)},
						s.BoxShadow{Y: 8, Blur: 10, Spread: -6, Color: s.RGBA(0, 0, 0, 0.05)},
					),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(s.Background(cur.Float), s.BorderColor(cur.LineSoft), s.Hover(s.BorderColor(cur.Ink.Alpha(0.15))))
					}),
					theme.MotionAttr(motion.Spec{
						Transition: ui.Transition{
							Animation:    ui.Animation{Duration: 200 * time.Millisecond, Ease: motion.EaseOut},
							Colors:       true,
							Opacity:      true,
							Pose:         true,
							ExitDuration: motion.DurationInstant,
							ExitEase:     motion.EaseOut,
						},
						Enter:    s.Of(s.Y(6), s.Opacity(0)),
						Exit:     s.Opacity(0),
						HasEnter: true,
						HasExit:  true,
					}),
				},
				Children: func(button primitive.InteractiveState) {
					ui.Icon(icons.ArrowDown).Style(s.Width(14), s.Height(14), theme.HoverOf(pal), s.TextColor(func() s.Color {
						cur := pal.Get()
						if button.Hovered() {
							return cur.Ink
						}
						return cur.InkMuted
					}))
					ui.Show(unreadFn, func() {
						ui.Box().Style(
							s.Position(s.Absolute), s.Top(5), s.Right(5), s.Width(6), s.Height(6), s.Radius(3),
							s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Accent })),
						).IgnoreInput(true)
					})
				},
			})
		})
	})
}

func attachVirtualListWatchers(
	p tsx.Props,
	h Hooks,
	ctrl *virtualListCtrl,
	frame, scrollEl ui.Element,
	onVisibleRange func(...any),
) {
	// 监视滚动位置：用户回到距底 <= followSlack 时自动恢复跟底；受控 followBottom=false 时不自动切为跟底。
	ui.Watch(func() [2]float32 {
		return [2]float32{ctrl.scroll.Y(), ctrl.scroll.MaxY()}
	}, func(pos, _ [2]float32) {
		gap := pos[1] - pos[0]
		if gap <= 1 {
			ctrl.returning = false
		}
		if ctrl.returning {
			return
		}
		if gap <= virtualListFollowSlack {
			if !ctrl.hasFollowProp || ui.Untrack(ctrl.followPropFn) {
				ctrl.setFollow(true)
			}
		} else if gap > virtualListFollowSlack && !ctrl.hasFollowProp {
			ctrl.setFollow(false)
		}
	})

	if ctrl.hasFollowProp {
		ui.Watch(func() scrollFollowSnap {
			return scrollFollowSnap{
				follow: ctrl.followPropFn(),
				maxY:   ctrl.scroll.MaxY(),
			}
		}, func(cur, _ scrollFollowSnap) {
			if cur.follow && cur.maxY > 0 {
				ctrl.scroll.ScrollTo(0, cur.maxY)
			}
		})
	}

	if p.Has("scrollSeq") {
		seqFn := p.FloatFunc("scrollSeq", 0)
		yFn := p.FloatFunc("scrollToY", 0)
		appliedSeq := 0
		ui.Watch(func() scrollTargetSnap {
			return scrollTargetSnap{
				seq:  int(seqFn()),
				y:    float32(yFn()),
				maxY: ctrl.scroll.MaxY(),
			}
		}, func(cur, _ scrollTargetSnap) {
			if cur.seq <= 0 || cur.seq == appliedSeq {
				return
			}
			target := max(float32(0), cur.y)
			if target > 0 {
				if cur.maxY <= 0 {
					return
				}
				if target > cur.maxY {
					target = cur.maxY
				}
			}
			appliedSeq = cur.seq
			ctrl.returning = false
			ctrl.scroll.ScrollTo(0, target)
		})
	}

	if p.Has("returnToBottomSeq") {
		retSeqFn := p.FloatFunc("returnToBottomSeq", 0)
		appliedRet := 0
		ui.Watch(func() int { return int(retSeqFn()) }, func(seq, _ int) {
			if seq <= 0 || seq == appliedRet {
				return
			}
			appliedRet = seq
			ctrl.returning = true
			ctrl.setFollow(true)
			if h.reducedMotion() {
				ctrl.scroll.ScrollTo(0, math.MaxFloat32)
			} else {
				ctrl.scroll.ScrollTo(0, math.MaxFloat32, ui.Animation{Duration: virtualListReturnGlideDur, Ease: ui.EaseOut})
			}
		})
	}

	if onVisibleRange != nil {
		attachVirtualRangeWatcher(p, ctrl.scroll, frame, scrollEl, onVisibleRange)
	}
}

func attachVirtualRangeWatcher(
	p tsx.Props,
	scroll *ui.ScrollState,
	frame, scrollEl ui.Element,
	onVisibleRange func(...any),
) {
	countFn := p.FloatFunc("itemCount", 0)
	estRowH := float32(p.Float("estimatedRowHeight", 84))
	if estRowH <= 1 {
		estRowH = 84
	}
	overscan := p.Int("overscan", 4)
	if overscan < 0 {
		overscan = 0
	}
	sizeSig := frame.Size()
	if scrollEl.Valid() {
		sizeSig = scrollEl.Size()
	}
	rangeMemo := ui.NewMemo(func() virtualRangeSnap {
		total := int(countFn())
		if total <= 0 {
			return virtualRangeSnap{}
		}
		viewH := sizeSig.Get().Height
		if viewH <= 0 {
			viewH = estRowH * 8
		}
		y := max(float32(0), scroll.Y())
		first := int(y/estRowH) - overscan
		if first < 0 {
			first = 0
		}
		visibleCount := int(math.Ceil(float64(viewH/estRowH))) + overscan*2 + 1
		end := first + visibleCount
		if end > total {
			end = total
		}
		if first > end {
			first = end
		}
		return virtualRangeSnap{
			start:        first,
			end:          end,
			topSpacer:    float32(first) * estRowH,
			bottomSpacer: float32(total-end) * estRowH,
		}
	})
	ui.Watch(rangeMemo.Get, func(cur, _ virtualRangeSnap) {
		onVisibleRange(virtualListRangeEvent{
			Start:        cur.start,
			End:          cur.end,
			TopSpacer:    float64(cur.topSpacer),
			BottomSpacer: float64(cur.bottomSpacer),
		})
	})
}
