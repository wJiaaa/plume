// lsp_section.go 实现 5 大语言（TS/JS、Python、Go、Rust、C/C++）LSP 服务器探测与状态卡片渲染。
package searchindex

import (
	"context"

	"github.com/egoist/mygo/ui"

	corelsp "plume/internal/core/agent/runtime/lsp"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

// AllLSPLanguages 列出设置页「语言服务（LSP）探测状态」卡片展示的 5 大语言顺序。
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

func buildLSPSection(c *ui.Context, p theme.Palette, st *IndexState, host IndexHost, wsRoot string, lbl Labels, ic Icons) {
	ui.Column(c.Key("index-lsp-card")).FillWidth().Radius(p.RCard).Background(p.Card).
		Border(1, p.LineSoft).Clip().Children(func() {
		ui.Row(c.Key("index-lsp-head")).FillWidth().Padding(theme.Space12, theme.Space16).
			AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, lbl.LSPTitle).FontSize(theme.FontH3).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				ui.Text(c, lbl.LSPSubtitle).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkMuted)
			})
			action.Button(c, p, action.ButtonSpec{
				Key:      "index-lsp-refresh",
				Label:    lbl.LSPRefresh,
				Icon:     ic.Refresh,
				Tone:     action.ToneOutline,
				Size:     action.SizeSM,
				Disabled: st.LSPProbing,
				OnClick: func() {
					RefreshLSPProbe(st, host, wsRoot)
				},
			})
		})

		for _, raw := range st.LSPStatuses {
			item := raw
			buildLSPRow(c, p, item, lbl)
		}
	})
}

func buildLSPRow(c *ui.Context, p theme.Palette, item LSPProbeStatus, lbl Labels) {
	ui.Column(c.Key("index-lsp-row-"+string(item.Language))).FillWidth().
		Padding(theme.Space10, theme.Space16).Gap(theme.Space4).
		BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
			ui.Text(c, item.DisplayName).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			if item.Found {
				display.Badge(c, p, display.BadgeSpec{Text: lbl.LSPFoundBadge, Tone: display.BadgeSuccess, Dot: true})
				if item.ServerName != "" {
					display.Badge(c, p, display.BadgeSpec{Text: item.ServerName, Tone: display.BadgeInfo})
				}
				if item.RunningPID > 0 {
					display.Badge(c, p, display.BadgeSpec{Text: lbl.LSPRunningBadge(item.RunningPID), Tone: display.BadgeNeutral})
				}
			} else {
				display.Badge(c, p, display.BadgeSpec{Text: lbl.LSPMissingBadge, Tone: display.BadgeWarning, Dot: true})
			}
		})
		if item.Found {
			ui.Text(c, item.BinaryPath).Font("monospace").FontSize(theme.FontCaption).TextColor(p.InkMuted).SingleLine().Ellipsis("…")
		} else if item.InstallHint != "" {
			ui.Text(c, item.InstallHint).Font("monospace").FontSize(theme.FontLabel).LineHeight(1.45).TextColor(p.InkFaint)
		}
	})
}
