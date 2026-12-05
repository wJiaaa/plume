// render_controls.go 实现 Slider（严格遵循 MyGo 拖拽 !held + PressCanceled 清态契约）与 Button（send 回发 + 发完标已发送并改值解锁）。
package nativeui

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// renderSlider 实现连续滑杆，严格遵守 MyGo 拖拽契约：累计位移 + 每帧校验 Bounds + !held 与 PressCanceled 必经清态。
func (r *renderCtx) renderSlider(c *ui.Context, n *ResolvedNode) {
	p := r.p
	name := propString(n.Props, "name", "id")
	lbl := propString(n.Props, "label", "title")
	unit := propString(n.Props, "unit")
	minV := propFloat(n.Props, 0, "min")
	maxV := propFloat(n.Props, 100, "max")
	if maxV <= minV {
		maxV = minV + 100
	}
	step := propFloat(n.Props, 1, "step")
	if step <= 0 {
		step = 1
	}
	def := propFloat(n.Props, minV, "default", "value")
	cur := clampStep(toFloat(r.state.EnsureDefault(name, def)), minV, maxV, step)
	disabled := !r.opts.Interactive || propBool(n.Props, "disabled")
	key := r.nextKey("slider")

	ui.Column(c.Key(key + "-wrap")).FillWidth().Gap(theme.Space6).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			if lbl != "" {
				ui.Text(c, lbl).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.InkMuted)
			}
			ui.Text(c, formatAny(cur)+unit).FontSize(theme.FontSmall).FontFeatures("tnum").TextColor(p.Ink)
		})

		track := ui.Box(c.Key(key+"-track")).FillWidth().Height(24).Padding(0, theme.Space8).
			Focusable().Role(ui.RoleSlider).Label(lbl).Disabled(disabled)
		if disabled {
			track.Opacity(0.45)
		} else {
			track.Cursor(ui.CursorPointer)
		}

		if !disabled {
			tr := r.transient()
			dx, _, held := track.Dragged()
			if track.PressCanceled() {
				if tr.SliderDrag == key {
					tr.SliderDrag = ""
					tr.SliderAccX = 0
				}
			} else if held {
				b := track.Bounds()
				usableW := max(float32(1), b.W-theme.Space16)
				if tr.SliderDrag != key {
					tr.SliderDrag = key
					tr.SliderAccX = 0
					if px, _, ok := track.PointerPosition(); ok && b.W > 0 {
						ratio := float64(max(float32(0), min(usableW, px-theme.Space8)) / usableW)
						next := clampStep(minV+ratio*(maxV-minV), minV, maxV, step)
						tr.SliderStart = float32((next - minV) / (maxV - minV))
						cur = next
						if r.state.SetValue(name, next) {
							r.persist()
						}
					} else {
						tr.SliderStart = float32((cur - minV) / (maxV - minV))
					}
				} else if dx != 0 {
					tr.SliderAccX += dx
					ratio := float64(tr.SliderStart) + float64(tr.SliderAccX/usableW)
					next := clampStep(minV+ratio*(maxV-minV), minV, maxV, step)
					cur = next
					if r.state.SetValue(name, next) {
						r.persist()
					}
				}
			} else if tr.SliderDrag == key {
				tr.SliderDrag = ""
				tr.SliderAccX = 0
			}
			if track.Shortcut(0, ui.KeyLeft) {
				next := clampStep(cur-step, minV, maxV, step)
				cur = next
				if r.state.SetValue(name, next) {
					r.persist()
				}
			} else if track.Shortcut(0, ui.KeyRight) {
				next := clampStep(cur+step, minV, maxV, step)
				cur = next
				if r.state.SetValue(name, next) {
					r.persist()
				}
			}
		}

		ratio := float32((cur - minV) / (maxV - minV))
		track.Draw(func(painter *ui.Painter, rect ui.Rect) {
			tx, tw, cy := rect.X+theme.Space8, max(float32(1), rect.W-theme.Space16), rect.Y+rect.H/2
			painter.Fill(ui.Rect{X: tx, Y: cy - 2, W: tw, H: 4}, p.Line, 2)
			painter.Fill(ui.Rect{X: tx, Y: cy - 2, W: tw * ratio, H: 4}, p.Accent, 2)
			cx := tx + tw*ratio
			form.DrawWhiteKnob(painter, ui.Rect{X: cx - 7, Y: cy - 7, W: 14, H: 14}, 7, p.DarkMix)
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

func (r *renderCtx) renderButton(c *ui.Context, n *ResolvedNode) {
	lbl := propString(n.Props, "label", "text")
	if lbl == "" {
		lbl = n.Text
	}
	if lbl == "" {
		lbl = r.labels.Send
	}
	sendTpl := propString(n.Props, "send")
	primary := propBool(n.Props, "primary")
	key := r.nextKey("btn")
	btnID := propString(n.Props, "id", "name")
	if btnID == "" {
		btnID = fmt.Sprintf("%s:%s", lbl, sendTpl)
		if n.Path != "" {
			btnID += "@" + n.Path
		}
	} else if n.EachPath != "" {
		btnID += "@" + n.EachPath
	}
	sent := r.state.IsButtonSent(btnID)
	disabled := !r.opts.Interactive || propBool(n.Props, "disabled") || sent || strings.TrimSpace(sendTpl) == ""

	tone := action.ToneOutline
	if primary {
		tone = action.TonePrimary
	}
	if sent {
		tone = action.ToneSoft
	}
	btnLabel := lbl
	var ic *ui.SVG
	if sent {
		btnLabel = r.labels.Sent
		ic = icons.Check
	}
	action.Button(c, r.p, action.ButtonSpec{
		Key:      key,
		Label:    btnLabel,
		Icon:     ic,
		Tone:     tone,
		Size:     action.SizeMD,
		Disabled: disabled,
		OnClick: func() {
			if disabled || r.opts.OnSend == nil {
				return
			}
			evalScope := make(map[string]any, len(n.DataScope)+len(r.state.Values)+len(n.LocalScope))
			for k, v := range n.DataScope {
				evalScope[k] = v
			}
			for k, v := range r.state.Values {
				evalScope[k] = v
			}
			for k, v := range n.LocalScope {
				evalScope[k] = v
			}
			disp, model := buildSendPayloadWithScope(sendTpl, lbl, evalScope, r.state.Values)
			if disp == "" {
				return
			}
			if !r.opts.OnSend(disp, model) {
				return
			}
			r.state.MarkButtonSent(btnID)
			r.persist()
		},
	})
}
