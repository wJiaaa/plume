// audio_io.go 实现通用音频流播放与麦克风实时采集能力网关（audio.io）：
// 维护 (pluginID, instanceGen, streamID) 隔离配额、有界 PCM16 环形缓冲流式播放、
// 5ms 平滑暂停/续播与实时麦克风电平/PCM16 采集，并在实例退出或插件停用时原子回收全部设备句柄。
package capext

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"math"
	"strings"
	"sync"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/plugin/host/capgate"
)

const (
	defaultCaptureRate    = 16000
	defaultCaptureFrameMs = 40
)

// AudioStreamPlayer 抽象单条流式 PCM16 音频播放器的控制面，便于无硬件单测注入替身。
type AudioStreamPlayer interface {
	WritePCM16(ctx context.Context, pcm []byte) error
	EOF()
	Pause()
	Resume()
	Close()
}

// AudioStreamCapturer 抽象单条麦克风实时采集流的关闭句柄。
type AudioStreamCapturer interface {
	Close()
}

// AudioIOBackend 抽象底层音频播放与采集驱动，默认由 MyGo audio 与 audiocapture 实现。
type AudioIOBackend interface {
	OpenPlayer(req pluginapi.AudioPlayOpenRequest, onEnd func(error)) (AudioStreamPlayer, error)
	StartCapture(
		req pluginapi.AudioCaptureStartRequest,
		onChunk func(pcm16 []byte, sampleRate, channels int, level, peak float64),
		onEnd func(error),
	) (AudioStreamCapturer, error)
}

// AudioIOConfig 配置通用音频能力网关的下行事件发射与可选自定义驱动。
type AudioIOConfig struct {
	OnInstanceEvent func(pluginID string, instanceGen uint64, ev pluginapi.AudioIOEvent)
	Backend         AudioIOBackend
}

type audioStreamKey struct {
	pluginID string
	streamID string
}

type audioStreamEntry struct {
	instanceGen uint64
	player      AudioStreamPlayer
	capturer    AudioStreamCapturer
}

// AudioIOManager 管理全部活跃插件的音频流播放与麦克风采集会话，按代际与配额隔离。
type AudioIOManager struct {
	onEvent func(pluginID string, instanceGen uint64, ev pluginapi.AudioIOEvent)
	backend AudioIOBackend

	mu            sync.Mutex
	closed        bool
	streams       map[audioStreamKey]*audioStreamEntry
	countByPlugin map[string]int
}

// NewAudioIOManager 构造通用音频能力网关；Backend 为空时自动使用 MyGo 原生零 cgo 驱动。
func NewAudioIOManager(cfg AudioIOConfig) *AudioIOManager {
	be := cfg.Backend
	if be == nil {
		be = nativeAudioIOBackend{}
	}
	return &AudioIOManager{
		onEvent:       cfg.OnInstanceEvent,
		backend:       be,
		streams:       make(map[audioStreamKey]*audioStreamEntry),
		countByPlugin: make(map[string]int),
	}
}

// HandleCapability 实现 capgate.Handler，分发 audio.io 的播放与采集控制动作。
func (m *AudioIOManager) HandleCapability(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if m == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "audio.io manager unavailable")
	}
	pid := strings.TrimSpace(req.Caller.PluginID)
	if pid == "" {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "missing caller pluginId")
	}
	gen := req.Caller.InstanceGen
	switch strings.TrimSpace(req.Action) {
	case "play_open":
		return m.handlePlayOpen(pid, gen, req.Payload)
	case "play_write":
		return m.handlePlayWrite(ctx, pid, gen, req.Payload)
	case "play_eof":
		return m.handlePlayCtrl(pid, gen, req.Payload, "eof")
	case "play_pause":
		return m.handlePlayCtrl(pid, gen, req.Payload, "pause")
	case "play_resume":
		return m.handlePlayCtrl(pid, gen, req.Payload, "resume")
	case "play_stop":
		return m.handleStopStream(pid, gen, req.Payload, true)
	case "capture_start":
		return m.handleCaptureStart(pid, gen, req.Payload)
	case "capture_stop":
		return m.handleStopStream(pid, gen, req.Payload, false)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unknown audio.io action")
	}
}

