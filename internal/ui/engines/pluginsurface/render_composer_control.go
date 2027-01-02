// render_composer_control.go 实现 composer_item 的富交互形态（常规图标、实心圆形 4 柱实时声波与加载圆环上方提示胶囊）。
package pluginsurface

import (
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

// BuildReplyActionsForTarget 按会话与单条回复目标标识渲染 reply_action 轻槽位；
// 命中 ReplyAction.ActiveTarget 的消息将原位切换为激活态图标/提示，并在点击时将 targetID 透传至 ActionEvent.Target。
func (st *State) BuildReplyActionsForTarget(sessionID, targetID string) bool {
	if st == nil {
		return false
	}
	fetch := func() []Surface {
		cur := st.slotSurfacesForSession(uischema.SlotReplyAction, sessionID)
		return visibleSlotSurfaces(uischema.SlotReplyAction, cur, nil)
	}
	has := len(fetch()) > 0
	scopeKey := "slot:" + string(uischema.SlotReplyAction) + "\x00" + sessionID
	st.mountScopedSurfaceList(scopeKey, fetch, func(children func()) {
		ui.Row().Key("pslot-reply_action-"+targetID).Style(s.Wrap(true), s.Align(s.Center), s.Gap(action.ActionRowReplyGap)).Children(children)
	}, func(ms *mountedSurface) { st.buildInlineSurfaceReactiveForTargetInSession(ms, sessionID, targetID) })
	return has
}

// ReplyHighlightSnapshot 描述当前会话激活的回复实时高亮状态与归属表面信息，供 Markdown 正文渲染与拖拽跳转消费。
type ReplyHighlightSnapshot struct {
	Surface      Surface
	ActiveTarget string
	Highlight    uischema.ReplyHighlightSpec
}

// ActiveReplyHighlight 查询指定会话当前激活的回复实时高亮快照（无订阅；请配合 ReplyHighlightRev() 响应式订阅）。
func (st *State) ActiveReplyHighlight(sessionID string) (ReplyHighlightSnapshot, bool) {
	if st == nil {
		return ReplyHighlightSnapshot{}, false
	}
	sid := strings.TrimSpace(sessionID)
	for _, surf := range st.slotSurfacesForSession(uischema.SlotReplyAction, sid) {
		if isHiddenSlotSurface(uischema.SlotReplyAction, surf) {
			continue
		}
		ra := surf.Document.ReplyAction
		if ra == nil || ra.Highlight == nil {
			continue
		}
		hl := ra.Highlight
		// 若高亮显式绑定了会话 ID，严格隔离避免分屏双窗格串亮其他会话。
		if hl.SessionID != "" && sid != "" && hl.SessionID != sid {
			continue
		}
		return ReplyHighlightSnapshot{
			Surface:      surf,
			ActiveTarget: ra.ActiveTarget,
			Highlight:    *hl.Clone(),
		}, true
	}
	return ReplyHighlightSnapshot{}, false
}

// SubmitReplyHighlightSeek 经宿主一次性真实手势签发，向当前会话激活朗读高亮的插件提交拖拽跳转锚点动作。
func (st *State) SubmitReplyHighlightSeek(sessionID, anchorID string) error {
	snap, ok := st.ActiveReplyHighlight(sessionID)
	if !ok {
		return nil
	}
	aid := strings.TrimSpace(anchorID)
	if aid == "" {
		return nil
	}
	seekTarget := "seek:" + aid
	if snap.ActiveTarget != "" {
		seekTarget = "seek:" + snap.ActiveTarget + ":" + aid
	}
	return st.SubmitActionForRevisionTargetInSession(snap.Surface, "reply-seek", snap.Surface.Document.ID, seekTarget, sessionID)
}

// HasActiveReplyActionForTarget 响应式判断当前会话指定消息 targetID 是否命中任何要求保持底栏可见的激活态 reply_action。
func (st *State) HasActiveReplyActionForTarget(sessionID, targetID string) bool {
	if st == nil || targetID == "" {
		return false
	}
	_ = st.Rev()
	for _, surf := range st.slotSurfacesForSession(uischema.SlotReplyAction, sessionID) {
		if isHiddenSlotSurface(uischema.SlotReplyAction, surf) {
			continue
		}
		ra := surf.Document.ReplyAction
		if ra != nil && ra.KeepVisibleWhenActive && ra.ActiveTarget == targetID {
			return true
		}
	}
	return false
}

const (
	composerControlSize  float32 = 28
	composerControlFPS   float32 = 30
	composerSpinnerSteps         = 24
)

func composerControlModeOf(doc uischema.Document) uischema.ComposerControlMode {
	if doc.ComposerControl == nil || doc.ComposerControl.Mode == "" {
		return uischema.ComposerModeIcon
	}
	return doc.ComposerControl.Mode
}

func composerControlStatusHintOf(doc uischema.Document) string {
	if doc.ComposerControl == nil {
		return ""
	}
	return strings.TrimSpace(doc.ComposerControl.StatusHint)
}

func composerControlLevelOf(doc uischema.Document) float64 {
	if doc.ComposerControl == nil {
		return 0
	}
	v := doc.ComposerControl.Level
	if math.IsNaN(v) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func composerControlToneOf(doc uischema.Document) uischema.Tone {
	if doc.ComposerControl != nil && doc.ComposerControl.Tone != "" {
		return doc.ComposerControl.Tone
	}
	return uischema.ToneDanger
}

func composerControlCircleColor(cur theme.Palette, tone uischema.Tone) (bg, fg s.Color) {
	switch tone {
	case uischema.ToneInfo:
		return cur.Accent, theme.ReadableInk(cur.Accent, cur.OnAccent)
	case uischema.ToneSuccess:
		return cur.Ok, theme.ReadableInk(cur.Ok, cur.OnAccent)
	case uischema.ToneWarning:
		return cur.Warning, theme.ReadableInk(cur.Warning, cur.OnAccent)
	default:
		// 录音态实心圆在亮/暗双主题均压沉为高对比暗红底 + 纯白 4 柱声波，避免深色高亮珊瑚红导致 ReadableInk 误切黑点。
		bg = cur.Danger.Mix(s.RGB(0, 0, 0), theme.Lerp(0.10, 0.28, cur.DarkMix))
		return bg, s.RGB(255, 255, 255)
	}
}

func (st *State) renderComposerControlButtonReactive(keyPrefix string, ms *mountedSurface, sessionID string) {
	r := theme.Reader()
	readRed := theme.ReducedOf(r)
	guard := newActionPressGuard()
	actionIDFn := func() string { return ms.surfPeek().Document.ID }
	disabledFn := func() bool { return ms.surf().Document.Disabled }
	tipFn := func() string { return st.inlineTooltip(ms.surf()) }
	lblFn := func() string {
		surf := ms.surf()
		if lbl := strings.TrimSpace(st.inlineTooltip(surf)); lbl != "" {
			return lbl
		}
		return surf.Document.ID
	}
	modeMemo := ui.NewMemo(func() uischema.ComposerControlMode {
		return composerControlModeOf(ms.surf().Document)
	})
	toneMemo := ui.NewMemo(func() uischema.Tone {
		return composerControlToneOf(ms.surf().Document)
	})
	iconMemo := ui.NewMemo(func() string {
		return strings.ToLower(strings.TrimSpace(ms.surf().Document.Icon))
	})
	hintMemo := ui.NewMemo(func() string {
		return composerControlStatusHintOf(ms.surf().Document)
	})

	wrap := ui.Box().Key(keyPrefix+"-ctl-wrap").Style(
		s.Position(s.Relative),
		s.Width(composerControlSize),
		s.Height(composerControlSize),
		s.NoShrink(true),
		s.Align(s.Center),
		s.Justify(s.Center),
	)
	wrap.Children(func() {
		// 上方浮出状态胶囊（例如语音停止收尾时的「正在完成...」），采用绝对定位加 MaxContent 固有宽，
		// 避免继承 28px 父按钮宽度约束而坍缩裁切文字，且不扰动输入框底栏排版。
		ui.Show(func() bool { return hintMemo.Get() != "" }, func() {
			ui.Box().Key(keyPrefix+"-ctl-hint").IgnoreInput(true).Style(
				s.Position(s.Absolute),
				s.Bottom(composerControlSize+8),
				s.Right(0),
				s.Width(s.MaxContent),
				s.Padding(5, 10),
				s.BorderWidth(1),
				s.ZIndex(30),
				s.NoShrink(true),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Radius(cur.RBtn+2),
						s.Background(cur.Elevated),
						s.BorderColor(cur.Line),
						s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: cur.Ink.Alpha(theme.Lerp(0.10, 0.34, cur.DarkMix))}),
					)
				}),
			).Children(func() {
				ui.Text(hintMemo.Get).Style(
					s.FontSize(theme.FontLabel),
					s.FontWeight(theme.WeightMedium),
					s.TextColor(s.Palette.Text),
					s.SingleLine(true),
				)
			})
		})

		ui.DynamicOn(modeMemo.Get, func(mode uischema.ComposerControlMode) {
			switch mode {
			case uischema.ComposerModeMeterCircle:
				el := primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:          keyPrefix + "-meter-btn",
					Label:        lblFn,
					Tooltip:      tipFn,
					Tone:         primitive.ToneBare,
					CustomRadius: composerControlSize / 2,
					Width:        composerControlSize,
					Height:       composerControlSize,
					ShrinkZero:   true,
					Align:        s.Center,
					Justify:      s.Center,
					PressScale:   theme.PressScaleDown,
					Disabled:     disabledFn,
					ExtraStyle: []s.Attr{
						theme.StyleOf(r, func(cur theme.Palette) s.Attr {
							bg, fg := composerControlCircleColor(cur, toneMemo.Get())
							return s.Of(
								s.Background(bg),
								s.TextColor(fg),
								s.Hover(s.Background(bg.Alpha(0.90))),
								s.Pressed(s.Background(bg.Alpha(0.82))),
							)
						}),
					},
					OnClick: func() { guard.submitMeterControlClick(ms, actionIDFn, sessionID) },
					Children: func(primitive.InteractiveState) {
						renderVoiceMeterBars(keyPrefix+"-bars", ms, r, readRed)
					},
				})
				guard.attachPress(el, ms, actionIDFn)
				bindDisplayedSurface(el, ms)

			case uischema.ComposerModeSpinner:
				el := primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:          keyPrefix + "-spin-btn",
					Label:        lblFn,
					Tooltip:      tipFn,
					Tone:         primitive.ToneBare,
					CustomRadius: composerControlSize / 2,
					Width:        composerControlSize,
					Height:       composerControlSize,
					ShrinkZero:   true,
					Align:        s.Center,
					Justify:      s.Center,
					Disabled:     disabledFn,
					OnClick:      func() { guard.submitClickTargetInSession(ms, actionIDFn, "", sessionID) },
					Children: func(primitive.InteractiveState) {
						renderComposerSpinnerRing(keyPrefix+"-spin", r, readRed)
					},
				})
				guard.attachPress(el, ms, actionIDFn)
				bindDisplayedSurface(el, ms)

			default:
				el := primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:          keyPrefix + "-icon-btn",
					Label:        lblFn,
					Tooltip:      tipFn,
					Tone:         primitive.ToneSubtle,
					CustomRadius: composerControlSize / 2,
					Width:        composerControlSize,
					Height:       composerControlSize,
					ShrinkZero:   true,
					Align:        s.Center,
					Justify:      s.Center,
					PressScale:   theme.PressScaleDown,
					Disabled:     disabledFn,
					ExtraStyle: []s.Attr{
						s.Dynamic(func() s.Attr {
							if disabledFn() {
								return s.Opacity(0.45)
							}
							return s.Of()
						}),
					},
					OnClick: func() { guard.submitClickTargetInSession(ms, actionIDFn, "", sessionID) },
					Children: func(primitive.InteractiveState) {
						renderAnimatedReactiveIcon(keyPrefix+"-icon-anim", iconMemo, 15)
					},
				})
				guard.attachPress(el, ms, actionIDFn)
				bindDisplayedSurface(el, ms)
			}
		})
	})
}

