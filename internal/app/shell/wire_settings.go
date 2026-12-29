// wire_settings.go 在壳层装配设置垂直业务域（providers/models/appearance/storage/dialog）与外观宿主的局部 Host 结构体。
package shell

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	deskbridge "plume/internal/app/desktop/bridge"
	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/desktop/bridge/web/chromesync"
	deskmedia "plume/internal/app/desktop/media"
	deskoverlays "plume/internal/app/desktop/overlays"
	deskupdater "plume/internal/app/desktop/updater"
	panelbrowser "plume/internal/app/panel/browser"
	setappearance "plume/internal/app/settings/appearance"
	setdialog "plume/internal/app/settings/dialog"
	browserset "plume/internal/app/settings/dialog/browser"
	sessionsset "plume/internal/app/settings/dialog/sessions"
	spawnset "plume/internal/app/settings/dialog/spawnsession"
	subagentset "plume/internal/app/settings/dialog/subagents"
	setmodels "plume/internal/app/settings/models"
	setproviders "plume/internal/app/settings/providers"
	setstorage "plume/internal/app/settings/storage"
	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

var (
	errWebServiceClosed            = errors.New("web: service closed")
	errClipboardImageWriterMissing = errors.New("web: clipboard image writer unavailable")
	errClipboardImageEmpty         = errors.New("web: empty clipboard image")
)

