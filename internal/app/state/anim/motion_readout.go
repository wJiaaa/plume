// motion_readout.go 实现运行行里一段可开合的读数（对齐旧 Plume RunningIndicator 的 Readout）。
package anim

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const (
	// readoutAnimDuration 为读数开合总时长（较旧 300ms 收敛至 190ms，避免 tok/s 拖沓）。
	readoutAnimDuration = 190 * time.Millisecond
	// readoutWidthSplit 将开合分为两段：
	// - g ∈ [0, split]：容器宽度平滑展开/收回，期间文字透明（零半截字符硬裁切）；
	// - g ∈ (split, 1]：容器释放自然全宽，完整文字以纯 GPU Opacity + X(-4→0) 柔滑浮现/淡出。
	readoutWidthSplit   = float32(0.56)
	readoutSlideOffsetX = float32(-4)
)

// readoutPhase 根据归一化开合进度 g∈[0,1] 返回容器宽度比例、文字透明度、水平滑移与是否裁切。
func readoutPhase(g float32) (widthFrac, opacity, offsetX float32, clipping bool) {
	if g >= 0.999 {
		return 1, 1, 0, false
	}
	if g <= 0.001 {
		return 0, 0, readoutSlideOffsetX, true
	}
	if g <= readoutWidthSplit {
		u := clamp01(g / readoutWidthSplit)
		return easeSineInOut(u), 0, readoutSlideOffsetX, true
	}
	v := clamp01((g - readoutWidthSplit) / (1 - readoutWidthSplit))
	k := EasePlumeOut(v)
	return 1, k, readoutSlideOffsetX * (1 - k), false
}

// PlumeReadoutSeparator 返回画读数前分隔点的函数。
func PlumeReadoutSeparator(p theme.Palette) func() {
	return func() {
		ui.Text("·").Style(s.FontSize(13), s.TextColor(p.InkFaint), s.NoShrink(true))
	}
}

// PlumeReadout 画一段可开合读数：纯 GPU 两阶段错峰展开/收起（先平滑撑开/后收回容器空间，
// 文字仅在自然全宽下以透明度 + 轻滑浮现/淡出，彻底消除首现逐字符硬裁切与残缺字形，零 el.Mask）；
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
		ui.Row().Key(key).Style(s.NoShrink(true), s.Align(s.Center)).Children(func() {
			renderInner(nil)
		})
		return
	}

	if reduced {
		ui.Show(readOpen, func() {
			ui.Row().Key(key).Style(s.NoShrink(true), s.Align(s.Center)).Children(func() {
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
	}, ui.Animation{Duration: readoutAnimDuration, Ease: ui.Linear, NonMotion: true}, func() bool { return false })

	mounted := ui.NewMemo(func() bool {
		return readOpen() || grow.Get() > 0.001
	})

	ui.Show(mounted, func() {
		var innerSize ui.Reader[ui.Size]
		box := ui.Row().Key(key).Style(s.NoShrink(true), s.Align(s.Center))
		box.Children(func() {
			renderInner(func(inner ui.Element) {
				innerSize = inner.Size()
				inner.Style(
					ui.LiveOpacity(func() float32 {
						_, op, _, _ := readoutPhase(grow.Get())
						return op
					}),
					ui.LivePose(func() s.Transform {
						_, _, ox, _ := readoutPhase(grow.Get())
						return s.Transform{X: ox}
					}),
				)
			})
		})
		box.Style(
			s.Dynamic(func() s.Attr {
				wf, _, _, clipping := readoutPhase(grow.Get())
				if !clipping {
					return s.Attr{}
				}
				if innerSize == nil {
					return s.Of(s.Overflow(s.Clip), s.Width(0))
				}
				w := innerSize.Get().Width
				if w <= 0 {
					return s.Of(s.Overflow(s.Clip), s.Width(0))
				}
				return s.Of(s.Overflow(s.Clip), s.Width(wf*w))
			}),
		)
	})
}
