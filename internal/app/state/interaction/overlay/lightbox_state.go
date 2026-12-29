// lightbox_state.go 承载单窗口全屏图片与视频灯箱（LightboxUIState）的互斥响应式状态与展示数据结构。
package overlay

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

// LightboxUIState 封装单个窗口的全屏图片/视频看图器当前展示状态（主线程独占，两者互斥）。
type LightboxUIState struct {
	active    *ImageLightboxState
	activeSig *ui.Signal[*ImageLightboxState]
	video     *VideoLightboxState
	videoSig  *ui.Signal[*VideoLightboxState]
}

// VideoLightboxState 描述全屏视频灯箱的来源路径、初始进度、封面占位与 FLIP 飞跃起点。
type VideoLightboxState struct {
	PaneID        string
	Path          string
	Title         string
	StartPos      time.Duration
	OriginRect    ui.Rect
	OriginValid   bool
	Poster        *ui.Bitmap
	NaturalWidth  int
	NaturalHeight int
	OnClosePos    func(pos time.Duration)
}

// LightboxImage 是全屏看图器中的一张图片（Root 为 workspace 根目录，Data 为可选内联 base64，FromBubble 标明来源）。
type LightboxImage struct {
	Title, Path, Root, Data string
	FromBubble              bool
	OriginRect              ui.Rect
	OriginRadius            float32
	OnAttach                func(rawPNG []byte)
}

// ImageLightboxState 描述全屏图片灯箱当前的图片列表、索引、缩放与平移偏移态。
type ImageLightboxState struct {
	PaneID                  string
	Images                  []LightboxImage
	Index                   int
	Scale, OffsetX, OffsetY float32
	CopiedUntil             time.Time
}

// PeekActive 非追踪读取本窗口全屏图片灯箱状态指针（未打开返回 nil）。
func (l *LightboxUIState) PeekActive() *ImageLightboxState {
	if l == nil {
		return nil
	}
	return l.active
}

// IsOpen 非追踪报告本窗口全屏图片或视频灯箱是否处于打开态（零信号订阅）。
func (l *LightboxUIState) IsOpen() bool {
	return l != nil && (l.active != nil || l.video != nil)
}

// WatchActive 响应式订阅并返回本窗口当前图片灯箱状态（未打开时返回 nil）。
func (l *LightboxUIState) WatchActive() *ImageLightboxState {
	if l == nil {
		return nil
	}
	return kit.WatchLazySignal(&l.activeSig, l.active)
}

// PeekVideo 非追踪读取本窗口全屏视频灯箱状态指针（未打开返回 nil）。
func (l *LightboxUIState) PeekVideo() *VideoLightboxState {
	if l == nil {
		return nil
	}
	return l.video
}

// WatchVideo 响应式订阅并返回本窗口当前视频灯箱状态（未打开时返回 nil）。
func (l *LightboxUIState) WatchVideo() *VideoLightboxState {
	if l == nil {
		return nil
	}
	return kit.WatchLazySignal(&l.videoSig, l.video)
}

// WatchOpen 响应式订阅并报告本窗口图片或视频灯箱是否处于打开态。
func (l *LightboxUIState) WatchOpen() bool {
	return l.WatchActive() != nil || l.WatchVideo() != nil
}

// SetActive 在主线程更新本窗口图片灯箱状态并同步原生信号，打开图片灯箱时自动关闭互斥的视频灯箱。
func (l *LightboxUIState) SetActive(lb *ImageLightboxState) {
	if l == nil {
		return
	}
	if lb != nil && l.video != nil {
		kit.SetLazySignal(&l.video, &l.videoSig, nil)
	}
	kit.SetLazySignal(&l.active, &l.activeSig, lb)
}

// SetVideo 在主线程更新本窗口视频灯箱状态并同步原生信号，打开视频灯箱时自动关闭互斥的图片灯箱。
func (l *LightboxUIState) SetVideo(vlb *VideoLightboxState) {
	if l == nil {
		return
	}
	if vlb != nil && l.active != nil {
		kit.SetLazySignal(&l.active, &l.activeSig, nil)
	}
	kit.SetLazySignal(&l.video, &l.videoSig, vlb)
}

// Reset 原地清空本窗口图片与视频灯箱状态，保持底层信号指针稳定，严防结构体值覆写切断订阅。
func (l *LightboxUIState) Reset() {
	l.SetActive(nil)
	l.SetVideo(nil)
}
