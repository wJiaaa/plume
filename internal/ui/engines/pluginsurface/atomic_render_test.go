// atomic_render_test.go 验证侧栏底槽浮层（BuildFooterPopoverBody）、紧凑双栏色块网格（card_grid）与三态分段器零重建渲染。
package pluginsurface

import (
	"fmt"
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/tokens/theme"
)

func makeTestSwatch(dark bool) *uischema.SwatchPreview {
	if dark {
		return &uischema.SwatchPreview{
			Bg: "#121316", Sidebar: "#181a1f", Accent: "#d97757",
			InkMuted: "#a1a1aa", InkFaint: "#71717a",
		}
	}
	return &uischema.SwatchPreview{
		Bg: "#ffffff", Sidebar: "#f4f4f5", Accent: "#2563eb",
		InkMuted: "#52525b", InkFaint: "#a1a1aa",
		BackdropFrom: "#eff6ff", BackdropTo: "#dbeafe",
	}
}

func TestFooterPopoverCompactLayoutAndSegmentedUnselected(t *testing.T) {
	var fired []uischema.ActionEvent
	st := NewState(func(_, _, _, _ string, ev uischema.ActionEvent) error {
		fired = append(fired, ev)
		return nil
	})
	st.SetGestureIssuer(func(_, _, _, actID, _ string) (string, error) { return "g_" + actID, nil })

	surf := Surface{
		Owner: "com.plumeai.skin-studio", OwnerName: "换肤工坊", Generation: "g1",
		SurfaceID: "footer-1", SlotID: "quick", Revision: 1,
		Document: uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			Slot:          uischema.SlotSidebarFooter,
			ID:            "quick_skin_doc",
			Title:         "换肤工坊",
			Footer: &uischema.FooterSpec{
				Icon:                        "palette",
				PopoverTitle:                "换肤工坊",
				PopoverWidth:                320,
				HeaderActionLabel:           "更多",
				HeaderActionID:              "open_more",
				HeaderActionRequiresGesture: true,
			},
			Nodes: []uischema.Node{
				{
					Kind:           uischema.NodeSelect,
					ID:             "sys_theme",
					Presentation:   "segmented",
					Value:          "",
					SubmitOnChange: true,
					Options: []uischema.Option{
						{ID: "system", Label: "跟随系统"},
						{ID: "light", Label: "浅色"},
						{ID: "dark", Label: "深色"},
					},
				},
				{
					Kind: uischema.NodeCardGrid,
					CardGrid: &uischema.CardGridSpec{
						Layout:  "compact",
						Columns: 2,
						Gap:     6,
						Items: []uischema.CardGridItem{
							{ID: "clawd_dark", Title: "Clawd 深色", Selected: true, ActionID: "apply_clawd_dark", Preview: makeTestSwatch(true)},
							{ID: "mint", Title: "薄荷清晨", Selected: false, ActionID: "apply_mint", Preview: makeTestSwatch(false)},
						},
					},
				},
			},
		},
	}
	if err := surf.Document.Validate(); err != nil {
		t.Fatalf("footer popover doc should validate with unselected segmented control: %v", err)
	}
	st.SetSurfaces([]Surface{surf})

	tt := ui.NewTester(func() {
		p := testPalette(true)
		theme.Bind(ui.NewSignal(p))
		ui.Column().Style(s.Width(300), s.Background(p.Card)).Children(func() {
			st.BuildFooterPopoverBody(surf, nil)
		})
	}, 320, 420)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	// 浮层顶部三态分段条必须按三等分铺满浮层内宽，不得挤在左侧留空。
	sysRect, okSys := tt.Find("跟随系统")
	lightRect, okLight := tt.Find("浅色")
	darkRect, okDark := tt.Find("深色")
	if !okSys || !okLight || !okDark {
		t.Fatalf("missing segmented options in popover: ok=(%v,%v,%v)", okSys, okLight, okDark)
	}
	if math.Abs(float64(sysRect.Y-darkRect.Y)) > 4 || math.Abs(float64(lightRect.Y-darkRect.Y)) > 4 {
		t.Fatalf("segmented options must align horizontally: sys=%+v light=%+v dark=%+v", sysRect, lightRect, darkRect)
	}
	if darkRect.X < 180 {
		t.Fatalf("popover segmented control must distribute evenly across full width, got darkRect=%+v", darkRect)
	}
	var segGroupBounds ui.Rect
	foundSegGroup := false
	radioHeights := map[string]float32{}
	for _, node := range tt.AccessAll() {
		switch node.Role {
		case ui.RoleRadioGroup:
			segGroupBounds = node.Bounds
			foundSegGroup = true
		case ui.RoleRadio:
			radioHeights[node.Name] = node.Bounds.H
		}
	}
	if !foundSegGroup {
		t.Fatalf("missing segmented radio group in popover accessible tree: %+v", tt.AccessAll())
	}
	if math.Abs(float64(segGroupBounds.H-theme.HeightDefault)) > 0.5 {
		t.Fatalf("popover segmented track height must use regular HeightDefault (%.1f), got %.1f (bounds=%+v)", theme.HeightDefault, segGroupBounds.H, segGroupBounds)
	}
	for _, label := range []string{"跟随系统", "浅色", "深色"} {
		cellH, ok := radioHeights[label]
		if !ok {
			t.Fatalf("missing segmented radio option %q in accessible tree", label)
		}
		if math.Abs(float64(cellH-theme.HeightCompact)) > 0.5 {
			t.Fatalf("popover segmented option %q height must match HeightCompact (%.1f), got %.1f", label, theme.HeightCompact, cellH)
		}
	}

	if err := tt.Click("深色"); err != nil {
		t.Fatalf("click unselected segmented option failed: %v", err)
	}
	if len(fired) != 1 || fired[0].ActionID != "sys_theme" || string(fired[0].Values["sys_theme"]) != `"dark"` {
		t.Fatalf("expected sys_theme=dark action, got %+v", fired)
	}

	if err := tt.Click("薄荷清晨"); err != nil {
		t.Fatalf("click compact swatch chip failed: %v", err)
	}
	if len(fired) != 2 || fired[1].ActionID != "apply_mint" {
		t.Fatalf("expected apply_mint action, got %+v", fired)
	}

	if err := tt.Click("更多"); err != nil {
		t.Fatalf("click header more failed: %v", err)
	}
	if len(fired) != 3 || fired[2].ActionID != "open_more" || fired[2].GestureToken != "g_open_more" {
		t.Fatalf("expected open_more with gesture token, got %+v", fired)
	}
	assertCleanReactive(t, tt)
}

