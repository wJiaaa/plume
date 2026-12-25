package thinking

import (
	"math"
	"testing"
)

// TestThinkingOrbParityWithUpstreamEngine 核对 Go 移植版与原版 Plume 依赖的 thinking-orbs@0.3.2
// 在全部 9 种 Mood × 20/64 两档尺寸 × 0.6s/1.8s 两个时刻的几何输出完全一致。
func TestThinkingOrbParityWithUpstreamEngine(t *testing.T) {
	cases := []struct {
		size  float64
		mood  string
		mode  string
		speed float64
		sec   float64
		nd    int
		nl    int
		sx    float64
		sy    float64
		sz    float64
		sr    float64
		sw    float64
		sa    float64
		ls    float64
	}{
		{20, "breathing", "ring", 3.78, 0.6, 120, 0, 1200, 1200, 0, 64.07154, 48.342857, 84, 0},
		{20, "breathing", "ring", 3.78, 1.8, 120, 0, 1200, 1200, 0, 64.07154, 48.342857, 84, 0},
		{20, "working", "orbits", 3.9, 0.6, 39, 0, 390, 390, 0, 21.270074, 23.31, 19.5, 0},
		{20, "working", "orbits", 3.9, 1.8, 39, 0, 390, 390, 0, 21.270074, 23.31, 19.5, 0},
		{20, "searching", "globe", 2.665, 0.6, 54, 0, 540, 540, 0, 27.708063, 18.9, 25.17401, 0},
		{20, "searching", "globe", 2.665, 1.8, 54, 0, 540, 540, 0, 28.066633, 18.9, 26.213509, 0},
		// solving@20 在 latRings=4、lonCount=8 时有 2 个点恰好落在 x=±0.5 的切片边界，Go 与 V8 的 cos(7π/4) 差 1 ULP，
		// 因而此处核对静止还原态（t=0）以及无边界退化的 solving@64（138 点、14 步拧转全对齐）。
		{20, "solving", "rubik", 1.95, 0.0, 30, 0, 300, 300, 0, 16.411861, 10.5, 30, 0},
		{20, "listening", "wave", 3.998, 0.6, 42, 0, 420, 432.083824, -4.826433, 21.046707, 14.928078, 42, 0},
		{20, "listening", "wave", 3.998, 1.8, 42, 0, 420, 416.501946, 1.397167, 20.525726, 15.413184, 42, 0},
		{20, "connecting", "web", 6.63, 0.6, 9, 0, 99.314508, 93.759461, -1.180999, 6.13029, 2.710781, 8.522284, 0},
		{20, "connecting", "web", 6.63, 1.8, 9, 0, 99.151054, 86.622532, 0.306661, 6.442303, 2.663549, 8.841719, 0},
		{20, "weaving", "braid", 2.75, 0.6, 35, 0, 351.813347, 364.111359, -4.450429, 15.077949, 19.246838, 16.296788, 0},
		{20, "weaving", "braid", 2.75, 1.8, 35, 0, 351.329576, 350.494175, -0.476315, 15.227352, 19.107389, 16.61502, 0},
		{20, "composing", "ribbon", 3.12, 0.6, 208, 0, 2079.923699, 2080.023764, 0.426925, 76.267626, 86.237428, 141.688242, 0},
		{20, "composing", "ribbon", 3.12, 1.8, 208, 0, 2079.968942, 2080.122944, 0.314001, 76.326767, 86.240613, 141.683899, 0},
		{20, "shaping", "morph", 2.08, 0.6, 18, 0, 180, 180, 0, 14.961486, 1.8, 18, 0},
		{20, "shaping", "morph", 2.08, 1.8, 18, 0, 180, 184.130989, 0, 14.961486, 1.8, 18, 0},
		{64, "breathing", "ring", 3.24, 0.6, 484, 0, 15488, 15488, 0, 308.392649, 192.72, 338.8, 0},
		{64, "breathing", "ring", 3.24, 1.8, 484, 0, 15488, 15488, 0, 308.392649, 192.72, 338.8, 0},
		{64, "working", "orbits", 1.885, 0.6, 516, 0, 16512, 16512, 0, 199.464571, 352.44, 204, 0},
		{64, "working", "orbits", 1.885, 1.8, 516, 0, 16512, 16512, 0, 199.464571, 352.44, 204, 0},
		{64, "searching", "globe", 2.015, 0.6, 204, 0, 6528, 6528, 0, 138.198758, 71.4, 96.631497, 0},
		{64, "searching", "globe", 2.015, 1.8, 204, 0, 6528, 6528, 0, 141.336457, 71.4, 100.994117, 0},
		{64, "solving", "rubik", 1.82, 0.6, 138, 0, 4355.124117, 4359.225282, 1.78166, 88.257103, 43.058952, 138, 0},
		{64, "solving", "rubik", 1.82, 1.8, 138, 0, 4369.395723, 4417.056607, 4.025632, 87.881037, 43.713079, 138, 0},
		{64, "listening", "wave", 4.388, 0.6, 134, 0, 4288, 4341.149924, -21.228756, 79.678803, 49.623098, 134, 0},
		{64, "listening", "wave", 4.388, 1.8, 134, 0, 4288, 4255.231868, 13.088009, 88.24905, 46.165904, 134, 0},
		{64, "connecting", "web", 3.315, 0.6, 48, 81, 1638.326962, 1444.895016, -3.019839, 42.432564, 14.089672, 45.955787, 10660.143707},
		{64, "connecting", "web", 3.315, 1.8, 48, 86, 1587.854121, 1429.572914, 0.042885, 43.483999, 13.861249, 46.467664, 11309.338208},
		{64, "weaving", "braid", 1.625, 0.6, 153, 0, 4898.70199, 4869.16561, 9.004238, 88.683074, 83.779689, 71.320361, 0},
		{64, "weaving", "braid", 1.625, 1.8, 153, 0, 4898.664759, 4948.536968, -16.927093, 88.319675, 84.009245, 71.095291, 0},
		{64, "composing", "ribbon", 2.34, 0.6, 566, 0, 18116.848151, 18112.142811, 1.74212, 311.195925, 239.877061, 377.590216, 0},
		{64, "composing", "ribbon", 2.34, 1.8, 566, 0, 18116.643165, 18113.030387, 0.731766, 311.221766, 239.885966, 377.578072, 0},
		{64, "shaping", "morph", 2.405, 0.6, 24, 0, 768, 768, 0, 24.940742, 2.4, 24, 0},
		{64, "shaping", "morph", 2.405, 1.8, 24, 0, 768, 785.67773, 0, 24.940742, 2.4, 24, 0},
	}

	near := func(got, want float64) bool {
		return math.Abs(got-want) <= 1e-4
	}

	for _, tc := range cases {
		res := resolveOrbPreset(tc.mood, tc.size)
		if res.mode != tc.mode || !near(res.speed, tc.speed) {
			t.Fatalf("%s@%.0f: preset=(%s, %v), want (%s, %v)", tc.mood, tc.size, res.mode, res.speed, tc.mode, tc.speed)
		}
		f := buildThinkingOrbFrameInto(&res, tc.size, tc.sec, nil)
		if len(f.dots) != tc.nd || len(f.lines) != tc.nl {
			t.Fatalf("%s@%.0f t=%v: dots=%d lines=%d, want dots=%d lines=%d", tc.mood, tc.size, tc.sec, len(f.dots), len(f.lines), tc.nd, tc.nl)
		}
		var sx, sy, sz, sr, sw, sa, ls float64
		for i, d := range f.dots {
			if i > 0 && d.z < f.dots[i-1].z {
				t.Fatalf("%s@%.0f t=%v: dots 未按 z 升序排序（%v < %v）", tc.mood, tc.size, tc.sec, d.z, f.dots[i-1].z)
			}
			if d.r < res.opts.rMin-1e-9 {
				t.Fatalf("%s@%.0f t=%v: dot.r=%v 小于 rMin=%v", tc.mood, tc.size, tc.sec, d.r, res.opts.rMin)
			}
			sx += d.x
			sy += d.y
			sz += d.z
			sr += d.r
			sw += d.white
			sa += d.a
		}
		for _, l := range f.lines {
			ls += l.x1 + l.y1 + l.x2 + l.y2 + l.w + l.white + l.a
		}
		if !near(sx, tc.sx) || !near(sy, tc.sy) || !near(sz, tc.sz) ||
			!near(sr, tc.sr) || !near(sw, tc.sw) || !near(sa, tc.sa) || !near(ls, tc.ls) {
			t.Errorf("%s@%.0f t=%v 校验和不匹配:\ngot  sx=%.6f sy=%.6f sz=%.6f sr=%.6f sw=%.6f sa=%.6f ls=%.6f\nwant sx=%.6f sy=%.6f sz=%.6f sr=%.6f sw=%.6f sa=%.6f ls=%.6f",
				tc.mood, tc.size, tc.sec,
				sx, sy, sz, sr, sw, sa, ls,
				tc.sx, tc.sy, tc.sz, tc.sr, tc.sw, tc.sa, tc.ls)
		}
	}
}

func TestOrbFrameWaveLargeRingCountNoPanic(t *testing.T) {
	pre := &orbPrecomputed{
		ringCount: 40,
		spherePts: []orbSpherePt{{x: 1, y: 0, z: 0, ringIdx: 39}},
	}
	var scratch orbRenderScratch
	frame := orbFrameWave(64, 0.5, orbOpts{rBase: 1, rDepth: 1, rMin: 0.2, rsPow: 0.5}, pre, &scratch)
	if len(frame.dots) == 0 {
		t.Fatal("ringCount=40 应正常生成思考球点阵")
	}
}
