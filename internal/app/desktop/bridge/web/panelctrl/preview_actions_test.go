// preview_actions_test.go 验证卡片重新挂载、撞上网页还在创建时会等它建完，其他失败照常立即返回。
package panelctrl

import (
	"context"
	"errors"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	webpage "plume/internal/app/desktop/bridge/web/page"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	"plume/internal/ui/tokens/theme"
)

func TestOpeningPageWaitsForCreationInProgress(t *testing.T) {
	tries := 0
	err := waitWhileBusy(t.Context(), func() error {
		if tries++; tries < 4 {
			return webprev.ErrPreviewBusy
		}
		return nil
	})
	if err != nil || tries != 4 {
		t.Fatalf("应等到创建完成再用：试了 %d 次，err=%v", tries, err)
	}

	tries = 0
	if err := waitWhileBusy(t.Context(), func() error { tries++; return webpage.ErrLeaseRevoked }); !errors.Is(err, webpage.ErrLeaseRevoked) || tries != 1 {
		t.Fatalf("真正的失败应立即返回：试了 %d 次，err=%v", tries, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	err = waitWhileBusy(ctx, func() error { cancel(); return webprev.ErrPreviewBusy })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("应用退出时不应继续等：%v", err)
	}
}

func TestWatchPageThemeSyncsPointerCursor(t *testing.T) {
	ctrl := New(Deps{})
	defer ctrl.Close()

	pal := ui.NewSignal(theme.Compute(true, s.Hex("#339cff"), 0))
	pointer := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		theme.Bind(pal, theme.AttachPointerCursor(pointer))
		ctrl.WatchPageTheme()
	}, 320, 200)
	defer tt.Close()
	tt.Frame()

	if ctrl.PageTheme().PointerCursor {
		t.Fatal("初始关闭手型光标偏好时 PageTheme.PointerCursor 应为 false")
	}
	pointer.Set(true)
	tt.Frame()
	if !ctrl.PageTheme().PointerCursor {
		t.Fatal("开启手型光标偏好后 PageTheme.PointerCursor 应立即同步为 true")
	}
	pointer.Set(false)
	tt.Frame()
	if ctrl.PageTheme().PointerCursor {
		t.Fatal("再次关闭手型光标偏好后 PageTheme.PointerCursor 应恢复为 false")
	}
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("unexpected Untracked reads: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("unexpected StaticEffects: %v", got)
	}
}
