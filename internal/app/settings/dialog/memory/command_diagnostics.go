// command_diagnostics.go 提供可嵌入「设置 › 命令」页的轻量只读诊断片段 BuildCommandDiagnosticsSection：
// 展示 skills.CommandManager 扫描的 4 目录优先级（兼读 ~/.plume-mygo 与 ~/.claude）、遮蔽来源、加载错明细与内置只读命令列表。
package memory

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/commands"
	"plume/internal/core/commands/skills"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

const defaultCommandDiagCacheTTL = 2 * time.Second

type commandDiagCache struct {
	key          string
	scannedAt    time.Time
	valid        bool
	forceRefresh bool
	result       skills.CommandLoadResult
	sources      []commands.Source
	dirExists    []bool
}

// BuildCommandDiagnosticsSection 渲染可嵌入「设置 › 命令」页的轻量只读诊断区块。
// 按 (appDataDir, workspaceDir, claudeHome) 缓存扫描结果与 os.Stat 目录状态（默认 2s TTL + 手动刷新按钮），避免 60Hz 每帧扫盘。
func BuildCommandDiagnosticsSection(c *ui.Context, p theme.Palette, host CommandDiagnosticsHost) {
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
	wsClean := commands.IsAbsoluteProject(host.WorkspaceDir)
	cacheKey := appDataDir + "\x00" + wsClean + "\x00" + claudeHome
	ttl := host.CacheTTL
	if ttl <= 0 {
		ttl = defaultCommandDiagCacheTTL
	}

	sec := ui.Column(c.Key("cmd-diag-section")).FillWidth().Gap(theme.Space12)
	cache := ui.Local(sec, "cmd-diag-cache", func() commandDiagCache { return commandDiagCache{} })
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}

	needScan := cache.forceRefresh || !cache.valid || cache.key != cacheKey || now.Sub(cache.scannedAt) >= ttl
	if host.Result != nil {
		cache.result = *host.Result
		if needScan {
			cache.sources = skills.CommandSources(appDataDir, wsClean, claudeHome)
			cache.dirExists = probeCommandDirs(cache.sources)
			cache.key = cacheKey
			cache.scannedAt = now
			cache.valid = true
			cache.forceRefresh = false
			if host.OnScan != nil {
				host.OnScan()
			}
		}
	} else if needScan {
		if host.Manager != nil {
			cache.result = host.Manager.List(host.WorkspaceDir)
		} else {
			cache.result = skills.LoadCommands(skills.CommandLoadOptions{
				AppDataDir:   appDataDir,
				WorkspaceDir: wsClean,
				ClaudeHome:   claudeHome,
			})
		}
		cache.sources = skills.CommandSources(appDataDir, wsClean, claudeHome)
		cache.dirExists = probeCommandDirs(cache.sources)
		cache.key = cacheKey
		cache.scannedAt = now
		cache.valid = true
		cache.forceRefresh = false
		if host.OnScan != nil {
			host.OnScan()
		}
	}

	res := cache.result
	sources := cache.sources
	existsFlags := cache.dirExists
	builtins := make([]skills.CommandItem, 0, len(res.Items))
	for _, item := range res.Items {
		if item.Builtin {
			builtins = append(builtins, item)
		}
	}

	sec.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(theme.Space8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				ui.Text(c, lbl.CmdDiagTitle).FontSize(theme.FontH3).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				ui.Text(c, lbl.CmdDiagSubtitle).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
			})
			action.IconButton(c, p, action.IconSpec{
				Key:      "cmd-diag-refresh-btn",
				Icon:     ic.Refresh,
				Label:    lbl.Refresh + "命令诊断",
				Tooltip:  lbl.Refresh,
				Size:     theme.HeightMD,
				IconSize: 13.5,
				Tone:     action.IconToneMuted,
				OnClick: func() {
					cache.forceRefresh = true
				},
			})
		})

		// 1. 4 目录扫描优先级（兼读 .plume 与 .claude）
		buildCommandSourcesCard(c, p, sources, existsFlags, host.OnOpenDir, lbl, ic)

		// 2. 遮蔽来源列表
		buildCommandShadowsCard(c, p, res.Shadows, lbl)

		// 3. 加载错明细列表
		buildCommandErrorsCard(c, p, res.Diagnostics, lbl)

		// 4. 内置只读命令列表
		buildCommandBuiltinsCard(c, p, builtins, lbl, ic)
	})
}

