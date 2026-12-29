// effort_footer_test.go 验证单入口模型触发器、左侧分组轨以及底栏极简 25×3 点阵滑杆与刻度直选行为。
package modelmenu

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func TestModelMenuEffortFooterVisibilityAndDirectStopSelection(t *testing.T) {
	a := &state.App{
		Models: []pane.ComposerModel{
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
	a.Prefs.SetReduceMotion("on")
	cp := a.EnsurePanes().Primary
	ps := a.ActivePaneScope()
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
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
	if !ps.ModelMenu.IsOpen() {
		t.Fatal("模型菜单应打开")
	}
	if _, ok := tt.Find("调整推理强度"); ok {
		t.Fatalf("不支持推理的模型不应在底部渲染滑杆，texts=%q", tt.Texts())
	}

	// 2. 切到 5 档 Opus 模型并重开菜单：底部展示「推理强度」+ 点阵滑杆与 5 个刻度词（无「5 档」计数、无复位按钮）。
	ChooseModelForPane(a, nil, cp, 1)
	ps.ModelMenu.SetOpen(true)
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
	if !ps.ModelMenu.IsOpen() {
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
		Models: []pane.ComposerModel{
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
	a.Prefs.SetReduceMotion("on")
	cp := a.EnsurePanes().Primary
	ps := a.ActivePaneScope()
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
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
	ps.ModelMenu.SetOpen(true)
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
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
		Models: []pane.ComposerModel{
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
	a.Prefs.SetReduceMotion("on")
	cp := a.EnsurePanes().Primary
	ps := a.ActivePaneScope()
	p := theme.Compute(true, s.Hex("#339cff"), 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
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

func TestModelMenuEffortNextTurnHintLifecycleAndSplitIsolation(t *testing.T) {
	fiveOpts := []llm.ThinkingOption{
		{ID: llm.ThinkingLow},
		{ID: llm.ThinkingMedium},
		{ID: llm.ThinkingHigh, IsDefault: true},
		{ID: llm.ThinkingXHigh},
		{ID: llm.ThinkingMax},
	}
	a := &state.App{
		Models: []pane.ComposerModel{
			{
				Id:               "anthropic/claude-opus-4-7",
				ProviderID:       "anthropic",
				Provider:         "Anthropic",
				ModelID:          "claude-opus-4-7",
				Name:             "Claude Opus 4.7",
				SupportsThinking: true,
				ThinkingOptions:  fiveOpts,
			},
		},
		CurrentID: "s-main",
		ModelIdx:  0,
	}
	a.Prefs.SetReduceMotion("on")
	a.ReplaceSessionList([]session.Summary{
		{ID: "s-main", Model: "anthropic/claude-opus-4-7"},
		{ID: "s-split", Model: "anthropic/claude-opus-4-7"},
	})
	mainView := &state.SessionView{Id: "s-main"}
	splitView := &state.SessionView{Id: "s-split", Cancel: func() {}}
	a.AttachSessionView("s-main", mainView)
	a.AttachSessionView("s-split", splitView)

	panes := a.EnsurePanes()
	panes.Primary.SessionID = "s-main"
	secondary, _ := panes.OpenSecondary("s-split")

	mainScope := a.MainWindow().EnsurePane(panes.Primary)
	splitScope := a.MainWindow().EnsurePane(secondary)
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Gap(24), s.Align(s.End)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Align(s.Start)).Children(func() {
				BuildModelTriggerFor(a, nil, false, panes.Primary)
			})
			ui.Column().Style(s.Grow(1), s.Align(s.Start)).Children(func() {
				BuildModelTriggerFor(a, nil, false, secondary)
			})
		})
		BuildModelMenuFor(a, nil, a.MainWindow(), mainScope)
		BuildModelMenuFor(a, nil, a.MainWindow(), splitScope)
	}, 760, 480)
	defer tt.Close()

	// 4.1 + 4.3：当前主会话空闲，而分屏中另一个会话 s-split 正在运行 -> 主会话打开菜单不应显示提示。
	tt.Frame()
	mainScope.ModelMenu.SetOpen(true)
	tt.Frame()
	if tt.HasText("下一轮生效") {
		t.Fatalf("空闲会话打开菜单不应显示「下一轮生效」（分屏另一会话运行不应串扰），texts=%q", tt.Texts())
	}
	idleCard, ok := tt.Find("选择模型")
	if !ok {
		t.Fatalf("空闲态未找到模型菜单卡片，texts=%q", tt.Texts())
	}

	// 4.1：主会话开始运行 -> 菜单中出现「下一轮生效」，卡片高度增加。
	mainView.Cancel = func() {}
	a.ViewSignal("s-main", mainView).BumpRunning()
	tt.Frame()
	if !tt.HasText("下一轮生效") {
		t.Fatalf("运行中打开菜单应显示「下一轮生效」，texts=%q", tt.Texts())
	}
	runningCard, ok := tt.Find("选择模型")
	if !ok {
		t.Fatalf("运行态未找到模型菜单卡片，texts=%q", tt.Texts())
	}
	if runningCard.H <= idleCard.H+4 {
		t.Fatalf("运行态底部多出一行提示后卡片高度应高于空闲态：idleH=%.1f runningH=%.1f", idleCard.H, runningCard.H)
	}

	// 验证英文 locale 文案。
	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText("Applies from the next turn") {
		t.Fatalf("英文界面运行中应显示「Applies from the next turn」，texts=%q", tt.Texts())
	}
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 4.2：菜单保持打开时这一轮结束 -> 提示消失且恢复空闲高度（不占位置）。
	mainView.Cancel = nil
	a.ViewSignal("s-main", mainView).BumpRunning()
	tt.Frame()
	if tt.HasText("下一轮生效") {
		t.Fatalf("运行结束后菜单内的「下一轮生效」应立即消失，texts=%q", tt.Texts())
	}
	afterEndCard, ok := tt.Find("选择模型")
	if !ok {
		t.Fatalf("结束后未找到模型菜单卡片，texts=%q", tt.Texts())
	}
	if afterEndCard.H != idleCard.H {
		t.Fatalf("提示隐藏后不应占位置：idleH=%.1f afterEndH=%.1f", idleCard.H, afterEndCard.H)
	}

	// 隐藏后再次开始运行应恢复显示。
	mainView.Cancel = func() {}
	a.ViewSignal("s-main", mainView).BumpRunning()
	tt.Frame()
	if !tt.HasText("下一轮生效") {
		t.Fatalf("再次开始运行后「下一轮生效」应恢复显示，texts=%q", tt.Texts())
	}

	// 4.3 反向核对：关闭主窗格菜单、打开运行中的分屏次窗格菜单 -> 显示提示；次窗格结束 -> 消失。
	mainScope.ModelMenu.SetOpen(false)
	splitScope.ModelMenu.SetOpen(true)
	tt.Frame()
	if !tt.HasText("下一轮生效") {
		t.Fatalf("分屏运行中会话打开菜单应显示「下一轮生效」，texts=%q", tt.Texts())
	}
	splitView.Cancel = nil
	a.ViewSignal("s-split", splitView).BumpRunning()
	tt.Frame()
	if tt.HasText("下一轮生效") {
		t.Fatalf("分屏会话运行结束后提示应消失，texts=%q", tt.Texts())
	}
	assertModelMenuReactiveClean(t, tt)
}

func TestModelMenuEffortHintVisualShots(t *testing.T) {
	fiveOpts := []llm.ThinkingOption{
		{ID: llm.ThinkingLow},
		{ID: llm.ThinkingMedium},
		{ID: llm.ThinkingHigh, IsDefault: true},
		{ID: llm.ThinkingXHigh},
		{ID: llm.ThinkingMax},
	}
	shotDir := strings.TrimSpace(os.Getenv("PLUME_EFFORT_HINT_SHOT_DIR"))
	cases := []struct {
		name    string
		dark    bool
		running bool
	}{
		{name: "model-menu-effort-idle-light", dark: false, running: false},
		{name: "model-menu-effort-running-light", dark: false, running: true},
		{name: "model-menu-effort-idle-dark", dark: true, running: false},
		{name: "model-menu-effort-running-dark", dark: true, running: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &state.App{
				Models: []pane.ComposerModel{
					{Id: "openai/gpt-5.4", ProviderID: "openai", Provider: "OpenAI", ModelID: "gpt-5.4", Name: "GPT-5.4", ContextTokens: 400_000, SupportsThinking: true, ThinkingOptions: fiveOpts},
					{Id: "anthropic/claude-opus-4-7", ProviderID: "anthropic", Provider: "Anthropic", ModelID: "claude-opus-4-7", Name: "Claude Opus 4.7", ContextTokens: 200_000, SupportsThinking: true, ThinkingOptions: fiveOpts},
					{Id: "anthropic/claude-sonnet-4-6", ProviderID: "anthropic", Provider: "Anthropic", ModelID: "claude-sonnet-4-6", Name: "Claude Sonnet 4.6", ContextTokens: 200_000, SupportsThinking: true, ThinkingOptions: fiveOpts},
				},
				CurrentID: "s-shot",
				ModelIdx:  0,
			}
			a.Prefs.SetReduceMotion("on")
			a.ReplaceSessionList([]session.Summary{{ID: "s-shot", Model: "openai/gpt-5.4"}})
			sv := &state.SessionView{Id: "s-shot"}
			if tc.running {
				sv.Cancel = func() {}
			}
			a.AttachSessionView("s-shot", sv)
			cp := a.EnsurePanes().Primary
			cp.SessionID = "s-shot"
			ps := a.ActivePaneScope()
			p := theme.Compute(tc.dark, s.Hex("#339cff"), 0.5)
			p.Reduced = true

			tt := ui.NewTester(func() {
				theme.Bind(theme.StaticReader(p))
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(24), s.Justify(s.End)).Children(func() {
					BuildModelTriggerFor(a, nil, false, cp)
				})
				BuildModelMenuFor(a, nil, a.MainWindow(), ps)
			}, 440, 420)
			defer tt.Close()

			tt.Frame()
			ps.ModelMenu.SetOpen(true)
			tt.Frame()
			tt.Advance(20 * time.Millisecond)
			tt.Frame()

			if got := tt.HasText("下一轮生效"); got != tc.running {
				t.Fatalf("%s: HasText(下一轮生效) = %v, want %v", tc.name, got, tc.running)
			}
			if shotDir != "" {
				if err := os.MkdirAll(shotDir, 0o755); err != nil {
					t.Fatal(err)
				}
				f, err := os.Create(filepath.Join(shotDir, tc.name+".png"))
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, tt.Image()); err != nil {
					_ = f.Close()
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
			}
			assertModelMenuReactiveClean(t, tt)
		})
	}
}
