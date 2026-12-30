// terminal_widget_test.go 验证 <PlumeTerminal> 动态流挂载与 PlumeHost.captureTerminalTail 行数钳制及错误拦截。
package tsxhost

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func TestTerminalWidgetRenderAndCaptureTailClamp(t *testing.T) {
	src := `
import { Column } from "mygo/ui"
import { PlumeTerminal } from "mygo/go"

export default function TermView() {
  return (
    <Column style={{ width: "fill", height: "fill" }}>
      <PlumeTerminal streamId="pty-main" fontSize={14} />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"TermView.tsx": src})
	var gotLines atomic.Int32
	var gotStream atomic.Value

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.example.term"
			},
			Locale: func() string { return "en" },
		},
		Terminal: TerminalHost{
			BuildTerminal: func(pluginID, _, streamID string, fontSize float32) {
				gotStream.Store(pluginID + ":" + streamID)
				if fontSize != 14 {
					t.Errorf("expected fontSize=14, got %v", fontSize)
				}
				ui.Text("Native Terminal Mounted")
			},
			CaptureTerminalTail: func(pluginID, streamID string, maxLines int) (string, error) {
				if pluginID != "com.example.term" || streamID != "pty-main" {
					return "", errors.New("access denied")
				}
				gotLines.Store(int32(maxLines))
				return "tail ok", nil
			},
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.term",
		Origin:     "market",
		Generation: "gen-1",
		SurfaceID:  "ext:com.example.term:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/TermView.tsx",
		Title:      "Term",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 640, 360)
	defer tt.Close()

	tt.Frame()
	if !tt.HasText("Native Terminal Mounted") {
		t.Fatalf("expected PlumeTerminal mounted, texts=%q", tt.Texts())
	}
	if got, _ := gotStream.Load().(string); got != "com.example.term:pty-main" {
		t.Fatalf("unexpected stream binding: %q", got)
	}

	rec := ctrl.surfaces[spec.SurfaceID]
	out, err := rec.bridge.CaptureTerminalTail("pty-main", 9999)
	if err != nil || out != "tail ok" {
		t.Fatalf("unexpected CaptureTerminalTail result: out=%q err=%v", out, err)
	}
	if gotLines.Load() != pluginapi.MaxTerminalTailLines {
		t.Fatalf("expected maxLines clamped to %d, got %d", pluginapi.MaxTerminalTailLines, gotLines.Load())
	}
	if _, err := rec.bridge.CaptureTerminalTail("other-pty", 50); err == nil || !strings.Contains(err.Error(), "access denied") {
		t.Fatalf("expected access denied for unowned stream, got %v", err)
	}
	if _, err := rec.bridge.CaptureTerminalTail("../bad", 50); err == nil {
		t.Fatal("expected invalid streamId rejected")
	}
}

func TestTerminalWidgetFontHotReload(t *testing.T) {
	src := `
import { Column, createSignal } from "mygo/ui"
import { PlumeButton, PlumeTerminal } from "mygo/go"

export default function TermFontView() {
  const [fontSize, setFontSize] = createSignal(14)
  return (
    <Column style={{ width: "fill", height: "fill" }}>
      <PlumeButton text="Larger" onClick={() => setFontSize(18)} />
      <PlumeTerminal streamId="pty-font" fontSize={() => fontSize()} />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"TermFontView.tsx": src})
	var buildCount atomic.Int32
	var updatedFont atomic.Int32

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.example.term"
			},
			Locale: func() string { return "en" },
		},
		Terminal: TerminalHost{
			BuildTerminal: func(_, _, _ string, fontSize float32) {
				buildCount.Add(1)
				if fontSize != 14 {
					t.Errorf("expected initial fontSize=14, got %v", fontSize)
				}
				ui.Text("Term Ready")
			},
			SetTerminalFont: func(pluginID, streamID string, fontSize float32) {
				if pluginID == "com.example.term" && streamID == "pty-font" {
					updatedFont.Store(int32(fontSize))
				}
			},
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.term",
		Origin:     "market",
		Generation: "gen-1",
		SurfaceID:  "ext:com.example.term:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/TermFontView.tsx",
		Title:      "Term",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 640, 360)
	defer tt.Close()

	tt.Frame()
	if buildCount.Load() != 1 {
		t.Fatalf("expected initial BuildTerminal count=1, got %d", buildCount.Load())
	}
	if err := tt.Click("Larger"); err != nil {
		t.Fatalf("click Larger: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if updatedFont.Load() == 18 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if updatedFont.Load() != 18 {
		t.Fatalf("expected SetTerminalFont called with 18, got %d", updatedFont.Load())
	}
	if buildCount.Load() != 1 {
		t.Fatalf("expected font hot-reload without rebuilding terminal, buildCount=%d", buildCount.Load())
	}
}

