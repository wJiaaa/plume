// panel_preview_video.go 将右侧文件预览面板的视频标签页薄装配到共享 L2 Satin 视频播放器。
package preview

import (
	"fmt"
	"path/filepath"
	"strings"

	"plume/internal/app/state/kit"
	"plume/internal/ui/molecules/overlay/videoplayer"
)

func (a *view) buildVideoPreviewPane(tabID int, st *TabState) {
	readReduced := func() bool {
		return a != nil && a.app != nil && a.app.ReduceMotion()
	}
	onRetry := func() {
		if a != nil && st != nil {
			a.loadFilePreviewForTab(tabID, st, previewLoadOpts{})
		}
	}
	onOpenExt := func() {
		if a != nil && st != nil {
			a.openPreviewExternally(st)
		}
	}
	errDetail := strings.TrimSpace(st.MediaErr)
	initSeek := st.PendingVideoSeek
	autoPlay := st.PendingVideoAutoplay
	st.PendingVideoSeek = 0
	st.PendingVideoAutoplay = false
	videoplayer.View(videoplayer.Options{
		Key:            fmt.Sprintf("prev-video-%d", tabID),
		Player:         st.VideoPlayer,
		Title:          filepath.Base(st.Path),
		Mode:           videoplayer.ModeFull,
		Reduced:        readReduced,
		Text:           kit.VideoPlayerText,
		ErrorDetail:    func() string { return errDetail },
		OnRetry:        onRetry,
		OnOpenExternal: onOpenExt,
		InitialSeek:    initSeek,
		AutoPlay:       autoPlay,
	})
}
