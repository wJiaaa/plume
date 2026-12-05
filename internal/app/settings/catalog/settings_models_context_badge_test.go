package catalog_test

import (
	"testing"

	"github.com/egoist/mygo/ui"

	setcatalog "plume/internal/app/settings/catalog"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func TestImageModelRowReservesUnpaintedContextColumn(t *testing.T) {
	a := &state.App{}
	chat := llm.ProviderModel{ModelID: "chat", ContextWindow: 128000}
	image := llm.ProviderModel{ModelID: "gpt-image-1", ContextWindow: chat.ContextWindow}
	provider := llm.ProviderConfig{ID: "relay"}
	for _, dark := range []bool{false, true} {
		tester := ui.NewTester(func(c *ui.Context) {
			p := kit.PlumePalette(dark, ui.RGB(40, 120, 220), 1)
			ui.Column(c).Fill().Background(p.Card).Children(func() {
				for _, model := range []llm.ProviderModel{chat, image} {
					setcatalog.BuildProviderModelRow(a, &setcatalog.Host{}, c, provider, model, false, false, p, locales.In(c.Locale()))
				}
			})
		}, 640, 120)
		label := locales.ProviderModelsTestOne() + " "
		chatButton, chatOK := tester.Find(label + chat.ModelID)
		imageButton, imageOK := tester.Find(label + image.ModelID)
		value, valueOK := tester.Find(kit.FormatWindow(chat.ContextWindow))
		if !chatOK || !imageOK || !valueOK || chatButton.X != imageButton.X {
			t.Fatalf("上下文值或测试按钮缺失、错位：%v, %v, %v", value, chatButton, imageButton)
		}
		// 用聊天行的窗口文字定位同列，检查生图行在整段徽标高度上都是行底色。
		render := tester.Image()
		x := int(value.X + value.W/2)
		y := int(imageButton.Y + imageButton.H/2)
		background := render.RGBAAt(int(imageButton.X)-3, y)
		for dy := -10; dy <= 10; dy++ {
			if got := render.RGBAAt(x, y+dy); got != background {
				t.Fatalf("深色=%v：生图行上下文列仍被绘制，像素 (%d,%d)=%v，行底色=%v", dark, x, y+dy, got, background)
			}
		}
	}
}
