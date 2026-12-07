package screenhost

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/plugin/runtime/capext"
)

type fakeBinder struct {
	mu       sync.Mutex
	handlers map[string]func()
	failAcc  string
}

func newFakeBinder() *fakeBinder {
	return &fakeBinder{handlers: map[string]func(){}}
}

func (f *fakeBinder) Register(acc string, fn func()) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failAcc == acc {
		return errors.New("hotkey already taken")
	}
	f.handlers[acc] = fn
	return nil
}

func (f *fakeBinder) Unregister(acc string) {
	f.mu.Lock()
	delete(f.handlers, acc)
	f.mu.Unlock()
}

func (f *fakeBinder) trigger(acc string) {
	f.mu.Lock()
	fn := f.handlers[acc]
	f.mu.Unlock()
	if fn != nil {
		fn()
	}
}

type fakeWin struct {
	mu       sync.Mutex
	closed   bool
	onClosed []func()
}

func (w *fakeWin) Close() {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	cbs := append([]func(){}, w.onClosed...)
	w.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}
func (w *fakeWin) Focus() {}
func (w *fakeWin) OnClosed(fn func()) func() {
	w.mu.Lock()
	w.onClosed = append(w.onClosed, fn)
	w.mu.Unlock()
	return func() {}
}

func TestShortcutsSuspendConflictAndPluginCleanup(t *testing.T) {
	binder := newFakeBinder()
	var triggered []pluginapi.ShortcutTriggeredEvent
	svc := New(Config{
		HotkeyBinder: binder,
		OnShortcutTriggered: func(_ string, ev pluginapi.ShortcutTriggeredEvent) {
			triggered = append(triggered, ev)
		},
	})
	ctx := context.Background()

	st, err := svc.RegisterShortcut(ctx, "com.plumeai.screenshot", "capture", "option + a")
	if err != nil || !st.Registered || st.Accelerator != "Alt+A" {
		t.Fatalf("RegisterShortcut failed: st=%+v err=%v", st, err)
	}
	// 跨插件抢占同一组合键应返回冲突。
	st2, err := svc.RegisterShortcut(ctx, "com.other.plugin", "capture", "Alt+A")
	if err != nil || !st2.Conflict || st2.Registered {
		t.Fatalf("expected cross-plugin conflict, got st=%+v err=%v", st2, err)
	}

	binder.trigger("Alt+A")
	if len(triggered) != 1 || triggered[0].ID != "capture" || triggered[0].GestureToken == "" {
		t.Fatalf("unexpected trigger events: %+v", triggered)
	}

	// 引导期挂起后，原热键解绑；恢复后自动重绑。
	svc.SetShortcutsSuspended(true)
	binder.trigger("Alt+A")
	if len(triggered) != 1 {
		t.Fatal("suspended shortcut must not fire")
	}
	svc.SetShortcutsSuspended(false)
	binder.trigger("Alt+A")
	if len(triggered) != 2 {
		t.Fatalf("expected shortcut to re-fire after resume, got %d", len(triggered))
	}

	// 停用插件自动清理热键。
	svc.ClosePlugin("com.plumeai.screenshot")
	binder.trigger("Alt+A")
	if len(triggered) != 2 {
		t.Fatal("shortcut must be unregistered after ClosePlugin")
	}
}

func TestExportAllowlistAndPinIsolation(t *testing.T) {
	dataDir := t.TempDir()
	allowedDir := t.TempDir()
	unauthDir := t.TempDir()

	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.NRGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	pngBytes := buf.Bytes()

	var wins []*fakeWin
	svc := New(Config{
		DataDir: dataDir,
		ReadMedia: func(_ context.Context, ref string) (string, []byte, error) {
			if ref != "media://s/shot.png" {
				return "", nil, os.ErrNotExist
			}
			return "image/png", pngBytes, nil
		},
		WindowFactory: func(_ mygo.WindowOptions) WindowHandle {
			w := &fakeWin{}
			wins = append(wins, w)
			return w
		},
	})
	ctx := context.Background()

	// 未授权目录必须拒绝。
	if _, err := svc.ExportMediaFile(ctx, "com.plumeai.screenshot", "media://s/shot.png", unauthDir, "a.png"); err == nil {
		t.Fatal("expected unauthorized dir export to fail")
	}
	// 授权后允许导出且重启后从持久化文件恢复。
	if err := svc.AllowExportDir("com.plumeai.screenshot", allowedDir); err != nil {
		t.Fatalf("AllowExportDir: %v", err)
	}
	res, err := svc.ExportMediaFile(ctx, "com.plumeai.screenshot", "media://s/shot.png", allowedDir, "../evil.png")
	if err != nil {
		t.Fatalf("ExportMediaFile authorized: %v", err)
	}
	if filepath.Dir(res.Path) != allowedDir && filepath.Base(res.Path) != "evil.png" {
		t.Fatalf("unexpected export path: %q", res.Path)
	}

	// 新实例读取持久化的 plugin-export-dirs.json 也应放行。
	svc2 := New(Config{
		DataDir: dataDir,
		ReadMedia: func(_ context.Context, _ string) (string, []byte, error) {
			return "image/png", pngBytes, nil
		},
	})
	if _, err := svc2.ExportMediaFile(ctx, "com.plumeai.screenshot", "media://s/shot.png", allowedDir, "b.png"); err != nil {
		t.Fatalf("persisted export dir should remain authorized: %v", err)
	}

	// Pin 归属隔离与 ClosePlugin 自动关闭。
	pinID, err := svc.OpenPin(ctx, "com.plumeai.screenshot", capext.ScreenPinOpenRequest{
		MediaRef: "media://s/shot.png", X: 10, Y: 20, Width: 100, Height: 80,
	})
	if err != nil || pinID == "" || len(wins) != 1 {
		t.Fatalf("OpenPin failed: id=%q wins=%d err=%v", pinID, len(wins), err)
	}
	if err := svc.ClosePin(ctx, "com.other.plugin", pinID); err == nil {
		t.Fatal("expected cross-plugin ClosePin to fail")
	}
	svc.ClosePlugin("com.plumeai.screenshot")
	if !wins[0].closed {
		t.Fatal("expected pin window to close on ClosePlugin")
	}
}
