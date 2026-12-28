// plugin_tsx_media_wire.go 负责外部 TSX 视图的受控媒体缩略图解析、原地批注桥接（bindTSXMedia）与内嵌终端（bindTSXTerminal）装配，
// 统一执行 media.rw / screen.capture 插件能力门控与跨会话媒体授权核验，避免主壳跨层直引 tsxhost 子包。
package shell

import (
	"cmp"
	"errors"
	"log"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	deskannotate "plume/internal/app/desktop/annotate"
	deskmedia "plume/internal/app/desktop/media"
	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/infra/redact"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/tokens/theme"
)

type pendingTSXAnnotate struct {
	sess           *deskannotate.Session
	savedTriggered atomic.Bool
	deliverOnce    func(pluginui.TSXMediaAnnotateResult)
}

func (a *app) hasTSXMediaRefCapability(pluginID, mediaRef string) bool {
	if a == nil {
		return false
	}
	pluginRT := a.pluginRT.Load()
	if pluginRT == nil {
		return true
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return false
	}
	screencapPrefix := "media://" + sessionops.ScreenCaptureMediaSessionID + "/"
	isScreencap := strings.HasPrefix(strings.TrimSpace(mediaRef), screencapPrefix)
	for _, entry := range pluginRT.CatalogSnapshot() {
		if entry.ID != pid {
			continue
		}
		if entry.Status != "enabled" {
			return false
		}
		if pluginDeclaresCapability(entry.Capabilities, string(pluginapi.CapMediaRW)) {
			return true
		}
		if isScreencap && pluginDeclaresCapability(entry.Capabilities, string(pluginapi.CapScreenCapture)) {
			return true
		}
		return false
	}
	return false
}

func (a *app) bindTSXMedia(extUI *pluginui.ExternalUIAdapter, store *session.Store, addCleanup func(func())) pluginui.TSXMediaHooks {
	if a == nil || extUI == nil {
		return pluginui.TSXMediaHooks{}
	}
	dataDir := a.DataDir
	mediaStore := sessionops.PluginMediaStore{DataDir: dataDir, Store: store}

	// 预先惰性初始化 MediaBitmaps.Version，确保首次异步缩略图解码完成时 MediaBitmaps.Bump() 能直接递进版本号。
	_ = a.Composer.MediaBitmaps.EnsureVersion()

	var pendingAnnotate atomic.Pointer[pendingTSXAnnotate]
	var annotateWatchDisposed atomic.Bool
	firstAnnotateSess := true
	ui.Watch(func() *deskannotate.Session {
		if annotateWatchDisposed.Load() {
			return nil
		}
		return deskannotate.WatchActive(&a.desktop.annotate)
	}, func(active, _ *deskannotate.Session) {
		// 因为 ui.Watch 首次挂载会同步执行 apply，所以跳过首帧并在后续批注会话关闭或切换时回报 canceled。
		if annotateWatchDisposed.Load() || firstAnnotateSess {
			firstAnnotateSess = false
			return
		}
		cur := pendingAnnotate.Load()
		if cur == nil || active == cur.sess {
			return
		}
		if pendingAnnotate.CompareAndSwap(cur, nil) && !cur.savedTriggered.Load() {
			cur.deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "canceled"})
		}
	})

	hooks := pluginui.TSXMediaHooks{
		ResolveImageRef: func(pluginID, ref string, maxSide int) (*ui.Bitmap, bool) {
			trimmed := strings.TrimSpace(ref)
			if !strings.HasPrefix(trimmed, "media://") {
				return appearancehost.ResolvePluginImageRef(&a.App, &a.appearanceHost, trimmed)
			}
			// 访问受管 media:// 位图前必须校验调用插件已获授 media.rw（或 _screencap 下的 screen.capture）。
			if !a.hasTSXMediaRefCapability(pluginID, trimmed) {
				return nil, false
			}
			objectID := a.resolveAuthorizedTSXMediaObject(mediaStore, trimmed)
			if objectID == "" {
				return nil, false
			}
			var bmp *ui.Bitmap
			if maxSide > 0 {
				bmp, _ = deskmedia.MediaThumbBitmapState(&a.App, objectID, maxSide)
			} else {
				bmp, _ = deskmedia.MediaBitmapState(&a.App, objectID)
			}
			return bmp, bmp != nil
		},
		ImageReadyRev: func() uint64 {
			rev := a.appearanceHost.ThumbReadyRev()
			// 合并 MediaBitmaps 版本号信号，使 deskmedia 后台解码完成后无需轮询即可实时驱动 PlumeImageRef / PlumeImageFlight 重绘。
			rev += a.Composer.MediaBitmaps.EnsureVersion().Get()
			return rev
		},
		ImportImage: func(owner, generation, surfaceID string, droppedPaths []string, deliver func(status, imageRef, fileName, errMsg string)) {
			appearancehost.StartAsyncPluginImageImport(&a.App, owner, generation, surfaceID, droppedPaths, extUI.IsAnyPluginSurfaceAlive, deliver)
		},
		AnnotateMedia: func(owner, generation, surfaceID, sessionID, mediaRef string, deliver func(pluginui.TSXMediaAnnotateResult)) {
			a.startTSXAnnotateMedia(extUI, mediaStore, &pendingAnnotate, owner, generation, surfaceID, sessionID, mediaRef, deliver)
		},
	}
	extUI.BindTSXMedia(hooks)
	if addCleanup != nil {
		addCleanup(func() {
			annotateWatchDisposed.Store(true)
			if cur := pendingAnnotate.Swap(nil); cur != nil && !cur.savedTriggered.Load() {
				cur.deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "canceled"})
			}
			extUI.BindTSXMedia(pluginui.TSXMediaHooks{})
		})
	}
	return hooks
}

