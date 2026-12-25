// bridge_capext.go 提供 appearance.read/write 能力网关依赖构造以及受控壁纸缩略图与异步选图/拖放导入桥接。
package appearancehost

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/appearance/background"
	"plume/internal/infra/locales"
	capextappearance "plume/internal/plugin/runtime/capext/appearancehost"
)

const capextUICallTimeout = 4 * time.Second

// NewCapextDeps 构造接入 capext.Deps.Appearance 所需的网关依赖集合，
// 全部偏好读写与系统主题切换均经 RT.CallUI 切回主 UI 线程，避免跨线程直接碰触 state.App。
func NewCapextDeps(a *state.App, h *Host) *capextappearance.Deps {
	if a == nil || a.Appearance.Service == nil {
		return nil
	}
	runOnUI := func(fn func() error) error {
		if a.RT == nil {
			return fn()
		}
		ctx, cancel := context.WithTimeout(context.Background(), capextUICallTimeout)
		defer cancel()
		var outErr error
		if !a.RT.CallUI(ctx, func() { outErr = fn() }) {
			return errors.New("ui thread unavailable for appearance operation")
		}
		return outErr
	}
	return &capextappearance.Deps{
		Service: a.Appearance.Service,
		DataDir: a.DataDir,
		ReadHostState: func() capextappearance.HostPrefsSnapshot {
			var snap capextappearance.HostPrefsSnapshot
			_ = runOnUI(func() error {
				snap = capextappearance.HostPrefsSnapshot{
					ThemeSource:    a.Prefs.Theme,
					ResolvedDark:   EffectiveDarkTarget(a, h),
					GlobalBackdrop: resolveGlobalBackgroundConfig(a),
					Grain:          a.Prefs.Grain,
				}
				return nil
			})
			return snap
		},
		SetGlobalBackdrop: func(bg *background.GlobalConfig) error {
			return runOnUI(func() error {
				if bg == nil || !background.IsValidFileName(bg.File) {
					ClearGlobalBackground(a, h)
					return nil
				}
				onNew := bg.OnNewChat
				inChat := bg.InChat
				a.Prefs.ChatBackground = &state.ChatBackgroundPrefs{
					File:      bg.File,
					Fit:       string(background.NormalizeFit(bg.Fit)),
					Strength:  background.NormalizeStrength(bg.Strength),
					Effect:    string(background.NormalizeEffect(bg.Effect)),
					OnNewChat: &onNew,
					InChat:    &inChat,
				}
				ClearBackdropCache(h)
				a.SavePreferences()
				a.Appearance.BumpBackdrop()
				notifyPopout(h)
				h.NotifyThumbReady()
				a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
				PruneOrphanBackdrops(a)
				return nil
			})
		},
		SetGrain: func(grain string) error {
			return runOnUI(func() error {
				a.Prefs.Grain = strings.TrimSpace(grain)
				a.SavePreferences()
				a.Appearance.BumpBackdrop()
				notifyPopout(h)
				a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
				return nil
			})
		},
		SetSystemTheme: func(themeSource string) error {
			return runOnUI(func() error {
				return SwitchSystemTheme(a, h, mygo.ThemeSource(themeSource))
			})
		},
	}
}

// ResolvePluginImageRef 零同步 IO 查询插件壁纸缩略图位图（未就绪时由后台异步解码并在完成后通知 ThumbReadyRev）。
func ResolvePluginImageRef(a *state.App, h *Host, ref string) (*ui.Bitmap, bool) {
	if a == nil || h == nil || !background.IsValidFileName(ref) {
		return nil, false
	}
	bmp, _ := ThumbnailBitmap(a, h, ref)
	return bmp, bmp != nil
}

// StartAsyncPluginImageImport 在后台协程执行系统选图或拖放落盘校验，回到主线程前先核验目标插件表面/代际仍存活，
// 仅向回调回传不透明 ImageRef 与基本文件名（绝不向任何 TSX 插件暴露本地绝对路径）。
func StartAsyncPluginImageImport(
	a *state.App,
	owner, generation, surfaceID string,
	droppedPaths []string,
	isSurfaceAlive func(owner, generation, surfaceID string) bool,
	deliverResult func(status, imageRef, fileName, errMsg string),
) {
	if a == nil || deliverResult == nil {
		return
	}
	dataDir := strings.TrimSpace(a.DataDir)
	openDlg := a.Host.OpenFileDialog
	if openDlg == nil {
		openDlg = mygo.Dialog.Open
	}
	var dispatch func(func())
	if a.RT != nil {
		dispatch = a.RT.DispatchFn()
	}
	title := locales.In(locales.ActiveLocale()).BackdropDialogTitle()
	deliver := func(status, imageRef, fileName, errMsg string) {
		if isSurfaceAlive != nil && !isSurfaceAlive(owner, generation, surfaceID) {
			if imageRef != "" {
				PruneOrphanBackdrops(a)
			}
			return
		}
		deliverResult(status, imageRef, fileName, errMsg)
	}
	runImport := func() (status, imageRef, fileName, errMsg string) {
		var picked string
		if len(droppedPaths) > 0 {
			picked = pickFirstSupportedImagePath(droppedPaths)
			if picked == "" {
				return "error", "", "", "unsupported image file format"
			}
		} else {
			paths, err := openDlg(mygo.OpenDialogOptions{
				Title: title,
				Filters: []mygo.FileFilter{{
					Name:       "Images",
					Extensions: []string{"png", "jpg", "jpeg", "gif", "webp"},
				}},
			})
			if err != nil {
				return "error", "", "", err.Error()
			}
			if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
				return "canceled", "", "", ""
			}
			picked = paths[0]
		}
		savedRef, err := background.SaveGlobalImageFromFile(dataDir, picked)
		if err != nil {
			return "error", "", "", err.Error()
		}
		return "ok", savedRef, filepath.Base(picked), ""
	}
	if dispatch == nil {
		st, ref, name, errMsg := runImport()
		deliver(st, ref, name, errMsg)
		return
	}
	go func() {
		st, ref, name, errMsg := runImport()
		dispatch(func() {
			deliver(st, ref, name, errMsg)
		})
	}()
}

func pickFirstSupportedImagePath(paths []string) string {
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		switch strings.ToLower(filepath.Ext(p)) {
		case ".png", ".jpg", ".jpeg", ".gif", ".webp":
			return p
		}
	}
	return ""
}
