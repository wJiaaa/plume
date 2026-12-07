// page.go 渲染设置页「命令」主页面：项目范围切换胶囊、诊断告警区、已安装命令列表与只读内置命令列表。
package commands

import (
	"fmt"
	"strconv"

	s "github.com/egoist/mygo/style"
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
func BuildPage(p theme.Palette, m locales.Messages, st *State, host Host) {
	if st == nil {
		return
	}
	st.ensureSignals()
	reduced := host.Reduced || p.Reduced

	ui.Column().Key("cmd-page").Style(s.Width(s.Fill), s.Align(s.Start)).Children(func() {
		buildScopeButton(p, m, st, host, reduced)

		// 页面主体列表与诊断区随 st.pageRev 增量刷新；顶部 ScopeBtn 始终保持挂载以稳定锚点。
		ui.Dynamic(func() {
			_ = st.pageRev.Get()
			choices := DeduplicateProjects(host.currentProjects())
			activeProj := st.ActiveProject(choices)
			activeCWD := ""
			activeScope := commands.ScopeUser
			if activeProj != nil {
				activeCWD = activeProj.Path
				activeScope = commands.ScopeWorkspace
			}
			scopedCmds := filterCommandsByScope(st.Result.Commands, activeScope)
			failed, warned := partitionDiagnostics(st.Result)

			buildProblemsBox(p, m, "cmd-problems-failed", m.CmdFailedToLoad(uniqueDiagPaths(failed)), failed)
			buildProblemsBox(p, m, "cmd-problems-warned", m.CmdWarnings(uniqueDiagPaths(warned)), warned)

			buildInstalledHeader(p, m, st, host, activeScope, activeCWD, len(scopedCmds))
			buildInstalledBody(p, m, st, host, activeScope, scopedCmds)
		})

		if len(host.Builtins) > 0 {
			buildBuiltinsSection(p, m, host.Builtins)
		}
	})
}

func buildScopeButton(p theme.Palette, m locales.Messages, st *State, host Host, reduced bool) {
	openSig := st.scopeMenuSig
	btn := ui.ButtonBase().Key("cmd-scope-btn").
		Style(
			s.Height(theme.HeightLG), s.MaxWidth(240), s.Padding(0, 14),
			s.Radius(p.RBtn), s.BorderWidth(1), s.BorderColor(p.Line),
			s.Align(s.Center), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent),
			s.Hover(s.Background(p.CardHover)),
			s.When(openSig, s.Background(p.CardHover)),
			theme.HoverAttr(p.Animating),
		).
		Label(m.CmdProjectScope()).
		Expanded(openSig).
		Ref(&st.ScopeBtn)

	caretDeg := theme.AnimateToOrJump(func() float32 {
		if openSig.Get() {
			return 180
		}
		return 0
	}, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, func() bool { return reduced })

	btn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MinWidth(0)).Children(func() {
			ui.Icon(func() *ui.SVG {
				_ = st.pageRev.Get()
				if st.ActiveProject(DeduplicateProjects(host.currentProjects())) != nil {
					return icons.Folder
				}
				return icons.Monitor
			}).Style(s.Width(14), s.Height(14), s.TextColor(p.Ink), s.NoShrink(true))

			ui.Text(func() string {
				_ = st.pageRev.Get()
				if proj := st.ActiveProject(DeduplicateProjects(host.currentProjects())); proj != nil {
					return proj.Name
				}
				return m.CmdSourcePersonal()
			}).Style(s.FontSize(theme.FontControl), s.TextColor(p.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))

			ui.Icon(icons.ChevronDown).Style(
				s.Width(13), s.Height(13), s.TextColor(p.InkFaint), s.NoShrink(true),
				ui.LivePose(func() s.Transform { return s.Transform{Rotate: caretDeg.Get()} }),
			)
		})
	})

	btn.OnClick(func() {
		st.setScopeMenuOpen(!st.ScopeMenuOpen)
	})
}

func buildProblemsBox(p theme.Palette, m locales.Messages, key, title string, items []commands.Diagnostic) {
	if len(items) == 0 {
		return
	}
	ui.Column().Key(key).Style(
		s.Width(s.Fill), s.Margin(theme.Space16, 0, 0, 0), s.Padding(theme.Space12, 14),
		s.Gap(theme.Space4), s.Radius(p.RBtn), s.BorderWidth(1), s.BorderColor(p.LineSoft),
	).Children(func() {
		ui.Text(title).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Danger))
		for idx, item := range items {
			ui.RichText(func() {
				ui.Text(item.Path).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted))
				ui.Text(" — "+problemText(item, m)).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted))
			}).Key(fmt.Sprintf("%s-%d", key, idx)).
				Style(s.LineHeight(1.45))
		}
	})
}

