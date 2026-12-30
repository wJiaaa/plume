// panel_detail.go 渲染子智能体面板中的任务简报卡（纯 GPU 真透明底部渐隐折叠）、
// 结构化/文本回报卡片（直连 collabdata.ParseStructuredReport 与 BuildTaskReportCopyText）、
// 校验告警提示盒及只读底部引擎提示条。
package subagents

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/edgefade"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	briefFoldRunes  = 420
	briefFoldLines  = 8
	briefCollapsedH = float32(152)
	briefFadeHeight = float32(44)
	reportCopyHold  = 1600 * time.Millisecond
)

func buildTaskBrief(r ui.Reader[theme.Palette], idKey, body string, expandedMap map[string]bool) {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return
	}
	keyBase := "subagents-brief-" + idKey
	long := utf8.RuneCountInString(trimmed) > briefFoldRunes || strings.Count(trimmed, "\n") >= briefFoldLines
	expandedSig := ui.NewSignal(!long || expandedMap[idKey])

	ui.Column().Key(keyBase).Style(
		s.Width(s.Fill), s.BorderWidth(1), s.Padding(theme.Space6, 14, theme.Space10, 14),
		s.Gap(theme.Space6), cardSurfaceAttr(r, false),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			buildSmallIcon(icons.CornerRightDown, 13, palFaint(r))
			buildFaintLabel(r, locales.SubagentsBriefTitle)
		})
		clipBox := ui.Box().Key(keyBase+"-body").Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
			if expandedSig.Get() {
				return s.Attr{}
			}
			return s.Of(s.MaxHeight(briefCollapsedH), s.Overflow(s.ClipY))
		}))
		if long {
			// 纯 GPU Kage 真透明边缘渐隐，零 Element.Mask、零底色硬切。
			edgefade.Attach(clipBox, func() edgefade.Spec {
				if expandedSig.Get() {
					return edgefade.Spec{}
				}
				return edgefade.Spec{BottomFade: briefFadeHeight}
			})
		}
		clipBox.Children(func() { buildRichMarkdown(r, keyBase+"-md", trimmed) })

		if long {
			labelFn := func() string {
				if expandedSig.Get() {
					return locales.CommonCollapse()
				}
				return locales.SubagentsShowAll()
			}
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key: keyBase + "-toggle", Label: labelFn, Tone: primitive.ToneBare,
				Radius: primitive.RadiusSM, Padding: s.Padding(theme.Space2, theme.Space4),
				ExtraStyle: []s.Attr{s.AlignSelf(s.Start), theme.HoverOf(r)},
				OnClick: func() {
					next := !expandedSig.Peek()
					expandedMap[idKey] = next
					expandedSig.Set(next)
				},
				Children: func(_ primitive.InteractiveState) {
					ui.Text(labelFn).Style(s.FontSize(theme.FontLabel), s.SingleLine(true), theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.TextColor(cur.InkFaint), s.GroupHover(s.TextColor(cur.Ink)))
					}))
				},
			})
		}
	})
}

