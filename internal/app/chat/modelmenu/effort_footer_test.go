// effort_footer_test.go 验证单入口模型触发器、左侧分组轨以及底栏极简 25×3 点阵滑杆与刻度直选行为。
package modelmenu

import (
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/ui/tokens/theme"
)

func TestModelMenuEffortFooterVisibilityAndDirectStopSelection(t *testing.T) {
	a := &state.App{
		Models: []state.ComposerModel{
			{
				Id:               "deepseek/deepseek-v3",
				ProviderID:       "deepseek",
				Provider:         "DeepSeek",
				ModelID:          "deepseek-v3",
				Name:             "DeepSeek V3",
				SupportsThinking: false,
			},
			{
				Id:               "anthropic/claude-opus-4-7",
				ProviderID:       "anthropic",
				Provider:         "Anthropic",
				ModelID:          "claude-opus-4-7",
				Name:             "Claude Opus 4.7",
				SupportsThinking: true,
				ThinkingOptions: []llm.ThinkingOption{
					{ID: llm.ThinkingLow},
					{ID: llm.ThinkingMedium},
					{ID: llm.ThinkingHigh, IsDefault: true},
					{ID: llm.ThinkingXHigh},
					{ID: llm.ThinkingMax},
				},
			},
			{
				Id:               "fixed/single-level",
				ProviderID:       "fixed",
				Provider:         "Fixed",
				ModelID:          "single-level",
				Name:             "Fixed High",
				SupportsThinking: true,
				ThinkingOptions:  []llm.ThinkingOption{{ID: llm.ThinkingHigh, IsDefault: true}},
			},
		},
		ModelIdx: 0,
	}
	a.Prefs.ReduceMotion = "on"
	cp := a.EnsurePanes().Primary
	ps := a.ActivePaneScope()
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		theme.ApplyContextWithFont(p, "")
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Justify(s.End)).Children(func() {
			BuildModelTriggerFor(a, nil, false, cp)
		})
		BuildModelMenuFor(a, nil, a.MainWindow(), ps)
	}, 640, 480)
	defer tt.Close()

	// 1. 不支持思考的模型：触发器仅显示模型名，打开菜单后底部不渲染滑杆。
	tt.Frame()
	if err := tt.Click("DeepSeek V3"); err != nil {
		t.Fatalf("点击模型触发器失败：%v", err)
	}
	tt.Frame()
	if !ps.ModelMenu.Open {
		t.Fatal("模型菜单应打开")
	}
	if _, ok := tt.Find("调整推理强度"); ok {
		t.Fatalf("不支持推理的模型不应在底部渲染滑杆，texts=%q", tt.Texts())
	}

	// 2. 切到 5 档 Opus 模型并重开菜单：底部展示「推理强度」+ 点阵滑杆与 5 个刻度词（无「5 档」计数、无复位按钮）。
	ChooseModelForPane(a, nil, cp, 1)
	ps.ModelMenu.Open = true
	ps.SyncModelMenuSignals()
	tt.Frame()
	for _, want := range []string{"推理强度", "低", "中", "高", "超高", "最高"} {
		if !slices.Contains(tt.Texts(), want) {
			t.Fatalf("5 档模型底栏缺少 %q，texts=%q", want, tt.Texts())
		}
	}
	if tt.HasText("5 档") || tt.HasText("恢复默认") {
		t.Fatalf("底栏不应显示档数计数或复位按钮，texts=%q", tt.Texts())
	}

	// 3. 直接点击底部刻度「最高」与「低」，即时切档且菜单保持打开。
	if err := tt.Click("最高"); err != nil {
		t.Fatalf("直点刻度「最高」失败：%v", err)
	}
	tt.Frame()
	if !ps.ModelMenu.Open {
		t.Fatal("调整推理强度不应关闭模型菜单")
	}
	if got := ThinkingEffortForPane(a, nil, cp); got != llm.ThinkingMax {
		t.Fatalf("直点「最高」后档位应为 max，got=%q", got)
	}
	if err := tt.Click("低"); err != nil {
		t.Fatalf("直点刻度「低」失败：%v", err)
	}
	tt.Frame()
	if got := ThinkingEffortForPane(a, nil, cp); got != llm.ThinkingLow {
		t.Fatalf("直点「低」后档位应为 low，got=%q", got)
	}

	// 4. 仅单一固定档位模型：底栏滑杆应自动隐藏，不渲染多余控件。
	ChooseModelForPane(a, nil, cp, 2)
	tt.Frame()
	tt.Advance(20 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("调整推理强度"); ok {
		t.Fatalf("单一固定档位模型不应渲染滑杆，texts=%q", tt.Texts())
	}
	assertModelMenuReactiveClean(t, tt)
}

