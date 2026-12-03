// wave_bounds_regression_test.go 验证 orbFrameWave 在 ringCount > 32 时安全扩容不越界 panic。
package thinking

import "testing"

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
