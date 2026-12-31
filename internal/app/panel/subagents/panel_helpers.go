// panel_helpers.go 提供子智能体面板共用的多语文案封装、响应式色板提取、
// 胶囊与 Markdown 渲染组件、条件节拍器及受控 UI 线程调度辅助。
package subagents

import (
	"cmp"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

var structuredKeyLocaleFns = map[string]func() string{
	"summary":      locales.SubagentsKeySummary,
	"conclusion":   locales.SubagentsKeyConclusion,
	"findings":     locales.SubagentsKeyFindings,
	"files":        locales.SubagentsKeyFiles,
	"architecture": locales.SubagentsKeyArchitecture,
	"report":       locales.SubagentsKeyReport,
	"failures":     locales.SubagentsKeyFailures,
	"command":      locales.SubagentsKeyCommand,
	"steps":        locales.SubagentsKeySteps,
	"stages":       locales.SubagentsKeyStages,
	"plan":         locales.SubagentsKeyPlan,
	"risks":        locales.SubagentsKeyRisks,
	"unknowns":     locales.SubagentsKeyUnknowns,
	"problem":      locales.SubagentsKeyProblem,
	"failure":      locales.SubagentsKeyFailure,
	"why":          locales.SubagentsKeyWhy,
	"message":      locales.SubagentsKeyMessage,
	"location":     locales.SubagentsKeyLocation,
	"name":         locales.SubagentsKeyName,
	"what":         locales.SubagentsKeyWhat,
	"passed":       locales.SubagentsKeyPassed,
	"verdict":      locales.SubagentsKeyVerdict,
}

var severityLocaleFns = map[string]func() string{
	"critical": locales.SubagentsSeverityCritical,
	"blocker":  locales.SubagentsSeverityCritical,
	"p0":       locales.SubagentsSeverityCritical,
	"high":     locales.SubagentsSeverityHigh,
	"p1":       locales.SubagentsSeverityHigh,
	"error":    locales.SubagentsSeverityError,
	"medium":   locales.SubagentsSeverityMedium,
	"moderate": locales.SubagentsSeverityMedium,
	"p2":       locales.SubagentsSeverityMedium,
	"warning":  locales.SubagentsSeverityWarning,
	"warn":     locales.SubagentsSeverityWarning,
	"low":      locales.SubagentsSeverityLow,
	"minor":    locales.SubagentsSeverityLow,
	"p3":       locales.SubagentsSeverityLow,
	"info":     locales.SubagentsSeverityInfo,
	"note":     locales.SubagentsSeverityNote,
}

func headerMetaText(snap collabdata.TaskSnapshot, now time.Time) string {
	var parts []string
	startMs := snap.StartedAt
	if startMs <= 0 {
		startMs = snap.CreatedAt
	}
	if snap.State != delivery.TaskQueued && startMs > 0 {
		end := now
		if !snap.State.IsActive() && snap.FinishedAt >= startMs {
			end = time.UnixMilli(snap.FinishedAt)
		}
		if dur := collabdata.FormatElapsed(end.Sub(time.UnixMilli(startMs))); dur != "" {
			if snap.State.IsActive() {
				parts = append(parts, locales.SubagentsElapsedRunning(dur))
			} else {
				parts = append(parts, locales.SubagentsElapsedDone(dur))
			}
		}
	}
	if snap.State != delivery.TaskQueued {
		parts = append(parts, locales.SubagentsCallCount(snap.ToolCallCount))
	}
	return strings.Join(parts, " · ")
}

func wayBackDraftText(d collabdata.TaskSnapshot) string {
	agent := collabdata.NormalizeAgentName(d.Agent)
	desc := cmp.Or(strings.TrimSpace(d.Description), "@"+agent)
	if d.Resumable {
		return locales.SubagentsWayBackDraftResume(agent, d.ID, desc)
	}
	head := locales.SubagentsWayBackDraftFresh(agent, desc)
	if prompt := strings.TrimSpace(d.Prompt); prompt != "" {
		return head + "\n\n" + prompt
	}
	return head
}

func severityLabel(sev string) string {
	if fn, ok := severityLocaleFns[strings.ToLower(strings.TrimSpace(sev))]; ok {
		return fn()
	}
	return strings.ToUpper(strings.TrimSpace(sev))
}

func structuredKeyLabel(key string) string {
	trimmed := strings.TrimSpace(key)
	if fn, ok := structuredKeyLocaleFns[strings.ToLower(trimmed)]; ok {
		return fn()
	}
	return collabdata.HumanizeStructuredKey(trimmed)
}

func postToUI(c *ui.Context, alive *bool, fn func()) {
	if fn == nil {
		return
	}
	run := func() {
		if alive == nil || *alive {
			fn()
		}
	}
	if c != nil {
		c.Post(run)
		return
	}
	run()
}

func mountSecondTicker(activeFn func() bool) *ui.Signal[uint64] {
	tickSig, c := ui.NewSignal[uint64](0), ui.Current()
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	var schedule func()
	schedule = func() {
		stop()
		cancel = c.After(time.Second, func() {
			if activeFn != nil && !ui.Untrack(activeFn) {
				stop()
				return
			}
			tickSig.Update(func(v uint64) uint64 { return v + 1 })
			schedule()
		})
	}
	ui.OnCleanup(stop)
	if activeFn == nil {
		schedule()
		return tickSig
	}
	ui.Watch(activeFn, func(active, _ bool) {
		if active && cancel == nil {
			schedule()
		} else if !active {
			stop()
		}
	})
	return tickSig
}

func palInk(r ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(r, func(p theme.Palette) s.Color { return p.Ink })
}

func palMuted(r ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(r, func(p theme.Palette) s.Color { return p.InkMuted })
}

func palFaint(r ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(r, func(p theme.Palette) s.Color { return p.InkFaint })
}

func palDanger(r ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(r, func(p theme.Palette) s.Color { return p.Danger })
}

func palLineSoft(r ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(r, func(p theme.Palette) s.Color { return p.LineSoft })
}

func cardSurfaceAttr(r ui.Reader[theme.Palette], danger bool) s.Attr {
	return theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		border := cur.LineSoft
		if danger {
			border = cur.Danger.Alpha(0.55)
		}
		return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(border))
	})
}

