// projects_dialogs.go 渲染项目目录管理、移除项目、新建多目录项目弹窗及路径缩短辅助。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/form"
)

// buildProjectFoldersDialog 画管理项目多源目录弹窗：设为主目录、移除额外目录、添加源目录。
func (a *app) buildProjectFoldersDialog(c *ui.Context, p palette) {
	if a.projectFoldersModal == "" {
		return
	}
	proj, _ := a.findProject(a.projectFoldersModal)
	if proj == nil {
		a.projectFoldersModal = ""
		return
	}
	m := locales.In(c.Locale())
	projID := proj.ID
	projName := proj.Name
	primary := proj.Path
	folders := append([]string(nil), proj.Folders...)

	a.buildModalDialog(c, p, modalDialogSpec{
		backdropKey: "pfolders-backdrop",
		dialogKey:   "pfolders-dialog",
		label:       m.ProjectFoldersModalLabel(),
		width:       480,
		minWidth:    320,
		estHeight:   min(float32(420), float32(180+len(folders)*46)),
		onClose: func() {
			a.projectFoldersModal = ""
			a.projectEditName = ""
		},
		body: func() {
			ui.Column(c).FillWidth().Padding(20, 20, 12, 20).Gap(8).Children(func() {
				ui.Text(c, m.ProjectFoldersModalTitle(projName)).FontSize(14).FontWeight(500).TextColor(p.ink)
				ui.Text(c, m.ProjectFoldersModalDesc()).
					FontSize(12.5).LineHeight(1.5).TextColor(p.inkMuted)
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					box, _ := form.TextField(c, p.core, form.TextFieldSpec{
						InputKey:    "pedit-name-in",
						Value:       &a.projectEditName,
						Handle:      &a.projectEditInput,
						Label:       m.ProjectEditNameLabel(),
						Placeholder: m.ProjectEditNameLabel(),
						Height:      30,
						FontSize:    13,
						OnTextKey: func(k ui.TextKey) bool {
							if k.Mods == 0 && k.Key == ui.KeyEnter {
								a.renameProject(projID, a.projectEditName)
								return true
							}
							return false
						},
					})
					box.Grow(1).MinWidth(0)
					a.dialogActionButton(c, "pedit-save-name", m.ProjectEditSave(), dialogToneSecondary, false, p, func() {
						a.renameProject(projID, a.projectEditName)
					})
				})
			})
			ui.Scroll(c.Key("pfolders-scroll")).FillWidth().MaxHeight(240).Children(func() {
				ui.Column(c).FillWidth().Padding(0, 20).Gap(6).Children(func() {
					for i, dir := range folders {
						d := dir
						isPrimary := filepath.Clean(d) == filepath.Clean(primary)
						ui.Row(c.Key(fmt.Sprintf("pfolder-row-%d", i))).FillWidth().Padding(8, 10).Gap(8).
							Radius(p.rBtn).Background(p.card).Border(1, p.lineSoft).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, iconFolderOpen).Size(14, 14).TextColor(p.inkMuted).Shrink(0)
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
									ui.Text(c, filepath.Base(d)).FontSize(13).FontWeight(500).TextColor(p.ink).SingleLine()
									if isPrimary {
										ui.Text(c, m.ProjectFoldersPrimaryBadge()).FontSize(11).FontWeight(500).TextColor(p.accent).
											Padding(1, 5).Radius(p.rXS).Background(p.accentDim).SingleLine()
									}
								})
								ui.Text(c, shortenHomePath(d)).FontSize(11.5).TextColor(p.inkFaint).SingleLine()
							})
							if !isPrimary {
								actionButton(c, p, actionButtonSpec{
									key:     fmt.Sprintf("pfolder-pri-%d", i),
									label:   m.ProjectFoldersSetPrimary(),
									tone:    actionToneGhost,
									size:    actionSizeSM,
									onClick: func() { a.setPrimaryFolder(projID, d) },
								})
							}
							if len(folders) > 1 {
								iconButton(c, p, iconButtonSpec{
									key:      fmt.Sprintf("pfolder-rm-%d", i),
									icon:     iconClose,
									label:    m.ProjectFoldersRemoveLabel(filepath.Base(d)),
									tooltip:  m.ProjectFoldersRemoveTooltip(),
									size:     24,
									iconSize: 12,
									radius:   p.rSM,
									tone:     iconToneDangerHover,
									onClick:  func() { a.removeFolderFromProject(projID, d) },
								})
							}
						})
					}
				})
			})
			ui.Row(c).FillWidth().Padding(16, 20, 20, 20).Gap(8).AlignItems(ui.Center).Children(func() {
				a.dialogActionButton(c, "pfolders-add", m.ProjectMenuAddFolder(), dialogToneSecondary, false, p, func() {
					a.addFolderToProjectFromDialog(projID)
				})
				ui.Spacer(c)
				a.dialogActionButton(c, "pfolders-done", m.CommonDone(), dialogTonePrimary, false, p, func() {
					a.renameProject(projID, a.projectEditName)
					a.projectFoldersModal = ""
					a.projectEditName = ""
				})
			})
		},
	})
}

