// native_deps.go 提供内置浏览器与交互网页预览原生视图（V21–V24）及起始页的受控依赖工厂，
// 供主壳 wire_builtin_views.go 静态声明薄绑定，保证视图层零 IO、零全局域广播与零跨业务域导入。
package web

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
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	_ "golang.org/x/image/webp"

	deskweb "plume/internal/app/desktop/bridge/web"
	viewsbrowser "plume/internal/app/pluginviews/web/browser"
	viewspreview "plume/internal/app/pluginviews/web/preview"
	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/locales"
	webbrowser "plume/internal/plugin/builtin/web/browser"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// BuildPreviewCard 同步对话流预览卡片挂载状态并渲染 V21 交互预览卡片（须在 UI 主线程调用）。
func (h *Host) BuildPreviewCard(v pluginsurface.View) {
	if h == nil {
		return
	}
	h.SyncSurfaceMount(v, false)
	h.watchPreviewTheme()
	viewspreview.BuildCard(h.WrapWebSurfaceView(v, "preview"), h.previewViewDeps(v))
}

// BuildPreviewPanel 同步右侧面板预览挂载状态并渲染 V22 交互预览面板（须在 UI 主线程调用）。
func (h *Host) BuildPreviewPanel(v pluginsurface.View) {
	if h == nil {
		return
	}
	h.SyncSurfaceMount(v, true)
	h.watchPreviewTheme()
	viewspreview.BuildPanel(h.WrapWebSurfaceView(v, "preview"), h.previewViewDeps(v))
}

// BuildBrowserPanel 同步浏览器面板挂载状态并渲染 V23 内置浏览器面板（须在 UI 主线程调用）。
func (h *Host) BuildBrowserPanel(v pluginsurface.View) {
	if h == nil {
		return
	}
	h.SyncSurfaceMount(v, true)
	viewsbrowser.BuildPanel(h.WrapWebSurfaceView(v, "browser"), h.browserPanelDeps(v))
}

func (h *Host) previewViewDeps(v pluginsurface.View) viewspreview.Deps {
	return viewspreview.Deps{
		BuildViewport:    func(resID string) { h.BuildWebViewport("preview", v, resID) },
		WebViewAvailable: mygo.WebViewAvailable,
		HasLiveHandle: func(snapID string) bool {
			svc := h.Service()
			if svc == nil {
				return false
			}
			live := svc.PreviewHost().LiveHandle(snapID)
			return live != nil && !live.IsDestroyed()
		},
		Focused: h.hasAnyWindowFocused,
		Poster:  h.WebPreviewPosterBitmap,
		MarkGesture: func(snapID string) {
			if svc := h.Service(); svc != nil {
				svc.PreviewHost().MarkUserGesture(snapID)
			}
		},
	}
}

// previewThemeStep 是换肤过渡期间两次改写网页配色的间隔；网页底色是实色，等过渡结束再换会先露出一块旧底色。
const previewThemeStep = 32 * time.Millisecond

func previewThemeOf(cur theme.Palette) deskweb.PageTheme {
	page := overlay.InlinePageColor(cur)
	solid := func(c s.Color) string { return theme.ColorToHex(c.Over(page)) }
	white, chart := s.RGB(255, 255, 255), theme.ChartColors(cur)
	// 对象色块上常写白字，颜色要深到读得清；四个对象依次为蓝、橙、绿、紫，与原生图形的叫法一致。
	object := func(i int) string { return theme.ColorToHex(theme.EnsureContrast(chart[i], white, 3)) }
	return deskweb.PageTheme{
		Dark: cur.DarkMix > 0.5, Page: theme.ColorToHex(page), Text: solid(cur.Ink), Muted: solid(cur.InkMuted), Line: solid(cur.Line),
		Surface: solid(cur.Sidebar), Accent: solid(cur.Accent), OnFill: theme.ColorToHex(white), Good: solid(cur.Ok), Bad: solid(cur.Danger),
		Series: [4]string{object(0), object(3), object(1), object(2)},
	}
}

func (h *Host) currentPreviewTheme() deskweb.PageTheme {
	if t := h.previewTheme.Load(); t != nil {
		return *t
	}
	return deskweb.DefaultPageTheme()
}

