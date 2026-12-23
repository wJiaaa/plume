// modal_session_v210_test.go 验证分屏 TSX 模态窗在活跃切换与退场动画窗口内按 SessionID 严格隔离并重挂。
package nativeslots

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func TestTSXModalSessionIDIsolationOnLiveSwitchAndClosingReopen(t *testing.T) {
	items := []ModalSlotItem{{
		PluginID:     "com.plumeai.hooks",
		Origin:       "marketplace",
		DisplayName:  "Hooks",
		Generation:   "g1",
		SlotID:       "hooks-runs-modal",
		Title:        "Hook Runs",
		Presentation: pluginapi.PresentationTSX,
		Entry:        "ui/HookRunsModal.tsx",
	}}
	var renderedSessions []string
	var unmountedReasons []string
	ctrl := New(Host{
		Surfaces:   pluginsurface.NewState(nil),
		ModalSlots: func() []ModalSlotItem { return items },
		RenderTSXModal: func(item ModalSlotItem) {
			renderedSessions = append(renderedSessions, item.SessionID)
			ui.Text("tsx-modal:" + item.SessionID)
		},
		UnmountTSXModal: func(_, reason string) {
			unmountedReasons = append(unmountedReasons, reason)
		},
		ReduceMotion: func() bool { return false },
	})

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(true, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		theme.ApplyContext(pal.Peek())
		ctrl.BuildModalOverlay()
	}, 960, 640)
	defer tt.Close()

	// 1. 窗格 A 打开模态窗，渲染绑定 sess-a。
	if !ctrl.OpenModalForSession("com.plumeai.hooks", "hooks-runs-modal", "sess-a") {
		t.Fatal("OpenModalForSession(sess-a) failed")
	}
	tt.Advance(260 * time.Millisecond)
	if len(renderedSessions) != 1 || renderedSessions[0] != "sess-a" {
		t.Fatalf("expected single render for sess-a, got %v", renderedSessions)
	}

	// 2. 仍打开时从窗格 B 触发同一模态窗：必须卸载旧表面并重新渲染绑定 sess-b。
	if !ctrl.OpenModalForSession("com.plumeai.hooks", "hooks-runs-modal", "sess-b") {
		t.Fatal("OpenModalForSession(sess-b) failed")
	}
	tt.Advance(260 * time.Millisecond)
	if len(unmountedReasons) != 1 {
		t.Fatalf("switching TSX modal to a different sessionID must unmount previous TSX surface once, got %v", unmountedReasons)
	}
	if len(renderedSessions) != 2 || renderedSessions[1] != "sess-b" {
		t.Fatalf("expected remount render for sess-b, got %v", renderedSessions)
	}

	// 3. 退场动画进行中（30ms）：不得提前重挂；此时从窗格 A 重开不得复用 sess-b，必须 flush 卸载并挂 sess-a。
	ctrl.CloseModal("com.plumeai.hooks", "hooks-runs-modal")
	tt.Advance(30 * time.Millisecond)
	if ctrl.closingModal == nil || !ctrl.closingModal.pendingTSXEnd {
		t.Fatalf("expected closingModal with pendingTSXEnd during close animation, got %+v", ctrl.closingModal)
	}
	if len(renderedSessions) != 2 {
		t.Fatalf("close animation must not rebuild TSX surface when sessionID stays in closing contentKey, got %v", renderedSessions)
	}
	if !ctrl.OpenModalForSession("com.plumeai.hooks", "hooks-runs-modal", "sess-a") {
		t.Fatal("OpenModalForSession(sess-a) during close animation failed")
	}
	tt.Advance(260 * time.Millisecond)
	if len(unmountedReasons) != 2 {
		t.Fatalf("opening different sessionID during close animation must flush & unmount old TSX surface, got %v", unmountedReasons)
	}
	if len(renderedSessions) != 3 || renderedSessions[2] != "sess-a" {
		t.Fatalf("expected fresh render for sess-a after closing flush, got %v", renderedSessions)
	}
}
