// back_to_bottom.go 提供主对话与插件消息流共用的平滑回底控制、「回到底部」圆形浮钮与待处理内联请求回跳胶囊。
package viewport

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// ReturnToBottom 清理残余垫底留白与回合锚定，并按减弱动效设置平滑滑行或瞬切回到底部。
func ReturnToBottom(vp *statetranscript.TranscriptViewport, now time.Time, reduced bool) {
	if vp == nil {
		return
	}
	scrollSt := kit.EnsureScroll(&vp.ScrollState)
	vp.Slack = 0
	vp.HoldUntil = time.Time{}
	vp.SlackHoldUntil = time.Time{}
	vp.ClearTurnAnchor()
	if reduced || (vp.ListEl != nil && vp.ListEl.AtEnd()) || scrollSt.MaxY()-scrollSt.Y() <= 1 {
		vp.Returning = false
		if vp.ListEl != nil {
			vp.ListEl.ScrollToEnd()
		}
		return
	}
	vp.Returning = true
	vp.ReturnEndAt = now.Add(anim.ReturnGlideDuration)
	vp.ReturnGoal = scrollSt.MaxY()
	scrollSt.ScrollTo(0, math.MaxFloat32, ui.Animation{Duration: anim.ReturnGlideDuration, Ease: ui.EaseOut})
}

// SyncReturnToBottom 在回底滑行期间随列表总高增长动态修正终点，并在抵达底端时收敛退出 Returning 态。
func SyncReturnToBottom(vp *statetranscript.TranscriptViewport, now time.Time) {
	if vp == nil || !vp.Returning {
		return
	}
	scrollSt := kit.EnsureScroll(&vp.ScrollState)
	if !scrollSt.Scrolling() {
		if vp.ListEl != nil && (!now.Before(vp.ReturnEndAt) || vp.ListEl.AtEnd()) {
			vp.ListEl.ScrollToEnd()
		}
		vp.Returning = false
		return
	}
	if maxY := scrollSt.MaxY(); math.Abs(float64(maxY-vp.ReturnGoal)) > 1 {
		if rem := vp.ReturnEndAt.Sub(now); rem > 16*time.Millisecond {
			vp.ReturnGoal = maxY
			scrollSt.ScrollTo(0, math.MaxFloat32, ui.Animation{Duration: rem, Ease: ui.EaseOut})
		}
	}
}

// BackToLatestSpec 描述主对话底部回最新按钮与待处理内联请求回跳胶囊所需的视口与请求态读取器。
type BackToLatestSpec struct {
	App               *state.App
	Pane              *pane.ChatPane
	Viewport          *statetranscript.TranscriptViewport
	ListEl            *ui.ListElement[statetranscript.TranscriptItem, string]
	ReadContentBelow  func() float32
	ReadHasLater      func() bool
	BumpWindow        func()
	Reduced           func() bool
	ReadMsgs          func() locales.Messages
	Palette           ui.Reader[theme.Palette]
	ReadDockW         func() float32
	Bottom            s.Attr
	HasFloatingBanner func() bool
	HasInlineRequest  func() bool
	AwayPillLabel     func(locales.Messages) string
}

