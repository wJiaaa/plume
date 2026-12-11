// trace_detail_tabs.go 渲染调用轨迹详情抽屉中的钩子经过层级、元信息表、原始记录 JSON 与带复制按钮的代码块。
package diagnostics

import (
	"encoding/json"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/theme"
)

func buildHookLayersSection(hooks []corediag.HookTraceEntry) {
	if len(hooks) == 0 {
		return
	}
	pal := theme.Reader()
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	inkMuted := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	danger := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Danger })
	ui.Column().Key("diag-detail-hooks").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
		ui.Text(locales.DiagHooksTitle).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
		for idx, hk := range hooks {
			ui.Column().Key(fmt.Sprintf("diag-hook-%d", idx)).Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
				ui.Text(hk.Hook).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.TextColor(inkMuted))
				ui.Column().Style(
					s.Width(s.Fill), s.Padding(theme.Space2, 0, theme.Space2, theme.Space10),
					s.BorderWidth(0, 0, 0, 1), s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })), s.Gap(theme.Space2),
				).Children(func() {
					for _, layer := range hk.Layers {
						var parts []string
						switch layer.Outcome {
						case "answered":
							parts = append(parts, locales.DiagHookAnswered())
						case "failed":
							parts = append(parts, locales.DiagHookFailed())
						default:
							parts = append(parts, locales.DiagHookNext())
						}
						if layer.ChangedInput {
							parts = append(parts, locales.DiagHookChgIn())
						}
						if layer.ChangedOutput {
							parts = append(parts, locales.DiagHookChgOut())
						}
						col := inkMuted
						if layer.Outcome == "failed" {
							col = danger
						}
						line := fmt.Sprintf("%s · %d · %s", layer.Plugin, layer.Order, strings.Join(parts, "，"))
						ui.Text(line).Style(s.FontSize(theme.FontCaption), s.TextColor(col))
					}
					ui.Text(hookInnerText(hk)).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
				})
			})
		}
	})
}

func hookInnerText(hk corediag.HookTraceEntry) string {
	if hk.Hook == "tool.approve" {
		if hk.Inner == "ran" {
			return locales.DiagHookAsked()
		}
		return locales.DiagHookNotAsked()
	}
	switch hk.Inner {
	case "ran":
		return locales.DiagHookRan()
	case "stopped":
		return locales.DiagHookStopped()
	default:
		return locales.DiagHookUnreached()
	}
}

func buildDetailInfoTab(entry corediag.Entry, host TraceHost, ic Icons) {
	pal := theme.Reader()
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ink := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	facts := [][2]string{
		{locales.DiagStatusLabel(), statusFact(entry.Status)},
		{locales.DiagProviderLabel(), entry.Provider},
		{locales.DiagModelLabel(), entry.Model},
		{locales.DiagCallIDLabel(), entry.CallID},
		{locales.DiagRequestID(), entry.RequestID},
		{locales.DiagStartedLabel(), FormatMillisDateTime(entry.StartedAt)},
		{locales.DiagEndedLabel(), FormatMillisDateTime(entry.FinishedAt)},
		{locales.DiagElapsedLabel(), durationFact(entry.DurationMs)},
	}
	ui.Column().Key("diag-detail-facts").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
		for _, pair := range facts {
			if strings.TrimSpace(pair[1]) == "" {
				continue
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Align(s.Start)).Children(func() {
				ui.Text(pair[0]).Style(s.Width(72), s.FontSize(theme.FontCaption), s.TextColor(inkFaint), s.NoShrink(true))
				ui.Text(pair[1]).Style(s.FontSize(theme.FontCaption), s.TextColor(ink), s.Grow(1), s.MinWidth(0))
			})
		}
	})
	if entry.Usage != nil {
		if raw, err := json.MarshalIndent(entry.Usage, "", "  "); err == nil {
			buildDetailCodeBlock("usage", locales.DiagTokensLabel(), string(raw), host, ic)
		}
	}
}

func buildDetailRawTab(entry corediag.Entry, host TraceHost, ic Icons) {
	pal := theme.Reader()
	raw, err := corediag.ExportJSON([]corediag.Entry{entry})
	if err != nil {
		ui.Text(err.Error()).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Danger })))
		return
	}
	buildDetailCodeBlock("raw", locales.DiagTabRaw(), string(raw), host, ic)
}

func buildDetailCodeBlock(key, title, text string, host TraceHost, _ Icons) {
	if strings.TrimSpace(text) == "" {
		return
	}
	pal := theme.Reader()
	ui.Column().Key("diag-detail-blk-"+key).Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Text(title).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.Grow(1), s.MinWidth(0))
			action.CopyButton(action.CopySpec{
				Key:      "diag-detail-copy-" + key,
				Label:    locales.DiagCopy(),
				Tooltip:  locales.DiagCopy(),
				Text:     func() string { return text },
				Size:     theme.HeightXS,
				IconSize: 12,
				OnWrite:  host.OnCopyText,
			})
		})
		ui.Box().Style(
			s.Width(s.Fill), s.BorderWidth(1), s.Padding(theme.Space8),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RSM), s.Background(cur.CodeBg), s.BorderColor(cur.LineSoft))
			}),
		).Children(func() {
			ui.Text(text).Style(
				s.Font("monospace"),
				s.FontSize(theme.FontLabel),
				s.LineHeight(1.45),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.CodeFg })),
			)
		})
	})
}

func statusFact(st corediag.Status) string {
	if st == "" {
		return ""
	}
	return diagStatusText(st)
}

func durationFact(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return FormatDurationMs(ms)
}

func traceStatusColor(p theme.Palette, st corediag.Status) s.Color {
	switch st {
	case corediag.StatusRunning:
		return p.Accent
	case corediag.StatusDone:
		return p.Ok
	case corediag.StatusError:
		return p.Danger
	case corediag.StatusCancelled, corediag.StatusInterrupted:
		return p.Warning
	default:
		return p.InkFaint
	}
}
