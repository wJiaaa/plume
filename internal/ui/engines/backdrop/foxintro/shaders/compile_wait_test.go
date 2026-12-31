// compile_wait_test.go 验证着色器的就绪等待：派生的编译协程没结束就不算就绪，取消时立即返回。
package shaders

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWaitCompilesFollowsSpawnedCompiles(t *testing.T) {
	const label = "ready-test-follows"
	release := make(chan struct{})
	if err := CompileLabeled(context.Background(), label, func() error {
		go func() { <-release }()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- WaitCompiles(context.Background(), label) }()
	select {
	case err := <-done:
		t.Fatalf("编译协程还在跑时不应返回，err=%v", err)
	case <-time.After(6 * compilePollPeriod):
	}
	if compilesRunning("ready-test-other") {
		t.Fatal("别的标签不应受影响")
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("编译结束后应正常返回: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("编译协程结束后仍未返回")
	}
}

func TestWaitCompilesStopsOnCancel(t *testing.T) {
	const label = "ready-test-cancel"
	release := make(chan struct{})
	defer close(release)
	_ = CompileLabeled(context.Background(), label, func() error {
		go func() { <-release }()
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := WaitCompiles(ctx, label); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后应返回取消错误，实际=%v", err)
	}
}
