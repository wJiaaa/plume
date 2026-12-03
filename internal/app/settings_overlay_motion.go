// settings_overlay_motion.go 管理设置页弹窗的开关动效、焦点两帧落位、子浮层嵌套判定，
// 以及设置页「命令」分组的宿主接线、异步刷新与打开/移入废纸篓桥接。
package app

import (
	"errors"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/commands"
	"plume/internal/locales"
	"plume/internal/ui/theme"
	commandsview "plume/internal/view/commands"
)

const settingsOverlayEpsilon = dialogOverlayEpsilon

// settingsOverlayState 追踪设置浮层的打开边沿与初始焦点落位，避免散落字段堆入 app。
// focusStage 采用两帧延迟（1=等待 coreOverlay 记录打开前焦点，2=把焦点切到当前选中章节），
// 确保 MyGo 的 openOverlay 先保存原焦点，关闭设置时能自动归还给打开前的控件。
type settingsOverlayState struct {
	wasOpen               bool
	focusStage            uint8
	suppressBackdropPress bool
}

func (a *app) settingsOverlayMotion(c *ui.Context, open, reduced bool) (*theme.DialogMotionTrack, float32, bool) {
	return dialogOverlayMotion(c, "settings-overlay-open", open, reduced)
}

func settingsDialogEffect(track *theme.DialogMotionTrack, progress float32, moving bool) ui.Effect {
	return dialogOverlayEffect(track, progress, moving)
}

// hasSettingsChildOverlay 返回当前是否有叠加在设置弹窗之上的子弹窗或浮层，避免外侧点击/Escape 误关设置。
func (a *app) hasSettingsChildOverlay() bool {
	return a.modelMenuOpen ||
		(a.settingsSection == secModels && a.hasSettingsModelsOverlay()) ||
		(a.settingsSection == secCommands && a.settingsCommands.HasChildOverlay()) ||
		a.hasSessionDialog() ||
		a.hasProjectDialog() ||
		a.hasSkinStudioDialog() ||
		a.archivedClearConfirm ||
		a.storagePurgeConfirm != nil ||
		len(a.archivedBatchDeleteIDs) > 0 ||
		a.terminalCloseConfirm != nil ||
		a.terminalRename != nil ||
		a.fileDeleteConfirm != nil ||
		a.fileConflictConfirm != nil ||
		a.modelSwitchConfirm != nil ||
		a.fullAccessConfirm ||
		a.revertConfirm != nil ||
		a.retryConfirm ||
		a.lightbox != nil ||
		a.colorPickerKey != ""
}

func (a *app) deactivateCommandsSettings() {
	a.settingsCommandsActive = false
	a.settingsCommands.ResetOverlays()
}

func (a *app) switchSettingsSection(id settingsSectionID) {
	a.settingsSection = id
	a.settingsScroll = ui.ScrollState{}
	a.colorPickerKey = ""
	if id != secCommands {
		a.deactivateCommandsSettings()
	}
	if id == secStorage {
		a.refreshStorageInfo()
	}
}

func (a *app) commandsSettingsProjects() []commandsview.ProjectChoice {
	if len(a.projects) == 0 {
		return nil
	}
	raw := make([]commandsview.ProjectChoice, 0, len(a.projects))
	for _, proj := range a.projects {
		abs := commands.IsAbsoluteProject(proj.Path)
		if abs == "" {
			continue
		}
		raw = append(raw, commandsview.ProjectChoice{
			Path: abs,
			Name: proj.Name,
		})
	}
	return commandsview.DeduplicateProjects(raw)
}

func (a *app) commandsSettingsActiveCWD() string {
	return commands.IsAbsoluteProject(a.settingsCommands.ActiveCWD(a.commandsSettingsProjects()))
}