func (a *app) wireSettingsHosts() {
	s := &a.App
	a.settings.providers = setproviders.Host{
		EffectiveProjectImageModel: func(cwd string) string { return sidebarproj.EffectiveProjectConfigFor(s, cwd).Effective.ImageModel },
		NotifyPopoutWindows:        a.notifyPopoutWindows,
		ExternalEngines: &setproviders.ExternalEngineSource{
			CatalogVersion: func() uint64 { return 0 },
			RegistryGen:    func() uint64 { return 0 },
			Snapshot:       func() ([]setproviders.ExternalEngineModel, bool) { return nil, false },
			WarmupAll:      func() {},
		},
	}
	a.settings.models = setmodels.Host{
		ToggleModelStar: bind1(s, chatmodelmenu.ToggleModelStar),
		Providers:       &a.settings.providers,
	}
	a.appearanceHost = appearancehost.Host{
		NotifyPopoutWindows: a.notifyPopoutWindows,
		ResolvedDarkTarget:  bind0R(s, appearancehost.ResolvedDarkTarget),
		SetThemeSource:      bind1H(s, &a.appearanceHost, appearancehost.SetThemeSource),
	}
	a.settings.appearance = setappearance.Host{
		ActiveSkinOverride:   bind0R(s, appearancehost.ActiveSkinOverride),
		ActiveStudioSkinInfo: func() (string, string, bool) { return appearancehost.ActiveSkinDisplayInfo(s) },
		ApplySkinStudioID: func(id *string) bool {
			return appearancehost.ApplyOrClearSkinID(s, &a.appearanceHost, id)
		},
		NotifyPopoutWindows:        a.notifyPopoutWindows,
		ResolvedDarkTarget:         bind0R(s, appearancehost.ResolvedDarkTarget),
		SetFontSmoothingPreference: bind2(s, appearancehost.SetFontSmoothingPreference),
		SetThemeSource:             bind1H(s, &a.appearanceHost, appearancehost.SetThemeSource),
		SetWindowVibrancy:          bind1(s, appearancehost.SetWindowVibrancy),
	}
	a.settings.storage = setstorage.Host{
		AppVersionString:          bind0R(s, deskupdater.AppVersionString),
		CancelPendingUpdate:       bind0(s, deskupdater.CancelPendingUpdate),
		CheckForUpdates:           bind1(s, deskupdater.CheckForUpdates),
		CleanupDeletedSessions:    func(ids []string) { a.sessions.CleanupDeletedSessions(ids, nil) },
		ExportAllSQLite:           a.sessions.ExportAllSQLite,
		ForgetSessionScratchAsync: bindVar1(s, sessionops.ForgetSessionScratchAsync),
		GarbageCollectMediaAsync:  bind0(s, deskmedia.GarbageCollectMediaAsync),
		InstallPendingUpdate:      bind0(s, deskupdater.InstallPendingUpdate),
		LocalizedUpdateNotes:      deskupdater.SelectLocalizedNotes,
		OpenURL:                   a.actions.OpenURL,
		PausePendingUpdate:        bind0(s, deskupdater.PausePendingUpdate),
		RelaunchForUpdate:         bind0(s, deskupdater.RelaunchForUpdate),
		ReloadSessions:            a.sessions.ReloadSessions,
		ResumePendingUpdate:       bind0(s, deskupdater.ResumePendingUpdate),
		SetUpdateChannel:          bind1(s, deskupdater.SetUpdateChannel),
		UpdateProgressRatio:       bind0R(s, deskupdater.UpdateProgressRatio),
	}
	a.settings.dialog = setdialog.Host{
		Appearance:      &a.settings.appearance,
		Models:          &a.settings.models,
		Providers:       &a.settings.providers,
		Storage:         &a.settings.storage,
		Plugins:         a.settingsDialogPluginSlots(),
		Worktree:        a.worktreeCoord,
		BrowserSettings: a.buildBrowserSettingsHost(),
		SessionsSettings: sessionsset.Host{
			Stats: a.collab.PeerStats,
		},
		SpawnSettings: spawnset.Host{
			OffersEnabled: a.Prefs.SpawnOffersEnabled,
			SetOffersEnabled: func(on bool) {
				a.collabSpawn.SetOffersEnabled(on)
				a.PluginsSignals().BumpLightSlots()
			},
			Stats: a.collabSpawn.Stats,
			ClearDismissed: func() bool {
				ok := a.collabSpawn.ClearDismissed()
				if ok {
					a.PluginsSignals().BumpLightSlots()
				}
				return ok
			},
			WatchRev: func() uint64 { return a.PluginsSignals().WatchLightSlots() },
		},
		SubagentsSettings:            a.buildSubagentSettingsHost(),
		ActiveWorktreeSessionIDs:     a.sessions.ActiveWorktreeSessionIDs,
		ChangeLocale:                 bind1(s, deskbridge.ChangeLocale),
		CurrentChosenLocale:          bind0R(s, deskbridge.CurrentChosenLocale),
		HasBlockingNavModal:          bind2HR(s, &a.desktop.bridge, deskbridge.HasBlockingNavModal),
		HasPluginModalOpen:           a.hasPluginOrCollabModalOpen,
		InvalidateAutocompleteCaches: bind0(s, chatcomposer.InvalidateAutocompleteCaches),
		IsOpenAtLogin:                bind0R(s, deskupdater.IsOpenAtLogin),
		IsWorktreeSessionRunning:     a.sessions.IsWorktreeSessionRunning,
		MemorySummarizeDisabledReason: func() string {
			turnhost.ResolveMemorySummarizeCapability(s, &a.turnHost, "")
			return s.AgentRuntime.MemoryPreview.SummarizeDisabledReason()
		},
		NotifyPopoutWindows:      a.notifyPopoutWindows,
		OnWorktreeMutated:        a.sessions.OnWorktreeMutated,
		OpenOnboarding:           a.replayFoxIntro,
		OpenSession:              a.sessions.OpenSession,
		OpenSessionDeleteConfirm: func(sum session.Summary) { sidebarsess.OpenSessionDeleteConfirm(s, &a.sidebar.sessions, sum) },
		RevealWorktreeRoot:       func(sid string) error { return a.sessions.RevealWorktreePath(sid, true) },
		SetDefaultPermission:     a.setDefaultPermission,
		SetSessionArchived:       func(id string, archived bool) { sidebarsess.SetSessionArchived(s, &a.sidebar.sessions, id, archived) },
		SetSplitViewEnabled: func(on bool) {
			if a.stage != nil {
				a.stage.SetEnabled(on)
			}
		},
		ToggleCmdK:        bind0(s, deskoverlays.ToggleCmdK),
		ToggleOpenAtLogin: bind1(s, deskupdater.ToggleOpenAtLogin),
	}
}

