// modelpicker_test.go 无头测试共享模型选择器的搜索、左侧厂商筛选轨、供应商分组折叠、
// 跟随默认模型项、品牌标展示与键盘选择流程。
package modelpicker

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func samplePickerOptions() []Option {
	return []Option{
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

func TestModelPickerSearchRailGroupingAndSelection(t *testing.T) {
	opts := samplePickerOptions()
	st := &State{}
	selected := ""
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Row(c).FillWidth().Padding(24, 32).Justify(ui.End).Children(func() {
			BuildTrigger(c, p, st, TriggerSpec{
				Key:                "test-model-trigger",
				Label:              "记忆整理模型",
				SelectedID:         selected,
				Options:            opts,
				FollowDefaultLabel: "跟随默认模型",
				Width:              220,
			})
		})
		BuildPopover(c, p, st, Spec{
			Key:                "test-model-popover",
			Label:              "记忆整理模型",
			SelectedID:         selected,
			Options:            opts,
			FollowDefaultLabel: "跟随默认模型",
			Reduced:            true,
			OnSelect: func(modelID string) {
				selected = modelID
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
	if !st.Open {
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
	if st.Pick != "openai" {
		t.Fatalf("点击 OpenAI 品牌轨后 Pick 应为 openai，got=%q", st.Pick)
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
	if st.Open || selected != "magpie/gpt-5.6-sol" {
		t.Fatalf("选中后应关闭弹层并更新 selected：open=%v selected=%q", st.Open, selected)
	}

	// 再次打开并测试搜索过滤 + 切回跟随默认模型。
	if err := tester.Click("记忆整理模型"); err != nil {
		t.Fatalf("再次打开模型弹层失败：%v", err)
	}
	tester.Frame()
	st.Query = "qwen4"
	tester.Frame()
	if _, ok := tester.Find("Qwen/Qwen4-35B-A3B-FP8"); !ok {
		t.Fatalf("搜索 qwen4 应命中 Qwen4 模型，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("GPT-6 Astra"); ok {
		t.Fatal("搜索 qwen4 时不应显示 GPT-6 Astra")
	}

	st.Query = ""
	tester.Frame()
	if err := tester.Click("记忆整理模型 · 跟随默认模型"); err != nil {
		t.Fatalf("切回跟随默认模型失败：%v", err)
	}
	tester.Frame()
	if selected != "" || st.Open {
		t.Fatalf("切回跟随默认模型后 selected 应为空且弹层关闭：selected=%q open=%v", selected, st.Open)
	}
}