func (a *app) commandsSettingsHost(c *ui.Context, m locales.Messages) commandsview.Host {
	entries := builtinCommandEntries(m)
	builtins := make([]commandsview.BuiltinItem, 0, len(entries))
	for _, entry := range entries {
		builtins = append(builtins, commandsview.BuiltinItem{
			Name:         entry.Name,
			Description:  entry.Description,
			ArgumentHint: entry.ArgumentHint,
		})
	}
	return commandsview.Host{
		Projects:       a.commandsSettingsProjects(),
		Builtins:       builtins,
		DataDir:        a.dataDir,
		Reduced:        a.reduceMotion(c),
		OnRefresh:      func() { a.refreshSettingsCommands(true) },
		OnScopeChanged: func(_ string) { a.refreshSettingsCommands(true) },
		OnOpenPath:     func(path string) { a.openCommandFile(path) },
		OnOpenFolder:   func(scope commands.Scope, cwd string) { a.openCommandFolder(scope, cwd, m) },
		OnCreate:       func(name string, scope commands.Scope, cwd string) { a.createCommandFromSettings(name, scope, cwd, m) },
		OnRemove:       func(cmd commands.DiskCommand, cwd string) { a.removeCommandFromSettings(cmd, cwd, m) },
	}
}

func (a *app) buildCommandsSettingsPage(c *ui.Context, p palette, m locales.Messages) {
	host := a.commandsSettingsHost(c, m)
	if !a.settingsOpen {
		commandsview.BuildPage(c, p.core, m, &a.settingsCommands, host)
		return
	}
	if a.settingsSection == secCommands {
		cwd := commands.IsAbsoluteProject(a.settingsCommands.ActiveCWD(host.Projects))
		key := a.dataDir + "\x00" + cwd
		if !a.settingsCommandsActive || (!a.settingsCommands.Loading && a.settingsCommands.LoadedKey != key) {
			a.settingsCommandsActive = true
			a.refreshSettingsCommands(true)
		}
	}
	commandsview.BuildPage(c, p.core, m, &a.settingsCommands, host)
}

func (a *app) buildCommandsSettingsOverlays(c *ui.Context, p palette) {
	if !a.settingsOpen || a.settingsSection != secCommands || !a.settingsCommands.HasChildOverlay() {
		return
	}
	m := locales.In(c.Locale())
	commandsview.BuildOverlays(c, p.core, m, &a.settingsCommands, a.commandsSettingsHost(c, m))
}

func (a *app) refreshSettingsCommands(force bool) {
	cwd := a.commandsSettingsActiveCWD()
	dataDir := a.dataDir
	key := dataDir + "\x00" + cwd
	if !force && a.settingsCommands.Loaded && a.settingsCommands.LoadedKey == key {
		return
	}
	a.settingsCommands.Dir = commands.PersonalDir(dataDir)
	a.settingsCommands.ProjectDir = commands.ProjectDir(cwd)
	if a.settingsCommands.LoadedKey != key {
		a.settingsCommands.Result = commands.LoadResult{}
		a.settingsCommands.Loaded = false
		a.settingsCommands.LoadedKey = ""
	}
	a.settingsCommands.LoadGen++
	gen := a.settingsCommands.LoadGen
	a.settingsCommands.Loading = true
	update := a.update

	apply := func(res commands.LoadResult) {
		if a.settingsCommands.LoadGen != gen {
			return
		}
		if a.commandsSettingsActiveCWD() != cwd {
			a.settingsCommands.Loading = false
			if a.settingsOpen && a.settingsSection == secCommands {
				a.refreshSettingsCommands(true)
			}
			return
		}
		a.settingsCommands.Result = res
		a.settingsCommands.Dir = commands.PersonalDir(dataDir)
		a.settingsCommands.ProjectDir = commands.ProjectDir(cwd)
		a.settingsCommands.Loaded = true
		a.settingsCommands.Loading = false
		a.settingsCommands.LoadedKey = key
	}
	if update == nil {
		apply(commands.LoadForWorkspace(dataDir, cwd))
		return
	}
	go func() {
		res := commands.LoadForWorkspace(dataDir, cwd)
		update(func() { apply(res) })
	}()
}