func buildReadOnlyFooterNotice(r ui.Reader[theme.Palette], key string, host *Host, provider string) {
	ui.Row().Key(key).Style(
		s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Padding(theme.Space8, theme.Space12),
		s.Gap(theme.Space6), s.BorderWidth(1, 0, 0, 0), s.BorderColor(palLineSoft(r)),
	).Children(func() {
		buildSmallIcon(ProviderIcon(host, provider), 13, palFaint(r))
		buildFaintLabel(r, func() string { return ComposerPlaceholderForNative(host, provider) }, s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
	})
}

func buildReportSection(r ui.Reader[theme.Palette], key string, detail collabdata.TaskSnapshot, copiedUntil map[string]time.Time) {
	sr, hasStructured := collabdata.ParseStructuredReport(detail.Yielded)
	answer, errText := strings.TrimSpace(detail.ResultText), strings.TrimSpace(detail.Error)
	pureError := !hasStructured && answer == "" && len(detail.YieldWarnings) == 0 && errText != ""
	if !pureError && !hasStructured && answer == "" && len(detail.YieldWarnings) == 0 {
		return
	}
	if pureError {
		ui.Row().Key(key+"-err").Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space6)).Children(func() {
			buildSmallIcon(icons.TriangleAlert, 14, palDanger(r))
			ui.Text(errText).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(s.Palette.Danger), s.Grow(1), s.MinWidth(0)).Selectable()
		})
		return
	}

	partial := detail.State == delivery.TaskFailed || detail.State == delivery.TaskStopped
	hdrIcon, hdrCol := icons.CornerLeftUp, palFaint(r)
	if partial {
		hdrIcon, hdrCol = icons.TriangleAlert, palDanger(r)
	}
	hdrTextFn := func() string {
		if partial {
			return locales.SubagentsReportIncomplete()
		}
		if detail.Reported != nil && !*detail.Reported {
			return locales.SubagentsReportUnsent()
		}
		return locales.SubagentsReportHeading()
	}

	copyText := collabdata.BuildTaskReportCopyText(detail)
	c := ui.Current()
	now := c.Now()
	copiedSig := ui.NewSignal(now.Before(copiedUntil[detail.ID]))
	var cancelCopyTimer func()
	armCopyReset := func(d time.Duration) {
		if cancelCopyTimer != nil {
			cancelCopyTimer()
			cancelCopyTimer = nil
		}
		if d > 0 {
			cancelCopyTimer = c.After(d, func() { copiedSig.Set(false) })
		}
	}
	if copiedSig.Peek() {
		armCopyReset(copiedUntil[detail.ID].Sub(now))
	}
	ui.OnCleanup(func() { armCopyReset(0) })

	ui.Column().Key(key).Group().Style(
		s.Width(s.Fill), s.BorderWidth(1), s.Padding(theme.Space8, 14, 14, 14),
		s.Gap(theme.Space8), cardSurfaceAttr(r, partial),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			buildSmallIcon(hdrIcon, 13, hdrCol)
			ui.Text(hdrTextFn).Style(s.FontSize(theme.FontLabel), s.TextColor(hdrCol), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			if copyText != "" {
				buildReportCopyButton(r, key+"-copy", detail.ID, copyText, copiedSig, copiedUntil, armCopyReset)
			}
		})
		if partial && hasStructured {
			if note := collabdata.IncompleteReportNote(errText, answer); note != "" {
				ui.Text(note).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(s.Palette.Danger)).Selectable()
			}
		}
		if hasStructured {
			buildStructuredReportBody(r, key, sr, 0)
		} else if answer != "" {
			buildRichMarkdown(r, key+"-ans", answer)
		}
		if len(detail.YieldWarnings) > 0 {
			buildYieldWarningsBox(r, key+"-warns", detail.YieldWarnings)
		}
	})
}

func buildReportCopyButton(
	r ui.Reader[theme.Palette], key, taskID, copyText string,
	copiedSig *ui.Signal[bool], copiedUntil map[string]time.Time, armReset func(time.Duration),
) {
	labelFn := func() string {
		if copiedSig.Get() {
			return locales.CommonCopied()
		}
		return locales.SubagentsCopyReport()
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key: key, Label: labelFn, Tooltip: locales.CommonCopy,
		Tone: primitive.ToneBare, Radius: primitive.RadiusSM, Width: 22, Height: 22, Justify: s.Center,
		ExtraStyle: []s.Attr{
			s.Opacity(0), s.GroupHover(s.Opacity(1)), s.Focused(s.Opacity(1)), s.When(copiedSig, s.Opacity(1)),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Hover(s.Background(cur.CardHover), s.Opacity(1)) }),
			theme.HoverOf(r),
		},
		OnClick: func() {
			c := ui.Current()
			c.WriteClipboard(copyText)
			copiedUntil[taskID] = c.Now().Add(reportCopyHold)
			copiedSig.Set(true)
			armReset(reportCopyHold)
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Show(copiedSig.Get, func() {
				buildSmallIcon(icons.Check, 12, theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ok }))
			})
			ui.Show(func() bool { return !copiedSig.Get() }, func() { buildSmallIcon(icons.Copy, 12, palFaint(r)) })
		},
	})
}