// buildProjectRemoveDialog 画移除项目确认框（仅从 Plume 列表移除，不删本地磁盘文件）。
func (a *app) buildProjectRemoveDialog(c *ui.Context, p palette) {
	st := a.projectRemoveConfirm
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
	pid := st.projectID
	a.buildConfirmDialog(c, p, confirmDialogSpec{
		backdropKey:  "premove-backdrop",
		dialogKey:    "premove-dialog",
		label:        m.ProjectRemoveDialogLabel(),
		width:        400,
		estHeight:    176,
		title:        m.ProjectRemoveDialogTitle(st.name),
		detail:       m.ProjectRemoveDialogDetail(),
		cancelKey:    "premove-cancel",
		confirmKey:   "premove-confirm",
		confirmLabel: m.CommonRemove(),
		confirmTone:  dialogToneDanger,
		onCancel:     func() { a.projectRemoveConfirm = nil },
		onConfirm: func() {
			a.projectRemoveConfirm = nil
			a.removeProject(pid)
		},
	})
}

// openProjectCreateDialog 打开「创建项目」对话框（对齐旧 Plume ProjectList.tsx 的 setCreating(true)）。
func (a *app) openProjectCreateDialog() {
	a.closeTransientPopovers()
	state := &projectCreateState{}
	a.projectCreate = state
	state.nameInput.Focus()
}

