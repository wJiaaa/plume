// audio_io_native.go 基于 MyGo audio 与 audiocapture 实现零 cgo 三端流式 PCM16 播放与麦克风实时采集驱动。
package capext

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/plugins/audiocapture"
	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	maxAudioPlayBufferBytes = 16 * 1024 * 1024
	captureEmitMs           = 60
	playbackProgressEmitMs  = 85
)

// nativeAudioIOBackend 基于 MyGo audio 与 audiocapture 实现零 cgo 三端流式播放与麦克风采集。
type nativeAudioIOBackend struct{}

func (nativeAudioIOBackend) OpenPlayer(req pluginapi.AudioPlayOpenRequest, onEnd func(error)) (AudioStreamPlayer, error) {
	dec := newPCM16StreamDecoder(req.SampleRate, req.Channels)
	player := audio.NewPlayer(dec)
	player.SetPreservesPitch(req.PreservesPitch)
	player.SetSpeed(req.Speed)
	player.SetVolume(req.Volume)
	sp := &mygoStreamPlayer{
		dec:     dec,
		player:  player,
		closeCh: make(chan struct{}),
	}
	player.OnEnd(func() {
		sp.stopProgress()
		if sp.isManualClosed() {
			return
		}
		if onEnd != nil {
			onEnd(player.Err())
		}
	})
	player.Play()
	return sp, nil
}

func (nativeAudioIOBackend) StartCapture(
	req pluginapi.AudioCaptureStartRequest,
	onChunk func(pcm16 []byte, sampleRate, channels int, level, peak float64),
	onEnd func(error),
) (AudioStreamCapturer, error) {
	opts := audiocapture.Options{
		Format:        audiocapture.Format{SampleRate: req.SampleRate, Channels: req.Channels},
		FrameDuration: time.Duration(req.FrameMs) * time.Millisecond,
		HighPass:      req.HighPass,
	}
	rec, err := audiocapture.Open(opts)
	if err != nil {
		return nil, err
	}
	if err := rec.Start(); err != nil {
		// 启动失败时回滚释放已打开的设备句柄，忽略清理期次生错误。
		_ = rec.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &mygoAudioCapturer{
		rec:    rec,
		cancel: cancel,
		done:   make(chan struct{}),
	}
	chunkBytes := max(320, req.SampleRate*req.Channels*2*captureEmitMs/1000)
	if chunkBytes%2 != 0 {
		chunkBytes++
	}
	go func() {
		defer close(c.done)
		r := rec.PCM16Reader(ctx)
		buf := make([]byte, chunkBytes)
		var endErr error
		for {
			n, rerr := io.ReadFull(r, buf)
			if n > 0 {
				even := n - (n % 2)
				if even > 0 && onChunk != nil {
					lvl := rec.Level()
					cp := make([]byte, even)
					copy(cp, buf[:even])
					onChunk(cp, req.SampleRate, req.Channels, float64(lvl.RMS), float64(lvl.Peak))
				}
			}
			if rerr != nil {
				if !errors.Is(rerr, io.EOF) && !errors.Is(rerr, io.ErrUnexpectedEOF) && ctx.Err() == nil {
					endErr = rerr
				}
				break
			}
		}
		c.mu.Lock()
		manual := c.manualClose
		c.mu.Unlock()
		if !manual && onEnd != nil {
			onEnd(endErr)
		}
	}()
	return c, nil
}

type mygoStreamPlayer struct {
	dec    *pcm16StreamDecoder
	player *audio.Player

	mu          sync.Mutex
	manualClose bool
	closeOnce   sync.Once
	stopProg    sync.Once
	closeCh     chan struct{}
}

func (p *mygoStreamPlayer) stopProgress() {
	p.stopProg.Do(func() {
		if p.closeCh != nil {
			close(p.closeCh)
		}
	})
}

// StartProgress 启动受控定时协程，以扬声器真实听觉进度 Position() 与实时 PCM 响度推送播放进度；
// 暂停期间位置未推进时不重复发射事件，播完或关闭立即退出零协程泄漏。
func (p *mygoStreamPlayer) StartProgress(onProgress func(positionMs int64, level float64)) {
	if onProgress == nil || p.closeCh == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(playbackProgressEmitMs * time.Millisecond)
		defer ticker.Stop()
		var lastPos int64 = -1
		var lastLvl float64 = -1
		for {
			select {
			case <-p.closeCh:
				return
			case <-ticker.C:
				if !p.player.Playing() {
					continue
				}
				posMs := p.player.Position().Milliseconds()
				if posMs < 0 {
					posMs = 0
				}
				lvl := p.dec.currentLevel()
				if posMs == lastPos && math.Abs(lvl-lastLvl) < 0.04 {
					continue
				}
				lastPos = posMs
				lastLvl = lvl
				onProgress(posMs, lvl)
			}
		}
	}()
}

func (p *mygoStreamPlayer) isManualClosed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.manualClose
}

func (p *mygoStreamPlayer) WritePCM16(ctx context.Context, pcm []byte) error {
	return p.dec.Write(ctx, pcm)
}