func buildYieldWarningsBox(r ui.Reader[theme.Palette], key string, warnings []string) {
	ui.Column().Key(key).Style(
		s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space4), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Elevated), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			buildSmallIcon(icons.TriangleAlert, 12, palMuted(r))
			ui.Text(func() string { return locales.SubagentsYieldWarningsCount(len(warnings)) }).Style(
				s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.TextMuted),
			)
		})
		for idx, w := range warnings {
			ui.Text("• "+w).Key(fmt.Sprintf("%s-item-%d", key, idx)).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(palFaint(r)))
		}
	})
}

func buildStructuredReportBody(r ui.Reader[theme.Palette], keyBase string, sr collabdata.StructuredReport, depth int) {
	keyLabel := func(k string) func() string { return func() string { return structuredKeyLabel(k) } }
	if len(sr.Flags) > 0 {
		buildStructuredFlagsRow(r, keyBase, sr.Flags)
	}
	if sr.Summary != "" {
		buildRichMarkdown(r, keyBase+"-sum", sr.Summary)
	}
	for i, item := range sr.Scalars {
		ui.Row().Key(fmt.Sprintf("%s-kv-%d", keyBase, i)).Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Start)).Children(func() {
			buildFaintLabel(r, keyLabel(item.Key), s.NoShrink(true))
			buildSelectableText(item.Value, collabdata.LooksLikePathOrCommand(item.Value) || strings.EqualFold(item.Key, "command"), s.Grow(1), s.MinWidth(0))
		})
	}
	section := func(k string, headingFn func() string, body func()) {
		ui.Column().Key(k).Style(
			s.Width(s.Fill), s.Gap(theme.Space4), s.Padding(theme.Space6, 0, 0, 0),
			s.BorderWidth(1, 0, 0, 0), s.BorderColor(palLineSoft(r)),
		).Children(func() {
			buildFaintLabel(r, headingFn)
			body()
		})
	}
	for li, l := range sr.Lists {
		list := l
		if list.Empty {
			ui.Row().Key(fmt.Sprintf("%s-empty-%d", keyBase, li)).Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				buildFaintLabel(r, keyLabel(list.Key), s.NoShrink(true))
				buildFaintLabel(r, locales.SubagentsEmptyValue)
			})
			continue
		}
		section(fmt.Sprintf("%s-list-%d", keyBase, li), func() string {
			return fmt.Sprintf("%s · %d", structuredKeyLabel(list.Key), len(list.Records)+len(list.PlainItems))
		}, func() {
			for ri, rec := range list.Records {
				buildStructuredRecordRow(r, fmt.Sprintf("%s-l%d-r%d", keyBase, li, ri), ri, list.Ordered, rec, depth)
			}
			for _, item := range list.PlainItems {
				buildSelectableText("• "+item, collabdata.LooksLikePathOrCommand(item), s.LineHeight(1.45))
			}
		})
	}
	for ti, sc := range sr.LongTexts {
		idx, val := ti, sc.Value
		section(fmt.Sprintf("%s-txt-%d", keyBase, idx), keyLabel(sc.Key), func() {
			buildRichMarkdown(r, fmt.Sprintf("%s-txtmd-%d", keyBase, idx), val)
		})
	}
	for ni, nest := range sr.Nested {
		section(fmt.Sprintf("%s-nest-%d", keyBase, ni), keyLabel(nest.Key), func() {
			buildIndentBlock(r, theme.Space6, func() {
				buildStructuredReportBody(r, fmt.Sprintf("%s-n%d", keyBase, ni), nest.Body, depth+1)
			})
		})
	}
}

