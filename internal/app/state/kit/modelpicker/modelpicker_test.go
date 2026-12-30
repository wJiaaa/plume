// modelpicker_test.go 无头测试共享模型选择器的搜索、左侧厂商筛选轨、供应商分组折叠、
// 跟随默认模型项、品牌标展示与键盘导航选择流程。
package modelpicker

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

func samplePickerOptions() []kit.ModelPickerOption {
	return []kit.ModelPickerOption{
		{ID: "magpie/claude-haiku-5-5", ModelID: "claude-haiku-5-5", Name: "claude-haiku-5-5", Provider: "Magpie", Window: "400K"},
		{ID: "magpie/claude-opus-5-5", ModelID: "claude-opus-5-5", Name: "claude-opus-5-5", Provider: "Magpie", Window: "400K"},
		{ID: "magpie/claude-sonnet-5-5", ModelID: "claude-sonnet-5-5", Name: "claude-sonnet-5-5", Provider: "Magpie", Window: "400K"},
		{ID: "magpie/deepseek-v4.1-flash", ModelID: "deepseek-v4.1-flash", Name: "deepseek-v4.1-flash", Provider: "Magpie", Window: "400K"},
		{ID: "magpie/glm-5.3-flash", ModelID: "glm-5.3-flash", Name: "glm-5.3-flash", Provider: "Magpie", Window: "400K"},
		{ID: "magpie/gpt-5.6-sol", ModelID: "gpt-5.6-sol", Name: "GPT-5.6 Sol", Provider: "Magpie", Window: "400K"},
		{ID: "magpie/gpt-6-astra", ModelID: "gpt-6-astra", Name: "GPT-6 Astra", Provider: "Magpie", Window: "400K"},
		{ID: "magpie/qwen4-35b", ModelID: "Qwen/Qwen4-35B-A3B-FP8", Name: "Qwen/Qwen4-35B-A3B-FP8", Provider: "Magpie", Window: "524K"},
		{ID: "openai/gpt-5-mini", ModelID: "gpt-5-mini", Name: "GPT-5 Mini", Provider: "OpenAI", Window: "128K"},
	}
}

