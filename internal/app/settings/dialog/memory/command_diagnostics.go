// command_diagnostics.go 提供可嵌入「设置 › 命令」页的轻量只读诊断片段 BuildCommandDiagnosticsSection：
// 展示 skills.CommandManager 扫描的 4 目录优先级（兼读 ~/.plume-mygo 与 ~/.claude）、遮蔽来源、加载错明细与内置只读命令列表。
package memory

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/commands"
	"plume/internal/core/commands/skills"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

const defaultCommandDiagCacheTTL = 2 * time.Second

type commandDiagSnapshot struct {
	result    skills.CommandLoadResult
	sources   []commands.Source
	dirExists []bool
}

func sameCommandDiagSnapshot(a, b commandDiagSnapshot) bool {
	return slices.Equal(a.sources, b.sources) &&
		slices.Equal(a.dirExists, b.dirExists) &&
		slices.Equal(a.result.Items, b.result.Items) &&
		slices.Equal(a.result.Shadows, b.result.Shadows) &&
		slices.Equal(a.result.Diagnostics, b.result.Diagnostics)
}

// BuildCommandDiagnosticsSection 渲染可嵌入「设置 › 命令」页的轻量只读诊断区块。
// 通过组件级信号、TTL 定时刷新与可选工作区监听避免高频重扫。
func BuildCommandDiagnosticsSection(host CommandDiagnosticsHost) {
	c := ui.Current()
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	appDataDir := strings.TrimSpace(host.AppDataDir)
	claudeHome := strings.TrimSpace(host.ClaudeHome)
	if host.Manager != nil {
		if appDataDir == "" {
			appDataDir = host.Manager.AppDataDir
		}
		if claudeHome == "" {
			claudeHome = host.Manager.ClaudeHome
		}
	}
	ttl := host.CacheTTL
	if ttl <= 0 {
		ttl = defaultCommandDiagCacheTTL
	}

	readWS := func() string {
		if host.WorkspaceDirFunc != nil {
			return host.WorkspaceDirFunc()
		}
		return host.WorkspaceDir
	}

	scanOnce := func(rawWS string) commandDiagSnapshot {
		wsClean := commands.IsAbsoluteProject(rawWS)
		var res skills.CommandLoadResult
		switch {
		case host.Result != nil:
			res = *host.Result
		case host.Manager != nil:
			res = host.Manager.List(rawWS)
		default:
			res = skills.LoadCommands(skills.CommandLoadOptions{
				AppDataDir:   appDataDir,
				WorkspaceDir: wsClean,
				ClaudeHome:   claudeHome,
			})
		}
		sources := skills.CommandSources(appDataDir, wsClean, claudeHome)
		flags := probeCommandDirs(sources)
		if host.OnScan != nil {
			host.OnScan()
		}
		return commandDiagSnapshot{result: res, sources: sources, dirExists: flags}
	}

	initWS := ui.Untrack(readWS)
	snapSig := ui.NewSignalFunc(scanOnce(initWS), sameCommandDiagSnapshot)
	snapRev := ui.NewSignal(uint64(0))

	var cancelTTL func()
	var scheduleTTL func()
	runScan := func(rawWS string) {
		next := scanOnce(rawWS)
		if !sameCommandDiagSnapshot(snapSig.Peek(), next) {
			snapSig.Set(next)
			snapRev.Set(snapRev.Peek() + 1)
		}
		scheduleTTL()
	}
	scheduleTTL = func() {
		if cancelTTL != nil {
			cancelTTL()
			cancelTTL = nil
		}
		cancelTTL = c.After(ttl, func() {
			cancelTTL = nil
			runScan(ui.Untrack(readWS))
		})
	}
	scheduleTTL()
	ui.OnCleanup(func() {
		if cancelTTL != nil {
			cancelTTL()
			cancelTTL = nil
		}
	})

	if host.WorkspaceDirFunc != nil {
		lastWS := initWS
		ui.Watch(host.WorkspaceDirFunc, func(nextWS, _ string) {
			if nextWS == lastWS {
				return
			}
			lastWS = nextWS
			runScan(nextWS)
		})
	}

	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	ui.Column().Key("cmd-diag-section").Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space8)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Text(lbl.CmdDiagTitle).Style(s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold), s.TextColor(ink))
				ui.Text(lbl.CmdDiagSubtitle).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(inkMuted))
			})
			action.IconButton(action.IconSpec{
				Key:      "cmd-diag-refresh-btn",
				Icon:     ic.Refresh,
				Label:    func() string { return lbl.Refresh + "命令诊断" },
				Tooltip:  func() string { return lbl.Refresh },
				Size:     theme.HeightMD,
				IconSize: 13.5,
				Tone:     action.IconToneMuted,
				OnClick: func() {
					runScan(ui.Untrack(readWS))
				},
			})
		})

		ui.DynamicOn(snapRev.Get, func(uint64) {
			snap := snapSig.Peek()
			builtins := make([]skills.CommandItem, 0, len(snap.result.Items))
			for _, item := range snap.result.Items {
				if item.Builtin {
					builtins = append(builtins, item)
				}
			}
			buildCommandSourcesCard(r, snap.sources, snap.dirExists, host.OnOpenDir, lbl, ic)
			buildCommandShadowsCard(r, snap.result.Shadows, lbl)
			buildCommandErrorsCard(r, snap.result.Diagnostics, lbl)
			buildCommandBuiltinsCard(r, builtins, lbl, ic)
		})
	})
}