// watchPreviewTheme 记下当前主题供网页使用；主题变化时让已打开的网页跟着换（须在 UI 主线程的构建期调用）。
func (h *Host) watchPreviewTheme() {
	c, pal := ui.Current(), theme.Reader()
	var busy, stale bool
	var push func()
	push = func() {
		busy, stale = true, false
		c.After(previewThemeStep, func() {
			svc := h.Service()
			if svc == nil {
				busy = false
				return
			}
			go func() {
				svc.PreviewHost().ApplyTheme()
				c.Post(func() {
					busy = false
					if stale {
						push()
					}
				})
			}()
		})
	}
	ui.Watch(func() deskweb.PageTheme { return previewThemeOf(pal.Get()) }, func(cur, _ deskweb.PageTheme) {
		prev := h.previewTheme.Swap(&cur)
		if prev == nil || *prev == cur {
			return
		}
		if busy {
			stale = true
			return
		}
		push()
	})
}

func (h *Host) notifyPreviewPage(sessionID, snapshotID string, ev deskweb.PreviewPageEvent) {
	payload := map[string]any{"sessionId": sessionID, "snapshotId": snapshotID}
	if ev.Height > 0 {
		payload["height"] = ev.Height
	}
	if ev.HasHover {
		payload["hovered"] = ev.Inside
	}
	h.DispatchWebHostNativeEvent(deskweb.PreviewPluginID, sessionID, "", "web_surface.updated", payload)
}

// newCheckWebView 在始终不显示的窗口里创建网页：有真实宽高才量得准、截得到图，又不会打扰用户。
func (h *Host) newCheckWebView(opts mygo.WebViewOptions, width, height int) (check deskweb.CheckWindow, err error) {
	if h.mainWindow() == nil || h.deps.RT == nil {
		return check, deskweb.ErrDriverUnavailable
	}
	ran := h.deps.RT.CallUI(context.Background(), func() {
		page := ui.NewSignal[*mygo.WebView](nil)
		win := mygo.NewWindow(mygo.WindowOptions{
			Title: "Plume", Width: width, Height: height, UseContentSize: true, Hidden: true, Frameless: true, SkipTaskbar: true,
			Content: ui.View(func() {
				ui.DynamicOn(page.Get, func(cur *mygo.WebView) {
					if cur != nil {
						ui.WebView(cur).Style(s.Width(s.Fill), s.Height(s.Fill))
					}
				})
			}),
		})
		if win == nil {
			err = deskweb.ErrDriverUnavailable
			return
		}
		wv, wErr := win.NewWebView(opts)
		if wErr != nil {
			err = wErr
			win.Close()
			return
		}
		check = deskweb.CheckWindow{
			WebView: wv, Close: win.Close,
			// 系统不给隐藏的窗口出新画面，改完尺寸要主动画一帧，里面的网页才会按新宽度排版。
			Resize: func(next int) {
				win.SetContentSize(next, height)
				_, _ = win.CapturePage()
			},
		}
		page.Set(wv)
	})
	if !ran && err == nil {
		err = deskweb.ErrDriverUnavailable
	}
	return check, err
}