// pickProjectCreateFolder 调系统目录选择框，把选中的目录追加进草稿（已在列表里的不重复加）。
func (a *app) pickProjectCreateFolder() {
	dlg := a.openDirDialog
	if dlg == nil {
		return
	}
	state := a.projectCreate
	update := a.update
	go func() {
		paths, err := dlg(mygo.OpenDialogOptions{
			Title:     locales.ProjectCreateAddFolderTitle(),
			Directory: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		picked := filepath.Clean(paths[0])
		update(func() {
			// 选择框开着时对话框可能已经关了或换了一份草稿。
			if a.projectCreate != state || slices.Contains(state.folders, picked) {
				return
			}
			state.folders = append(state.folders, picked)
		})
	}()
}

func (a *app) submitProjectCreate() {
	state := a.projectCreate
	if state == nil || len(state.folders) == 0 {
		return
	}
	if a.createProject(state.name, state.folders) != nil {
		a.projectCreate = nil
	}
}

// buildProjectCreateDialog 画对齐旧 Plume ProjectDialog.tsx（新建模式）的 520px 对话框：
// 名称字段、「源文件夹」卡片（每行文件夹名，悬停给完整路径；第一个是主文件夹，其余悬停出「设为主文件夹」），底部取消与创建。
func (a *app) buildProjectCreateDialog(c *ui.Context, p palette) {
	state := a.projectCreate
	if state == nil {
		return
	}
	m := locales.In(c.Locale())
	_, winH := c.Size()
	reduced := a.reduceMotion(c)
	closeDialog := func() { a.projectCreate = nil }

	a.buildModalDialog(c, p, modalDialogSpec{
		backdropKey: "pcreate-backdrop",
		dialogKey:   "pcreate-dialog",
		label:       m.ProjectCreateTitle(),
		width:       520,
		estHeight:   float32(300 + len(state.folders)*44),
		onClose:     closeDialog,
		body: func() {
			ui.Column(c).FillWidth().Padding(20, 20, 0, 20).Children(func() {
				ui.Text(c, m.ProjectCreateTitle()).FontSize(14).FontWeight(500).TextColor(p.ink)
			})
			ui.Scroll(c.Key("pcreate-scroll")).FillWidth().MaxHeight(min(float32(420), winH*0.5)).Children(func() {
				ui.Column(c).FillWidth().Padding(16, 20, 4, 20).Children(func() {
					form.TextField(c, p.core, form.TextFieldSpec{
						BoxKey:      "pcreate-name-field",
						InputKey:    "pcreate-name",
						Value:       &state.name,
						Handle:      &state.nameInput,
						PrefixIcon:  iconFolder,
						Label:       m.ProjectCreateNamePlaceholder(),
						Placeholder: m.ProjectCreateNamePlaceholder(),
						Height:      34,
						FontSize:    14,
						PadX:        16,
						CardBg:      true,
						// 名称往往是按「创建」前最后碰的东西，回车直接创建。
						OnTextKey: func(k ui.TextKey) bool {
							if k.Mods == 0 && k.Key == ui.KeyEnter {
								a.submitProjectCreate()
								return true
							}
							if k.Mods == 0 && k.Key == ui.KeyEscape {
								closeDialog()
								return true
							}
							return false
						},
					})

					ui.Row(c).FillWidth().Padding(20, 0, 8, 0).AlignItems(ui.Center).Children(func() {
						ui.Text(c, m.ProjectCreateSourceFolders()).FontSize(14).TextColor(p.ink).SingleLine()
						ui.Spacer(c)
						if len(state.folders) > 0 {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, iconMonitor).Size(13, 13).TextColor(p.inkFaint).Shrink(0)
								ui.Text(c, m.ProjectCreateThisComputer()).FontSize(13).TextColor(p.inkFaint).SingleLine()
							})
						}
					})

					ui.Column(c.Key("pcreate-folders")).FillWidth().Radius(16).Background(p.card).Clip().Children(func() {
						if len(state.folders) == 0 {
							ui.Column(c).FillWidth().Padding(28, 16).Gap(12).AlignItems(ui.Center).Children(func() {
								ui.Text(c, m.ProjectCreateAddFolderTitle()).FontSize(14).TextColor(p.inkMuted).SingleLine()
								actionButton(c, p, actionButtonSpec{
									key:      "pcreate-add-first",
									label:    m.CommonAdd(),
									icon:     iconFolderPlus,
									iconSize: 14,
									tone:     actionToneSecondary,
									size:     actionSizeXL,
									onClick:  a.pickProjectCreateFolder,
								})
							})
							return
						}
						for index, folder := range state.folders {
							a.buildProjectCreateFolderRow(c, p, state, index, folder, reduced)
						}
						addRow := ui.ButtonBase(c.Key("pcreate-add-folder")).FillWidth().Height(44).Padding(0, 16).
							Cursor(ui.CursorPointer).Label(m.ProjectCreateAddFolderButton())
						addForeground := p.inkMuted
						addBackground := ui.Transparent
						if addRow.Hovered() {
							addForeground = p.ink
							addBackground = p.cardHover
						}
						p.hover(addRow.Background(addBackground)).Children(func() {
							ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, iconFolderPlus).Size(15, 15).TextColor(addForeground).Shrink(0)
								ui.Text(c, m.ProjectCreateAddFolderButton()).FontSize(14).TextColor(addForeground).SingleLine()
							})
						})
						addRow.OnClick(a.pickProjectCreateFolder)
					})
				})
			})
			ui.Row(c).FillWidth().Padding(20).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				a.dialogActionButton(c, "pcreate-cancel", m.CommonCancel(), dialogToneSecondary, false, p, closeDialog)
				a.dialogActionButton(c, "pcreate-submit", m.ProjectCreateTitle(), dialogTonePrimary, len(state.folders) == 0, p, a.submitProjectCreate)
			})
		},
	})
}

