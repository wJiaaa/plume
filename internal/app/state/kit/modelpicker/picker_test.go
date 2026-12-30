// picker_test.go 验证统一入口 BuildPicker 的标准/紧凑态、PreferTop、OpenNow、FollowDefault、NoEngines、
// 推理强度集成与同视图 Scope 互斥及卸载清理契约。
package modelpicker

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

func TestBuildPickerCompactNoEnginesFollowDefaultAndThinking(t *testing.T) {
	models := sampleThinkingModels()
	selectedSig := ui.NewSignal("")
	effortSig := ui.NewSignal("")
	var pickedModels []string
	var pickedEfforts []string
	var openHistory []bool

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	palSig := ui.NewSignal(p)

	var st *State
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Row().Style(s.Width(s.Fill), s.Padding(24), s.Justify(s.End)).Children(func() {
			st = BuildPicker(Options{
				Key:                "collab-unified",
				Selected:           selectedSig.Get,
				Models:             func() []kit.ModelPickerOption { return models },
				Compact:            true,
				Width:              240,
				PreferTop:          true,
				NoEngines:          true,
				FollowDefaultLabel: func() string { return "跟随默认" },
				FollowDefaultHint:  func() string { return "Claude Opus 4.7" },
				ThinkingOptions: func() []ThinkingOption {
					info := ResolveModelThinking(ThinkingResolveRequest{
						Models:           models,
						ModelID:          selectedSig.Get(),
						FallbackModelIDs: []string{"anthropic/claude-opus"},
						Locale:           "zh-Hans",
					})
					if !info.SupportsThinking || len(info.Options) <= 1 {
						return nil
					}
					return info.Options
				},
				SelectedThinking: func() string {
					info := ResolveModelThinking(ThinkingResolveRequest{
						Models:           models,
						ModelID:          selectedSig.Get(),
						FallbackModelIDs: []string{"anthropic/claude-opus"},
					})
					return EffectiveThinkingSelection(effortSig.Get(), info)
				},
				OnSelectThinking: func(eff string) {
					pickedEfforts = append(pickedEfforts, eff)
					effortSig.Set(eff)
				},
				OnOpenChange: func(open bool) {
					openHistory = append(openHistory, open)
				},
				OnSelect: func(modelID string) {
					pickedModels = append(pickedModels, modelID)
					selectedSig.Set(modelID)
				},
				Reduced: true,
			})
		})
	}, 520, 480)
	defer tt.Close()

	tt.Frame()
	if !slices.Contains(tt.Texts(), "跟随默认") {
		t.Fatalf("未选中具体模型时紧凑触发器应展示跟随默认文案，texts=%q", tt.Texts())
	}

	// 点击打开弹层：应展示跟随默认项、继承提示，且排除外部引擎 Codex CLI。
	if err := tt.Click("跟随默认"); err != nil {
		t.Fatalf("点击触发器失败：%v", err)
	}
	tt.Frame()
	if !st.IsOpen() {
		t.Fatal("点击触发器后弹层应展开")
	}
	if slices.Contains(tt.Texts(), "Codex CLI") {
		t.Fatalf("NoEngines=true 时不应展示外部引擎 Codex CLI，texts=%q", tt.Texts())
	}
	if !slices.Contains(tt.Texts(), "Claude Opus 4.7") || !slices.Contains(tt.Texts(), "推理强度") {
		t.Fatalf("弹层应包含默认提示与底部推理强度栏，texts=%q", tt.Texts())
	}

	// 点击切换思考档位：不关闭弹层且触发 OnSelectThinking。
	if err := tt.Click("高"); err != nil {
		t.Fatalf("点击高档位失败：%v", err)
	}
	tt.Frame()
	if !st.IsOpen() || len(pickedEfforts) != 1 || pickedEfforts[0] != "high" {
		t.Fatalf("切思考档位后弹层应保持打开且记录 high：open=%v efforts=%v", st.IsOpen(), pickedEfforts)
	}

	// 选中具体模型 GPT-4o：触发 OnSelect、关闭弹层且 OnOpenChange 不重复发射 false。
	if err := tt.Click("GPT-4o"); err != nil {
		t.Fatalf("选中 GPT-4o 失败：%v", err)
	}
	tt.Frame()
	if st.IsOpen() || len(pickedModels) != 1 || pickedModels[0] != "openai/gpt-4o" {
		t.Fatalf("选中 GPT-4o 后状态不符：open=%v picked=%v", st.IsOpen(), pickedModels)
	}
	if !slices.Equal(openHistory, []bool{true, false}) {
		t.Fatalf("OnOpenChange 应精确成对发射 [true false]，got=%v", openHistory)
	}
	assertCleanReactive(t, tt)
}