func (h *Host) browserPanelDeps(v pluginsurface.View) viewsbrowser.Deps {
	if h == nil {
		return viewsbrowser.Deps{}
	}
	svc := h.Service()
	bctrl := h.browserCtrl
	panelCtrl := h.deps.PanelCtrl
	app := h.deps.App
	panelKind := h.PanelSurfaceID(webbrowser.PluginID, webbrowser.PanelSlotID)
	surfID := strings.TrimSpace(v.SurfaceID)
	resolvePoolSID := func() string {
		sid := ""
		if panelCtrl != nil && v.TabID > 0 {
			if ref, ok := panelCtrl.TabByID(v.TabID); ok {
				sid = strings.TrimSpace(ref.Owner.SessionID)
			}
		}
		if sid == "" {
			sid = cmp.Or(strings.TrimSpace(v.SessionID), strings.TrimSpace(v.OwnerSessionID))
		}
		if sid == "" && app != nil {
			sid = strings.TrimSpace(app.ActiveSessionID())
		}
		if svc != nil && svc.BrowserManager() != nil && sid != "" {
			poolSID, _ := svc.BrowserManager().ResolveActor(sid, "", "")
			return poolSID
		}
		return sid
	}
	initPoolSID := resolvePoolSID()
	if bctrl != nil && v.TabID > 0 {
		bctrl.BindPanelTabSession(v.TabID, initPoolSID)
	}
	h.bindPanelSurfaceWindowKey(initPoolSID, surfID, v.TabID, v.Popout)
	pinKey := func() string { return cmp.Or(surfID, resolvePoolSID()) }
	notify := func(text string, isErr bool) {
		tp := ""
		if isErr {
			tp = "error"
		}
		h.pushToast(ui.Toast{Title: text, Type: tp})
	}
	var onNewTab func() bool
	if !v.Popout {
		onNewTab = func() bool {
			_, ok := h.OpenNewBrowserPanel(resolvePoolSID())
			return ok
		}
	}
	var onNewWindow func()
	if h.deps.OpenBrowserTab != nil && h.deps.PopoutPanelTab != nil {
		onNewWindow = func() { h.OpenNewBrowserPopoutWindow(resolvePoolSID()) }
	}

	return viewsbrowser.Deps{
		InlineHeaderTabs: true,
		WebViewAvailable: mygo.WebViewAvailable,
		Focused:          h.hasAnyWindowFocused,
		BuildViewportStack: func(stageSize ui.Reader[ui.Size], activeTabID ui.Reader[string], suppressed ui.Reader[bool]) {
			modalOccluded := h.watchMainModalBackdrop(v.Popout)
			effSuppressed := suppressed
			if modalOccluded != nil {
				effSuppressed = ui.NewMemo(func() bool {
					return (suppressed != nil && suppressed.Get()) || modalOccluded.Get()
				})
			}
			BuildBrowserPersistentWebViewStack(theme.Reader(), svc, panelCtrl, bctrl, resolvePoolSID, surfID, v.Popout, stageSize, activeTabID, effSuppressed)
		},
		Favicon: func(tabID string) *ui.Bitmap {
			if svc == nil {
				return nil
			}
			return browserTabFavicon(svc.BrowserManager(), resolvePoolSID(), tabID)
		},
		TabLockState: func(tabID string) pluginapi.BrowserAgentLockView {
			if svc == nil || svc.BrowserManager() == nil {
				return pluginapi.BrowserAgentLockView{}
			}
			if lock := ToAPIAgentLock(svc.BrowserManager().TabLockState(resolvePoolSID(), tabID)); lock != nil {
				return *lock
			}
			return pluginapi.BrowserAgentLockView{}
		},
		TabErrorState: func(tabID string) (string, string, bool) {
			if svc == nil || svc.BrowserManager() == nil {
				return "", "", false
			}
			return browserTabErrorState(svc.BrowserManager(), resolvePoolSID(), tabID)
		},
		OnVisibilityChange: func(shown bool) {
			if svc == nil || svc.BrowserManager() == nil {
				return
			}
			poolSID := resolvePoolSID()
			mgr := svc.BrowserManager()
			if v.Popout && surfID != "" {
				mgr.SetSurfaceVisible(poolSID, surfID, shown)
			}
			if shown {
				if surfID != "" {
					h.rememberPrimarySurface(poolSID, surfID)
					mgr.RestoreSurfaceMediaMute(poolSID, surfID)
				} else {
					mgr.RestoreSessionMediaMute(poolSID)
				}
				return
			}
			if bctrl != nil && panelCtrl != nil && !panelCtrl.IsPanelOpen() && len(mgr.ActiveAgentSessions(poolSID)) > 0 {
				bctrl.MarkUserDismissed(poolSID)
			}
			if surfID != "" {
				mgr.SilenceSurfaceMedia(poolSID, surfID)
			}
			activeSID := ""
			if app != nil {
				activeSID = app.ActiveSessionID()
			}
			if !HasOtherVisibleBrowserSurface(activeSID, panelCtrl, bctrl, panelKind, poolSID, v.TabID) {
				mgr.SilenceSessionMedia(poolSID)
			}
		},
		WatchLocal: func(c *ui.Context, fn func()) func() {
			if bctrl == nil {
				return func() {}
			}
			return bctrl.notifier.Watch(c, fn)
		},
		LocalSnapshot: func() *viewsbrowser.PanelLocalSnapshot {
			if svc == nil || svc.BrowserManager() == nil {
				return nil
			}
			return sampleBrowserLocalSnapshot(svc.BrowserManager(), bctrl, resolvePoolSID(), panelKind, surfID)
		},
		UserPinnedTab: func() bool {
			return bctrl != nil && bctrl.IsUserPinnedTab(pinKey())
		},
		SetUserPinnedTab: func(pinned bool) {
			if bctrl != nil {
				bctrl.SetUserPinnedTab(pinKey(), pinned)
			}
		},
		TrustCert: func(tabID string) {
			if svc == nil {
				return
			}
			if sp := resolveSecurityPromptPage(svc.BrowserManager(), resolvePoolSID(), tabID); sp != nil {
				sp.TrustPendingCertAndReload()
			}
		},
		DismissCertErr: func(tabID string) {
			if svc == nil {
				return
			}
			if sp := resolveSecurityPromptPage(svc.BrowserManager(), resolvePoolSID(), tabID); sp != nil {
				sp.DismissPendingCertError()
			}
		},
		SubmitAuth: func(tabID, username, password string) {
			if svc == nil {
				return
			}
			if sp := resolveSecurityPromptPage(svc.BrowserManager(), resolvePoolSID(), tabID); sp != nil {
				sp.SubmitAuthAndReload(username, password)
			}
		},
		DismissAuth: func(tabID string) {
			if svc == nil {
				return
			}
			if sp := resolveSecurityPromptPage(svc.BrowserManager(), resolvePoolSID(), tabID); sp != nil {
				sp.DismissAuthPrompt()
			}
		},
		GrantPermission: func(tabID string, reload bool) {
			if svc == nil {
				return
			}
			if sp := resolveSecurityPromptPage(svc.BrowserManager(), resolvePoolSID(), tabID); sp != nil {
				sp.GrantPendingPermission(reload)
			}
		},
		DenyPermission: func(tabID string) {
			if svc == nil {
				return
			}
			if sp := resolveSecurityPromptPage(svc.BrowserManager(), resolvePoolSID(), tabID); sp != nil {
				sp.DenyPendingPermission()
			}
		},
		OnNewTab:    onNewTab,
		OnNewWindow: onNewWindow,
		StartPage:   NewBrowserStartPageDeps(svc, h.lifeCtx, notify, nil),
	}
}

