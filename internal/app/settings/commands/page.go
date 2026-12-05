// page.go 渲染设置页「命令」主页面：项目范围切换胶囊、诊断告警区、已安装命令列表与只读内置命令列表。
package commands

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildPage 渲染设置页「命令」完整主体内容（不含浮层与模态弹窗，弹窗由 BuildOverlays 挂载）。
func BuildPage(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	if st == nil {
		return
	}
	choices := DeduplicateProjects(host.Projects)
	activeProj := st.ActiveProject(choices)
	activeCWD := ""
	activeScope := commands.ScopeUser
	if activeProj != nil {
		activeCWD = activeProj.Path
		activeScope = commands.ScopeWorkspace
	}

	scopedCmds := filterCommandsByScope(st.Result.Commands, activeScope)
	failed, warned := partitionDiagnostics(st.Result)
	reduced := host.Reduced || p.Reduced

	ui.Column(c.Key("cmd-page")).FillWidth().AlignItems(ui.Start).Children(func() {
		buildScopeButton(c, p, m, st, activeProj, reduced)
		buildProblemsBox(c, p, m, "cmd-problems-failed", m.CmdFailedToLoad(uniqueDiagPaths(failed)), failed)
		buildProblemsBox(c, p, m, "cmd-problems-warned", m.CmdWarnings(uniqueDiagPaths(warned)), warned)

		buildInstalledHeader(c, p, m, st, host, activeScope, activeCWD, len(scopedCmds))
		buildInstalledBody(c, p, m, st, host, activeScope, scopedCmds)

		if len(host.Builtins) > 0 {
			buildBuiltinsSection(c, p, m, host.Builtins)
		}
	})
}

func buildScopeButton(c *ui.Context, p theme.Palette, m locales.Messages, st *State, activeProj *ProjectChoice, reduced bool) {
	btn := ui.ButtonBase(c.Key("cmd-scope-btn")).
		Height(theme.HeightLG).MaxWidth(240).Padding(0, 14).
		Radius(p.RBtn).Border(1, p.Line).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Label(m.CmdProjectScope()).
		Expanded(st.ScopeMenuOpen).Bind(&st.ScopeBtn)

	bg := ui.Transparent
	if st.ScopeMenuOpen || btn.Hovered() {
		bg = p.CardHover
	}
	p.Hover(btn.Background(bg))

	icon := icons.Monitor
	display := m.CmdSourcePersonal()
	if activeProj != nil {
		icon = icons.Folder
		display = activeProj.Name
	}

	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).MinWidth(0).Children(func() {
			ui.Icon(c, icon).Size(14, 14).TextColor(p.Ink).Shrink(0)
			ui.Text(c, display).FontSize(theme.FontControl).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
			pose := ui.Pose{}
			if st.ScopeMenuOpen {
				pose.Rotate = 180
			}
			caret := ui.Icon(c, icons.ChevronDown).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
			theme.AnimatePoseOrInstant(caret, pose, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, reduced)
		})
	})

	btn.OnClick(func() {
		st.ScopeMenuOpen = !st.ScopeMenuOpen
	})
}

func buildProblemsBox(c *ui.Context, p theme.Palette, m locales.Messages, key, title string, items []commands.Diagnostic) {
	if len(items) == 0 {
		return
	}
	ui.Column(c.Key(key)).FillWidth().Margin(theme.Space16, 0, 0, 0).
		Padding(theme.Space12, 14).Gap(theme.Space4).
		Radius(p.RBtn).Border(1, p.LineSoft).Children(func() {
		ui.Text(c, title).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Danger)
		for idx, item := range items {
			ui.RichText(c.Key(fmt.Sprintf("%s-%d", key, idx)),
				ui.Span{Text: item.Path, Font: "monospace", Size: theme.FontCaption, Color: p.InkMuted},
				ui.Span{Text: " — " + problemText(item, m), Size: theme.FontCaption, Color: p.InkMuted},
			).LineHeight(1.45)
		}
	})
}