func TestBuildPickerOpenNowSkipsMountAndHonorsDisabled(t *testing.T) {
	models := sampleThinkingModels()
	openNowSig := ui.NewSignal[uint64](5)
	disabledSig := ui.NewSignal(true)
	var beforeCalls int
	var openChanges []bool

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	palSig := ui.NewSignal(p)

	var st *State
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Row().Style(s.Width(s.Fill), s.Padding(24), s.Justify(s.End)).Children(func() {
			st = BuildPicker(Options{
				Key:           "open-now-picker",
				Models:        func() []kit.ModelPickerOption { return models },
				FollowDefault: true,
				Disabled:      disabledSig.Get,
				OpenNow:       openNowSig,
				OnBeforeOpen:  func() { beforeCalls++ },
				OnOpenChange:  func(open bool) { openChanges = append(openChanges, open) },
				Reduced:       true,
			})
		})
	}, 480, 420)
	defer tt.Close()

	// 挂载首帧即便 openNow 初始值 > 0 也不得自动弹开。
	tt.Frame()
	if st.IsOpen() || beforeCalls != 0 {
		t.Fatalf("挂载首帧不应触发 OpenNow：open=%v before=%d", st.IsOpen(), beforeCalls)
	}

	// 禁用态递增 OpenNow 不得弹开。
	openNowSig.Set(6)
	tt.Frame()
	if st.IsOpen() || beforeCalls != 0 {
		t.Fatalf("禁用态递增 OpenNow 不应弹开：open=%v before=%d", st.IsOpen(), beforeCalls)
	}

	// 解除禁用后再递增 OpenNow 应立即弹开并触发回调。
	disabledSig.Set(false)
	openNowSig.Set(7)
	tt.Frame()
	if !st.IsOpen() || beforeCalls != 1 || !slices.Equal(openChanges, []bool{true}) {
		t.Fatalf("解除禁用后 OpenNow 应弹开选择器：open=%v before=%d changes=%v", st.IsOpen(), beforeCalls, openChanges)
	}
	assertCleanReactive(t, tt)
}

func TestBuildPickerScopeMutualExclusionAndConcreteOnlyPlaceholder(t *testing.T) {
	models := sampleThinkingModels()[:2]
	var openA, openB []bool
	var stA, stB *State
	var scope *Scope

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	palSig := ui.NewSignal(p)

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		scope = MountScope()
		ui.Row().Style(s.Width(s.Fill), s.Padding(24), s.Gap(16), s.Justify(s.End)).Children(func() {
			stA = BuildPicker(Options{
				Key:          "scope-a",
				Scope:        scope,
				Models:       func() []kit.ModelPickerOption { return models },
				Placeholder:  func() string { return "选择模型A" },
				OnOpenChange: func(open bool) { openA = append(openA, open) },
				Reduced:      true,
			})
			stB = BuildPicker(Options{
				Key:          "scope-b",
				Scope:        scope,
				Models:       func() []kit.ModelPickerOption { return models },
				Placeholder:  func() string { return "选择模型B" },
				OnOpenChange: func(open bool) { openB = append(openB, open) },
				Reduced:      true,
			})
		})
	}, 520, 420)
	defer tt.Close()

	tt.Frame()
	if err := tt.Click("选择模型A"); err != nil {
		t.Fatalf("点击模型A失败：%v", err)
	}
	tt.Frame()
	if !stA.IsOpen() || stB.IsOpen() {
		t.Fatalf("应仅展开 A：openA=%v openB=%v", stA.IsOpen(), stB.IsOpen())
	}
	// FollowDefault=false 且无 FollowDefaultLabel 时，弹层内只展示具体模型，不出现「跟随默认模型」。
	if slices.Contains(tt.Texts(), "跟随默认模型") {
		t.Fatalf("未启用 FollowDefault 时弹层不应出现跟随默认项，texts=%q", tt.Texts())
	}

	// 打开 B 时，Scope 必须关闭 A 并同步通知 A 的 OnOpenChange(false)。
	if err := tt.Click("选择模型B"); err != nil {
		t.Fatalf("点击模型B失败：%v", err)
	}
	tt.Frame()
	if stA.IsOpen() || !stB.IsOpen() {
		t.Fatalf("打开 B 时应互斥关闭 A：openA=%v openB=%v", stA.IsOpen(), stB.IsOpen())
	}
	if !slices.Equal(openA, []bool{true, false}) || !slices.Equal(openB, []bool{true}) {
		t.Fatalf("互斥切换回调序列不符：openA=%v openB=%v", openA, openB)
	}

	scope.CloseAll()
	tt.Frame()
	if stB.IsOpen() || !slices.Equal(openB, []bool{true, false}) {
		t.Fatalf("CloseAll 应关闭已展开项并通知关闭：openB=%v history=%v", stB.IsOpen(), openB)
	}
	assertCleanReactive(t, tt)
}
