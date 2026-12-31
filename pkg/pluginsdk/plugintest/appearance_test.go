// appearance_test.go 校验假宿主在 select_static_skin 时完整保留静态皮肤的 Markdown 样式配置。
package plugintest

import (
	"encoding/json"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestSelectStaticSkinPreservesMarkdownSpec(t *testing.T) {
	tint := 24
	lineHeight := 160
	mdSpec := &pluginapi.AppearanceMarkdownSpec{
		Preset:        "editorial",
		InlineStyle:   "tinted",
		InlineTintPct: &tint,
		CodeStyle:     "soft",
		LineHeightPct: &lineHeight,
	}

	b := newFakeBackend()
	b.appearance.StaticSkins = []pluginapi.AppearanceStaticSkinSummary{{
		ID:             "skin-editorial",
		PluginID:       "com.example.theme",
		ManifestSkinID: "editorial",
		Name:           "Editorial",
		Base:           "light",
		Colors:         map[string]string{"bg": "#ffffff"},
		BackdropFrom:   "#ffffff",
		BackdropTo:     "#f5f5f5",
		Markdown:       mdSpec,
	}}

	payload, err := json.Marshal(pluginapi.AppearanceSelectStaticSkinRequest{SkinID: "skin-editorial"})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	res, err := b.handleAppearance(pluginapi.CapabilityRequest{
		Capability: pluginapi.CapAppearanceWrite,
		Action:     pluginapi.AppearanceActionSelectStaticSkin,
		Payload:    payload,
	})
	if err != nil {
		t.Fatalf("handleAppearance select_static_skin failed: %v", err)
	}

	var state pluginapi.AppearanceStateResponse
	if err := json.Unmarshal(res.Data, &state); err != nil {
		t.Fatalf("unmarshal state: %v", err)
	}
	if state.ActiveSkin == nil || state.ActiveSkin.Markdown == nil {
		t.Fatalf("ActiveSkin.Markdown must be preserved, got %+v", state.ActiveSkin)
	}
	got := state.ActiveSkin.Markdown
	if got.Preset != "editorial" || got.InlineStyle != "tinted" || got.CodeStyle != "soft" ||
		got.InlineTintPct == nil || *got.InlineTintPct != 24 ||
		got.LineHeightPct == nil || *got.LineHeightPct != 160 {
		t.Fatalf("unexpected Markdown spec: %+v", got)
	}
}