// audioProgressSource 是可选播放听觉进度源接口；实现该接口的播放器会以受控周期回调实际已播放毫秒与实时响度。
type audioProgressSource interface {
	StartProgress(onProgress func(positionMs int64, level float64))
}

func (m *AudioIOManager) handlePlayOpen(pluginID string, instanceGen uint64, raw json.RawMessage) (json.RawMessage, error) {
	var in pluginapi.AudioPlayOpenRequest
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid audio.io play_open payload")
	}
	if err := in.Validate(); err != nil {
		return nil, err
	}
	if in.Channels == 0 {
		in.Channels = 1
	}
	if in.Volume == 0 {
		in.Volume = 1.0
	}
	if in.Speed == 0 {
		in.Speed = 1.0
	}
	key := audioStreamKey{pluginID: pluginID, streamID: in.StreamID}
	entry := &audioStreamEntry{instanceGen: instanceGen}
	player, err := m.backend.OpenPlayer(in, func(endErr error) {
		m.removeEntryIfSame(key, entry)
		ev := pluginapi.AudioIOEvent{StreamID: in.StreamID, Kind: pluginapi.AudioIOEventEnded}
		if endErr != nil {
			ev.Kind = pluginapi.AudioIOEventError
			ev.Error = endErr.Error()
		}
		m.emitEvent(pluginID, instanceGen, ev)
	})
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "audio play_open failed: "+err.Error())
	}
	entry.player = player
	if ps, ok := player.(audioProgressSource); ok {
		ps.StartProgress(func(posMs int64, level float64) {
			if posMs < 0 {
				posMs = 0
			}
			m.emitEvent(pluginID, instanceGen, pluginapi.AudioIOEvent{
				StreamID:   in.StreamID,
				Kind:       pluginapi.AudioIOEventProgress,
				PositionMs: posMs,
				Level:      clamp01(level),
			})
		})
	}
	replaced, err := m.registerStream(key, entry)
	if err != nil {
		player.Close()
		return nil, err
	}
	closeAudioEntry(replaced)
	return json.Marshal(map[string]any{"streamId": in.StreamID, "sampleRate": in.SampleRate, "channels": in.Channels})
}

func (m *AudioIOManager) handlePlayWrite(ctx context.Context, pluginID string, instanceGen uint64, raw json.RawMessage) (json.RawMessage, error) {
	var in pluginapi.AudioPlayWriteRequest
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid audio.io play_write payload")
	}
	if !pluginapi.IsValidAudioStreamID(in.StreamID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid audio streamId")
	}
	pcm, err := base64.StdEncoding.DecodeString(in.PCM16Base64)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid base64 pcm16Base64")
	}
	if len(pcm) > pluginapi.MaxAudioIOChunkBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "audio.io pcm chunk exceeds 180 KiB limit")
	}
	entry, err := m.lookupOwned(pluginID, instanceGen, in.StreamID)
	if err != nil {
		return nil, err
	}
	if entry.player == nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "stream is not a playback stream")
	}
	if len(pcm) > 0 {
		if err := entry.player.WritePCM16(ctx, pcm); err != nil {
			return nil, pluginapi.NewError(pluginapi.CodeHandlerError, err.Error())
		}
	}
	return json.Marshal(map[string]any{"written": len(pcm)})
}

func (m *AudioIOManager) handlePlayCtrl(pluginID string, instanceGen uint64, raw json.RawMessage, op string) (json.RawMessage, error) {
	var in pluginapi.AudioStreamIDRequest
	if err := json.Unmarshal(raw, &in); err != nil || !pluginapi.IsValidAudioStreamID(in.StreamID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid audio streamId")
	}
	entry, err := m.lookupOwned(pluginID, instanceGen, in.StreamID)
	if err != nil {
		return nil, err
	}
	if entry.player == nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "stream is not a playback stream")
	}
	switch op {
	case "eof":
		entry.player.EOF()
	case "pause":
		entry.player.Pause()
	case "resume":
		entry.player.Resume()
	}
	return json.Marshal(map[string]any{"ok": true})
}