func TestTerminalWidgetThemeHotReloadAndApplyJSON(t *testing.T) {
	base := theme.ResolveTerminalColors(theme.Compute(false, theme.AccentBlue, 0.5))
	if got := theme.ApplyTerminalThemeJSON(base, ""); got != base {
		t.Fatal("empty theme json should preserve host baseline")
	}
	if got := theme.ApplyTerminalThemeJSON(base, "{bad"); got != base {
		t.Fatal("invalid theme json should preserve host baseline")
	}
	applied := theme.ApplyTerminalThemeJSON(base, `{"background":"#141729","foreground":"#10c96f","cursor":"#1de982","palette":["#1c2138","#ff5c7c"]}`)
	if wantBg, _ := theme.ParseHex("#141729"); applied.Background != wantBg || applied.CursorText != wantBg {
		t.Fatalf("unexpected background/cursorText: %+v", applied)
	}
	if wantFg, _ := theme.ParseHex("#10c96f"); applied.Foreground != wantFg {
		t.Fatalf("unexpected foreground: %+v", applied.Foreground)
	}
	if wantCur, _ := theme.ParseHex("#1de982"); applied.Cursor != wantCur {
		t.Fatalf("unexpected cursor: %+v", applied.Cursor)
	}
	if wantRed, _ := theme.ParseHex("#ff5c7c"); applied.Palette[1] != wantRed {
		t.Fatalf("unexpected palette[1]: %+v", applied.Palette[1])
	}

	src := `
import { Column, createSignal } from "mygo/ui"
import { PlumeButton, PlumeTerminal } from "mygo/go"

export default function TermThemeView() {
  const [th, setTh] = createSignal('{"background":"#141729","foreground":"#10c96f"}')
  return (
    <Column style={{ width: "fill", height: "fill" }}>
      <PlumeButton text="SwitchTheme" onClick={() => setTh('{"background":"#282a36","foreground":"#f8f8f2"}')} />
      <PlumeTerminal streamId="pty-theme" theme={() => th()} />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"TermThemeView.tsx": src})
	var buildCount atomic.Int32
	var lastTheme atomic.Value
	var themeBeforeBuild atomic.Bool

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.plumeai.ssh"
			},
			Locale: func() string { return "en" },
		},
		Terminal: TerminalHost{
			SetTerminalTheme: func(pluginID, streamID, themeJSON string) {
				if pluginID == "com.plumeai.ssh" && streamID == "pty-theme" {
					lastTheme.Store(themeJSON)
					if buildCount.Load() == 0 && strings.Contains(themeJSON, "#141729") {
						themeBeforeBuild.Store(true)
					}
				}
			},
			BuildTerminal: func(_, _, _ string, _ float32) {
				buildCount.Add(1)
				ui.Text("Themed Term Ready")
			},
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.plumeai.ssh",
		Origin:     "market",
		Generation: "gen-1",
		SurfaceID:  "ext:com.plumeai.ssh:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/TermThemeView.tsx",
		Title:      "SSH",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 640, 360)
	defer tt.Close()

	tt.Frame()
	if !themeBeforeBuild.Load() {
		t.Fatal("expected initial SetTerminalTheme called before BuildTerminal")
	}
	if err := tt.Click("SwitchTheme"); err != nil {
		t.Fatalf("click SwitchTheme: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if got, _ := lastTheme.Load().(string); strings.Contains(got, "#282a36") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got, _ := lastTheme.Load().(string); !strings.Contains(got, "#282a36") {
		t.Fatalf("expected updated theme json, got %q", got)
	}
	if buildCount.Load() != 1 {
		t.Fatalf("expected theme hot-reload without rebuilding terminal, buildCount=%d", buildCount.Load())
	}
}