func probeCommandDirs(sources []commands.Source) []bool {
	flags := make([]bool, len(sources))
	for i, src := range sources {
		flags[i] = dirExists(src.Dir)
	}
	return flags
}

func buildCommandSourcesCard(
	c *ui.Context,
	p theme.Palette,
	sources []commands.Source,
	existsFlags []bool,
	onOpenDir func(string),
	lbl Labels,
	ic Icons,
) {
	ui.Column(c.Key("cmd-diag-sources-card")).FillWidth().Radius(p.RCard).Background(p.Card).
		Border(1, p.LineSoft).Clip().Children(func() {
		ui.Row(c).FillWidth().Padding(theme.Space10, theme.Space16).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.CmdSourcesTitle).FontSize(theme.FontSmall).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Text(c, strconv.Itoa(len(sources))).Font("monospace").FontFeatures("tnum").FontSize(theme.FontLabel).TextColor(p.InkFaint)
		})
		for idx, src := range sources {
			dir := src.Dir
			exists := idx < len(existsFlags) && existsFlags[idx]
			row := ui.Row(c.Key(fmt.Sprintf("cmd-diag-src-%d", idx))).FillWidth().
				Padding(theme.Space8, theme.Space16).AlignItems(ui.Center).Gap(theme.Space8).
				BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
			row.Children(func() {
				display.Badge(c, p, display.BadgeSpec{
					Text: fmt.Sprintf("#%d", idx+1),
					Tone: display.BadgeInfo,
				})
				display.Badge(c, p, display.BadgeSpec{
					Text: sourceOriginBadge(src.Scope, src.Origin),
					Tone: display.BadgeNeutral,
				})
				ui.Text(c, dir).Font("monospace").FontSize(theme.FontLabel).
					TextColor(p.InkMuted).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
				if exists {
					display.Badge(c, p, display.BadgeSpec{Text: lbl.CmdDirExistsBadge, Tone: display.BadgeSuccess, Dot: true})
				} else {
					display.Badge(c, p, display.BadgeSpec{Text: lbl.CmdDirMissingBadge, Tone: display.BadgeNeutral})
				}
				if onOpenDir != nil {
					action.IconButton(c, p, action.IconSpec{
						Key:      fmt.Sprintf("cmd-diag-open-src-%d", idx),
						Icon:     ic.FolderOpen,
						Label:    "打开目录 " + dir,
						Size:     theme.HeightSM,
						IconSize: 13,
						Tone:     action.IconToneMuted,
						OnClick: func() {
							onOpenDir(dir)
						},
					})
				}
			})
		}
	})
}

func buildCommandShadowsCard(c *ui.Context, p theme.Palette, shadows []skills.CommandShadow, lbl Labels) {
	ui.Column(c.Key("cmd-diag-shadows-card")).FillWidth().Radius(p.RCard).Background(p.Card).
		Border(1, p.LineSoft).Clip().Children(func() {
		ui.Row(c).FillWidth().Padding(theme.Space10, theme.Space16).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.CmdShadowsTitle).FontSize(theme.FontSmall).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Text(c, strconv.Itoa(len(shadows))).Font("monospace").FontFeatures("tnum").FontSize(theme.FontLabel).TextColor(p.InkFaint)
		})
		if len(shadows) == 0 {
			ui.Row(c).FillWidth().Padding(theme.Space8, theme.Space16).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Text(c, lbl.CmdShadowsEmpty).FontSize(theme.FontCaption).TextColor(p.InkFaint)
			})
			return
		}
		for idx, sh := range shadows {
			ui.Column(c.Key(fmt.Sprintf("cmd-diag-shadow-%d", idx))).FillWidth().
				Padding(theme.Space8, theme.Space16).Gap(2).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Wrap().Children(func() {
					ui.Text(c, "/"+sh.Name).Font("monospace").FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.Ink)
					display.Badge(c, p, display.BadgeSpec{Text: "胜出：" + sh.WinnerSource, Tone: display.BadgeWarning})
				})
				ui.Text(c, fmt.Sprintf("被遮蔽：%s", sh.ShadowedPath)).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkMuted).SingleLine().Ellipsis("…")
			})
		}
	})
}

