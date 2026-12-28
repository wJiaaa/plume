package pluginui

import (
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	stateplugins "plume/internal/app/state/extensions/plugins"
)

func TestResolvePanelShortcutCrossPlatformAndValidation(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		goos     string
		wantMods ui.Modifiers
		wantKey  ui.Key
		wantHint string
		wantOK   bool
	}{
		{
			name:     "Mod+L on darwin",
			raw:      "Mod+L",
			goos:     "darwin",
			wantMods: ui.Cmd,
			wantKey:  ui.KeyL,
			wantHint: "⌘L",
			wantOK:   true,
		},
		{
			name:     "Mod+L on linux",
			raw:      "Mod+L",
			goos:     "linux",
			wantMods: ui.Ctrl,
			wantKey:  ui.KeyL,
			wantHint: "Ctrl+L",
			wantOK:   true,
		},
		{
			name:     "Mod+L on windows",
			raw:      "Mod+L",
			goos:     "windows",
			wantMods: ui.Ctrl,
			wantKey:  ui.KeyL,
			wantHint: "Ctrl+L",
			wantOK:   true,
		},
		{
			name:     "Mod+Shift+L on darwin",
			raw:      "Mod+Shift+L",
			goos:     "darwin",
			wantMods: ui.Cmd | ui.Shift,
			wantKey:  ui.KeyL,
			wantHint: "⌘⇧L",
			wantOK:   true,
		},
		{
			name:     "Mod+Shift+L on linux",
			raw:      "Mod+Shift+L",
			goos:     "linux",
			wantMods: ui.Ctrl | ui.Shift,
			wantKey:  ui.KeyL,
			wantHint: "Ctrl+Shift+L",
			wantOK:   true,
		},
		{
			name:     "Mod+Alt+L on darwin",
			raw:      "Mod+Alt+L",
			goos:     "darwin",
			wantMods: ui.Cmd | ui.Alt,
			wantKey:  ui.KeyL,
			wantHint: "⌥⌘L",
			wantOK:   true,
		},
		{
			name:     "Mod+Alt+L on windows",
			raw:      "Mod+Alt+L",
			goos:     "windows",
			wantMods: ui.Ctrl | ui.Alt,
			wantKey:  ui.KeyL,
			wantHint: "Ctrl+Alt+L",
			wantOK:   true,
		},
		{
			name:     "Ctrl+Backquote on darwin",
			raw:      "Ctrl+Backquote",
			goos:     "darwin",
			wantMods: ui.Ctrl,
			wantKey:  ui.KeyBackquote,
			wantHint: "⌃`",
			wantOK:   true,
		},
		{
			name:     "Ctrl+Backquote on linux",
			raw:      "Ctrl+Backquote",
			goos:     "linux",
			wantMods: ui.Ctrl,
			wantKey:  ui.KeyBackquote,
			wantHint: "Ctrl+`",
			wantOK:   true,
		},
		{
			name:     "Alt+Shift+0 on darwin",
			raw:      "Alt+Shift+0",
			goos:     "darwin",
			wantMods: ui.Alt | ui.Shift,
			wantKey:  ui.Key0,
			wantHint: "⌥⇧0",
			wantOK:   true,
		},
		{
			name:     "Alt+Shift+9 on linux",
			raw:      "Alt+Shift+9",
			goos:     "linux",
			wantMods: ui.Alt | ui.Shift,
			wantKey:  ui.Key9,
			wantHint: "Alt+Shift+9",
			wantOK:   true,
		},
		{
			name:     "Mod+Shift+Alt+K on darwin",
			raw:      "Mod+Shift+Alt+K",
			goos:     "darwin",
			wantMods: ui.Cmd | ui.Alt | ui.Shift,
			wantKey:  ui.KeyK,
			wantHint: "⌥⌘⇧K",
			wantOK:   true,
		},
		{
			name:   "empty string ignored",
			raw:    "",
			goos:   "darwin",
			wantOK: false,
		},
		{
			name:   "bare key ignored",
			raw:    "L",
			goos:   "darwin",
			wantOK: false,
		},
		{
			name:   "shift-only modifier ignored",
			raw:    "Shift+L",
			goos:   "darwin",
			wantOK: false,
		},
		{
			name:   "unsupported key ignored",
			raw:    "Mod+F1",
			goos:   "darwin",
			wantOK: false,
		},
		{
			name:   "duplicate modifier ignored",
			raw:    "Mod+Mod+L",
			goos:   "linux",
			wantOK: false,
		},
		{
			name:   "unknown modifier ignored",
			raw:    "Cmd+L",
			goos:   "darwin",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mods, key, hint, ok := resolvePanelShortcut(tc.raw, tc.goos)
			if ok != tc.wantOK {
				t.Fatalf("resolvePanelShortcut(%q, %q) ok=%v, want %v", tc.raw, tc.goos, ok, tc.wantOK)
			}
			if !tc.wantOK {
				return
			}
			if mods != tc.wantMods || key != tc.wantKey || hint != tc.wantHint {
				t.Fatalf("resolvePanelShortcut(%q, %q) = (mods=%v key=%v hint=%q), want (%v, %v, %q)",
					tc.raw, tc.goos, mods, key, hint, tc.wantMods, tc.wantKey, tc.wantHint)
			}
		})
	}
}