func (p *mygoStreamPlayer) EOF() {
	p.dec.MarkEOF()
}

func (p *mygoStreamPlayer) Pause() {
	p.player.Pause()
}

func (p *mygoStreamPlayer) Resume() {
	p.player.Play()
}

func (p *mygoStreamPlayer) Close() {
	p.closeOnce.Do(func() {
		p.stopProgress()
		p.mu.Lock()
		p.manualClose = true
		p.mu.Unlock()
		p.dec.Close()
		p.player.Stop()
		p.player.Close()
	})
}

type mygoAudioCapturer struct {
	rec         *audiocapture.Recorder
	cancel      context.CancelFunc
	done        chan struct{}
	mu          sync.Mutex
	manualClose bool
	closeOnce   sync.Once
}

func (c *mygoAudioCapturer) Close() {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.manualClose = true
		c.mu.Unlock()
		c.cancel()
		// 关闭阶段主动停止采集并等待读协程退出，忽略底层驱动重复停止/关闭错误。
		_ = c.rec.Stop()
		<-c.done
		_ = c.rec.Close()
	})
}

// pcm16StreamDecoder 实现 audio.Decoder，将插件实时喂入的 16-bit 小端 PCM 字节零等待送入 MyGo 混音器，
// 同时无锁采样实时输出帧 RMS 响度供朗读视觉呼吸同步。
type pcm16StreamDecoder struct {
	sampleRate int
	channels   int
	levelBits  atomic.Uint64

	mu     sync.Mutex
	cond   *sync.Cond
	buf    []byte
	eof    bool
	closed bool
}

func (d *pcm16StreamDecoder) currentLevel() float64 {
	return math.Float64frombits(d.levelBits.Load())
}

func newPCM16StreamDecoder(sampleRate, channels int) *pcm16StreamDecoder {
	d := &pcm16StreamDecoder{sampleRate: sampleRate, channels: channels}
	d.cond = sync.NewCond(&d.mu)
	return d
}

func (d *pcm16StreamDecoder) SampleRate() int         { return d.sampleRate }
func (d *pcm16StreamDecoder) Channels() int           { return d.channels }
func (d *pcm16StreamDecoder) Len() int64              { return -1 }
func (d *pcm16StreamDecoder) SetPosition(int64) error { return nil }

func (d *pcm16StreamDecoder) Write(ctx context.Context, pcm []byte) error {
	if len(pcm) == 0 {
		return nil
	}
	stopWake := context.AfterFunc(ctx, func() {
		d.mu.Lock()
		d.cond.Broadcast()
		d.mu.Unlock()
	})
	defer stopWake()

	d.mu.Lock()
	defer d.mu.Unlock()
	for len(d.buf)+len(pcm) > maxAudioPlayBufferBytes && !d.closed && !d.eof && ctx.Err() == nil {
		d.cond.Wait()
	}
	if d.closed || d.eof {
		return errors.New("audio playback stream closed")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	d.buf = append(d.buf, pcm...)
	d.cond.Broadcast()
	return nil
}

func (d *pcm16StreamDecoder) MarkEOF() {
	d.mu.Lock()
	d.eof = true
	d.cond.Broadcast()
	d.mu.Unlock()
}

func (d *pcm16StreamDecoder) Close() {
	d.mu.Lock()
	d.closed = true
	d.buf = nil
	d.cond.Broadcast()
	d.mu.Unlock()
}

func (d *pcm16StreamDecoder) Read(dst []float32) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	frameBytes := d.channels * 2
	d.mu.Lock()
	for len(d.buf) < frameBytes && !d.eof && !d.closed {
		d.cond.Wait()
	}
	if d.closed {
		d.mu.Unlock()
		return 0, io.EOF
	}
	availFrames := len(d.buf) / frameBytes
	if availFrames == 0 {
		d.mu.Unlock()
		return 0, io.EOF
	}
	wantFrames := min(availFrames, len(dst)/d.channels)
	takeBytes := wantFrames * frameBytes
	raw := make([]byte, takeBytes)
	copy(raw, d.buf[:takeBytes])
	// 前移未消费尾字节并复用底层容量，保持低分配稳态。
	remaining := copy(d.buf, d.buf[takeBytes:])
	d.buf = d.buf[:remaining]
	d.cond.Broadcast()
	d.mu.Unlock()

	samples := wantFrames * d.channels
	var sumSq float64
	for i := 0; i < samples; i++ {
		v := int16(binary.LittleEndian.Uint16(raw[i*2 : i*2+2]))
		f := float32(v) / 32768.0
		dst[i] = f
		sumSq += float64(f) * float64(f)
	}
	if samples > 0 {
		// 对人声常见 RMS（0.02..0.30）做柔和压扩映射到 [0..1]，直观反映语气强弱与重音起伏。
		rms := math.Sqrt(sumSq / float64(samples))
		energy := math.Pow(min(1.0, rms*4.2), 0.72)
		d.levelBits.Store(math.Float64bits(energy))
	}
	return samples, nil
}
