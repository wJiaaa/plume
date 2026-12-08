// files_section.go 渲染按主仓归属的项目记忆区（含嵌入式项目选择顶栏、learned.md 与 MEMORY.md）
// 及可复用的单行记忆文件查看/清空条目组件。
package memory

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/theme"
)

func buildProjectMemorySection(p theme.Palette, st *State, host Host, lbl Labels, ic Icons, reduced bool) {
	ui.Column().Key("memory-files-section").Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		ui.Dynamic(func() {
			_ = st.pageRev.Get()
			wsRoot, wsName := activeWorkspace(st, host)
			hasProjectData := st.HasProject && (len(st.Project.LearnedEntries) > 0 || strings.TrimSpace(st.Project.SummaryRaw) != "")

			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				ui.Text(lbl.ProjectSectionTitle).Style(s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
				ui.Spacer()
				if st.HasProject {
					action.Button(p, action.ButtonSpec{
						Key:      "memory-clear-project-all",
						Label:    lbl.ClearAllProjectAction,
						Icon:     ic.Trash,
						Tone:     action.ToneDangerOutline,
						Size:     action.SizeSM,
						Disabled: !hasProjectData,
						OnClick: func() {
							st.setClearTarget(&ClearTarget{
								Kind:        ClearKindProjectAll,
								Title:       lbl.ClearProjectTitle,
								Detail:      lbl.ClearProjectDetail(len(st.Project.LearnedEntries), strings.TrimSpace(st.Project.SummaryRaw) != ""),
								Workspace:   wsRoot,
								ConfirmText: lbl.ConfirmDelete,
							})
						},
					})
				}
			})

			if wsRoot == "" {
				feedback.Banner(p, feedback.BannerSpec{
					Key:    "memory-no-ws-banner",
					Tone:   feedback.BannerInfo,
					Icon:   ic.Folder,
					Detail: lbl.NoWorkspaceHint,
				})
				return
			}

			if st.IsWorktree {
				feedback.Banner(p, feedback.BannerSpec{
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

			ui.Column().Key("memory-files-card").Style(
				s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card),
				s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
			).Children(func() {
				buildProjectContextBar(p, st, host, wsRoot, wsName, lbl, ic, reduced)

				// 1. 项目 learned.md 文件行
				buildMemoryFileRow(p, memoryRowSpec{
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
						st.setPreview(&PreviewFile{
							Kind:           "learned",
							Title:          lbl.LearnedFileTitle,
							Badge:          lbl.LearnedFileBadge,
							Path:           st.Project.LearnedPath,
							Content:        st.Project.LearnedRaw,
							LastPromptedAt: st.Project.LearnedLastPromptedAt,
						})
					},
					OnClear: func() {
						st.setClearTarget(&ClearTarget{
							Kind:        ClearKindLearned,
							Title:       lbl.ClearLearnedTitle,
							Detail:      lbl.ClearLearnedDetail(len(st.Project.LearnedEntries)),
							Workspace:   wsRoot,
							ConfirmText: lbl.ConfirmDelete,
						})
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
				buildMemoryFileRow(p, memoryRowSpec{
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
						st.setPreview(&PreviewFile{
							Kind:           "summary",
							Title:          lbl.SummaryFileTitle,
							Badge:          lbl.SummaryFileBadge,
							Path:           st.Project.SummaryPath,
							Content:        st.Project.SummaryRaw,
							LastPromptedAt: st.Project.SummaryLastPromptedAt,
						})
					},
					OnClear: func() {
						st.setClearTarget(&ClearTarget{
							Kind:        ClearKindSummary,
							Title:       lbl.ClearSummaryTitle,
							Detail:      lbl.ClearSummaryDetail,
							Workspace:   wsRoot,
							ConfirmText: lbl.ConfirmDelete,
						})
					},
				}, lbl, ic)
			})

			if !st.IsWorktree {
				ui.Row().Key("memory-worktree-hint").Style(s.Width(s.Fill), s.Padding(0, theme.Space4), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
					ui.Icon(ic.GitBranch).Style(s.Width(12), s.Height(12), s.TextColor(p.InkFaint), s.NoShrink(true))
					ui.Text(lbl.WorktreeGeneralHint).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))
				})
			}
		})
	})
}