func probeCommandDirs(sources []commands.Source) []bool {
	flags := make([]bool, len(sources))
	for i, src := range sources {
		flags[i] = dirExists(src.Dir)
	}
	return flags
}

func diagCardStyle(r ui.Reader[theme.Palette]) s.Attr {
	return s.Of(
		s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	)
}

func buildCommandSourcesCard(r ui.Reader[theme.Palette], sources []commands.Source, existsFlags []bool, onOpenDir func(string), lbl Labels, ic Icons) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })
	ui.Column().Key("cmd-diag-sources-card").Style(diagCardStyle(r)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space16), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Text(lbl.CmdSourcesTitle).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightSemibold), s.TextColor(ink))
			ui.Text(strconv.Itoa(len(sources))).Style(s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontLabel), s.TextColor(inkFaint))
		})
		for idx, src := range sources {
			dir := src.Dir
			exists := idx < len(existsFlags) && existsFlags[idx]
			row := ui.Row().Key(fmt.Sprintf("cmd-diag-src-%d", idx)).Style(
				s.Width(s.Fill), s.Padding(theme.Space8, theme.Space16), s.Align(s.Center), s.Gap(theme.Space8),
				s.BorderColor(lineSoft), s.BorderWidth(1, 0, 0, 0),
			)
			row.Children(func() {
				display.Badge(display.BadgeSpec{
					Text: func() string { return fmt.Sprintf("#%d", idx+1) },
					Tone: display.BadgeInfo,
				})
				display.Badge(display.BadgeSpec{
					Text: func() string { return sourceOriginBadge(src.Scope, src.Origin) },
					Tone: display.BadgeNeutral,
				})
				ui.Text(dir).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(inkMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
				if exists {
					display.Badge(display.BadgeSpec{
						Text: func() string { return lbl.CmdDirExistsBadge },
						Tone: display.BadgeSuccess,
						Dot:  true,
					})
				} else {
					display.Badge(display.BadgeSpec{
						Text: func() string { return lbl.CmdDirMissingBadge },
						Tone: display.BadgeNeutral,
					})
				}
				if onOpenDir != nil {
					action.IconButton(action.IconSpec{
						Key:      fmt.Sprintf("cmd-diag-open-src-%d", idx),
						Icon:     ic.FolderOpen,
						Label:    func() string { return "打开目录 " + dir },
						Size:     theme.HeightSM,
						IconSize: 13,
						Tone:     action.IconToneMuted,
						OnClick:  func() { onOpenDir(dir) },
					})
				}
			})
		}
	})
}

func buildCommandShadowsCard(r ui.Reader[theme.Palette], shadows []skills.CommandShadow, lbl Labels) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })
	ui.Column().Key("cmd-diag-shadows-card").Style(diagCardStyle(r)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space16), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Text(lbl.CmdShadowsTitle).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightSemibold), s.TextColor(ink))
			ui.Text(strconv.Itoa(len(shadows))).Style(s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontLabel), s.TextColor(inkFaint))
		})
		if len(shadows) == 0 {
			ui.Row().Style(s.Width(s.Fill), s.Padding(theme.Space8, theme.Space16), s.BorderColor(lineSoft), s.BorderWidth(1, 0, 0, 0)).Children(func() {
				ui.Text(lbl.CmdShadowsEmpty).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
			})
			return
		}
		for idx, sh := range shadows {
			ui.Column().Key(fmt.Sprintf("cmd-diag-shadow-%d", idx)).Style(
				s.Width(s.Fill), s.Padding(theme.Space8, theme.Space16), s.Gap(2),
				s.BorderColor(lineSoft), s.BorderWidth(1, 0, 0, 0),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
					ui.Text("/"+sh.Name).Style(s.Font("monospace"), s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
					display.Badge(display.BadgeSpec{
						Text: func() string { return "胜出：" + sh.WinnerSource },
						Tone: display.BadgeWarning,
					})
				})
				ui.Textf("被遮蔽：%s", sh.ShadowedPath).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(inkMuted), s.SingleLine(true), s.Ellipsis("…"))
			})
		}
	})
}