func buildCommandErrorsCard(c *ui.Context, p theme.Palette, diags []commands.Diagnostic, lbl Labels) {
	ui.Column(c.Key("cmd-diag-errors-card")).FillWidth().Radius(p.RCard).Background(p.Card).
		Border(1, p.LineSoft).Clip().Children(func() {
		ui.Row(c).FillWidth().Padding(theme.Space10, theme.Space16).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.CmdErrorsTitle).FontSize(theme.FontSmall).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Text(c, strconv.Itoa(len(diags))).Font("monospace").FontFeatures("tnum").FontSize(theme.FontLabel).TextColor(p.InkFaint)
		})
		if len(diags) == 0 {
			ui.Row(c).FillWidth().Padding(theme.Space8, theme.Space16).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Text(c, lbl.CmdErrorsEmpty).FontSize(theme.FontCaption).TextColor(p.InkFaint)
			})
			return
		}
		for idx, d := range diags {
			ui.Column(c.Key(fmt.Sprintf("cmd-diag-err-%d", idx))).FillWidth().
				Padding(theme.Space8, theme.Space16).Gap(2).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Wrap().Children(func() {
					display.Badge(c, p, display.BadgeSpec{Text: diagnosticKindLabel(d.Problem), Tone: diagnosticTone(d.Problem)})
					ui.Text(c, d.Path).Font("monospace").FontSize(theme.FontLabel).TextColor(p.Ink).SingleLine().Ellipsis("…").Grow(1).Basis(180).MinWidth(0).MaxWidthPercent(100)
				})
				if strings.TrimSpace(d.Detail) != "" {
					ui.Text(c, d.Detail).FontSize(theme.FontLabel).TextColor(p.InkMuted)
				}
			})
		}
	})
}

func buildCommandBuiltinsCard(c *ui.Context, p theme.Palette, builtins []skills.CommandItem, lbl Labels, ic Icons) {
	ui.Column(c.Key("cmd-diag-builtins-card")).FillWidth().Radius(p.RCard).Background(p.Card).
		Border(1, p.LineSoft).Clip().Children(func() {
		ui.Row(c).FillWidth().Padding(theme.Space10, theme.Space16).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.CmdBuiltinsTitle).FontSize(theme.FontSmall).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Text(c, strconv.Itoa(len(builtins))).Font("monospace").FontFeatures("tnum").FontSize(theme.FontLabel).TextColor(p.InkFaint)
		})
		for _, item := range builtins {
			ui.Row(c.Key("cmd-diag-builtin-"+item.Name)).FillWidth().
				Padding(theme.Space8, theme.Space16).AlignItems(ui.Center).Gap(theme.Space8).
				BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Icon(c, ic.Terminal).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).AlignItems(ui.Baseline).Gap(theme.Space6).Wrap().Children(func() {
						ui.Text(c, "/"+item.Name).Font("monospace").FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine()
						if item.ArgumentHint != "" {
							ui.Text(c, item.ArgumentHint).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine()
						}
					})
					if item.Description != "" {
						ui.Text(c, item.Description).FontSize(theme.FontLabel).TextColor(p.InkMuted).SingleLine().Ellipsis("…")
					}
				})
				display.Badge(c, p, display.BadgeSpec{Text: lbl.CmdReadOnlyBadge, Tone: display.BadgeNeutral})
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
