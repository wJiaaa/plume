// status_morph.go 提供文档流原地单容器展开/收起曲线（错拍渐显与同步快收，根治惨白空壳）
// 以及展开区顶部的聚合摘要与分段 3px 等分细进度条（对齐 Arc UI agent-status 视觉范式）。
package status

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	islandProgressSpringDur = 260 * time.Millisecond
	segmentedBarMaxItems    = 12
	segmentedBarHeight      = float32(3)
	segmentedBarGap         = float32(3)
	segmentedPulseFPS       = float32(30)
	segmentedPulsePeriodMs  = 1600.0
)

type morphCurves struct {
	progAlpha  float32
	bodyAlpha  float32
	bodyShiftY float32
}

// islandRadii 返回与全局圆角规范对齐的收起态克制胶囊圆角（10–12px）与展开态卡片圆角（p.RCard）。
func islandRadii(p theme.Palette) (pillR, expandedR float32) {
	expandedR = p.RCard
	if expandedR <= 0 {
		expandedR = 14
	}
	expandedR = min(PillHeight*0.5, expandedR)
	pillBase := p.RBtn + 1
	if pillBase < 10 {
		pillBase = 11
	}
	pillR = min(expandedR, min(float32(12), pillBase))
	return pillR, expandedR
}

// computeMorphCurves 根据弹簧进度 m ∈ [0,1] 与当前方向（展开/收起）计算分段进度条与列表内容透明度及微位移：
//   - 展开期：进度条先手微错拍显现（m 0.04→0.34），列表紧跟显现（m 0.10→0.58），杜绝前段 67ms 惨白空壳；
//   - 收起期：随临界阻尼弹簧实际缩高同步平滑收淡（m^0.78），杜绝中段 83–100ms 纯白空盒。
func computeMorphCurves(m float32, opening bool) morphCurves {
	m = clamp01(m)
	if opening {
		progA := theme.EasePlumeOut(clamp01((m - 0.04) / 0.30))
		bodyA := theme.EasePlumeOut(clamp01((m - 0.10) / 0.48))
		return morphCurves{
			progAlpha:  progA,
			bodyAlpha:  bodyA,
			bodyShiftY: (1 - bodyA) * 3,
		}
	}
	progA := clamp01(m / 0.72)
	bodyA := float32(math.Pow(float64(m), 0.78))
	return morphCurves{
		progAlpha:  progA,
		bodyAlpha:  bodyA,
		bodyShiftY: (1 - bodyA) * 2,
	}
}

func clamp01(v float32) float32 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

// buildSegmentedProgressSection 渲染共享 Header 下方的 1px 轻分割线、可选紧凑汇总行与 3px 分段等分细进度条。
func buildSegmentedProgressSection(
	key string,
	pal ui.Reader[theme.Palette],
	snapMemo *ui.Memo[Snapshot],
	progAlpha *ui.Memo[float32],
	readReduced func() bool,
	paused bool,
) {
	springSpec := ui.Animation{Spring: ui.SpringOptions{Duration: islandProgressSpringDur, Bounce: 0}, NonMotion: true}
	progAnim := theme.AnimateToOrJump(func() float32 {
		sn := snapMemo.Get()
		if sn.State == StateDone {
			return 1
		}
		return clamp01(sn.Progress)
	}, springSpec, readReduced)

	ui.Column().Key(key).Style(
		s.Width(s.Fill), s.NoShrink(true),
		ui.LiveOpacity(progAlpha),
	).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })))
		ui.Column().Style(s.Width(s.Fill), s.Padding(7, 12, 6, 12), s.Gap(6)).Children(func() {
			ui.Show(func() bool { return snapMemo.Get().HeaderSummary != "" }, func() {
				ui.Row().Key(key+"-meta").Style(s.Width(s.Fill), s.Height(15), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(func() string { return snapMemo.Get().HeaderSummary }).Style(
						s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium),
						s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
						s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
					)
					ui.Show(func() bool { return len(snapMemo.Get().Items) > 0 }, func() {
						ui.Text(func() string {
							items := snapMemo.Get().Items
							doneCnt := 0
							for _, it := range items {
								if it.State == StateDone {
									doneCnt++
								}
							}
							return fmt.Sprintf("%d/%d", doneCnt, len(items))
						}).Style(
							s.FontSize(theme.FontMicro), s.FontFeatures("tnum"),
							s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
							s.SingleLine(true), s.NoShrink(true),
						)
					})
				})
			})
			buildSegmentedProgressBarCanvas(key+"-bar", pal, snapMemo, progAnim, readReduced, paused)
		})
	})
}

