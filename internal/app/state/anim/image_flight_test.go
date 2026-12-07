package anim

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestImageFlightTrackOpenCloseAndFallback(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 21, 0, 0, 0, time.UTC)
	from := ImageFlightRect{Rect: ui.Rect{X: 40, Y: 80, W: 200, H: 120}, Radius: 6}
	to := ImageFlightRect{Rect: ui.Rect{X: 200, Y: 100, W: 600, H: 360}, Radius: 12}

	var tr ImageFlightTrack
	tr.StartOpen(t0, from, GalleryFlightDuration, ImageFlightFallbackEnterDuration, false)
	tr.SetTarget(to.Rect, to.Radius)

	// 首帧仍停在起点（startPending），不吃掉前半段曲线。
	cur0, a0, mov0, ok0 := tr.SampleVisual(t0)
	if !ok0 || !mov0 || a0 != 1 || math.Abs(float64(cur0.Rect.W-200)) > 0.5 || math.Abs(float64(cur0.Radius-6)) > 0.1 {
		t.Fatalf("frame 0 should anchor at from: cur=%+v alpha=%.2f mov=%v ok=%v", cur0, a0, mov0, ok0)
	}

	// 首个更晚帧定锚，再推进 90ms 后应落在起点与终点之间且完全不透明。
	tAnchor := t0.Add(16 * time.Millisecond)
	_, _, _, _ = tr.SampleVisual(tAnchor)
	curMid, aMid, movMid, okMid := tr.SampleVisual(tAnchor.Add(90 * time.Millisecond))
	if !okMid || !movMid || aMid != 1 {
		t.Fatalf("mid flight should be opaque and moving: alpha=%.2f mov=%v ok=%v", aMid, movMid, okMid)
	}
	if curMid.Rect.W <= from.Rect.W+20 || curMid.Rect.W >= to.Rect.W-20 {
		t.Fatalf("mid flight width should be intermediate: from=%.1f mid=%.1f to=%.1f", from.Rect.W, curMid.Rect.W, to.Rect.W)
	}
	if curMid.Radius <= from.Radius || curMid.Radius >= to.Radius {
		t.Fatalf("mid flight radius should interpolate: from=%.1f mid=%.1f to=%.1f", from.Radius, curMid.Radius, to.Radius)
	}

	// 半途折返关闭：从当前中段位置直接飞回缩略图，不跳回终点。
	closeAt := tAnchor.Add(90 * time.Millisecond)
	tr.StartClose(closeAt, curMid, from, GalleryFlightDuration, ImageFlightFallbackExitDuration, false)
	cStart, _, cMov0, cOk0 := tr.SampleVisual(closeAt)
	if !cOk0 || !cMov0 || math.Abs(float64(cStart.Rect.W-curMid.Rect.W)) > 0.5 {
		t.Fatalf("interrupted close must start from mid-air rect: mid=%.1f closeStart=%.1f", curMid.Rect.W, cStart.Rect.W)
	}
	cMid, cAlpha, cMovMid, _ := tr.SampleVisual(closeAt.Add(90 * time.Millisecond))
	if !cMovMid || cAlpha != 1 || cMid.Rect.W >= curMid.Rect.W || cMid.Rect.W <= from.Rect.W {
		t.Fatalf("close mid should move smoothly toward from: curMid=%.1f cMid=%.1f from=%.1f", curMid.Rect.W, cMid.Rect.W, from.Rect.W)
	}
	cEnd, _, cMovEnd, _ := tr.SampleVisual(closeAt.Add(GalleryFlightDuration))
	if cMovEnd || math.Abs(float64(cEnd.Rect.W-from.Rect.W)) > 0.5 {
		t.Fatalf("close end should land on from: got=%+v mov=%v", cEnd, cMovEnd)
	}

	// 无起点矩形时走温和缩放淡入回退。
	tr.StartOpen(t0, ImageFlightRect{}, LightboxFlightDuration, ImageFlightFallbackEnterDuration, false)
	tr.SetTarget(to.Rect, to.Radius)
	_, _, _, _ = tr.SampleVisual(t0.Add(16 * time.Millisecond))
	fbMid, fbAlpha, fbMov, fbOk := tr.SampleVisual(t0.Add(66 * time.Millisecond))
	if !fbOk || !fbMov || fbAlpha <= 0 || fbAlpha >= 1 || fbMid.Rect.W >= to.Rect.W {
		t.Fatalf("fallback open should scale and fade smoothly: cur=%+v alpha=%.2f mov=%v", fbMid, fbAlpha, fbMov)
	}

	// ReduceMotion 直接瞬切落定/归零。
	tr.StartOpen(t0, from, GalleryFlightDuration, ImageFlightFallbackEnterDuration, true)
	if tr.Phase != ImageFlightSettled {
		t.Fatalf("reduced open should settle immediately, phase=%v", tr.Phase)
	}
	tr.StartClose(t0, to, from, GalleryFlightDuration, ImageFlightFallbackExitDuration, true)
	if tr.Phase != ImageFlightIdle {
		t.Fatalf("reduced close should idle immediately, phase=%v", tr.Phase)
	}
}

func TestCoverCropAndContainImageBox(t *testing.T) {
	// 16:9 位图填入 1:1 缩略图应水平居中裁切。
	crop := CoverCropRect(1600, 900, 100, 100)
	if math.Abs(float64(crop.X-350)) > 0.5 || math.Abs(float64(crop.W-900)) > 0.5 || crop.H != 900 {
		t.Fatalf("unexpected landscape->square cover crop: %+v", crop)
	}
	// 1600×900 放入 880×560 应按宽等比缩至 880×495。
	w, h := ContainImageBox(1600, 900, 880, 560)
	if math.Abs(float64(w-880)) > 0.5 || math.Abs(float64(h-495)) > 0.5 {
		t.Fatalf("unexpected contain box: w=%.1f h=%.1f", w, h)
	}
	// 小图 640×400 放入 880×560 保持原尺寸不拉伸放大。
	w, h = ContainImageBox(640, 400, 880, 560)
	if w != 640 || h != 400 {
		t.Fatalf("small image should keep intrinsic size: w=%.1f h=%.1f", w, h)
	}
}
