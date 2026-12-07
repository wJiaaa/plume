package capext

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

type fakeDesktopOps struct {
	lastPlugin string
	lastPinID  string
	lastExport string
}

func (f *fakeDesktopOps) RegisterShortcut(_ context.Context, pid, id, acc string) (ShortcutStatus, error) {
	f.lastPlugin = pid
	return ShortcutStatus{Registered: true, Accelerator: acc}, nil
}
func (f *fakeDesktopOps) UnregisterShortcut(_ context.Context, pid, _ string) error {
	f.lastPlugin = pid
	return nil
}
func (f *fakeDesktopOps) ShortcutStatus(_ context.Context, _, _ string) (ShortcutStatus, error) {
	return ShortcutStatus{Registered: true, Accelerator: "Alt+A"}, nil
}
func (f *fakeDesktopOps) ScreenPermissionCheck(_ context.Context) (ScreenPermission, error) {
	return ScreenPermission{Granted: true, Platform: "darwin"}, nil
}
func (f *fakeDesktopOps) ScreenPermissionGuide(_ context.Context) (ScreenPermission, error) {
	return ScreenPermission{Granted: false, Platform: "darwin"}, nil
}
func (f *fakeDesktopOps) CaptureInteractive(_ context.Context, pid string, _ CaptureInteractiveRequest) (CaptureInteractiveResult, error) {
	f.lastPlugin = pid
	return CaptureInteractiveResult{Action: "copy", MediaRef: "media://s/a.png", GestureToken: "tok-1"}, nil
}
func (f *fakeDesktopOps) ShowOverlayToast(_ context.Context, _ OverlayToastRequest) error { return nil }
func (f *fakeDesktopOps) OpenPin(_ context.Context, pid string, _ ScreenPinOpenRequest) (string, error) {
	f.lastPlugin = pid
	f.lastPinID = "pin-1"
	return "pin-1", nil
}
func (f *fakeDesktopOps) ClosePin(_ context.Context, _, pinID string) error {
	f.lastPinID = pinID
	return nil
}
func (f *fakeDesktopOps) CloseAllPins(_ context.Context, _ string) error       { return nil }
func (f *fakeDesktopOps) WriteClipboardText(_ context.Context, _ string) error { return nil }
func (f *fakeDesktopOps) WriteClipboardImage(_ context.Context, _ string) error {
	return nil
}
func (f *fakeDesktopOps) ExportMediaFile(_ context.Context, pid, ref, dir, name string) (ExportFileResult, error) {
	f.lastPlugin = pid
	f.lastExport = dir + "/" + name
	return ExportFileResult{Path: f.lastExport, Size: 128}, nil
}

func TestDesktopCapabilityHandlers(t *testing.T) {
	r := capimpl.New(capimpl.Config{})
	ops := &fakeDesktopOps{}
	RegisterAll(r, Deps{DesktopOps: ops})

	caller := capgate.CallerIdentity{PluginID: "com.plumeai.screenshot"}
	ctx := context.Background()

	if _, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapGlobalShortcut, Action: "register",
		Payload: json.RawMessage(`{"id":"capture","accelerator":"Alt+A"}`),
	}); err != nil {
		t.Fatalf("global.shortcut register: %v", err)
	}
	if ops.lastPlugin != "com.plumeai.screenshot" {
		t.Fatalf("unexpected caller plugin: %q", ops.lastPlugin)
	}

	if _, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapScreenCapture, Action: "interactive",
		Payload: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatalf("screen.capture interactive: %v", err)
	}

	if _, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapScreenPin, Action: "open",
		Payload: json.RawMessage(`{"mediaRef":"file:///etc/passwd"}`),
	}); err == nil {
		t.Fatal("expected non-media:// ref to be rejected")
	}

	if _, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapFilesExport, Action: "save",
		Payload: json.RawMessage(`{"mediaRef":"media://s/1.png","dir":"/tmp/out","filename":"a.png"}`),
	}); err != nil {
		t.Fatalf("files.export save: %v", err)
	}
	if ops.lastExport != "/tmp/out/a.png" {
		t.Fatalf("unexpected export target: %q", ops.lastExport)
	}
}
