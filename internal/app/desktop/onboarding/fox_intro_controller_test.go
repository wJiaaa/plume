package onboarding

import (
	"bytes"
	"errors"
	"image"
	"log"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

func stubDisplaysForControllerTest() []DisplaySpec {
	return []DisplaySpec{{
		Bounds:    image.Rect(0, 0, 1470, 956),
		WorkArea:  image.Rect(0, 33, 1470, 956),
		Scale:     2,
		IsPrimary: true,
	}}
}

func stubMainRectForControllerTest() image.Rectangle {
	return image.Rect(115, 98, 1355, 858)
}

func TestFoxIntroControllerOverlayCreateFailedFallback(t *testing.T) {
	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origOut)

	ctrl := NewFoxIntroController()
	var revealed atomic.Bool
	var finished atomic.Bool
	var gotRes FoxIntroResult
	var suppressCalls []bool

	started := ctrl.Start(FoxIntroStartOptions{
		MainRectProvider: stubMainRectForControllerTest,
		ScreensProvider:  stubDisplaysForControllerTest,
		SubscribeDisplaysChanged: func(func()) func() {
			return func() {}
		},
		OverlayFactory: func(mygo.WindowOptions) (*mygo.Window, error) {
			return nil, errors.New("injected window create failure")
		},
		SuppressHomeFox: func(s bool) {
			suppressCalls = append(suppressCalls, s)
		},
		OnRevealMain: func(bool) {
			revealed.Store(true)
		},
		OnFinished: func(res FoxIntroResult) {
			gotRes = res
			finished.Store(true)
		},
	})

	if started {
		t.Fatal("建窗失败时 Start 应返回 false")
	}
	if ctrl.IsActive() {
		t.Fatal("建窗失败后控制器不应处于活跃状态")
	}
	if !revealed.Load() {
		t.Fatal("建窗失败后必须立刻显示主窗口")
	}
	if !finished.Load() {
		t.Fatal("建窗失败后必须触发 OnFinished 收尾回调")
	}
	if !gotRes.Fallback || gotRes.Reason != "overlay_create_failed" {
		t.Fatalf("期望兜底原因 overlay_create_failed，实际=%+v", gotRes)
	}
	if !strings.Contains(gotRes.ErrText, "injected window create failure") {
		t.Fatalf("结果未保留建窗错误文本: %+v", gotRes)
	}
	if len(suppressCalls) < 2 || !suppressCalls[0] || suppressCalls[len(suppressCalls)-1] {
		t.Fatalf("建窗失败后应恢复首页狐狸抑制标志，调用序列=%v", suppressCalls)
	}
	if !strings.Contains(logBuf.String(), "fox intro overlay window creation failed") {
		t.Fatalf("建窗失败应写出明确日志，实际日志=%q", logBuf.String())
	}
}

func TestFoxIntroControllerFirstFrameTimeoutWatchdog(t *testing.T) {
	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origOut)

	ctrl := NewFoxIntroController()
	var revealed atomic.Bool
	done := make(chan FoxIntroResult, 1)
	startAt := time.Now()

	started := ctrl.Start(FoxIntroStartOptions{
		MainRectProvider:  stubMainRectForControllerTest,
		ScreensProvider:   stubDisplaysForControllerTest,
		FirstFrameTimeout: 120 * time.Millisecond,
		SubscribeDisplaysChanged: func(func()) func() {
			return func() {}
		},
		OverlayFactory: func(mygo.WindowOptions) (*mygo.Window, error) {
			// 模拟窗口已建起但首帧始终未完成渲染的场景，验证看门狗超时兜底。
			return nil, nil
		},
		OnRevealMain: func(bool) {
			revealed.Store(true)
		},
		OnFinished: func(res FoxIntroResult) {
			done <- res
		},
	})

	if !started {
		t.Fatal("等待首帧阶段 Start 应返回 true")
	}
	select {
	case res := <-done:
		elapsed := time.Since(startAt)
		if !res.Aborted || !res.Fallback || res.Reason != "first_frame_timeout" {
			t.Fatalf("看门狗超时结果不符: %+v", res)
		}
		if !revealed.Load() {
			t.Fatal("首帧超时兜底必须显示主窗口")
		}
		if elapsed < 100*time.Millisecond || elapsed > time.Second {
			t.Fatalf("首帧超时触发耗时异常: %v", elapsed)
		}
		if !strings.Contains(logBuf.String(), "fox intro first frame timeout") {
			t.Fatalf("首帧超时应写出明确日志，实际日志=%q", logBuf.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("看门狗未在预期超时时间内触发兜底")
	}
}

func TestFoxIntroControllerDisplaysChangedSubscriptionAbort(t *testing.T) {
	ctrl := NewFoxIntroController()
	var triggerDisplays func()
	var unsubscribed atomic.Bool
	var revealed atomic.Bool
	done := make(chan FoxIntroResult, 1)

	started := ctrl.Start(FoxIntroStartOptions{
		MainRectProvider:  stubMainRectForControllerTest,
		ScreensProvider:   stubDisplaysForControllerTest,
		FirstFrameTimeout: 2 * time.Second,
		SubscribeDisplaysChanged: func(cb func()) func() {
			triggerDisplays = cb
			return func() { unsubscribed.Store(true) }
		},
		OverlayFactory: func(mygo.WindowOptions) (*mygo.Window, error) {
			return nil, nil
		},
		OnRevealMain: func(bool) {
			revealed.Store(true)
		},
		OnFinished: func(res FoxIntroResult) {
			done <- res
		},
	})
	if !started || triggerDisplays == nil {
		t.Fatal("开场启动后应成功订阅显示器拓扑变更")
	}

	triggerDisplays()

	select {
	case res := <-done:
		if !res.Aborted || res.Reason != "displays_changed" {
			t.Fatalf("显示器变化订阅中止结果不符: %+v", res)
		}
		if !revealed.Load() || !unsubscribed.Load() || ctrl.IsActive() {
			t.Fatalf("显示器变化中止后状态不完整: revealed=%v unsub=%v active=%v",
				revealed.Load(), unsubscribed.Load(), ctrl.IsActive())
		}
	case <-time.After(time.Second):
		t.Fatal("显示器拓扑变化回调未触发开场中止")
	}
}