func (a *app) buildBrowserSettingsSnapshot(svc *deskweb.Service, includeProfiles bool) browserset.Snapshot {
	if svc == nil {
		return browserset.Snapshot{Settings: browserdata.DefaultBrowserSettings()}
	}
	st := svc.ChromeSyncer().Status()
	var lastSyncUnix int64
	if !st.LastSyncAt.IsZero() {
		lastSyncUnix = st.LastSyncAt.Unix()
	}
	syncView := &browserset.ChromeSyncStatus{
		Supported:      st.Supported,
		Enabled:        st.Enabled,
		NeedsFDA:       st.NeedsFDA,
		Paused:         st.Paused,
		SyncedCount:    st.SyncedCount,
		LastSyncAtUnix: lastSyncUnix,
		ActiveProfile:  st.ActiveProfile,
		LastErrMessage: st.LastErrMessage,
	}
	var profiles []browserset.ChromeProfile
	if includeProfiles {
		if list, err := chromesync.ListChromeProfiles(); err == nil {
			profiles = make([]browserset.ChromeProfile, 0, len(list))
			for _, p := range list {
				profiles = append(profiles, browserset.ChromeProfile{
					Dir:         p.Dir,
					DisplayName: p.DisplayName,
					Active:      p.Active,
					HasCookies:  strings.TrimSpace(p.CookiesPath) != "",
				})
			}
		}
	}
	return browserset.Snapshot{
		Settings:       svc.BrowserSettings().Get().Normalize(),
		ChromeProfiles: profiles,
		ChromeSync:     syncView,
	}
}

func (a *app) buildBrowserSettingsHost() browserset.Host {
	return browserset.Host{
		WatchSettingsRev: a.watchWebSettingsRev,
		LoadSnapshot: func(_ context.Context) (browserset.Snapshot, error) {
			return a.buildBrowserSettingsSnapshot(a.ensureWebService(), true), nil
		},
		SaveSettings: func(_ context.Context, next browserdata.BrowserSettings) (browserset.Snapshot, error) {
			svc := a.ensureWebService()
			if svc == nil {
				return browserset.Snapshot{}, errWebServiceClosed
			}
			norm := next.Normalize()
			updated, err := svc.BrowserSettings().Update(func(cur *deskweb.BrowserSettings) {
				*cur = norm
			})
			if err != nil {
				return browserset.Snapshot{}, err
			}
			if !updated.ChromeCookieSync || updated.ChromeSyncConfirmed {
				apply := svc.ChromeSyncer().RequestConfiguration(updated.ChromeCookieSync, updated.ChromeProfile)
				if a.RT != nil {
					a.RT.Spawn(func() { _ = apply(a.lifecycleCtx()) })
				}
			}
			a.syncBrowserSearchRunner()
			return a.buildBrowserSettingsSnapshot(svc, false), nil
		},
		ListProfiles: func(_ context.Context) (browserset.Snapshot, error) {
			return a.buildBrowserSettingsSnapshot(a.ensureWebService(), true), nil
		},
		SyncChromeNow: func(ctx context.Context) (browserset.Snapshot, error) {
			svc := a.ensureWebService()
			if svc == nil {
				return browserset.Snapshot{}, errWebServiceClosed
			}
			cur := svc.BrowserSettings().Get()
			if err := svc.ChromeSyncer().RetryOrSync(ctx, svc.LifeCtx(), cur.ChromeCookieSync, cur.ChromeProfile); err != nil {
				return browserset.Snapshot{}, err
			}
			return a.buildBrowserSettingsSnapshot(svc, false), nil
		},
		ClearSiteData: func(_ context.Context) (browserset.Snapshot, error) {
			svc := a.ensureWebService()
			if svc == nil {
				return browserset.Snapshot{}, errWebServiceClosed
			}
			if err := svc.ChromeSyncer().ClearSynced(); err != nil {
				return browserset.Snapshot{}, err
			}
			if drv, ok := svc.PageDriver().(interface{ ClearSiteData() error }); ok {
				if err := drv.ClearSiteData(); err != nil {
					return browserset.Snapshot{}, err
				}
			}
			return a.buildBrowserSettingsSnapshot(svc, false), nil
		},
		OpenURL: func(rawURL string) error {
			return a.actions.DefaultOpenExternalURL(rawURL, "", true)
		},
		OnMutated: func() {
			if a.webPanelCtrl != nil {
				a.webPanelCtrl.NotifyLocal()
			}
			a.bumpWebSettingsRev()
		},
	}
}

func (a *app) browserStartPageStore() *deskweb.BrowserSettingsStore {
	if svc := a.ensureWebService(); svc != nil {
		return svc.BrowserSettings()
	}
	return nil
}

