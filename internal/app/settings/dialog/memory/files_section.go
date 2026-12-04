// files_section.go 渲染生效记忆文件列表（用户记忆、项目 learned.md、项目 MEMORY.md）与单行查看/清空动作。
package memory

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

func buildMemoryFilesSection(c *ui.Context, p theme.Palette, st *State, host Host, wsRoot string, lbl Labels, ic Icons) {
	userPath := ""
	if host.Store != nil {
		userPath = host.Store.UserMemoryFilePath()
	}
	userPrompted := userLatestPromptedAt(st.UserEntries)
	hasProjectData := st.HasProject && (len(st.Project.LearnedEntries) > 0 || strings.TrimSpace(st.Project.SummaryRaw) != "")

	ui.Column(c.Key("memory-files-section")).FillWidth().Gap(theme.Space8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, lbl.FilesSectionTitle).FontSize(theme.FontH3).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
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

		ui.Column(c.Key("memory-files-card")).FillWidth().Radius(p.RCard).Background(p.Card).
			Border(1, p.LineSoft).Clip().Children(func() {
			// 1. 用户记忆文件行
			buildMemoryFileRow(c, p, memoryRowSpec{
				Key:            "memory-file-user",
				Icon:           ic.Book,
				Title:          lbl.UserFileTitle,
				Badge:          lbl.UserFileBadge,
				BadgeTone:      display.BadgeInfo,
				StatusText:     lbl.EntriesCount(len(st.UserEntries)),
				Path:           userPath,
				LastPromptedAt: userPrompted,
				ClearDisabled:  len(st.UserEntries) == 0,
				TopDivider:     false,
				OnView: func() {
					st.Preview = &PreviewFile{
						Kind:           "user",
						Title:          lbl.UserFileTitle,
						Badge:          lbl.UserFileBadge,
						Path:           userPath,
						Content:        formatUserMemoryContent(st.UserEntries),
						LastPromptedAt: userPrompted,
					}
				},
				OnClear: func() {
					st.ClearTarget = &ClearTarget{
						Kind:        ClearKindUserAll,
						Title:       lbl.ClearUserTitle,
						Detail:      lbl.ClearUserDetail(len(st.UserEntries)),
						ConfirmText: lbl.ConfirmDelete,
					}
				},
			}, lbl, ic)

			if !st.HasProject {
				return
			}

			// 2. 项目 learned.md 文件行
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
				TopDivider:     true,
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

			// 3. 项目 MEMORY.md 文件行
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
		viewBtn := ui.ButtonBase(c.Key(spec.Key+"-view")).Grow(1).MinWidth(0).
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
