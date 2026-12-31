package bridge

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"

	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
)

func TestAlertSoundSynthesisBoundsAndDistinction(t *testing.T) {
	doneSamples := synthesizeAlertSamples(alertDoneNotes, 0.22)
	approvalSamples := synthesizeAlertSamples(alertApprovalNotes, 0.24)

	check := func(name string, samples []float32, wantPeak float32) {
		t.Helper()
		if len(samples) < alertSoundSampleRate/5 {
			t.Fatalf("%s 采样长度过短: %d", name, len(samples))
		}
		var peak float32
		for i, v := range samples {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Fatalf("%s 第 %d 帧出现非法浮点值: %v", name, i, v)
			}
			av := float32(math.Abs(float64(v)))
			if av > peak {
				peak = av
			}
		}
		if math.Abs(float64(peak-wantPeak)) > 0.01 {
			t.Fatalf("%s 峰值幅值异常: got=%v want=%v", name, peak, wantPeak)
		}
		if math.Abs(float64(samples[0])) > 1e-6 {
			t.Fatalf("%s 首帧应从 0 起音防爆音，got=%v", name, samples[0])
		}
		last := samples[len(samples)-1]
		if math.Abs(float64(last)) > 1e-3 {
			t.Fatalf("%s 尾帧应平滑衰减至近零防爆音，got=%v", name, last)
		}
		snd := audio.NewSound(alertSoundSampleRate, 1, samples)
		if d := snd.Duration(); d < 250*time.Millisecond || d > time.Second {
			t.Fatalf("%s 时长超出轻提示音预期区间: %v", name, d)
		}
	}

	check("done", doneSamples, 0.22)
	check("approval", approvalSamples, 0.24)
	if len(doneSamples) == len(approvalSamples) {
		t.Fatalf("完成与审批提示音应具备可区分时长: done=%d approval=%d", len(doneSamples), len(approvalSamples))
	}
}

func TestAlertSoundFocusPreferenceAndCooldownGating(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	var played []state.AlertSoundKind

	mainFocused := false
	popoutFocused := false
	a := &state.App{
		Prefs: prefs.NewStore(prefs.DefaultPreferences()),
		Host: state.HostBridgeState{
			IsWindowFocused: func() bool { return mainFocused },
		},
	}
	h := &Host{
		HasFocusedPopoutWindow: func() bool { return popoutFocused },
	}
	b := NewDesktopBridge(nil, a, h)
	b.alertSound.nowFn = func() time.Time { return now }
	b.alertSound.playFn = func(kind state.AlertSoundKind) {
		played = append(played, kind)
	}
	b.bindAlertSound(a, h)

	// 1. 默认关闭时不播放后台提示音。
	a.Host.PlayAlertSound(state.AlertSoundDone)
	a.Host.PlayAlertSound(state.AlertSoundApproval)
	if len(played) != 0 {
		t.Fatalf("默认关闭时不应播放提示音: %v", played)
	}

	// 2. 开启开关后，主窗或弹出窗任一聚焦均静音；全部失焦后才播放。
	a.Prefs.SetNotificationSound(true)
	mainFocused = true
	a.Host.PlayAlertSound(state.AlertSoundDone)
	mainFocused = false
	popoutFocused = true
	a.Host.PlayAlertSound(state.AlertSoundApproval)
	if len(played) != 0 {
		t.Fatalf("任意 Plume 窗口聚焦时不应播放后台提示音: %v", played)
	}

	popoutFocused = false
	a.Host.PlayAlertSound(state.AlertSoundDone)
	if len(played) != 1 || played[0] != state.AlertSoundDone {
		t.Fatalf("全部失焦后应播放完成提示音: %v", played)
	}

	// 3. 冷却窗口内连发被抑制，超过冷却窗口后恢复播放。
	now = now.Add(200 * time.Millisecond)
	a.Host.PlayAlertSound(state.AlertSoundApproval)
	if len(played) != 1 {
		t.Fatalf("冷却期内不应重复播放: %v", played)
	}
	now = now.Add(400 * time.Millisecond)
	a.Host.PlayAlertSound(state.AlertSoundApproval)
	if len(played) != 2 || played[1] != state.AlertSoundApproval {
		t.Fatalf("冷却期结束后应播放待审批提示音: %v", played)
	}

	// 4. 试听提示音即使在主窗聚焦状态下也允许立即播放，且时钟回拨不会永久锁死播放。
	mainFocused = true
	now = now.Add(-5 * time.Second)
	a.Host.PlayAlertSound(state.AlertSoundPreview)
	if len(played) != 3 || played[2] != state.AlertSoundPreview {
		t.Fatalf("设置试听在主窗聚焦或时钟回拨时仍应正常播放: %v", played)
	}
}