func TestCompactCardGridReactiveSelectionUpdate(t *testing.T) {
	var fired []uischema.ActionEvent
	st := NewState(func(_, _, _, _ string, ev uischema.ActionEvent) error {
		fired = append(fired, ev)
		return nil
	})
	st.SetGestureIssuer(func(_, _, _, actID, _ string) (string, error) { return "tok_" + actID, nil })

	buildFooter := func(rev uint64, selectedID string) Surface {
		items := make([]uischema.CardGridItem, 24)
		for i := range items {
			id := fmt.Sprintf("skin_%02d", i)
			items[i] = uischema.CardGridItem{
				ID:              id,
				Title:           fmt.Sprintf("皮肤 %02d", i),
				Selected:        id == selectedID,
				ActionID:        "apply_" + id,
				RequiresGesture: true,
				Preview:         makeTestSwatch(i%2 == 0),
			}
		}
		return Surface{
			Owner: "com.plumeai.skin-studio", OwnerName: "换肤工坊", Generation: "g1",
			SurfaceID: "footer-24", SlotID: "quick", Revision: rev,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotSidebarFooter,
				ID:            "quick_skin_24",
				Title:         "换肤工坊",
				Footer:        &uischema.FooterSpec{Icon: "palette", PopoverTitle: "换肤工坊"},
				Nodes: []uischema.Node{
					{Kind: uischema.NodeCardGrid, CardGrid: &uischema.CardGridSpec{Layout: "compact", Columns: 2, Gap: 6, Items: items}},
				},
			},
		}
	}

	initSurf := buildFooter(1, "skin_00")
	st.SetSurfaces([]Surface{initSurf})

	tt := ui.NewTester(func() {
		p := testPalette(false)
		theme.Bind(ui.NewSignal(p))
		ui.Column().Style(s.Width(300), s.Background(p.Card)).Children(func() {
			st.BuildFooterPopoverBody(initSurf, nil)
		})
	}, 320, 360)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	if err := tt.Click("皮肤 01"); err != nil {
		t.Fatalf("click compact item failed: %v", err)
	}
	if len(fired) != 1 || fired[0].ActionID != "apply_skin_01" || fired[0].GestureToken != "tok_apply_skin_01" {
		t.Fatalf("unexpected fired action: %+v", fired)
	}

	st.SetSurfaces([]Surface{buildFooter(2, "skin_01")})
	tt.Frame()
	assertCleanReactive(t, tt)
}
