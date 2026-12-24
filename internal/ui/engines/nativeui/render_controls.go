// render_controls.go 实现 Slider（基于 MyGo 1.0 原生 ui.SliderBase 信号驱动）与 Button（send 回发 + 响应式已发送锁定与改值自动解锁）。
package nativeui

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type sliderStructKey struct {
	name     string
	minV     float64
	maxV     float64
	step     float64
	disabled bool
}

type btnStyleKey struct {
	sent    bool
	primary bool
}

// renderSlider 基于 MyGo 1.0 原生 ui.SliderBase 实现步进连续滑杆；
// 仅在 name/范围/步进/禁用变化时重建，标签与单位通过 nodeSig 绑定，拖拽 60 帧零重建。
func (r *renderCtx) renderSlider(n *ResolvedNode) {
	controlCursor := theme.ControlCursor()
	pal := r.reader()
	readNode := r.nodeReader(n)
	key := r.nodeKey(n, "slider")
	lblFn := func() string { return propString(readNode().Props, "label", "title") }
	unitFn := func() string { return propString(readNode().Props, "unit") }
	keyFn := func() sliderStructKey {
		cur := readNode()
		minV := propFloat(cur.Props, 0, "min")
		maxV := propFloat(cur.Props, 100, "max")
		if maxV <= minV {
			maxV = minV + 100
		}
		step := propFloat(cur.Props, 1, "step")
		if step <= 0 {
			step = 1
		}
		return sliderStructKey{
			name:     propString(cur.Props, "name", "id"),
			minV:     minV,
			maxV:     maxV,
			step:     step,
			disabled: !r.isInteractive() || propBool(cur.Props, "disabled"),
		}
	}

	wrap := ui.Column().Key(key+"-wrap").Style(s.Width(s.Fill), s.Gap(theme.Space6))
	r.applyEnter(wrap, n)
	wrap.Children(func() {
		ui.DynamicOn(keyFn, func(sk sliderStructKey) {
			initNode := ui.Untrack(readNode)
			recordNodeBuild("slider", initNode.Path)
			def := propFloat(initNode.Props, sk.minV, "default", "value")
			cur := clampStep(toFloat(r.state.EnsureDefault(sk.name, def)), sk.minV, sk.maxV, sk.step)
			valSig := ui.NewSignal(cur)
			if sk.name != "" {
				first := true
				ui.Watch(func() float64 {
					_ = r.state.Rev()
					return clampStep(toFloat(r.state.Value(sk.name)), sk.minV, sk.maxV, sk.step)
				}, func(next, _ float64) {
					if first {
						first = false
						return
					}
					if valSig.Peek() != next {
						valSig.Set(next)
					}
				})
			}

			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Show(func() bool { return lblFn() != "" }, func() {
					ui.Text(lblFn).Style(
						s.FontSize(theme.FontSmall),
						s.FontWeight(theme.WeightMedium),
						s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
					)
				})
				ui.Text(func() string { return formatUnitValue(formatGroupedNumber(valSig.Get(), 0, false), unitFn()) }).Style(
					s.FontSize(theme.FontSmall), s.FontFeatures("tnum"),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })),
				)
			})

			trackAttrs := []s.Attr{s.Width(s.Fill), s.Height(24), s.Padding(0, theme.Space8)}
			if sk.disabled {
				trackAttrs = append(trackAttrs, s.Opacity(0.45))
			} else {
				trackAttrs = append(trackAttrs, s.Cursor(controlCursor))
			}

			track := ui.SliderBase(valSig, sk.minV, sk.maxV, ui.SliderOptions{Step: sk.step}).
				Key(key + "-track").Style(trackAttrs...).Label(lblFn).Disabled(sk.disabled)
			ctrl := form.AttachSliderInteraction(track, form.SliderInteractionConfig{
				Value:      valSig,
				Min:        sk.minV,
				Max:        sk.maxV,
				Step:       sk.step,
				InsetLeft:  theme.Space8,
				InsetRight: theme.Space8,
				Disabled:   sk.disabled,
				OnPreview: func(v float64) {
					next := clampStep(v, sk.minV, sk.maxV, sk.step)
					r.state.SetValue(sk.name, next)
				},
				OnCommit: func(v float64) {
					next := clampStep(v, sk.minV, sk.maxV, sk.step)
					r.state.SetValue(sk.name, next)
					r.persist()
				},
			})
			theme.RepaintOn(track, pal)
			track.Draw(func(painter *ui.Painter, rect ui.Rect) {
				curPal := pal.Peek()
				ratio := ctrl.VisualRatio()
				rtl := ctrl.IsRTL()
				tx, tw, cy := rect.X+theme.Space8, max(float32(1), rect.W-theme.Space16), rect.Y+rect.H/2
				painter.Fill(ui.Rect{X: tx, Y: cy - 2, W: tw, H: 4}, curPal.Line, 2)
				if rtl {
					fillW := tw * ratio
					painter.Fill(ui.Rect{X: tx + tw - fillW, Y: cy - 2, W: fillW, H: 4}, curPal.Accent, 2)
					cx := tx + tw*(1-ratio)
					form.DrawWhiteKnob(painter, ui.Rect{X: cx - 7, Y: cy - 7, W: 14, H: 14}, 7, curPal.DarkMix)
					return
				}
				painter.Fill(ui.Rect{X: tx, Y: cy - 2, W: tw * ratio, H: 4}, curPal.Accent, 2)
				cx := tx + tw*ratio
				form.DrawWhiteKnob(painter, ui.Rect{X: cx - 7, Y: cy - 7, W: 14, H: 14}, 7, curPal.DarkMix)
			})
		})
	})
}