func buildSegmentedProgressBarCanvas(
	key string,
	pal ui.Reader[theme.Palette],
	snapMemo *ui.Memo[Snapshot],
	progAnim *ui.Animated,
	readReduced func() bool,
	paused bool,
) {
	curSnap := ui.Untrack(snapMemo.Get)
	curReduced := paused || (readReduced != nil && ui.Untrack(readReduced))

	bar := ui.Box().Key(key).Style(s.Width(s.Fill), s.Height(segmentedBarHeight), s.NoShrink(true))
	ui.Watch(progAnim.Get, func(_, _ float32) { bar.Repaint() })
	type barSample struct {
		snap    Snapshot
		reduced bool
	}
	ui.WatchFunc(func() barSample {
		return barSample{
			snap:    snapMemo.Get(),
			reduced: paused || (readReduced != nil && readReduced()),
		}
	}, func(next, _ barSample) {
		curSnap, curReduced = next.snap, next.reduced
		bar.Repaint()
	}, func(a, b barSample) bool {
		return a.reduced == b.reduced && snapshotEqual(a.snap, b.snap)
	})
	theme.RepaintOn(bar, pal)

	bar.Draw(func(painter *ui.Painter, r ui.Rect) {
		if r.W <= 1 || r.H <= 0 {
			return
		}
		cur := pal.Peek()
		rad := r.H * 0.5
		items := curSnap.Items
		effectiveReduced := curReduced || paused || painter.ReduceMotion()

		// 条目数 1..12：按子智能体数量等分绘制 3px 语义分段进度条，一眼掌握整体进度构成。
		if n := len(items); n >= 1 && n <= segmentedBarMaxItems {
			totalGap := float32(n-1) * segmentedBarGap
			segW := (r.W - totalGap) / float32(n)
			if segW < 4 {
				paintContinuousProgressBar(painter, r, rad, curSnap.State, progAnim.Peek(), cur)
				return
			}
			hasWorking := false
			var pulse float32
			for _, it := range items {
				if it.State == StateWorking {
					hasWorking = true
					break
				}
			}
			if hasWorking && !effectiveReduced {
				painter.AnimationFrameRate(segmentedPulseFPS)
				ms := math.Mod(float64(painter.Now().UnixMilli()), segmentedPulsePeriodMs)
				if ms < 0 {
					ms += segmentedPulsePeriodMs
				}
				pulse = 0.5 - 0.5*float32(math.Cos(2*math.Pi*ms/segmentedPulsePeriodMs))
			}
			for i, it := range items {
				x := r.X + float32(i)*(segW+segmentedBarGap)
				segRect := ui.Rect{X: x, Y: r.Y, W: segW, H: r.H}
				switch it.State {
				case StateDone:
					painter.Fill(segRect, cur.Ok, rad)
				case StateFailed:
					painter.Fill(segRect, cur.Danger, rad)
				case StateNeedsInput:
					painter.Fill(segRect, cur.Accent, rad)
				case StateWorking:
					painter.Fill(segRect, cur.Accent.Alpha(0.22), rad)
					alpha := float32(0.76)
					if !effectiveReduced {
						alpha = theme.Lerp(0.56, 0.96, pulse)
					}
					painter.Fill(segRect, cur.Accent.Alpha(alpha), rad)
				default:
					painter.Fill(segRect, cur.LineSoft, rad)
				}
			}
			return
		}
		paintContinuousProgressBar(painter, r, rad, curSnap.State, progAnim.Peek(), cur)
	})
}

func paintContinuousProgressBar(painter *ui.Painter, r ui.Rect, rad float32, st State, frac float32, p theme.Palette) {
	painter.Fill(r, p.LineSoft, rad)
	frac = clamp01(frac)
	if frac <= 0.001 {
		return
	}
	fillCol := p.Accent
	switch st {
	case StateDone:
		fillCol = p.Ok
	case StateFailed:
		fillCol = p.Danger
	case StatePaused:
		fillCol = p.InkMuted
	}
	painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: max(r.H, r.W*frac), H: r.H}, fillCol, rad)
}

func buildQuickActionChip(
	key string,
	pal ui.Reader[theme.Palette],
	readAction func() *QuickAction,
	iconOnlyFn func() bool,
	onClick func(actionID string),
) {
	isIconOnly := func() bool { return iconOnlyFn != nil && iconOnlyFn() }
	toneColors := func() (fg, bg, bgHover s.Color) {
		cur := pal.Get()
		fg, bg, bgHover = cur.InkMuted, cur.CardHover, cur.Elevated
		if a := readAction(); a != nil {
			switch a.Tone {
			case QuickToneAccent:
				return cur.Accent, cur.Accent.Alpha(0.14), cur.Accent.Alpha(0.22)
			case QuickToneDanger:
				return cur.Danger, cur.Danger.Alpha(0.12), cur.Danger.Alpha(0.20)
			}
		}
		return fg, bg, bgHover
	}
	labelFn := func() string {
		if a := readAction(); a != nil {
			return a.Label
		}
		return ""
	}
	tipFn := func() string {
		if a := readAction(); a != nil {
			if a.Tooltip != "" {
				return a.Tooltip
			}
			return a.Label
		}
		return ""
	}
	iconFn := func() *ui.SVG {
		if a := readAction(); a != nil && a.Icon != nil {
			return a.Icon
		}
		return icons.ArrowUpRight
	}

	chipHover := ui.NewSignal(false)
	chipR := func() float32 {
		r := min(pal.Get().RSM, float32(7))
		if r <= 0 {
			return 7
		}
		return r
	}
	btn := ui.ButtonBase().Key(key).Style(
		s.Height(22), s.Radius(chipR), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			_, bg, bh := toneColors()
			if chipHover.Get() {
				return bh
			}
			return bg
		}),
		s.TextColor(func() s.Color { fg, _, _ := toneColors(); return fg }),
		s.Dynamic(func() s.Attr {
			if isIconOnly() {
				return s.Of(s.Width(22), s.Padding(0))
			}
			return s.Of(s.Padding(0, 8), s.Gap(4))
		}),
		theme.LivePressMotionState(),
		theme.HoverOf(pal),
	).Label(labelFn).Tooltip(tipFn)
	btn.OnHover(chipHover.Set)
	btn.Children(func() {
		ui.Icon(iconFn).Style(
			s.Width(11.5), s.Height(11.5), s.NoShrink(true),
			s.TextColor(func() s.Color { fg, _, _ := toneColors(); return fg }),
		)
		ui.Show(func() bool { return !isIconOnly() }, func() {
			ui.Text(labelFn).Style(
				s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium),
				s.TextColor(func() s.Color { fg, _, _ := toneColors(); return fg }),
				s.SingleLine(true),
			)
		})
	})
	btn.OnClick(func() {
		if a := ui.Untrack(readAction); a != nil && onClick != nil {
			onClick(a.ID)
		}
	})
}