func (a *app) buildBrowserStartPageHost() *panelbrowser.StartPageHost {
	h := &panelbrowser.StartPageHost{
		Settings: func() browserdata.BrowserSettings {
			if st := a.browserStartPageStore(); st != nil {
				return st.Get().Normalize()
			}
			return browserdata.DefaultBrowserSettings()
		},
		WatchSettings: func(c *ui.Context, fn func()) func() {
			if a.webPanelCtrl == nil {
				return nil
			}
			return a.webPanelCtrl.WatchLocal(c, fn)
		},
		UpdateBackground:    a.updateBrowserStartPageBackground,
		ResetBackground:     a.resetBrowserStartPageBackground,
		PickAndSaveImage:    a.pickAndSaveBrowserStartPageImage,
		FetchFavicon:        a.fetchBrowserStartPageFavicon,
		ResolveBgBitmap:     a.resolveBrowserStartPageBgBitmap,
		PresetPreviewBitmap: a.presetBrowserStartPageBitmap,
		LoadIconBitmap:      a.loadBrowserStartPageIconBitmap,
		NotifyToast: func(text string, isErr bool) {
			kind := "info"
			if isErr {
				kind = "error"
			}
			a.PushToast(ui.Toast{Title: text, Type: kind})
		},
		OnEngineChanged: a.syncBrowserSearchRunner,
	}
	a.wireBrowserStartPageCRUD(h)
	return h
}

func (a *app) wireBrowserStartPageCRUD(h *panelbrowser.StartPageHost) {
	h.SaveApp = func(item browserdata.StartPageApp) error {
		st := a.browserStartPageStore()
		if st == nil {
			return errWebServiceClosed
		}
		_, _, err := st.SaveStartPageApp(item)
		return err
	}
	h.DeleteApp = func(id string) error {
		st := a.browserStartPageStore()
		if st == nil {
			return errWebServiceClosed
		}
		_, err := st.DeleteStartPageApp(id)
		return err
	}
	h.ReorderApps = func(fromID, toID string) error {
		st := a.browserStartPageStore()
		if st == nil {
			return errWebServiceClosed
		}
		_, err := st.ReorderStartPageApps(fromID, toID)
		return err
	}
	h.ToggleFavorite = func(title, rawURL string) (bool, error) {
		st := a.browserStartPageStore()
		if st == nil {
			return false, errWebServiceClosed
		}
		added, _, _, err := st.ToggleBookmark(title, rawURL)
		return added, err
	}
	h.SetSearchEngine = func(id string) error {
		st := a.browserStartPageStore()
		if st == nil {
			return errWebServiceClosed
		}
		_, err := st.SetSearchEngine(id)
		a.syncBrowserSearchRunner()
		return err
	}
	h.AddSearchEngine = func(name, tmpl string) error {
		st := a.browserStartPageStore()
		if st == nil {
			return errWebServiceClosed
		}
		_, _, err := st.AddCustomSearchEngine(name, tmpl, true)
		a.syncBrowserSearchRunner()
		return err
	}
	h.RemoveSearchEngine = func(id string) error {
		st := a.browserStartPageStore()
		if st == nil {
			return errWebServiceClosed
		}
		_, err := st.RemoveCustomSearchEngine(id)
		a.syncBrowserSearchRunner()
		return err
	}
}

func (a *app) updateBrowserStartPageBackground(mode, preset, customFile string, blur *bool, blurLevel int) error {
	st := a.browserStartPageStore()
	if st == nil {
		return errWebServiceClosed
	}
	_, err := st.UpdateStartPageBackground(func(b *browserdata.StartPageBackground) {
		if mode != "" {
			b.Mode = mode
		}
		if preset != "" {
			b.Preset = preset
		}
		if customFile != "" {
			b.CustomFile = customFile
		}
		if blur != nil {
			v := *blur
			b.Blur = &v
		}
		if blurLevel > 0 {
			b.BlurLevel = blurLevel
		}
	})
	return err
}

func (a *app) resetBrowserStartPageBackground() error {
	st := a.browserStartPageStore()
	if st == nil {
		return errWebServiceClosed
	}
	_, err := st.UpdateStartPageBackground(func(b *browserdata.StartPageBackground) {
		*b = browserdata.DefaultStartPageBackground()
	})
	return err
}

func (a *app) pickAndSaveBrowserStartPageImage(kind, title string, onSaved func(string), onErr func(string)) {
	st := a.browserStartPageStore()
	if st == nil {
		return
	}
	a.RT.Spawn(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:   title,
			Filters: []mygo.FileFilter{{Name: "Images", Extensions: []string{"png", "jpg", "jpeg", "webp", "gif"}}},
		})
		if err != nil || len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			return
		}
		saved, saveErr := savePickedStartPageImage(st, kind, paths[0])
		if saveErr != nil {
			reportStartPageImageErr(onErr, saveErr)
			return
		}
		if onSaved != nil {
			onSaved(saved)
		}
	})
}

