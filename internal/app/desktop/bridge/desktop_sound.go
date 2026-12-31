// desktop_sound.go 基于 mygo/audio 惰性合成并播放后台完成与待审批轻提示音，负责窗口失焦门控与防连发冷却。
package bridge

import (
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/audio"

	"plume/internal/app/state"
)

const (
	// 与 mygo/audio 默认输出采样率一致，避免播放短提示音时额外重采样。
	alertSoundSampleRate    = 48000
	alertAttackSec          = 0.008
	alertTailFadeSec        = 0.020
	alertBackgroundCooldown = 500 * time.Millisecond
	alertPreviewCooldown    = 200 * time.Millisecond
	alertNeverPlayed        = int64(math.MinInt64)
)

type alertToneNote struct {
	freqHz   float64
	startSec float64
	durSec   float64
	decaySec float64
	weight   float64
}

var (
	// 轮次完成：柔和纯五度双音（E5 → B5），沉稳收束、不刺耳。
	alertDoneNotes = []alertToneNote{
		{freqHz: 659.25, startSec: 0.000, durSec: 0.220, decaySec: 0.065, weight: 0.85},
		{freqHz: 987.77, startSec: 0.075, durSec: 0.265, decaySec: 0.095, weight: 1.00},
	}
	// 等待审批/人工确认：轻柔上行三音（F#5 → A5 → D6），与完成音清晰区分且保持克制音量。
	alertApprovalNotes = []alertToneNote{
		{freqHz: 739.99, startSec: 0.000, durSec: 0.200, decaySec: 0.060, weight: 0.80},
		{freqHz: 880.00, startSec: 0.085, durSec: 0.200, decaySec: 0.060, weight: 0.90},
		{freqHz: 1174.66, startSec: 0.170, durSec: 0.270, decaySec: 0.105, weight: 1.00},
	}

	alertSoundsOnce sync.Once
	alertDoneSound  *audio.Sound
	alertApproveSnd *audio.Sound
)

func ensureAlertSounds() {
	alertSoundsOnce.Do(func() {
		alertDoneSound = audio.NewSound(alertSoundSampleRate, 1, synthesizeAlertSamples(alertDoneNotes, 0.22))
		alertApproveSnd = audio.NewSound(alertSoundSampleRate, 1, synthesizeAlertSamples(alertApprovalNotes, 0.24))
	})
}

// synthesizeAlertSamples 在内存生成单声道柔和谐波包络提示音采样，首尾使用余弦过渡确保零爆音。
func synthesizeAlertSamples(notes []alertToneNote, targetGain float64) []float32 {
	var totalSec float64
	for _, n := range notes {
		if end := n.startSec + n.durSec; end > totalSec {
			totalSec = end
		}
	}
	totalFrames := int(math.Ceil(totalSec * alertSoundSampleRate))
	if totalFrames <= 0 {
		return nil
	}
	mix := make([]float64, totalFrames)
	for _, note := range notes {
		startIdx := max(0, int(math.Round(note.startSec*alertSoundSampleRate)))
		endIdx := min(totalFrames, int(math.Round((note.startSec+note.durSec)*alertSoundSampleRate)))
		for i := startIdx; i < endIdx; i++ {
			t := float64(i-startIdx) / alertSoundSampleRate
			env := noteEnvelope(t, note.durSec)
			decayT := max(0.0, t-alertAttackSec)
			h1 := math.Sin(2*math.Pi*note.freqHz*t) * math.Exp(-decayT/note.decaySec)
			h2 := 0.20 * math.Sin(4*math.Pi*note.freqHz*t) * math.Exp(-decayT/(note.decaySec*0.45))
			h3 := 0.05 * math.Sin(6*math.Pi*note.freqHz*t) * math.Exp(-decayT/(note.decaySec*0.20))
			mix[i] += note.weight * env * (h1 + h2 + h3)
		}
	}
	var peak float64
	for _, v := range mix {
		if a := math.Abs(v); a > peak {
			peak = a
		}
	}
	scale := 0.0
	if peak > 0 && targetGain > 0 {
		scale = min(targetGain, 1.0) / peak
	}
	out := make([]float32, totalFrames)
	for i, v := range mix {
		out[i] = float32(v * scale)
	}
	return out
}

func noteEnvelope(t, durSec float64) float64 {
	env := 1.0
	if t < alertAttackSec {
		env *= 0.5 * (1 - math.Cos(math.Pi*t/alertAttackSec))
	}
	fadeStart := durSec - alertTailFadeSec
	if fadeStart < 0 {
		fadeStart = 0
	}
	if t > fadeStart && durSec > fadeStart {
		u := min(1.0, (t-fadeStart)/(durSec-fadeStart))
		env *= 0.5 * (1 + math.Cos(math.Pi*u))
	}
	return env
}

func playSynthesizedAlertSound(kind state.AlertSoundKind) {
	ensureAlertSounds()
	switch kind {
	case state.AlertSoundApproval:
		if alertApproveSnd != nil {
			alertApproveSnd.Play()
		}
	default:
		if alertDoneSound != nil {
			alertDoneSound.Play()
		}
	}
}

// alertSoundPlayer 无锁协调轻提示音的防连发冷却与实际音频播放（允许单测注入 playFn/nowFn 避免触发本机扬声器）。
type alertSoundPlayer struct {
	lastPlayedUnixNano atomic.Int64
	playFn             func(state.AlertSoundKind)
	nowFn              func() time.Time
}

func newAlertSoundPlayer() *alertSoundPlayer {
	p := &alertSoundPlayer{
		playFn: playSynthesizedAlertSound,
		nowFn:  time.Now,
	}
	p.lastPlayedUnixNano.Store(alertNeverPlayed)
	return p
}

func (p *alertSoundPlayer) tryAcquireSlot(cooldown time.Duration) bool {
	now := p.nowFn().UnixNano()
	for {
		prev := p.lastPlayedUnixNano.Load()
		if prev != alertNeverPlayed && now >= prev && now-prev < cooldown.Nanoseconds() {
			return false
		}
		if p.lastPlayedUnixNano.CompareAndSwap(prev, now) {
			return true
		}
	}
}

func (p *alertSoundPlayer) play(kind state.AlertSoundKind, cooldown time.Duration) bool {
	if p == nil || p.playFn == nil {
		return false
	}
	if !p.tryAcquireSlot(cooldown) {
		return false
	}
	p.playFn(kind)
	return true
}

func isAnyPlumeWindowFocused(a *state.App, host *Host) bool {
	if a != nil && a.Host.IsWindowFocused != nil && a.Host.IsWindowFocused() {
		return true
	}
	return callBool(host.HasFocusedPopoutWindow)
}

// bindAlertSound 挂载后台轻提示音宿主回调：常规事件仅在开启偏好且全部 Plume 窗口均失焦时播放，设置试听立即播放。
func (b *DesktopBridge) bindAlertSound(a *state.App, host *Host) {
	if b == nil || a == nil {
		return
	}
	if b.alertSound == nil {
		b.alertSound = newAlertSoundPlayer()
	}
	a.Host.PlayAlertSound = func(kind state.AlertSoundKind) {
		if kind == state.AlertSoundPreview {
			b.alertSound.play(kind, alertPreviewCooldown)
			return
		}
		if !a.Prefs.NotificationSoundEnabled() || isAnyPlumeWindowFocused(a, host) {
			return
		}
		b.alertSound.play(kind, alertBackgroundCooldown)
	}
}
