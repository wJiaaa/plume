// arm_clearance_test.go 逐帧验证正式开场的手臂：不穿头、不断开、臂长不变、伸直时不弯、动作不突跳。
package foxintro

import (
	"fmt"
	"math"
	"testing"
)

// armTestScreens 是四种常见 mac 屏幕的逻辑尺寸（宽、高），窗口都是 1240×760 居中。
var armTestScreens = [][2]float64{{1470, 956}, {1728, 1117}, {1920, 1080}, {2560, 1440}}

func armTestSceneConfig(screen [2]float64) SceneConfig {
	const scale, menuBar, winW, winH = 2.0, 33.0, 1240.0, 760.0
	canvasH := screen[1] - menuBar
	return SceneConfig{
		CanvasW: int(screen[0] * scale),
		CanvasH: int(canvasH * scale),
		Scale:   scale,
		TargetWindow: [4]float64{
			(screen[0] - winW) / 2 * scale, (canvasH - winH) / 2 * scale, winW * scale, winH * scale,
		},
		SeatWindow:    [2]float64{1860, 620},
		LandingCellPx: 3.0,
		Radius:        16,
		FoxScale:      1,
		BlankColor:    DefaultLightBlankColor(),
		WindowVisual:  DefaultWindowVisualConfig(true, winW, winH),
	}
}

func cut10TestSceneConfig(winVisual bool) SceneConfig {
	cfg := armTestSceneConfig(armTestScreens[0])
	if !winVisual {
		cfg.WindowVisual = WindowVisualConfig{}
	}
	return cfg
}

// armExtreme 记录某项指标最差的一帧。
type armExtreme struct {
	val  float64
	info string
}

func (e *armExtreme) max(v float64, info string) {
	if e.info == "" || v > e.val {
		e.val, e.info = v, info
	}
}

func TestFormalArmsStayNatural(t *testing.T) {
	for _, screen := range armTestScreens {
		t.Run(fmt.Sprintf("%.0fx%.0f", screen[0], screen[1]), func(t *testing.T) {
			s := NewScene(armTestSceneConfig(screen))
			var clip, root, flex, step, stretch, shoulderOff armExtreme
			var prev [2][3]vec3
			var seen [2]bool
			frames, bodyFrames, prevBody := 0, 0, false
			for s.Time() < LandTimeSec {
				s.Step(1.0 / 60.0)
				fr := s.Frame()
				p := fr.Fox
				if !fr.HasFox {
					if !fr.HasPx {
						continue
					}
					p = fr.Px
				}
				if fr.HasFox && fr.HasPx && (fr.Fox.El != fr.Px.El || fr.Fox.PP != fr.Px.PP || fr.Fox.Sh != fr.Px.Sh) {
					t.Fatalf("%.3fs 毛绒与像素两遍的手臂不一致", s.Time())
				}
				ts, body := s.Time(), p.Body > 0.5
				frames++
				probe := s.newHeadProbe(&p)
				for i := range 2 {
					info := fmt.Sprintf("%.3fs 手臂%d", ts, i)
					pa := f32ToVec3(computePrecomp(p).armPA[i])
					paw, el, sh := f32ToVec3(p.PP[i]), f32ToVec3(p.El[i]), f32ToVec3(p.Sh[i])
					if !body && paw[1] < -0.35 {
						continue // 整条手臂都在屏幕底边以外
					}
					pawGap := probe.pawGap(paw, p.PR[i], pawSampleLocalPoints(p.Toe[i]))
					clip.max(-math.Min(pawGap, probe.armGap(pa, el, sh)), info)

					length := bezierCurveLength(paw, el, sh)
					if body {
						bodyFrames++
						b := mat3MulVec(p.BR, v3Add(sh, f32ToVec3(p.BP), -1))
						if (!s.stand || s.standArmBlend() >= 1) && sh[1] < float64(p.HP[1])-0.75 { // 更高的肩点藏在脸颊后面
							shoulderOff.max(bodySDFCPU(b, p.Leg), info)
						}
						if !s.stand || s.standArmBlend() >= 1 {
							stretch.max(math.Abs(length/s.bodyArmLen()-1), info)
						}
					} else {
						root.max(sh[1]+0.30, info)
						stretch.max(math.Abs(length/s.reachArmLen()-1), info)
						mid := bezierPoint(paw, el, sh, 0.5)
						dir := v3Norm(v3Add(sh, paw, -1))
						off := v3Add(mid, paw, -1)
						flex.max(v3Len(v3Add(off, dir, -v3Dot(off, dir)))/length, info)
					}
					cur := [3]vec3{paw, el, sh}
					if body {
						for k, w := range cur { // 转圈时整只一起转，只看相对身体的动作
							cur[k] = mat3MulVec(p.BR, v3Add(w, f32ToVec3(p.HP), -1))
						}
					}
					if ts > timelineReach && body == prevBody && seen[i] {
						for k := range 2 {
							step.max(v3Len(v3Add(cur[k], prev[i][k], -1)), fmt.Sprintf("%s 点%d", info, k))
						}
					}
					prev[i], seen[i] = cur, true
				}
				prevBody = body
			}
			t.Logf("帧数=%d 身体帧=%d 臂长=%.2f wy=%.2f", frames, bodyFrames/2, s.reachArmLen(), s.reachArmLen()-0.25-armReachHidden)
			t.Logf("穿模=%.4f(%s) 断头=%.3f(%s) 弯曲=%.3f(%s) 伸缩=%.4f(%s) 突跳=%.3f(%s) 肩离身=%.3f(%s)",
				clip.val, clip.info, root.val, root.info, flex.val, flex.info, stretch.val, stretch.info,
				step.val, step.info, shoulderOff.val, shoulderOff.info)
			if clip.val > 0 {
				t.Errorf("手臂或爪子穿进头、脸颊或耳朵 %.4f：%s", clip.val, clip.info)
			}
			if root.val > 0 {
				t.Errorf("手臂根部露出屏幕底边：%s", root.info)
			}
			if flex.val > 0.04 {
				t.Errorf("伸直的手臂弯成弧形 %.3f：%s", flex.val, flex.info)
			}
			if stretch.val > 0.02 {
				t.Errorf("臂长变化 %.4f：%s", stretch.val, stretch.info)
			}
			if step.val > 0.30 {
				t.Errorf("相邻两帧手臂突跳 %.3f：%s", step.val, step.info)
			}
			// 比例失衡最扎眼：露出身体后，伸手时手臂不超过八成头高，平时不超过七成。
			if headTall := 1.9; armReachLen > headTall*0.8 || armStandLen > headTall*0.7 || armBodyLen > headTall*0.7 {
				t.Errorf("手臂比例失衡：伸手 %.2f，站立 %.2f，跳跃 %.2f，头高 %.2f", armReachLen, armStandLen, armBodyLen, headTall)
			}
			if shoulderOff.val > 0 {
				t.Errorf("肩点离开身体 %.3f：%s", shoulderOff.val, shoulderOff.info)
			}
		})
	}
}
