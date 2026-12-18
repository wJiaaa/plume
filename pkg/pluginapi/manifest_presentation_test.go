// manifest_presentation_test.go 验证清单里插件目录分类、图标与入口多语言文案的解码、往返和非法值拦截。
package pluginapi

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func presentationManifest() Manifest {
	m := baseManifestForSlotTest([]UISlotDecl{{
		Kind:        UISlotPage,
		ID:          "pulls",
		Title:       "拉取请求",
		Description: "查看仓库的拉取请求",
		Entry:       "ui/pulls.html",
		Locales:     map[string]UISlotText{LocaleEn: {Title: "Pull Requests"}},
	}})
	m.Category = CategoryWorkflow
	m.Icon = "git-pull-request"
	m.UIAssets = []AssetDigest{{Path: "ui/pulls.html", SHA256: strings.Repeat("b", 64)}}
	return m
}

func TestParseManifestCatalogPresentationRoundTrip(t *testing.T) {
	raw, err := json.Marshal(presentationManifest())
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	parsed, err := ParseManifest(raw)
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	if parsed.Category != CategoryWorkflow || parsed.Icon != "git-pull-request" {
		t.Fatalf("category/icon = %q/%q", parsed.Category, parsed.Icon)
	}
	slot := parsed.UISlots[0]
	if slot.Description != "查看仓库的拉取请求" {
		t.Fatalf("slot description = %q", slot.Description)
	}
	if want := map[string]UISlotText{LocaleEn: {Title: "Pull Requests"}}; !reflect.DeepEqual(slot.Locales, want) {
		t.Fatalf("slot locales = %+v, want %+v", slot.Locales, want)
	}
}

func TestParseManifestRejectsInvalidCatalogPresentation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(top, slot map[string]any)
	}{
		{"unknown category", func(top, _ map[string]any) { top["category"] = "tools" }},
		{"icon too long", func(top, _ map[string]any) { top["icon"] = strings.Repeat("a", 65) }},
		{"slot description too long", func(_, slot map[string]any) { slot["description"] = strings.Repeat("说", 201) }},
		{"unsupported locale", func(_, slot map[string]any) {
			slot["locales"] = map[string]any{"fr": map[string]any{"title": "Demandes"}}
		}},
		{"empty locale entry", func(_, slot map[string]any) { slot["locales"] = map[string]any{"en": map[string]any{}} }},
		{"unknown locale field", func(_, slot map[string]any) {
			slot["locales"] = map[string]any{"en": map[string]any{"title": "Pulls", "tooltip": "Pulls"}}
		}},
		{"locale entry not object", func(_, slot map[string]any) { slot["locales"] = map[string]any{"en": "Pulls"} }},
		{"locales not object", func(_, slot map[string]any) { slot["locales"] = []any{"en"} }},
		{"locale title too long", func(_, slot map[string]any) {
			slot["locales"] = map[string]any{"en": map[string]any{"title": strings.Repeat("a", 81)}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(presentationManifest())
			if err != nil {
				t.Fatalf("marshal manifest: %v", err)
			}
			var top map[string]any
			if err := json.Unmarshal(raw, &top); err != nil {
				t.Fatalf("unmarshal manifest: %v", err)
			}
			tc.mutate(top, top["uiSlots"].([]any)[0].(map[string]any))
			if raw, err = json.Marshal(top); err != nil {
				t.Fatalf("re-marshal manifest: %v", err)
			}
			if _, err := ParseManifest(raw); err == nil {
				t.Fatal("ParseManifest accepted invalid catalog presentation")
			}
		})
	}
}

func TestUISlotDeclTextFallsBackPerField(t *testing.T) {
	d := UISlotDecl{
		Title:       "画廊",
		Description: "查看生成的图片",
		Locales:     map[string]UISlotText{LocaleEn: {Title: "Gallery"}},
	}
	if got, want := d.Text(LocaleEn), (UISlotText{Title: "Gallery", Description: "查看生成的图片"}); got != want {
		t.Fatalf("Text(en) = %+v, want %+v", got, want)
	}
	if got, want := d.Text(LocaleZhHans), (UISlotText{Title: "画廊", Description: "查看生成的图片"}); got != want {
		t.Fatalf("Text(zh-Hans) = %+v, want %+v", got, want)
	}
	if got := d.Text("fr"); got.Title != "画廊" {
		t.Fatalf("Text(fr) title = %q, want default title", got.Title)
	}
}
