// audio_io_test.go 验证 audio.io 网关的流式播放/暂停/续播/自然结束事件、麦克风采集推送、代际隔离与崩溃自动回收。
package capext

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/plugin/host/capgate"
)

type fakeAudioPlayer struct {
	mu      sync.Mutex
	written int
	paused  bool
	eof     bool
	closed  atomic.Bool
	onEnd   func(error)
}

func (f *fakeAudioPlayer) WritePCM16(_ context.Context, pcm []byte) error {
	f.mu.Lock()
	f.written += len(pcm)
	f.mu.Unlock()
	return nil
}
func (f *fakeAudioPlayer) EOF() {
	f.mu.Lock()
	f.eof = true
	cb := f.onEnd
	f.mu.Unlock()
	if cb != nil {
		cb(nil)
	}
}
func (f *fakeAudioPlayer) Pause()  { f.mu.Lock(); f.paused = true; f.mu.Unlock() }
func (f *fakeAudioPlayer) Resume() { f.mu.Lock(); f.paused = false; f.mu.Unlock() }
func (f *fakeAudioPlayer) Close()  { f.closed.Store(true) }

type fakeAudioCapturer struct {
	closed atomic.Bool
}

func (f *fakeAudioCapturer) Close() { f.closed.Store(true) }

type fakeAudioBackend struct {
	mu           sync.Mutex
	lastPlayer   *fakeAudioPlayer
	lastCapturer *fakeAudioCapturer
	emitChunk    func(pcm16 []byte, sr, ch int, level, peak float64)
}

func (b *fakeAudioBackend) OpenPlayer(_ pluginapi.AudioPlayOpenRequest, onEnd func(error)) (AudioStreamPlayer, error) {
	p := &fakeAudioPlayer{onEnd: onEnd}
	b.mu.Lock()
	b.lastPlayer = p
	b.mu.Unlock()
	return p, nil
}

func (b *fakeAudioBackend) StartCapture(
	_ pluginapi.AudioCaptureStartRequest,
	onChunk func(pcm16 []byte, sr, ch int, level, peak float64),
	_ func(error),
) (AudioStreamCapturer, error) {
	c := &fakeAudioCapturer{}
	b.mu.Lock()
	b.lastCapturer = c
	b.emitChunk = onChunk
	b.mu.Unlock()
	return c, nil
}

func TestAudioIOManagerPlayCaptureAndInstanceIsolation(t *testing.T) {
	be := &fakeAudioBackend{}
	var evMu sync.Mutex
	var events []pluginapi.AudioIOEvent
	mgr := NewAudioIOManager(AudioIOConfig{
		Backend: be,
		OnInstanceEvent: func(_ string, _ uint64, ev pluginapi.AudioIOEvent) {
			evMu.Lock()
			events = append(events, ev)
			evMu.Unlock()
		},
	})
	defer mgr.CloseAll()

	caller := capgate.CallerIdentity{PluginID: "com.example.voice", InstanceGen: 1}
	call := func(action string, body any) error {
		raw, _ := json.Marshal(body)
		_, err := mgr.HandleCapability(context.Background(), capgate.Request{
			Caller: caller, Capability: pluginapi.CapAudioIO, Action: action, Payload: raw,
		})
		return err
	}

	if err := call("play_open", pluginapi.AudioPlayOpenRequest{StreamID: "tts-1", SampleRate: 48000, Channels: 1, Speed: 1.0, PreservesPitch: true}); err != nil {
		t.Fatalf("play_open failed: %v", err)
	}
	if err := call("play_write", pluginapi.AudioPlayWriteRequest{StreamID: "tts-1", PCM16Base64: base64.StdEncoding.EncodeToString(make([]byte, 320))}); err != nil {
		t.Fatalf("play_write failed: %v", err)
	}
	if err := call("play_pause", pluginapi.AudioStreamIDRequest{StreamID: "tts-1"}); err != nil {
		t.Fatalf("play_pause failed: %v", err)
	}
	if err := call("play_resume", pluginapi.AudioStreamIDRequest{StreamID: "tts-1"}); err != nil {
		t.Fatalf("play_resume failed: %v", err)
	}
	// 跨代际访问必须被拒绝。
	staleCaller := capgate.CallerIdentity{PluginID: "com.example.voice", InstanceGen: 2}
	rawStop, _ := json.Marshal(pluginapi.AudioStreamIDRequest{StreamID: "tts-1"})
	if _, err := mgr.HandleCapability(context.Background(), capgate.Request{
		Caller: staleCaller, Capability: pluginapi.CapAudioIO, Action: "play_stop", Payload: rawStop,
	}); err == nil {
		t.Fatal("stale instanceGen stop must fail")
	}

	// 自然播完后触发 ended 事件并清理条目。
	if err := call("play_eof", pluginapi.AudioStreamIDRequest{StreamID: "tts-1"}); err != nil {
		t.Fatalf("play_eof failed: %v", err)
	}
	evMu.Lock()
	if len(events) != 1 || events[0].Kind != pluginapi.AudioIOEventEnded || events[0].StreamID != "tts-1" {
		t.Fatalf("expected ended event, got %+v", events)
	}
	evMu.Unlock()

	// 麦克风采集与实时电平推送 + 实例停止原子回收。
	if err := call("capture_start", pluginapi.AudioCaptureStartRequest{StreamID: "stt-1", SampleRate: 16000, Channels: 1, HighPass: true}); err != nil {
		t.Fatalf("capture_start failed: %v", err)
	}
	be.mu.Lock()
	emit := be.emitChunk
	capHandle := be.lastCapturer
	be.mu.Unlock()
	emit([]byte{1, 2, 3, 4}, 16000, 1, 0.42, 0.88)

	evMu.Lock()
	if len(events) != 2 || events[1].Kind != pluginapi.AudioIOEventCaptureChunk || events[1].Level != 0.42 {
		t.Fatalf("expected capture_chunk event, got %+v", events)
	}
	evMu.Unlock()

	mgr.CloseInstance("com.example.voice", 1)
	if !capHandle.closed.Load() {
		t.Fatal("CloseInstance must close active microphone capture handle")
	}
}