// buildProjectCreateFolderRow 画源文件夹卡片里的一行：行上只写文件夹名，完整路径放悬停提示里，
// 一行绝对路径要读过一长串前缀才看到不同的那一段。「设为主文件夹」只在悬停时显出，但一直占位，露出来时行不挪。
func (a *app) buildProjectCreateFolderRow(c *ui.Context, p palette, state *projectCreateState, index int, folder string, reduced bool) {
	m := locales.In(c.Locale())
	name := filepath.Base(folder)
	row := ui.Row(c.Key("pcreate-folder-"+folder)).FillWidth().Height(44).Padding(0, 16).Gap(10).
		AlignItems(ui.Center).Tooltip(folder)
	hovered := row.Hovered()
	row.Children(func() {
		ui.Icon(c, iconFolder).Size(15, 15).TextColor(p.inkMuted).Shrink(0)
		ui.Text(c, name).FontSize(14).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
		if index == 0 {
			ui.Text(c, m.ProjectCreatePrimaryBadge()).FontSize(12).TextColor(p.inkFaint).SingleLine().Padding(0, 6).Shrink(0).
				Tooltip(m.ProjectCreatePrimaryTooltip())
		} else {
			reveal := ui.Box(c.Key("pcreate-make-main-wrap-" + folder)).Shrink(0)
			revealTarget := float32(0)
			if hovered {
				revealTarget = 1
			}
			alpha := animateToOrJump(reveal, "op", revealTarget, hoverFadeAnimation(), reduced)
			reveal.Opacity(alpha).IgnoreInput(!hovered).Children(func() {
				actionButton(c, p, actionButtonSpec{
					key:     "pcreate-make-main-" + folder,
					label:   m.ProjectCreateSetPrimary(),
					tooltip: m.ProjectCreateSetPrimaryTooltip(name),
					tone:    actionToneGhost,
					size:    actionSizeXS,
					onClick: func() {
						rest := slices.DeleteFunc(slices.Clone(state.folders), func(entry string) bool { return entry == folder })
						state.folders = append([]string{folder}, rest...)
					},
				})
			})
		}
		a.sidebarSmallIconButton(c, "pcreate-remove-"+folder, m.ProjectCreateRemoveFolderLabel(name), m.ProjectCreateRemoveFolderTooltip(), iconClose, false, p, func() {
			state.folders = slices.DeleteFunc(slices.Clone(state.folders), func(entry string) bool { return entry == folder })
		}, nil)
	})
}

var (
	cachedHomeOnce sync.Once
	cachedHomeDir  string
)

func shortenHomePath(p string) string {
	cachedHomeOnce.Do(func() {
		if h, err := os.UserHomeDir(); err == nil {
			cachedHomeDir = h
		}
	})
	if cachedHomeDir != "" && strings.HasPrefix(p, cachedHomeDir) {
		rel := strings.TrimPrefix(p, cachedHomeDir)
		if rel == "" || strings.HasPrefix(rel, string(filepath.Separator)) {
			return "~" + rel
		}
	}
	return p
}

func shiftShortcutLabel(key string) string {
	if shortcutLabel("A") == "⌘A" {
		return "⇧⌘" + key
	}
	return "Ctrl+Shift+" + key
}
