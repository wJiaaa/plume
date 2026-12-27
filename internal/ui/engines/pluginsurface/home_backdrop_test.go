// home_backdrop_test.go 验证首页背景按优先级取用、停用让位、随文档一起消失。
package pluginsurface

import (
	"testing"

	"github.com/wJiaaa/plume/pkg/uischema"
)

func backdropSurface(owner string, priority, count int) Surface {
	doc := uischema.Document{
		SchemaVersion: uischema.SchemaVersion, Slot: uischema.SlotHomeBackdrop, ID: "bg", Title: owner,
		Priority: priority, Disabled: count == 0,
	}
	if count > 0 {
		doc.HomeBackdrop = &uischema.HomeBackdropSpec{
			Inks:    []uischema.BackdropInk{{Key: "d", Light: "#112233", Dark: "#ffffff"}},
			Sprites: []uischema.BackdropSprite{{ID: "drop", Rows: []string{"d"}}},
			Layers:  []uischema.BackdropLayer{{Motion: uischema.BackdropFall, Sprites: []string{"drop"}, Count: count, MinSpeed: 2, MaxSpeed: 4}},
		}
	}
	return Surface{Owner: owner, Generation: "g1", SurfaceID: "ext:" + owner + ":bg", SlotID: "bg", Revision: 1, Document: doc}
}

func TestHomeBackdropPicksTheFirstEnabledDocument(t *testing.T) {
	var none *State
	if none.HomeBackdrop() != nil || NewState(nil).HomeBackdrop() != nil {
		t.Fatal("no document, no backdrop")
	}
	st := NewState(nil)
	st.SetSurfaces([]Surface{backdropSurface("late", 9, 9), backdropSurface("off", 1, 0), backdropSurface("first", 5, 5)})
	if got := st.HomeBackdrop(); got == nil || got.Layers[0].Count != 5 {
		t.Fatalf("backdrop = %+v, want the enabled one with the lowest priority value", got)
	}
	st.SetSurfaces([]Surface{backdropSurface("late", 9, 9)})
	if got := st.HomeBackdrop(); got == nil || got.Layers[0].Count != 9 {
		t.Fatalf("backdrop = %+v, want the remaining one", got)
	}
	st.SetSurfaces(nil)
	if st.HomeBackdrop() != nil {
		t.Fatal("the backdrop must go away with its document")
	}
}
