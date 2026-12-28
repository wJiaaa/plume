// manifest_v2_slots_test.go 验证 v2 清单中 skin 与 reply_transform 槽位的严格解码、往返与非法组合拦截。
package pluginapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func baseManifestForSlotTest(slots []UISlotDecl) Manifest {
	return Manifest{
		ManifestVersion: ManifestVersion,
		ID:              "com.acme.slots",
		Version:         "1.0.0",
		DisplayName:     "Slots Test",
		API:             V2_14Range,
		Runtime:         RuntimeNativeBin,
		Artifacts: map[string]Artifact{
			"darwin-arm64": {Path: "bin/darwin-arm64/plugin", SHA256: strings.Repeat("a", 64)},
		},
		UISlots: slots,
	}
}

func TestParseManifestSkinAndReplyTransformSlots(t *testing.T) {
	m := baseManifestForSlotTest([]UISlotDecl{
		{
			Kind:  UISlotSkin,
			ID:    "ocean-skin",
			Title: "Ocean",
			Skin: json.RawMessage(`{
				"id": "ocean",
				"name": "Ocean",
				"light": {"bgMain": "#FFFFFF", "accent": "#1B4ED8"}
			}`),
		},
		{
			Kind: UISlotReplyTransform,
			ID:   "ticket-link",
			ReplyTransform: json.RawMessage(`{
				"id": "ticket-link",
				"match": "PLM-([0-9]+)",
				"replace": "[PLM-$1](https://example.com/PLM-$1)",
				"scope": "prose"
			}`),
		},
	})
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	parsed, err := ParseManifest(raw)
	if err != nil {
		t.Fatalf("ParseManifest valid skin + reply_transform failed: %v", err)
	}
	if len(parsed.UISlots) != 2 || len(parsed.UISlots[0].Skin) == 0 || len(parsed.UISlots[1].ReplyTransform) == 0 {
		t.Fatalf("expected skin and replyTransform preserved, got %+v", parsed.UISlots)
	}
}

func TestParseManifestRejectsInvalidSkinAndReplyTransformSlots(t *testing.T) {
	cases := []struct {
		name  string
		slots []UISlotDecl
	}{
		{
			name:  "skin slot missing skin payload",
			slots: []UISlotDecl{{Kind: UISlotSkin, ID: "empty-skin"}},
		},
		{
			name:  "non-skin slot with skin payload",
			slots: []UISlotDecl{{Kind: UISlotPanel, ID: "p1", Skin: json.RawMessage(`{"id":"x"}`)}},
		},
		{
			name:  "skin payload not json object",
			slots: []UISlotDecl{{Kind: UISlotSkin, ID: "arr-skin", Skin: json.RawMessage(`[1,2]`)}},
		},
		{
			name:  "reply_transform slot missing payload",
			slots: []UISlotDecl{{Kind: UISlotReplyTransform, ID: "empty-rt"}},
		},
		{
			name:  "non-reply_transform slot with replyTransform payload",
			slots: []UISlotDecl{{Kind: UISlotToolLine, ID: "tl1", ReplyTransform: json.RawMessage(`{"id":"r"}`)}},
		},
		{
			name:  "replyTransform payload not json object",
			slots: []UISlotDecl{{Kind: UISlotReplyTransform, ID: "str-rt", ReplyTransform: json.RawMessage(`"bad"`)}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(baseManifestForSlotTest(tc.slots))
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if _, err := ParseManifest(raw); err == nil {
				t.Fatalf("expected ParseManifest error for %s, got nil", tc.name)
			}
		})
	}
}

