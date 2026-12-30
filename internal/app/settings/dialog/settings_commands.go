// settings_commands.go 承载设置页「Agent 能力 / 命令」分组的宿主接线、异步扫描刷新、文件打开与废纸篓移除。
package dialog

import (
	"errors"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	commandsview "plume/internal/app/settings/commands"
	"plume/internal/app/settings/storage"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
)

func (a *view) commandsState() *commandsview.State {
	return a.host.commandsState()
}

func (a *view) deactivateCommandsSettings() {
	a.uiState().SettingsCommandsActive = false
	if a.host != nil && a.host.commands != nil {
		a.host.commands.ResetOverlays()
	}
}

func (a *view) switchSettingsSection(id statenav.SettingsSectionID) {
	a.app.Settings.SetSection(id)
	a.uiState().ScrollToTop()
	if a.host != nil && a.host.Appearance != nil {
		a.host.Appearance.CloseTransientOverlays()
	}
	if a.host != nil && a.host.Storage != nil {
		a.host.Storage.CloseTransientOverlays()
	}
	if id != statenav.SecDefaultModels {
		a.deactivateDefaultModelsSettings()
	} else {
		a.loadDefaultModelsMemorySync(a.defaultModelsState())
	}
	if id != statenav.SecCommands {
		a.deactivateCommandsSettings()
	}
	if id != statenav.SecPersonalization {
		a.deactivatePersonalizationSettings()
	}
	if id != statenav.SecMotion {
		a.deactivateMotionSettings()
	}
	if id != statenav.SecReading {
		a.deactivateReadingSettings()
	}
	if id == statenav.SecStorage {
		storage.RefreshStorageInfo(a.app, a.host.storageHost())
	}
}

func (a *view) openCommandsSettings() {
	st := a.commandsState()
	st.ResetOverlays()
	a.uiState().SettingsCommandsActive = false
	st.Notify()
	a.app.OpenSettings(statenav.SecCommands)
}

