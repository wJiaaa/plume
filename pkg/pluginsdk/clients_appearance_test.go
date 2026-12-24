package pluginsdk_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestAppearanceClientAndPublishDocumentForSurface(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.skin", Version: "1.0.0", API: pluginapi.V2_12Range})
	if srv.Identity().API != pluginapi.V2_12Range {
		t.Fatalf("expected explicit SDK API range V2_12Range, got %+v", srv.Identity().API)
	}

	if err := srv.Tool("apply_demo", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		st, err := run.Host.Appearance().ApplyOverride(ctx, pluginapi.AppearanceOverrideRequest{
			Skin: pluginapi.AppearanceResolvedSkin{
				ID:   "demo-dark",
				Name: "Demo Dark",
				Base: "dark",
				Colors: map[string]string{
					"root": "#111318",
				},
			},
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if st.Source != "runtime" || st.ActiveSkin == nil || st.ActiveSkin.ID != "demo-dark" {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "unexpected appearance state")
		}
		if _, err := run.Host.Appearance().SetGrain(ctx, pluginapi.AppearanceGrainRequest{Grain: "subtle"}); err != nil {
			return pluginapi.ToolResult{}, err
		}
		if _, err := run.Host.Appearance().SetSystemTheme(ctx, pluginapi.AppearanceSystemThemeRequest{
			ThemeSource:  "dark",
			GestureToken: "gt:test-1",
		}); err != nil {
			return pluginapi.ToolResult{}, err
		}

		// 验证 PublishDocumentForSurface 可定向发布 <= 64 KiB 的 SlotSidebarFooter 文档，且拒绝超限与 SlotModal 文档。
		footerDoc := uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			Slot:          uischema.SlotSidebarFooter,
			ID:            "skin-quick",
			Title:         "Skin Studio",
			Nodes:         []uischema.Node{{Kind: uischema.NodeText, Text: "ok"}},
		}
		if err := run.Host.PublishDocumentForSurface(ctx, "skin-quick", "skin-quick", 1, footerDoc); err != nil {
			return pluginapi.ToolResult{}, err
		}

		oversizedDoc := footerDoc
		for range 40 {
			oversizedDoc.Nodes = append(oversizedDoc.Nodes, uischema.Node{
				Kind: uischema.NodeText,
				Text: strings.Repeat("m", 1800),
			})
		}
		if err := run.Host.PublishDocumentForSurface(ctx, "skin-quick", "skin-quick", 2, oversizedDoc); err == nil {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "oversized footer doc should fail")
		}

		modalDoc := uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			Slot:          uischema.SlotModal,
			ID:            "skin-modal",
			Title:         "Skin Studio",
			Nodes:         []uischema.Node{{Kind: uischema.NodeText, Text: "x"}},
		}
		if err := run.Host.PublishDocumentForSurface(ctx, "skin-modal", "skin-modal", 1, modalDoc); err == nil {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "declarative modal doc should fail")
		}
		return pluginapi.ToolResult{Content: "ok"}, nil
	}); err != nil {
		t.Fatalf("register tool: %v", err)
	}

	h := plugintest.New(t, srv, plugintest.WithCapabilities(
		pluginapi.CapAppearanceRead,
		pluginapi.CapAppearanceWrite,
		pluginapi.CapUIPublish,
	))
	res, err := h.CallTool("apply_demo", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
	if res.Result.Content != "ok" {
		t.Fatalf("unexpected tool content: %q", res.Result.Content)
	}
	pubs := h.PublishedUIs()
	if len(pubs) != 1 || pubs[0].SurfaceID != "skin-quick" || pubs[0].SlotID != "skin-quick" || len(pubs[0].Document) > uischema.MaxDocumentBytes {
		t.Fatalf("unexpected published footer snapshot: %+v", pubs)
	}
}