func assertCleanReactive(t *testing.T, tester *ui.Tester) {
	t.Helper()
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func TestModelPickerSearchRailGroupingAndSelection(t *testing.T) {
	opts := samplePickerOptions()
	st := &State{}
	selectedSig := ui.NewSignal("")
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Row().Style(s.Width(s.Fill), s.Padding(24, 32), s.Justify(s.End)).Children(func() {
			BuildTrigger(st, TriggerSpec{
				Key:                "test-model-trigger",
				Label:              func() string { return "记忆整理模型" },
				SelectedID:         selectedSig.Get,
				Options:            func() []kit.ModelPickerOption { return opts },
				FollowDefaultLabel: func() string { return "跟随默认模型" },
				Width:              220,
			})
		})
		BuildPopover(st, Spec{
			Key:                "test-model-popover",
			Label:              func() string { return "记忆整理模型" },
			SelectedID:         selectedSig.Get,
			Options:            func() []kit.ModelPickerOption { return opts },
			FollowDefaultLabel: func() string { return "跟随默认模型" },
			Reduced:            true,
			OnSelect: func(modelID string) {
				selectedSig.Set(modelID)
			},
		})
	}, 520, 560)

	tester.Frame()

	// 点击触发器展开弹层（>= 8 个模型 + 多厂商应出现搜索框与左侧品牌轨）。
	if err := tester.Click("记忆整理模型"); err != nil {
		t.Fatalf("点击模型触发器失败：%v", err)
	}
	tester.Frame()
	tester.Advance(250 * time.Millisecond)
	tester.Frame()
	if !st.IsOpen() {
		t.Fatal("点击触发器后弹层应打开")
	}

	previewDir := strings.TrimSpace(os.Getenv("MODELPICKER_PREVIEW_DIR"))
	savePNG := func(name string) {
		if previewDir == "" {
			return
		}
		if err := os.MkdirAll(previewDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", previewDir, err)
		}
		f, err := os.Create(filepath.Join(previewDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, tester.Image()); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
	}
	savePNG("modelpicker_dark_open.png")

	// 验证上下文大小、分组头与跟随默认项均已渲染。
	for _, want := range []string{"跟随默认模型", "Magpie", "400K", "524K"} {
		if _, ok := tester.Find(want); !ok {
			t.Fatalf("弹层缺少预期元素 %q，texts=%v", want, tester.Texts())
		}
	}

	// 点击左侧品牌轨筛选 OpenAI，仅保留 OpenAI 品牌模型。
	if err := tester.Click("OpenAI"); err != nil {
		t.Fatalf("点击左侧 OpenAI 品牌轨失败：%v", err)
	}
	tester.Frame()
	if st.Pick() != "openai" {
		t.Fatalf("点击 OpenAI 品牌轨后 Pick 应为 openai，got=%q", st.Pick())
	}
	if _, ok := tester.Find("claude-haiku-5-5"); ok {
		t.Fatal("筛选 OpenAI 后不应展示 Claude 模型")
	}
	if _, ok := tester.Find("GPT-5.6 Sol"); !ok {
		t.Fatalf("筛选 OpenAI 后应展示 GPT-5.6 Sol，texts=%v", tester.Texts())
	}

	// 点击选中 GPT-5.6 Sol，应写回 ID 并关闭弹层。
	if err := tester.Click("记忆整理模型 · GPT-5.6 Sol"); err != nil {
		t.Fatalf("点击选中 GPT-5.6 Sol 失败：%v", err)
	}
	tester.Frame()
	if st.IsOpen() || selectedSig.Peek() != "magpie/gpt-5.6-sol" {
		t.Fatalf("选中后应关闭弹层并更新 selected：open=%v selected=%q", st.IsOpen(), selectedSig.Peek())
	}

	// 再次打开并测试搜索过滤 + 切回跟随默认模型。
	if err := tester.Click("记忆整理模型"); err != nil {
		t.Fatalf("再次打开模型弹层失败：%v", err)
	}
	tester.Frame()
	st.SetQuery("qwen4")
	tester.Frame()
	if _, ok := tester.Find("Qwen/Qwen4-35B-A3B-FP8"); !ok {
		t.Fatalf("搜索 qwen4 应命中 Qwen4 模型，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("GPT-6 Astra"); ok {
		t.Fatal("搜索 qwen4 时不应显示 GPT-6 Astra")
	}

	st.SetQuery("")
	tester.Frame()
	if err := tester.Click("记忆整理模型 · 跟随默认模型"); err != nil {
		t.Fatalf("切回跟随默认模型失败：%v", err)
	}
	tester.Frame()
	if selectedSig.Peek() != "" || st.IsOpen() {
		t.Fatalf("切回跟随默认模型后 selected 应为空且弹层关闭：selected=%q open=%v", selectedSig.Peek(), st.IsOpen())
	}

	assertCleanReactive(t, tester)
}

func TestModelPickerKeyboardNavEscapeAndCollapse(t *testing.T) {
	opts := samplePickerOptions()
	st := &State{}
	selectedSig := ui.NewSignal("")
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Row().Style(s.Width(s.Fill), s.Padding(24, 32), s.Justify(s.End)).Children(func() {
			BuildTrigger(st, TriggerSpec{
				Key:                "kb-model-trigger",
				Label:              func() string { return "默认模型" },
				SelectedID:         selectedSig.Get,
				Options:            func() []kit.ModelPickerOption { return opts },
				FollowDefaultLabel: func() string { return "跟随默认模型" },
				Width:              220,
			})
		})
		BuildPopover(st, Spec{
			Key:                "kb-model-popover",
			Label:              func() string { return "默认模型" },
			SelectedID:         selectedSig.Get,
			Options:            func() []kit.ModelPickerOption { return opts },
			FollowDefaultLabel: func() string { return "跟随默认模型" },
			Reduced:            true,
			OnSelect: func(modelID string) {
				selectedSig.Set(modelID)
			},
		})
	}, 520, 560)

	tester.Frame()
	if err := tester.Click("默认模型"); err != nil {
		t.Fatalf("打开弹层失败：%v", err)
	}
	tester.Frame()

	// 点击 Magpie 分组头应折叠其下模型，再次点击应展开。
	if err := tester.Click("Magpie"); err != nil {
		t.Fatalf("点击 Magpie 分组头失败：%v", err)
	}
	tester.Frame()
	if !st.IsCollapsed("Magpie") {
		t.Fatal("点击后 Magpie 应处于折叠态")
	}
	if _, ok := tester.Find("claude-haiku-5-5"); ok {
		t.Fatal("折叠 Magpie 后不应展示其下模型")
	}
	if err := tester.Click("Magpie"); err != nil {
		t.Fatalf("再次点击 Magpie 分组头失败：%v", err)
	}
	tester.Frame()
	if st.IsCollapsed("Magpie") {
		t.Fatal("再次点击后 Magpie 应展开")
	}
	if _, ok := tester.Find("claude-haiku-5-5"); !ok {
		t.Fatalf("展开 Magpie 后应恢复展示 claude-haiku-5-5，texts=%v", tester.Texts())
	}

	// 按 Down 移动高亮到第一条真实模型（index 0 为跟随默认，index 1 为 claude-haiku-5-5），按 Enter 选中。
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	if st.Active() != 1 || !st.Keyed() {
		t.Fatalf("按 Down 后 Active 应为 1 且 Keyed=true，got active=%d keyed=%v", st.Active(), st.Keyed())
	}
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if st.IsOpen() || selectedSig.Peek() != "magpie/claude-haiku-5-5" {
		t.Fatalf("键盘 Enter 应选中 claude-haiku-5-5 并关闭弹层：open=%v selected=%q", st.IsOpen(), selectedSig.Peek())
	}

	// 重新打开、写入搜索词，第一次 Esc 仅清空搜索词不关弹层，第二次 Esc 关闭弹层。
	if err := tester.Click("默认模型"); err != nil {
		t.Fatalf("重开弹层失败：%v", err)
	}
	tester.Frame()
	st.SetQuery("deepseek")
	tester.Frame()
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if !st.IsOpen() || st.Query() != "" {
		t.Fatalf("搜索非空时首次 Esc 应仅清空搜索并保持弹层打开：open=%v query=%q", st.IsOpen(), st.Query())
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if st.IsOpen() {
		t.Fatal("搜索为空时再次按 Esc 应关闭弹层")
	}

	assertCleanReactive(t, tester)
}

