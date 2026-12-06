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
		API:             V2_0Range,
		Runtime:         RuntimeNode,
		Artifacts: map[string]Artifact{
			"any": {Path: "dist/index.mjs", SHA256: strings.Repeat("a", 64)},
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
