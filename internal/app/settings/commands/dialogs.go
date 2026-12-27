// dialogs.go 渲染命令设置页的浮层与弹窗：项目范围下拉 Popover、新建命令模态表单与删除确认弹窗。
package commands

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// BuildOverlays 挂载命令设置页的全部响应式浮层（范围菜单、新建命令弹窗、删除确认弹窗）。
func BuildOverlays(st *State, host Host) {
	if st == nil {
		return
	}
	st.ensureSignals()

	overlay.PopoverHost(st.scopeMenuSig.Get, func() {
		buildScopePopover(st, DeduplicateProjects(host.currentProjects()), host)
	})
	ui.Show(st.creatingSig, func() {
		buildCreateDialog(st, DeduplicateProjects(host.currentProjects()), host)
	})
	ui.Show(st.deleteOpenSig, func() {
		ui.DynamicOn(st.deleteRev.Get, func(uint64) {
			buildDeleteConfirmDialog(st, DeduplicateProjects(host.currentProjects()), host)
		})
	})
}

func buildScopePopover(st *State, choices []ProjectChoice, host Host) {
	activeProj := st.ActiveProject(choices)
	choose := func(nextPath string) {
		prev := st.ShownProject
		st.ShownProject = nextPath
		st.ScopeMenuOpen = false
		st.ProjectDir = commands.ProjectDir(commands.IsAbsoluteProject(nextPath))
		if prev != nextPath {
			// 因为异步扫盘将在下一帧回流，这里仅标记旧结果过期而不清空 Result/Loaded，
			// 避免过渡帧提前卸载空态卡片或已安装列表导致下方「内置」区块跳动闪烁。
			st.resultStale = true
		}
		st.scopeMenuSig.Set(false)
		st.notifyScope()
		if host.OnScopeChanged != nil {
			host.OnScopeChanged(nextPath)
		}
	}

	overlay.Popover(overlay.PopoverSpec{
		Key:       "cmd-scope-popover",
		Anchor:    st.ScopeBtn,
		Placement: overlay.PlacementBottom,
		Align:     overlay.AlignStart,
		Width:     overlay.PopoverWidthDefault,
		MaxHeight: overlay.PopoverMaxHeight,
		Surface:   overlay.SurfaceMenu,
		Role:      ui.RoleMenu,
		Label:     locales.CmdProjectScope,
		OnClose: func() {
			st.setScopeMenuOpen(false)
		},
		Body: func(_ ui.Element) {
			overlay.MenuItem(overlay.MenuItemSpec{
				Key:              "cmd-scope-personal",
				Title:            locales.CmdSourcePersonal,
				Icon:             icons.Monitor,
				IconSize:         14,
				Selected:         func() bool { return activeProj == nil },
				ReserveCheckSlot: true,
				OnClick:          func() { choose("") },
			})
			if len(choices) > 0 {
				overlay.MenuSeparator()
				overlay.MenuSection("cmd-scope-proj-sec", locales.CmdSourceProject, theme.Space4)
				for idx, item := range choices {
					choice := item
					selected := activeProj != nil && activeProj.Path == choice.Path
					overlay.MenuItem(overlay.MenuItemSpec{
						Key:      fmt.Sprintf("cmd-scope-proj-%d", idx),
						Title:    func() string { return choice.Name },
						Icon:     icons.Folder,
						IconSize: 14,
						Selected: func() bool { return selected },
						OnClick:  func() { choose(choice.Path) },
					})
				}
			}
		},
	})
}

type createProblemKind uint8

const (
	createProblemNone createProblemKind = iota
	createProblemInvalid
	createProblemTaken
)

type createFormEval struct {
	canPickProject bool
	targetScope    commands.Scope
	targetDir      string
	trimmed        string
	problemKind    createProblemKind
	createError    string
	busy           bool
	ready          bool
}