func TestParseManifestPageNavPlacementAndDefaultNavSlot(t *testing.T) {
	m := baseManifestForSlotTest([]UISlotDecl{
		{
			Kind:           UISlotPage,
			ID:             "top-only",
			Title:          "Top Only",
			Entry:          "ui/top.html",
			NavPlacement:   NavPlacementTopBar,
			DefaultNavSlot: NavSlotTopBar,
		},
		{
			Kind:           UISlotPage,
			ID:             "free-slot",
			Title:          "Free",
			Entry:          "ui/free.html",
			NavPlacement:   NavPlacementAny,
			DefaultNavSlot: NavSlotShortcutList,
		},
	})
	m.UIAssets = []AssetDigest{
		{Path: "ui/top.html", SHA256: strings.Repeat("b", 64)},
		{Path: "ui/free.html", SHA256: strings.Repeat("c", 64)},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	parsed, err := ParseManifest(raw)
	if err != nil {
		t.Fatalf("ParseManifest valid navPlacement failed: %v", err)
	}
	if parsed.UISlots[0].NavPlacement != NavPlacementTopBar || parsed.UISlots[0].DefaultNavSlot != NavSlotTopBar {
		t.Fatalf("expected top_bar nav fields preserved, got %+v", parsed.UISlots[0])
	}
	if parsed.UISlots[1].NavPlacement != NavPlacementAny || parsed.UISlots[1].DefaultNavSlot != NavSlotShortcutList {
		t.Fatalf("expected any/shortcut_list nav fields preserved, got %+v", parsed.UISlots[1])
	}

	badCases := []struct {
		name string
		slot UISlotDecl
	}{
		{
			name: "non-page slot declares navPlacement",
			slot: UISlotDecl{Kind: UISlotPanel, ID: "bad-panel", Entry: "ui/top.html", NavPlacement: NavPlacementTopBar},
		},
		{
			name: "invalid navPlacement value",
			slot: UISlotDecl{Kind: UISlotPage, ID: "bad-enum", Entry: "ui/top.html", NavPlacement: "footer"},
		},
		{
			name: "invalid defaultNavSlot value",
			slot: UISlotDecl{Kind: UISlotPage, ID: "bad-def", Entry: "ui/top.html", DefaultNavSlot: "bottom"},
		},
		{
			name: "top_bar placement conflicts with shortcut_list default",
			slot: UISlotDecl{Kind: UISlotPage, ID: "conflict-top", Entry: "ui/top.html", NavPlacement: NavPlacementTopBar, DefaultNavSlot: NavSlotShortcutList},
		},
		{
			name: "shortcut_list placement conflicts with top_bar default",
			slot: UISlotDecl{Kind: UISlotPage, ID: "conflict-list", Entry: "ui/top.html", NavPlacement: NavPlacementShortcutList, DefaultNavSlot: NavSlotTopBar},
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			bm := baseManifestForSlotTest([]UISlotDecl{tc.slot})
			bm.UIAssets = []AssetDigest{{Path: "ui/top.html", SHA256: strings.Repeat("b", 64)}}
			braw, err := json.Marshal(bm)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if _, err := ParseManifest(braw); err == nil {
				t.Fatalf("expected ParseManifest error for %s", tc.name)
			}
		})
	}
}

