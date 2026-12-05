// files_section.go 渲染按主仓归属的项目记忆区（含嵌入式项目选择顶栏、learned.md 与 MEMORY.md）
// 及可复用的单行记忆文件查看/清空条目组件。
package memory

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/theme"
)

func buildProjectMemorySection(
	c *ui.Context,
	p theme.Palette,
	st *State,
	host Host,
	wsRoot, wsName string,
	lbl Labels,
	ic Icons,
	reduced bool,
) {
	hasProjectData := st.HasProject && (len(st.Project.LearnedEntries) > 0 || strings.TrimSpace(st.Project.SummaryRaw) != "")

	ui.Column(c.Key("memory-files-section")).FillWidth().Gap(theme.Space8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, lbl.ProjectSectionTitle).FontSize(theme.FontH3).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Spacer(c)
			if st.HasProject {
				action.Button(c, p, action.ButtonSpec{
					Key:      "memory-clear-project-all",
					Label:    lbl.ClearAllProjectAction,
					Icon:     ic.Trash,
					Tone:     action.ToneDangerOutline,
					Size:     action.SizeSM,
					Disabled: !hasProjectData,
					OnClick: func() {
						st.ClearTarget = &ClearTarget{
							Kind:        ClearKindProjectAll,
							Title:       lbl.ClearProjectTitle,
							Detail:      lbl.ClearProjectDetail(len(st.Project.LearnedEntries), strings.TrimSpace(st.Project.SummaryRaw) != ""),
							Workspace:   wsRoot,
							ConfirmText: lbl.ConfirmDelete,
						}
					},
				})
			}
		})

		if wsRoot == "" {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "memory-no-ws-banner",
				Tone:   feedback.BannerInfo,
				Icon:   ic.Folder,
				Detail: lbl.NoWorkspaceHint,
			})
			return
		}

		if st.IsWorktree {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "memory-worktree-banner",
				Tone:   feedback.BannerInfo,
				Icon:   ic.GitBranch,
				Title:  lbl.WorktreeMainRepoTitle,
				Detail: lbl.WorktreeMainRepoDetail(st.Project.CanonicalPath),
			})
		}

		if !st.HasProject {
			return
		}

		ui.Column(c.Key("memory-files-card")).FillWidth().Radius(p.RCard).Background(p.Card).
			Border(1, p.LineSoft).Clip().Children(func() {
			buildProjectContextBar(c, p, st, host, wsRoot, wsName, lbl, ic, reduced)

			// 1. 项目 learned.md 文件行
			buildMemoryFileRow(c, p, memoryRowSpec{
				Key:            "memory-file-learned",
				Icon:           ic.FileText,
				Title:          lbl.LearnedFileTitle,
				Badge:          lbl.LearnedFileBadge,
				BadgeTone:      display.BadgeSuccess,
				StatusText:     lbl.EntriesCount(len(st.Project.LearnedEntries)),
				Path:           st.Project.LearnedPath,
				LastPromptedAt: st.Project.LearnedLastPromptedAt,
				ClearDisabled:  len(st.Project.LearnedEntries) == 0,
				TopDivider:     false,
				OnView: func() {
					st.Preview = &PreviewFile{
						Kind:           "learned",
						Title:          lbl.LearnedFileTitle,
						Badge:          lbl.LearnedFileBadge,
						Path:           st.Project.LearnedPath,
						Content:        st.Project.LearnedRaw,
						LastPromptedAt: st.Project.LearnedLastPromptedAt,
					}
				},
				OnClear: func() {
					st.ClearTarget = &ClearTarget{
						Kind:        ClearKindLearned,
						Title:       lbl.ClearLearnedTitle,
						Detail:      lbl.ClearLearnedDetail(len(st.Project.LearnedEntries)),
						Workspace:   wsRoot,
						ConfirmText: lbl.ConfirmDelete,
					}
				},
			}, lbl, ic)

			// 2. 项目 MEMORY.md 文件行
			hasSum := strings.TrimSpace(st.Project.SummaryRaw) != ""
			sumStatus := lbl.SummaryEmpty
			if hasSum {
				sumStatus = lbl.SummaryPresent
				if st.Project.LastSummarizedAt > 0 {
					sumStatus = sumStatus + " · " + lbl.LastSummarizedPrefix + formatTimestamp(st.Project.LastSummarizedAt, "")
				}
			}
			buildMemoryFileRow(c, p, memoryRowSpec{
				Key:            "memory-file-summary",
				Icon:           ic.Brain,
				Title:          lbl.SummaryFileTitle,
				Badge:          lbl.SummaryFileBadge,
				BadgeTone:      display.BadgeNeutral,
				StatusText:     sumStatus,
				Path:           st.Project.SummaryPath,
				LastPromptedAt: st.Project.SummaryLastPromptedAt,
				ClearDisabled:  !hasSum,
				TopDivider:     true,
				OnView: func() {
					st.Preview = &PreviewFile{
						Kind:           "summary",
						Title:          lbl.SummaryFileTitle,
						Badge:          lbl.SummaryFileBadge,
						Path:           st.Project.SummaryPath,
						Content:        st.Project.SummaryRaw,
						LastPromptedAt: st.Project.SummaryLastPromptedAt,
					}
				},
				OnClear: func() {
					st.ClearTarget = &ClearTarget{
						Kind:        ClearKindSummary,
						Title:       lbl.ClearSummaryTitle,
						Detail:      lbl.ClearSummaryDetail,
						Workspace:   wsRoot,
						ConfirmText: lbl.ConfirmDelete,
					}
				},
			}, lbl, ic)
		})

		if !st.IsWorktree {
			ui.Row(c.Key("memory-worktree-hint")).FillWidth().Padding(0, theme.Space4).
				AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Icon(c, ic.GitBranch).Size(12, 12).TextColor(p.InkFaint).Shrink(0)
				ui.Text(c, lbl.WorktreeGeneralHint).FontSize(theme.FontLabel).TextColor(p.InkFaint)
			})
		}
	})
}