func renderVoiceMeterBars(key string, ms *mountedSurface, r ui.Reader[theme.Palette], readRed func() bool) {
	var smoothLevel float64
	canvas := ui.Box().Key(key).Style(s.Width(16), s.Height(16), s.NoShrink(true)).Draw(func(p *ui.Painter, rect ui.Rect) {
		cur := r.Peek()
		doc := ms.surfPeek().Document
		_, fg := composerControlCircleColor(cur, composerControlToneOf(doc))
		target := composerControlLevelOf(doc)
		reduced := p.ReduceMotion() || (readRed != nil && ui.Untrack(readRed))
		if reduced {
			smoothLevel = target
		} else {
			// 快速响应人声抬升，略缓回落，避免波形抖动刺眼。
			alpha := 0.38
			if target < smoothLevel {
				alpha = 0.22
			}
			smoothLevel += (target - smoothLevel) * alpha
		}

		// 将麦克风低 RMS 做柔和开方放大，静音时收敛为 4 个白色圆点，发声时驱动 4 根不等高竖条流畅跳动。
		energy := math.Pow(smoothLevel, 0.56)
		if energy > 1 {
			energy = 1
		}
		sec := float64(p.Now().UnixNano()) / 1e9

		const barW float32 = 2.0
		const gap float32 = 1.8
		totalW := 4*barW + 3*gap
		startX := rect.X + (rect.W-totalW)/2
		centerY := rect.Y + rect.H/2
		scales := [4]float64{0.66, 1.00, 0.92, 0.68}
		phases := [4]float64{0.0, 1.15, 2.30, 3.45}

		for i := 0; i < 4; i++ {
			wave := 0.5
			if !reduced {
				wave = 0.5 + 0.5*math.Sin(sec*9.4+phases[i])
			}
			minH := float64(barW)
			maxH := 13.0 * scales[i]
			h := minH
			if energy > 0.04 {
				h = minH + (maxH-minH)*(0.12*wave+0.88*energy*(0.62+0.38*wave))
			}
			if h < minH {
				h = minH
			}
			if h > float64(rect.H-2) {
				h = float64(rect.H - 2)
			}
			hf := float32(h)
			bx := startX + float32(i)*(barW+gap)
			p.Fill(ui.Rect{X: bx, Y: centerY - hf/2, W: barW, H: hf}, fg, barW/2)
		}
		if !reduced {
			p.AnimationFrameRate(composerControlFPS)
		}
	})
	theme.RepaintOn(canvas, r)
	// 减动效态未申请动画帧，Level 变化时显式触发一次重绘即可实时反映音量。
	first := true
	ui.Watch(func() float64 { return composerControlLevelOf(ms.surf().Document) }, func(_, _ float64) {
		if first {
			first = false
			return
		}
		if canvas.Valid() {
			canvas.Repaint()
		}
	})
}

