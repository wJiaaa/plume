// effort_switch_motion_test.go 验证推理强度按钮在切换会话时单帧静默到位，同会话内手动换档仍保留翻落动效。
package running_test

import (
	"bytes"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chatrun "plume/internal/app/chat/running"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func TestThinkingTriggerSessionSwitchUpdatesInstantlyWithoutRoll(t *testing.T) {
	a := &state.App{
		Models: []state.ComposerModel{
			{
				Id:               "openai/gpt-6-astra",
				ProviderID:       "openai",
				Provider:         "OpenAI",
				ModelID:          "gpt-6-astra",
				Name:             "gpt-6-astra",
				SupportsThinking: true,
			},
		},
		Sessions: []session.Summary{
			{ID: "s-low", Model: "openai/gpt-6-astra", ThinkingEffort: string(llm.ThinkingLow)},
			{ID: "s-high", Model: "openai/gpt-6-astra", ThinkingEffort: string(llm.ThinkingHigh)},
		},
		CurrentID: "s-low",
		ModelIdx:  0,
	}
	a.Prefs.ReduceMotion = "off"
	a.EnsurePanes()
	a.Composer.Panes.Primary.SessionID = "s-low"

	tester := ui.NewTester(func() {
		p := theme.Compute(false, s.Hex("#339cff"), 0.5)
		p.Reduced = a.ReduceMotion()
		theme.ApplyContextWithFont(p, "")
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Align(s.Center)).Children(func() {
			chatrun.BuildThinkingTriggerFor(a, &chatrun.Host{}, false, a.Composer.Panes.Primary)
		})
	}, 320, 100)

	tester.Frame()
	tester.Advance(300 * time.Millisecond)
	tester.Frame()
	lowTexts := tester.Texts()
	if len(lowTexts) < 2 {
		t.Fatalf("初始渲染未产生按钮标签与可见推理强度文案，texts=%q", lowTexts)
	}
	lowLabel := lowTexts[len(lowTexts)-1]

	// 1. 切换到不同思考档位的另一会话：当帧应直接显示新档位并像素一步落定，不播放退场与翻落。
	a.CurrentID = "s-high"
	a.Composer.Panes.Primary.SessionID = "s-high"
	chatmodelmenu.SyncSessionModelAndEffortOnSwitch(a, nil)
	tester.Frame()

	highTexts := tester.Texts()
	if len(highTexts) < 2 {
		t.Fatalf("切换会话当帧推理强度文字应立即显示（不应被 AfterExits 延后隐藏），texts=%q", highTexts)
	}
	highLabel := highTexts[len(highTexts)-1]
	if highLabel == lowLabel {
		t.Fatalf("切换会话当帧推理强度应已切换为新会话档位，仍为 %q，texts=%q", lowLabel, highTexts)
	}
	switchPix0 := append([]byte(nil), tester.Image().Pix...)
	tester.Advance(35 * time.Millisecond)
	tester.Frame()
	switchPix35 := append([]byte(nil), tester.Image().Pix...)
	tester.Advance(100 * time.Millisecond)
	tester.Frame()
	switchPix135 := append([]byte(nil), tester.Image().Pix...)
	tester.Advance(140 * time.Millisecond)
	tester.Frame()
	switchPixEnd := tester.Image().Pix
	// #018 C2：跨会话切换不同推理强度执行 110ms 轻量淡入，无退场叠字与翻落，135ms 后完全收敛。
	if bytes.Equal(switchPix0, switchPix35) {
		t.Fatal("跨会话切换不同推理强度时应播放 110ms 轻量淡切过渡")
	}
	if !bytes.Equal(switchPix135, switchPixEnd) {
		t.Fatal("跨会话推理强度淡切在 135ms 后应已完全收敛，不得残留多余动画")
	}

	// 2. 同会话内手动调整推理强度：仍应保留先退后进的 VerticalRollTransition。
	// MyGo 1.0 下 AfterExits 节点当帧即占布局位置进入 Texts()，但像素在旧项 75ms 退场期间保持 unseen，之后再滑入落定。
	hasExact := func(texts []string, want string) bool {
		for _, s := range texts {
			if s == want {
				return true
			}
		}
		return false
	}
	chatmodelmenu.ChooseThinkingEffortForPane(a, nil, a.Composer.Panes.Primary, llm.ThinkingLow)
	tester.Frame()
	tester.Advance(35 * time.Millisecond)
	tester.Frame()
	manualPix35 := append([]byte(nil), tester.Image().Pix...)
	tester.Advance(80 * time.Millisecond)
	tester.Frame()
	manualPix115 := append([]byte(nil), tester.Image().Pix...)
	tester.Advance(180 * time.Millisecond)
	tester.Frame()
	manualPixEnd := tester.Image().Pix
	if !hasExact(tester.Texts(), lowLabel) {
		t.Fatalf("同会话手动切换推理强度落定后应显示 %q，texts=%q", lowLabel, tester.Texts())
	}
	if bytes.Equal(manualPix35, manualPixEnd) || bytes.Equal(manualPix115, manualPixEnd) {
		t.Fatal("同会话手动切换推理强度应保留先退后进的 VerticalRollTransition 像素过渡，而非单帧瞬切")
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}
