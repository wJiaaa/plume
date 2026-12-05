package skinstudio

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/skinstudio/background"
)

func TestBuiltinPresetsAllValidAndHighContrast(t *testing.T) {
	presets := BuiltinPresets()
	if len(presets) != 12 {
		t.Fatalf("want 12 builtin presets, got %d", len(presets))
	}
	seen := map[string]bool{}
	for _, p := range presets {
		if seen[p.ID] {
			t.Fatalf("duplicate preset id %q", p.ID)
		}
		seen[p.ID] = true
		if !p.Builtin {
			t.Fatalf("preset %q should be builtin", p.ID)
		}
		if _, err := ValidateSkin(p.ToSkin()); err != nil {
			t.Fatalf("preset %q failed validation: %v", p.ID, err)
		}
		res := ResolveSkinTokens(p.ToSkin())
		for _, req := range []string{"root", "shell", "sidebar", "card", "input", "float", "ink", "accent", "line"} {
			if _, ok := res.Colors[req]; !ok {
				t.Fatalf("preset %q missing resolved token %q", p.ID, req)
			}
		}
	}
	for _, toneID := range []string{"light-tone-sky", "light-tone-lavender", "light-tone-celadon"} {
		found := false
		for _, p := range presets {
			if p.ID == toneID {
				found = true
				if p.Backdrop == nil || p.Backdrop.From == "" || p.Backdrop.To == "" {
					t.Fatalf("tone preset %q must include backdrop gradient", toneID)
				}
			}
		}
		if !found {
			t.Fatalf("missing tone preset %q", toneID)
		}
	}
}

func TestParseSkinValidationBoundaries(t *testing.T) {
	baseColors := map[string]any{
		"bgRoot": "#f7f7f8", "bgMain": "#ffffff", "bgSidebar": "#f0f0f2",
		"bgElevated": "#fafafa", "bgHover": "#e8e8ec", "bgActive": "#dfdfe4",
		"textPrimary": "#27272a", "textSecondary": "#5f5f68", "textTertiary": "#71717b",
		"accent": "#1b4ed8", "accentDim": "#e0e6f7", "border": "#e4e4e7",
	}

	valid, err := ParseSkinMap(map[string]any{
		"name":     "  自定义暖白  ",
		"base":     "light",
		"colors":   baseColors,
		"backdrop": map[string]any{"from": "#e5e9f0", "to": "#d8dee9"},
		"tokens": map[string]any{
			"card-hover":   "color-mix(in srgb, var(--plume-fg) 6%, transparent)",
			"window-tint":  "color-mix(in srgb, oklch(0.965992 0.009326 99.984) 70%, transparent)",
			"radius-panel": "14px",
		},
	})
	if err != nil {
		t.Fatalf("valid skin rejected: %v", err)
	}
	if valid.Name != "自定义暖白" || valid.Colors.BgRoot != "#F7F7F8" {
		t.Fatalf("unexpected normalized skin: %+v", valid)
	}

	// 低对比度必须拒绝。
	low := map[string]any{}
	for k, v := range baseColors {
		low[k] = v
	}
	low["textPrimary"] = "#F0F0F2"
	if _, err := ParseSkinMap(map[string]any{"name": "bad", "base": "light", "colors": low}); ErrorCodeOf(err) != ErrLowContrast {
		t.Fatalf("want lowContrast, got %v", err)
	}

	// root-image 和 CSS 注入字符必须拒绝。
	for _, badTok := range []map[string]any{
		{"root-image": "url(https://evil.test/x.png)"},
		{"bg": "#ffffff; background: red"},
		{"bg": "expression(alert(1))"},
		{"unknown-token": "#ffffff"},
	} {
		_, err := ParseSkinMap(map[string]any{
			"name": "badtok", "base": "light", "colors": baseColors, "tokens": badTok,
		})
		if ErrorCodeOf(err) != ErrInvalidTokens {
			t.Fatalf("bad token %v: want invalidTokens, got %v", badTok, err)
		}
	}
}

