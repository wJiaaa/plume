// dynamic_render_test.go 验证纯图标动态切换与 forKeyedNodes(ui.ForStore) 列表项更新的零重建稳定性。
package pluginsurface

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func TestDynamicIconSwitchesAvoidNodeRemake(t *testing.T) {
	st := NewState(nil)

	makeSurfaces := func(rev uint64, iconA, iconB string) []Surface {
		return []Surface{
			{
				Owner: "com.acme.icons", OwnerName: "Icons", Generation: "g1", SurfaceID: "above-1", Revision: rev,
				Document: uischema.Document{
					SchemaVersion: uischema.SchemaVersion,
					Slot:          uischema.SlotComposerAbove,
					ID:            "above_doc",
					Title:         "Banner",
					Icon:          iconA,
					Nodes: []uischema.Node{
						{Kind: uischema.NodeCallout, Key: "c1", Title: "Note", Text: "Detail", Icon: iconB, Tone: uischema.ToneInfo},
					},
				},
			},
			{
				Owner: "com.acme.icons", OwnerName: "Icons", Generation: "g1", SurfaceID: "item-1", Revision: rev,
				Document: uischema.Document{
					SchemaVersion: uischema.SchemaVersion,
					Slot:          uischema.SlotComposerItem,
					ID:            "item_btn",
					Tooltip:       "Composer Action",
					Icon:          iconA,
				},
			},
			{
				Owner: "com.acme.icons", OwnerName: "Icons", Generation: "g1", SurfaceID: "reply-1", Revision: rev,
				Document: uischema.Document{
					SchemaVersion: uischema.SchemaVersion,
					Slot:          uischema.SlotReplyAction,
					ID:            "reply_btn",
					Tooltip:       "Reply Action",
					Icon:          iconB,
				},
			},
			{
				Owner: "com.acme.icons", OwnerName: "Icons", Generation: "g1", SurfaceID: "env-1", Revision: rev,
				Document: uischema.Document{
					SchemaVersion: uischema.SchemaVersion,
					Slot:          uischema.SlotEnvSection,
					ID:            "env_rows",
					Icon:          iconA,
					Nodes: []uischema.Node{{
						Kind: uischema.NodeRow,
						Children: []uischema.Node{
							{Kind: uischema.NodeText, Text: "Task Row"},
							{Kind: uischema.NodeButton, ID: "open_row", Label: "Open", Icon: iconB},
						},
					}},
				},
			},
			{
				Owner: "com.acme.icons", OwnerName: "Icons", Generation: "g1", SurfaceID: "footer-1", Revision: rev,
				Document: uischema.Document{
					SchemaVersion: uischema.SchemaVersion,
					Slot:          uischema.SlotSidebarFooter,
					ID:            "footer_doc",
					Title:         "Footer",
					Icon:          iconA,
					Footer:        &uischema.FooterSpec{Label: "Footer", Icon: iconB},
				},
			},
			{
				Owner: "com.acme.icons", OwnerName: "Icons", Generation: "g1", SurfaceID: "gen-1", Revision: rev,
				Document: uischema.Document{
					SchemaVersion: uischema.SchemaVersion,
					Slot:          uischema.SlotGeneralSettings,
					ID:            "gen_doc",
					Icon:          iconA,
					Nodes: []uischema.Node{
						{Kind: uischema.NodeToggle, ID: "flag", Label: "Feature Flag", Value: true, Icon: iconB},
					},
				},
			},
		}
	}

	initSurfs := makeSurfaces(1, "clock", "check")
	st.SetSurfaces(initSurfs)
	envSurf := initSurfs[3]
	footerSurf := initSurfs[4]

	tt := ui.NewTester(func() {
		p := testPalette(false)
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(theme.Space4)).Children(func() {
			st.BuildSlot(uischema.SlotComposerAbove)
			st.BuildSlot(uischema.SlotComposerItem)
			st.BuildSlot(uischema.SlotReplyAction)
			st.BuildEnvSectionBody(envSurf)
			st.BuildFooterPopoverBody(footerSurf, nil)
			st.BuildSlot(uischema.SlotGeneralSettings)
		})
	}, 800, 900)
	defer tt.Close()
	tt.Frame()

	remakesBefore := len(tt.Remakes())
	st.SetSurfaces(makeSurfaces(2, "shield-alert", "sparkles"))
	tt.Frame()
	for _, r := range tt.Remakes()[remakesBefore:] {
		if r.Remade() {
			t.Fatalf("switching non-empty icons must not remake nodes: %s made %d (%s)", r.At, r.Made, r.Cause)
		}
	}

	assertCleanReactive(t, tt)
}

func TestForKeyedNodesStoreUpdatesInPlaceAndTracksFirstItem(t *testing.T) {
	st := NewState(nil)
	makeDash := func(rev uint64, kpis []uischema.Node) Surface {
		nodes := append([]uischema.Node{}, kpis...)
		nodes = append(nodes,
			uischema.Node{Kind: uischema.NodeDivider, Label: "TabA"},
			uischema.Node{Kind: uischema.NodeInput, ID: "note", Label: "Note", Value: "v1"},
			uischema.Node{Kind: uischema.NodeDivider, Label: "TabB"},
			uischema.Node{Kind: uischema.NodeKV, Key: "Ping", Value: "5ms"},
		)
		return Surface{
			Owner: "com.acme.kpi", OwnerName: "KPI", Generation: "g1", SurfaceID: "kpi-1", Revision: rev,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotNativeSettings,
				ID:            "kpi_doc",
				Title:         "KPI",
				Nodes:         nodes,
			},
		}
	}

	st.SetSurfaces([]Surface{makeDash(1, []uischema.Node{
		{Kind: uischema.NodeKV, Key: "CPU", Value: "12%"},
		{Kind: uischema.NodeKV, Key: "RAM", Value: "40%"},
	})})

	tt := ui.NewTester(func() {
		p := testPalette(false)
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			st.BuildNativeSettings("com.acme.kpi")
		})
	}, 800, 600)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("12%") || !tt.HasText("40%") {
		t.Fatalf("missing initial KPI values in %q", tt.Texts())
	}

	// 同键更新值：ForStore 仅原地更新变更行，零 Remake。
	remakesBefore := len(tt.Remakes())
	st.SetSurfaces([]Surface{makeDash(2, []uischema.Node{
		{Kind: uischema.NodeKV, Key: "CPU", Value: "25%"},
		{Kind: uischema.NodeKV, Key: "RAM", Value: "40%"},
	})})
	tt.Frame()
	for _, r := range tt.Remakes()[remakesBefore:] {
		if r.Remade() {
			t.Fatalf("updating KPI value in ForStore must not remake rows: %s made %d (%s)", r.At, r.Made, r.Cause)
		}
	}
	if !tt.HasText("25%") || !tt.HasText("40%") {
		t.Fatalf("KPI values did not update in place: %q", tt.Texts())
	}

	// 在头部插入新 KPI：原首项 CPU 后移并响应 isFirst 变为 false，三项均正常展示。
	st.SetSurfaces([]Surface{makeDash(3, []uischema.Node{
		{Kind: uischema.NodeKV, Key: "GPU", Value: "80%"},
		{Kind: uischema.NodeKV, Key: "CPU", Value: "25%"},
		{Kind: uischema.NodeKV, Key: "RAM", Value: "40%"},
	})})
	tt.Frame()
	if !tt.HasText("80%") || !tt.HasText("25%") || !tt.HasText("40%") {
		t.Fatalf("prepending KPI item did not render all items: %q", tt.Texts())
	}

	assertCleanReactive(t, tt)
}
