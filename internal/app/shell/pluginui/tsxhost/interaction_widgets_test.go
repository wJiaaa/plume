// interaction_widgets_test.go 验证 PlumeContextMenu、PlumeKeyScope、PlumeTextField 键控回调与环境尺寸/窗口态信号。
package tsxhost

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func mountInteractionTestSurface(t *testing.T, ctrl *Controller, spec MountSpec, w, h float32) *ui.Tester {
	t.Helper()
	return ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, w, h)
}

func TestPlumeContextMenuRightClickOverlayGuardAndSelection(t *testing.T) {
	src := `
import { Box, Column, Text, createSignal } from "mygo/ui"
import { PlumeContextMenu } from "mygo/go"

export default function ContextMenuDemo() {
  const [picked, setPicked] = createSignal("none")
  const [state, setState] = createSignal("closed")
  const items = () => JSON.stringify([
    { id: "connect", title: "Connect Now", icon: "terminal" },
    { id: "edit", title: "Edit Host", icon: "pencil" },
    { separator: true },
    { id: "delete", title: "Delete Host", icon: "trash-2", danger: true },
  ])

  return (
    <Column style={{ width: "fill", padding: 12, gap: 8 }}>
      <Text>{() => "picked:" + picked() + "|state:" + state()}</Text>
      <PlumeContextMenu
        key="host-row-ctx"
        label="Host Menu"
        items={() => items()}
        onOpen={() => setState("open")}
        onClose={() => setState("closed")}
        onSelect={(id: string) => setPicked(id)}
      >
        <Box
          label="Prod Web Target"
          style={{ width: "fill", height: 36, padding: 8, background: "#222" }}
        >
          <Text>prod-web-01</Text>
        </Box>
      </PlumeContextMenu>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"ContextMenuDemo.tsx": src})
	var overlayCount atomic.Int32
	var overlayOpen atomic.Bool

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-ctx", assets, pluginID == "com.example.ops"
			},
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-ctx", nil
			},
			SetSurfaceOverlayOpen: func(_ string, open bool) {
				overlayOpen.Store(open)
				if open {
					overlayCount.Add(1)
				}
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.ops",
		Origin:     "local",
		Generation: "gen-ctx",
		SurfaceID:  "ctx-surface-1",
		SlotID:     "sidebar",
		SlotKind:   pluginapi.UISlotPageSidebar,
		UISlot:     uischema.SlotPageSidebar,
		Entry:      "ui/ContextMenuDemo.tsx",
	}

	tt := mountInteractionTestSurface(t, ctrl, spec, 420, 360)
	defer tt.Close()
	tt.Frame()

	if err := tt.RightClick("Prod Web Target"); err != nil {
		t.Fatalf("RightClick target failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if !tt.HasText("Connect Now") || !tt.HasText("Delete Host") {
		t.Fatalf("expected context menu items visible after right-click, texts=%v", tt.Texts())
	}
	if !overlayOpen.Load() || overlayCount.Load() != 1 {
		t.Fatalf("expected overlay guard open=true count=1, got open=%v count=%d", overlayOpen.Load(), overlayCount.Load())
	}

	if err := tt.Click("Delete Host"); err != nil {
		t.Fatalf("Click context menu item failed: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if !tt.HasText("picked:delete|state:closed") {
		t.Fatalf("expected selected delete and closed state, texts=%v", tt.Texts())
	}
	if overlayOpen.Load() {
		t.Fatal("expected overlay guard cleared after menu selection")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}

func TestPlumeKeyScopeAndTextFieldKeyCallbacks(t *testing.T) {
	src := `
import { Box, Column, Text, createSignal } from "mygo/ui"
import { PlumeKeyScope, PlumeTextField } from "mygo/go"

export default function KeyScopeDemo() {
  const [log, setLog] = createSignal("")
  const [query, setQuery] = createSignal("hello")
  const appendLog = (entry: string) => setLog((prev) => prev ? prev + "," + entry : entry)

  return (
    <Column style={{ width: "fill", padding: 12, gap: 8 }}>
      <Text>{() => "log:" + log() + "|q:" + query()}</Text>
      <PlumeTextField
        key="search-box"
        label="Search Hosts"
        value={query}
        onChange={(v: string) => setQuery(v)}
        onEscape={() => {
          setQuery("")
          appendLog("tf:esc")
        }}
        onArrowDown={() => appendLog("tf:down")}
        onArrowUp={() => appendLog("tf:up")}
      />
      <PlumeKeyScope
        key="sftp-keys"
        keys="F2,Delete,Backspace,ArrowDown"
        focusable
        onKey={(k: string) => appendLog("scope:" + k)}
      >
        <Box focusable label="File Row" style={{ width: "fill", height: 28, padding: 4 }}>
          <Text>nginx.conf</Text>
        </Box>
      </PlumeKeyScope>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"KeyScopeDemo.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-key", assets, pluginID == "com.example.ops"
			},
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-key", nil
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.ops",
		Origin:     "local",
		Generation: "gen-key",
		SurfaceID:  "key-surface-1",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/KeyScopeDemo.tsx",
	}

	tt := mountInteractionTestSurface(t, ctrl, spec, 480, 320)
	defer tt.Close()
	tt.Frame()

	if err := tt.Click("Search Hosts"); err != nil {
		t.Fatalf("Click Search Hosts failed: %v", err)
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyUp)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	if !tt.HasText("log:tf:down,tf:up,tf:esc|q:") {
		t.Fatalf("expected PlumeTextField key callbacks to run and clear query, texts=%v", tt.Texts())
	}

	if err := tt.Click("File Row"); err != nil {
		t.Fatalf("Click File Row failed: %v", err)
	}
	tt.Key(0, ui.KeyF2)
	tt.Key(0, ui.KeyDelete)
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()

	if !tt.HasText("log:tf:down,tf:up,tf:esc,scope:F2,scope:Delete,scope:Backspace|q:") {
		t.Fatalf("expected PlumeKeyScope F2/Delete/Backspace callbacks, texts=%v", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}

func TestAmbientSurfaceSizeAndWindowSignals(t *testing.T) {
	src := `
import { Column, Text } from "mygo/ui"
import { useSignal } from "mygo/go"

export default function AmbientSignalsDemo() {
  const [winActive] = useSignal<boolean>("windowActive")
  const [winHidden] = useSignal<boolean>("windowHidden")
  const [surfW] = useSignal<number>("surfaceWidth")
  const [surfH] = useSignal<number>("surfaceHeight")
  return (
    <Column style={{ width: "fill", height: "fill" }}>
      <Text>{() => "active=" + String(winActive()) + "|hidden=" + String(winHidden()) + "|size=" + String(surfW()) + "x" + String(surfH())}</Text>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"AmbientSignalsDemo.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-amb", assets, pluginID == "com.example.ops"
			},
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-amb", nil
			},
			OnError: func(_ string, err error) {
				t.Errorf("unexpected tsx runtime error: %v", err)
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.ops",
		Origin:     "local",
		Generation: "gen-amb",
		SurfaceID:  "amb-surface-1",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/AmbientSignalsDemo.tsx",
	}

	tt := mountInteractionTestSurface(t, ctrl, spec, 1200, 720)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("size=1200x720") {
		t.Fatalf("expected initial surfaceWidth/surfaceHeight 1200x720, texts=%v", tt.Texts())
	}

	tt.Resize(960, 640)
	tt.Frame()
	if !tt.HasText("size=960x640") {
		t.Fatalf("expected updated surfaceWidth/surfaceHeight 960x640 after resize, texts=%v", tt.Texts())
	}

	dts, err := GeneratePluginTypeDefs()
	if err != nil {
		t.Fatalf("GeneratePluginTypeDefs failed: %v", err)
	}
	for _, want := range []string{"PlumeContextMenu", "PlumeKeyScope", "windowActive", "windowHidden", "surfaceWidth", "surfaceHeight"} {
		if !strings.Contains(dts, want) {
			t.Fatalf("generated .d.ts missing %q", want)
		}
	}
}
