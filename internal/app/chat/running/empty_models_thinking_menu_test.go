// empty_models_thinking_menu_test.go 验证空模型列表与不可调推理强度模型渲染思考按钮与菜单时的隐藏与防越界保护。
package running_test

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chatrun "plume/internal/app/chat/running"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/ui/tokens/theme"
)

func assertCleanReactiveExt(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("Untracked signal reads: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("OwnedWrites detected: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("StaticEffects detected: %v", got)
	}
}

func TestEmptyModelsThinkingMenuNoPanic(t *testing.T) {
	a := &state.App{}
	ps := a.ActivePaneScope()
	ps.ThinkingOpen = true
	if m := a.CurrentComposerModel(0); m.Id != "" {
		t.Fatalf("空模型列表应返回零值 ComposerModel，实际 %+v", m)
	}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				chatrun.BuildThinkingMenu(a, &chatrun.Host{})
			})
		})
	}, 600, 400)
	tt.Frame()
	if ps.ThinkingOpen {
		t.Fatal("空模型列表渲染思考菜单时应自动关闭 ThinkingMenuOpen 防止越界")
	}
	assertCleanReactiveExt(t, tt)
}

func TestThinkingTriggerAndMenuHiddenForNonAdjustableModel(t *testing.T) {
	a := &state.App{
		Models: []state.ComposerModel{
			{
				Id:               "antigravity/gemini-pro-orchestrator-neon",
				ProviderID:       "antigravity",
				Provider:         "Antigravity (ACP)",
				ModelID:          "gemini-pro-orchestrator-neon",
				Name:             "Orchestrator (Neon)",
				SupportsThinking: false,
			},
			{
				Id:               "antigravity/gemini-4-neon",
				ProviderID:       "antigravity",
				Provider:         "Antigravity (ACP)",
				ModelID:          "gemini-4-neon",
				Name:             "Gemini Neon",
				SupportsThinking: true,
				ThinkingOptions: []llm.ThinkingOption{
					{ID: llm.ThinkingLow},
					{ID: llm.ThinkingMedium},
					{ID: llm.ThinkingHigh, IsDefault: true},
					{ID: llm.ThinkingXHigh},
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
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
				chatrun.BuildThinkingTriggerFor(a, &chatrun.Host{}, false, cp)
				chatrun.BuildThinkingMenuFor(a, &chatrun.Host{}, a.MainWindow(), ps)
			})
		})
	}, 600, 400)
	defer tt.Close()

	// 1. 编排器模型（SupportsThinking=false）应直接隐藏推理强度按钮，不显示「关」。
	tt.Frame()
	if len(tt.Texts()) != 0 {
		t.Fatalf("不可调推理强度模型不应渲染推理强度按钮，texts=%q", tt.Texts())
	}
	if cp.ThinkingBtnHandle.Valid() {
		t.Fatal("隐藏推理强度按钮时 ThinkingBtnHandle 应失效")
	}

	// 2. 切到支持多档推理的 Gemini Neon 后，按钮恢复显示且弹层可正常打开。
	chatmodelmenu.ChooseModelForPane(a, nil, cp, 1)
	tt.Frame()
	if len(tt.Texts()) == 0 || !cp.ThinkingBtnHandle.Valid() {
		t.Fatalf("切到支持多档推理的模型后应显示推理强度按钮，texts=%q valid=%v", tt.Texts(), cp.ThinkingBtnHandle.Valid())
	}
	ps.ThinkingOpen = true
	ps.SyncThinkingSignals()
	tt.Frame()
	hasSlider := false
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleSlider {
			hasSlider = true
			break
		}
	}
	if !hasSlider {
		t.Fatalf("打开推理强度弹层后应渲染滑杆控件，texts=%q", tt.Texts())
	}

	// 3. 弹层打开期间切回不可调模型，应同步隐藏按钮并自动收起弹层、清空按钮句柄。
	chatmodelmenu.ChooseModelForPane(a, nil, cp, 0)
	tt.Frame()
	tt.Frame()
	if ps.ThinkingOpen {
		t.Fatal("切到不可调推理强度模型后应自动关闭已打开的推理强度弹层")
	}
	if len(tt.Texts()) != 0 {
		t.Fatalf("切回编排器模型后不应残留推理按钮或弹层文案，texts=%q", tt.Texts())
	}
	if cp.ThinkingBtnHandle.Valid() {
		t.Fatal("隐藏推理按钮后应清理 ThinkingBtnHandle")
	}

	// 4. 仅有单一固定档位的模型同样隐藏推理按钮。
	chatmodelmenu.ChooseModelForPane(a, nil, cp, 2)
	tt.Frame()
	if len(tt.Texts()) != 0 {
		t.Fatalf("仅有单一固定推理档位的模型不应渲染推理按钮，texts=%q", tt.Texts())
	}
	assertCleanReactiveExt(t, tt)
}