func (m *AudioIOManager) handleCaptureStart(pluginID string, instanceGen uint64, raw json.RawMessage) (json.RawMessage, error) {
	var in pluginapi.AudioCaptureStartRequest
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid audio.io capture_start payload")
	}
	if err := in.Validate(); err != nil {
		return nil, err
	}
	if in.SampleRate == 0 {
		in.SampleRate = defaultCaptureRate
	}
	if in.Channels == 0 {
		in.Channels = 1
	}
	if in.FrameMs == 0 {
		in.FrameMs = defaultCaptureFrameMs
	}
	key := audioStreamKey{pluginID: pluginID, streamID: in.StreamID}
	entry := &audioStreamEntry{instanceGen: instanceGen}
	capHandle, err := m.backend.StartCapture(
		in,
		func(pcm16 []byte, sr, ch int, level, peak float64) {
			if len(pcm16) > pluginapi.MaxAudioIOChunkBytes {
				pcm16 = pcm16[:pluginapi.MaxAudioIOChunkBytes]
			}
			m.emitEvent(pluginID, instanceGen, pluginapi.AudioIOEvent{
				StreamID:    in.StreamID,
				Kind:        pluginapi.AudioIOEventCaptureChunk,
				PCM16Base64: base64.StdEncoding.EncodeToString(pcm16),
				SampleRate:  sr,
				Channels:    ch,
				Level:       clamp01(level),
				Peak:        clamp01(peak),
			})
		},
		func(endErr error) {
			m.removeEntryIfSame(key, entry)
			ev := pluginapi.AudioIOEvent{StreamID: in.StreamID, Kind: pluginapi.AudioIOEventCaptureEnded}
			if endErr != nil {
				ev.Kind = pluginapi.AudioIOEventCaptureError
				ev.Error = endErr.Error()
			}
			m.emitEvent(pluginID, instanceGen, ev)
		},
	)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "audio capture_start failed: "+err.Error())
	}
	entry.capturer = capHandle
	replaced, err := m.registerStream(key, entry)
	if err != nil {
		capHandle.Close()
		return nil, err
	}
	closeAudioEntry(replaced)
	return json.Marshal(map[string]any{"streamId": in.StreamID, "sampleRate": in.SampleRate, "channels": in.Channels})
}

func (m *AudioIOManager) handleStopStream(pluginID string, instanceGen uint64, raw json.RawMessage, wantPlayer bool) (json.RawMessage, error) {
	var in pluginapi.AudioStreamIDRequest
	if err := json.Unmarshal(raw, &in); err != nil || !pluginapi.IsValidAudioStreamID(in.StreamID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid audio streamId")
	}
	key := audioStreamKey{pluginID: pluginID, streamID: in.StreamID}
	m.mu.Lock()
	entry, ok := m.streams[key]
	if !ok || entry == nil {
		m.mu.Unlock()
		return json.Marshal(map[string]any{"stopped": false})
	}
	if instanceGen > 0 && entry.instanceGen > 0 && entry.instanceGen != instanceGen {
		m.mu.Unlock()
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "streamId belongs to another instance generation")
	}
	if wantPlayer && entry.player == nil {
		m.mu.Unlock()
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "stream is not a playback stream")
	}
	if !wantPlayer && entry.capturer == nil {
		m.mu.Unlock()
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "stream is not a capture stream")
	}
	delete(m.streams, key)
	m.decCountLocked(pluginID)
	m.mu.Unlock()
	closeAudioEntry(entry)
	return json.Marshal(map[string]any{"stopped": true})
}

