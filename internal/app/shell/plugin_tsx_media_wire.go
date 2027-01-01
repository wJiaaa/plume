// plugin_tsx_media_wire.go 负责外部 TSX 视图的受控媒体缩略图解析、原地批注桥接、
// TSX 终端宿主绑定、编辑器主题适配与模型目录快照，统一执行权限门控与跨会话核验。
package shell

import (
	"cmp"
	"errors"
	"io"
	"log"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	chatmd "plume/internal/app/chat/markdown"
	deskannotate "plume/internal/app/desktop/annotate"
	deskmedia "plume/internal/app/desktop/media"
	appearancehost "plume/internal/app/shell/hosts/appearance"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	"plume/internal/core/session"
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
		return false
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
			appearancehost.StartAsyncPluginImageImport(&a.App, &a.appearanceHost, owner, generation, surfaceID, droppedPaths, extUI.IsAnyPluginSurfaceAlive, deliver)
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
		if workCtx.Err() != nil {
			deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "canceled"})
			return
		}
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
				if !rt.TrySpawn(saveWork) {
					deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "canceled"})
				}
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
	if !rt.CallUI(workCtx, openOnUI) {
		deliverOnce(pluginui.TSXMediaAnnotateResult{Status: "canceled"})
	}
}

func buildTSXPathPickResult(paths []string, err error, expectDir bool) pluginui.TSXPathPickResult {
	if err != nil {
		return pluginui.TSXPathPickResult{Status: "error", Error: err.Error()}
	}
	if len(paths) == 0 {
		return pluginui.TSXPathPickResult{Status: "canceled"}
	}
	verified, vErr := pluginui.ValidateTSXSelectedPaths(paths, expectDir)
	if vErr != nil {
		return pluginui.TSXPathPickResult{Status: "error", Error: vErr.Error()}
	}
	return pluginui.TSXPathPickResult{Status: "ok", Paths: verified}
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
			mgr, tsMgr := a.pluginUIMgr, pluginRT.TerminalStreams()
			if mgr == nil || tsMgr == nil {
				return
			}
			pluginui.BuildNativeTSXTerminalView(pluginui.NativeTSXTerminalSpec{
				PluginID:  pluginID,
				StreamID:  streamID,
				Font:      resolveTSXTerminalFont(a, fontSize),
				LoadTheme: func() string { return loadThemeJSON(pluginID, streamID) },
				GetHosted: func() *terminal.Terminal { return mgr.GetHostedTerminal(pluginID, streamID) },
				OpenRelay: func() (io.ReadWriteCloser, bool) {
					conn, ok := tsMgr.LookupStream(pluginID, streamID)
					if !ok || conn == nil {
						return nil, false
					}
					return mgr.BorrowTerminalRelay(pluginID, streamID, conn), true
				},
				BindHosted:   func(t *terminal.Terminal) bool { return mgr.BindHostedTerminal(pluginID, streamID, t, nil) },
				ReleaseRelay: func() { mgr.ReleaseTerminalRelay(pluginID, streamID) },
				TrackFocus:   func(el ui.Element) { mgr.TrackTerminalFocus(surfaceID, el) },
			})
		},
		SetFont: func(pluginID, streamID string, fontSize float32) {
			if a.pluginUIMgr != nil {
				if curTerm := a.pluginUIMgr.GetHostedTerminal(pluginID, streamID); curTerm != nil {
					curTerm.SetFont(resolveTSXTerminalFont(a, fontSize))
				}
			}
		},
		SetTheme: func(pluginID, streamID, themeJSON string) {
			trimmed := strings.TrimSpace(themeJSON)
			if trimmed == "" {
				streamThemes.Delete(themeKey(pluginID, streamID))
			} else {
				streamThemes.Store(themeKey(pluginID, streamID), trimmed)
			}
			if a.pluginUIMgr != nil {
				if curTerm := a.pluginUIMgr.GetHostedTerminal(pluginID, streamID); curTerm != nil {
					nextTh := pluginui.BuildTSXTerminalTheme(nil, trimmed)
					curTerm.SetTheme(nextTh, nextTh)
				}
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
			if a.pluginUIMgr == nil {
				return "", errors.New("terminal manager unavailable")
			}
			curTerm := a.pluginUIMgr.GetHostedTerminal(pluginID, streamID)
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

func (a *app) tsxModelCatalog() pluginui.TSXModelCatalogSnapshot {
	if a == nil {
		return pluginui.TSXModelCatalogSnapshot{}
	}
	_ = a.ModelCatalogRev()
	_ = a.Prefs.Model()
	_ = a.Prefs.ThinkingEffort()
	defModel := ""
	if m, ok := a.ActiveModel(); ok {
		defModel = strings.TrimSpace(m.Id)
	}
	return pluginui.TSXModelCatalogSnapshot{
		Models:        state.ComposerModelPickerOptions(a.Models()),
		DefaultModel:  defModel,
		DefaultEffort: strings.TrimSpace(a.Prefs.ThinkingEffort()),
	}
}

func (a *app) tsxEditorTheme(p theme.Palette) *editor.Theme {
	return chatmd.PlumeEditorTheme(&a.App, p, p.CodeBg)
}

func trimTerminalTailLines(text string, maxLines int) string {
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n")
}
