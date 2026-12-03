// dialogs.go 渲染命令设置页的浮层与弹窗：项目范围下拉 Popover、新建命令模态表单与删除确认弹窗。
package commands

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildOverlays 挂载命令设置页打开中的所有浮层（范围菜单、新建命令弹窗、删除确认弹窗）。
func BuildOverlays(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	if st == nil {
		return
	}
	choices := DeduplicateProjects(host.Projects)
	activeProj := st.ActiveProject(choices)
	activeCWD := ""
	if activeProj != nil {
		activeCWD = activeProj.Path
	}

	if st.ScopeMenuOpen {
		buildScopePopover(c, p, m, st, choices, activeProj, host)
	}
	if st.Creating {
		buildCreateDialog(c, p, m, st, activeProj, activeCWD, host)
	}
	if st.DeleteTarget != nil {
		buildDeleteConfirmDialog(c, p, m, st, activeCWD, host)
	}
}

func buildScopePopover(c *ui.Context, p theme.Palette, m locales.Messages, st *State, choices []ProjectChoice, activeProj *ProjectChoice, host Host) {
	choose := func(nextPath string) {
		prev := st.ShownProject
		st.ShownProject = nextPath
		st.ScopeMenuOpen = false
		st.ProjectDir = commands.ProjectDir(commands.IsAbsoluteProject(nextPath))
		if prev != nextPath {
			st.Result = commands.LoadResult{}
			st.Loaded = false
			st.LoadedKey = ""
		}
		if host.OnScopeChanged != nil {
			host.OnScopeChanged(nextPath)
		}
	}

	overlay.Popover(c, p, overlay.PopoverSpec{
		Key:          "cmd-scope-popover",
		AnchorHandle: st.ScopeBtn,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignStart,
		Width:        overlay.PopoverWidthDefault,
		MaxHeight:    overlay.PopoverMaxHeight,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        m.CmdProjectScope(),
		OnClose: func() {
			st.ScopeMenuOpen = false
		},
		Body: func(_ ui.Element) {
			overlay.MenuItem(c, p, overlay.MenuItemSpec{
				Key:      "cmd-scope-personal",
				Title:    m.CmdSourcePersonal(),
				Icon:     icons.Monitor,
				IconSize: 14,
				Selected: activeProj == nil,
				OnClick:  func() { choose("") },
			})
			if len(choices) > 0 {
				overlay.MenuSeparator(c, p)
				overlay.MenuSection(c, p, "cmd-scope-proj-sec", m.CmdSourceProject(), theme.Space4)
				for idx, item := range choices {
					choice := item
					selected := activeProj != nil && activeProj.Path == choice.Path
					overlay.MenuItem(c, p, overlay.MenuItemSpec{
						Key:      fmt.Sprintf("cmd-scope-proj-%d", idx),
						Title:    choice.Name,
						Icon:     icons.Folder,
						IconSize: 14,
						Selected: selected,
						OnClick:  func() { choose(choice.Path) },
					})
				}
			}
		},
	})
}

type createFormEval struct {
	canPickProject bool
	targetScope    commands.Scope
	targetDir      string
	trimmed        string
	problem        string
	ready          bool
}

func evalCreateForm(st *State, activeProj *ProjectChoice, host Host, m locales.Messages) createFormEval {
	userDir := st.Dir
	if userDir == "" {
		userDir = commands.PersonalDir(host.DataDir)
	}
	projectDir := ""
	if activeProj != nil {
		if abs := commands.IsAbsoluteProject(activeProj.Path); abs != "" {
			projectDir = commands.ProjectDir(abs)
		}
	}
	canPickProject := activeProj != nil && projectDir != ""

	targetScope := st.CreateScope
	if !canPickProject || (targetScope != commands.ScopeWorkspace && targetScope != commands.ScopeUser) {
		targetScope = commands.ScopeUser
	}

	trimmed := strings.TrimSpace(st.CreateName)
	var taken map[commands.Scope]map[string]bool
	if st.ProjectDir == projectDir {
		taken = commands.TakenPlumeNames(st.Result.Commands)
	}
	problem := ""
	if trimmed != "" {
		if !commands.ValidCreateName(trimmed) {
			problem = m.CmdNameInvalid()
		} else if taken[targetScope][trimmed] {
			problem = m.CmdNameTaken(trimmed)
		}
	}

	targetDir := userDir
	if targetScope == commands.ScopeWorkspace && projectDir != "" {
		targetDir = projectDir
	}

	return createFormEval{
		canPickProject: canPickProject,
		targetScope:    targetScope,
		targetDir:      targetDir,
		trimmed:        trimmed,
		problem:        problem,
		ready:          trimmed != "" && problem == "" && !st.CreateBusy,
	}
}