func (a *view) commandsSettingsProjects() []commandsview.ProjectChoice {
	if len(a.app.Projects) == 0 {
		return nil
	}
	raw := make([]commandsview.ProjectChoice, 0, len(a.app.Projects))
	for _, proj := range a.app.Projects {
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

func (a *view) commandsSettingsActiveCWD() string {
	return commands.IsAbsoluteProject(a.commandsState().ActiveCWD(a.commandsSettingsProjects()))
}

func (a *view) commandsSettingsHost() commandsview.Host {
	c := ui.Current()
	baseEntries := kit.BuiltinCommandEntries(locales.In(""))
	builtins := make([]commandsview.BuiltinItem, 0, len(baseEntries))
	for _, entry := range baseEntries {
		name := entry.Name
		builtins = append(builtins, commandsview.BuiltinItem{
			Name: name,
			Description: func() string {
				for _, cur := range kit.BuiltinCommandEntries(locales.In(c.Locale())) {
					if cur.Name == name {
						return cur.Description
					}
				}
				return ""
			},
			ArgumentHint: entry.ArgumentHint,
		})
	}
	activeLocale := func() string {
		if c != nil {
			return ui.Untrack(c.Locale)
		}
		return locales.ActiveLocale()
	}
	return commandsview.Host{
		Projects:       a.commandsSettingsProjects,
		Builtins:       builtins,
		DataDir:        a.app.DataDir,
		Reduced:        a.app.ReduceMotion(),
		OnRefresh:      func() { a.startCommandsRefresh(commandsRefreshOptions{force: true, notifyInline: true}) },
		OnScopeChanged: func(_ string) { a.startCommandsRefresh(commandsRefreshOptions{force: true, notifyInline: true}) },
		OnOpenPath:     func(path string) { a.openCommandFile(path) },
		OnOpenFolder:   func(scope commands.Scope, cwd string) { a.openCommandFolder(scope, cwd, activeLocale()) },
		OnCreate: func(name string, scope commands.Scope, cwd string) {
			a.createCommandFromSettings(name, scope, cwd, activeLocale())
		},
		OnRemove: func(cmd commands.DiskCommand, cwd string) { a.removeCommandFromSettings(cmd, cwd, activeLocale()) },
	}
}

func (a *view) buildCommandsSettingsPage() {
	st := a.commandsState()
	host := a.commandsSettingsHost()
	if !a.app.Settings.SettingsOpen {
		commandsview.BuildPage(st, host)
		return
	}
	if a.app.Settings.SettingsSection == statenav.SecCommands {
		cwd := commands.IsAbsoluteProject(st.ActiveCWD(a.commandsSettingsProjects()))
		key := a.app.DataDir + "\x00" + cwd
		uiSt := a.uiState()
		if !uiSt.SettingsCommandsActive || (!st.Loading && st.LoadedKey != key) {
			uiSt.SettingsCommandsActive = true
			// 因为此处位于视图构建体内，同步兜底路径不得写信号以免触发 OwnedWrites。
			a.startCommandsRefresh(commandsRefreshOptions{force: true, notifyInline: false})
		}
	}
	commandsview.BuildPage(st, host)
}

func (a *view) buildCommandsSettingsOverlays() {
	active := ui.NewMemo(func() bool {
		return a.app.Settings.WatchOpen() && a.app.Settings.WatchSection() == statenav.SecCommands
	})
	ui.DynamicOn(active.Get, func(on bool) {
		if !on {
			return
		}
		commandsview.BuildOverlays(a.commandsState(), a.commandsSettingsHost())
	})
}

type commandsRefreshOptions struct {
	force        bool
	notifyInline bool
}

func (a *view) refreshSettingsCommands(force bool) {
	a.startCommandsRefresh(commandsRefreshOptions{force: force, notifyInline: true})
}

func (a *view) startCommandsRefresh(opts commandsRefreshOptions) {
	st := a.commandsState()
	cwd := a.commandsSettingsActiveCWD()
	dataDir := a.app.DataDir
	key := dataDir + "\x00" + cwd
	if !opts.force && st.Loaded && st.LoadedKey == key {
		return
	}
	st.Dir = commands.PersonalDir(dataDir)
	st.ProjectDir = commands.ProjectDir(cwd)
	// 因为扫盘在后台协程异步执行，切换项目期间保留旧的 Result/Loaded/LoadedKey 直到 apply 原子替换，
	// 避免过渡帧清空列表引发空态卡片卸载与下方「内置」区块跳动闪烁；重名校验由 LoadedKey 匹配守卫隔离旧结果。
	st.LoadGen++
	gen := st.LoadGen
	st.Loading = true
	update := a.app.RT.DispatchFn()

	apply := func(res commands.LoadResult, notify bool) {
		if st.LoadGen != gen {
			return
		}
		if a.commandsSettingsActiveCWD() != cwd {
			st.Loading = false
			if a.app.Settings.SettingsOpen && a.app.Settings.SettingsSection == statenav.SecCommands {
				a.startCommandsRefresh(commandsRefreshOptions{force: true, notifyInline: notify})
			}
			return
		}
		st.Result = res
		st.Dir = commands.PersonalDir(dataDir)
		st.ProjectDir = commands.ProjectDir(cwd)
		st.Loaded = true
		st.Loading = false
		st.LoadedKey = key
		if notify {
			st.Notify()
		}
	}
	if update == nil {
		apply(commands.LoadForWorkspace(dataDir, cwd), opts.notifyInline)
		return
	}
	go func() {
		res := commands.LoadForWorkspace(dataDir, cwd)
		update(func() { apply(res, true) })
	}()
}

func (a *view) openCommandFile(path string) {
	var err error
	if a.app.Host.OpenCommandFileFn != nil {
		err = a.app.Host.OpenCommandFileFn(path)
	} else if ed, ok := kit.PreferredEditorFor(ui.Untrack(a.app.Prefs.PreferredEditor)); ok {
		err = kit.OpenPathInEditor(ed, path, 0)
	} else {
		err = a.app.Host.OpenLocalPathChecked(path)
	}
	if err != nil {
		a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
}

func (a *view) openCommandFolder(scope commands.Scope, cwd, locale string) {
	dir, err := commands.EnsureFolder(a.app.DataDir, cwd, scope)
	if err != nil {
		msg := err.Error()
		if errors.Is(err, commands.ErrScopeNeedsProject) {
			msg = locales.In(locale).CmdScopeNeedsProject()
		}
		a.app.PushToast(ui.Toast{Title: msg, Type: "error"})
		return
	}
	if err := a.app.Host.OpenLocalPathChecked(dir); err != nil {
		a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
}

func commandCreateErrorText(err error, name, locale string) string {
	m := locales.In(locale)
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

func (a *view) createCommandFromSettings(name string, scope commands.Scope, cwd, locale string) {
	st := a.commandsState()
	st.CreateBusy = true
	st.CreateError = ""
	st.Notify()
	dataDir := a.app.DataDir
	tpl := locales.In(locale).CmdTemplate(name)
	update := a.app.RT.DispatchFn()

	finish := func(file string, err error) {
		if err != nil {
			st.CreateError = commandCreateErrorText(err, name, locale)
			st.CreateBusy = false
			st.Notify()
			return
		}
		st.Creating = false
		st.CreateBusy = false
		st.CreateName = ""
		st.CreateError = ""
		a.openCommandFile(file)
		if scope == commands.ScopeUser {
			st.ShownProject = ""
		}
		if a.host.InvalidateAutocompleteCaches != nil {
			a.host.InvalidateAutocompleteCaches()
		}
		a.refreshSettingsCommands(true)
		st.Notify()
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

func (a *view) removeCommandFromSettings(cmd commands.DiskCommand, cwd, locale string) {
	st := a.commandsState()
	st.SetPending(cmd.Path, true)
	dataDir := a.app.DataDir
	update := a.app.RT.DispatchFn()
	trashFn := a.app.Host.TrashPathFn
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
		m := locales.In(locale)
		if notLoaded {
			a.app.PushToast(ui.Toast{Title: m.CmdDeleteFailed(m.CmdNotALoadedCommand()), Type: "error"})
		} else if err != nil {
			a.app.PushToast(ui.Toast{Title: m.CmdDeleteFailed(err.Error()), Type: "error"})
		}
		st.SetPending(cmd.Path, false)
		if a.host.InvalidateAutocompleteCaches != nil {
			a.host.InvalidateAutocompleteCaches()
		}
		a.refreshSettingsCommands(true)
		st.Notify()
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
