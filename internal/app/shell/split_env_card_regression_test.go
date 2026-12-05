// split_env_card_regression_test.go 回归验证双分屏下环境卡片仅由当前焦点分屏独占，杜绝两屏同帧 ResetForSession 闪灭与滚位重置。
package shell

import (
	"context"
	"testing"

	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func TestSplitPaneEnvCardDoesNotFlashCloseOrResetScroll(t *testing.T) {
	h := newSplitE2EHarness(t)
	m := locales.In("zh-Hans")
	ctx := context.Background()

	s1, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "分屏左", TitleEdited: true})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "分屏右", TitleEdited: true})
	if err != nil {
		t.Fatal(err)
	}
	h.app.Sessions = []session.Summary{s2, s1}

	h.app.openSession(s1.ID)
	waitSessionLoaded(t, h, s1.ID)
	openSplitViaSidebarMenu(t, h, m, s2.ID)
	h.settle()

	if !h.app.Panes.IsSplit() {
		t.Fatalf("expected split mode active")
	}
	activeSID := h.app.ActivePane().SessionID

	// 窄分屏下打开环境卡悬浮态，连续渲染多帧后必须保持展开，不被非焦点分屏同帧 ResetForSession 闪灭。
	h.app.EnvCard.OverlayOpen = true
	h.app.EnvCard.BodyScroll.Y = 42
	for range 4 {
		h.tester.Frame()
	}
	if !h.app.EnvCard.OverlayOpen {
		t.Fatalf("split-pane EnvCard OverlayOpen was wiped by sibling pane ResetForSession")
	}
	if h.app.EnvCard.ActiveSessionID != activeSID {
		t.Fatalf("expected EnvCard owned by active pane %q, got %q", activeSID, h.app.EnvCard.ActiveSessionID)
	}
	if h.app.EnvCard.BodyScroll.Y != 42 {
		t.Fatalf("expected EnvCard BodyScroll.Y preserved (42), got %v", h.app.EnvCard.BodyScroll.Y)
	}
}
