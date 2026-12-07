// lsp_section.go 实现 5 大语言（TS/JS、Python、Go、Rust、C/C++）LSP 探测、
// Satin 方案 A 状态列表（纵向对齐状态列、一键复制路径）与渐进折叠安装命令抽屉。
package searchindex

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	corelsp "plume/internal/core/agent/runtime/lsp"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/theme"
)

const copyFeedbackDuration = 1600 * time.Millisecond

// AllLSPLanguages 列出设置页「语言服务（LSP）」卡片展示的 5 大语言顺序。
var AllLSPLanguages = []corelsp.Language{
	corelsp.LangTypeScript,
	corelsp.LangPython,
	corelsp.LangGo,
	corelsp.LangRust,
	corelsp.LangCPP,
}

// ProbeLSPServers 探测指定工作区下 5 大语言的 LSP 服务器可用路径与缺失安装指引。
func ProbeLSPServers(workspaceRoot string, host IndexHost) []LSPProbeStatus {
	if host.ProbeLSP != nil {
		return host.ProbeLSP(workspaceRoot)
	}
	activePID := map[corelsp.Language]int{}
	if host.ActiveLSPServers != nil {
		for _, srv := range host.ActiveLSPServers() {
			if srv.PID > 0 {
				activePID[srv.Language] = srv.PID
			}
		}
	}
	out := make([]LSPProbeStatus, 0, len(AllLSPLanguages))
	for _, lang := range AllLSPLanguages {
		item := LSPProbeStatus{
			Language:    lang,
			DisplayName: corelsp.LanguageDisplayName(lang),
			RunningPID:  activePID[lang],
		}
		spec, err := corelsp.ResolveServerSpec(workspaceRoot, lang, host.LSPOverrides, host.LSPEnvFunc, host.LSPLookPath)
		if err == nil {
			item.Found = true
			item.ServerName = spec.Name
			item.BinaryPath = spec.Command
		} else {
			item.Found = false
			item.InstallHint = corelsp.InstallHint(lang)
		}
		out = append(out, item)
	}
	return out
}

// RefreshLSPProbe 刷新工作区 5 大语言 LSP 探测结果；当 Host 提供 Update/RunAsync 时异步探测防卡顿，为 nil 时同步执行兼容无头单测。
func RefreshLSPProbe(st *IndexState, host IndexHost, wsRoot string) {
	if st == nil {
		return
	}
	if st.lspCancel != nil {
		st.lspCancel()
		st.lspCancel = nil
	}
	st.lspGen++
	gen := st.lspGen
	st.LSPLoaded = true
	if !shouldRunAsync(host) {
		st.LSPProbing = false
		st.LSPStatuses = ProbeLSPServers(wsRoot, host)
		return
	}
	st.LSPProbing = true
	ctx, cancel := context.WithCancel(hostBaseCtx(host))
	st.lspCancel = cancel
	dispatchAsync(host, func() {
		defer cancel()
		statuses := ProbeLSPServers(wsRoot, host)
		if ctx.Err() != nil {
			return
		}
		applyOnHostUI(host, func() {
			if st.lspGen != gen {
				return
			}
			st.LSPStatuses = statuses
			st.LSPProbing = false
			st.lspCancel = nil
		})
	})
}

func ensureLSPProbed(st *IndexState, host IndexHost, wsRoot string) {
	if st == nil || st.LSPLoaded {
		return
	}
	RefreshLSPProbe(st, host, wsRoot)
}

func copyIndexText(c *ui.Context, st *IndexState, host IndexHost, text, toastMsg string) {
	if text == "" {
		return
	}
	if host.OnCopyText != nil {
		host.OnCopyText(text, toastMsg)
	} else {
		c.WriteClipboard(text)
	}
	if st != nil {
		st.LastCopiedText = text
		st.LastCopiedAt = c.Now()
	}
}

func isRecentlyCopied(c *ui.Context, st *IndexState, text string) bool {
	if st == nil || text == "" || st.LastCopiedText != text || st.LastCopiedAt.IsZero() {
		return false
	}
	remaining := copyFeedbackDuration - c.Now().Sub(st.LastCopiedAt)
	if remaining <= 0 {
		return false
	}
	c.After(remaining)
	return true
}

