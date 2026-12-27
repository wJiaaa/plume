// home_backdrop_test.go 验证首页背景的颜色、小图与图层转换，以及内容没变时还是同一份。
package nativeslots

import (
	"image/color"
	"reflect"
	"testing"

	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/engines/backdrop"
)

func rainSpec(count int) *uischema.HomeBackdropSpec {
	return &uischema.HomeBackdropSpec{
		Inks:    []uischema.BackdropInk{{Key: "d", Light: "#123", Dark: "#A1B2C380"}, {Key: "e", Light: "#000000", Dark: "#ffffff"}},
		Sprites: []uischema.BackdropSprite{{ID: "drop", Rows: []string{".dd", "ede"}}},
		Layers: []uischema.BackdropLayer{
			{Motion: uischema.BackdropFall, Sprites: []string{"drop"}, Count: count, MinSpeed: 2, MaxSpeed: 4, SettleInk: "e"},
			{Motion: uischema.BackdropStill, Sprites: []string{"drop"}, Anchors: []uischema.BackdropAnchor{{X: -50, Y: 25}}},
		},
	}
}

func TestHomeBackdropCompilerKeepsUnchangedScene(t *testing.T) {
	var c HomeBackdropCompiler
	if c.Compile(nil) != nil {
		t.Fatal("no document, no backdrop")
	}
	first := c.Compile(rainSpec(5))
	if first == nil || c.Compile(nil) != nil || c.Compile(rainSpec(5)) != first {
		t.Fatal("an equal document must give back the same scene")
	}
	if next := c.Compile(rainSpec(6)); next == first || next.Layers[0].Count != 6 {
		t.Fatalf("a changed document must produce a new scene, got %+v", next)
	}
}

func TestCompileHomeBackdrop(t *testing.T) {
	scene := compileHomeBackdrop(rainSpec(3))
	if want := []backdrop.SceneInk{
		{Light: color.NRGBA{R: 0x11, G: 0x22, B: 0x33, A: 255}, Dark: color.NRGBA{R: 0xA1, G: 0xB2, B: 0xC3, A: 0x80}},
		{Light: color.NRGBA{A: 255}, Dark: color.NRGBA{R: 255, G: 255, B: 255, A: 255}},
	}; !reflect.DeepEqual(scene.Inks, want) {
		t.Errorf("inks = %+v", scene.Inks)
	}
	if want := (backdrop.SceneSprite{W: 3, H: 2, Runs: []backdrop.SceneRun{
		{X: 1, Y: 0, W: 2, Ink: 0}, {X: 0, Y: 1, W: 1, Ink: 1}, {X: 1, Y: 1, W: 1, Ink: 0}, {X: 2, Y: 1, W: 1, Ink: 1},
	}}); !reflect.DeepEqual(scene.Sprites[0], want) {
		t.Errorf("sprite = %+v", scene.Sprites[0])
	}
	if scene.Layers[0].SettleInk != 1 || scene.Layers[1].SettleInk != -1 {
		t.Errorf("settle inks = %d, %d", scene.Layers[0].SettleInk, scene.Layers[1].SettleInk)
	}
	if a := scene.Layers[1].Anchors[0]; a.X != -0.5 || a.Y != 0.25 {
		t.Errorf("anchor = %+v", a)
	}
}