func evalCreateForm(st *State, activeProj *ProjectChoice, name string, scope commands.Scope, host Host) createFormEval {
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

	targetScope := scope
	if !canPickProject || (targetScope != commands.ScopeWorkspace && targetScope != commands.ScopeUser) {
		targetScope = commands.ScopeUser
	}

	trimmed := strings.TrimSpace(name)
	var taken map[commands.Scope]map[string]bool
	resultMatchesScope := !st.resultStale && st.ProjectDir == projectDir
	if resultMatchesScope && st.LoadedKey != "" {
		expectedCWD := ""
		if activeProj != nil {
			expectedCWD = commands.IsAbsoluteProject(activeProj.Path)
		}
		resultMatchesScope = st.LoadedKey == host.DataDir+"\x00"+expectedCWD
	}
	if resultMatchesScope {
		taken = commands.TakenPlumeNames(st.Result.Commands)
	}
	problemKind := createProblemNone
	if trimmed != "" {
		if !commands.ValidCreateName(trimmed) {
			problemKind = createProblemInvalid
		} else if taken[targetScope][trimmed] {
			problemKind = createProblemTaken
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
		problemKind:    problemKind,
		createError:    st.CreateError,
		busy:           st.CreateBusy,
		ready:          trimmed != "" && problemKind == createProblemNone && !st.CreateBusy,
	}
}

func buildCreateDialog(st *State, choices []ProjectChoice, host Host) {
	activeProj := st.ActiveProject(choices)
	activeCWD := ""
	if activeProj != nil {
		activeCWD = activeProj.Path
	}
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	closeModal := func() {
		if !st.CreateBusy {
			st.Creating = false
			st.creatingSig.Set(false)
		}
	}

	evalMemo := ui.NewMemo(func() createFormEval {
		_ = st.formRev.Get()
		_ = st.pageRev.Get()
		name := st.createNameSig.Get()
		scope := commands.ScopeUser
		if st.createScopeSegSig.Get() == 0 {
			scope = commands.ScopeWorkspace
		}
		return evalCreateForm(st, activeProj, name, scope, host)
	})

	submit := func() {
		ev := evalCreateForm(st, activeProj, st.createNameSig.Peek(), st.CreateScope, host)
		if !ev.ready {
			return
		}
		if host.OnCreate != nil {
			host.OnCreate(ev.trimmed, ev.targetScope, activeCWD)
		}
	}

	overlay.ModalDialog(overlay.ModalDialogSpec{
		BackdropKey: "cmd-create-backdrop",
		DialogKey:   "cmd-create-dialog",
		Label:       locales.CmdNewCommand,
		Width:       480,
		BlockClose:  func() bool { return st.CreateBusy },
		OnClose:     closeModal,
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20), s.Gap(theme.Space16)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Icon(icons.SquareTerminal).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
					ui.Text(locales.CmdNewCommand).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text))
				})

				ui.Column().Key("cmd-create-form").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
					ui.Text(locales.CmdNameLabel).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))

					hasErr := func() bool {
						ev := evalMemo.Get()
						return ev.problemKind != createProblemNone || ev.createError != ""
					}
					isBusy := func() bool { return evalMemo.Get().busy }

					fieldBox := ui.Row().Key("cmd-create-name-box").Style(
						s.Width(s.Fill), s.Height(theme.HeightForm),
						s.Padding(0, theme.Space10), s.Gap(theme.Space4),
						s.Align(s.Center), s.BorderWidth(1), s.When(isBusy, s.Opacity(0.50)),
						theme.StyleOf(r, func(cur theme.Palette) s.Attr {
							return s.Of(
								s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.Line),
								s.Hover(s.BorderColor(cur.InkFaint.Alpha(0.55))),
								s.FocusWithin(s.BorderColor(cur.InkFaint.Alpha(0.55))),
								s.When(hasErr, s.BorderColor(cur.Danger)),
								theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
							)
						}),
					)
					fieldBox.Children(func() {
						ui.Text("/").Style(s.Font("monospace"), s.FontSize(theme.FontControl), s.TextColor(inkFaint), s.NoShrink(true))
						ti := ui.TextInputBase(st.createNameSig).
							OnChange(func() {
								st.CreateName = st.createNameSig.Peek()
								if st.CreateError != "" {
									st.CreateError = ""
									st.notifyForm()
								}
							}).
							OnSubmit(submit)
						in := ti.Key("cmd-create-name-in").
							Label(locales.CmdNameLabel).
							Style(s.Font("monospace"), s.FontSize(theme.FontControl), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0)).
							Disabled(isBusy).
							Ref(&st.CreateInput).
							ContextMenu(theme.EditContextMenu)
						if st.CreateFocus {
							st.CreateFocus = false
							in.AutoFocus()
						}
						ui.Watch(st.focusSeqSig.Get, func(seq, prev uint64) {
							if seq != prev && st.CreateInput.Valid() {
								st.CreateInput.Focus()
							}
						})
					})

					ui.Text(func() string {
						ev := evalMemo.Get()
						switch ev.problemKind {
						case createProblemInvalid:
							return locales.CmdNameInvalid()
						case createProblemTaken:
							return locales.CmdNameTaken(ev.trimmed)
						}
						if ev.createError != "" {
							return ev.createError
						}
						return locales.CmdNameHint()
					}).Style(
						s.FontSize(theme.FontCaption), s.LineHeight(1.45),
						s.TextColor(func() s.Color {
							cur := r.Get()
							ev := evalMemo.Get()
							if ev.problemKind != createProblemNone || ev.createError != "" {
								return cur.Danger
							}
							return cur.InkFaint
						}),
					)

					if ui.Untrack(evalMemo.Get).canPickProject {
						projName := activeProj.Name
						ui.Column().Key("cmd-create-where").Style(
							s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space6),
							s.Margin(theme.Space8, 0, 0, 0),
						).Children(func() {
							form.SegmentedOptions("cmd-create-scope", st.createScopeSegSig, []form.SegmentedOption{
								{Label: func() string { return locales.CmdScopeProjectNamed(projName) }},
								{Label: locales.CmdSourcePersonal},
							}, false, func(segIdx int) {
								if segIdx == 0 {
									st.CreateScope = commands.ScopeWorkspace
								} else {
									st.CreateScope = commands.ScopeUser
								}
								st.CreateError = ""
								st.notifyForm()
							})
							ui.Text(func() string {
								if evalMemo.Get().targetScope == commands.ScopeUser {
									return locales.CmdScopePersonalDetail()
								}
								return locales.CmdScopeProjectDetail()
							}).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
						})
					}

					ui.RichText(func() {
						ui.Text(locales.CmdWhereLabel).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
						ui.Text(func() string {
							ev := evalMemo.Get()
							displayName := ev.trimmed
							if displayName == "" {
								displayName = "…"
							}
							if ev.targetDir != "" {
								return filepath.Join(ev.targetDir, displayName+".md")
							}
							return displayName + ".md"
						}).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
					}).Key("cmd-create-path").Style(s.LineHeight(1.45))
				})

				type btnState struct {
					busy  bool
					ready bool
				}
				btnMemo := ui.NewMemo(func() btnState {
					ev := evalMemo.Get()
					return btnState{busy: ev.busy, ready: ev.ready}
				})
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
					ui.Spacer()
					ui.DynamicOn(btnMemo.Get, func(bs btnState) {
						overlay.DialogActionButton("cmd-create-cancel", locales.CommonCancel, overlay.DialogToneSecondary, bs.busy, closeModal)
						overlay.DialogActionButton("cmd-create-submit", locales.CmdCreateAndEdit, overlay.DialogTonePrimary, !bs.ready, submit)
					})
				})
			})
		},
	})
}

func buildDeleteConfirmDialog(st *State, choices []ProjectChoice, host Host) {
	target := st.DeleteTarget
	if target == nil {
		return
	}
	activeCWD := st.ActiveCWD(choices)
	overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
		BackdropKey:  "cmd-delete-backdrop",
		DialogKey:    "cmd-delete-confirm",
		Title:        func() string { return locales.CmdDeleteConfirm(target.Name) },
		Detail:       deleteDetailText,
		CancelKey:    "cmd-delete-cancel",
		CancelLabel:  locales.CommonCancel,
		ConfirmKey:   "cmd-delete-ok",
		ConfirmLabel: locales.CommonDelete,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			st.setDeleteTarget(nil)
		},
		OnConfirm: func() {
			cmd := *target
			st.setDeleteTarget(nil)
			if host.OnRemove != nil {
				host.OnRemove(cmd, activeCWD)
			}
		},
	})
}

func deleteDetailText() string {
	switch runtime.GOOS {
	case "darwin":
		return locales.CmdDeleteDetailTrash()
	case "windows":
		return locales.CmdDeleteDetailRecycle()
	default:
		return locales.CmdDeleteDetailTrashLinux()
	}
}
