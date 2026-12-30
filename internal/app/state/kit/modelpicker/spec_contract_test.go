// spec_contract_test.go 验证 modelpicker.Spec 与 TriggerSpec 全部 10 组单入口字段的
// 静态闭包、热更新、nil/空串/false 边界、禁用态、孤立选项、跟随默认提示、键盘滚动及零脏信号契约。
package modelpicker

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

func TestSpecAndTriggerSpecNilAndEmptyFallbacks(t *testing.T) {
	// 场景 A：全 nil 字段（Disabled==nil 默认可点，Options==nil 显示空态不崩溃）。
	stNil := &State{}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	ttNil := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildTrigger(stNil, TriggerSpec{
			Key: "t3-all-nil-trigger",
		})
		BuildPopover(stNil, Spec{
			Key:     "t3-all-nil-popover",
			Reduced: true,
		})
	}, 420, 420)
	ttNil.Frame()
	stNil.SetOpen(true)
	ttNil.Frame()
	if !stNil.IsOpen() {
		t.Fatal("全 nil 配置弹层应可正常打开")
	}
	assertCleanReactive(t, ttNil)

	// 场景 B：TriggerSpec.Label 为 nil/空串时回退 displayMemo；Options 为 nil 但含跟随默认与孤立已保存项仍可展示。
	stFallback := &State{}
	labelSig := ui.NewSignal("")
	selectedSig := ui.NewSignal("")
	optsSig := ui.NewSignalFunc([]kit.ModelPickerOption(nil), nil)
	var picked string

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Row().Style(s.Width(s.Fill), s.Padding(24), s.Justify(s.End)).Children(func() {
			BuildTrigger(stFallback, TriggerSpec{
				Key:                "t3-fallback-trigger",
				Label:              labelSig.Get,
				SelectedID:         selectedSig.Get,
				Options:            optsSig.Get,
				FollowDefaultLabel: func() string { return "自动选择" },
				Width:              220,
			})
		})
		BuildPopover(stFallback, Spec{
			Key:                "t3-fallback-popover",
			SelectedID:         selectedSig.Get,
			Options:            nil,
			FollowDefaultLabel: func() string { return "自动选择" },
			Reduced:            true,
			OnSelect: func(modelID string) {
				picked = modelID
				selectedSig.Set(modelID)
			},
		})
	}, 480, 480)
	tt.Frame()

	// Label 返回空串时，触发器无障碍名回退到 displayMemo（"自动选择"），且 Disabled==nil 可点击。
	if err := tt.Click("自动选择"); err != nil {
		t.Fatalf("TriggerSpec.Label 空串回退展示名失败：%v", err)
	}
	tt.Frame()
	if !stFallback.IsOpen() {
		t.Fatal("Disabled==nil 时点击触发器应打开弹层")
	}

	// 写入不在 nil 列表中的孤立模型：弹层仍应渲染孤立模型与跟随默认项，且触发器回退名同步更新。
	selectedSig.Set("legacy/only-saved")
	tt.Frame()
	for _, want := range []string{"自动选择", "legacy/only-saved"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("Options==nil 时仍应渲染 %q，texts=%v", want, tt.Texts())
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "legacy/only-saved"); !ok {
		t.Fatalf("触发器回退无障碍标签应更新为孤立模型 ID，texts=%v", tt.Texts())
	}

	// 选中跟随默认项应写回空串并关闭弹层。
	if err := tt.Click("自动选择"); err != nil {
		t.Fatalf("点击跟随默认项失败：%v", err)
	}
	tt.Frame()
	if stFallback.IsOpen() || picked != "" || selectedSig.Peek() != "" {
		t.Fatalf("选中跟随默认项后应关闭并回传空串：open=%v picked=%q sel=%q", stFallback.IsOpen(), picked, selectedSig.Peek())
	}

	// 注入真实选项并选中具体模型后，触发器回退标签应切换为该模型名称。
	optsSig.Set([]kit.ModelPickerOption{
		{ID: "openai/gpt-5-mini", ModelID: "gpt-5-mini", Name: "GPT-5 Mini", Provider: "OpenAI"},
	})
	selectedSig.Set("openai/gpt-5-mini")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, "GPT-5 Mini"); !ok {
		t.Fatalf("选中具体模型后触发器回退标签应为 GPT-5 Mini，texts=%v", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestSpecAndTriggerSpecLiveHotUpdatesAllTenFields(t *testing.T) {
	compactOpts := []kit.ModelPickerOption{
		{ID: "openai/gpt-5-mini", ModelID: "gpt-5-mini", Name: "GPT-5 Mini", Provider: "OpenAI", Window: "128K"},
		{ID: "anthropic/claude-haiku", ModelID: "claude-haiku", Name: "Claude Haiku", Provider: "Anthropic", Window: "200K"},
	}
	largeOpts := makeLargePickerOptions(24)

	trigLabelSig := ui.NewSignal("模型入口A")
	popLabelSig := ui.NewSignal("会话模型")
	selectedSig := ui.NewSignal("legacy/orphan-v1")
	optsSig := ui.NewSignalFunc(compactOpts, nil)
	followLabelSig := ui.NewSignal("跟随主模型")
	followHintSig := ui.NewSignal("GPT-5 Mini")
	disabledSig := ui.NewSignal(false)

	st := &State{}
	var mounts int
	var clickCount int
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		mounts++
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Row().Style(s.Width(s.Fill), s.Padding(24, 32), s.Justify(s.End)).Children(func() {
			BuildTrigger(st, TriggerSpec{
				Key:                "t3-live-trigger",
				Label:              trigLabelSig.Get,
				SelectedID:         selectedSig.Get,
				Options:            optsSig.Get,
				FollowDefaultLabel: followLabelSig.Get,
				Width:              220,
				Disabled:           disabledSig.Get,
				OnClick: func() {
					clickCount++
					st.Toggle()
				},
			})
		})
		BuildPopover(st, Spec{
			Key:                "t3-live-popover",
			Label:              popLabelSig.Get,
			SelectedID:         selectedSig.Get,
			Options:            optsSig.Get,
			FollowDefaultLabel: followLabelSig.Get,
			FollowDefaultHint:  followHintSig.Get,
			Reduced:            true,
			OnSelect: func(modelID string) {
				selectedSig.Set(modelID)
			},
		})
	}, 560, 560)

	tt.Frame()

	// 1. TriggerSpec.Disabled=true 阻止点击回调与打开；切回 false 恢复可点。
	disabledSig.Set(true)
	tt.Frame()
	if err := tt.Click("模型入口A"); err != nil {
		t.Fatalf("定位禁用触发器失败：%v", err)
	}
	tt.Frame()
	if st.IsOpen() || clickCount != 0 {
		t.Fatalf("Disabled=true 时不应触发 OnClick 或打开弹层：open=%v clicks=%d", st.IsOpen(), clickCount)
	}

	disabledSig.Set(false)
	trigLabelSig.Set("模型入口B")
	tt.Frame()
	if err := tt.Click("模型入口B"); err != nil {
		t.Fatalf("TriggerSpec.Label 热更新为模型入口B后点击失败：%v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if !st.IsOpen() || clickCount != 1 {
		t.Fatalf("Disabled 恢复 false 后点击应打开弹层：open=%v clicks=%d", st.IsOpen(), clickCount)
	}

	// 2. 验证初始孤立模型、FollowDefaultLabel、FollowDefaultHint 与 Spec.Label 前缀。
	for _, want := range []string{"跟随主模型", "GPT-5 Mini", "legacy/orphan-v1"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("弹层缺少初始项 %q，texts=%v", want, tt.Texts())
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleMenuItem, "会话模型 · GPT-5 Mini"); !ok {
		t.Fatalf("Spec.Label 前缀应生效，texts=%v", tt.Texts())
	}

	// 3. 热更新 Spec.Label、FollowDefaultLabel、FollowDefaultHint。
	popLabelSig.Set("Session Model")
	followLabelSig.Set("Follow Main")
	followHintSig.Set("Claude Haiku")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleMenuItem, "Session Model · GPT-5 Mini"); !ok {
		t.Fatalf("Spec.Label 热更新后菜单行无障碍标签应更新，texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Follow Main"); !ok {
		t.Fatalf("FollowDefaultLabel 热更新后未生效，texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Claude Haiku"); !ok {
		t.Fatalf("FollowDefaultHint 热更新后未生效，texts=%v", tt.Texts())
	}

	// FollowDefaultLabel 置空时跟随默认行隐藏，恢复非空后重新出现。
	followLabelSig.Set("")
	tt.Frame()
	if _, ok := tt.Find("Follow Main"); ok {
		t.Fatal("FollowDefaultLabel 置空后不应继续渲染跟随默认项")
	}
	followLabelSig.Set("Follow Main")
	tt.Frame()
	if _, ok := tt.Find("Follow Main"); !ok {
		t.Fatalf("恢复 FollowDefaultLabel 后应重新渲染跟随默认项，texts=%v", tt.Texts())
	}

	// 4. 动态扩充 Options 至 24 项（紧凑→完整搜索轨），并键盘导航滚动至底部离屏行后 Enter 选中。
	optsSig.Set(largeOpts)
	tt.Frame()
	for range 22 {
		tt.Key(0, ui.KeyDown)
		tt.Frame()
	}
	if y := st.EnsureScroll().Y(); y <= 0 {
		t.Fatalf("动态扩充长表后键盘下移应推进滚动偏移，got=%.1f", y)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if st.IsOpen() || selectedSig.Peek() != "anthropic/model-20" {
		t.Fatalf("长表键盘 Enter 应选中 anthropic/model-20 并关闭弹层：open=%v selected=%q", st.IsOpen(), selectedSig.Peek())
	}

	// 5. 切回跟随默认（SelectedID=""）后触发器文案应显示热更新后的 FollowDefaultLabel。
	selectedSig.Set("")
	tt.Frame()
	if _, ok := tt.Find("Follow Main"); !ok {
		t.Fatalf("切回跟随默认后触发器应展示 Follow Main，texts=%v", tt.Texts())
	}

	if mounts != 1 {
		t.Fatalf("10 组字段热更新全程应保持根视图 0 重建，mounts=%d", mounts)
	}
	assertCleanReactive(t, tt)
}

func TestSpecAndTriggerSpecStaticClosureInputs(t *testing.T) {
	opts := samplePickerOptions()
	st := &State{}
	var chosen string
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Row().Style(s.Width(s.Fill), s.Padding(24), s.Justify(s.End)).Children(func() {
			BuildTrigger(st, TriggerSpec{
				Key:                "t3-static-trigger",
				Label:              func() string { return "静态模型选择" },
				SelectedID:         func() string { return "" },
				Options:            func() []kit.ModelPickerOption { return opts },
				FollowDefaultLabel: func() string { return "默认项" },
				Disabled:           func() bool { return false },
				Width:              220,
			})
		})
		BuildPopover(st, Spec{
			Key:                "t3-static-popover",
			Label:              func() string { return "静态模型选择" },
			SelectedID:         func() string { return "" },
			Options:            func() []kit.ModelPickerOption { return opts },
			FollowDefaultLabel: func() string { return "默认项" },
			FollowDefaultHint:  func() string { return "GPT-5 Mini" },
			Reduced:            true,
			OnSelect: func(modelID string) {
				chosen = modelID
			},
		})
	}, 540, 540)

	tt.Frame()
	if err := tt.Click("静态模型选择"); err != nil {
		t.Fatalf("静态闭包触发器打开失败：%v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if !st.IsOpen() {
		t.Fatal("静态闭包弹层应已打开")
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if st.IsOpen() || chosen != "magpie/claude-haiku-5-5" {
		t.Fatalf("静态闭包键盘选择失败：open=%v chosen=%q", st.IsOpen(), chosen)
	}
	assertCleanReactive(t, tt)
}