func buildProjectContextBar(
	c *ui.Context,
	p theme.Palette,
	st *State,
	host Host,
	wsRoot, wsName string,
	lbl Labels,
	ic Icons,
	reduced bool,
) {
	ctxIcon := ic.Folder
	if st.IsWorktree {
		ctxIcon = ic.GitBranch
	}
	displayPath := st.Project.CanonicalPath
	if strings.TrimSpace(displayPath) == "" {
		displayPath = wsRoot
	}
	barBg := p.Input.Alpha(theme.Lerp(0.55, 0.45, p.DarkMix))

	ui.Row(c.Key("memory-ws-bar")).FillWidth().Padding(theme.Space10, theme.Space16).
		Background(barBg).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).
		AlignItems(ui.Center).Gap(theme.Space10).Children(func() {
		if len(host.Projects) > 1 {
			btn := ui.ButtonBase(c.Key("memory-ws-select")).
				Height(theme.HeightMD).MaxWidth(240).
				Padding(0, theme.Space8, 0, theme.Space10).
				Radius(p.RBtn).AlignItems(ui.Center).
				Cursor(ui.CursorPointer).Label(lbl.WorkspaceLabel).
				Expanded(st.ProjectMenuOpen).Bind(&st.ProjectAnchor)

			bg := p.Card
			borderCol := p.Line
			iconCol := p.InkMuted
			if st.ProjectMenuOpen {
				bg = p.CardHover
				borderCol = p.Accent.Alpha(theme.Lerp(0.45, 0.55, p.DarkMix))
				iconCol = p.Accent
			} else if btn.Hovered() {
				bg = p.CardHover
			}
			p.Hover(btn.Background(bg).Border(1, borderCol))

			btn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).MinWidth(0).Children(func() {
					ui.Icon(c, ctxIcon).Size(13.5, 13.5).TextColor(iconCol).Shrink(0)
					ui.Text(c, wsName).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
						TextColor(p.Ink).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
					pose := ui.Pose{}
					if st.ProjectMenuOpen {
						pose.Rotate = 180
					}
					caret := ui.Icon(c, ic.ChevronDown).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
					theme.AnimatePoseOrInstant(caret, pose, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, reduced)
				})
			})
			btn.OnClick(func() {
				st.ModelMenuOpen = false
				st.ModelPicker.Close()
				st.ProjectMenuOpen = !st.ProjectMenuOpen
			})
		} else {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Shrink(0).Children(func() {
				ui.Icon(c, ctxIcon).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
				ui.Text(c, wsName).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			})
		}

		if compact := compactDisplayPath(displayPath); compact != "" {
			ui.Text(c, compact).Font("monospace").FontSize(theme.FontMicro).
				TextColor(p.InkFaint).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		} else {
			ui.Spacer(c)
		}

		if st.IsWorktree {
			display.Badge(c, p, display.BadgeSpec{Text: lbl.WorktreeSharedBadge, Tone: display.BadgeInfo})
		}
	})
}