func buildInstalledHeader(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host, activeScope commands.Scope, activeCWD string, count int) {
	openDirLabel := m.CmdOpenPersonalDir()
	if activeScope == commands.ScopeWorkspace {
		openDirLabel = m.CmdOpenProjectDir()
	}

	ui.Row(c.Key("cmd-installed-head")).FillWidth().AlignItems(ui.Center).Gap(theme.Space12).
		Margin(theme.Space32, 0, theme.Space10, 0).Children(func() {
		ui.Row(c).AlignItems(ui.Baseline).Gap(theme.Space6).Children(func() {
			ui.Text(c, m.CmdInstalled()).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Text(c, strconv.Itoa(count)).Font("monospace").FontFeatures("tnum").
				FontSize(theme.FontCaption).TextColor(p.InkFaint)
		})
		ui.Spacer(c)
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Shrink(0).Children(func() {
			action.IconButton(c, p, action.IconSpec{
				Key:      "cmd-open-dir",
				Icon:     icons.FolderOpen,
				Label:    openDirLabel,
				Tooltip:  openDirLabel,
				Size:     theme.HeightMD,
				IconSize: 14,
				Tone:     action.IconToneMuted,
				OnClick: func() {
					if host.OnOpenFolder != nil {
						host.OnOpenFolder(activeScope, activeCWD)
					}
				},
			})
			action.IconButton(c, p, action.IconSpec{
				Key:      "cmd-refresh",
				Icon:     icons.RefreshCw,
				Label:    m.CmdRefresh(),
				Tooltip:  m.CmdRefresh(),
				Size:     theme.HeightMD,
				IconSize: 13.5,
				Tone:     action.IconToneMuted,
				OnClick: func() {
					if host.OnRefresh != nil {
						host.OnRefresh()
					}
				},
			})
			action.Button(c, p, action.ButtonSpec{
				Key:      "cmd-new",
				Label:    m.CmdNewCommand(),
				Icon:     icons.Plus,
				IconSize: 13,
				Tone:     action.ToneOutline,
				Size:     action.SizeMD,
				OnClick: func() {
					st.OpenCreate(activeScope)
				},
			})
		})
	})
}

func buildInstalledBody(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host, activeScope commands.Scope, scopedCmds []commands.DiskCommand) {
	if st.Loaded && len(scopedCmds) == 0 {
		display.Card(c, p, display.CardSpec{
			Key:  "cmd-empty-card",
			PadY: 40,
			PadX: theme.Space24,
			Gap:  theme.Space8,
		}, func() {
			feedback.EmptyState(c, p, feedback.EmptySpec{
				Key:      "cmd-empty-state",
				Title:    m.CmdEmptyTitle(),
				Subtitle: m.CmdWhatIsIt(),
				SubColor: p.InkFaint,
				SubSize:  theme.FontCaption,
				Gap:      theme.Space8,
				Actions: func() {
					action.Button(c, p, action.ButtonSpec{
						Key:      "cmd-empty-new",
						Label:    m.CmdNewCommand(),
						Icon:     icons.Plus,
						IconSize: 13,
						Tone:     action.TonePrimary,
						Size:     action.SizeMD,
						OnClick: func() {
							st.OpenCreate(activeScope)
						},
					})
				},
			})
		})
		return
	}
	if len(scopedCmds) == 0 {
		return
	}

	ui.Column(c.Key("cmd-installed-card")).FillWidth().Radius(p.RCard).Background(p.Card).
		Border(1, p.LineSoft).Dividers(1, p.LineSoft).Gap(1).Clip().Children(func() {
		for _, item := range scopedCmds {
			buildInstalledRow(c, p, m, st, host, item)
		}
	})
}

func buildInstalledRow(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host, cmd commands.DiskCommand) {
	row := ui.Row(c.Key("cmd-row-" + cmd.Path)).FillWidth().AlignItems(ui.Center)
	var editHovered bool

	// 点击编辑区与行尾来源/删除区并列放置，避免嵌套按钮误触打开文件。
	row.Children(func() {
		editBtn := ui.ButtonBase(c.Key("cmd-edit-"+cmd.Path)).Grow(1).MinWidth(0).Clip().
			Padding(theme.Space12, theme.Space12, theme.Space12, theme.Space16).
			Cursor(ui.CursorPointer).Label(m.CmdEditNamed(cmd.Name))
		editHovered = editBtn.Hovered()
		editBtn.Children(func() {
			desc := cmd.Description
			if desc == "" {
				desc = cmd.Path
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space12).MinWidth(0).Children(func() {
				buildCommandMark(c, p)
				buildCommandBody(c, p, cmd.Name, cmd.ArgumentHint, desc)
			})
		})
		editBtn.OnClick(func() {
			if host.OnOpenPath != nil {
				host.OnOpenPath(cmd.Path)
			}
		})

		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(theme.Space8).
			Padding(0, theme.Space16, 0, theme.Space4).Children(func() {
			ui.Text(c, originText(cmd, m)).FontSize(theme.FontCaption).TextColor(p.InkFaint).SingleLine()
			action.IconButton(c, p, action.IconSpec{
				Key:      "cmd-del-" + cmd.Path,
				Icon:     icons.Trash2,
				Label:    m.CmdDeleteNamed(cmd.Name),
				Tooltip:  m.CmdDeleteNamed(cmd.Name),
				Size:     theme.HeightMD,
				IconSize: 14,
				Tone:     action.IconToneDangerHover,
				Disabled: st.PendingPaths[cmd.Path],
				OnClick: func() {
					cp := cmd
					st.DeleteTarget = &cp
				},
			})
		})
	})

	rowBg := ui.Transparent
	if editHovered {
		rowBg = p.CardHover
	}
	p.Hover(row.Background(rowBg))
}

