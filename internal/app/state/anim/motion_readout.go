// motion_readout.go 实现运行行里一段可开合的读数（对齐旧 Plume RunningIndicator 的 Readout）。
package anim

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// readoutEase 是 Tailwind 的 ease-out（cubic-bezier(0, 0, 0.2, 1)），旧版 Readout 开合用它。
var readoutEase = ui.CubicBezier(0, 0, 0.2, 1)

// PlumeReadoutSeparator 返回画读数前分隔点的函数。
func PlumeReadoutSeparator(p theme.Palette) func() {
	return func() {
		ui.Text("·").Style(s.FontSize(13), s.TextColor(p.InkFaint), s.NoShrink(true))
	}
}

// PlumeReadout 画一段可开合读数：开合时宽度与透明度同步走 300ms 缓动，稳态时跟随内容自然宽度；
// 收起完毕后自动卸载内部内容，避免看不见的心电图/扫光继续每帧重绘。
func PlumeReadout[O, S ui.BoolValue](p theme.Palette, key string, open O, separated S, sep func(), reduced bool, content func()) {
	_ = p
	readOpen, staticOpen, openStatic := boolValueReader(open)
	readSep, _, _ := boolValueReader(separated)

	renderInner := func(onInner func(ui.Element)) {
		inner := ui.Row().Key(key+"-in").Style(
			s.NoShrink(true), s.Gap(8), s.Padding(0, 0, 0, 8), s.Align(s.Center),
		)
		if onInner != nil {
			onInner(inner)
		}
		inner.Children(func() {
			ui.Show(readSep, func() {
				if sep != nil {
					sep()
				}
			})
			if content != nil {
				content()
			}
		})
	}

	if openStatic {
		if !staticOpen {
			return
		}
		ui.Row().Key(key).Style(s.NoShrink(true), s.Overflow(s.Clip), s.Align(s.Center)).Children(func() {
			renderInner(nil)
		})
		return
	}

	if reduced {
		ui.Show(readOpen, func() {
			ui.Row().Key(key).Style(s.NoShrink(true), s.Overflow(s.Clip), s.Align(s.Center)).Children(func() {
				renderInner(nil)
			})
		})
		return
	}

	grow := theme.AnimateToOrJump(func() float32 {
		if readOpen() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: PlumeDurationSlow, Ease: readoutEase, NonMotion: true}, func() bool { return false })

	mounted := ui.NewMemo(func() bool {
		return readOpen() || grow.Get() > 0.001
	})

	ui.Show(mounted, func() {
		var innerSize ui.Reader[ui.Size]
		box := ui.Row().Key(key).Style(s.NoShrink(true), s.Overflow(s.Clip), s.Align(s.Center))
		box.Children(func() {
			renderInner(func(inner ui.Element) {
				innerSize = inner.Size()
			})
		})
		box.Style(
			ui.LiveOpacity(grow),
			s.Dynamic(func() s.Attr {
				g := grow.Get()
				if g >= 0.999 && readOpen() {
					return s.Attr{}
				}
				if innerSize == nil {
					return s.Width(0)
				}
				w := innerSize.Get().Width
				if w <= 0 {
					return s.Attr{}
				}
				return s.Width(g * w)
			}),
		)
	})
}
