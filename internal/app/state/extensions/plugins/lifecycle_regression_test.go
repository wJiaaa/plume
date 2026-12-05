// lifecycle_regression_test.go 回归验证 ShutdownAll 清 enabled、CleanupPanelTab 与 AllSettingsOverlayContributors 覆盖已禁用插件。
package plugins

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type cleanupOverlayStub struct {
	id           string
	enabled      bool
	cleanedTabs  []int
	overlayReset int
}

func (s *cleanupOverlayStub) Manifest() BuiltinManifest {
	return BuiltinManifest{ID: s.id, Version: "1.0.0", DefaultEnabled: true, CanDisable: true}
}
func (s *cleanupOverlayStub) Activate(HostContext) error { s.enabled = true; return nil }
func (s *cleanupOverlayStub) Deactivate(context.Context) error {
	s.enabled = false
	return nil
}
func (s *cleanupOverlayStub) PanelSpecs(locales.Messages) []PluginPanelSpec {
	if !s.enabled {
		return nil
	}
	return []PluginPanelSpec{{Kind: "stub-panel", Title: "Stub"}}
}
func (s *cleanupOverlayStub) BuildPanelBody(*ui.Context, theme.Palette, locales.Messages, PanelBodyReq) {
}
func (s *cleanupOverlayStub) CleanupPanelTab(tabID int, kind string) {
	if kind != "stub-panel" {
		return
	}
	s.cleanedTabs = append(s.cleanedTabs, tabID)
}
func (s *cleanupOverlayStub) PanelConsumesEscape(*ui.Context, int, string) bool { return false }
func (s *cleanupOverlayStub) HasSettingsOverlay() bool                          { return false }
func (s *cleanupOverlayStub) BuildSettingsOverlays(*ui.Context, theme.Palette, locales.Messages) {
}
func (s *cleanupOverlayStub) ResetSettingsOverlays() { s.overlayReset++ }

func TestShutdownDisablesAndCleanupCoversDisabledPlugins(t *testing.T) {
	reg := NewRegistry()
	p := &cleanupOverlayStub{id: "plume.stub-cleanup"}
	if err := reg.Register(p); err != nil {
		t.Fatal(err)
	}
	if err := reg.ActivateAll(nil); err != nil {
		t.Fatal(err)
	}
	if err := reg.ShutdownAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if reg.IsEnabled(p.id) {
		t.Fatal("ShutdownAll must mark plugin disabled")
	}
	if len(reg.PanelTabContributors()) != 0 {
		t.Fatal("disabled plugin must not appear in PanelTabContributors after ShutdownAll")
	}
	reg.CleanupPanelTab(77, "stub-panel")
	if len(p.cleanedTabs) != 1 || p.cleanedTabs[0] != 77 {
		t.Fatalf("CleanupPanelTab must still reach disabled plugin, got %v", p.cleanedTabs)
	}
	for _, soc := range reg.AllSettingsOverlayContributors() {
		soc.ResetSettingsOverlays()
	}
	if p.overlayReset != 1 {
		t.Fatalf("AllSettingsOverlayContributors must reach disabled plugin, got resets=%d", p.overlayReset)
	}
}
