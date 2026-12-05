package screenshot

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeBinder struct {
	failOn map[string]error
	active map[string]func()
}

func (b *fakeBinder) Register(acc string, fn func()) error {
	if err := b.failOn[acc]; err != nil {
		return err
	}
	if b.active == nil {
		b.active = map[string]func(){}
	}
	b.active[acc] = fn
	return nil
}

func (b *fakeBinder) Unregister(acc string) {
	delete(b.active, acc)
}

func TestShortcutDefaultsConflictOnceAndSavePath(t *testing.T) {
	if got := NormalizeShortcut(""); got != DefaultShortcut {
		t.Fatalf("expected default %q, got %q", DefaultShortcut, got)
	}
	if got := NormalizeShortcut("  option + shift + a "); got != "Alt+Shift+A" {
		t.Fatalf("unexpected normalized shortcut: %q", got)
	}

	binder := &fakeBinder{
		failOn: map[string]error{"Alt+A": errors.New("occupied by another app")},
	}
	ctrl := NewHotkeyController(binder, false)

	// 首次冲突必须返回 shouldNotify=true
	st1, notify1 := ctrl.Bind("Alt+A", func() {})
	if !st1.Conflict || !notify1 {
		t.Fatalf("expected conflict with first notify, got st=%+v notify=%v", st1, notify1)
	}
	// 再次冲突不应重复弹窗打扰
	st2, notify2 := ctrl.Bind("Alt+A", func() {})
	if !st2.Conflict || notify2 {
		t.Fatalf("expected conflict without repeat notify, got st=%+v notify=%v", st2, notify2)
	}
	// 更换不冲突快捷键后自动恢复正常绑定
	st3, notify3 := ctrl.Bind("CmdOrCtrl+Shift+S", func() {})
	if st3.Conflict || notify3 || st3.BoundShortcut != "CmdOrCtrl+Shift+S" {
		t.Fatalf("expected clean bind, got st=%+v notify=%v", st3, notify3)
	}
	ctrl.Unbind()
	if len(binder.active) != 0 {
		t.Fatal("expected shortcut unregistered on Unbind")
	}

	dir := t.TempDir()
	now := time.Date(2026, 12, 5, 14, 30, 5, 0, time.UTC)
	p := BuildSaveFilePath(dir, now)
	if filepath.Dir(p) != dir || !strings.HasSuffix(p, "Plume-Screenshot-20261205-143005.png") {
		t.Fatalf("unexpected save path: %q", p)
	}
}
