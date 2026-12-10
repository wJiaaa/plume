package capture

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestGateRunSuccessTimeoutBusyAndRecovery(t *testing.T) {
	var gate Gate

	// 1. 正常快速返回。
	got, err := gate.Run(context.Background(), time.Second, func() ([]byte, error) {
		return []byte("png-ok"), nil
	})
	if err != nil || string(got) != "png-ok" {
		t.Fatalf("正常截图应成功：got=%q err=%v", got, err)
	}

	// 2. 模拟底层 CapturePreview 永久阻塞：触发超时，且在阻塞释放前二次调用必须立刻报 ErrCaptureBusy 防协程堆积。
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{})
	_, err = gate.Run(context.Background(), 40*time.Millisecond, func() ([]byte, error) {
		close(started)
		<-release
		return []byte("late"), nil
	})
	<-started
	if !errors.Is(err, ErrCaptureTimeout) {
		t.Fatalf("阻塞截图应返回 ErrCaptureTimeout，got=%v", err)
	}

	_, busyErr := gate.Run(context.Background(), time.Second, func() ([]byte, error) {
		return []byte("should-not-run"), nil
	})
	if !errors.Is(busyErr, ErrCaptureBusy) {
		t.Fatalf("前次阻塞未释放时应立即返回 ErrCaptureBusy，got=%v", busyErr)
	}

	// 3. 模拟底层切回可见或销毁释放阻塞后，闸门自动恢复可再次截图。
	release <- struct{}{}
	deadline := time.After(time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		got, err = gate.Run(context.Background(), time.Second, func() ([]byte, error) {
			return []byte("recovered"), nil
		})
		if err == nil && string(got) == "recovered" {
			break
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("释放阻塞后闸门应恢复：got=%q err=%v", got, err)
		}
	}
}

func TestGateRunRespectsCallerContextCancel(t *testing.T) {
	var gate Gate
	ctx, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	defer close(release)

	started := make(chan struct{})
	go func() {
		<-started
		cancel()
	}()
	_, err := gate.Run(ctx, 5*time.Second, func() ([]byte, error) {
		close(started)
		<-release
		return nil, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("调用方 ctx 取消应立刻返回 context.Canceled，got=%v", err)
	}
}