func buildLSPSection(c *ui.Context, p theme.Palette, st *IndexState, host IndexHost, wsRoot string, lbl Labels, ic Icons) {
	reduced := host.Reduced || p.Reduced
	readyCount := 0
	for _, s := range st.LSPStatuses {
		if s.Found {
			readyCount++
		}
	}
	totalCount := len(st.LSPStatuses)
	if totalCount == 0 {
		totalCount = len(AllLSPLanguages)
	}

	ui.Column(c.Key("index-lsp-section")).FillWidth().Gap(theme.Space8).Children(func() {
		ui.Row(c.Key("index-lsp-head")).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Padding(0, theme.Space2).Children(func() {
			ui.Text(c, lbl.LSPTitle).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.InkMuted).SingleLine()
			display.Badge(c, p, display.BadgeSpec{
				Key:      "index-lsp-ready-summary",
				Text:     lbl.LSPReadySummary(readyCount, totalCount),
				Tone:     display.BadgeNeutral,
				FontSize: theme.FontMicro,
			})
			ui.Spacer(c)
			refreshLabel := lbl.LSPRefresh
			if st.LSPProbing {
				refreshLabel = lbl.LSPProbingText
			}
			action.Button(c, p, action.ButtonSpec{
				Key:      "index-lsp-refresh",
				Label:    refreshLabel,
				Icon:     ic.Refresh,
				Tone:     action.ToneGhost,
				Size:     action.SizeSM,
				Disabled: st.LSPProbing,
				OnClick: func() {
					RefreshLSPProbe(st, host, wsRoot)
				},
			})
		})

		ui.Column(c.Key("index-lsp-card")).FillWidth().Radius(p.RCard).Background(p.Card).
			Border(1, p.LineSoft).Dividers(1, p.LineSoft).Gap(1).Clip().Children(func() {
			for _, raw := range st.LSPStatuses {
				item := raw
				buildLSPRow(c, p, st, host, item, reduced, lbl, ic)
			}
		})
	})
}

func buildLSPRow(c *ui.Context, p theme.Palette, st *IndexState, host IndexHost, item LSPProbeStatus, reduced bool, lbl Labels, ic Icons) {
	meta := lspMetaFor(item.Language)
	langCol := lspLangColor(item.Language, p)
	expanded := !item.Found && st.ExpandedLSP != nil && st.ExpandedLSP[item.Language]
	winW, _ := c.Size()
	narrow := winW > 0 && winW < 560

	ui.Column(c.Key("index-lsp-row-" + string(item.Language))).FillWidth().Children(func() {
		row := ui.Row(c.Key("index-lsp-main-"+string(item.Language))).FillWidth().Wrap().
			Padding(theme.Space10, theme.Space16).GapX(theme.Space12).GapY(theme.Space8).AlignItems(ui.Center)
		bg := ui.Transparent
		if row.Hovered() {
			bg = p.CardHover.Alpha(theme.Lerp(0.60, 0.48, p.DarkMix))
		}
		p.Hover(row.Background(bg))

		row.Children(func() {
			ui.Row(c).Grow(1).Basis(180).MinWidth(0).MaxWidthPercent(100).AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
				chipBg := langCol.Alpha(theme.Lerp(0.12, 0.18, p.DarkMix))
				ui.Box(c).Size(26, 26).Radius(p.RSM).Background(chipBg).Center().Shrink(0).Children(func() {
					ui.Text(c, meta.Abbr).Font("monospace").FontSize(theme.FontMicro).
						FontWeight(theme.WeightSemibold).TextColor(langCol).SingleLine()
				})

				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).GapX(theme.Space6).GapY(2).Wrap().Children(func() {
						ui.Text(c, item.DisplayName).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine()
						if item.Found && item.ServerName != "" {
							ui.Box(c).Padding(1, theme.Space6).Radius(p.RXS).Background(p.Elevated).Shrink(0).Children(func() {
								ui.Text(c, item.ServerName).Font("monospace").FontSize(theme.FontMicro).TextColor(p.InkMuted).SingleLine()
							})
						}
						if item.Found && item.RunningPID > 0 {
							ui.Text(c, lbl.LSPRunningBadge(item.RunningPID)).Font("monospace").FontFeatures("tnum").
								FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine()
						}
					})

					if item.Found {
						pathEl := ui.Text(c, item.BinaryPath).Font("monospace").FontSize(theme.FontLabel).
							TextColor(p.InkFaint).SingleLine().Ellipsis("…")
						if item.BinaryPath != "" {
							pathEl.Tooltip(item.BinaryPath)
						}
					} else if meta.Expected != "" {
						ui.Text(c, lbl.LSPNeedsPrefix+meta.Expected).FontSize(theme.FontLabel).
							TextColor(p.InkFaint).SingleLine().Ellipsis("…")
					}
				})
			})

			buildLSPRowRight(c, p, st, host, item, expanded, narrow, lbl, ic)
		})

		if !item.Found {
			display.Collapse(c, "index-lsp-collapse-"+string(item.Language), expanded, reduced, func() {
				buildLSPInstallDrawer(c, p, st, host, item, meta, narrow, lbl, ic)
			})
		}
	})
}