func buildStructuredFlagsRow(r ui.Reader[theme.Palette], keyBase string, flags []collabdata.StructuredFlag) {
	ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
		for i, fl := range flags {
			flag := fl
			if !flag.IsPassed {
				ui.Text(func() string {
					val := locales.SubagentsFlagNo()
					if flag.Value {
						val = locales.SubagentsFlagYes()
					}
					return fmt.Sprintf("%s · %s", structuredKeyLabel(flag.Key), val)
				}).Style(s.FontSize(theme.FontLabel), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				continue
			}
			ic, lbl := icons.Close, locales.SubagentsFlagFailed
			if flag.Value {
				ic, lbl = icons.Check, locales.SubagentsFlagPassed
			}
			buildTintedPill(r, fmt.Sprintf("%s-fl-%d", keyBase, i), ic, theme.FontLabel, lbl, func(cur theme.Palette) (s.Color, s.Color) {
				if flag.Value {
					return cur.Ok.Alpha(0.14), cur.Ok
				}
				return cur.Danger.Alpha(0.14), cur.Danger
			})
		}
	})
}

func buildStructuredRecordRow(r ui.Reader[theme.Palette], key string, ri int, ordered bool, rec collabdata.StructuredRecordItem, depth int) {
	rowAttrs := []s.Attr{s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Start), s.Padding(theme.Space8, 0)}
	if ri > 0 {
		rowAttrs = append(rowAttrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(palLineSoft(r)))
	}
	ui.Row().Key(key).Style(rowAttrs...).Children(func() {
		if ordered {
			ui.Box().Style(s.Width(16), s.NoShrink(true), s.Align(s.End)).Children(func() {
				ui.Text(strconv.Itoa(ri+1)).Style(s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontLabel), s.TextColor(palFaint(r)), s.SingleLine(true))
			})
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			if rec.Severity != "" || rec.Path != "" {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
					if sev := rec.Severity; sev != "" {
						buildTintedPill(r, key+"-sev", nil, theme.FontMicro, func() string { return severityLabel(sev) },
							func(cur theme.Palette) (s.Color, s.Color) { return severityColors(sev, cur) })
					}
					if rec.Path != "" {
						ui.Text(rec.Path).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(s.Palette.TextMuted)).Selectable()
					}
				})
			}
			if rec.Title != "" {
				ui.Text(rec.Title).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text)).Selectable()
			}
			if rec.Prose != "" {
				if strings.ContainsAny(rec.Prose, "`*_[]") {
					buildRichMarkdown(r, key+"-prose", rec.Prose)
				} else {
					ui.Text(rec.Prose).Style(s.FontSize(theme.FontLabel), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.45)).Selectable()
				}
			}
			for ti, tx := range rec.Texts {
				tItem := tx
				if strings.ContainsAny(tItem.Value, "`*_[]") {
					buildFaintLabel(r, func() string { return structuredKeyLabel(tItem.Key) })
					buildRichMarkdown(r, fmt.Sprintf("%s-tx-%d", key, ti), tItem.Value)
				} else {
					ui.RichText(func() {
						ui.Text(func() string { return structuredKeyLabel(tItem.Key) + " · " }).Style(s.FontSize(theme.FontLabel), s.TextColor(palFaint(r)))
						ui.Text(tItem.Value).Style(s.FontSize(theme.FontLabel), s.TextColor(s.Palette.TextMuted))
					}).Style(s.LineHeight(1.45))
				}
			}
			if len(rec.Chips) > 0 {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space4)).Children(func() {
					for _, ch := range rec.Chips {
						chip := ch
						display.Badge(display.BadgeSpec{Text: func() string { return chip }, Tone: display.BadgeNeutral, FontSize: theme.FontMicro})
					}
				})
			}
			if len(rec.Extras) > 0 {
				extras := rec.Extras
				ui.Text(func() string {
					parts := make([]string, 0, len(extras))
					for _, ex := range extras {
						parts = append(parts, fmt.Sprintf("%s %s", structuredKeyLabel(ex.Key), ex.Value))
					}
					return strings.Join(parts, " · ")
				}).Style(s.FontSize(theme.FontLabel), s.TextColor(palFaint(r))).Selectable()
			}
			for ni, n := range rec.Nested {
				nest := n
				buildIndentBlock(r, theme.Space4, func() {
					buildFaintLabel(r, func() string { return structuredKeyLabel(nest.Key) })
					buildStructuredReportBody(r, fmt.Sprintf("%s-rn-%d", key, ni), nest.Body, depth+1)
				})
			}
		})
	})
}