func buildBuiltinsSection(c *ui.Context, p theme.Palette, m locales.Messages, builtins []BuiltinItem) {
	ui.Row(c.Key("cmd-builtin-head")).FillWidth().AlignItems(ui.Baseline).Gap(theme.Space6).
		Margin(theme.Space32, 0, theme.Space10, 0).Children(func() {
		ui.Text(c, m.CmdBuiltin()).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
		ui.Text(c, strconv.Itoa(len(builtins))).Font("monospace").FontFeatures("tnum").
			FontSize(theme.FontCaption).TextColor(p.InkFaint)
	})

	ui.Column(c.Key("cmd-builtin-card")).FillWidth().Radius(p.RCard).Background(p.Card).
		Border(1, p.LineSoft).Dividers(1, p.LineSoft).Gap(1).Clip().Children(func() {
		for _, item := range builtins {
			ui.Row(c.Key("cmd-builtin-"+item.Name)).FillWidth().AlignItems(ui.Center).
				Gap(theme.Space12).Padding(theme.Space12, theme.Space16).Children(func() {
				buildCommandMark(c, p)
				buildCommandBody(c, p, item.Name, item.ArgumentHint, item.Description)
			})
		}
	})
}

func buildCommandMark(c *ui.Context, p theme.Palette) {
	ui.Box(c).Size(32, 32).Shrink(0).Radius(p.RBtn).Background(p.Shell).Border(1, p.LineSoft).Center().Children(func() {
		ui.Icon(c, icons.SquareTerminal).Size(16, 16).TextColor(p.InkMuted)
	})
}

func buildCommandBody(c *ui.Context, p theme.Palette, name, argHint, desc string) {
	ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
		spans := []ui.Span{
			{Text: "/", Font: "monospace", Size: theme.FontControl, Color: p.InkFaint},
			{Text: name, Font: "monospace", Size: theme.FontControl, Color: p.Ink},
		}
		if argHint != "" {
			spans = append(spans, ui.Span{Text: " " + argHint, Font: "monospace", Size: theme.FontCaption, Color: p.InkFaint})
		}
		ui.RichText(c, spans...).SingleLine()
		if desc != "" {
			ui.Text(c, desc).FontSize(theme.FontCaption).TextColor(p.InkMuted).SingleLine()
		}
	})
}

func filterCommandsByScope(cmds []commands.DiskCommand, scope commands.Scope) []commands.DiskCommand {
	var out []commands.DiskCommand
	for _, cmd := range cmds {
		if cmd.Scope == scope {
			out = append(out, cmd)
		}
	}
	return out
}

func partitionDiagnostics(res commands.LoadResult) (failed, warned []commands.Diagnostic) {
	if len(res.Diagnostics) == 0 {
		return nil, nil
	}
	loadedPaths := make(map[string]bool, len(res.Commands))
	for _, cmd := range res.Commands {
		if cmd.Path != "" {
			loadedPaths[cmd.Path] = true
		}
	}
	for _, diag := range res.Diagnostics {
		if loadedPaths[diag.Path] {
			warned = append(warned, diag)
		} else {
			failed = append(failed, diag)
		}
	}
	return failed, warned
}

func uniqueDiagPaths(items []commands.Diagnostic) int {
	if len(items) == 0 {
		return 0
	}
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		seen[item.Path] = struct{}{}
	}
	return len(seen)
}

func problemText(diag commands.Diagnostic, m locales.Messages) string {
	switch diag.Problem {
	case commands.ProblemUnclosed:
		return m.CmdDiagUnclosed()
	case commands.ProblemBadName:
		return m.CmdDiagBadName(diag.Detail)
	case commands.ProblemShadowed:
		return m.CmdDiagShadowed(diag.Detail)
	case commands.ProblemBadDeliver:
		return m.CmdDiagBadDeliver(diag.Detail)
	default:
		return m.CmdDiagUnreadable()
	}
}

func originText(cmd commands.DiskCommand, m locales.Messages) string {
	if cmd.Origin == commands.OriginClaude {
		if cmd.Scope == commands.ScopeWorkspace {
			return m.CmdSourceClaudeProject()
		}
		return m.CmdSourceClaudePersonal()
	}
	if cmd.Scope == commands.ScopeWorkspace {
		return m.CmdSourceProject()
	}
	return m.CmdSourcePersonal()
}