func (m *AudioIOManager) registerStream(key audioStreamKey, entry *audioStreamEntry) (*audioStreamEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "audio.io manager closed")
	}
	var replaced *audioStreamEntry
	if existing, ok := m.streams[key]; ok {
		if existing.instanceGen != entry.instanceGen {
			return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "streamId owned by another instance generation")
		}
		replaced = existing
		delete(m.streams, key)
		m.decCountLocked(key.pluginID)
	}
	if len(m.streams) >= pluginapi.MaxAudioStreamsGlobal {
		return nil, pluginapi.NewError(pluginapi.CodeBusy, "global audio.io stream quota exceeded")
	}
	if m.countByPlugin[key.pluginID] >= pluginapi.MaxAudioStreamsPerPlugin {
		return nil, pluginapi.NewError(pluginapi.CodeBusy, "per-plugin audio.io stream quota exceeded")
	}
	m.streams[key] = entry
	m.countByPlugin[key.pluginID]++
	return replaced, nil
}

func (m *AudioIOManager) lookupOwned(pluginID string, instanceGen uint64, streamID string) (*audioStreamEntry, error) {
	key := audioStreamKey{pluginID: pluginID, streamID: streamID}
	m.mu.Lock()
	entry, ok := m.streams[key]
	m.mu.Unlock()
	if !ok || entry == nil {
		return nil, pluginapi.NewError(pluginapi.CodeNotFound, "audio stream not found")
	}
	if instanceGen > 0 && entry.instanceGen > 0 && entry.instanceGen != instanceGen {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "streamId belongs to another instance generation")
	}
	return entry, nil
}

func (m *AudioIOManager) removeEntryIfSame(key audioStreamKey, target *audioStreamEntry) {
	m.mu.Lock()
	if cur, ok := m.streams[key]; ok && cur == target {
		delete(m.streams, key)
		m.decCountLocked(key.pluginID)
	}
	m.mu.Unlock()
}

func (m *AudioIOManager) decCountLocked(pluginID string) {
	if n := m.countByPlugin[pluginID]; n > 1 {
		m.countByPlugin[pluginID] = n - 1
	} else {
		delete(m.countByPlugin, pluginID)
	}
}

func (m *AudioIOManager) emitEvent(pluginID string, instanceGen uint64, ev pluginapi.AudioIOEvent) {
	if m != nil && m.onEvent != nil {
		m.onEvent(pluginID, instanceGen, ev)
	}
}

// CloseInstance 在插件指定实例代际停止时原子关闭该代际名下全部音频流与麦克风采集。
func (m *AudioIOManager) CloseInstance(pluginID string, instanceGen uint64) {
	if m == nil || instanceGen == 0 {
		return
	}
	pid := strings.TrimSpace(pluginID)
	var victims []*audioStreamEntry
	m.mu.Lock()
	for k, e := range m.streams {
		if k.pluginID == pid && e.instanceGen == instanceGen {
			victims = append(victims, e)
			delete(m.streams, k)
			m.decCountLocked(k.pluginID)
		}
	}
	m.mu.Unlock()
	for _, e := range victims {
		closeAudioEntry(e)
	}
}

// ClosePlugin 在插件停用或卸载时原子关闭其全部音频播放与麦克风采集。
func (m *AudioIOManager) ClosePlugin(pluginID string) {
	if m == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	var victims []*audioStreamEntry
	m.mu.Lock()
	for k, e := range m.streams {
		if k.pluginID == pid {
			victims = append(victims, e)
			delete(m.streams, k)
		}
	}
	delete(m.countByPlugin, pid)
	m.mu.Unlock()
	for _, e := range victims {
		closeAudioEntry(e)
	}
}

// CloseAll 在宿主退出时原子回收全部活跃音频流与麦克风句柄。
func (m *AudioIOManager) CloseAll() {
	if m == nil {
		return
	}
	var victims []*audioStreamEntry
	m.mu.Lock()
	m.closed = true
	for k, e := range m.streams {
		victims = append(victims, e)
		delete(m.streams, k)
	}
	clear(m.countByPlugin)
	m.mu.Unlock()
	for _, e := range victims {
		closeAudioEntry(e)
	}
}

func closeAudioEntry(e *audioStreamEntry) {
	if e == nil {
		return
	}
	if e.player != nil {
		e.player.Close()
	}
	if e.capturer != nil {
		e.capturer.Close()
	}
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}
