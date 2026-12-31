package foxintro

import (
	"bytes"
	"context"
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

// preparedForControllerTest 让测试不必真的编译着色器。
func preparedForControllerTest(context.Context) error { return nil }

func waitForControllerTest[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatalf("等不到%s", what)
		panic("unreachable")
	}
}

func TestFoxIntroControllerOverlayCreateFailedFallback(t *testing.T) {
	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origOut)

	ctrl := NewFoxIntroController()
	var revealed atomic.Bool
	finished := make(chan FoxIntroResult, 1)
	var suppressCalls []bool

	started := ctrl.Start(FoxIntroStartOptions{
		Prepare:          preparedForControllerTest,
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
			finished <- res
		},
	})

	if !started {
		t.Fatal("开窗前的准备阶段 Start 应返回 true")
	}
	gotRes := waitForControllerTest(t, finished, "建窗失败后的收尾回调")
	if ctrl.IsActive() {
		t.Fatal("建窗失败后控制器不应处于活跃状态")
	}
	if !revealed.Load() {
		t.Fatal("建窗失败后必须立刻显示主窗口")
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
		Prepare:           preparedForControllerTest,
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
		if !strings.Contains(logBuf.String(), "first_frame_timeout") {
			t.Fatalf("首帧超时应写出明确日志，实际日志=%q", logBuf.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("看门狗未在预期超时时间内触发兜底")
	}
}

func TestFoxIntroControllerAbortsOnlyWhenScreenItselfChanges(t *testing.T) {
	ctrl := NewFoxIntroController()
	screens := stubDisplaysForControllerTest()
	displaysChanged := make(chan func(), 1)
	var unsubscribed atomic.Bool
	var revealed atomic.Bool
	done := make(chan FoxIntroResult, 1)

	started := ctrl.Start(FoxIntroStartOptions{
		Prepare:           preparedForControllerTest,
		MainRectProvider:  stubMainRectForControllerTest,
		ScreensProvider:   func() []DisplaySpec { return screens },
		FirstFrameTimeout: 10 * time.Second,
		SubscribeDisplaysChanged: func(cb func()) func() {
			displaysChanged <- cb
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
	if !started {
		t.Fatal("开场应已启动")
	}
	notify := waitForControllerTest(t, displaysChanged, "显示器变化订阅")

	// 首次启动时应用自己的图标进入 Dock 会把 Dock 撑高，macOS 照样发「显示参数变化」，但屏幕本身没变。
	screens[0].WorkArea.Max.Y -= 61
	notify()
	if !ctrl.IsActive() || revealed.Load() {
		t.Fatal("只是 Dock 占用区域变化时开场不应中止")
	}

	screens[0].Bounds.Max.X += 200
	notify()
	res := waitForControllerTest(t, done, "屏幕变化后的收尾回调")
	if !res.Aborted || res.Reason != "displays_changed" {
		t.Fatalf("屏幕分辨率变化后的中止结果不符: %+v", res)
	}
	if !revealed.Load() || !unsubscribed.Load() || ctrl.IsActive() {
		t.Fatalf("屏幕变化中止后状态不完整: revealed=%v unsub=%v active=%v",
			revealed.Load(), unsubscribed.Load(), ctrl.IsActive())
	}
}

// 着色器迟迟编不好时不能卡住：到点显示主窗口、不算播过，之后才编好也不能再把透明层弹出来。
func TestFoxIntroControllerGivesUpWhenShadersAreNotReady(t *testing.T) {
	ctrl := NewFoxIntroController()
	release := make(chan struct{})
	prepareReturned := make(chan struct{})
	done := make(chan FoxIntroResult, 1)
	var revealed, presented, overlayMade atomic.Bool

	started := ctrl.Start(FoxIntroStartOptions{
		Prepare: func(context.Context) error {
			defer close(prepareReturned)
			<-release
			return nil
		},
		PrepareTimeout:   80 * time.Millisecond,
		MainRectProvider: stubMainRectForControllerTest,
		ScreensProvider:  stubDisplaysForControllerTest,
		OverlayFactory: func(mygo.WindowOptions) (*mygo.Window, error) {
			overlayMade.Store(true)
			return nil, nil
		},
		OnPresented:  func() { presented.Store(true) },
		OnRevealMain: func(bool) { revealed.Store(true) },
		OnFinished:   func(res FoxIntroResult) { done <- res },
	})
	if !started {
		t.Fatal("等着色器期间 Start 应立即返回 true")
	}
	if !ctrl.KeepsPlayingOnActivate() {
		t.Fatal("还没露面时再点一次图标不应打断开场")
	}
	res := waitForControllerTest(t, done, "等待超时后的收尾回调")
	if !res.Fallback || res.Reason != "shaders_not_ready" || !revealed.Load() {
		t.Fatalf("着色器没就绪应退回主窗口: res=%+v revealed=%v", res, revealed.Load())
	}
	close(release)
	waitForControllerTest(t, prepareReturned, "准备协程结束")
	if overlayMade.Load() || presented.Load() || ctrl.IsActive() {
		t.Fatalf("放弃之后不应再开窗或算作播过: overlay=%v presented=%v", overlayMade.Load(), presented.Load())
	}
}

func TestFoxIntroControllerCountsAsPlayedOnlyAfterFirstFrame(t *testing.T) {
	ctrl := NewFoxIntroController()
	overlayMade := make(chan struct{})
	var presented atomic.Int32
	ctrl.Start(FoxIntroStartOptions{
		Prepare:          preparedForControllerTest,
		MainRectProvider: stubMainRectForControllerTest,
		ScreensProvider:  stubDisplaysForControllerTest,
		SubscribeDisplaysChanged: func(func()) func() {
			return func() {}
		},
		OverlayFactory: func(mygo.WindowOptions) (*mygo.Window, error) {
			close(overlayMade)
			return nil, nil
		},
		OnPresented:  func() { presented.Add(1) },
		OnRevealMain: func(bool) {},
	})
	waitForControllerTest(t, overlayMade, "透明层创建")
	if presented.Load() != 0 {
		t.Fatal("透明层刚创建、还没画出画面时不应算作播过")
	}
	ctrl.markFirstFrame()
	ctrl.markFirstFrame()
	if got := presented.Load(); got != 1 {
		t.Fatalf("露面通知应恰好一次，实际=%d", got)
	}
	if !ctrl.KeepsPlayingOnActivate() {
		t.Fatal("刚露面时送达的那次点击多半是等待时点的，不应打断")
	}
	earlier := time.Now().Add(-foxIntroActivateGrace)
	ctrl.presentedAt.Store(&earlier)
	if ctrl.KeepsPlayingOnActivate() {
		t.Fatal("开场播起来以后点图标应能直接进入主窗口")
	}
	ctrl.Abort("user_activate")
	if ctrl.IsActive() || ctrl.KeepsPlayingOnActivate() {
		t.Fatal("中止后不应再占用激活事件")
	}
}

func TestDefaultPrepareTimeoutByPlatform(t *testing.T) {
	if mac, win := defaultPrepareTimeout("darwin"), defaultPrepareTimeout("windows"); mac != 12*time.Second || win != 5*time.Second {
		t.Fatalf("着色器等待上限不符: mac=%v windows=%v", mac, win)
	}
}
