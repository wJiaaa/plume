// festival_test.go 验证节日日期、每个节日的画面都合乎契约，以及插件按日期发布与换节日时更新。
package festival

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestSeasonOnBoundaries(t *testing.T) {
	for day, want := range map[string]season{
		"2026-12-17": seasonNone,
		"2026-12-18": seasonWinter,
		"2026-12-30": seasonWinter,
		"2026-12-31": seasonNewYear,
		"2027-01-03": seasonNewYear,
		"2027-01-04": seasonNone,
		"2027-02-04": seasonNone,
		"2027-02-05": seasonSpring,
		"2027-02-06": seasonSpring,
		"2027-02-12": seasonSpring,
		"2027-02-13": seasonNone,
		"2029-02-12": seasonSpring,
		"2050-01-22": seasonSpring,
		"2051-02-11": seasonNone,
	} {
		for _, zone := range []*time.Location{time.UTC, time.FixedZone("east", 8*3600), time.FixedZone("west", -8*3600)} {
			for _, clock := range []string{"00:00", "23:59"} {
				at, err := time.ParseInLocation("2006-01-02 15:04", day+" "+clock, zone)
				if err != nil {
					t.Fatal(err)
				}
				if got := seasonOn(at); got != want {
					t.Errorf("%s %s %s = %v, want %v", day, clock, zone, got, want)
				}
			}
		}
	}
}

func TestSpringFestivalTableIsOrderedAndPlausible(t *testing.T) {
	for i, f := range springFestivals {
		if f.year != springFestivals[0].year+i {
			t.Fatalf("entry %d is year %d", i, f.year)
		}
		// 正月初一总在 1 月 21 日到 2 月 21 日之间。
		day := time.Date(f.year, f.month, f.day, 0, 0, 0, 0, time.UTC).YearDay()
		if day < 21 || day > 52 {
			t.Errorf("%d-%02d-%02d is not a possible Spring Festival", f.year, f.month, f.day)
		}
	}
}

func TestEveryScenePassesTheContract(t *testing.T) {
	for _, s := range []season{seasonNone, seasonWinter, seasonNewYear, seasonSpring} {
		doc := documentFor(s, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := uischema.DecodeDocument(raw); err != nil {
			t.Errorf("season %d (%d bytes): %v", s, len(raw), err)
		}
		if doc.Disabled != (s == seasonNone) {
			t.Errorf("season %d: disabled = %v", s, doc.Disabled)
		}
	}
}

func TestNewYearSignShowsTheComingYear(t *testing.T) {
	sign := func(year int, month time.Month, day int) string {
		layers := backdropFor(seasonNewYear, time.Date(year, month, day, 12, 0, 0, 0, time.UTC)).Layers
		return strings.ReplaceAll(strings.Join(layers[len(layers)-1].Sprites, ""), "digit-", "")
	}
	if a, b := sign(2026, time.December, 31), sign(2027, time.January, 1); a != "2027" || b != "2027" {
		t.Fatalf("New Year's Eve shows %s, New Year's Day shows %s", a, b)
	}
	if got := sign(2039, time.December, 31); got != "2040" {
		t.Fatalf("2039-12-31 shows %s", got)
	}
}

func TestManifestWorksOutsideTheAppToo(t *testing.T) {
	m, _ := ContractSpec(pluginapi.Identity{})
	if m.ID != PluginID || m.Category != pluginapi.CategoryAppearance || len(m.UISlots) != 1 || m.UISlots[0].Kind != pluginapi.UISlotHomeBackdrop {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	ext, _ := ContractSpec(pluginapi.Identity{ID: "market.festival", Version: "1.2.3"})
	ext.Artifacts = map[string]pluginapi.Artifact{
		"darwin-arm64": {Path: "bin/darwin-arm64/plugin", SHA256: strings.Repeat("a", 64), Size: 1024},
	}
	if err := ext.Validate(); err != nil {
		t.Fatalf("external manifest: %v", err)
	}
}

func TestServerPublishesTodayAndFollowsTheCalendar(t *testing.T) {
	var now atomic.Pointer[time.Time]
	set := func(month time.Month, day int) {
		at := time.Date(2026, month, day, 12, 0, 0, 0, time.Local)
		now.Store(&at)
	}
	set(time.December, 28)
	srv := newServer(normalizeIdentity(pluginapi.Identity{}), func() time.Time { return *now.Load() }, 5*time.Millisecond)
	h := plugintest.New(t, srv, plugintest.WithCapabilities(pluginapi.CapUIPublish))

	latest := func(want season) uischema.Document {
		t.Helper()
		wantDoc := documentFor(want, *now.Load())
		var doc uischema.Document
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
			pubs := h.PublishedUIs()
			if len(pubs) == 0 {
				continue
			}
			var err error
			if doc, err = uischema.DecodeDocument(pubs[len(pubs)-1].Document); err != nil {
				t.Fatal(err)
			}
			if doc.Disabled == wantDoc.Disabled && (doc.Disabled || doc.HomeBackdrop.Sprites[0].ID == wantDoc.HomeBackdrop.Sprites[0].ID) {
				return doc
			}
		}
		t.Fatalf("season %d never published, last = %+v", want, doc)
		return doc
	}
	latest(seasonWinter)

	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: "ext:plume.festival:festival", SlotID: backdropSlotID, Kind: pluginapi.UISlotHomeBackdrop, MountSeq: 1,
	}); err != nil {
		t.Fatalf("mount: %v", err)
	}
	time.Sleep(40 * time.Millisecond)
	if n := len(h.PublishedUIs()); n != 1 {
		t.Fatalf("published %d times while the season stayed the same", n)
	}

	set(time.December, 31)
	latest(seasonNewYear)
	set(time.June, 1)
	latest(seasonNone)
	if n := len(h.PublishedUIs()); n != 3 {
		t.Fatalf("published %d times for three seasons", n)
	}
}