func buildLSPRowRight(c *ui.Context, p theme.Palette, st *IndexState, host IndexHost, item LSPProbeStatus, expanded, narrow bool, lbl Labels, ic Icons) {
	ui.Row(c.Key("index-lsp-right-" + string(item.Language))).AlignItems(ui.Center).Gap(theme.Space10).Shrink(0).Children(func() {
		dotCol := p.Warning
		statusText := lbl.LSPMissingBadge
		statusFg := p.InkMuted
		if item.Found {
			dotCol = p.Ok
			statusText = lbl.LSPFoundBadge
			statusFg = p.Ink
		}
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space4).Shrink(0).Children(func() {
			feedback.StatusDot(c, 6, dotCol, false)
			ui.Text(c, statusText).FontSize(theme.FontCaption).TextColor(statusFg).SingleLine()
		})

		slot := ui.Row(c).Justify(ui.End).AlignItems(ui.Center).Shrink(0)
		if !narrow {
			slot.MinWidth(84)
		}
		slot.Children(func() {
			if item.Found {
				copied := isRecentlyCopied(c, st, item.BinaryPath)
				btnLabel := lbl.CopyPathAction
				btnIcon := ic.Copy
				if copied {
					btnLabel = lbl.CopiedStatus
					btnIcon = ic.CheckBold
				}
				action.Button(c, p, action.ButtonSpec{
					Key:      "index-lsp-copypath-" + string(item.Language),
					Label:    btnLabel,
					Icon:     btnIcon,
					IconSize: 11,
					Tone:     action.ToneGhost,
					Size:     action.SizeSM,
					Disabled: item.BinaryPath == "",
					OnClick: func() {
						copyIndexText(c, st, host, item.BinaryPath, lbl.CopyPathToast)
					},
				}).Label(fmt.Sprintf("%s · %s", lbl.CopyPathAction, item.DisplayName))
				return
			}

			btnLabel := lbl.LSPInstallGuideAction
			btnIcon := ic.ChevronDown
			tone := action.ToneOutline
			if expanded {
				btnLabel = lbl.LSPCollapseGuideAction
				btnIcon = ic.ChevronUp
				tone = action.ToneSecondary
			}
			action.Button(c, p, action.ButtonSpec{
				Key:      "index-lsp-toggle-" + string(item.Language),
				Label:    btnLabel,
				Icon:     btnIcon,
				IconSize: 11,
				Tone:     tone,
				Size:     action.SizeSM,
				OnClick: func() {
					st.ToggleLSPExpanded(item.Language)
				},
			}).Label(fmt.Sprintf("%s · %s", lbl.LSPInstallGuideAction, item.DisplayName)).Expanded(expanded)
		})
	})
}

func buildLSPInstallDrawer(c *ui.Context, p theme.Palette, st *IndexState, host IndexHost, item LSPProbeStatus, meta lspDisplayMeta, narrow bool, lbl Labels, ic Icons) {
	padLeft := float32(54)
	if narrow {
		padLeft = theme.Space16
	}
	drawerBg := p.Elevated.Alpha(theme.Lerp(0.36, 0.32, p.DarkMix))

	ui.Column(c.Key("index-lsp-drawer-"+string(item.Language))).FillWidth().
		Padding(theme.Space10, theme.Space16, theme.Space12, padLeft).Gap(theme.Space6).
		Background(drawerBg).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
		if len(meta.Commands) == 0 {
			if item.InstallHint != "" {
				ui.Text(c, item.InstallHint).FontSize(theme.FontLabel).LineHeight(1.45).TextColor(p.InkMuted)
			}
			return
		}
		ui.Text(c, lbl.LSPInstallGuideHint).FontSize(theme.FontLabel).LineHeight(1.45).TextColor(p.InkMuted)
		for idx, raw := range meta.Commands {
			cmd := raw
			buildLSPCommandLine(c, p, st, host, item.Language, idx, cmd, lbl, ic)
		}
	})
}

func buildLSPCommandLine(c *ui.Context, p theme.Palette, st *IndexState, host IndexHost, lang corelsp.Language, idx int, cmd lspInstallCmd, lbl Labels, ic Icons) {
	copied := isRecentlyCopied(c, st, cmd.Command)
	btnLabel := lbl.CopyAction
	btnIcon := ic.Copy
	if copied {
		btnLabel = lbl.CopiedStatus
		btnIcon = ic.CheckBold
	}

	ui.Row(c.Key(fmt.Sprintf("index-lsp-cmd-%s-%d", lang, idx))).FillWidth().
		Padding(theme.Space6, theme.Space8, theme.Space6, theme.Space10).Gap(theme.Space8).
		Radius(p.RSM).Background(p.Shell).Border(1, p.LineSoft).AlignItems(ui.Center).Children(func() {
		if cmd.Tag != "" {
			ui.Box(c).Padding(1, theme.Space6).Radius(p.RXS).Background(p.Elevated).Shrink(0).Children(func() {
				ui.Text(c, cmd.Tag).FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine()
			})
		}
		ui.Text(c, cmd.Command).Font("monospace").FontSize(theme.FontLabel).TextColor(p.Ink).
			SingleLine().Ellipsis("…").Tooltip(cmd.Command).Grow(1).MinWidth(0)
		action.Button(c, p, action.ButtonSpec{
			Key:      fmt.Sprintf("index-lsp-copy-%s-%d", lang, idx),
			Label:    btnLabel,
			Icon:     btnIcon,
			IconSize: 11,
			Tone:     action.ToneGhost,
			Size:     action.SizeXS,
			OnClick: func() {
				copyIndexText(c, st, host, cmd.Command, lbl.CopyCmdToast)
			},
		}).Label(fmt.Sprintf("%s · %s", lbl.CopyAction, cmd.Command))
	})
}