func TestModelMenuRailedMinimalEffortFooter(t *testing.T) {
	fiveOpts := []llm.ThinkingOption{
		{ID: llm.ThinkingLow},
		{ID: llm.ThinkingMedium},
		{ID: llm.ThinkingHigh, IsDefault: true},
		{ID: llm.ThinkingXHigh},
		{ID: llm.ThinkingMax},
	}
	a := &state.App{
		Models: []state.ComposerModel{
			{Id: "company/gpt-6.2", ProviderID: "company", Provider: "公司", ModelID: "gpt-6.2-sol", Name: "gpt-6.2-sol", SupportsThinking: true, ThinkingOptions: fiveOpts},
			{Id: "company/gpt-6.3", ProviderID: "company", Provider: "公司", ModelID: "gpt-6.3-astra", Name: "gpt-6.3-astra", SupportsThinking: true, ThinkingOptions: fiveOpts},
			{Id: "magpie/claude-opus", ProviderID: "magpie", Provider: "Magpie", ModelID: "claude-opus-4-7", Name: "Claude Opus 4.7", SupportsThinking: true, ThinkingOptions: fiveOpts},
			{Id: "magpie/claude-sonnet", ProviderID: "magpie", Provider: "Magpie", ModelID: "claude-sonnet-4-6", Name: "Claude Sonnet 4.6", SupportsThinking: true, ThinkingOptions: fiveOpts},
			{Id: "magpie/deepseek-v4", ProviderID: "magpie", Provider: "Magpie", ModelID: "deepseek-v4.1-flash", Name: "deepseek-v4.1-flash"},
			{Id: "magpie/glm-5", ProviderID: "magpie", Provider: "Magpie", ModelID: "glm-5.3-flash", Name: "glm-5.3-flash"},
			{Id: "acp/gemini-neon", ProviderID: "acp", Provider: "Antigravity (ACP)", ModelID: "gemini-neon", Name: "Gemini Neon", SupportsThinking: true, ThinkingOptions: fiveOpts},
			{Id: "acp/gemini-carbon", ProviderID: "acp", Provider: "Antigravity (ACP)", ModelID: "gemini-carbon", Name: "Gemini Carbon", SupportsThinking: true, ThinkingOptions: fiveOpts},
		},
		ModelIdx: 0,
	}
	a.Prefs.ReduceMotion = "on"
	cp := a.EnsurePanes().Primary
	ps := a.ActivePaneScope()
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		theme.ApplyContextWithFont(p, "")
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Justify(s.End)).Children(func() {
			BuildModelTriggerFor(a, nil, false, cp)
		})
		BuildModelMenuFor(a, nil, a.MainWindow(), ps)
	}, 800, 600)
	defer tt.Close()

	tt.Frame()
	if slices.Contains(tt.Texts(), "·") {
		t.Fatalf("模型名与推理强度之间不应渲染中点分隔符，texts=%q", tt.Texts())
	}
	if err := tt.Click("gpt-6.2-sol"); err != nil {
		t.Fatalf("点击模型触发器失败：%v", err)
	}
	tt.Frame()

	// 应保留左侧厂商筛选轨与 380px 弹层宽度。
	cardRect, ok := tt.Find("选择模型")
	if !ok {
		t.Fatalf("未找到模型弹层，texts=%q", tt.Texts())
	}
	if cardRect.W < modelMenuRailWidth-2 || cardRect.W > modelMenuRailWidth+2 {
		t.Fatalf("带左侧分组轨的模型弹层宽度应为 %v，got=%v", modelMenuRailWidth, cardRect.W)
	}
	if _, ok := tt.Find("全部模型"); !ok {
		t.Fatalf("未保留左侧厂商筛选轨「全部模型」按钮，texts=%q", tt.Texts())
	}

	// 底栏左侧「推理强度」与右侧 24px 胶囊滑杆同行对齐，自然收束滑杆宽度且无复位按钮。
	titleRect, ok := tt.Find("推理强度")
	if !ok {
		t.Fatalf("底栏缺少左侧「推理强度」标签，texts=%q", tt.Texts())
	}
	sliderRect, ok := tt.Find("调整推理强度")
	if !ok {
		t.Fatal("底栏缺少推理强度点阵滑杆")
	}
	if sliderRect.H < 23 || sliderRect.H > 25 {
		t.Fatalf("滑杆轨道高度应为 24px，got=%v", sliderRect.H)
	}
	if sliderRect.X <= titleRect.X+titleRect.W {
		t.Fatalf("「推理强度」应位于滑杆左侧收束宽度，title=%+v slider=%+v", titleRect, sliderRect)
	}
	if sliderRect.W > 305 {
		t.Fatalf("加前置标签后滑杆宽度应收束在 ~288px，got=%v", sliderRect.W)
	}

	// 点击中间偏右非精确锚点位置，应即时落定到最近离散档位（超高）且不回落。
	const insetX float32 = 11
	targetX := sliderRect.X + insetX + 0.72*(sliderRect.W-insetX*2)
	tt.ClickAt(ui.Point{X: targetX, Y: sliderRect.Y + sliderRect.H/2})
	tt.Frame()
	if got := ThinkingEffortForPane(a, nil, cp); got != llm.ThinkingXHigh {
		t.Fatalf("点击轨道 0.72 处应即时落定 xhigh，got=%q", got)
	}
	assertModelMenuReactiveClean(t, tt)
}