func (a *app) resolveAuthorizedTSXMediaObject(mediaStore sessionops.PluginMediaStore, mediaRef string) string {
	ctx := a.lifecycleCtx()
	activeSID := strings.TrimSpace(a.ActiveSessionID())
	if activeSID == "" && a.RT != nil {
		activeSID = strings.TrimSpace(a.RT.CurrentSessionID())
	}
	if objID, err := mediaStore.ResolveAuthorizedObject(ctx, activeSID, mediaRef); err == nil && objID != "" {
		return objID
	}
	for _, sid := range a.VisibleStageSessionIDs() {
		clean := strings.TrimSpace(sid)
		if clean == "" || clean == activeSID {
			continue
		}
		if objID, err := mediaStore.ResolveAuthorizedObject(ctx, clean, mediaRef); err == nil && objID != "" {
			return objID
		}
	}
	for _, sid := range a.Composer.Panes.VisibleSessionIDs() {
		clean := strings.TrimSpace(sid)
		if clean == "" || clean == activeSID {
			continue
		}
		if objID, err := mediaStore.ResolveAuthorizedObject(ctx, clean, mediaRef); err == nil && objID != "" {
			return objID
		}
	}
	return ""
}

func (a *app) startTSXAnnotateMedia(
	extUI *pluginui.ExternalUIAdapter,
	mediaStore sessionops.PluginMediaStore,
	pendingAnnotate *atomic.Pointer[pendingTSXAnnotate],
	owner, generation, surfaceID, sessionID, mediaRef string,
	deliver func(pluginui.TSXMediaAnnotateResult),
) {
	if deliver == nil {
		return
	}
	var once sync.Once
	deliverOnce := func(res pluginui.TSXMediaAnnotateResult) {
		once.Do(func() { deliver(res) })
	}
	cleanRef := strings.TrimSpace(mediaRef)
	if !pluginapi.IsSafeMediaRef(cleanRef) {
		deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "error", Error: "invalid mediaRef"})
		return
	}
	// 批注会读取受控媒体并向共享 _imagegen CAS 与 media_assets 写入派生资产，必须核验调用插件权限。
	if !a.hasTSXMediaRefCapability(owner, cleanRef) {
		deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "error", Error: "media.rw capability required"})
		return
	}
	workCtx := a.lifecycleCtx()
	explicitSID := strings.TrimSpace(sessionID)
	surfaceSID := ""
	if a.pluginUIMgr != nil && strings.TrimSpace(surfaceID) != "" {
		surfaceSID = strings.TrimSpace(a.pluginUIMgr.SurfaceSessionID(surfaceID))
	}
	authSID := cmp.Or(explicitSID, surfaceSID)
	absPath, err := mediaStore.ResolveAuthorizedDeviceMediaFile(workCtx, authSID, cleanRef)
	if err != nil && authSID == "" && a.RT != nil {
		if currentSID := strings.TrimSpace(a.RT.CurrentSessionID()); currentSID != "" {
			if fallbackPath, ferr := mediaStore.ResolveAuthorizedDeviceMediaFile(workCtx, currentSID, cleanRef); ferr == nil {
				absPath = fallbackPath
				authSID = currentSID
				err = nil
			}
		}
	}
	if err != nil || absPath == "" {
		deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "error", Error: "media reference unauthorized or unavailable"})
		return
	}

	rt := a.RT
	openOnUI := func() {
		if a.closing.Load() || !extUI.IsAnyPluginSurfaceAlive(owner, generation, surfaceID) {
			deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "canceled"})
			return
		}
		if prevPending := pendingAnnotate.Swap(nil); prevPending != nil && !prevPending.savedTriggered.Load() {
			prevPending.deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "canceled"})
		}
		prevSess := deskannotate.Active(&a.desktop.annotate)
		entry := &pendingTSXAnnotate{deliverOnce: deliverOnce}
		onSaved := func(rawPNG []byte) {
			entry.savedTriggered.Store(true)
			pendingAnnotate.CompareAndSwap(entry, nil)
			if len(rawPNG) == 0 {
				deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "error", Error: "empty annotated image"})
				return
			}
			pngCopy := append([]byte(nil), rawPNG...)
			saveWork := func() {
				if workCtx.Err() != nil {
					deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "canceled"})
					return
				}
				derivedRef, saveErr := mediaStore.Save(workCtx, sessionops.ImageGenMediaSessionID, "image/png", pngCopy)
				if saveErr != nil {
					log.Printf("plume: tsx annotate save to CAS failed: %v", saveErr)
					deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "error", Error: "failed to save annotated image"})
					return
				}
				if authSID != "" && mediaStore.Store != nil {
					if objectID, rerr := mediaStore.ResolveAuthorizedObject(workCtx, authSID, derivedRef); rerr == nil {
						if recErr := mediaStore.Store.RecordMediaRef(workCtx, authSID, objectID, "image/png"); recErr != nil {
							log.Printf("plume: tsx annotate record media_ref for %s failed: %v", authSID, recErr)
						}
					}
				}
				if mediaStore.Store != nil {
					if uerr := mediaStore.UpsertAsset(workCtx, authSID, pluginapi.MediaAssetUpsertRequest{
						MediaRef:  derivedRef,
						Kind:      "annotated",
						Source:    "host.annotate",
						SessionID: authSID,
						Parents:   []pluginapi.MediaAssetParent{{MediaRef: cleanRef, Relation: "annotate"}},
					}); uerr != nil {
						log.Printf("plume: tsx annotate upsert asset %s failed: %v", derivedRef, uerr)
					}
				}
				deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "saved", MediaRef: derivedRef})
			}
			if rt != nil {
				rt.Spawn(saveWork)
				return
			}
			saveWork()
		}

		deskannotate.OpenWithCallback(&a.desktop.annotate, absPath, authSID, onSaved)
		openedSess := deskannotate.Active(&a.desktop.annotate)
		if openedSess == nil || openedSess == prevSess {
			deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "error", Error: "failed to open media for annotation"})
			return
		}
		entry.sess = openedSess
		pendingAnnotate.Store(entry)
	}
	if rt != nil && rt.HasDispatch() {
		rt.PostUI(openOnUI)
		return
	}
	openOnUI()
}

