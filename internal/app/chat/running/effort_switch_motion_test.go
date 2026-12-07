// effort_switch_motion_test.go 验证推理强度按钮在切换会话时单帧静默到位，同会话内手动换档仍保留翻落动效。
package running_test

import (
	"testing"
	"time"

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

	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(false, ui.Hex("#339cff"), 0.5)
		p.Reduced = a.ReduceMotion(c)
		theme.ApplyContextWithFont(c, p, "")
		ui.Row(c).Fill().Padding(16).AlignItems(ui.Center).Children(func() {
			chatrun.BuildThinkingTriggerFor(a, &chatrun.Host{}, c, p, false, a.Composer.Panes.Primary)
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

	// 1. 切换到不同思考档位的另一会话：当帧应直接显示新档位，不应因旧项 Exit + AfterExits 而短暂消失。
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

	// 2. 同会话内手动调整推理强度：仍应保留先退后进的 VerticalRollTransition（+35ms 时新项受 AfterExits 暂未显现，落定后显示低档）。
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
	if hasExact(tester.Texts(), lowLabel) {
		t.Fatalf("同会话手动切换推理强度 +35ms 时新档位 %q 应由 AfterExits 延后入场，texts=%q", lowLabel, tester.Texts())
	}
	tester.Advance(240 * time.Millisecond)
	tester.Frame()
	if !hasExact(tester.Texts(), lowLabel) {
		t.Fatalf("同会话手动切换推理强度落定后应显示 %q，texts=%q", lowLabel, tester.Texts())
	}
}
