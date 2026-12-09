// offer_card_motion_regression_test.go 回归验证 OfferCard 的多帧出入场过渡、响应式排队角标与零重建稳定性。
package spawnsession

import (
	"context"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	domain "plume/internal/plugin/builtin/collab/spawnsession"
	"plume/internal/ui/tokens/theme"
)

func TestOfferCardEnterExitMotionAndReactiveExtraCount(t *testing.T) {
	h := newUITestHarness(t, "")
	h.plugin.enabled.Store(true)

	offerDone := make(chan domain.OfferDecision, 1)
	go func() {
		dec, _ := h.plugin.Service().AwaitOffer(context.Background(), domain.PendingOffer{
			ID: "offer-motion-1", SessionID: h.origin.ID, Title: "独立修浮动卡动效",
		})
		offerDone <- dec
	}()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-h.hostCtx.repaintCh:
		case <-timer.C:
			t.Fatal("timed out waiting for pending offer")
		}
		if _, ok := h.plugin.Service().PendingOfferByID("offer-motion-1"); ok {
			break
		}
	}

	extraSig := ui.NewSignal(0)
	showSig := ui.NewSignal(false)
	p := theme.Compute(false, s.Hex("#339cff"), 0.6)
	p.Reduced = false
	h.app.Prefs.ReduceMotion = "off"

	reqCard := stateplugins.RequestCardReq{
		PaneID: "primary", SessionID: h.origin.ID, RequestID: "offer-motion-1",
		Kind: "session_offer", Title: "独立修浮动卡动效",
		ExtraCountReader: extraSig.Get,
	}

	tt := ui.NewTester(func() {
		theme.ApplyContextWithFont(p, "")
		ui.Column().Key("offer-motion-host").Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Background(p.Shell),
		).Children(func() {
			ui.Show(showSig.Get, func() {
				h.plugin.BuildRequestCard(p, reqCard)
			})
		})
	}, 720, 420)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	// 1. 弹出 OfferCard：常驻宿主已 laid，验证播放多帧入场动画。
	showSig.Set(true)
	tt.Frame()
	if !tt.Animating() {
		t.Fatalf("OfferCard 弹出首帧应播放 FloatCardTransition 入场过渡")
	}
	for range 14 {
		tt.Advance(24 * time.Millisecond)
		tt.Frame()
	}
	if !tt.HasText("独立修浮动卡动效") {
		t.Fatalf("OfferCard 应完整展示，texts=%q", tt.Texts())
	}
	if tt.HasText("+1") {
		t.Fatalf("extraCount=0 时不应展示 +1")
	}

	// 2. 稳态下 extraCount 从 0 -> 1 -> 2 变化：角标实时刷新，且不触发重建动画。
	extraSig.Set(1)
	tt.Frame()
	if !tt.HasText("+1") {
		t.Fatalf("OfferCard 应响应式刷新 +1 排队角标，texts=%q", tt.Texts())
	}
	if tt.Animating() {
		t.Fatalf("OfferCard 排队计数变化不应重建并重播入场动画")
	}
	extraSig.Set(2)
	tt.Frame()
	if !tt.HasText("+2") {
		t.Fatalf("OfferCard 应响应式刷新 +2 排队角标，texts=%q", tt.Texts())
	}

	// 3. 关闭 OfferCard：验证播放多帧退场过渡并干净卸载。
	showSig.Set(false)
	tt.Frame()
	tt.Advance(45 * time.Millisecond)
	tt.Frame()
	if !tt.Animating() {
		t.Fatalf("OfferCard 关闭 45ms 时应仍在播放退场动画")
	}
	for range 14 {
		tt.Advance(24 * time.Millisecond)
		tt.Frame()
	}
	if tt.HasText("独立修浮动卡动效") {
		t.Fatalf("OfferCard 退场完毕后应彻底移除")
	}
	assertCleanReactive(t, tt)

	// 回收挂起的 AwaitOffer goroutine。
	h.plugin.Service().CancelOfferByID("offer-motion-1")
	select {
	case <-offerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for canceled offer")
	}
}
