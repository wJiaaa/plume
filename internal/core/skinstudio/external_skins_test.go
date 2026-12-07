// external_skins_test.go 验证外部插件皮肤转换、WCAG 对比度拦截、只读隔离、零 skins.json 落盘及停用回退行为。
package skinstudio

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestConvertPluginSkinManifestValidAndWCAGReject(t *testing.T) {
	valid := uischema.SkinManifest{
		ID:   "nordic",
		Name: "Nordic Theme",
		Light: map[string]string{
			"bgMain":      "#fff",
			"accent":      "#1D4ED8FF",
			"textPrimary": "#111827",
		},
		Dark: map[string]string{
			"bgMain":      "#0B1020",
			"textPrimary": "#F8FAFC",
			"accent":      "#60A5FA",
		},
		Backdrop: &uischema.SkinBackdropSpec{
			From:     "#EEF2FF",
			To:       "#E0E7FF",
			DarkFrom: "#0F172A",
			DarkTo:   "#1E293B",
		},
	}
	skins, err := ConvertPluginSkinManifest("com.acme.theme", valid)
	if err != nil {
		t.Fatalf("ConvertPluginSkinManifest valid failed: %v", err)
	}
	if len(skins) != 2 {
		t.Fatalf("expected 2 variants (light + dark), got %d", len(skins))
	}
	if skins[0].ID != "ext:com.acme.theme:nordic:light" || !skins[0].IsReadOnly() || skins[0].PluginID != "com.acme.theme" {
		t.Fatalf("unexpected light variant: %+v", skins[0])
	}
	if skins[0].Colors.BgMain != "#FFFFFF" || skins[0].Colors.Accent != "#1D4ED8" {
		t.Fatalf("expected normalized hex colors, got %+v", skins[0].Colors)
	}
	if skins[1].ID != "ext:com.acme.theme:nordic:dark" || skins[1].Backdrop == nil || skins[1].Backdrop.From != "#0F172A" {
		t.Fatalf("unexpected dark variant: %+v", skins[1])
	}

	// 1b. 验证 elevated 映射到 BgActive 且驼峰 bgHover 不被默认 card-hover 交互 token 遮蔽。
	hoverSkin, err := ConvertPluginSkinManifest("com.acme.theme", uischema.SkinManifest{
		ID:   "hover-check",
		Name: "Hover Check",
		Light: map[string]string{
			"bgHover":       "#F1F5F9",
			"elevated":      "#E8EEF5",
			"textPrimary":   "#0F172A",
			"textSecondary": "#334155",
			"textTertiary":  "#475569",
		},
	})
	if err != nil {
		t.Fatalf("ConvertPluginSkinManifest hover-check failed: %v", err)
	}
	if hoverSkin[0].Colors.BgActive != "#E8EEF5" {
		t.Fatalf("expected elevated token to map to Colors.BgActive (#E8EEF5), got %q", hoverSkin[0].Colors.BgActive)
	}
	if _, shadowed := hoverSkin[0].Tokens["card-hover"]; shadowed {
		t.Fatalf("expected default card-hover interaction token cleared when bgHover is overridden, got %q", hoverSkin[0].Tokens["card-hover"])
	}
	resolved := ResolveSkinTokens(hoverSkin[0].ToSkin())
	wantHover, ok := ParseCSSColor("#F1F5F9", nil)
	if !ok {
		t.Fatal("failed to parse expected hex color")
	}
	if got := resolved.Colors["card-hover"]; got != wantHover {
		t.Fatalf("expected resolved card-hover to match bgHover %+v, got %+v", wantHover, got)
	}

	lowContrast := uischema.SkinManifest{
		ID:   "washed",
		Name: "Washed Out",
		Light: map[string]string{
			"bgMain":      "#FFFFFF",
			"textPrimary": "#EEEEEE",
		},
	}
	if _, err := ConvertPluginSkinManifest("com.acme.theme", lowContrast); ErrorCodeOf(err) != ErrLowContrast {
		t.Fatalf("expected ErrLowContrast for low-contrast plugin skin, got %v", err)
	}
}

func TestStoreExternalSkinsReadOnlyNeverPersistedAndAutoFallback(t *testing.T) {
	dataDir := t.TempDir()
	changes := 0
	st := NewStore(dataDir, func(View) { changes++ })

	skins, err := ConvertPluginSkinManifest("com.acme.theme", uischema.SkinManifest{
		ID:    "forest",
		Name:  "Forest",
		Light: map[string]string{"accent": "#15803D"},
	})
	if err != nil {
		t.Fatal(err)
	}
	extID := skins[0].ID

	st.SetExternalSkins("com.acme.theme", skins)
	if changes == 0 {
		t.Fatal("expected SetExternalSkins to notify onChange")
	}

	// 1. Apply 生效，但绝不把 ext: 皮肤或 ext: activeId 写入 skins.json。
	view, err := st.Apply(&extID)
	if err != nil {
		t.Fatalf("Apply external skin failed: %v", err)
	}
	if active, ok := view.ActiveSkin(); !ok || active.ID != extID {
		t.Fatalf("expected active skin %q, got ok=%v active=%+v", extID, ok, active)
	}
	rawFile, err := os.ReadFile(filepath.Join(dataDir, "skin-studio", "skins.json"))
	if err != nil {
		t.Fatalf("read skins.json: %v", err)
	}
	if strings.Contains(string(rawFile), ExternalSkinIDPrefix) {
		t.Fatalf("skins.json must never persist external skin IDs, got:\n%s", string(rawFile))
	}

	// 2. 重启前（尚未加载插件）独立打开 NewStore 绝不能报 ErrInvalidLibrary；
	// 已激活外置皮肤的 Store 执行 Reload() 时必须保留当前内存激活的外置皮肤。
	reopened := NewStore(dataDir, nil)
	if reopened.LoadErr() != nil {
		t.Fatalf("reopened Store must stay healthy without external plugin loaded: %v", reopened.LoadErr())
	}
	if err := st.Reload(); err != nil {
		t.Fatalf("Reload with active external skin failed: %v", err)
	}
	afterReload, err := st.View()
	if err != nil {
		t.Fatal(err)
	}
	if afterReload.ActiveID == nil || *afterReload.ActiveID != extID {
		t.Fatalf("expected Reload() to preserve active external skin %q, got %v", extID, afterReload.ActiveID)
	}

	// 3. 外置皮肤拒绝 Remove，但允许 SaveCurrent 另存为持久化自定义副本。
	if _, err := st.Remove(extID); ErrorCodeOf(err) != ErrBuiltinSkin {
		t.Fatalf("expected ErrBuiltinSkin when removing external skin, got %v", err)
	}
	forkView, err := st.SaveCurrent("My Forest Fork", false)
	if err != nil {
		t.Fatalf("SaveCurrent from active external skin failed: %v", err)
	}
	if forkView.ActiveID == nil || *forkView.ActiveID != extID {
		t.Fatalf("expected activeID to remain %q when applyNow=false, got %v", extID, forkView.ActiveID)
	}

	// 4. 插件停用移除外置皮肤时，激活态自动回退为 nil 恢复默认外观。
	st.SetExternalSkins("com.acme.theme", nil)
	afterDisable, err := st.View()
	if err != nil {
		t.Fatal(err)
	}
	if afterDisable.ActiveID != nil {
		t.Fatalf("expected ActiveID reset to nil after disabling active external skin, got %q", *afterDisable.ActiveID)
	}
	for _, sk := range afterDisable.Skins {
		if sk.ID == extID {
			t.Fatalf("disabled external skin %q should be removed from View", extID)
		}
	}
}
