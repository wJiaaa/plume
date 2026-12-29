// effort_test.go 验证共享 modelpicker 的内联 4 格信号柱、底部 25×3 点阵滑杆、键盘左右切档及非推理模型自动折叠。
package modelpicker

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

func TestModelPickerIntegratedEffortTriggerSliderAndKeyboardStep(t *testing.T) {
	opts := []kit.ModelPickerOption{
		{ID: "anthropic/claude-opus", ModelID: "claude-opus-4-7", Name: "Claude Opus 4.7", Provider: "Anthropic", Window: "1M"},
		{ID: "openai/gpt-4o", ModelID: "gpt-4o", Name: "GPT-4o", Provider: "OpenAI", Window: "128K"},
	}
	selectedModel := ui.NewSignal("anthropic/claude-opus")
	selectedEffort := ui.NewSignal("medium")

	effortSpec := &EffortSpec{
		Options: func() []EffortOption {
			if selectedModel.Get() == "openai/gpt-4o" {
				return nil
			}
			return []EffortOption{
				{ID: "low", Label: func() string { return "低" }},
				{ID: "medium", Label: func() string { return "中" }},
				{ID: "high", Label: func() string { return "高" }},
				{ID: "max", Label: func() string { return "最高" }},
			}
		},
		SelectedID: selectedEffort.Get,
		OnSelect: func(id string) {
			selectedEffort.Set(id)
		},
	}

	st := &State{}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	palSig := ui.NewSignal(p)

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Row().Style(s.Width(s.Fill), s.Padding(20), s.Justify(s.End)).Children(func() {
			BuildCompactTrigger(st, TriggerSpec{
				Key:        "mp-eff-trig",
				SelectedID: selectedModel.Get,
				Options:    func() []kit.ModelPickerOption { return opts },
				Effort:     effortSpec,
				Width:      220,
			})
		})
		BuildPopover(st, Spec{
			Key:        "mp-eff-pop",
			SelectedID: selectedModel.Get,
			Options:    func() []kit.ModelPickerOption { return opts },
			Effort:     effortSpec,
			Reduced:    true,
			OnSelect: func(modelID string) {
				selectedModel.Set(modelID)
			},
		})
	}, 520, 480)
	defer tt.Close()

	tt.Frame()
	if !slices.Contains(tt.Texts(), "中") {
		t.Fatalf("合体触发器应内联展示当前档位「中」，texts=%q", tt.Texts())
	}
	if slices.Contains(tt.Texts(), "·") {
		t.Fatalf("共享模型触发器的模型名与推理强度之间不应渲染中点分隔符，texts=%q", tt.Texts())
	}
	if err := tt.Click("Claude Opus 4.7"); err != nil {
		t.Fatalf("点击合体触发器失败：%v", err)
	}
	tt.Frame()
	for _, want := range []string{"推理强度", "低", "中", "高", "最高"} {
		if !slices.Contains(tt.Texts(), want) {
			t.Fatalf("弹层底部缺少 %q，texts=%q", want, tt.Texts())
		}
	}

	// 直点刻度「高」：更新档位且保持弹层展开。
	if err := tt.Click("高"); err != nil {
		t.Fatalf("直点刻度「高」失败：%v", err)
	}
	tt.Frame()
	if !st.IsOpen() || selectedEffort.Peek() != "high" {
		t.Fatalf("切档后弹层应保持打开且 effort=high：open=%v eff=%q", st.IsOpen(), selectedEffort.Peek())
	}

	// 键盘右方向键升至「最高」。
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if selectedEffort.Peek() != "max" {
		t.Fatalf("按右方向键后应升至 max，got=%q", selectedEffort.Peek())
	}

	// 切换到无推理能力的 GPT-4o：弹层关闭，触发器隐藏推理档位，重开后底栏零占位折叠。
	if err := tt.Click("GPT-4o"); err != nil {
		t.Fatalf("切换 GPT-4o 失败：%v", err)
	}
	tt.Frame()
	if st.IsOpen() {
		t.Fatal("选择模型后弹层应关闭")
	}
	if slices.Contains(tt.Texts(), "最高") {
		t.Fatalf("无推理能力模型触发器不应继续显示推理档位，texts=%q", tt.Texts())
	}
	st.SetOpen(true)
	tt.Frame()
	if _, ok := tt.Find("调整推理强度"); ok {
		t.Fatalf("无推理能力模型弹层不应渲染底部滑杆，texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestBuildTriggerHugsShortLabelAndCapsAtMaxWidth(t *testing.T) {
	opts := []kit.ModelPickerOption{
		{ID: "openai/short", ModelID: "gpt-6.2-sol", Name: "gpt-6.2-sol", Provider: "OpenAI"},
		{ID: "custom/long", ModelID: "deepseek-v4.1-flash", Name: "deepseek-v4.1-flash · routing group · extra-long-endpoint", Provider: "Custom"},
	}
	selectedModel := ui.NewSignal("openai/short")
	effortSpec := &EffortSpec{
		Options: func() []EffortOption {
			return []EffortOption{
				{ID: "medium", Label: func() string { return "中" }},
				{ID: "high", Label: func() string { return "高" }},
			}
		},
		SelectedID: func() string { return "high" },
	}
	st := &State{}
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	p.Reduced = true
	palSig := ui.NewSignal(p)

	var trigSize ui.Reader[ui.Size]
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Row().Style(s.Width(s.Fill), s.Padding(20), s.Justify(s.End)).Children(func() {
			trig := BuildTrigger(st, TriggerSpec{
				Key:        "mp-hug-trig",
				SelectedID: selectedModel.Get,
				Options:    func() []kit.ModelPickerOption { return opts },
				Effort:     effortSpec,
				Width:      280,
			})
			trigSize = trig.Size()
		})
	}, 520, 160)
	defer tt.Close()

	tt.Frame()
	shortW := ui.Untrack(trigSize.Get).Width
	if shortW <= 0 || shortW >= 230 {
		t.Fatalf("短模型名应按内容自适应紧凑包裹而非强行撑满 280px，got width=%.1f", shortW)
	}

	selectedModel.Set("custom/long")
	tt.Frame()
	longW := ui.Untrack(trigSize.Get).Width
	if longW <= shortW || longW > 280.5 {
		t.Fatalf("长模型名应增长并严格受 MaxWidth=280 约束，short=%.1f long=%.1f", shortW, longW)
	}
	assertCleanReactive(t, tt)
}
