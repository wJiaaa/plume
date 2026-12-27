// video_texts.go 为共享 L2 Satin 视频播放器提供基于 locales 的响应式多语文案解析函数。
package kit

import (
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay/videoplayer"
)

// VideoPlayerText 将视频播放器文案键实时映射到当前界面语言的 locales 词条，支持零重建切语。
func VideoPlayerText(key videoplayer.TextKey) string {
	switch key {
	case videoplayer.TextPlayerLabel:
		return locales.PreviewVideoPlayerLabel()
	case videoplayer.TextPlay:
		return locales.PreviewMediaPlay()
	case videoplayer.TextPause:
		return locales.PreviewMediaPause()
	case videoplayer.TextMute:
		return locales.PreviewMediaMute()
	case videoplayer.TextUnmute:
		return locales.PreviewMediaUnmute()
	case videoplayer.TextLoop:
		return locales.PreviewMediaLoop()
	case videoplayer.TextSpeed:
		return locales.PreviewMediaSpeed()
	case videoplayer.TextSeekSlider:
		return locales.MediaSeekSliderLabel()
	case videoplayer.TextVolume:
		return locales.PreviewVideoVolumeLabel()
	case videoplayer.TextFullscreen:
		return locales.PreviewVideoFullscreen()
	case videoplayer.TextExitFullscreen:
		return locales.PreviewVideoExitFullscreen()
	case videoplayer.TextKeySpace:
		return locales.PreviewVideoKeySpace()
	case videoplayer.TextSeekBack:
		return locales.PreviewVideoSeekBack()
	case videoplayer.TextSeekForward:
		return locales.PreviewVideoSeekForward()
	case videoplayer.TextMuted:
		return locales.PreviewVideoMuted()
	case videoplayer.TextUnmuted:
		return locales.PreviewVideoUnmuted()
	case videoplayer.TextMutedReducedHint:
		return locales.PreviewVideoMutedReducedHint()
	case videoplayer.TextLoadFailed:
		return locales.PreviewVideoLoadFailed()
	case videoplayer.TextUnsupported:
		return locales.PreviewMediaUnsupported()
	case videoplayer.TextRetry:
		return locales.PreviewVideoRetry()
	case videoplayer.TextOpenDefault:
		return locales.PreviewOpenDefault()
	case videoplayer.TextOpenInPreview:
		return locales.ToolOpenInPreviewTooltip()
	case videoplayer.TextClose:
		return locales.LightboxCloseLabel()
	default:
		return ""
	}
}
