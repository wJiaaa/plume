// home_backdrop_test.go 验证首页背景在真实主壳里的全过程：随文档淡入淡出、只在首页出现、不压输入框、失焦一阵子与减弱动效时停住。
package shell

import (
	"context"
	"image"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginui"
	"plume/internal/app/state"
	"plume/internal/plugin/builtin/ops/festival"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/engines/pluginsurface"
)

func homeBackdropSurface(rev uint64, count int) pluginsurface.Surface {
	doc := uischema.Document{
		SchemaVersion: uischema.SchemaVersion, Slot: uischema.SlotHomeBackdrop, ID: "rain", Title: "Rain", Disabled: count == 0,
	}
	if count > 0 {
		doc.HomeBackdrop = &uischema.HomeBackdropSpec{
			Inks:    []uischema.BackdropInk{{Key: "d", Light: "#ff00ff", Dark: "#ff00ff"}},
			Sprites: []uischema.BackdropSprite{{ID: "drop", Rows: []string{"dd", "dd", "dd"}}},
			Layers:  []uischema.BackdropLayer{{Motion: uischema.BackdropFall, Sprites: []string{"drop"}, Count: count, MinSpeed: 20, MaxSpeed: 30}},
		}
	}
	return pluginsurface.Surface{Owner: "market.rain", Generation: "g1", SurfaceID: "ext:market.rain:rain", SlotID: "rain", Revision: rev, Document: doc}
}

// newHomeBackdropHarness 接上插件界面适配器，但不启动任何插件，画面只取决于测试自己放进去的文档。
func newHomeBackdropHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.app.extUI = pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{Surfaces: h.app.PluginSurfaces})
	return h
}

func isBackdropPink(img *image.RGBA, x, y int) bool {
	c := img.RGBAAt(x, y)
	return int(c.R) > int(c.G)+60 && int(c.B) > int(c.G)+60
}

func countBackdropPink(img *image.RGBA) (n int) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if isBackdropPink(img, x, y) {
				n++
			}
		}
	}
	return n
}

func (h *harness) playHomeBackdrop(d time.Duration) *image.RGBA {
	for ; d > 0; d -= 40 * time.Millisecond {
		h.tester.Advance(40 * time.Millisecond)
		h.tester.Frame()
	}
	return h.tester.Image()
}

func TestHomeBackdropFollowsItsDocument(t *testing.T) {
	h := newHomeBackdropHarness(t)
	h.settle()
	if n := countBackdropPink(h.playHomeBackdrop(200 * time.Millisecond)); n != 0 {
		t.Fatalf("%d pixels before any document", n)
	}

	h.app.PluginSurfaces.SetSurfaces([]pluginsurface.Surface{homeBackdropSurface(1, 30)})
	h.settle()
	img := h.playHomeBackdrop(2 * time.Second)
	shown := countBackdropPink(img)
	if shown < 100 {
		t.Fatalf("backdrop painted %d pixels", shown)
	}
	card := h.app.ActivePane().EnsureComposer().ComposerHandle.Bounds()
	scale := float32(img.Bounds().Dx()) / 1240
	for y := int((card.Y + 6) * scale); y < int((card.Y+card.H)*scale); y++ {
		for x := int(card.X * scale); x < int((card.X+card.W)*scale); x++ {
			if isBackdropPink(img, x, y) {
				t.Fatalf("backdrop covers the composer at (%d, %d)", x, y)
			}
		}
	}

	h.app.PluginSurfaces.SetSurfaces([]pluginsurface.Surface{homeBackdropSurface(2, 0)})
	h.settle()
	if n := countBackdropPink(h.playHomeBackdrop(time.Second)); n != 0 {
		t.Fatalf("%d pixels left after the document was disabled", n)
	}
}

func TestHomeBackdropLeavesWithTheWelcomePage(t *testing.T) {
	h := newHomeBackdropHarness(t)
	h.app.PluginSurfaces.SetSurfaces([]pluginsurface.Surface{homeBackdropSurface(1, 30)})
	h.settle()
	if countBackdropPink(h.playHomeBackdrop(time.Second)) == 0 {
		t.Fatal("backdrop never appeared")
	}
	h.app.ActivePane().EnsureComposer()
	attachTestSessionView(&h.app.App, "s-backdrop", &state.SessionView{Id: "s-backdrop", Messages: []*state.ChatMessage{{Done: true}}})
	h.app.CommitActiveSession("s-backdrop")
	h.app.SyncStageNav()
	h.settle()
	if n := countBackdropPink(h.playHomeBackdrop(time.Second)); n != 0 {
		t.Fatalf("%d pixels inside a conversation", n)
	}
}

