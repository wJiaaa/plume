// motion_readout.go 实现运行行里一段可开合的读数（对齐旧 Plume RunningIndicator 的 Readout）。
package anim

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	// readoutAnimDuration 为读数开合总时长（较旧 300ms 收敛至 190ms，避免 tok/s 拖沓）。
	readoutAnimDuration = 190 * time.Millisecond
	// readoutWidthDuration / readoutRevealDuration 将开合按 56% / 44% 分为两段：
	// - 阶段 1（0 .. 0.56*dur）：容器宽度平滑展开/收回，期间文字透明（零半截字符硬裁切）；
	// - 阶段 2（AfterPrevious(0)，0.44*dur）：容器释放自然全宽，完整文字以纯 GPU Opacity + X(-4→0) 柔滑浮现/淡出。
	readoutWidthDuration  = readoutAnimDuration * 56 / 100
	readoutRevealDuration = readoutAnimDuration - readoutWidthDuration
	readoutSlideOffsetX   = float32(-4)
)

// PlumeReadoutSeparator 返回画读数前分隔点的函数。
func PlumeReadoutSeparator() func() {
	r := theme.Reader()
	return func() {
		ui.Text("·").Style(s.FontSize(13), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.NoShrink(true))
	}
}

// PlumeReadout 画一段可开合读数：纯 GPU 两阶段错峰展开/收起（先平滑撑开/后收回容器空间，
// 文字仅在自然全宽下以透明度 + 轻滑浮现/淡出，彻底消除首现逐字符硬裁切与残缺字形，零 el.Mask）；
// 收起完毕后自动卸载内部内容，避免看不见的心电图/扫光继续每帧重绘。
func PlumeReadout[O, S ui.BoolValue](key string, open O, separated S, sep func(), reduced bool, content func()) {
	plumeReadoutCore(key, open, separated, sep, 8, reduced, content)
}

// PlumeReadoutFlush 与 PlumeReadout 节奏一致，但不附加外层左留白与分隔点，
// 供内部自带分隔点或承载互斥子态原地切换的复合尾部槽复用，避免双层 8px 留白。
func PlumeReadoutFlush[O ui.BoolValue](key string, open O, reduced bool, content func()) {
	plumeReadoutCore(key, open, false, nil, 0, reduced, content)
}

func plumeReadoutCore[O, S ui.BoolValue](key string, open O, separated S, sep func(), padLeft float32, reduced bool, content func()) {
	readOpen, staticOpen, openStatic := motion.BoolValueReader(open)
	readSep, _, _ := motion.BoolValueReader(separated)

	renderInner := func(onInner func(ui.Element)) {
		innerAttrs := []s.Attr{s.NoShrink(true), s.Align(s.Center)}
		if padLeft > 0 || sep != nil {
			innerAttrs = append(innerAttrs, s.Gap(8))
		}
		if padLeft > 0 {
			innerAttrs = append(innerAttrs, s.Padding(0, 0, 0, padLeft))
		}
		inner := ui.Row().Key(key + "-in").Style(innerAttrs...)
		if onInner != nil {
			onInner(inner)
		}
		inner.Children(func() {
			if sep != nil {
				ui.Show(readSep, func() {
					sep()
				})
			}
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

	readRed := reducedReader(reduced)
	tl := ui.NewTimeline(ui.TimelineOptions{Paused: true, NonMotion: true})
	widthFrac := tl.Tween(ui.Tween{
		From:     0,
		To:       1,
		Duration: readoutWidthDuration,
		Ease:     easeSineInOut,
	})
	reveal := tl.Tween(ui.Tween{
		From:     0,
		To:       1,
		Duration: readoutRevealDuration,
		Ease:     EasePlumeOut,
	}, ui.AfterPrevious(0))

	if ui.Untrack(readOpen) {
		tl.Seek(tl.Duration())
	}
	// 因为 ui.Watch 挂载期会同步触发首帧，所以用 first 守卫跳过以免初始 open=true 时从头重播展开动画。
	first := true
	ui.Watch(readOpen, func(isOpen, _ bool) {
		if first {
			first = false
			return
		}
		if ui.Untrack(readRed) {
			if isOpen {
				tl.Seek(tl.Duration())
			} else {
				tl.Seek(0)
			}
			return
		}
		if isOpen {
			tl.Play()
		} else {
			tl.Reverse()
		}
	})

	mounted := ui.NewMemo(func() bool {
		return readOpen() || widthFrac.Get() > 0.001 || reveal.Get() > 0.001
	})

	ui.Show(mounted, func() {
		var innerSize ui.Reader[ui.Size]
		box := ui.Row().Key(key).Style(s.NoShrink(true), s.Align(s.Center))
		box.Children(func() {
			renderInner(func(inner ui.Element) {
				innerSize = inner.Size()
				inner.Style(
					ui.LiveOpacity(reveal),
					ui.LivePose(func() s.Transform {
						return s.Transform{X: readoutSlideOffsetX * (1 - reveal.Get())}
					}),
				)
			})
		})
		box.Style(
			s.Dynamic(func() s.Attr {
				wf := widthFrac.Get()
				if wf >= 0.999 {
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