func savePickedStartPageImage(st *deskweb.BrowserSettingsStore, kind, path string) (string, error) {
	raw, err := browserdata.ReadStartPageUploadFile(path)
	if err != nil {
		return "", err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > browserdata.MaxStartPagePixels {
		return "", cmp.Or(err, browserdata.ErrStartPageAssetTooLarge)
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	outExt, outBytes, err := browserdata.PrepareStartPageAssetForSave(kind, filepath.Ext(path), raw, decoded)
	if err != nil {
		return "", err
	}
	return st.SaveStartPageAsset(kind, outExt, outBytes)
}

func reportStartPageImageErr(onErr func(string), err error) {
	if onErr == nil || err == nil {
		return
	}
	if errors.Is(err, browserdata.ErrStartPageAssetTooLarge) {
		onErr(locales.BrowserStartImageTooLarge(browserdata.MaxStartPageUploadBytes >> 20))
		return
	}
	onErr(locales.BrowserStartImagePickFailed(err.Error()))
}

func (a *app) fetchBrowserStartPageFavicon(rawURL string, onDone func(string), onErr func(string)) {
	st := a.browserStartPageStore()
	if st == nil {
		return
	}
	a.RT.Spawn(func() {
		pngBytes, err := browserdata.FetchSiteFaviconPNG(a.lifecycleCtx(), rawURL)
		if err != nil || len(pngBytes) == 0 {
			if onErr != nil {
				onErr("fetch failed")
			}
			return
		}
		saved, sErr := st.SaveStartPageAsset("icons", "png", pngBytes)
		if sErr != nil || saved == "" {
			if onErr != nil {
				onErr("save failed")
			}
			return
		}
		if onDone != nil {
			onDone(saved)
		}
	})
}

func (a *app) resolveBrowserStartPageBgBitmap(mode, preset, file string, blur bool, blurLevel int, dark bool) *ui.Bitmap {
	if mode == browserdata.StartPageBgModeNone {
		return nil
	}
	var img image.Image
	if mode == browserdata.StartPageBgModeCustom && file != "" {
		if st := a.browserStartPageStore(); st != nil {
			if raw, err := st.ReadStartPageAsset("bg", file); err == nil && len(raw) > 0 {
				if decoded, _, dErr := image.Decode(bytes.NewReader(raw)); dErr == nil && decoded != nil {
					img = browserdata.BakeStartPageCustomBackground(decoded, blur, blurLevel)
				}
			}
		}
	}
	if img == nil {
		img = browserdata.BakeStartPageSilkWallpaper(preset, dark, blur, blurLevel, 760, 480)
	}
	return ui.NewBitmap(img)
}

func (a *app) presetBrowserStartPageBitmap(preset string, dark bool) *ui.Bitmap {
	return ui.NewBitmap(browserdata.BakeStartPageSilkWallpaper(preset, dark, false, browserdata.StartPageBlurLevelMedium, 180, 112))
}

func (a *app) loadBrowserStartPageIconBitmap(fileName string) *ui.Bitmap {
	st := a.browserStartPageStore()
	if st == nil {
		return nil
	}
	raw, err := st.ReadStartPageAsset("icons", fileName)
	if err != nil || len(raw) == 0 {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil || img == nil {
		return nil
	}
	return ui.NewBitmap(img)
}

func (a *app) buildSubagentSettingsHost() subagentset.Host {
	return subagentset.Host{
		BaseCtx: a.lifecycleCtx,
		RunAsync: func(work func() error, onDone func(error)) {
			a.RT.Spawn(func() {
				err := work()
				if onDone != nil {
					a.RT.PostUI(func() { onDone(err) })
				}
			})
		},
		ReadCatalog: a.readSubagentSettingsCatalog,
		LoadRoles: func(_ context.Context, cwd string) (subagentset.RolesSnapshot, error) {
			return a.subagentRolesSnapshot(cwd), nil
		},
		SaveRole:    a.saveSubagentSettingsRole,
		DeleteRole:  a.deleteSubagentSettingsRole,
		SetChoice:   a.setSubagentSettingsChoice,
		SetDisabled: a.setSubagentSettingsDisabled,
		EngineMeta:  a.collab.EngineMeta,
		OnMutated: func() {
			if a.mentionAgg != nil {
				a.mentionAgg.Invalidate()
			}
			a.PluginsSignals().BumpCatalog()
		},
	}
}