func TestModelPickerCompactAndDynamicOptionsWithOrphan(t *testing.T) {
	compactOpts := []kit.ModelPickerOption{
		{ID: "openai/gpt-5-mini", ModelID: "gpt-5-mini", Name: "GPT-5 Mini", Provider: "OpenAI", Window: "128K"},
		{ID: "anthropic/claude-haiku", ModelID: "claude-haiku", Name: "Claude Haiku", Provider: "Anthropic", Window: "200K"},
	}
	optsSig := ui.NewSignalFunc(compactOpts, nil)
	selectedSig := ui.NewSignal("legacy/orphan-model")
	st := &State{}
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Row().Style(s.Width(s.Fill), s.Padding(24, 32), s.Justify(s.End)).Children(func() {
			BuildTrigger(st, TriggerSpec{
				Key:                "dyn-model-trigger",
				Label:              func() string { return "动态模型" },
				SelectedID:         selectedSig.Get,
				Options:            optsSig.Get,
				FollowDefaultLabel: func() string { return "跟随默认模型" },
				Width:              220,
			})
		})
		BuildPopover(st, Spec{
			Key:                "dyn-model-popover",
			Label:              func() string { return "动态模型" },
			SelectedID:         selectedSig.Get,
			Options:            optsSig.Get,
			FollowDefaultLabel: func() string { return "跟随默认模型" },
			Reduced:            true,
			OnSelect: func(modelID string) {
				selectedSig.Set(modelID)
			},
		})
	}, 520, 560)

	tester.Frame()
	if err := tester.Click("动态模型"); err != nil {
		t.Fatalf("打开紧凑弹层失败：%v", err)
	}
	tester.Frame()

	// 紧凑模式（< 8 模型）应显示孤立已保存模型与可选模型。
	for _, want := range []string{"跟随默认模型", "legacy/orphan-model", "GPT-5 Mini", "Claude Haiku"} {
		if _, ok := tester.Find(want); !ok {
			t.Fatalf("紧凑弹层缺少预期元素 %q，texts=%v", want, tester.Texts())
		}
	}

	// 动态扩充为 >= 8 多厂商模型列表，应平滑切换至带左侧品牌轨与搜索框的完整模式。
	optsSig.Set(samplePickerOptions())
	tester.Frame()
	if _, ok := tester.Find("OpenAI"); !ok {
		t.Fatalf("动态扩充模型后应渲染左侧 OpenAI 品牌轨，texts=%v", tester.Texts())
	}
	if err := tester.Click("动态模型 · GPT-5 Mini"); err != nil {
		t.Fatalf("点击选中 GPT-5 Mini 失败：%v", err)
	}
	tester.Frame()
	if st.IsOpen() || selectedSig.Peek() != "openai/gpt-5-mini" {
		t.Fatalf("选中 GPT-5 Mini 后应关闭弹层并写回 ID：open=%v selected=%q", st.IsOpen(), selectedSig.Peek())
	}

	assertCleanReactive(t, tester)
}