type memoryRowSpec struct {
	Key            string
	Icon           *ui.SVG
	Title          string
	Badge          string
	BadgeTone      display.BadgeTone
	StatusText     string
	Path           string
	LastPromptedAt int64
	ClearDisabled  bool
	TopDivider     bool
	OnView         func()
	OnClear        func()
}

func buildMemoryFileRow(c *ui.Context, p theme.Palette, spec memoryRowSpec, lbl Labels, ic Icons) {
	row := ui.Row(c.Key(spec.Key)).FillWidth().AlignItems(ui.Center)
	if spec.TopDivider {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	var viewHovered bool
	promptedText := lbl.LastPromptedPrefix + formatTimestamp(spec.LastPromptedAt, lbl.NeverPrompted)

	// 左侧点击整行打开只读查看弹窗，右侧独立清空按钮，避免按钮嵌套。
	row.Children(func() {
		viewBtn := ui.ButtonBase(c.Key(spec.Key+"-view")).Grow(1).MinWidth(0).Clip().
			Padding(theme.Space12, theme.Space12, theme.Space12, theme.Space16).
			Cursor(ui.CursorPointer).Label(lbl.ViewNamed(spec.Title))
		viewHovered = viewBtn.Hovered()
		viewBtn.OnClick(spec.OnView)
		viewBtn.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
				ui.Box(c).Size(30, 30).Radius(p.RSM).Background(p.Elevated).Center().Shrink(0).Children(func() {
					ui.Icon(c, spec.Icon).Size(15, 15).TextColor(p.InkMuted)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Wrap().Children(func() {
						ui.Text(c, spec.Title).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
						display.Badge(c, p, display.BadgeSpec{Text: spec.Badge, Tone: spec.BadgeTone})
						ui.Text(c, spec.StatusText).FontSize(theme.FontLabel).TextColor(p.InkMuted)
					})
					ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Wrap().Children(func() {
						ui.Icon(c, ic.Clock).Size(11.5, 11.5).TextColor(p.InkFaint).Shrink(0)
						ui.Text(c, promptedText).FontSize(theme.FontLabel).FontFeatures("tnum").TextColor(p.InkFaint)
					})
					if spec.Path != "" {
						ui.Text(c, spec.Path).Font("monospace").FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine().Ellipsis("…")
					}
				})
			})
		})

		ui.Row(c.Key(spec.Key+"-acts")).Shrink(0).AlignItems(ui.Center).Gap(theme.Space4).
			Padding(0, theme.Space16, 0, theme.Space4).Children(func() {
			action.IconButton(c, p, action.IconSpec{
				Key:      spec.Key + "-clear",
				Icon:     ic.Trash,
				Label:    lbl.ClearNamed(spec.Title),
				Tooltip:  lbl.ClearNamed(spec.Title),
				Size:     theme.HeightSM,
				IconSize: 13.5,
				Tone:     action.IconToneDangerHover,
				Disabled: spec.ClearDisabled,
				OnClick:  spec.OnClear,
			})
		})
	})

	bg := ui.Transparent
	if viewHovered {
		bg = p.CardHover.Alpha(0.6)
	}
	p.Hover(row.Background(bg))
}
