// preview_actions_test.go 验证卡片重新挂载、撞上网页还在创建时会等它建完，其他失败照常立即返回。
package panelctrl

import (
	"context"
	"errors"
	"testing"

	webpage "plume/internal/app/desktop/bridge/web/page"
	webprev "plume/internal/app/desktop/bridge/web/preview"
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