func TestResolvePanelShortcutKeyMappingComplete(t *testing.T) {
	letters := []ui.Key{
		ui.KeyA, ui.KeyB, ui.KeyC, ui.KeyD, ui.KeyE, ui.KeyF, ui.KeyG,
		ui.KeyH, ui.KeyI, ui.KeyJ, ui.KeyK, ui.KeyL, ui.KeyM, ui.KeyN,
		ui.KeyO, ui.KeyP, ui.KeyQ, ui.KeyR, ui.KeyS, ui.KeyT, ui.KeyU,
		ui.KeyV, ui.KeyW, ui.KeyX, ui.KeyY, ui.KeyZ,
	}
	for i, want := range letters {
		ch := string(rune('A' + i))
		_, got, _, ok := resolvePanelShortcut("Mod+"+ch, "darwin")
		if !ok || got != want {
			t.Fatalf("letter %s mapped to (%v, ok=%v), want %v", ch, got, ok, want)
		}
	}
	digits := []ui.Key{
		ui.Key0, ui.Key1, ui.Key2, ui.Key3, ui.Key4,
		ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9,
	}
	for i, want := range digits {
		ch := string(rune('0' + i))
		_, got, _, ok := resolvePanelShortcut("Mod+"+ch, "linux")
		if !ok || got != want {
			t.Fatalf("digit %s mapped to (%v, ok=%v), want %v", ch, got, ok, want)
		}
	}
}

func TestCompilePanelSpecsExternalShortcutAndBuiltinPreservation(t *testing.T) {
	entries := []ExternalSlotEntry{
		{
			PluginID:    "com.plumeai.trace",
			Origin:      "market",
			DisplayName: "Trace",
			Slot: pluginapi.UISlotDecl{
				Kind:     pluginapi.UISlotPanel,
				ID:       "trace",
				Title:    "调用轨迹",
				Shortcut: "Mod+L",
				Locales: map[string]pluginapi.UISlotText{
					pluginapi.LocaleEn: {Title: "Trace"},
				},
			},
		},
		{
			PluginID:    "com.demo.invalid",
			Origin:      "local",
			DisplayName: "Bad",
			Slot: pluginapi.UISlotDecl{
				Kind:     pluginapi.UISlotPanel,
				ID:       "bad",
				Title:    "Bad",
				Shortcut: "NotAMod+Z",
			},
		},
		{
			PluginID:    "com.demo.alt",
			Origin:      "market",
			DisplayName: "AltPanel",
			Slot: pluginapi.UISlotDecl{
				Kind:     pluginapi.UISlotPanel,
				ID:       "alt-panel",
				Title:    "Alt Panel",
				Shortcut: "Mod+Alt+S",
			},
		},
	}

	zhSpecs, enSpecs, _ := compilePanelSpecs(entries)
	wantMod := ui.Ctrl
	wantTraceHint := "Ctrl+L"
	wantAltHint := "Ctrl+Alt+S"
	if runtime.GOOS == "darwin" {
		wantMod = ui.Cmd
		wantTraceHint = "⌘L"
		wantAltHint = "⌥⌘S"
	}

	indexByKind := func(specs []stateplugins.PluginPanelSpec) map[string]stateplugins.PluginPanelSpec {
		m := make(map[string]stateplugins.PluginPanelSpec, len(specs))
		for _, sp := range specs {
			m[sp.Kind] = sp
		}
		return m
	}

	for lang, specs := range map[string][]stateplugins.PluginPanelSpec{"zh": zhSpecs, "en": enSpecs} {
		byKind := indexByKind(specs)

		traceSpec := byKind["ext:com.plumeai.trace:trace"]
		if traceSpec.ShortcutMods != wantMod || traceSpec.ShortcutKey != ui.KeyL || traceSpec.TailKey != ui.KeyL || traceSpec.ShortcutHint != wantTraceHint {
			t.Fatalf("[%s] unexpected trace panel spec: %+v", lang, traceSpec)
		}

		badSpec := byKind["ext:com.demo.invalid:bad"]
		if badSpec.ShortcutMods != 0 || badSpec.ShortcutKey != 0 || badSpec.TailKey != 0 || badSpec.ShortcutHint != "" {
			t.Fatalf("[%s] invalid shortcut must be safely ignored, got %+v", lang, badSpec)
		}

		altSpec := byKind["ext:com.demo.alt:alt-panel"]
		if altSpec.ShortcutMods != wantMod|ui.Alt || altSpec.ShortcutKey != ui.KeyS || altSpec.TailKey != ui.KeyS || altSpec.ShortcutHint != wantAltHint {
			t.Fatalf("[%s] external Mod+Alt+S metadata mismatch: %+v", lang, altSpec)
		}
	}
}