func buildTSXTerminalTheme(r ui.Reader[theme.Palette], customJSON string) *terminal.Theme {
	cur := theme.Compute(false, theme.AccentBlue, 0.5)
	if r != nil {
		cur = r.Peek()
	} else if theme.TryCurrentUI() != nil {
		cur = theme.Peek()
	}
	c := theme.ApplyTerminalThemeJSON(theme.ResolveTerminalColors(cur), customJSON)
	return &terminal.Theme{
		Background: c.Background,
		Foreground: c.Foreground,
		Cursor:     c.Cursor,
		CursorText: c.CursorText,
		Selection:  c.Selection,
		Palette:    c.Palette,
	}
}

func resolveTSXTerminalFont(a *app, fontSize float32) terminal.Font {
	fam := strings.TrimSpace(ui.Untrack(a.ResolvedCodeFont))
	if fam == "" {
		fam = "monospace"
	}
	sz := fontSize
	if sz <= 0 {
		sz = ui.Untrack(a.Prefs.CodeFontSizeValue)
	}
	if sz <= 0 {
		sz = 13
	}
	return terminal.Font{Family: fam, Size: sz, LineHeight: 1.2}
}

func (a *app) bindTSXTerminal(extUI *pluginui.ExternalUIAdapter, pluginRT *pluginruntime.Runtime, addCleanup func(func())) {
	if a == nil || extUI == nil || pluginRT == nil {
		return
	}
	var streamThemes sync.Map
	themeKey := func(pluginID, streamID string) string { return pluginID + "\x00" + streamID }
	loadThemeJSON := func(pluginID, streamID string) string {
		if v, ok := streamThemes.Load(themeKey(pluginID, streamID)); ok {
			return v.(string)
		}
		return ""
	}
	pluginRT.SetOnTerminalStreamClosedCallback(func(pluginID, streamID string) {
		streamThemes.Delete(themeKey(pluginID, streamID))
		if a.pluginUIMgr != nil {
			a.pluginUIMgr.ReleaseTerminalRelay(pluginID, streamID)
		}
	})
	extUI.BindTSXTerminal(pluginui.TSXTerminalHooks{
		Build: func(pluginID, surfaceID, streamID string, fontSize float32) {
			mgr := a.pluginUIMgr
			tsMgr := pluginRT.TerminalStreams()
			if mgr == nil || tsMgr == nil {
				return
			}
			r := theme.Reader()
			fontSpec := resolveTSXTerminalFont(a, fontSize)
			th := buildTSXTerminalTheme(r, loadThemeJSON(pluginID, streamID))

			curTerm := mgr.GetHostedTerminal(pluginID, streamID)
			if curTerm == nil {
				conn, ok := tsMgr.LookupStream(pluginID, streamID)
				if !ok || conn == nil {
					ui.Text(locales.TsxTerminalDisconnected).Key("tsx-term-disc-"+streamID).Style(
						s.Padding(theme.Space12),
						s.FontSize(theme.FontCaption),
						s.TextColor(s.Palette.TextMuted),
					)
					return
				}
				relay := mgr.BorrowTerminalRelay(pluginID, streamID, conn)
				nextTerm, err := terminal.New(terminal.Options{
					Conn:          relay,
					Font:          fontSpec,
					Theme:         th,
					DarkTheme:     th,
					Padding:       terminal.Padding{X: 8, Y: 6},
					PaddingColor:  terminal.PaddingExtend,
					NoExitMessage: true,
					OnExit: func(_ int) {
						mgr.ReleaseTerminalRelay(pluginID, streamID)
					},
				})
				if err != nil {
					_ = relay.Close() // 构造终端失败时关闭借用读端防止读泵阻塞
					ui.Text(err.Error()).Key("tsx-term-err-"+streamID).Style(
						s.Padding(theme.Space12),
						s.FontSize(theme.FontCaption),
						s.TextColor(s.Palette.Danger),
					)
					return
				}
				if !mgr.BindHostedTerminal(pluginID, streamID, nextTerm, nil) {
					_ = nextTerm.Close()
					return
				}
				curTerm = nextTerm
			} else {
				curTerm.SetTheme(th, th)
				curTerm.SetFont(fontSpec)
			}

			firstTheme := true
			theme.WatchOn(r, func(_, _ theme.Palette) {
				if firstTheme {
					firstTheme = false
					return
				}
				nextTh := buildTSXTerminalTheme(r, loadThemeJSON(pluginID, streamID))
				curTerm.SetTheme(nextTh, nextTh)
			})
			termEl := terminal.View(curTerm).Key("tsx-term-native-"+pluginID+"-"+streamID).Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0),
			)
			mgr.TrackTerminalFocus(surfaceID, termEl)
		},
		SetFont: func(pluginID, streamID string, fontSize float32) {
			if a.pluginUIMgr == nil {
				return
			}
			if curTerm := a.pluginUIMgr.GetHostedTerminal(pluginID, streamID); curTerm != nil {
				curTerm.SetFont(resolveTSXTerminalFont(a, fontSize))
			}
		},
		SetTheme: func(pluginID, streamID, themeJSON string) {
			trimmed := strings.TrimSpace(themeJSON)
			if trimmed == "" {
				streamThemes.Delete(themeKey(pluginID, streamID))
			} else {
				streamThemes.Store(themeKey(pluginID, streamID), trimmed)
			}
			if a.pluginUIMgr == nil {
				return
			}
			if curTerm := a.pluginUIMgr.GetHostedTerminal(pluginID, streamID); curTerm != nil {
				nextTh := buildTSXTerminalTheme(nil, trimmed)
				curTerm.SetTheme(nextTh, nextTh)
			}
		},
		CaptureTail: func(pluginID, streamID string, maxLines int) (string, error) {
			tsMgr := pluginRT.TerminalStreams()
			if tsMgr == nil {
				return "", errors.New("terminal stream manager unavailable")
			}
			// 强制验证 streamID 归属当前 pluginID，严禁跨插件读取其它终端输出。
			if _, ok := tsMgr.LookupStream(pluginID, streamID); !ok {
				return "", errors.New("terminal stream not found or access denied")
			}
			mgr := a.pluginUIMgr
			if mgr == nil {
				return "", errors.New("terminal manager unavailable")
			}
			curTerm := mgr.GetHostedTerminal(pluginID, streamID)
			if curTerm == nil {
				return "", nil
			}
			return redact.Text(trimTerminalTailLines(curTerm.Text(), maxLines)), nil
		},
	})
	if addCleanup != nil {
		addCleanup(func() {
			pluginRT.SetOnTerminalStreamClosedCallback(nil)
			extUI.BindTSXTerminal(pluginui.TSXTerminalHooks{})
		})
	}
}