func TestCSSColorEvaluationAndColorMix(t *testing.T) {
	// Clawd Light tokens 中同时存在 oklch、rgb / alpha、color-mix(in srgb, ...)。
	presets := BuiltinPresets()
	var clawd StudioSkin
	for _, p := range presets {
		if p.ID == "light-clawd" {
			clawd = p
			break
		}
	}
	res := ResolveSkinTokens(clawd.ToSkin())
	hover, ok := res.Colors["card-hover"]
	if !ok || hover.R != 127 || math.Abs(float64(hover.A-0.14)) > 0.01 {
		t.Fatalf("unexpected card-hover: %+v (ok=%v)", hover, ok)
	}
	wt, ok := res.Colors["window-tint"]
	if !ok || math.Abs(float64(wt.A-0.70)) > 0.02 {
		t.Fatalf("unexpected window-tint: %+v (ok=%v)", wt, ok)
	}
	if !res.HasRadiusPan || res.RadiusPanel != 14 {
		t.Fatalf("want radius-panel=14, got %v (%v)", res.RadiusPanel, res.HasRadiusPan)
	}

	// 验证 var(--plume-fg) 在 color-mix 中能正确求值。
	t3 := presets[0]
	t3Res := ResolveSkinTokens(t3.ToSkin())
	t3Hover := t3Res.Colors["card-hover"]
	if t3Hover.R != 0x27 || t3Hover.G != 0x27 || t3Hover.B != 0x2A || math.Abs(float64(t3Hover.A-0.06)) > 0.01 {
		t.Fatalf("unexpected t3 card-hover: %+v", t3Hover)
	}
}

func TestStorePersistenceCorruptProtectionAndToolFlow(t *testing.T) {
	dir := t.TempDir()
	var changes int
	store := NewStore(dir, func(View) { changes++ })
	if err := store.LoadErr(); err != nil {
		t.Fatalf("empty dir should not error: %v", err)
	}

	tool := NewThemeTool(store)
	// 1. list 返回 12 套预设且 activeId=null。
	out := tool.Execute(context.Background(), nil, json.RawMessage(`{"action":"list"}`))
	if out.IsError {
		t.Fatalf("list failed: %s", out.Content)
	}
	var view View
	if err := json.Unmarshal([]byte(out.Content), &view); err != nil {
		t.Fatalf("decode list output: %v", err)
	}
	if len(view.Skins) != 12 || view.ActiveID != nil {
		t.Fatalf("unexpected initial view: len=%d active=%v", len(view.Skins), view.ActiveID)
	}

	// 2. apply 切换到内置预设 light-clawd。
	out = tool.Execute(context.Background(), nil, json.RawMessage(`{"action":"apply","id":"light-clawd"}`))
	if out.IsError {
		t.Fatalf("apply preset failed: %s", out.Content)
	}
	if changes != 1 {
		t.Fatalf("want 1 change callback, got %d", changes)
	}

	// 3. save 仅给 name 时复制当前激活皮肤（不改变 activeId）。
	out = tool.Execute(context.Background(), nil, json.RawMessage(`{"action":"save","name":"我的暖纸"}`))
	if out.IsError {
		t.Fatalf("save copy failed: %s", out.Content)
	}
	if err := json.Unmarshal([]byte(out.Content), &view); err != nil {
		t.Fatalf("decode save output: %v", err)
	}
	if len(view.Skins) != 13 {
		t.Fatalf("want 13 skins after save, got %d", len(view.Skins))
	}
	customID := view.Skins[12].ID
	if !strings.HasPrefix(customID, "custom-") {
		t.Fatalf("unexpected custom id: %q", customID)
	}
	if view.ActiveID == nil || *view.ActiveID != "light-clawd" {
		t.Fatalf("save should not change activeId, got %v", view.ActiveID)
	}

	// 4. apply 新皮肤 id 并在重新打开 Store 后完整恢复。
	out = tool.Execute(context.Background(), nil, json.RawMessage(`{"action":"apply","id":"`+customID+`"}`))
	if out.IsError {
		t.Fatalf("apply custom failed: %s", out.Content)
	}
	reloaded := NewStore(dir, nil)
	rView, err := reloaded.View()
	if err != nil {
		t.Fatalf("reloaded view failed: %v", err)
	}
	if len(rView.Skins) != 13 || rView.ActiveID == nil || *rView.ActiveID != customID {
		t.Fatalf("reloaded state mismatch: len=%d active=%v", len(rView.Skins), rView.ActiveID)
	}

	// 5. 内置预设不可删除；删除当前激活自定义皮肤后 activeId 回到 nil。
	out = tool.Execute(context.Background(), nil, json.RawMessage(`{"action":"remove","id":"light-clawd"}`))
	if !out.IsError {
		t.Fatalf("removing builtin must fail")
	}
	out = tool.Execute(context.Background(), nil, json.RawMessage(`{"action":"remove","id":"`+customID+`"}`))
	if out.IsError {
		t.Fatalf("remove custom failed: %s", out.Content)
	}
	if err := json.Unmarshal([]byte(out.Content), &view); err != nil {
		t.Fatalf("decode remove output: %v", err)
	}
	if len(view.Skins) != 12 || view.ActiveID != nil {
		t.Fatalf("after removing active custom skin, want len=12 active=nil, got len=%d active=%v", len(view.Skins), view.ActiveID)
	}

	// 6. apply 同时给 id 和 name 必须报错。
	out = tool.Execute(context.Background(), nil, json.RawMessage(`{"action":"apply","id":"light-clawd","name":"conflict"}`))
	if !out.IsError {
		t.Fatalf("apply with both id and name must error")
	}

	// 7. 坏文件保护：损坏 skins.json 后加载报错且绝不覆盖原文件。
	corruptPath := filepath.Join(dir, "skin-studio", "skins.json")
	corruptRaw := "{not valid json"
	if err := os.WriteFile(corruptPath, []byte(corruptRaw), 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}
	badStore := NewStore(dir, nil)
	if ErrorCodeOf(badStore.LoadErr()) != ErrInvalidLibrary {
		t.Fatalf("want invalidLibrary, got %v", badStore.LoadErr())
	}
	if _, err := badStore.Apply(nil); ErrorCodeOf(err) != ErrInvalidLibrary {
		t.Fatalf("mutate on broken store must fail without overwriting, got %v", err)
	}
	gotRaw, _ := os.ReadFile(corruptPath)
	if string(gotRaw) != corruptRaw {
		t.Fatalf("corrupt file was overwritten: %q", string(gotRaw))
	}
}