// BuildBackToLatestButton 在主对话离底超过阈值时挂载「回到底部」圆形浮钮，或在存在滚出视口的内联请求卡时切换为暖琥珀回跳胶囊。
func BuildBackToLatestButton(spec BackToLatestSpec) {
	const inlineRequestAwayThreshold float32 = 72
	c := ui.Current()
	cp := spec.Pane
	vp := spec.Viewport
	boundSID := paneSessionID(cp, nil)
	modeMemo := ui.NewMemo(func() uint8 {
		_, _ = spec.App.WatchApprovalsRev(), spec.App.WatchStageNav()
		if paneSessionID(cp, nil) != boundSID {
			return 0
		}
		if spec.HasFloatingBanner != nil && spec.HasFloatingBanner() {
			return 0
		}
		// 因为 vp.Returning 与 TurnAnchor 标志非响应式信号，须先订阅 readHasLater 与滚动状态再早退，否则回底后按钮永久失活。
		hasLater := spec.ReadHasLater()
		atEnd := spec.ListEl.AtEnd()
		below := spec.ReadContentBelow()
		if vp.Returning || vp.TurnAnchor.PendingScroll || vp.TurnAnchor.Gliding {
			return 0
		}
		if spec.HasInlineRequest != nil && spec.HasInlineRequest() && (hasLater || (!atEnd && below > inlineRequestAwayThreshold)) {
			return 2
		}
		if hasLater || (!atEnd && below > BackToLatestThreshold) {
			return 1
		}
		return 0
	})
	goToLatest := func(focusInline bool) {
		if ui.Untrack(spec.ReadHasLater) {
			vp.ResetToLatest()
		} else {
			vp.SetUnreadWhileAway(0)
			vp.PendingJumpMsgID = 0
			vp.PendingAnchorKey = ""
			vp.Window.Latest()
			now := time.Now()
			if c != nil {
				now = c.Now()
			}
			ReturnToBottom(vp, now, ui.Untrack(spec.Reduced))
		}
		spec.BumpWindow()
		if focusInline && cp != nil {
			focusInlineRequestCard(c, cp)
		}
	}
	ui.Row().Key(paneScopedKey(cp, "scroll-bottom-wrap")).Style(
		s.Position(s.Absolute),
		s.Left(0),
		s.Right(func() s.Length { return s.Px(SafeDockWidth(spec.ReadDockW)) }),
		spec.Bottom,
		s.Height(34),
		s.Justify(s.Center),
		s.ZIndex(30),
	).PassThrough(true).Children(func() {
		ui.DynamicOn(modeMemo.Get, func(mode uint8) {
			switch mode {
			case 2:
				labelFn := func() string {
					return spec.AwayPillLabel(spec.ReadMsgs())
				}
				inlineRequestAwayPill(paneScopedKey(cp, "scroll-away-pill"), spec.Palette, labelFn, func() { goToLatest(true) })
			case 1:
				hasUnread := func() bool {
					return vp.WatchUnreadWhileAway() > 0
				}
				running := func() bool {
					_ = spec.App.SessionSignal(boundSID).WatchRunning()
					return spec.App.IsRunning(boundSID)
				}
				backToBottomButton(paneScopedKey(cp, "scroll-bottom"), spec.Palette, spec.ReadMsgs, hasUnread, running, func() { goToLatest(false) })
			}
		})
	})
}

func focusInlineRequestCard(c *ui.Context, cp *pane.ChatPane) {
	if cp.InlineRequestHandle.Valid() {
		if c != nil {
			c.Post(func() {
				if cp.InlineRequestHandle.Valid() {
					cp.InlineRequestHandle.Focus(ui.FocusOptions{FocusVisible: true})
				}
			})
		}
		return
	}
	cp.PendingFocusInlineRequest = true
}

func inlineRequestAwayPill(key string, pal ui.Reader[theme.Palette], labelFn func() string, onClick func()) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:          key,
		Label:        labelFn,
		Tooltip:      labelFn,
		Tone:         primitive.ToneBare,
		Height:       34,
		CustomRadius: 17,
		Padding:      s.Padding(0, 12, 0, 13),
		Gap:          7,
		Justify:      s.Center,
		OnClick:      onClick,
		ExtraStyle: []s.Attr{
			s.BorderWidth(1),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Background(cur.Float),
					s.BorderColor(cur.Warning.Alpha(theme.Lerp(0.42, 0.52, cur.DarkMix))),
					s.Hover(s.BorderColor(cur.Warning)),
					s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Spread: -3, Color: s.RGBA(0, 0, 0, theme.Lerp(0.12, 0.44, cur.DarkMix))}),
				)
			}),
			theme.MotionAttr(anim.BackToLatestTransition()),
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Box().Style(
				s.Width(7), s.Height(7), s.Radius(99), s.NoShrink(true),
				s.Background(s.Palette.Warning),
			)
			ui.Text(labelFn).Style(
				s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
				s.TextColor(s.Palette.Text),
			)
			ui.Icon(icons.ArrowDown).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
		},
	})
}