func TestEmptyModelsModelMenuNoPanic(t *testing.T) {
	a := &state.App{}
	ps := a.ActivePaneScope()
	ps.ModelMenu.Open = true
	ps.SyncModelMenuSignals()
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		theme.ApplyContextWithFont(p, "")
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildModelMenuFor(a, nil, a.MainWindow(), ps)
		})
	}, 600, 400)
	defer tt.Close()
	tt.Frame()
	if _, ok := tt.Find("调整推理强度"); ok {
		t.Fatal("空模型列表不应渲染推理强度滑杆")
	}
	assertModelMenuReactiveClean(t, tt)
}

func TestModelMenuEffortFooterPersistentSevenStops(t *testing.T) {
	sevenOpts := []llm.ThinkingOption{
		{ID: llm.ThinkingLow},
		{ID: llm.ThinkingMedium},
		{ID: llm.ThinkingHigh},
		{ID: llm.ThinkingXHigh},
		{ID: llm.ThinkingMax, IsDefault: true},
		{ID: llm.ThinkingUltra},
		{ID: llm.ThinkingPersistent},
	}
	a := &state.App{
		Models: []state.ComposerModel{
			{Id: "codex/gpt-6.3-astra", ProviderID: "codex", Provider: "Codex CLI", ModelID: "gpt-6.3-astra", Name: "GPT-6.3-Astra", SupportsThinking: true, ThinkingOptions: sevenOpts},
			{Id: "anthropic/claude-sonnet-5.5", ProviderID: "anthropic", Provider: "Anthropic", ModelID: "claude-sonnet-5.5", Name: "Claude Sonnet 5.5", SupportsThinking: true, ThinkingOptions: sevenOpts},
			{Id: "anthropic/claude-opus-5", ProviderID: "anthropic", Provider: "Anthropic", ModelID: "claude-opus-5", Name: "Claude Opus 5", SupportsThinking: true, ThinkingOptions: sevenOpts},
			{Id: "openai/gpt-6.2", ProviderID: "openai", Provider: "OpenAI", ModelID: "gpt-6.2", Name: "GPT-6.2", SupportsThinking: true, ThinkingOptions: sevenOpts},
			{Id: "openai/gpt-6.1", ProviderID: "openai", Provider: "OpenAI", ModelID: "gpt-6.1", Name: "GPT-6.1", SupportsThinking: true, ThinkingOptions: sevenOpts},
			{Id: "google/gemini-3", ProviderID: "google", Provider: "Google", ModelID: "gemini-3", Name: "Gemini 3", SupportsThinking: true, ThinkingOptions: sevenOpts},
			{Id: "deepseek/v4", ProviderID: "deepseek", Provider: "DeepSeek", ModelID: "deepseek-v4", Name: "DeepSeek V4"},
			{Id: "zai/glm-5", ProviderID: "zai", Provider: "ZAI", ModelID: "glm-5", Name: "GLM-5"},
		},
		ModelIdx: 0,
	}
	a.Prefs.ReduceMotion = "on"
	cp := a.EnsurePanes().Primary
	ps := a.ActivePaneScope()
	p := theme.Compute(true, s.Hex("#339cff"), 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		theme.ApplyContextWithFont(p, "")
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Justify(s.End)).Children(func() {
			BuildModelTriggerFor(a, nil, false, cp)
		})
		BuildModelMenuFor(a, nil, a.MainWindow(), ps)
	}, 800, 600)
	defer tt.Close()

	tt.Frame()
	if err := tt.Click("GPT-6.3-Astra"); err != nil {
		t.Fatalf("打开模型菜单失败：%v", err)
	}
	tt.Frame()

	for _, want := range []string{"低", "中", "高", "超高", "最高", "极致", "持久"} {
		if !slices.Contains(tt.Texts(), want) {
			t.Fatalf("7 档模型底栏缺少本地化刻度 %q，texts=%q", want, tt.Texts())
		}
	}
	ultraRect, okU := tt.Find("极致")
	persistRect, okP := tt.Find("持久")
	if !okU || !okP {
		t.Fatalf("未定位到「极致」或「持久」刻度：okU=%v okP=%v", okU, okP)
	}
	if ultraRect.X+ultraRect.W > persistRect.X-3 {
		t.Fatalf("「极致」与「持久」存在重叠风险：ultra=%+v persistent=%+v", ultraRect, persistRect)
	}
	if err := tt.Click("持久"); err != nil {
		t.Fatalf("点击「持久」刻度失败：%v", err)
	}
	tt.Frame()
	if got := ThinkingEffortForPane(a, nil, cp); got != llm.ThinkingPersistent {
		t.Fatalf("点击「持久」后档位应为 persistent，got=%q", got)
	}
	assertModelMenuReactiveClean(t, tt)
}