func TestSkinBackgroundSlotValidationAndPersistence(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	img.SetNRGBA(0, 0, color.NRGBA{R: 20, G: 80, B: 140, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())

	base := BuiltinPresets()[0].ToSkin()
	base.Name = "WithBG"
	off := false
	base.Background = &background.SkinBackground{
		DataURL:   dataURL,
		Fit:       background.FitTile,
		Strength:  0.38,
		Effect:    background.EffectDither,
		OnNewChat: nil,
		InChat:    &off,
	}

	dir := t.TempDir()
	st := NewStore(dir, nil)
	v, err := st.Save(base, true)
	if err != nil {
		t.Fatalf("save skin with background failed: %v", err)
	}
	act, ok := v.ActiveSkin()
	if !ok || act.Background == nil || act.Background.Effect != background.EffectDither || act.Background.ShowInChat() {
		t.Fatalf("unexpected active skin background: %+v", act.Background)
	}

	reloaded := NewStore(dir, nil)
	rv, err := reloaded.View()
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	rAct, ok := rv.ActiveSkin()
	if !ok || rAct.Background == nil || rAct.Background.DataURL != dataURL || rAct.Background.Fit != background.FitTile {
		t.Fatalf("reloaded background mismatch: %+v", rAct.Background)
	}

	bad := base
	bad.Background = &background.SkinBackground{DataURL: "data:text/plain;base64,aGVsbG8="}
	if _, err := ValidateSkin(bad); ErrorCodeOf(err) != ErrInvalidBackground {
		t.Fatalf("expected ErrInvalidBackground, got %v", err)
	}
}
