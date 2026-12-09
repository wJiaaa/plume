// capture.go 为阻塞式 WebView 截图提供统一的上下文取消、超时保护与单实例防重入闸门，
// 防止 Windows 隐藏或未挂载 WebView2 的 CapturePreview 永久挂死调用方与堆积后台协程。
package capture

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

var (
	// ErrCaptureTimeout 表示底层截图回调在限定时间内未返回（常见于 Windows 隐藏态 WebView2）。
	ErrCaptureTimeout = errors.New("webview capture timed out")
	// ErrCaptureBusy 表示同一 WebView 上一次阻塞截图尚未释放，拒绝叠加新的在途协程。
	ErrCaptureBusy = errors.New("webview capture already in flight")
)

// Gate 保证同一 WebView 实例同一时刻最多只有 1 个在途阻塞截图协程。
type Gate struct {
	inFlight atomic.Bool
}

type captureResult struct {
	data []byte
	err  error
}

// Run 在上下文取消、超时与单实例防重入闸门下执行 fn；
// 若 timeout <= 0 则仅响应 ctx.Done()。
func (g *Gate) Run(ctx context.Context, timeout time.Duration, fn func() ([]byte, error)) ([]byte, error) {
	if fn == nil {
		return nil, errors.New("webview capture function is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if g != nil && !g.inFlight.CompareAndSwap(false, true) {
		return nil, ErrCaptureBusy
	}

	resCh := make(chan captureResult, 1)
	go func() {
		defer func() {
			if g != nil {
				g.inFlight.Store(false)
			}
		}()
		data, err := fn()
		resCh <- captureResult{data: data, err: err}
	}()

	var timer *time.Timer
	var timerCh <-chan time.Time
	if timeout > 0 {
		timer = time.NewTimer(timeout)
		defer timer.Stop()
		timerCh = timer.C
	}

	select {
	case res := <-resCh:
		return res.data, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timerCh:
		return nil, ErrCaptureTimeout
	}
}