func buildInstalledHeader(p theme.Palette, m locales.Messages, st *State, host Host, activeScope commands.Scope, activeCWD string, count int) {
	openDirLabel := m.CmdOpenPersonalDir()
	if activeScope == commands.ScopeWorkspace {
		openDirLabel = m.CmdOpenProjectDir()
	}

	ui.Row().Key("cmd-installed-head").Style(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12),
		s.Margin(theme.Space32, 0, theme.Space10, 0),
	).Children(func() {
		ui.Row().Style(s.Align(s.Baseline), s.Gap(theme.Space6)).Children(func() {
			ui.Text(m.CmdInstalled()).Style(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
			ui.Text(strconv.Itoa(count)).Style(s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint))
		})
		ui.Spacer()
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
			action.IconButton(p, action.IconSpec{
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
			action.IconButton(p, action.IconSpec{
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
			action.Button(p, action.ButtonSpec{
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

func buildInstalledBody(p theme.Palette, m locales.Messages, st *State, host Host, activeScope commands.Scope, scopedCmds []commands.DiskCommand) {
	if st.Loaded && len(scopedCmds) == 0 {
		display.Card(p, display.CardSpec{
			Key:  "cmd-empty-card",
			PadY: 40,
			PadX: theme.Space24,
			Gap:  theme.Space8,
		}, func() {
			feedback.EmptyState(p, feedback.EmptySpec{
				Key:      "cmd-empty-state",
				Title:    m.CmdEmptyTitle(),
				Subtitle: m.CmdWhatIsIt(),
				SubColor: p.InkFaint,
				SubSize:  theme.FontCaption,
				Gap:      theme.Space8,
				Actions: func() {
					action.Button(p, action.ButtonSpec{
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

	ui.Column().Key("cmd-installed-card").Style(
		s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card),
		s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Gap(1), s.Overflow(s.Clip),
	).Dividers(s.Rule{Width: 1, Color: p.LineSoft}).Children(func() {
		for _, item := range scopedCmds {
			buildInstalledRow(p, m, st, host, item)
		}
	})
}

func buildInstalledRow(p theme.Palette, m locales.Messages, st *State, host Host, cmd commands.DiskCommand) {
	editHovered := ui.NewSignal(false)
	row := ui.Row().Key("cmd-row-"+cmd.Path).Style(
		s.Width(s.Fill), s.Align(s.Center),
		s.Background(s.Transparent),
		s.When(editHovered, s.Background(p.CardHover)),
		theme.HoverAttr(p.Animating),
	)

	// 点击编辑区与行尾来源/删除区并列放置，避免嵌套按钮误触打开文件。
	row.Children(func() {
		editBtn := ui.ButtonBase().Key("cmd-edit-"+cmd.Path).Style(
			s.Grow(1), s.MinWidth(0), s.Overflow(s.Clip),
			s.Padding(theme.Space12, theme.Space12, theme.Space12, theme.Space16),
			s.Cursor(s.CursorPointer),
		).Label(m.CmdEditNamed(cmd.Name))
		editBtn.OnHover(editHovered.Set)
		editBtn.Children(func() {
			desc := cmd.Description
			if desc == "" {
				desc = cmd.Path
			}
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12), s.MinWidth(0)).Children(func() {
				buildCommandMark(p)
				buildCommandBody(p, cmd.Name, cmd.ArgumentHint, desc)
			})
		})
		editBtn.OnClick(func() {
			if host.OnOpenPath != nil {
				host.OnOpenPath(cmd.Path)
			}
		})

		ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space8), s.Padding(0, theme.Space16, 0, theme.Space4)).Children(func() {
			ui.Text(originText(cmd, m)).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint), s.SingleLine(true))
			action.IconButton(p, action.IconSpec{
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
					st.setDeleteTarget(&cp)
				},
			})
		})
	})
}

func buildBuiltinsSection(p theme.Palette, m locales.Messages, builtins []BuiltinItem) {
	ui.Row().Key("cmd-builtin-head").Style(
		s.Width(s.Fill), s.Align(s.Baseline), s.Gap(theme.Space6),
		s.Margin(theme.Space32, 0, theme.Space10, 0),
	).Children(func() {
		ui.Text(m.CmdBuiltin()).Style(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
		ui.Text(strconv.Itoa(len(builtins))).Style(s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint))
	})

	ui.Column().Key("cmd-builtin-card").Style(
		s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card),
		s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Gap(1), s.Overflow(s.Clip),
	).Dividers(s.Rule{Width: 1, Color: p.LineSoft}).Children(func() {
		for _, item := range builtins {
			ui.Row().Key("cmd-builtin-"+item.Name).Style(
				s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12),
				s.Padding(theme.Space12, theme.Space16),
			).Children(func() {
				buildCommandMark(p)
				buildCommandBody(p, item.Name, item.ArgumentHint, item.Description)
			})
		}
	})
}

func buildCommandMark(p theme.Palette) {
	ui.Box().Style(
		s.Width(32), s.Height(32), s.NoShrink(true),
		s.Radius(p.RBtn), s.Background(p.Shell),
		s.BorderWidth(1), s.BorderColor(p.LineSoft),
		s.Align(s.Center), s.Justify(s.Center),
	).Children(func() {
		ui.Icon(icons.SquareTerminal).Style(s.Width(16), s.Height(16), s.TextColor(p.InkMuted))
	})
}

func buildCommandBody(p theme.Palette, name, argHint, desc string) {
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
		spans := []ui.Span{
			{Text: "/", Style: s.Of(s.Font("monospace"), s.FontSize(theme.FontControl), s.TextColor(p.InkFaint))},
			{Text: name, Style: s.Of(s.Font("monospace"), s.FontSize(theme.FontControl), s.TextColor(p.Ink))},
		}
		if argHint != "" {
			spans = append(spans, ui.Span{Text: " " + argHint, Style: s.Of(s.Font("monospace"), s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint))})
		}
		ui.Spans(spans).Style(s.SingleLine(true))
		if desc != "" {
			ui.Text(desc).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted), s.SingleLine(true))
		}
	})
}
