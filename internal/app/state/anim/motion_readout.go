// motion_readout.go 实现运行行里一段可开合的读数（对齐旧 Plume RunningIndicator 的 Readout）。
package anim

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/ui/tokens/theme"
)

// readoutEase 是 Tailwind 的 ease-out（cubic-bezier(0, 0, 0.2, 1)），旧版 Readout 开合用它。
var readoutEase = ui.CubicBezier(0, 0, 0.2, 1)

// plumeReadoutSeparator 返回画读数前那个分隔点的函数。
func PlumeReadoutSeparator(c *ui.Context, p theme.Palette) func() {
	return func() {
		ui.Text(c, "·").FontSize(13).TextColor(p.InkFaint).Shrink(0)
	}
}

// readoutState 记一段读数开着并且已经缓到位了没有：缓到位以后宽度直接跟着内容走。
type readoutState struct {
	settled bool
	// natural 是里面那层内容上一帧排出来的自然宽。
	natural float32
	// collapsed：收完卸掉了内容，再打开时要从 0 缓开；挂上时就开着的照原样出现，不演。
	collapsed bool
}

// plumeReadout 画一段读数：开合时宽度和透明度一起走 300ms，后面的读数被推过去而不是跳过去。
// 间距和分隔点画在它里面，关着时一起收成 0，不在行里留一道空。
//
// 宽度显式缓（AnimateTo）而不交给布局过渡：布局过渡只缓这一格自己的样子，后面的读数还是按终点排，照样一下跳过去。
// 缓向的宽是内容上一帧排出来的自然宽（内容不缩、被这一格裁着，缓的途中字不会被挤成省略号）；
// 开着、缓到位以后宽度直接跟着内容走（对齐 grid 1fr：秒数、token 数变宽不缓）。
// 收起的那一阵内容照样画着（有东西可演），收完就不再画：看不见的心电图、扫光不该还每帧请求重画。
func PlumeReadout(c *ui.Context, p theme.Palette, key string, open, separated bool, sep func(), reduced bool, content func()) {
	box := ui.Row(c.Key(key)).Shrink(0).Clip().AlignItems(ui.Center)
	st := ui.Local(box, "readout", func() readoutState { return readoutState{} })
	natural := st.natural

	target := float32(0)
	if open {
		target = 1
	}
	switch {
	case reduced:
		box.Jump("readout-alpha", target)
		if !open {
			return
		}
	case open && natural <= 0:
		// 内容还没排过：这一帧按内容排出来，下一帧量到了再定。收起后重新打开的从 0 缓开，挂上时就开着的直接是全宽。
		c.AnimationFrame()
		if st.collapsed {
			box.Jump("readout-w", 0)
			box.Width(0)
		} else {
			st.settled = true
		}
	default:
		st.collapsed = false
		width := natural
		if !open {
			width = 0
			st.settled = false
		}
		if open && st.settled {
			// 只记下宽度给收起时起步用，不钉：钉的是上一帧的宽，秒数变宽的那一帧会被裁掉一截。
			box.Jump("readout-w", width)
			break
		}
		w := box.AnimateTo("readout-w", width, ui.Animation{Duration: PlumeDurationSlow, Ease: readoutEase})
		st.settled = open && w >= width-0.5
		box.Width(w)
	}
	alpha := target
	if !reduced {
		alpha = box.AnimateTo("readout-alpha", target, ui.Animation{Duration: PlumeDurationSlow, Ease: readoutEase})
	}
	if alpha < 1 {
		box.Opacity(alpha)
	}
	if !open {
		if alpha <= 0 && box.Bounds().W <= 0.5 {
			st.collapsed, st.natural = true, 0
			return
		}
		// 收的途中每帧都要再排一次：收到底以后还要一帧才卸得掉内容。
		c.AnimationFrame()
	}
	box.Children(func() {
		inner := ui.Row(c.Key(key+"-in")).Shrink(0).Gap(8).Padding(0, 0, 0, 8).AlignItems(ui.Center)
		st.natural = inner.Bounds().W
		inner.Children(func() {
			if separated {
				sep()
			}
			content()
		})
	})
}
