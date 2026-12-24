package pluginsdk_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestV22OnStartedShortcutAndDesktopClients(t *testing.T) {
	startedCh := make(chan struct{}, 1)
	shortcutCh := make(chan pluginapi.ShortcutTriggeredEvent, 1)

	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.v22", Version: "1.0.0"})
	if err := srv.OnStarted(func(ctx context.Context, host *pluginsdk.Host) {
		res, err := host.Shortcuts().Register(ctx, pluginsdk.ShortcutRegisterRequest{
			ID:          "capture",
			Accelerator: "Alt+A",
		})
		if err == nil && res.Registered {
			startedCh <- struct{}{}
		}
	}); err != nil {
		t.Fatalf("OnStarted register: %v", err)
	}
	if err := srv.OnShortcut(func(ctx context.Context, ev pluginapi.ShortcutTriggeredEvent, host *pluginsdk.Host) error {
		capRes, err := host.Screen().CaptureInteractive(ctx, pluginsdk.ScreenCaptureRequest{})
		if err != nil {
			return err
		}
		if err := host.Clipboard().WriteImage(ctx, capRes.MediaRef); err != nil {
			return err
		}
		if _, err := host.FilesExport().Save(ctx, pluginsdk.FileExportRequest{MediaRef: capRes.MediaRef}); err != nil {
			return err
		}
		if _, err := host.Screen().PinOpen(ctx, pluginsdk.ScreenPinOpenRequest{
			MediaRef: capRes.MediaRef, X: 10, Y: 20, Width: 200, Height: 120,
		}); err != nil {
			return err
		}
		raw, err := host.HostActionWithResult(ctx, uischema.HostAction{
			Kind:         uischema.HostActionPickDirectory,
			GestureToken: capRes.GestureToken,
		})
		if err != nil {
			return err
		}
		var picked struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(raw, &picked); err != nil || picked.Path != "/tmp/shots" {
			t.Errorf("unexpected pickDirectory result: %s err=%v", string(raw), err)
		}
		shortcutCh <- ev
		return nil
	}); err != nil {
		t.Fatalf("OnShortcut register: %v", err)
	}

	h := plugintest.New(t, srv,
		plugintest.WithAllCapabilities(),
		plugintest.WithCapabilityHandler(pluginapi.CapGlobalShortcut, func(_ context.Context, _ pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			return pluginapi.CapabilityResult{Data: json.RawMessage(`{"registered":true,"accelerator":"Alt+A"}`)}, nil
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapScreenCapture, func(_ context.Context, _ pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			return pluginapi.CapabilityResult{Data: json.RawMessage(`{"action":"copy","mediaRef":"media://s/shot.png","gestureToken":"tok-capture"}`)}, nil
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapClipboardWrite, func(_ context.Context, _ pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			return pluginapi.CapabilityResult{Data: json.RawMessage(`{"ok":true}`)}, nil
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapFilesExport, func(_ context.Context, _ pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			return pluginapi.CapabilityResult{Data: json.RawMessage(`{"path":"/tmp/shots/shot.png","size":42}`)}, nil
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapScreenPin, func(_ context.Context, _ pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			return pluginapi.CapabilityResult{Data: json.RawMessage(`{"pinId":"pin-1"}`)}, nil
		}),
		plugintest.WithHostActionHandler(func(_ context.Context, act uischema.HostAction) (json.RawMessage, error) {
			if act.Kind == uischema.HostActionPickDirectory {
				return json.RawMessage(`{"path":"/tmp/shots"}`), nil
			}
			return json.RawMessage(`{}`), nil
		}),
	)

	select {
	case <-startedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for OnStarted shortcut registration")
	}

	shortcutPayload, err := json.Marshal(pluginapi.ShortcutTriggeredEvent{
		ID: "capture", Accelerator: "Alt+A", GestureToken: "tok-key",
	})
	if err != nil {
		t.Fatalf("marshal shortcut payload: %v", err)
	}
	if err := h.InvokeHostCallback(context.Background(), pluginapi.HostCallbackRequest{
		Name:    pluginapi.CallbackShortcutTriggered,
		EventID: "cb-shortcut-1",
		Payload: shortcutPayload,
	}); err != nil {
		t.Fatalf("InvokeHostCallback(shortcut.triggered): %v", err)
	}

	select {
	case ev := <-shortcutCh:
		if ev.ID != "capture" || ev.GestureToken != "tok-key" {
			t.Fatalf("unexpected shortcut event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for OnShortcut flow")
	}
}
