// screenshot_timeout_test.go 验证 mygoPage.Screenshot 严格响应 ctx 取消、防重入闸门与 Windows 隐藏态快速超时判定。
package browser

import (
	"context"
	"errors"
	"testing"
	"time"

	"plume/internal/app/shell/builtin/web/capture"
	domain "plume/internal/plugin/builtin/web/browser"
)

func TestMyGoPageScreenshotTimeoutPolicyAndCancellation(t *testing.T) {
	mp := newMyGoPage(nil, "s-shot", "tab-1", nil, "https://example.com", "Example", domain.PolicyOptions{})

	// 1. Windows 隐藏态走快速宽限超时，挂载后切回可见态超时。
	if d, hidden := mp.screenshotTimeout("windows"); !hidden || d != hiddenWinScreenshotTimeout {
		t.Fatalf("Windows 未挂载标签应走快速隐藏超时：d=%v hidden=%v", d, hidden)
	}
	mp.SetMounted(true)
	if d, hidden := mp.screenshotTimeout("windows"); hidden || d != visibleScreenshotTimeout {
		t.Fatalf("Windows 已挂载标签应走可见超时：d=%v hidden=%v", d, hidden)
	}
	mp.SetMounted(false)
	if d, hidden := mp.screenshotTimeout("darwin"); hidden || d != visibleScreenshotTimeout {
		t.Fatalf("非 Windows 平台应走常规可见超时：d=%v hidden=%v", d, hidden)
	}

	// 2. 阻塞中的 CapturePage 必须在调用方 ctx 超时时立刻返回，且二次并发调用触发 ErrCaptureBusy 防协程泄漏。
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{})
	mp.captureFn = func() ([]byte, error) {
		close(started)
		<-release
		return nil, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	_, err := mp.Screenshot(ctx)
	<-started
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("阻塞截图在 ctx 超时时应立刻返回 DeadlineExceeded，got=%v", err)
	}

	_, busyErr := mp.Screenshot(context.Background())
	if !errors.Is(busyErr, capture.ErrCaptureBusy) {
		t.Fatalf("前次阻塞未释放时再次调用应报 ErrCaptureBusy，got=%v", busyErr)
	}
}
