// welcome_fox_state_test.go 验证指针移动广播中枢的抖动过滤与回调内自注销，以及 FoxIntroUIState 的全部响应式信号行为。
package welcome

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestPointerMoveHubJitterAndSelfUnregister(t *testing.T) {
	type point struct {
		x, y float32
	}

	var win WelcomeFoxWindowState
	var gotA, gotB []point

	// 注册 nil 回调应安全返回空注销函数。
	win.RegisterPointerMoveObserver(nil)()

	var unsubA func()
	unsubA = win.RegisterPointerMoveObserver(func(x, y float32) {
		gotA = append(gotA, point{x: x, y: y})
		if len(gotA) == 2 {
			// 在广播遍历期间自注销，不得影响同轮后续观察者，也不得重复触发自己。
			unsubA()
		}
	})
	unsubB := win.RegisterPointerMoveObserver(func(x, y float32) {
		gotB = append(gotB, point{x: x, y: y})
	})

	// 首次坐标即使为 (0, 0) 也必须广播。
	win.NotifyPointerMove(0, 0)
	if len(gotA) != 1 || len(gotB) != 1 {
		t.Fatalf("首次广播应同时通知全部观察者：A=%v B=%v", gotA, gotB)
	}

	// 双轴位移均小于 0.25 时应被抖动过滤跳过。
	win.NotifyPointerMove(0.24, -0.24)
	if len(gotA) != 1 || len(gotB) != 1 {
		t.Fatalf("小于 0.25 抖动阈值不应触发广播：A=%v B=%v", gotA, gotB)
	}

	// X 轴达到 0.25 阈值后应放行；A 在本次回调内自注销，B 仍须在本轮收到通知。
	win.NotifyPointerMove(0.25, 0)
	if len(gotA) != 2 || len(gotB) != 2 {
		t.Fatalf("达到 X 轴阈值且 A 自注销时，A 与 B 均应完成本轮接收：A=%v B=%v", gotA, gotB)
	}

	// 重复注销应保持幂等安全。
	unsubA()

	// Y 轴达到 0.25 阈值后仅剩 B 收到通知。
	win.NotifyPointerMove(0.25, 0.25)
	if len(gotA) != 2 {
		t.Fatalf("自注销后的观察者 A 不应再收到广播：A=%v", gotA)
	}
	if len(gotB) != 3 || gotB[2] != (point{x: 0.25, y: 0.25}) {
		t.Fatalf("观察者 B 应继续接收后续广播：B=%v", gotB)
	}

	unsubB()
	win.NotifyPointerMove(10, 20)
	if len(gotB) != 3 {
		t.Fatalf("注销后观察者 B 不应再收到广播：B=%v", gotB)
	}

	// 零指针接收者调用应安全无 panic。
	var nilHub *pointerMoveHub
	nilHub.RegisterPointerMoveObserver(func(float32, float32) {})()
	nilHub.NotifyPointerMove(1, 2)
}

func TestFoxIntroUIStateSignals(t *testing.T) {
	var intro FoxIntroUIState
	// 订阅前预置状态与修订号，验证惰性初始化对齐。
	intro.SetFoxSuppressed(true)
	intro.SetOuterOpaque(true)
	intro.SetLogoPainted(false)
	intro.BumpLanding()

	var (
		suppressed  bool
		outerOpaque bool
		logoPainted bool
		landingRev  uint64
		fadeDoneRev uint64
		supRuns     int
	)

	tt := ui.NewTester(func() {
		ui.DynamicOn(intro.WatchFoxSuppressed, func(v bool) {
			suppressed = v
			supRuns++
		})
		ui.DynamicOn(intro.WatchOuterOpaque, func(v bool) { outerOpaque = v })
		ui.DynamicOn(intro.WatchLogoPainted, func(v bool) { logoPainted = v })
		ui.DynamicOn(intro.WatchLanding, func(v uint64) { landingRev = v })
		ui.DynamicOn(intro.WatchFadeDone, func(v uint64) { fadeDoneRev = v })
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	if !suppressed || !intro.FoxSuppressed() {
		t.Fatalf("预置 FoxSuppressed=true 后首帧应为 true: watch=%v peek=%v", suppressed, intro.FoxSuppressed())
	}
	if !outerOpaque || !intro.OuterOpaque() {
		t.Fatalf("预置 OuterOpaque=true 后首帧应为 true: watch=%v peek=%v", outerOpaque, intro.OuterOpaque())
	}
	if logoPainted {
		t.Fatalf("初始 LogoPainted 应为 false")
	}
	if landingRev != 1 {
		t.Fatalf("预置 BumpLanding 后首帧修订号应为 1，got=%d", landingRev)
	}
	if fadeDoneRev != 0 {
		t.Fatalf("初始 FadeDone 修订号应为 0，got=%d", fadeDoneRev)
	}

	// 同值写入不得触发多余重建。
	runsBeforeSame := supRuns
	intro.SetFoxSuppressed(true)
	tt.Frame()
	if supRuns != runsBeforeSame {
		t.Fatalf("同值写入 FoxSuppressed 不应触发重跑：before=%d after=%d", runsBeforeSame, supRuns)
	}

	// 变更全部响应式字段与修订号。
	intro.SetFoxSuppressed(false)
	intro.SetOuterOpaque(false)
	intro.SetLogoPainted(true)
	intro.BumpLanding()
	intro.BumpFadeDone()
	tt.Frame()

	if suppressed || intro.FoxSuppressed() {
		t.Fatalf("SetFoxSuppressed(false) 未生效: watch=%v peek=%v", suppressed, intro.FoxSuppressed())
	}
	if outerOpaque || intro.OuterOpaque() {
		t.Fatalf("SetOuterOpaque(false) 未生效: watch=%v peek=%v", outerOpaque, intro.OuterOpaque())
	}
	if !logoPainted {
		t.Fatalf("SetLogoPainted(true) 未生效")
	}
	if landingRev != 2 {
		t.Fatalf("BumpLanding 后修订号应递增至 2，got=%d", landingRev)
	}
	if fadeDoneRev != 1 {
		t.Fatalf("BumpFadeDone 后修订号应递增至 1，got=%d", fadeDoneRev)
	}

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("未追踪信号读取：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("构建期信号写入：%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("死监听：%v", got)
	}

	// nil 接收者全方法安全兜底。
	var nilIntro *FoxIntroUIState
	nilIntro.SetFoxSuppressed(true)
	nilIntro.SetOuterOpaque(true)
	nilIntro.SetLogoPainted(true)
	nilIntro.BumpLanding()
	nilIntro.BumpFadeDone()
	if nilIntro.FoxSuppressed() || nilIntro.WatchFoxSuppressed() ||
		nilIntro.OuterOpaque() || nilIntro.WatchOuterOpaque() ||
		nilIntro.WatchLogoPainted() || nilIntro.WatchLanding() != 0 || nilIntro.WatchFadeDone() != 0 {
		t.Fatalf("nil *FoxIntroUIState 全部读取方法均应返回零值")
	}
}