func TestModelPickerReactiveHeightAndThemeZeroRebuild(t *testing.T) {
	darkSig := ui.NewSignal(false)
	followLabelSig := ui.NewSignal("跟随默认")
	selectedSig := ui.NewSignal("")
	opts := make([]kit.ModelPickerOption, 0, 12)
	for i := range 12 {
		provider := "OpenAI"
		if i >= 6 {
			provider = "Anthropic"
		}
		opts = append(opts, kit.ModelPickerOption{
			ID:       fmt.Sprintf("%s/m-%02d", provider, i),
			ModelID:  fmt.Sprintf("m-%02d", i),
			Name:     fmt.Sprintf("Model %02d", i),
			Provider: provider,
		})
	}

	st := &State{}
	st.SetOpen(true)
	var mounts int
	tester := ui.NewTester(func() {
		r := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: theme.AccentBlue, Contrast: 0.6, Reduced: true}
		})
		theme.Bind(r)
		mounts++
		ui.Current().Root().Style(s.Background(theme.Color(func(cur theme.Palette) s.Color { return cur.Shell })))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
			BuildTrigger(st, TriggerSpec{
				Key:                "picker-reactive-trig",
				SelectedID:         selectedSig.Get,
				Options:            func() []kit.ModelPickerOption { return opts },
				FollowDefaultLabel: followLabelSig.Get,
			})
		})
		BuildPopover(st, Spec{
			Key:                "picker-reactive-pop",
			SelectedID:         selectedSig.Get,
			Options:            func() []kit.ModelPickerOption { return opts },
			FollowDefaultLabel: followLabelSig.Get,
			OnSelect:           func(id string) { selectedSig.Set(id) },
		})
	}, 720, 560)
	tester.Frame()

	if !tester.HasText("跟随默认") {
		t.Fatalf("应展示初始 FollowDefaultLabel，实际=%q", tester.Texts())
	}

	// 动态切换语言标签 + 切换深色主题，根视图与弹层均 0 重建且文案即时生效。
	followLabelSig.Set("Follow default")
	darkSig.Set(true)
	tester.Frame()
	if mounts != 1 {
		t.Fatalf("切换主题与动态默认文案不应重建根视图，mounts=%d", mounts)
	}
	if !tester.HasText("Follow default") {
		t.Fatalf("FollowDefaultLabel 变更后应即时刷新，实际=%q", tester.Texts())
	}

	// 键盘下移多项，验证基于 cardSize 的滚动视口计算正常推进。
	for range 6 {
		tester.Key(0, ui.KeyDown)
		tester.Frame()
	}
	if st.Active() == 0 {
		t.Fatalf("键盘下移后高亮项索引应前进，got=%d", st.Active())
	}
	assertCleanReactive(t, tester)
}

