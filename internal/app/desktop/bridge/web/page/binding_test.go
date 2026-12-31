package page

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCaptureGateAllowsOneAtATime(t *testing.T) {
	var gate CaptureGate
	started, release := make(chan struct{}), make(chan struct{})
	first := make(chan error, 1)
	go func() {
		_, err := gate.Run(context.Background(), 0, func() ([]byte, error) {
			close(started)
			<-release
			return []byte("png"), nil
		})
		first <- err
	}()
	<-started
	if _, err := gate.Run(context.Background(), 0, func() ([]byte, error) { return nil, nil }); !errors.Is(err, ErrCaptureBusy) {
		t.Fatalf("上一张还没截完应拒绝，got %v", err)
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}

func TestCaptureGateStaysClosedWhileStuck(t *testing.T) {
	var gate CaptureGate
	release := make(chan struct{})
	stuck := func() ([]byte, error) { <-release; return nil, nil }
	if _, err := gate.Run(context.Background(), time.Millisecond, stuck); !errors.Is(err, ErrCaptureTimeout) {
		t.Fatalf("截图没回来应超时，got %v", err)
	}
	// 超时只是不等了，底下那次还占着，不能再叠一个。
	if _, err := gate.Run(context.Background(), 0, stuck); !errors.Is(err, ErrCaptureBusy) {
		t.Fatalf("卡住的截图没回来前应拒绝，got %v", err)
	}
	close(release)

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := new(CaptureGate).Run(canceled, 0, stuck); !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消的请求不该开始，got %v", err)
	}
}

func TestPageBindingNeedsEveryField(t *testing.T) {
	full := PageBinding{Lease: Lease{PluginID: " p ", InstanceGen: 1}, SessionID: " s ", ResourceID: "r", SurfaceID: "f", MountSeq: 1}
	if !full.Valid() {
		t.Fatal("字段齐全应有效")
	}
	if got := full.Normalize(); got.Lease.PluginID != "p" || got.SessionID != "s" {
		t.Fatalf("应去掉空白，got %+v", got)
	}
	for name, strip := range map[string]func(*PageBinding){
		"租约":   func(b *PageBinding) { b.Lease.InstanceGen = 0 },
		"会话":   func(b *PageBinding) { b.SessionID = " " },
		"资源":   func(b *PageBinding) { b.ResourceID = "" },
		"面板":   func(b *PageBinding) { b.SurfaceID = "" },
		"挂载序号": func(b *PageBinding) { b.MountSeq = 0 },
	} {
		b := full
		strip(&b)
		if b.Valid() {
			t.Errorf("缺%s应无效", name)
		}
	}
	if NormalizeSessionID("  ") != "_default" || NormalizeSessionID(" a ") != "a" {
		t.Error("会话标识归一化不对")
	}
}