func headerBadgeColors(st delivery.TaskState, stopping, waiting, reconnecting bool, pal theme.Palette) (bg, fg s.Color) {
	switch {
	case st == delivery.TaskFailed:
		return pal.Danger.Alpha(0.14), pal.Danger
	case stopping:
		return pal.Warning.Alpha(0.14), pal.Warning
	case waiting:
		return pal.Accent.Alpha(0.14), pal.Accent
	case reconnecting:
		return pal.Warning.Alpha(0.14), pal.Warning
	case st == delivery.TaskDone:
		return pal.Ok.Alpha(0.14), pal.Ok
	case st == delivery.TaskRunning:
		return pal.Ink.Alpha(0.08), pal.InkMuted
	default:
		return pal.Ink.Alpha(0.06), pal.InkFaint
	}
}

func severityColors(sev string, pal theme.Palette) (bg, fg s.Color) {
	if rank := collabdata.StructuredSeverityRank(sev); rank <= 2 {
		return pal.Danger.Alpha(0.14), pal.Danger
	} else if rank <= 4 {
		return pal.Ink.Alpha(0.10), pal.Ink
	}
	return pal.Ink.Alpha(0.06), pal.InkMuted
}

func buildTintedPill(
	r ui.Reader[theme.Palette], key string, ic *ui.SVG, fontSize float32,
	labelFn func() string, colorPair func(theme.Palette) (bg, fg s.Color),
) {
	fgCol := theme.ColorOf(r, func(cur theme.Palette) s.Color {
		_, fg := colorPair(cur)
		return fg
	})
	pad := s.Padding(1, theme.Space6)
	if ic != nil {
		pad = s.Padding(theme.Space2, theme.Space8)
	}
	ui.Row().Key(key).Style(s.NoShrink(true), pad, s.Gap(theme.Space4), s.Align(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			bg, _ := colorPair(cur)
			return s.Of(s.Radius(cur.RSM), s.Background(bg))
		})).Children(func() {
		if ic != nil {
			buildSmallIcon(ic, 12, fgCol)
		}
		ui.Text(labelFn).Style(s.FontSize(fontSize), s.FontWeight(theme.WeightMedium), s.TextColor(fgCol), s.SingleLine(true))
	})
}

func buildIndentBlock(r ui.Reader[theme.Palette], gap float32, body func()) {
	ui.Column().Style(
		s.Width(s.Fill), s.Gap(gap), s.Padding(theme.Space2, 0, 0, theme.Space10),
		s.BorderWidth(0, 0, 0, 2), s.BorderColor(palLineSoft(r)),
	).Children(body)
}

func buildSelectableText(text string, mono bool, extra ...s.Attr) {
	attrs := append([]s.Attr{s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Text)}, extra...)
	if mono {
		attrs = append(attrs, s.Font("monospace"))
	}
	ui.Text(text).Style(attrs...).Selectable()
}

func buildRichMarkdown(r ui.Reader[theme.Palette], key, text string) {
	opts := &markdown.Options{
		HardBreaks: true,
		Theme: func() *markdown.Theme {
			cur := r.Get()
			return &markdown.Theme{
				FontSize: theme.FontCaption, LineHeight: 1.5, CodeFont: "monospace", CodeLineHeight: 1.4,
				Text: cur.Ink, Muted: cur.InkMuted, Link: cur.Accent, Strong: cur.Ink,
				StrongWeight: int(theme.WeightSemibold), Deleted: cur.InkMuted,
				Code: cur.Ink, CodeBackground: cur.Ink.Alpha(theme.Lerp(0.05, 0.075, cur.DarkMix)), CodeSize: 0.86,
				CodePaddingX: 5, CodeRadius: 5.5, InlineCodeMargin: 0.22,
				BlockSpacing: 0.65, ItemSpacing: 0.25, QuoteBar: cur.Line, QuoteText: cur.InkMuted, QuoteBarWidth: 2,
				Rule: cur.LineSoft, CodeBlockBackground: cur.Elevated, CodeBlockBorder: cur.LineSoft,
				CodeBlockRadius: cur.RSM, CodeBlockPadding: 0.75, TableBorder: cur.LineSoft, TableHeader: cur.Elevated,
			}
		},
	}
	markdown.View(text, opts).Key(key)
}

func buildSmallIcon(ic *ui.SVG, size float32, colorFn func() s.Color) {
	ui.Icon(ic).Style(s.Width(size), s.Height(size), s.TextColor(colorFn), s.NoShrink(true))
}

func buildFaintLabel(r ui.Reader[theme.Palette], textFn func() string, extra ...s.Attr) {
	attrs := append([]s.Attr{s.FontSize(theme.FontLabel), s.TextColor(palFaint(r)), s.SingleLine(true)}, extra...)
	ui.Text(textFn).Style(attrs...)
}
