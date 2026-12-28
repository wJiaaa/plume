// home_backdrop_test.go 验证首页背景的颜色、小图、图层与吉祥物小帽转换，以及内容没变时还是同一份。
package nativeslots

import (
	"image/color"
	"reflect"
	"testing"

	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/atoms/mascot/pixelfox"
	"plume/internal/ui/engines/backdrop"
)

func rainSpec(count int) *uischema.HomeBackdropSpec {
	return &uischema.HomeBackdropSpec{
		Inks:    []uischema.BackdropInk{{Key: "d", Light: "#123", Dark: "#A1B2C380"}, {Key: "e", Light: "#000000", Dark: "#ffffff", Twinkle: true}},
		Sprites: []uischema.BackdropSprite{{ID: "drop", Rows: []string{".dd", "ede"}}, {ID: "cap", Rows: []string{"d.", "de"}, Glow: "e"}},
		Layers: []uischema.BackdropLayer{
			{Motion: uischema.BackdropFall, Sprites: []string{"drop"}, Count: count, MinSpeed: 2, MaxSpeed: 4, SettleInk: "e"},
			{Motion: uischema.BackdropStill, Place: uischema.BackdropLedge, Sprites: []string{"cap"}, Anchors: []uischema.BackdropAnchor{{From: uischema.BackdropRight, X: 50, Y: 25}}},
			{Motion: uischema.BackdropStill, Place: uischema.BackdropTop, Sprites: []string{"drop"}, Repeat: true},
		},
		MascotHat: "cap",
	}
}

func TestHomeBackdropCompilerKeepsUnchangedScene(t *testing.T) {
	var c HomeBackdropCompiler
	if c.Compile(nil) != nil || c.CompileHat(nil) != nil {
		t.Fatal("no document, no backdrop")
	}
	first := c.Compile(rainSpec(5))
	if first == nil || c.Compile(nil) != nil || c.Compile(rainSpec(5)) != first {
		t.Fatal("an equal document must give back the same scene")
	}
	hat := c.CompileHat(rainSpec(5))
	if hat == nil || c.CompileHat(rainSpec(5)) != hat {
		t.Fatal("an equal document must give back the same hat")
	}
	if next := c.Compile(rainSpec(6)); next == first || next.Layers[0].Count != 6 {
		t.Fatalf("a changed document must produce a new scene, got %+v", next)
	}
}

func TestCompileHomeBackdrop(t *testing.T) {
	scene := compileHomeBackdrop(rainSpec(3))
	if want := []backdrop.SceneInk{
		{Light: color.NRGBA{R: 0x11, G: 0x22, B: 0x33, A: 255}, Dark: color.NRGBA{R: 0xA1, G: 0xB2, B: 0xC3, A: 0x80}},
		{Light: color.NRGBA{A: 255}, Dark: color.NRGBA{R: 255, G: 255, B: 255, A: 255}, Twinkle: true},
	}; !reflect.DeepEqual(scene.Inks, want) {
		t.Errorf("inks = %+v", scene.Inks)
	}
	runs := []backdrop.SceneRun{
		{X: 1, Y: 0, W: 2, Ink: 0}, {X: 0, Y: 1, W: 1, Ink: 1}, {X: 1, Y: 1, W: 1, Ink: 0}, {X: 2, Y: 1, W: 1, Ink: 1},
	}
	if sp := scene.Sprites[0]; sp.W != 3 || sp.H != 2 || sp.Glow != -1 || !reflect.DeepEqual(sp.Runs, runs) {
		t.Errorf("sprite = %+v", sp)
	}
	if sp := scene.Sprites[1]; sp.W != 2 || sp.H != 2 || sp.Glow != 1 || len(sp.Runs) != 3 {
		t.Errorf("cap = %+v", sp)
	}
	if scene.Layers[0].SettleInk != 1 || scene.Layers[1].SettleInk != -1 {
		t.Errorf("settle inks = %d, %d", scene.Layers[0].SettleInk, scene.Layers[1].SettleInk)
	}
	if l := scene.Layers[1]; l.Place != backdrop.SceneLedge || l.Repeat || l.Anchors[0] != (backdrop.SceneAnchor{From: backdrop.SceneRight, X: 50, Y: 25}) {
		t.Errorf("standing layer = %+v", l)
	}
	if l := scene.Layers[2]; l.Place != backdrop.SceneTop || !l.Repeat || len(l.Anchors) != 0 {
		t.Errorf("trim layer = %+v", l)
	}
}

func TestCompileMascotHat(t *testing.T) {
	want := &pixelfox.Hat{W: 2, H: 2, Cells: []byte{1, 0, 1, 2}, Inks: []pixelfox.HatInk{
		{Light: color.RGBA{R: 0x11, G: 0x22, B: 0x33, A: 255}, Dark: color.RGBA{R: 0xA1, G: 0xB2, B: 0xC3, A: 0x80}},
		{Light: color.RGBA{A: 255}, Dark: color.RGBA{R: 255, G: 255, B: 255, A: 255}},
	}}
	spec := rainSpec(3)
	if got := compileMascotHat(spec); !reflect.DeepEqual(got, want) {
		t.Errorf("hat = %+v, want %+v", got, want)
	}
	spec.MascotHat = ""
	if got := compileMascotHat(spec); got != nil {
		t.Errorf("no hat was asked for, got %+v", got)
	}
}