func TestModelPickerAuxiliaryControlsPreserveKeyboardSubmitAndTabOrder(t *testing.T) {
	opts := samplePickerOptions()
	effortOpts := []EffortOption{
		{ID: "low", Label: func() string { return "低" }},
		{ID: "high", Label: func() string { return "高" }},
		{ID: "max", Label: func() string { return "最高" }},
	}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	// 1. 完整搜索+侧栏态：点击侧栏品牌、分组头、点阵滑杆与推理刻度后，键盘输入与 Enter 提交不受阻断，且 Tab 可达所有辅助控件。
	st := &State{}
	selectedSig := ui.NewSignal("")
	effortSig := ui.NewSignal("high")
	effortSpec := &EffortSpec{
		Options:    func() []EffortOption { return effortOpts },
		SelectedID: effortSig.Get,
		OnSelect: func(id string) {
			effortSig.Set(id)
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Row().Style(s.Width(s.Fill), s.Padding(24, 32), s.Justify(s.End)).Children(func() {
			BuildTrigger(st, TriggerSpec{
				Key:                "aux-picker-trigger",
				Label:              func() string { return "辅助焦点测试" },
				SelectedID:         selectedSig.Get,
				Options:            func() []kit.ModelPickerOption { return opts },
				FollowDefaultLabel: func() string { return "跟随默认模型" },
				Effort:             effortSpec,
				Width:              220,
			})
		})
		BuildPopover(st, Spec{
			Key:                "aux-picker-popover",
			Label:              func() string { return "辅助焦点测试" },
			SelectedID:         selectedSig.Get,
			Options:            func() []kit.ModelPickerOption { return opts },
			FollowDefaultLabel: func() string { return "跟随默认模型" },
			Effort:             effortSpec,
			Reduced:            true,
			OnSelect:           func(id string) { selectedSig.Set(id) },
		})
	}, 520, 560)
	defer tester.Close()

	tester.Frame()
	if err := tester.Click("辅助焦点测试"); err != nil {
		t.Fatalf("打开选择器失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("OpenAI"); err != nil {
		t.Fatalf("点击 OpenAI 品牌轨失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("全部模型"); err != nil {
		t.Fatalf("切回全部模型品牌轨失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("Magpie"); err != nil {
		t.Fatalf("折叠 Magpie 分组失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("Magpie"); err != nil {
		t.Fatalf("展开 Magpie 分组失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("调整推理强度"); err != nil {
		t.Fatalf("点击推理滑杆失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("最高"); err != nil {
		t.Fatalf("点击最高推理刻度失败：%v", err)
	}
	tester.Frame()
	if effortSig.Peek() != "max" || !st.IsOpen() {
		t.Fatalf("点击最高刻度后应更新推理档位且保持打开：effort=%q open=%v", effortSig.Peek(), st.IsOpen())
	}
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if st.IsOpen() || selectedSig.Peek() != "magpie/claude-haiku-5-5" {
		t.Fatalf("点击辅助控件后 Down+Enter 应提交高亮模型：open=%v selected=%q", st.IsOpen(), selectedSig.Peek())
	}

	// 验证 Tab 仍可遍历辅助控件。
	if err := tester.Click("辅助焦点测试"); err != nil {
		t.Fatalf("重开选择器失败：%v", err)
	}
	tester.Frame()
	reached := map[string]bool{}
	for range 20 {
		tester.Key(0, ui.KeyTab)
		tester.Frame()
		for _, lbl := range []string{"全部模型", "Magpie", "调整推理强度", "低"} {
			if tester.Focused(lbl) {
				reached[lbl] = true
			}
		}
	}
	for _, lbl := range []string{"全部模型", "Magpie", "调整推理强度", "低"} {
		if !reached[lbl] {
			t.Fatalf("Tab 应能到达辅助控件 %q，reached=%v", lbl, reached)
		}
	}
	assertCleanReactive(t, tester)

	// 2. 紧凑无搜索框态（< 8 个模型）：点击触发器打开并点击推理刻度后，Down+Enter 应提交高亮模型。
	compactOpts := opts[:3]
	compactSt := &State{}
	compactSel := ui.NewSignal("")
	compactEffort := ui.NewSignal("high")
	compactEffortSpec := &EffortSpec{
		Options:    func() []EffortOption { return effortOpts },
		SelectedID: compactEffort.Get,
		OnSelect:   func(id string) { compactEffort.Set(id) },
	}
	compactTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Row().Style(s.Width(s.Fill), s.Padding(24, 32), s.Justify(s.End)).Children(func() {
			BuildTrigger(compactSt, TriggerSpec{
				Key:                "compact-aux-trigger",
				Label:              func() string { return "紧凑选择器" },
				SelectedID:         compactSel.Get,
				Options:            func() []kit.ModelPickerOption { return compactOpts },
				FollowDefaultLabel: func() string { return "跟随默认模型" },
				Effort:             compactEffortSpec,
				Width:              220,
			})
		})
		BuildPopover(compactSt, Spec{
			Key:                "compact-aux-popover",
			Label:              func() string { return "紧凑选择器" },
			SelectedID:         compactSel.Get,
			Options:            func() []kit.ModelPickerOption { return compactOpts },
			FollowDefaultLabel: func() string { return "跟随默认模型" },
			Effort:             compactEffortSpec,
			Reduced:            true,
			OnSelect:           func(id string) { compactSel.Set(id) },
		})
	}, 520, 520)
	defer compactTester.Close()

	compactTester.Frame()
	if err := compactTester.Click("紧凑选择器"); err != nil {
		t.Fatalf("打开紧凑选择器失败：%v", err)
	}
	compactTester.Frame()
	if err := compactTester.Click("最高"); err != nil {
		t.Fatalf("紧凑态点击最高刻度失败：%v", err)
	}
	compactTester.Frame()
	compactTester.Key(0, ui.KeyDown)
	compactTester.Frame()
	compactTester.Key(0, ui.KeyEnter)
	compactTester.Frame()
	if compactSt.IsOpen() || compactSel.Peek() != "magpie/claude-haiku-5-5" {
		t.Fatalf("紧凑态点击刻度后 Down+Enter 应提交高亮模型：open=%v selected=%q", compactSt.IsOpen(), compactSel.Peek())
	}
	assertCleanReactive(t, compactTester)
}
