// home_backdrop_test.go 验证首页背景文档的严格解码、上限与槽位约束，并用两套与内置节日无关的样例证明契约通用。
package uischema

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

const rainBackdropDoc = `{
	"schemaVersion": 2, "slot": "home_backdrop", "id": "rain", "priority": 5,
	"homeBackdrop": {
		"inks": [{"key": "d", "light": "#6f93b8", "dark": "#a9c7e4"}],
		"sprites": [{"id": "drop", "rows": ["d", "d", "d"]}],
		"layers": [{"motion": "fall", "sprites": ["drop"], "count": 40, "minSpeed": 60, "maxSpeed": 90}]
	}
}`

const leavesBackdropDoc = `{
	"schemaVersion": 2, "slot": "home_backdrop", "id": "leaves",
	"homeBackdrop": {
		"inks": [
			{"key": "a", "light": "#c8743a", "dark": "#e0914f"},
			{"key": "b", "light": "#8f4d22", "dark": "#b06a34", "twinkle": true}
		],
		"sprites": [
			{"id": "leaf", "rows": [".a.", "aba", ".b."]},
			{"id": "branch", "rows": ["bbbbb", "..b.."], "glow": "a"}
		],
		"layers": [
			{"motion": "fall", "sprites": ["leaf"], "count": 12, "minSpeed": 4, "maxSpeed": 9, "sway": 6, "settleInk": "a"},
			{"motion": "still", "place": "top", "sprites": ["branch"], "repeat": true},
			{"motion": "still", "place": "ledge", "sprites": ["branch"], "sway": 1, "anchors": [{"from": "left", "x": 20}, {"from": "center", "x": -80, "y": 6}]}
		],
		"mascotHat": "leaf"
	}
}`

func TestHomeBackdropDecodesUnrelatedScenes(t *testing.T) {
	if !SlotHomeBackdrop.IsNativeSlot() || !SlotHomeBackdrop.Valid() || SlotHomeBackdrop.IsHTMLSurface() {
		t.Fatal("home_backdrop must be a native light slot")
	}
	for _, raw := range []string{rainBackdropDoc, leavesBackdropDoc} {
		doc, err := DecodeDocument([]byte(raw))
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		encoded, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		again, err := DecodeDocument(encoded)
		if err != nil || !reflect.DeepEqual(doc, again) {
			t.Fatalf("round trip changed the document: %v\n%+v\n%+v", err, doc, again)
		}
		cp := doc.Clone()
		cp.HomeBackdrop.Sprites[0].Rows[0] = "?"
		for _, l := range cp.HomeBackdrop.Layers {
			l.Sprites[0] = "other"
			for i := range l.Anchors {
				l.Anchors[i].X++
			}
		}
		if !reflect.DeepEqual(doc, again) {
			t.Fatal("Clone must not share sprite rows, layer references or anchors")
		}
	}
}

func TestHomeBackdropDisabledDocumentNeedsNoContent(t *testing.T) {
	if _, err := DecodeDocument([]byte(`{"schemaVersion":2,"slot":"home_backdrop","id":"off","title":"Off","disabled":true}`)); err != nil {
		t.Fatalf("disabled document: %v", err)
	}
	if _, err := DecodeDocument([]byte(`{"schemaVersion":2,"slot":"home_backdrop","id":"on","title":"On"}`)); err == nil {
		t.Fatal("an enabled document without homeBackdrop must be rejected")
	}
}