func (a *app) openCommandFile(path string) {
	var err error
	if a.openCommandFileFn != nil {
		err = a.openCommandFileFn(path)
	} else if ed, ok := a.preferredEditor(); ok {
		err = openPathInEditor(ed, path, 0)
	} else {
		err = a.openSystemPath(path)
	}
	if err != nil {
		a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
}

func (a *app) openSystemPath(path string) error {
	if a.openPathFn != nil {
		return a.openPathFn(path)
	}
	return mygo.Shell.OpenPath(path)
}

func (a *app) openCommandFolder(scope commands.Scope, cwd string, m locales.Messages) {
	dir, err := commands.EnsureFolder(a.dataDir, cwd, scope)
	if err != nil {
		msg := err.Error()
		if errors.Is(err, commands.ErrScopeNeedsProject) {
			msg = m.CmdScopeNeedsProject()
		}
		a.pushToast(ui.Toast{Title: msg, Type: "error"})
		return
	}
	if err := a.openSystemPath(dir); err != nil {
		a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
}

func commandCreateErrorText(err error, name string, m locales.Messages) string {
	switch {
	case errors.Is(err, commands.ErrInvalidName):
		return m.CmdNameInvalid()
	case errors.Is(err, commands.ErrAlreadyExists):
		return m.CmdNameTaken(name)
	case errors.Is(err, commands.ErrScopeNeedsProject):
		return m.CmdScopeNeedsProject()
	default:
		return err.Error()
	}
}

func (a *app) createCommandFromSettings(name string, scope commands.Scope, cwd string, m locales.Messages) {
	a.settingsCommands.CreateBusy = true
	a.settingsCommands.CreateError = ""
	dataDir := a.dataDir
	tpl := m.CmdTemplate(name)
	update := a.update

	finish := func(file string, err error) {
		if err != nil {
			a.settingsCommands.CreateError = commandCreateErrorText(err, name, m)
			a.settingsCommands.CreateBusy = false
			return
		}
		a.settingsCommands.Creating = false
		a.settingsCommands.CreateBusy = false
		a.settingsCommands.CreateName = ""
		a.settingsCommands.CreateError = ""
		a.openCommandFile(file)
		if scope == commands.ScopeUser {
			a.settingsCommands.ShownProject = ""
		}
		a.invalidateAutocompleteCaches()
		a.refreshSettingsCommands(true)
	}
	if update == nil {
		file, err := commands.CreateFile(dataDir, cwd, scope, name, tpl)
		finish(file, err)
		return
	}
	go func() {
		file, err := commands.CreateFile(dataDir, cwd, scope, name, tpl)
		update(func() { finish(file, err) })
	}()
}

func (a *app) removeCommandFromSettings(cmd commands.DiskCommand, cwd string, m locales.Messages) {
	a.settingsCommands.SetPending(cmd.Path, true)
	dataDir := a.dataDir
	update := a.update
	trashFn := a.trashPathFn
	if trashFn == nil {
		trashFn = mygo.Shell.TrashItem
	}

	run := func() (notLoaded bool, err error) {
		loaded := commands.LoadForWorkspace(dataDir, commands.IsAbsoluteProject(cwd))
		if !commands.KnownPaths(loaded)[cmd.Path] {
			return true, nil
		}
		return false, trashFn(cmd.Path)
	}
	finish := func(notLoaded bool, err error) {
		if notLoaded {
			a.pushToast(ui.Toast{Title: m.CmdDeleteFailed(m.CmdNotALoadedCommand()), Type: "error"})
		} else if err != nil {
			a.pushToast(ui.Toast{Title: m.CmdDeleteFailed(err.Error()), Type: "error"})
		}
		a.settingsCommands.SetPending(cmd.Path, false)
		a.invalidateAutocompleteCaches()
		a.refreshSettingsCommands(true)
	}
	if update == nil {
		notLoaded, err := run()
		finish(notLoaded, err)
		return
	}
	go func() {
		notLoaded, err := run()
		update(func() { finish(notLoaded, err) })
	}()
}

// onMainWindowFocused 在主窗口重获焦点时失效外部命令缓存，并在命令设置页打开时立即重扫磁盘。
func (a *app) onMainWindowFocused() {
	a.ac.extCacheAt = time.Time{}
	a.ac.cachedItemsValid = false
	if a.settingsOpen && a.settingsSection == secCommands {
		a.refreshSettingsCommands(true)
	}
}
