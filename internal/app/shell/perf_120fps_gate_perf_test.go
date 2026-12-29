//go:build perf

// perf_120fps_gate_perf_test.go 承载重负载 120fps 帧耗时门禁（160 轮超长上下文、60 高清图与 165KB+50 图双分割线拖拽），按需执行 make test-perf。
package shell

import (
	"testing"

	"plume/internal/app/state"
)

// TestPerf120FPSBudgetsGate 对 3 大高负载场景（160轮超长滚屏 / 60高清图滚屏 / 165KB+50图双分割线拖拽）
// 校验确定性 120fps 防回归不变量（真实滚动位移、0 树节点重建、0 缓存淘汰重解、阅读锚点漂移 <= 1 行高度）；
// wall-clock 帧耗时硬门禁（avg<4ms, p95<8.33ms, max<16.6ms）由 perfStrictWallClock 控制。
func TestPerf120FPSBudgetsGate(t *testing.T) {
	skipPerfTestUnderRace(t, "120fps 重负载帧预算门禁")
	if testing.Short() {
		t.Skip("short 模式跳过重负载 120fps 预算门禁")
	}
	strict := perfStrictWallClock()

	scrollStats := runSuperLongContextScroll120(t)
	t.Logf("SuperLongContextScroll120FPS: avg=%.2fms p50=%.2fms p95=%.2fms max=%.2fms", scrollStats.avgMS, scrollStats.p50MS, scrollStats.p95MS, scrollStats.maxMS)
	if strict && (scrollStats.avgMS >= 4.0 || scrollStats.p95MS >= 8.33 || scrollStats.maxMS >= 16.6) {
		t.Fatalf("超长上下文滚屏帧耗时超标 (目标 avg<4ms, p95<8.33ms, max<16.6ms): %+v", scrollStats)
	}

	imgStats := runHeavyHighResImagesScroll120(t)
	t.Logf("HeavyHighResImagesScroll120FPS: avg=%.2fms p50=%.2fms p95=%.2fms max=%.2fms", imgStats.avgMS, imgStats.p50MS, imgStats.p95MS, imgStats.maxMS)
	if strict && (imgStats.avgMS >= 4.0 || imgStats.p95MS >= 8.33 || imgStats.maxMS >= 16.6) {
		t.Fatalf("60张高清图滚屏帧耗时超标 (目标 avg<4ms, p95<8.33ms, max<16.6ms): %+v", imgStats)
	}

	dragStats, pDrift, cDrift := runHeavyDragResize120(t)
	t.Logf("HeavyContextAndImagesDragResize120FPS: avg=%.2fms p50=%.2fms p95=%.2fms max=%.2fms previewDrift=%.1fpx chatDrift=%.1fpx", dragStats.avgMS, dragStats.p50MS, dragStats.p95MS, dragStats.maxMS, pDrift, cDrift)
	if strict && (dragStats.avgMS >= 4.0 || dragStats.p95MS >= 8.33 || dragStats.maxMS >= 16.6) {
		t.Fatalf("重负载双分割线拖拽帧耗时超标 (目标 avg<4ms, p95<8.33ms, max<16.6ms): %+v", dragStats)
	}
	if pDrift > 28 || cDrift > 28 {
		t.Fatalf("重负载拖拽期间阅读锚点漂移超 1 行高度 (<=28px): previewDrift=%.1fpx chatDrift=%.1fpx", pDrift, cDrift)
	}

	themeStats := runThemeTransition190msZeroRebuild(t)
	t.Logf("ThemeTransition190msZeroRebuild: avg=%.2fms p50=%.2fms p95=%.2fms max=%.2fms", themeStats.avgMS, themeStats.p50MS, themeStats.p95MS, themeStats.maxMS)
	if strict && (themeStats.p95MS >= 8.0 || themeStats.maxMS >= 16.67) {
		t.Fatalf("190ms 主题渐变零重建帧耗时超标 (目标 p95<8ms, max<16.67ms): %+v", themeStats)
	}
	_ = state.MediaThumbCardMax
}