func TestParseManifestPageSidebarSlot(t *testing.T) {
	// 内置清单复用 Manifest.Validate() 时允许省略 page_sidebar 的 presentation/entry 走静态原生绑定。
	builtinCompat := baseManifestForSlotTest([]UISlotDecl{
		{Kind: UISlotPage, ID: "ops", Title: "Ops"},
		{Kind: UISlotPageSidebar, ID: "ops-sidebar", Title: "Hosts", Icon: "server", PageID: "ops"},
	})
	if err := builtinCompat.Validate(); err != nil {
		t.Fatalf("Manifest.Validate builtin page_sidebar failed: %v", err)
	}

	badCases := []struct {
		name  string
		slots []UISlotDecl
	}{
		{
			name:  "external page_sidebar without tsx presentation",
			slots: []UISlotDecl{{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"}, {Kind: UISlotPageSidebar, ID: "ops-sb", PageID: "ops"}},
		},
		{
			name:  "missing pageId",
			slots: []UISlotDecl{{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"}, {Kind: UISlotPageSidebar, ID: "ops-sb", Presentation: PresentationTSX, Entry: "ui/Sidebar.tsx"}},
		},
		{
			name:  "unknown pageId",
			slots: []UISlotDecl{{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"}, {Kind: UISlotPageSidebar, ID: "ops-sb", PageID: "missing", Presentation: PresentationTSX, Entry: "ui/Sidebar.tsx"}},
		},
		{
			name:  "declares html entry",
			slots: []UISlotDecl{{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"}, {Kind: UISlotPageSidebar, ID: "ops-sb", PageID: "ops", Entry: "ui/ops.html"}},
		},
		{
			name:  "explicit html presentation forbidden",
			slots: []UISlotDecl{{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"}, {Kind: UISlotPageSidebar, ID: "ops-sb", PageID: "ops", Presentation: PresentationHTML, Entry: "ui/ops.html"}},
		},
		{
			name:  "tsx presentation requires entry",
			slots: []UISlotDecl{{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"}, {Kind: UISlotPageSidebar, ID: "ops-sb", PageID: "ops", Presentation: PresentationTSX}},
		},
		{
			name:  "tsx presentation rejects html entry",
			slots: []UISlotDecl{{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"}, {Kind: UISlotPageSidebar, ID: "ops-sb", PageID: "ops", Presentation: PresentationTSX, Entry: "ui/ops.html"}},
		},
		{
			name:  "implicit presentation rejects tsx entry",
			slots: []UISlotDecl{{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"}, {Kind: UISlotPageSidebar, ID: "ops-sb", PageID: "ops", Entry: "ui/Sidebar.tsx"}},
		},
		{
			name:  "non-sidebar slot declares pageId",
			slots: []UISlotDecl{{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"}, {Kind: UISlotPanel, ID: "p1", Entry: "ui/ops.html", PageID: "ops"}},
		},
		{
			name: "duplicate page_sidebar bound to same pageId",
			slots: []UISlotDecl{
				{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"},
				{Kind: UISlotPageSidebar, ID: "sb-1", PageID: "ops", Presentation: PresentationTSX, Entry: "ui/Sidebar.tsx"},
				{Kind: UISlotPageSidebar, ID: "sb-2", PageID: "ops", Presentation: PresentationTSX, Entry: "ui/Sidebar.tsx"},
			},
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			bm := baseManifestForSlotTest(tc.slots)
			bm.UIAssets = []AssetDigest{
				{Path: "ui/ops.html", SHA256: strings.Repeat("b", 64)},
				{Path: "ui/Sidebar.tsx", SHA256: strings.Repeat("d", 64)},
			}
			braw, err := json.Marshal(bm)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if _, err := ParseManifest(braw); err == nil {
				t.Fatalf("expected ParseManifest error for %s", tc.name)
			}
		})
	}

	mTSX := baseManifestForSlotTest([]UISlotDecl{
		{Kind: UISlotPage, ID: "ops", Title: "Ops", Presentation: PresentationTSX, Entry: "ui/Ops.tsx"},
		{Kind: UISlotPageSidebar, ID: "ops-sidebar", Title: "Hosts", Icon: "server", PageID: "ops", Presentation: PresentationTSX, Entry: "ui/Sidebar.tsx"},
	})
	mTSX.UIAssets = []AssetDigest{
		{Path: "ui/Ops.tsx", SHA256: strings.Repeat("c", 64)},
		{Path: "ui/Sidebar.tsx", SHA256: strings.Repeat("d", 64)},
	}
	rawTSX, err := json.Marshal(mTSX)
	if err != nil {
		t.Fatalf("marshal tsx page_sidebar manifest: %v", err)
	}
	parsedTSX, err := ParseManifest(rawTSX)
	if err != nil {
		t.Fatalf("ParseManifest valid tsx page_sidebar failed: %v", err)
	}
	if parsedTSX.UISlots[1].Presentation != PresentationTSX || parsedTSX.UISlots[1].Entry != "ui/Sidebar.tsx" {
		t.Fatalf("unexpected parsed tsx page_sidebar slot: %+v", parsedTSX.UISlots[1])
	}
}

func TestParseManifestPageHeaderSlot(t *testing.T) {
	// page_header 仅允许 presentation="tsx"，即便是 Manifest.Validate() 也拒绝省略 presentation。
	missingPres := baseManifestForSlotTest([]UISlotDecl{
		{Kind: UISlotPage, ID: "ops", Title: "Ops"},
		{Kind: UISlotPageHeader, ID: "ops-header", PageID: "ops"},
	})
	if err := missingPres.Validate(); err == nil {
		t.Fatal("Manifest.Validate must reject page_header without presentation=tsx")
	}

	badCases := []struct {
		name  string
		slots []UISlotDecl
	}{
		{
			name:  "missing presentation",
			slots: []UISlotDecl{{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"}, {Kind: UISlotPageHeader, ID: "ops-hdr", PageID: "ops"}},
		},
		{
			name:  "missing pageId",
			slots: []UISlotDecl{{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"}, {Kind: UISlotPageHeader, ID: "ops-hdr", Presentation: PresentationTSX, Entry: "ui/Header.tsx"}},
		},
		{
			name:  "unknown pageId",
			slots: []UISlotDecl{{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"}, {Kind: UISlotPageHeader, ID: "ops-hdr", PageID: "missing", Presentation: PresentationTSX, Entry: "ui/Header.tsx"}},
		},
		{
			name: "pageId references panel instead of page",
			slots: []UISlotDecl{
				{Kind: UISlotPanel, ID: "ops", Entry: "ui/ops.html"},
				{Kind: UISlotPageHeader, ID: "ops-hdr", PageID: "ops", Presentation: PresentationTSX, Entry: "ui/Header.tsx"},
			},
		},
		{
			name:  "explicit html presentation forbidden",
			slots: []UISlotDecl{{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"}, {Kind: UISlotPageHeader, ID: "ops-hdr", PageID: "ops", Presentation: PresentationHTML, Entry: "ui/ops.html"}},
		},
		{
			name:  "tsx presentation requires entry",
			slots: []UISlotDecl{{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"}, {Kind: UISlotPageHeader, ID: "ops-hdr", PageID: "ops", Presentation: PresentationTSX}},
		},
		{
			name:  "tsx presentation rejects html entry",
			slots: []UISlotDecl{{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"}, {Kind: UISlotPageHeader, ID: "ops-hdr", PageID: "ops", Presentation: PresentationTSX, Entry: "ui/ops.html"}},
		},
		{
			name:  "implicit presentation rejects tsx entry",
			slots: []UISlotDecl{{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"}, {Kind: UISlotPageHeader, ID: "ops-hdr", PageID: "ops", Entry: "ui/Header.tsx"}},
		},
		{
			name: "duplicate page_header bound to same pageId",
			slots: []UISlotDecl{
				{Kind: UISlotPage, ID: "ops", Entry: "ui/ops.html"},
				{Kind: UISlotPageHeader, ID: "hdr-1", PageID: "ops", Presentation: PresentationTSX, Entry: "ui/Header.tsx"},
				{Kind: UISlotPageHeader, ID: "hdr-2", PageID: "ops", Presentation: PresentationTSX, Entry: "ui/Header.tsx"},
			},
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			bm := baseManifestForSlotTest(tc.slots)
			bm.UIAssets = []AssetDigest{
				{Path: "ui/ops.html", SHA256: strings.Repeat("b", 64)},
				{Path: "ui/Header.tsx", SHA256: strings.Repeat("d", 64)},
			}
			braw, err := json.Marshal(bm)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if _, err := ParseManifest(braw); err == nil {
				t.Fatalf("expected ParseManifest error for %s", tc.name)
			}
		})
	}

	mTSX := baseManifestForSlotTest([]UISlotDecl{
		{Kind: UISlotPage, ID: "ops", Title: "Ops", Presentation: PresentationTSX, Entry: "ui/Ops.tsx"},
		{Kind: UISlotPageSidebar, ID: "ops-sidebar", Title: "Hosts", PageID: "ops", Presentation: PresentationTSX, Entry: "ui/Sidebar.tsx"},
		{Kind: UISlotPageHeader, ID: "ops-header", Title: "Ops Header", PageID: "ops", Presentation: PresentationTSX, Entry: "ui/Header.tsx"},
	})
	mTSX.UIAssets = []AssetDigest{
		{Path: "ui/Ops.tsx", SHA256: strings.Repeat("c", 64)},
		{Path: "ui/Sidebar.tsx", SHA256: strings.Repeat("d", 64)},
		{Path: "ui/Header.tsx", SHA256: strings.Repeat("e", 64)},
	}
	rawTSX, err := json.Marshal(mTSX)
	if err != nil {
		t.Fatalf("marshal tsx page_header manifest: %v", err)
	}
	parsedTSX, err := ParseManifest(rawTSX)
	if err != nil {
		t.Fatalf("ParseManifest valid tsx page_header failed: %v", err)
	}
	if got := parsedTSX.UISlots[2]; got.Kind != UISlotPageHeader || got.PageID != "ops" || got.Presentation != PresentationTSX || got.Entry != "ui/Header.tsx" {
		t.Fatalf("unexpected parsed tsx page_header slot: %+v", got)
	}
}