func buildCreateDialog(c *ui.Context, p theme.Palette, m locales.Messages, st *State, activeProj *ProjectChoice, activeCWD string, host Host) {
	closeModal := func() {
		if !st.CreateBusy {
			st.Creating = false
		}
	}
	reduced := host.Reduced || p.Reduced

	submit := func() {
		ev := evalCreateForm(st, activeProj, host, m)
		if !ev.ready {
			return
		}
		if host.OnCreate != nil {
			host.OnCreate(ev.trimmed, ev.targetScope, activeCWD)
		}
	}

	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		BackdropKey: "cmd-create-backdrop",
		DialogKey:   "cmd-create-dialog",
		Label:       m.CmdNewCommand(),
		Width:       480,
		BlockClose:  st.CreateBusy,
		OnClose:     closeModal,
		Body: func() {
			ev := evalCreateForm(st, activeProj, host, m)

			ui.Column(c).FillWidth().Padding(theme.Space20).Gap(theme.Space16).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Icon(c, icons.SquareTerminal).Size(16, 16).TextColor(p.InkMuted).Shrink(0)
					ui.Text(c, m.CmdNewCommand()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				})

				ui.Column(c.Key("cmd-create-form")).FillWidth().Gap(theme.Space6).Children(func() {
					ui.Text(c, m.CmdNameLabel()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)

					fieldBox := ui.Row(c.Key("cmd-create-name-box")).FillWidth().Height(theme.HeightForm).
						Padding(0, theme.Space10).Gap(theme.Space4).Radius(p.RBtn).
						Background(p.Input).AlignItems(ui.Center)
					if st.CreateBusy {
						fieldBox.Opacity(0.50)
					}

					var submitted bool
					fieldBox.Children(func() {
						ui.Text(c, "/").Font("monospace").FontSize(theme.FontControl).TextColor(p.InkFaint).Shrink(0)
						in := ui.TextInputBase(c.Key("cmd-create-name-in"), &st.CreateName).
							Label(m.CmdNameLabel()).Font("monospace").FontSize(theme.FontControl).
							TextColor(p.Ink).Disabled(st.CreateBusy).Grow(1).MinWidth(0).
							Bind(&st.CreateInput).
							ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
						if st.CreateFocus {
							st.CreateFocus = false
							in.Focus()
						}
						if in.Changed() {
							st.CreateError = ""
							ev = evalCreateForm(st, activeProj, host, m)
						}
						submitted = in.Submitted()
					})

					border := p.Line
					if ev.problem != "" || st.CreateError != "" {
						border = p.Danger
					} else if !st.CreateBusy && (st.CreateInput.Focused(c) || fieldBox.Hovered()) {
						border = p.InkFaint.Alpha(0.55)
					}
					p.HoverWith(fieldBox.Border(1, border), motion.FieldFocus())

					if submitted {
						submit()
					}

					hintText := m.CmdNameHint()
					hintColor := p.InkFaint
					if ev.problem != "" {
						hintText = ev.problem
						hintColor = p.Danger
					} else if st.CreateError != "" {
						hintText = st.CreateError
						hintColor = p.Danger
					}
					ui.Text(c, hintText).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(hintColor)

					if ev.canPickProject {
						ui.Column(c.Key("cmd-create-where")).FillWidth().AlignItems(ui.Start).
							Gap(theme.Space6).Margin(theme.Space8, 0, 0, 0).Children(func() {
							segIdx := 0
							if ev.targetScope == commands.ScopeUser {
								segIdx = 1
							}
							labels := []string{
								m.CmdScopeProjectNamed(activeProj.Name),
								m.CmdSourcePersonal(),
							}
							if form.Segmented(c, p, "cmd-create-scope", &segIdx, labels, false, reduced) {
								if segIdx == 0 {
									st.CreateScope = commands.ScopeWorkspace
								} else {
									st.CreateScope = commands.ScopeUser
								}
								st.CreateError = ""
								ev = evalCreateForm(st, activeProj, host, m)
							}
							detail := m.CmdScopeProjectDetail()
							if ev.targetScope == commands.ScopeUser {
								detail = m.CmdScopePersonalDetail()
							}
							ui.Text(c, detail).FontSize(theme.FontCaption).TextColor(p.InkFaint)
						})
					}

					displayName := ev.trimmed
					if displayName == "" {
						displayName = "…"
					}
					previewPath := displayName + ".md"
					if ev.targetDir != "" {
						previewPath = filepath.Join(ev.targetDir, displayName+".md")
					}
					ui.RichText(c.Key("cmd-create-path"),
						ui.Span{Text: m.CmdWhereLabel(), Size: theme.FontCaption, Color: p.InkFaint},
						ui.Span{Text: previewPath, Font: "monospace", Size: theme.FontCaption, Color: p.InkFaint},
					).LineHeight(1.45)
				})

				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					ui.Spacer(c)
					overlay.DialogActionButton(c, p, "cmd-create-cancel", m.CommonCancel(), overlay.DialogToneSecondary, st.CreateBusy, closeModal)
					overlay.DialogActionButton(c, p, "cmd-create-submit", m.CmdCreateAndEdit(), overlay.DialogTonePrimary, !ev.ready, submit)
				})
			})
		},
	})
}

func buildDeleteConfirmDialog(c *ui.Context, p theme.Palette, m locales.Messages, st *State, activeCWD string, host Host) {
	target := st.DeleteTarget
	if target == nil {
		return
	}
	overlay.ConfirmDialog(c, p, overlay.ConfirmDialogSpec{
		BackdropKey:  "cmd-delete-backdrop",
		DialogKey:    "cmd-delete-confirm",
		Title:        m.CmdDeleteConfirm(target.Name),
		Detail:       deleteDetailText(m),
		CancelKey:    "cmd-delete-cancel",
		CancelLabel:  m.CommonCancel(),
		ConfirmKey:   "cmd-delete-ok",
		ConfirmLabel: m.CommonDelete(),
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			st.DeleteTarget = nil
		},
		OnConfirm: func() {
			cmd := *target
			st.DeleteTarget = nil
			if host.OnRemove != nil {
				host.OnRemove(cmd, activeCWD)
			}
		},
	})
}

func deleteDetailText(m locales.Messages) string {
	switch runtime.GOOS {
	case "darwin":
		return m.CmdDeleteDetailTrash()
	case "windows":
		return m.CmdDeleteDetailRecycle()
	default:
		return m.CmdDeleteDetailTrashLinux()
	}
}