func clampStep(val, minV, maxV, step float64) float64 {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		val = minV
	}
	val = max(minV, min(maxV, val))
	if step > 0 && !math.IsNaN(step) && !math.IsInf(step, 0) {
		val = math.Round((minV+math.Round((val-minV)/step)*step)*1e6) / 1e6
		val = max(minV, min(maxV, val))
	}
	return val
}

func (r *renderCtx) renderButton(n *ResolvedNode) {
	pal := r.reader()
	readNode := r.nodeReader(n)
	lblFn := func() string {
		cur := readNode()
		if lbl := propString(cur.Props, "label", "text"); lbl != "" {
			return lbl
		}
		if cur.Text != "" {
			return cur.Text
		}
		return r.labels.Send
	}
	initLbl := ui.Untrack(lblFn)
	initSend := propString(n.Props, "send")
	key := r.nodeKey(n, "btn")
	btnID := propString(n.Props, "id", "name")
	if btnID == "" {
		btnID = fmt.Sprintf("%s:%s", initLbl, initSend)
		if n.Path != "" {
			btnID += "@" + n.Path
		}
	} else if n.EachPath != "" {
		btnID += "@" + n.EachPath
	}

	sentMemo := ui.NewMemo(func() bool {
		cur := readNode()
		if strings.TrimSpace(propString(cur.Props, "send")) == "" {
			return false
		}
		_ = r.state.Rev()
		return r.state.IsButtonSent(btnID)
	})
	disabledFn := func() bool {
		cur := readNode()
		hasSend := strings.TrimSpace(propString(cur.Props, "send")) != ""
		hasDo := strings.TrimSpace(propString(cur.Props, "do")) != ""
		nodeDis := propBool(cur.Props, "disabled")
		if hasSend {
			return !r.canSend() || nodeDis || sentMemo.Get()
		}
		if hasDo {
			return !r.isInteractive() || nodeDis
		}
		return true
	}

	btnKeyFn := func() btnStyleKey {
		return btnStyleKey{
			sent:    sentMemo.Get(),
			primary: propBool(readNode().Props, "primary"),
		}
	}
	wrap := ui.Box().Key(key + "-wrap")
	r.applyEnter(wrap, n)
	wrap.Children(func() {
		ui.DynamicOn(btnKeyFn, func(bk btnStyleKey) {
			initCur := ui.Untrack(readNode)
			recordNodeBuild("button", initCur.Path)
			tone := action.ToneOutline
			if bk.primary {
				tone = action.TonePrimary
			}
			var ic *ui.SVG
			if bk.sent {
				tone = action.ToneSoft
				ic = icons.Check
			}
			displayLabel := func() string {
				if bk.sent {
					return r.labels.Sent
				}
				return lblFn()
			}
			onClick := func() {
				if ui.Untrack(disabledFn) {
					return
				}
				cur := ui.Untrack(readNode)
				doScript := strings.TrimSpace(propString(cur.Props, "do"))
				sendTpl := strings.TrimSpace(propString(cur.Props, "send"))
				if doScript != "" {
					changed, err := ExecuteAction(doScript, r.state, cur.DataScope, cur.LocalScope, cur.CalcScope)
					if err != nil {
						return
					}
					if changed {
						r.persist()
						if sendTpl != "" && r.live != nil {
							// 先复用缓存 AST 刷新节点 CalcScope，确保随后 send 读取到最新派生值。
							r.live.apply(r.live.lastSrc, r.live.lastOpen, true)
							cur = ui.Untrack(readNode)
						}
					}
				}
				if sendTpl == "" || r.opts.OnSend == nil {
					return
				}
				merged := r.state.MergedValues()
				evalScope := make(map[string]any, len(cur.DataScope)+len(merged)+len(cur.LocalScope)+len(cur.CalcScope))
				for k, v := range cur.DataScope {
					evalScope[k] = v
				}
				for k, v := range merged {
					evalScope[k] = v
				}
				for k, v := range cur.CalcScope {
					evalScope[k] = v
				}
				for k, v := range cur.LocalScope {
					evalScope[k] = v
				}
				disp, model := buildSendPayloadWithScope(sendTpl, ui.Untrack(lblFn), evalScope, merged)
				if disp == "" {
					return
				}
				if !r.opts.OnSend(disp, model) {
					return
				}
				r.state.MarkButtonSent(btnID)
				r.persist()
			}
			// 深色下 ToneOutline 默认 p.Line 对比度过低，仅非禁用深色态增强边框；浅色与其它色调保持原样。
			if tone == action.ToneOutline {
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:      key,
					Label:    displayLabel,
					Tone:     primitive.ToneOutline,
					Radius:   primitive.RadiusBtn,
					Height:   theme.HeightMD,
					Padding:  s.Padding(0, theme.Space10),
					Align:    s.Center,
					Justify:  s.Center,
					Disabled: disabledFn,
					ExtraStyle: []s.Attr{
						theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							if cur.DarkMix <= 0 {
								return s.Of()
							}
							return s.When(func() bool { return !disabledFn() },
								s.BorderColor(cur.Ink.Alpha(0.22)),
								s.Hover(s.BorderColor(cur.Ink.Alpha(0.32))),
							)
						}),
					},
					OnClick: onClick,
					Children: func(primitive.InteractiveState) {
						ui.Text(displayLabel).Style(
							s.FontSize(theme.FontSmall),
							s.FontWeight(theme.WeightRegular),
							s.SingleLine(true),
						)
					},
				})
				return
			}
			action.Button(action.ButtonSpec{
				Key:      key,
				Label:    displayLabel,
				Icon:     ic,
				Tone:     tone,
				Size:     action.SizeMD,
				Disabled: disabledFn,
				OnClick:  onClick,
			})
		})
	})
}