func buildProjectContextBar(p theme.Palette, st *State, host Host, wsRoot, wsName string, lbl Labels, ic Icons, reduced bool) {
	ctxIcon := ic.Folder
	if st.IsWorktree {
		ctxIcon = ic.GitBranch
	}
	displayPath := st.Project.CanonicalPath
	if strings.TrimSpace(displayPath) == "" {
		displayPath = wsRoot
	}
	barBg := p.Input.Alpha(theme.Lerp(0.55, 0.45, p.DarkMix))
	openBorder := p.Accent.Alpha(theme.Lerp(0.45, 0.55, p.DarkMix))

	ui.Row().Key("memory-ws-bar").Style(
		s.Width(s.Fill), s.Padding(theme.Space10, theme.Space16),
		s.Background(barBg), s.BorderColor(p.LineSoft),
		s.Align(s.Center), s.Gap(theme.Space10), s.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		if len(host.Projects) > 1 {
			openSig := st.projectMenuSig
			btn := ui.ButtonBase().Key("memory-ws-select").
				Style(
					s.Height(theme.HeightMD), s.MaxWidth(240), s.Padding(0, theme.Space8, 0, theme.Space10),
					s.Radius(p.RBtn), s.Align(s.Center), s.Cursor(s.CursorPointer),
					s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Line),
					s.Hover(s.Background(p.CardHover)),
					s.When(openSig, s.Background(p.CardHover), s.BorderColor(openBorder)),
					theme.HoverAttr(p.Animating),
				).
				Label(lbl.WorkspaceLabel).
				Expanded(openSig).
				Ref(&st.ProjectAnchor)

			caretDeg := theme.AnimateToOrJump(func() float32 {
				if openSig.Get() {
					return 180
				}
				return 0
			}, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, func() bool { return reduced })

			btn.Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MinWidth(0)).Children(func() {
					ui.Icon(ctxIcon).Style(
						s.Width(13.5), s.Height(13.5), s.NoShrink(true),
						s.TextColor(func() s.Color {
							if openSig.Get() {
								return p.Accent
							}
							return p.InkMuted
						}),
					)
					ui.Text(wsName).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
					ui.Icon(ic.ChevronDown).Style(
						s.Width(13), s.Height(13), s.TextColor(p.InkFaint), s.NoShrink(true),
						ui.LivePose(func() s.Transform { return s.Transform{Rotate: caretDeg.Get()} }),
					)
				})
			})
			btn.OnClick(func() {
				st.setProjectMenuOpen(!st.ProjectMenuOpen)
			})
		} else {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
				ui.Icon(ctxIcon).Style(s.Width(14), s.Height(14), s.TextColor(p.InkMuted), s.NoShrink(true))
				ui.Text(wsName).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
			})
		}

		if compact := compactDisplayPath(displayPath); compact != "" {
			ui.Text(compact).Style(s.Font("monospace"), s.FontSize(theme.FontMicro), s.TextColor(p.InkFaint), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
		} else {
			ui.Spacer()
		}

		if st.IsWorktree {
			display.Badge(p, display.BadgeSpec{Text: lbl.WorktreeSharedBadge, Tone: display.BadgeInfo})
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

func buildMemoryFileRow(p theme.Palette, spec memoryRowSpec, lbl Labels, ic Icons) {
	viewHovered := ui.NewSignal(false)
	rowAttrs := []s.Attr{
		s.Width(s.Fill), s.Align(s.Center),
		s.Background(s.Transparent),
		s.When(viewHovered, s.Background(p.CardHover.Alpha(0.6))),
		theme.HoverAttr(p.Animating),
	}
	if spec.TopDivider {
		rowAttrs = append(rowAttrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft))
	}
	row := ui.Row().Key(spec.Key).Style(rowAttrs...)
	promptedText := lbl.LastPromptedPrefix + formatTimestamp(spec.LastPromptedAt, lbl.NeverPrompted)

	// 左侧点击整行打开只读查看弹窗，右侧独立清空按钮，避免按钮嵌套。
	row.Children(func() {
		viewBtn := ui.ButtonBase().Key(spec.Key+"-view").Style(
			s.Grow(1), s.MinWidth(0), s.Overflow(s.Clip),
			s.Padding(theme.Space12, theme.Space12, theme.Space12, theme.Space16),
			s.Cursor(s.CursorPointer),
		).Label(lbl.ViewNamed(spec.Title))
		viewBtn.OnHover(viewHovered.Set)
		viewBtn.OnClick(spec.OnView)
		viewBtn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
				ui.Box().Style(s.Width(30), s.Height(30), s.Radius(p.RSM), s.Background(p.Elevated), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
					ui.Icon(spec.Icon).Style(s.Width(15), s.Height(15), s.TextColor(p.InkMuted))
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
						ui.Text(spec.Title).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
						display.Badge(p, display.BadgeSpec{Text: spec.Badge, Tone: spec.BadgeTone})
						ui.Text(spec.StatusText).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkMuted))
					})
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
						ui.Icon(ic.Clock).Style(s.Width(11.5), s.Height(11.5), s.TextColor(p.InkFaint), s.NoShrink(true))
						ui.Text(promptedText).Style(s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(p.InkFaint))
					})
					if spec.Path != "" {
						ui.Text(spec.Path).Style(s.Font("monospace"), s.FontSize(theme.FontMicro), s.TextColor(p.InkFaint), s.SingleLine(true), s.Ellipsis("…"))
					}
				})
			})
		})

		ui.Row().Key(spec.Key+"-acts").Style(s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space4), s.Padding(0, theme.Space16, 0, theme.Space4)).Children(func() {
			action.IconButton(p, action.IconSpec{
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
}
