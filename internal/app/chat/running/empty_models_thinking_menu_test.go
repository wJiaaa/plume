// empty_models_thinking_menu_test.go 验证空模型列表渲染思考菜单时自动关闭防止越界。
package running_test

import (
	"testing"

	"github.com/egoist/mygo/ui"

	chatrun "plume/internal/app/chat/running"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
)

func TestEmptyModelsThinkingMenuNoPanic(t *testing.T) {
	a := &state.App{
		Overlays: state.OverlayUIState{ThinkingMenuOpen: true},
	}
	if m := a.CurrentComposerModel(0); m.Id != "" {
		t.Fatalf("空模型列表应返回零值 ComposerModel，实际 %+v", m)
	}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Children(func() {
			chatrun.BuildThinkingMenu(a, &chatrun.Host{}, c, p)
		})
	}, 600, 400)
	tt.Frame()
	if a.Overlays.ThinkingMenuOpen {
		t.Fatal("空模型列表渲染思考菜单时应自动关闭 ThinkingMenuOpen 防止越界")
	}
}
