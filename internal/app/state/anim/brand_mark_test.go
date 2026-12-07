// brand_mark_test.go 验证纯净 Plume 品牌羽毛徽标的活跃呼吸、悬停微翘与减弱动效静置计算。
package anim

import (
	"testing"
	"time"
)

func TestPlumeBrandMarkTransformStates(t *testing.T) {
	dy, rot, scale, op := PlumeBrandMarkTransform(500*time.Millisecond, false, false, false)
	if dy != 0 || rot != 0 || scale != 1 || op != 1 {
		t.Fatalf("静止态应无偏移无透明衰减，实际 dy=%.2f rot=%.2f scale=%.2f op=%.2f", dy, rot, scale, op)
	}
	dy, rot, scale, op = PlumeBrandMarkTransform(0, false, true, false)
	if dy >= 0 || rot >= 0 || scale <= 1.04 || op != 1 {
		t.Fatalf("悬停态应轻盈微翘放大，实际 dy=%.2f rot=%.2f scale=%.2f op=%.2f", dy, rot, scale, op)
	}
	dy1, rot1, scale1, op1 := PlumeBrandMarkTransform(450*time.Millisecond, true, false, false)
	dy2, rot2, scale2, op2 := PlumeBrandMarkTransform(1350*time.Millisecond, true, false, false)
	if dy1*dy2 >= 0 || scale1 <= 1.0 || scale2 >= 1.0 || op1 < 0.7 || op2 < 0.7 {
		t.Fatalf("活跃态应呈正负对称呼吸摆动：t1=(%.2f,%.2f,%.3f,%.3f) t2=(%.2f,%.2f,%.3f,%.3f)",
			dy1, rot1, scale1, op1, dy2, rot2, scale2, op2)
	}
	dy, rot, scale, op = PlumeBrandMarkTransform(450*time.Millisecond, true, true, true)
	if dy != 0 || rot != 0 || scale != 1 || op != 1 {
		t.Fatalf("减弱动效下应完全静置，实际 dy=%.2f rot=%.2f scale=%.2f op=%.2f", dy, rot, scale, op)
	}
}