// sameBackdrop 比较两帧里背景小图占的像素是否完全一样。
func sameBackdrop(a, b *image.RGBA) bool {
	r := a.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if isBackdropPink(a, x, y) != isBackdropPink(b, x, y) {
				return false
			}
		}
	}
	return true
}

func TestHomeBackdropRestsAWhileAfterLosingFocus(t *testing.T) {
	h := newHomeBackdropHarness(t)
	h.app.PluginSurfaces.SetSurfaces([]pluginsurface.Surface{homeBackdropSurface(1, 30)})
	h.settle()
	h.playHomeBackdrop(time.Second)

	h.tester.SetWindowActive(false)
	if sameBackdrop(h.playHomeBackdrop(400*time.Millisecond), h.playHomeBackdrop(400*time.Millisecond)) {
		t.Fatal("the picture froze as soon as the window lost focus")
	}
	resting := h.playHomeBackdrop(31 * time.Second)
	if countBackdropPink(resting) == 0 || !sameBackdrop(resting, h.playHomeBackdrop(2*time.Second)) {
		t.Fatal("the picture should stay on screen and hold still after half a minute")
	}

	h.tester.SetWindowActive(true)
	if sameBackdrop(resting, h.playHomeBackdrop(400*time.Millisecond)) {
		t.Fatal("the picture did not move again after the window came back")
	}
}

func TestHomeBackdropHoldsStillWithReducedMotion(t *testing.T) {
	h := newHomeBackdropHarness(t)
	h.app.Prefs.SetReduceMotion("on")
	h.app.PluginSurfaces.SetSurfaces([]pluginsurface.Surface{homeBackdropSurface(1, 30)})
	h.settle()
	first := h.playHomeBackdrop(200 * time.Millisecond)
	if countBackdropPink(first) == 0 {
		t.Fatal("reduced motion should still show one quiet picture")
	}
	if !sameBackdrop(first, h.playHomeBackdrop(time.Second)) {
		t.Fatal("the picture moved")
	}
}

// startFestivalRuntime 按当前偏好启动全部内置插件，相当于打开一次应用；返回的函数把它关掉。
func startFestivalRuntime(t *testing.T, h *harness) (*pluginruntime.Runtime, func()) {
	t.Helper()
	rt := pluginruntime.NewWithOptions(h.app.DataDir, h.app.RT.Dispatch, func(id string) bool {
		return h.app.Prefs.PluginEnabled(id, true)
	})
	stop := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = rt.Close(ctx)
	}
	t.Cleanup(stop)
	h.app.pluginRT.Store(rt)
	rt.Attach(h.app.PluginSurfaces.SetSurfaces)
	if err := h.app.bootstrapBuiltinPlugins(rt, h.app.DataDir); err != nil {
		t.Fatal(err)
	}
	unwire, err := h.app.wirePluginRuntimeV2(rt, h.store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unwire)
	return rt, stop
}

func TestFestivalPluginIsOnByDefaultAndStaysOffAfterRestart(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.SetReduceMotion("on")
	published := func() bool {
		return len(h.app.PluginSurfaces.SurfacesForSlot(uischema.SlotHomeBackdrop)) > 0
	}
	status := func(rt *pluginruntime.Runtime) string {
		for _, e := range rt.CatalogSnapshot() {
			if e.ID == festival.PluginID {
				return e.Status
			}
		}
		return ""
	}

	_, stop := startFestivalRuntime(t, h)
	h.applyUntil("节日插件默认就在首页发布内容", published)

	if err := h.app.actions.SetPluginEnabled(festival.PluginID, false); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("关掉后撤下并记住", func() bool {
		return !published() && !h.app.Prefs.PluginEnabled(festival.PluginID, true)
	})
	stop()

	rt, _ := startFestivalRuntime(t, h)
	h.applyUntil("内置契约插件目录重启完成", func() bool {
		snap := rt.CatalogSnapshot()
		sawFestival, sawImage := false, false
		for _, e := range snap {
			if e.Phase == "starting" {
				return false
			}
			if e.ID == festival.PluginID {
				sawFestival = true
			}
			if e.ID == "plume.image" {
				sawImage = true
			}
		}
		return sawFestival && sawImage
	})
	if got := status(rt); got != "disabled" || published() {
		t.Fatalf("重启后应仍是关闭: status=%q published=%v", got, published())
	}
	if err := h.app.actions.SetPluginEnabled(festival.PluginID, true); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("重新打开后又出现", published)
}