func buildCommandErrorsCard(r ui.Reader[theme.Palette], diags []commands.Diagnostic, lbl Labels) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })
	ui.Column().Key("cmd-diag-errors-card").Style(diagCardStyle(r)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space16), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Text(lbl.CmdErrorsTitle).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightSemibold), s.TextColor(ink))
			ui.Text(strconv.Itoa(len(diags))).Style(s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontLabel), s.TextColor(inkFaint))
		})
		if len(diags) == 0 {
			ui.Row().Style(s.Width(s.Fill), s.Padding(theme.Space8, theme.Space16), s.BorderColor(lineSoft), s.BorderWidth(1, 0, 0, 0)).Children(func() {
				ui.Text(lbl.CmdErrorsEmpty).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
			})
			return
		}
		for idx, d := range diags {
			ui.Column().Key(fmt.Sprintf("cmd-diag-err-%d", idx)).Style(
				s.Width(s.Fill), s.Padding(theme.Space8, theme.Space16), s.Gap(2),
				s.BorderColor(lineSoft), s.BorderWidth(1, 0, 0, 0),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
					display.Badge(display.BadgeSpec{
						Text: func() string { return diagnosticKindLabel(d.Problem) },
						Tone: diagnosticTone(d.Problem),
					})
					ui.Text(d.Path).Style(
						s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(ink),
						s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.Basis(180), s.MinWidth(0), s.MaxWidth(s.Percent(100)),
					)
				})
				if strings.TrimSpace(d.Detail) != "" {
					ui.Text(d.Detail).Style(s.FontSize(theme.FontLabel), s.TextColor(inkMuted))
				}
			})
		}
	})
}

func buildCommandBuiltinsCard(r ui.Reader[theme.Palette], builtins []skills.CommandItem, lbl Labels, ic Icons) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })
	ui.Column().Key("cmd-diag-builtins-card").Style(diagCardStyle(r)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space16), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Text(lbl.CmdBuiltinsTitle).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightSemibold), s.TextColor(ink))
			ui.Text(strconv.Itoa(len(builtins))).Style(s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontLabel), s.TextColor(inkFaint))
		})
		for _, item := range builtins {
			ui.Row().Key("cmd-diag-builtin-"+item.Name).Style(
				s.Width(s.Fill), s.Padding(theme.Space8, theme.Space16), s.Align(s.Center), s.Gap(theme.Space8),
				s.BorderColor(lineSoft), s.BorderWidth(1, 0, 0, 0),
			).Children(func() {
				ui.Icon(ic.Terminal).Style(s.Width(14), s.Height(14), s.TextColor(inkMuted), s.NoShrink(true))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Align(s.Baseline), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
						ui.Text("/"+item.Name).Style(s.Font("monospace"), s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(ink), s.SingleLine(true))
						if item.ArgumentHint != "" {
							ui.Text(item.ArgumentHint).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(inkFaint), s.SingleLine(true))
						}
					})
					if item.Description != "" {
						ui.Text(item.Description).Style(s.FontSize(theme.FontLabel), s.TextColor(inkMuted), s.SingleLine(true), s.Ellipsis("…"))
					}
				})
				display.Badge(display.BadgeSpec{
					Text: func() string { return lbl.CmdReadOnlyBadge },
					Tone: display.BadgeNeutral,
				})
			})
		}
	})
}

func sourceOriginBadge(scope commands.Scope, origin commands.Origin) string {
	if origin == commands.OriginClaude {
		if scope == commands.ScopeWorkspace {
			return "项目 (.claude)"
		}
		return "个人 (.claude)"
	}
	if scope == commands.ScopeWorkspace {
		return "项目 (.plume)"
	}
	return "个人 (.plume)"
}

func diagnosticKindLabel(kind commands.ProblemKind) string {
	switch kind {
	case commands.ProblemUnclosed:
		return "frontmatter 未闭合"
	case commands.ProblemBadName:
		return "非法命令名"
	case commands.ProblemShadowed:
		return "被遮蔽"
	case commands.ProblemBadDeliver:
		return "非法 deliver"
	case skills.ProblemSymlink:
		return "已跳过软链接"
	default:
		return "文件不可读"
	}
}

func diagnosticTone(kind commands.ProblemKind) display.BadgeTone {
	if kind == commands.ProblemShadowed || kind == commands.ProblemBadDeliver {
		return display.BadgeWarning
	}
	return display.BadgeDanger
}

func dirExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
