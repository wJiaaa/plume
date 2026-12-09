// plan_report.go 实现 Done 完成态挂载于卡片底部的结构化完成报告区：
// 收敛展示 Done in Xm Ys、完成/跳过步数统计与一句话总评；
// 支持原地 260ms 临界阻尼弹簧展开/收起结构化要点（核心产出、改动文件摘要、验证结论），
// 并提供清晰入口按钮触发 OnOpenReport 在右侧边栏打开完整结构化完成报告。
package agentplan

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func buildPlanReportSection(
	key string, pal ui.Reader[theme.Palette], snapMemo *ui.Memo[Snapshot],
	metricsMemo *ui.Memo[planMetrics], hasReportMemo *ui.Memo[bool],
	reportOpenSig *ui.Signal[bool], compactMemo *ui.Memo[bool],
	readReduced func() bool, labels labelSource, cb Callbacks,
) {
	reportMemo := ui.NewMemoFunc(func() ReportData {
		if r := snapMemo.Get().Report; r != nil {
			return *r
		}
		return ReportData{}
	}, func(a, b ReportData) bool {
		return reportEqual(&a, &b)
	})

	doneHeadlineMemo := ui.NewMemo(func() string {
		r, l := reportMemo.Get(), labels.read()
		dur := r.TotalDuration
		if dur == "" {
			dur = FormatDuration(metricsMemo.Get().totalDoneSec)
		}
		if dur != "" {
			return l.DoneIn(dur)
		}
		return l.CompletedPlain
	})

	countsMemo := ui.NewMemo(func() string {
		r, l := reportMemo.Get(), labels.read()
		done, skipped, failed := r.CompletedCount, r.SkippedCount, r.FailedCount
		if done == 0 && skipped == 0 && failed == 0 {
			m := metricsMemo.Get()
			done, skipped, failed = m.done, m.skipped, m.failed
		}
		return l.ReportCounts(done, skipped, failed)
	})

	hasDetailsMemo := ui.NewMemo(func() bool {
		r := reportMemo.Get()
		return len(r.Highlights) > 0 || len(r.FilesChanged) > 0 || r.Verification != ""
	})

	surfaceTintFn := func(cur theme.Palette) s.Color {
		return cur.Float.MixOklab(cur.Elevated, theme.Lerp(0.45, 0.55, cur.DarkMix))
	}
	surfaceTintCol := theme.ColorOf(pal, surfaceTintFn)
	okDiscCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color {
		return cur.Ok.MixOklab(s.RGB(0, 0, 0), theme.Lerp(0.30, 0.18, cur.DarkMix))
	})
	inkCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	inkBodyCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink.Alpha(0.86) })
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	onAccentCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.OnAccent })
	lineSoftCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })

	springCollapse(key+"-report-wrap", pal, hasReportMemo.Get, readReduced, nil, func() {
		ui.Column().Key(key+"-report").Style(
			s.Width(s.Fill), s.Shrink(0), s.Background(surfaceTintCol),
		).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(lineSoftCol))

			ui.Column().Style(
				s.Width(s.Fill), s.Gap(8),
				s.Dynamic(func() s.Attr {
					if compactMemo.Get() {
						return s.Padding(10, 12)
					}
					return s.Padding(11, 16)
				}),
			).Children(func() {
				// 顶行：绿色完成微标 + Done in Xm Ys + 完成/跳过统计 + 右侧展开/打开完整报告入口。
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(7)).Children(func() {
						ui.Box().Style(
							s.Width(16), s.Height(16), s.Radius(8), s.Shrink(0),
							s.Align(s.Center), s.Justify(s.Center), s.Background(okDiscCol),
						).Children(func() {
							ui.Icon(icons.CheckBold).Style(s.Width(10), s.Height(10), s.TextColor(onAccentCol), s.Shrink(0))
						})
						ui.Text(doneHeadlineMemo).Key(key+"-report-done-in").Style(
							s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightSemibold),
							s.FontFeatures("tnum"), s.TextColor(inkCol), s.SingleLine(true), s.Shrink(0),
						)
						ui.Show(func() bool { return countsMemo.Get() != "" }, func() {
							ui.Text("·").Style(s.FontSize(theme.FontLabel), s.TextColor(faintCol), s.SingleLine(true), s.Shrink(0))
							ui.Text(countsMemo).Key(key+"-report-counts").Style(
								s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
								s.TextColor(mutedCol), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
							)
						})
					})

					ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Shrink(0)).Children(func() {
						ui.Show(hasDetailsMemo, func() {
							toggleTxt := func() string {
								l := labels.read()
								if reportOpenSig.Get() {
									return l.ReportCollapse
								}
								return l.ReportExpand
							}
							btn := ui.ButtonBase().Key(key+"-report-toggle").Style(
								s.Height(24), s.Padding(0, 8), s.Gap(4),
								s.Align(s.Center), s.Justify(s.Center), s.Shrink(0), s.Cursor(s.CursorPointer),
								theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
									return s.Of(
										s.Radius(cur.RSM), s.Background(s.Transparent), s.TextColor(cur.InkMuted),
										s.Hover(s.Background(cur.CardHover), s.TextColor(cur.Ink)),
										s.Pressed(s.Background(cur.Elevated), s.TextColor(cur.Ink)),
										theme.HoverAttr(cur.Animating),
									)
								}),
							).Label(toggleTxt).Expanded(reportOpenSig)
							btn.Children(func() {
								ui.Text(toggleTxt).Style(
									s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
								)
								ic := ui.Icon(icons.ChevronDown).Style(s.Width(11), s.Height(11), s.NoShrink(true))
								rot := theme.AnimateToOrJump(func() float32 {
									if reportOpenSig.Get() {
										return 180
									}
									return 0
								}, ui.Animation{Duration: planChevronRotateDur, Ease: theme.EasePlumeOut}, readReduced)
								ic.Style(ui.LivePose(func() s.Transform {
									return s.Transform{Rotate: rot.Get(), OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}
								}))
							})
							btn.OnClick(func() {
								reportOpenSig.Set(!reportOpenSig.Peek())
							})
						})

						if cb.OnOpenReport != nil {
							openBtn := labels.setLabel(ui.ButtonBase().Key(key+"-report-open").Style(
								s.Height(24), s.Padding(0, 9), s.Gap(4),
								s.Align(s.Center), s.Justify(s.Center), s.Shrink(0), s.Cursor(s.CursorPointer),
								theme.LivePressMotionState(),
								theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
									return s.Of(
										s.Radius(cur.RSM), s.Background(cur.Float),
										s.BorderWidth(1), s.BorderColor(cur.Line), s.TextColor(cur.Ink),
										s.Hover(s.Background(cur.CardHover), s.BorderColor(cur.Line.MixOklab(cur.InkMuted, 0.3))),
										s.Pressed(s.Background(cur.Elevated)),
										theme.HoverAttr(cur.Animating),
									)
								}),
							), func(l Labels) string { return l.OpenFullReport })
							openBtn.Children(func() {
								labels.text(func(l Labels) string { return l.OpenFullReport }).Style(
									s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
								)
								ui.Icon(icons.ArrowUpRight).Style(s.Width(11.5), s.Height(11.5), s.TextColor(mutedCol), s.Shrink(0))
							})
							openBtn.OnClick(cb.OnOpenReport)
						}
					})
				})

				// 一句话总评。
				ui.Show(func() bool { return reportMemo.Get().Summary != "" }, func() {
					ui.Text(func() string { return reportMemo.Get().Summary }).Key(key+"-report-summary").Style(
						s.FontSize(theme.FontCaption), s.LineHeight(1.45),
						s.TextColor(inkBodyCol), s.Width(s.Fill), s.MinWidth(0),
					)
				})

				// 可原地 260ms 临界阻尼弹簧展开/收起的结构化完成要点（核心产出 / 改动文件 / 验证结论）。
				showDetailBody := ui.NewMemo(func() bool {
					return hasDetailsMemo.Get() && reportOpenSig.Get()
				})
				springCollapse(key+"-report-details", pal, showDetailBody.Get, readReduced, surfaceTintFn, func() {
					buildPlanReportDetails(key, pal, reportMemo, labels)
				})
			})
		})
	})
}