// NewBrowserStartPageDeps 将宿主持久化存储、壁纸烘焙、Favicon 抓取与文件选择器适配为起始页视图回调。
func NewBrowserStartPageDeps(
	svc *deskweb.Service,
	lifeCtx func() context.Context,
	notify func(text string, isErr bool),
	onEngineChanged func(),
) *viewsbrowser.StartPageDeps {
	if svc == nil || svc.BrowserSettings() == nil {
		return nil
	}
	store := svc.BrowserSettings()
	return &viewsbrowser.StartPageDeps{
		Snapshot: func() viewsbrowser.StartPageSnapshot {
			cur := store.Get()
			bg := cur.StartPage.Background.Normalize()
			engines := make([]viewsbrowser.StartPageEngineItem, 0, len(cur.CustomSearchEngines))
			for _, ce := range cur.CustomSearchEngines {
				engines = append(engines, viewsbrowser.StartPageEngineItem{ID: ce.ID, Name: ce.Name, Custom: true})
			}
			apps := make([]viewsbrowser.StartPageAppItem, 0, len(cur.StartPage.Apps))
			for _, a := range cur.StartPage.Apps {
				apps = append(apps, viewsbrowser.StartPageAppItem{
					ID:        a.ID,
					Name:      a.Name,
					URL:       a.URL,
					IconMode:  a.IconMode,
					IconText:  a.IconText,
					IconColor: a.IconColor,
					IconFile:  a.IconFile,
				})
			}
			return viewsbrowser.StartPageSnapshot{
				SearchEngine:        cur.SearchEngine,
				CustomSearchEngines: engines,
				Background: viewsbrowser.StartPageBgSpec{
					Mode:       bg.Mode,
					Preset:     bg.Preset,
					CustomFile: bg.CustomFile,
					Blur:       bg.BlurEnabled(),
					BlurLevel:  bg.EffectiveBlurLevel(),
				},
				Apps: apps,
			}
		},
		SaveApp: func(item viewsbrowser.StartPageAppItem) error {
			_, _, err := store.SaveStartPageApp(browserdata.StartPageApp{
				ID:        item.ID,
				Name:      item.Name,
				URL:       item.URL,
				IconMode:  item.IconMode,
				IconText:  item.IconText,
				IconColor: item.IconColor,
				IconFile:  item.IconFile,
			})
			return err
		},
		DeleteApp: func(id string) error {
			_, err := store.DeleteStartPageApp(id)
			return err
		},
		ReorderApps: func(fromID, toID string) error {
			_, err := store.ReorderStartPageApps(fromID, toID)
			return err
		},
		UpdateBackground: func(mode, preset, customFile string, blur *bool, blurLevel int) error {
			_, err := store.UpdateStartPageBackground(func(b *browserdata.StartPageBackground) {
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
		},
		ResetBackground: func() error {
			_, err := store.UpdateStartPageBackground(func(b *browserdata.StartPageBackground) {
				*b = browserdata.DefaultStartPageBackground()
			})
			return err
		},
		SetSearchEngine: func(id string) error {
			_, err := store.SetSearchEngine(id)
			return err
		},
		AddSearchEngine: func(name, tmpl string) error {
			_, _, err := store.AddCustomSearchEngine(name, tmpl, true)
			return err
		},
		RemoveSearchEngine: func(id string) error {
			_, err := store.RemoveCustomSearchEngine(id)
			return err
		},
		PickAndSaveImage: func(kind, title string, onSaved func(string), onErr func(string)) {
			reportErr := func(err error) {
				if onErr == nil || err == nil {
					return
				}
				if errors.Is(err, browserdata.ErrStartPageAssetTooLarge) {
					onErr(locales.BrowserStartImageTooLarge(browserdata.MaxStartPageUploadBytes >> 20))
					return
				}
				onErr(locales.BrowserStartImagePickFailed(err.Error()))
			}
			go func() {
				paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
					Title:   title,
					Filters: []mygo.FileFilter{{Name: "Images", Extensions: []string{"png", "jpg", "jpeg", "webp", "gif"}}},
				})
				if err != nil || len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
					return
				}
				chosen := paths[0]
				raw, rErr := browserdata.ReadStartPageUploadFile(chosen)
				if rErr != nil {
					reportErr(rErr)
					return
				}
				// 解码前先通过 DecodeConfig 校验总像素上限，防止小体积图片解压炸弹耗尽内存。
				cfg, _, cErr := image.DecodeConfig(bytes.NewReader(raw))
				if cErr != nil {
					reportErr(cErr)
					return
				}
				if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > browserdata.MaxStartPagePixels {
					reportErr(browserdata.ErrStartPageAssetTooLarge)
					return
				}
				decoded, _, dErr := image.Decode(bytes.NewReader(raw))
				if dErr != nil {
					reportErr(dErr)
					return
				}
				outExt, outBytes, pErr := browserdata.PrepareStartPageAssetForSave(kind, filepath.Ext(chosen), raw, decoded)
				if pErr != nil {
					reportErr(pErr)
					return
				}
				saved, sErr := store.SaveStartPageAsset(kind, outExt, outBytes)
				if sErr != nil {
					reportErr(sErr)
					return
				}
				if onSaved != nil {
					onSaved(saved)
				}
			}()
		},
		FetchFavicon: func(rawURL string, onDone func(string), onErr func(string)) {
			baseCtx := context.Background()
			if lifeCtx != nil {
				if lc := lifeCtx(); lc != nil {
					baseCtx = lc
				}
			}
			go func() {
				pngBytes, err := browserdata.FetchSiteFaviconPNG(baseCtx, rawURL)
				if err != nil || len(pngBytes) == 0 {
					if onErr != nil {
						onErr("fetch failed")
					}
					return
				}
				saved, sErr := store.SaveStartPageAsset("icons", "png", pngBytes)
				if sErr != nil || saved == "" {
					if onErr != nil {
						onErr("save failed")
					}
					return
				}
				if onDone != nil {
					onDone(saved)
				}
			}()
		},
		ResolveBgBitmap: func(mode, preset, file string, blur bool, blurLevel int, dark bool) *ui.Bitmap {
			if mode == browserdata.StartPageBgModeNone {
				return nil
			}
			var img image.Image
			if mode == browserdata.StartPageBgModeCustom && file != "" {
				if raw, err := store.ReadStartPageAsset("bg", file); err == nil && len(raw) > 0 {
					if decoded, _, dErr := image.Decode(bytes.NewReader(raw)); dErr == nil && decoded != nil {
						img = browserdata.BakeStartPageCustomBackground(decoded, blur, blurLevel)
					}
				}
			}
			if img == nil {
				img = browserdata.BakeStartPageSilkWallpaper(preset, dark, blur, blurLevel, 760, 480)
			}
			return ui.NewBitmap(img)
		},
		PresetPreviewBitmap: func(preset string, dark bool) *ui.Bitmap {
			img := browserdata.BakeStartPageSilkWallpaper(preset, dark, false, browserdata.StartPageBlurLevelMedium, 180, 112)
			return ui.NewBitmap(img)
		},
		LoadIconBitmap: func(fileName string) *ui.Bitmap {
			raw, err := store.ReadStartPageAsset("icons", fileName)
			if err != nil || len(raw) == 0 {
				return nil
			}
			img, _, err := image.Decode(bytes.NewReader(raw))
			if err != nil || img == nil {
				return nil
			}
			return ui.NewBitmap(img)
		},
		NormalizeURL:    browserdata.NormalizeStartPageURL,
		DeriveAppName:   browserdata.DeriveAppNameFromURL,
		DeriveIconText:  browserdata.DeriveIconText,
		NotifyToast:     notify,
		OnEngineChanged: onEngineChanged,
		IconColors:      browserdata.StartPageIconColors,
	}
}
