package skinstudio

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/skinstudio"
	"plume/internal/core/skinstudio/background"
	"plume/internal/ui/tokens/theme"
)

func makeBackdropTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 16), G: uint8(y * 16), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestSkinStudioBackdropCardAndLayerRender(t *testing.T) {
	dir := t.TempDir()
	raw := makeBackdropTestPNG(t)
	savedFile, err := background.SaveGlobalImage(dir, raw)
	if err != nil {
		t.Fatalf("save global image: %v", err)
	}

	app := &state.App{
		DataDir: dir,
		Prefs: state.Preferences{
			Grain: "grain",
			ChatBackground: &state.ChatBackgroundPrefs{
				File:     savedFile,
				Fit:      string(background.FitCover),
				Strength: background.DefaultStrength,
				Effect:   string(background.EffectDither),
			},
		},
	}
	app.Bus.NotifyPopoutWindows = func() {}
	InitSkinStudio(app)

	// 验证面板卡片与 3 个作用域背景层均可无错真渲染
	p := theme.Compute(false, ui.RGB(59, 130, 246), 0.6)
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c.Key("root")).Fill().Children(func() {
			BuildBackdropLayer(app, c, p, "outer")
			BuildBackdropLayer(app, c, p, "new_chat")
			BuildBackdropLayer(app, c, p, "in_chat")
			BuildSkinStudioPane(app, c, &state.PanelTab{Id: 1, Kind: state.PanelSkinStudio}, p)
		})
	}, 420, 640)
	tester.Frame()

	// 验证皮肤背景槽优先级高于全局图且互不覆盖
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
	skin := skinstudio.BuiltinPresets()[0].ToSkin()
	skin.Name = "BG Priority Skin"
	skin.Background = &background.SkinBackground{
		DataURL:  dataURL,
		Fit:      background.FitTile,
		Strength: 0.38,
		Effect:   background.EffectScanlines,
	}
	if _, err := app.SkinStudio.Store.Save(skin, true); err != nil {
		t.Fatalf("save skin: %v", err)
	}
	(&view{App: app}).syncSkinStudioSnapshot()
	skinKey, skinBG := (&view{App: app}).activeSkinBackground()
	eff, ok := background.ResolveEffective(dir, skinKey, skinBG, (&view{App: app}).resolveGlobalBackgroundConfig(), background.ScopeNewChat)
	if !ok || !eff.FromSkin || eff.Effect != background.EffectScanlines {
		t.Fatalf("expected skin bg priority, got ok=%v eff=%+v", ok, eff)
	}
	if app.Prefs.ChatBackground == nil || app.Prefs.ChatBackground.File != savedFile {
		t.Fatalf("global background slot should remain untouched, got %+v", app.Prefs.ChatBackground)
	}
	tester.Frame()
}