func buildPlanReportDetails(key string, pal ui.Reader[theme.Palette], reportMemo *ui.Memo[ReportData], labels labelSource) {
	highlightsMemo := ui.NewMemoFunc(func() []string { return reportMemo.Get().Highlights }, slices.Equal)
	filesMemo := ui.NewMemoFunc(func() []string { return reportMemo.Get().FilesChanged }, slices.Equal)
	verifyMemo := ui.NewMemo(func() string { return reportMemo.Get().Verification })

	faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkBodyCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink.Alpha(0.86) })
	inkStrongCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink.Alpha(0.88) })
	lineSoftCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })
	okCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ok })
	chipBg := theme.ColorOf(pal, func(cur theme.Palette) s.Color {
		return cur.Float.MixOklab(cur.CardHover, theme.Lerp(0.35, 0.55, cur.DarkMix))
	})
	verifyBg := theme.ColorOf(pal, func(cur theme.Palette) s.Color {
		return cur.Ok.Alpha(theme.Lerp(0.08, 0.13, cur.DarkMix))
	})
	verifyBorder := theme.ColorOf(pal, func(cur theme.Palette) s.Color {
		return cur.Ok.Alpha(theme.Lerp(0.22, 0.30, cur.DarkMix))
	})
	rxsFn := func() float32 { return pal.Get().RXS }
	rsmFn := func() float32 { return pal.Get().RSM }

	ui.Column().Key(key+"-report-body").Style(
		s.Width(s.Fill), s.Gap(9), s.Padding(4, 0, 2, 0),
	).Children(func() {
		// 核心产出要点
		ui.Show(func() bool { return len(highlightsMemo.Get()) > 0 }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				labels.text(func(l Labels) string { return l.ReportHighlights }).Style(
					s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightSemibold),
					s.TextColor(faintCol), s.SingleLine(true),
				)
				ui.For(highlightsMemo, func(it string) string { return it }, func(item string) {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(6), s.MinWidth(0)).Children(func() {
						ui.Box().Style(
							s.Width(4), s.Height(4), s.Radius(2), s.Margin(6, 0, 0, 2),
							s.Background(mutedCol), s.Shrink(0),
						)
						ui.Text(item).Style(
							s.FontSize(theme.FontCaption), s.LineHeight(1.4),
							s.TextColor(inkBodyCol), s.Grow(1), s.MinWidth(0),
						)
					})
				})
			})
		})

		// 改动文件摘要
		ui.Show(func() bool { return len(filesMemo.Get()) > 0 }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				labels.text(func(l Labels) string { return l.ReportFiles }).Style(
					s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightSemibold),
					s.TextColor(faintCol), s.SingleLine(true),
				)
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(5)).Children(func() {
					ui.For(filesMemo, func(f string) string { return f }, func(file string) {
						ui.Row().Style(
							s.Height(22), s.Padding(0, 7), s.Radius(rxsFn), s.Gap(4),
							s.Align(s.Center), s.Background(chipBg),
							s.BorderWidth(1), s.BorderColor(lineSoftCol), s.MaxWidth(s.Fill),
						).Children(func() {
							ui.Icon(icons.FileCode).Style(s.Width(11), s.Height(11), s.TextColor(mutedCol), s.Shrink(0))
							ui.Text(file).Style(
								s.FontSize(theme.FontLabel), s.TextColor(inkStrongCol),
								s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
							)
						})
					})
				})
			})
		})

		// 验证结论
		ui.Show(func() bool { return verifyMemo.Get() != "" }, func() {
			ui.Row().Key(key+"-report-verify").Style(
				s.Width(s.Fill), s.Padding(6, 8), s.Radius(rsmFn), s.Gap(6),
				s.Align(s.Start), s.Background(verifyBg),
				s.BorderWidth(1), s.BorderColor(verifyBorder),
			).Children(func() {
				ui.Icon(icons.Check).Style(s.Width(12), s.Height(12), s.Margin(2, 0, 0, 0), s.TextColor(okCol), s.Shrink(0))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					labels.text(func(l Labels) string { return l.ReportVerification }).Style(
						s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightSemibold),
						s.TextColor(okCol), s.SingleLine(true),
					)
					ui.Text(verifyMemo).Style(
						s.FontSize(theme.FontCaption), s.LineHeight(1.38),
						s.TextColor(inkStrongCol), s.MinWidth(0),
					)
				})
			})
		})
	})
}