func renderComposerSpinnerRing(key string, r ui.Reader[theme.Palette], readRed func() bool) {
	canvas := ui.Box().Key(key).Style(s.Width(16), s.Height(16), s.NoShrink(true)).Draw(func(p *ui.Painter, rect ui.Rect) {
		cur := r.Peek()
		reduced := p.ReduceMotion() || (readRed != nil && ui.Untrack(readRed))
		cx := rect.X + rect.W/2
		cy := rect.Y + rect.H/2
		radius := float64(min(rect.W, rect.H))/2 - 1.5
		if radius < 3 {
			radius = 3
		}
		startAngle := -math.Pi / 2
		if !reduced {
			sec := float64(p.Now().UnixNano()) / 1e9
			startAngle += sec * 2 * math.Pi * 1.15
		}
		sweep := 1.45 * math.Pi
		pts := make([][2]float32, composerSpinnerSteps+1)
		for i := 0; i <= composerSpinnerSteps; i++ {
			a := startAngle + sweep*float64(i)/float64(composerSpinnerSteps)
			pts[i] = [2]float32{
				cx + float32(radius*math.Cos(a)),
				cy + float32(radius*math.Sin(a)),
			}
		}
		p.StrokePolyline(pts, 1.75, cur.InkMuted)
		if !reduced {
			p.AnimationFrameRate(composerControlFPS)
		}
	})
	theme.RepaintOn(canvas, r)
}
