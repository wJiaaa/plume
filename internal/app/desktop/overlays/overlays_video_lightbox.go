// overlays_video_lightbox.go 挂载窗口级全屏视频灯箱，供对话缩略图与海报直接 FLIP 全屏播放及向右侧预览续播交接。
package overlays

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"plume/internal/app/state"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	"plume/internal/app/state/kit"
	"plume/internal/ui/molecules/overlay/videoplayer"
)

// videoLightboxOpenFn 允许单测在不依赖系统媒体解码器时注入桩播放器。
var videoLightboxOpenFn = func(path string) (*ui.VideoPlayer, error) {
	vp, err := video.Open(path)
	if err != nil {
		return nil, err
	}
	vp.SetVolume(videoplayer.DefaultVolume)
	return vp, nil
}

func (a *view) buildVideoLightboxFor(win *state.WindowScope, match func(*stateoverlay.VideoLightboxState) bool) {
	if win == nil {
		win = a.app.MainWindow()
	}
	readVideo := func() *stateoverlay.VideoLightboxState {
		if vlb := win.Lightbox.WatchVideo(); match(vlb) {
			return vlb
		}
		return nil
	}
	readReduced := func() bool {
		return a != nil && a.app != nil && a.app.WatchReduceMotion()
	}

	ui.DynamicOn(readVideo, func(vlb *stateoverlay.VideoLightboxState) {
		if vlb == nil {
			return
		}
		// video.Open 须在 UI 主线程调用（Windows COM STA 约束），卸载时必须 Close 释放原生解码器。
		vp, openErr := videoLightboxOpenFn(vlb.Path)
		errDetail := ""
		if openErr != nil {
			errDetail = strings.TrimSpace(openErr.Error())
		}
		if vp != nil {
			ui.OnCleanup(vp.Close)
		}

		title := strings.TrimSpace(vlb.Title)
		if title == "" {
			title = filepath.Base(vlb.Path)
		}
		closeFn := func(pos time.Duration) {
			if vlb.OnClosePos != nil {
				vlb.OnClosePos(pos)
			}
			win.CloseVideoLightbox()
		}
		var onOpenPreview func(pos time.Duration)
		if a.host != nil && (a.host.OpenFilePreviewAtTime != nil || a.host.WorkspaceNav != nil) {
			onOpenPreview = func(pos time.Duration) {
				if vlb.OnClosePos != nil {
					vlb.OnClosePos(pos)
				}
				win.CloseVideoLightbox()
				if a.host.OpenFilePreviewAtTime != nil {
					a.host.OpenFilePreviewAtTime(vlb.Path, pos, true)
					return
				}
				a.host.WorkspaceNav.OpenFilePreview(vlb.Path)
			}
		}
		onOpenExt := func() {
			win.CloseVideoLightbox()
			a.app.OpenLocalPath(vlb.Path)
		}

		videoplayer.FullscreenView(videoplayer.FullscreenOptions{
			Options: videoplayer.Options{
				Key:            "video-lightbox-" + win.WindowID,
				Player:         vp,
				Title:          title,
				Poster:         vlb.Poster,
				NaturalWidth:   vlb.NaturalWidth,
				NaturalHeight:  vlb.NaturalHeight,
				Reduced:        readReduced,
				Text:           kit.VideoPlayerText,
				ErrorDetail:    func() string { return errDetail },
				OnOpenPreview:  onOpenPreview,
				OnOpenExternal: onOpenExt,
				InitialSeek:    vlb.StartPos,
				AutoPlay:       true,
			},
			OriginRect:  vlb.OriginRect,
			OriginValid: vlb.OriginValid,
			OnClose:     closeFn,
		})
	})
}