func TestHomeBackdropRejectsBadDocuments(t *testing.T) {
	base := func() HomeBackdropSpec {
		return HomeBackdropSpec{
			Inks:    []BackdropInk{{Key: "a", Light: "#112233", Dark: "#ffffff"}},
			Sprites: []BackdropSprite{{ID: "dot", Rows: []string{"a"}}},
			Layers:  []BackdropLayer{{Motion: BackdropFall, Sprites: []string{"dot"}, Count: 4, MinSpeed: 2, MaxSpeed: 4}},
		}
	}
	if err := base().Validate(); err != nil {
		t.Fatalf("base spec: %v", err)
	}
	wide := strings.Repeat("a", MaxBackdropSpriteSide+1)
	burst := func(count, minGap, maxGap int) BackdropLayer {
		return BackdropLayer{Motion: BackdropBurst, Sprites: []string{"dot"}, Count: count, MinGapMs: minGap, MaxGapMs: maxGap}
	}
	still := func(edit func(*BackdropLayer)) func(*HomeBackdropSpec) {
		return func(h *HomeBackdropSpec) {
			l := BackdropLayer{Motion: BackdropStill, Place: BackdropLedge, Sprites: []string{"dot"}, Anchors: []BackdropAnchor{{From: BackdropLeft, X: 3}}}
			edit(&l)
			h.Layers[0] = l
		}
	}
	trim := func(edit func(*BackdropLayer)) func(*HomeBackdropSpec) {
		return still(func(l *BackdropLayer) {
			l.Place, l.Repeat, l.Anchors = BackdropTop, true, nil
			edit(l)
		})
	}
	for name, ok := range map[string]func(*HomeBackdropSpec){
		"still": still(func(*BackdropLayer) {}),
		"trim":  trim(func(*BackdropLayer) {}),
		"hat":   func(h *HomeBackdropSpec) { h.MascotHat = "dot" },
		"glow":  func(h *HomeBackdropSpec) { h.Sprites[0].Glow = "a" },
	} {
		h := base()
		ok(&h)
		if err := h.Validate(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	cases := map[string]func(*HomeBackdropSpec){
		"no inks":             func(h *HomeBackdropSpec) { h.Inks = nil },
		"too many inks":       func(h *HomeBackdropSpec) { h.Inks = make([]BackdropInk, MaxBackdropInks+1) },
		"long ink key":        func(h *HomeBackdropSpec) { h.Inks[0].Key = "ab" },
		"transparent ink key": func(h *HomeBackdropSpec) { h.Inks[0].Key = "." },
		"duplicate ink":       func(h *HomeBackdropSpec) { h.Inks = append(h.Inks, h.Inks[0]) },
		"named color":         func(h *HomeBackdropSpec) { h.Inks[0].Dark = "red" },
		"no sprites":          func(h *HomeBackdropSpec) { h.Sprites = nil },
		"duplicate sprite":    func(h *HomeBackdropSpec) { h.Sprites = append(h.Sprites, h.Sprites[0]) },
		"wide sprite":         func(h *HomeBackdropSpec) { h.Sprites[0].Rows = []string{wide} },
		"tall sprite":         func(h *HomeBackdropSpec) { h.Sprites[0].Rows = strings.Split(wide, "") },
		"ragged sprite":       func(h *HomeBackdropSpec) { h.Sprites[0].Rows = []string{"aa", "a"} },
		"undeclared ink":      func(h *HomeBackdropSpec) { h.Sprites[0].Rows = []string{"b"} },
		"empty sprite":        func(h *HomeBackdropSpec) { h.Sprites[0].Rows = []string{"."} },
		"no layers":           func(h *HomeBackdropSpec) { h.Layers = nil },
		"unknown motion":      func(h *HomeBackdropSpec) { h.Layers[0].Motion = "spin" },
		"undeclared sprite":   func(h *HomeBackdropSpec) { h.Layers[0].Sprites = []string{"none"} },
		"too fast":            func(h *HomeBackdropSpec) { h.Layers[0].MaxSpeed = MaxBackdropSpeed + 1 },
		"reversed speed":      func(h *HomeBackdropSpec) { h.Layers[0].MinSpeed = 9 },
		"wide sway":           func(h *HomeBackdropSpec) { h.Layers[0].Sway = MaxBackdropSway + 1 },
		"undeclared settle":   func(h *HomeBackdropSpec) { h.Layers[0].SettleInk = "z" },
		"settle while rising": func(h *HomeBackdropSpec) { h.Layers[0].Motion, h.Layers[0].SettleInk = BackdropRise, "a" },
		"gap on fall":         func(h *HomeBackdropSpec) { h.Layers[0].MinGapMs = 2000 },
		"anchors on fall":     func(h *HomeBackdropSpec) { h.Layers[0].Anchors = []BackdropAnchor{{}} },
		"burst too often":     func(h *HomeBackdropSpec) { h.Layers[0] = burst(1, MinBackdropGapMs-1, 5000) },
		"burst too many":      func(h *HomeBackdropSpec) { h.Layers[0] = burst(MaxBackdropParticles/BackdropBurstSparks+1, 2000, 5000) },
		"place on fall":       func(h *HomeBackdropSpec) { h.Layers[0].Place = BackdropTop },
		"repeat on fall":      func(h *HomeBackdropSpec) { h.Layers[0].Repeat = true },
		"undeclared glow":     func(h *HomeBackdropSpec) { h.Sprites[0].Glow = "z" },
		"undeclared hat":      func(h *HomeBackdropSpec) { h.MascotHat = "none" },
		"wide hat": func(h *HomeBackdropSpec) {
			h.MascotHat, h.Sprites[0].Rows = "dot", []string{strings.Repeat("a", MaxMascotHatWidth+1)}
		},
		"tall hat": func(h *HomeBackdropSpec) {
			h.MascotHat, h.Sprites[0].Rows = "dot", strings.Split(strings.Repeat("a", MaxMascotHatHeight+1), "")
		},
		"still with count":     still(func(l *BackdropLayer) { l.Count = 1 }),
		"still without place":  still(func(l *BackdropLayer) { l.Place = "" }),
		"unknown place":        still(func(l *BackdropLayer) { l.Place = "floor" }),
		"still without anchor": still(func(l *BackdropLayer) { l.Anchors = nil }),
		"anchor from nowhere":  still(func(l *BackdropLayer) { l.Anchors[0].From = "" }),
		"anchor past the end":  still(func(l *BackdropLayer) { l.Anchors[0].X = -1 }),
		"anchor too far":       still(func(l *BackdropLayer) { l.Anchors[0].X = MaxBackdropOffset + 1 }),
		"anchor below":         still(func(l *BackdropLayer) { l.Anchors[0].Y = -1 }),
		"anchor too high":      still(func(l *BackdropLayer) { l.Anchors[0].Y = MaxBackdropDrop + 1 }),
		"trim on the ledge":    trim(func(l *BackdropLayer) { l.Place = BackdropLedge }),
		"trim with anchors":    trim(func(l *BackdropLayer) { l.Anchors = []BackdropAnchor{{From: BackdropLeft}} }),
		"trim of two sprites":  trim(func(l *BackdropLayer) { l.Sprites = []string{"dot", "dot"} }),
		"swaying trim":         trim(func(l *BackdropLayer) { l.Sway = 1 }),
		"too many in total": func(h *HomeBackdropSpec) {
			h.Layers[0].Count = MaxBackdropParticles
			h.Layers = append(h.Layers, burst(1, 2000, 5000))
		},
	}
	for name, mutate := range cases {
		h := base()
		mutate(&h)
		if err := h.Validate(); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestHomeBackdropStrictDecode(t *testing.T) {
	for name, edit := range map[string][2]string{
		"unknown top field":   {`"inks":`, `"palette": [], "inks":`},
		"wrong case":          {`"minSpeed"`, `"MinSpeed"`},
		"unknown ink field":   {`"light":`, `"alpha": 1, "light":`},
		"null layers":         {`"count": 40`, `"count": null`},
		"wrong type":          {`"count": 40`, `"count": "40"`},
		"on another slot":     {`"home_backdrop"`, `"rail_meter"`},
		"inks not an array":   {`"inks": [`, `"inks": {}, "sprites2": [`},
		"fractional velocity": {`"minSpeed": 60`, `"minSpeed": 60.5`},
	} {
		raw := strings.Replace(rainBackdropDoc, edit[0], edit[1], 1)
		if raw == rainBackdropDoc {
			t.Fatalf("%s: the edit did not apply", name)
		}
		if _, err := DecodeDocument([]byte(raw)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestUISchemaV2JSONMatchesHomeBackdropLimits(t *testing.T) {
	raw, err := os.ReadFile("ui-v2.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	root, err := strictjson.Parse(raw, 32)
	if err != nil {
		t.Fatal(err)
	}
	limit := func(want int, path ...string) {
		t.Helper()
		n := root.Get("$defs")
		for _, p := range path {
			if n = n.Get(p); n == nil {
				t.Fatalf("schema has no %v", path)
			}
		}
		if got, err := n.AsInt64(); err != nil || got != int64(want) {
			t.Errorf("schema %v = %d (%v), want %d", path, got, err, want)
		}
	}
	limit(MaxBackdropInks, "homeBackdropSpec", "properties", "inks", "maxItems")
	limit(MaxBackdropSprites, "homeBackdropSpec", "properties", "sprites", "maxItems")
	limit(MaxBackdropLayers, "homeBackdropSpec", "properties", "layers", "maxItems")
	limit(MaxBackdropSpriteSide, "backdropSprite", "properties", "rows", "maxItems")
	limit(MaxBackdropParticles, "backdropLayer", "properties", "count", "maximum")
	limit(MaxBackdropSpeed, "backdropLayer", "properties", "maxSpeed", "maximum")
	limit(MaxBackdropSway, "backdropLayer", "properties", "sway", "maximum")
	limit(MinBackdropGapMs, "backdropLayer", "properties", "minGapMs", "minimum")
	limit(MaxBackdropGapMs, "backdropLayer", "properties", "maxGapMs", "maximum")
	limit(MaxBackdropOffset, "backdropAnchor", "properties", "x", "maximum")
	limit(-MaxBackdropOffset, "backdropAnchor", "properties", "x", "minimum")
	limit(MaxBackdropDrop, "backdropAnchor", "properties", "y", "maximum")
}