func backToBottomButton(key string, pal ui.Reader[theme.Palette], readMsgs func() locales.Messages, hasUnread, running func() bool, onClick func()) {
	tip := func() string {
		if running() {
			return readMsgs().ChatScrollRunning()
		}
		if hasUnread() {
			return readMsgs().ChatScrollNewContent()
		}
		return readMsgs().ChatScrollLatest()
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:          key,
		Label:        func() string { return readMsgs().ChatScrollBottomLabel() },
		Tooltip:      tip,
		Tone:         primitive.ToneBare,
		Width:        32,
		Height:       32,
		CustomRadius: 16,
		Justify:      s.Center,
		OnClick:      onClick,
		ExtraStyle: []s.Attr{
			s.BorderWidth(1),
			s.Shadow(s.BoxShadow{Y: 20, Blur: 25, Spread: -5, Color: s.RGBA(0, 0, 0, 0.05)}, s.BoxShadow{Y: 8, Blur: 10, Spread: -6, Color: s.RGBA(0, 0, 0, 0.05)}),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.Background(cur.Float), s.Hover(s.BorderColor(cur.Ink.Alpha(0.15))))
			}),
			s.BorderColor(func() s.Color {
				cur := pal.Get()
				if running() {
					return cur.Accent.Alpha(theme.Lerp(0.38, 0.50, cur.DarkMix))
				}
				return cur.LineSoft
			}),
			theme.MotionAttr(anim.BackToLatestTransition()),
		},
		Children: func(button primitive.InteractiveState) {
			anim.DrawFlowArrow(anim.FlowArrowSpec{
				Size: 14, Running: running, Hovered: button.Hovered,
				Dots:  func(cur theme.Palette) s.Color { return cur.Accent },
				Arrow: func(cur theme.Palette) s.Color { return cur.InkMuted },
				Hover: func(cur theme.Palette) s.Color { return cur.Ink },
			})
			// 执行中三点已经说明下面还有新内容，不再叠未读小点。
			ui.Show(func() bool { return hasUnread() && !running() }, func() {
				ui.Box().Style(s.Position(s.Absolute), s.Top(5), s.Right(5), s.Width(6), s.Height(6), s.Radius(3), s.Background(palAccent(pal))).IgnoreInput(true)
			})
		},
	})
}

// BuildBackToBottom 给插件原生视图的消息流渲染与主对话同款的「回到底部」浮钮：贴在父节点底部居中，
// 离底超过主对话同样的距离才出现；点按后用主对话同样的滑行回到底部（减少动效时直接到底），再调用 onReturn。
func BuildBackToBottom(a *state.App, key string, scroll *ui.ScrollState, unread func() bool, onReturn func()) {
	if scroll == nil {
		return
	}
	if unread == nil {
		unread = func() bool { return false }
	}
	c := ui.Current()
	readMsgs := func() locales.Messages {
		if c != nil {
			return locales.In(c.Locale())
		}
		return locales.In("")
	}
	away := func() bool { return scroll.MaxY()-scroll.Y() > BackToLatestThreshold }
	goBottom := func() {
		if a != nil && a.ReduceMotion() {
			scroll.ScrollTo(0, math.MaxFloat32)
		} else {
			scroll.ScrollTo(0, math.MaxFloat32, ui.Animation{Duration: anim.ReturnGlideDuration, Ease: ui.EaseOut})
		}
		if onReturn != nil {
			onReturn()
		}
	}
	ui.Row().Key(key+"-wrap").Style(
		s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(theme.Space12), s.Height(32), s.Justify(s.Center), s.ZIndex(30),
	).PassThrough(true).Children(func() {
		ui.Show(away, func() {
			backToBottomButton(key, theme.Reader(), readMsgs, unread, func() bool { return false }, goBottom)
		})
	})
}
