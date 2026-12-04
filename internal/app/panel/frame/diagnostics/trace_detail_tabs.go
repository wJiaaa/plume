// trace_detail_tabs.go 渲染调用轨迹详情抽屉中的钩子经过层级、元信息表、原始记录 JSON 与带复制按钮的代码块。
package diagnostics

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/theme"
)

func buildHookLayersSection(c *ui.Context, p theme.Palette, hooks []corediag.HookTraceEntry, lbl Labels) {
	if len(hooks) == 0 {
		return
	}
	ui.Column(c.Key("diag-detail-hooks")).FillWidth().Gap(theme.Space6).Children(func() {
		ui.Text(c, lbl.HooksTitle).FontSize(theme.FontCaption).TextColor(p.InkFaint)
		for idx, hk := range hooks {
			ui.Column(c.Key(fmt.Sprintf("diag-hook-%d", idx))).FillWidth().Gap(theme.Space2).Children(func() {
				ui.Text(c, hk.Hook).Font("monospace").FontSize(theme.FontCaption).TextColor(p.InkMuted)
				ui.Column(c).FillWidth().Padding(theme.Space2, 0, theme.Space2, theme.Space10).
					BorderWidth(0, 0, 0, 1).BorderColor(p.LineSoft).Gap(theme.Space2).Children(func() {
					for _, layer := range hk.Layers {
						var parts []string
						switch layer.Outcome {
						case "answered":
							parts = append(parts, lbl.HookAnswered)
						case "failed":
							parts = append(parts, lbl.HookFailed)
						default:
							parts = append(parts, lbl.HookNext)
						}
						if layer.ChangedInput {
							parts = append(parts, lbl.HookChgIn)
						}
						if layer.ChangedOutput {
							parts = append(parts, lbl.HookChgOut)
						}
						col := p.InkMuted
						if layer.Outcome == "failed" {
							col = p.Danger
						}
						line := fmt.Sprintf("%s · %d · %s", layer.Plugin, layer.Order, strings.Join(parts, "，"))
						ui.Text(c, line).FontSize(theme.FontCaption).TextColor(col)
					}
					ui.Text(c, hookInnerText(hk, lbl)).FontSize(theme.FontCaption).TextColor(p.InkFaint)
				})
			})
		}
	})
}

func hookInnerText(hk corediag.HookTraceEntry, lbl Labels) string {
	if hk.Hook == "tool.approve" {
		if hk.Inner == "ran" {
			return lbl.HookAsked
		}
		return lbl.HookNotAsked
	}
	switch hk.Inner {
	case "ran":
		return lbl.HookRan
	case "stopped":
		return lbl.HookStopped
	default:
		return lbl.HookUnreached
	}
}

func buildDetailInfoTab(c *ui.Context, p theme.Palette, entry corediag.Entry, host TraceHost, lbl Labels, ic Icons) {
	facts := [][2]string{
		{lbl.StatusLabel, statusFact(entry.Status, lbl)},
		{lbl.ProviderLabel, entry.Provider},
		{lbl.ModelLabel, entry.Model},
		{lbl.CallIDLabel, entry.CallID},
		{lbl.RequestID, entry.RequestID},
		{lbl.StartedLabel, FormatMillisDateTime(entry.StartedAt)},
		{lbl.EndedLabel, FormatMillisDateTime(entry.FinishedAt)},
		{lbl.ElapsedLabel, durationFact(entry.DurationMs)},
	}
	ui.Column(c.Key("diag-detail-facts")).FillWidth().Gap(theme.Space4).Children(func() {
		for _, pair := range facts {
			if strings.TrimSpace(pair[1]) == "" {
				continue
			}
			ui.Row(c).FillWidth().Gap(theme.Space12).AlignItems(ui.Start).Children(func() {
				ui.Text(c, pair[0]).Width(72).FontSize(theme.FontCaption).TextColor(p.InkFaint).Shrink(0)
				ui.Text(c, pair[1]).FontSize(theme.FontCaption).TextColor(p.Ink).Grow(1).MinWidth(0)
			})
		}
	})
	if entry.Usage != nil {
		if raw, err := json.MarshalIndent(entry.Usage, "", "  "); err == nil {
			buildDetailCodeBlock(c, p, "usage", lbl.TokensLabel, string(raw), host, lbl, ic)
		}
	}
}

func buildDetailRawTab(c *ui.Context, p theme.Palette, entry corediag.Entry, host TraceHost, lbl Labels, ic Icons) {
	raw, err := corediag.ExportJSON([]corediag.Entry{entry})
	if err != nil {
		ui.Text(c, err.Error()).FontSize(theme.FontCaption).TextColor(p.Danger)
		return
	}
	buildDetailCodeBlock(c, p, "raw", lbl.TabRaw, string(raw), host, lbl, ic)
}

func buildDetailCodeBlock(c *ui.Context, p theme.Palette, key, title, text string, host TraceHost, lbl Labels, _ Icons) {
	if strings.TrimSpace(text) == "" {
		return
	}
	ui.Column(c.Key("diag-detail-blk-" + key)).FillWidth().Gap(theme.Space4).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(theme.FontCaption).TextColor(p.InkFaint).Grow(1).MinWidth(0)
			action.CopyButton(c, p, action.CopySpec{
				Key:      "diag-detail-copy-" + key,
				Label:    lbl.Copy,
				Tooltip:  lbl.Copy,
				Text:     text,
				Size:     theme.HeightXS,
				IconSize: 12,
				Radius:   p.RSM,
				OnWrite:  host.OnCopyText,
			})
		})
		ui.Box(c).FillWidth().Radius(p.RSM).Background(p.CodeBg).Border(1, p.LineSoft).
			Padding(theme.Space8).Children(func() {
			ui.Text(c, text).Font("monospace").FontSize(theme.FontLabel).LineHeight(1.45).TextColor(p.CodeFg)
		})
	})
}

func statusFact(st corediag.Status, lbl Labels) string {
	if st == "" {
		return ""
	}
	return lbl.StatusText(st)
}

func durationFact(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return FormatDurationMs(ms)
}
