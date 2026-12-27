// inline_video_manager.go 实现对话窗格级单活跃内联视频托管器（零互斥锁、纯主线程），
// 保障同一窗格最多持有 1 个原生 VideoPlayer 句柄，并在切换、滚出视口与交接时自动释放并保留播放断点。
package markdown

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"plume/internal/ui/molecules/overlay/videoplayer"
)

const maxInlineVideoResumeEntries = 64

type inlineVideoSlot struct {
	videoKey string
	path     string
	player   *ui.VideoPlayer
	rev      *ui.Signal[uint64]
}

// InlineVideoManager 按窗格键隔离维护唯一活跃内联视频播放器与播放断点表（主线程独占）。
type InlineVideoManager struct {
	slots       map[string]*inlineVideoSlot
	resumePos   map[string]time.Duration
	resumeOrder []string
	openFn      func(path string) (*ui.VideoPlayer, error)
}

func defaultOpenInlineVideo(path string) (*ui.VideoPlayer, error) {
	vp, err := video.Open(path)
	if err != nil {
		return nil, err
	}
	vp.SetVolume(videoplayer.DefaultVolume)
	return vp, nil
}

func normalizeVideoPaneKey(paneID string) string {
	if clean := strings.TrimSpace(paneID); clean != "" {
		return clean
	}
	return "main"
}

func (m *InlineVideoManager) ensureSlot(paneKey string) *inlineVideoSlot {
	paneKey = normalizeVideoPaneKey(paneKey)
	if m.slots == nil {
		m.slots = map[string]*inlineVideoSlot{}
	}
	sl := m.slots[paneKey]
	if sl == nil {
		sl = &inlineVideoSlot{rev: ui.NewSignal[uint64](0)}
		m.slots[paneKey] = sl
	}
	return sl
}

func (m *InlineVideoManager) bumpSlot(sl *inlineVideoSlot) {
	if sl != nil && sl.rev != nil {
		sl.rev.Set(sl.rev.Peek() + 1)
	}
}

// WatchActive 响应式订阅指定窗格当前激活的内联视频键与播放器句柄。
func (m *InlineVideoManager) WatchActive(paneID string) (videoKey string, vp *ui.VideoPlayer) {
	if m == nil {
		return "", nil
	}
	sl := m.ensureSlot(paneID)
	_ = sl.rev.Get()
	return sl.videoKey, sl.player
}

// PeekActive 非追踪读取指定窗格当前激活的内联视频键与播放器句柄。
func (m *InlineVideoManager) PeekActive(paneID string) (videoKey string, vp *ui.VideoPlayer) {
	if m == nil {
		return "", nil
	}
	sl := m.slots[normalizeVideoPaneKey(paneID)]
	if sl == nil {
		return "", nil
	}
	return sl.videoKey, sl.player
}

// RecordPosition 记录指定视频的断点时间并维持有界记忆上限。
func (m *InlineVideoManager) RecordPosition(videoKey string, pos time.Duration) {
	if m == nil || videoKey == "" {
		return
	}
	if m.resumePos == nil {
		m.resumePos = map[string]time.Duration{}
	}
	if pos <= 0 {
		delete(m.resumePos, videoKey)
		return
	}
	if _, exists := m.resumePos[videoKey]; !exists {
		m.resumeOrder = append(m.resumeOrder, videoKey)
		for len(m.resumeOrder) > maxInlineVideoResumeEntries {
			evict := m.resumeOrder[0]
			m.resumeOrder = m.resumeOrder[1:]
			delete(m.resumePos, evict)
		}
	}
	m.resumePos[videoKey] = pos
}

// ResumePosition 返回指定视频上次保存的断点播放时间（无记录返回 0）。
func (m *InlineVideoManager) ResumePosition(videoKey string) time.Duration {
	if m == nil || videoKey == "" || m.resumePos == nil {
		return 0
	}
	return m.resumePos[videoKey]
}

// Activate 在指定窗格激活目标视频（自动暂停并释放该窗格先前活跃的视频，返回上次断点时间）。
// 必须在 UI 主线程调用（遵循 Windows Media Foundation COM STA 约束）。
func (m *InlineVideoManager) Activate(paneID, videoKey, absPath string) (time.Duration, error) {
	if m == nil || videoKey == "" || strings.TrimSpace(absPath) == "" {
		return 0, nil
	}
	sl := m.ensureSlot(paneID)
	if sl.videoKey == videoKey && sl.player != nil {
		if !sl.player.Playing() {
			sl.player.Play()
		}
		return m.ResumePosition(videoKey), nil
	}

	m.releaseSlotLocked(sl, 0)

	open := m.openFn
	if open == nil {
		open = defaultOpenInlineVideo
	}
	vp, err := open(absPath)
	if err != nil {
		m.bumpSlot(sl)
		return 0, err
	}
	sl.videoKey = videoKey
	sl.path = absPath
	sl.player = vp
	m.bumpSlot(sl)
	return m.ResumePosition(videoKey), nil
}

// Deactivate 仅当当前活跃项仍是 videoKey 时暂停释放播放器并保存断点（供虚拟列表滚出 OnCleanup 调用）。
func (m *InlineVideoManager) Deactivate(paneID, videoKey string, lastPos time.Duration) {
	if m == nil || videoKey == "" {
		return
	}
	sl := m.slots[normalizeVideoPaneKey(paneID)]
	if sl == nil || sl.videoKey != videoKey {
		return
	}
	m.releaseSlotLocked(sl, lastPos)
	m.bumpSlot(sl)
}

// DeactivatePane 暂停并释放指定窗格的当前活跃视频（切会话、开全屏灯箱或交接右侧预览前调用）。
func (m *InlineVideoManager) DeactivatePane(paneID string) {
	if m == nil {
		return
	}
	sl := m.slots[normalizeVideoPaneKey(paneID)]
	if sl == nil || (sl.videoKey == "" && sl.player == nil) {
		return
	}
	m.releaseSlotLocked(sl, 0)
	m.bumpSlot(sl)
}

func (m *InlineVideoManager) releaseSlotLocked(sl *inlineVideoSlot, explicitPos time.Duration) {
	if sl == nil {
		return
	}
	if sl.videoKey != "" {
		pos := explicitPos
		if pos <= 0 && sl.player != nil {
			pos = max(time.Duration(0), ui.Untrack(sl.player.Position))
		}
		if pos > 0 {
			m.RecordPosition(sl.videoKey, pos)
		}
	}
	if sl.player != nil {
		sl.player.Pause()
		sl.player.Close()
	}
	sl.videoKey = ""
	sl.path = ""
	sl.player = nil
}

func (h *Host) inlineVideoManager() *InlineVideoManager {
	if h == nil {
		return nil
	}
	if h.inlineVideos == nil {
		h.inlineVideos = &InlineVideoManager{}
	}
	return h.inlineVideos
}

// ReleaseInlineVideosForPane 释放指定窗格中正在播放的内联视频并保留断点。
func ReleaseInlineVideosForPane(h *Host, paneID string) {
	if h == nil || h.inlineVideos == nil {
		return
	}
	h.inlineVideos.DeactivatePane(paneID)
}
