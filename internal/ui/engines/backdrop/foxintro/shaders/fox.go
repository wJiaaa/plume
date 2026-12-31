// Package shaders 存放开场动画各渲染遍的 Kage 着色器源码文本，以及判断着色器是否真正能画的通用工具。
//
// 源码部分只有文本与拼接；何时编译、参数绑定与绘制在上级包 foxintro。
package shaders

// foxShaderPoseSource 是各变体共用的整只变形参数与小工具函数。
const foxShaderPoseSource = `
// Warp 是整只狐狸在画面内倾斜与拉伸的逆矩阵减单位阵。
var Warp vec4

func getPP(i int) vec3 {
	if i == 0 {
		return PP0
	}
	return PP1
}

// coarsePix 判断是否在画正式开场的像素狐狸（每个世界单位不到 24 格），此时五官改用更概括的画法。
func coarsePix() bool {
	return Pix > 0.5 && PixCut > 0.5 && S < 24.0
}

// pixelEye 画像素狐狸的眼睛：深色眼珠加两点高光。正式开场不画虹膜，格子太少时虹膜看着像眼袋；
// 高光用方块并留出一圈深色眼眶，歪头时边缘也整齐。
func pixelEye(e vec3) vec3 {
	if coarsePix() {
		o := e.xy - vec2(Gaze.x*0.09, Gaze.y*0.08)
		big := max(abs(o.x+0.24)/0.29, abs(o.y-0.32)/0.25)
		dot := max(abs(o.x-0.30)/0.15, abs(o.y+0.26)/0.13)
		if min(big, dot) < 1.0 && length(e.xy) < 0.84 {
			return vec3(1.0)
		}
		return vec3(0.036, 0.013, 0.012)
	}
	o := e.xy - vec2(Gaze.x*0.16, Gaze.y*0.14)
	if min(length((o-vec2(-0.28, 0.36))/vec2(0.40, 0.33)), length((o-vec2(0.36, -0.24))/vec2(0.20, 0.17))) < 1.0 {
		return vec3(1.0)
	}
	if o.y < -0.50 {
		return vec3(0.150, 0.042, 0.013)
	}
	return vec3(0.036, 0.013, 0.012)
}

// pixelMouth 画像素狐狸的嘴，返回颜色与是否命中：合着是一条猫嘴线，张开是上唇一道深色、下面一小截舌头。
func pixelMouth(q vec3) vec4 {
	o := Mouth.x
	ax := abs(q.x)
	if o > 0.15 {
		w, h, top, lip := 0.17+0.03*o, 0.07+0.15*o, 0.375, 0.0
		if S >= 13.0 {
			w, h, top, lip = 0.175, 0.10+0.12*o, 0.345, 0.40
		}
		u := (-top - q.y) / h
		if u > 0.0 && u < 1.0 && ax < w*sqrt(1.0-0.75*u*u) {
			if u < lip {
				return vec4(drkCol(), 1.0)
			}
			return vec4(0.95, 0.33, 0.29, 1.0)
		}
		return vec4(0.0)
	}
	my := 0.350
	if ax < 0.08 {
		my = 0.415
	}
	if ax < 0.155 && abs(q.y+my) < 0.038 {
		return vec4(drkCol(), 1.0)
	}
	return vec4(0.0)
}

// rimKeep 返回该处保留多少轮廓光：眼皮不要；正式配色只留头的外沿，脸中间的褶皱不发亮。
func rimKeep(id int, p vec3) float {
	if id == 3 {
		return 0.0
	}
	if id == 0 && RimL.z < 0.5 {
		h := HR * (p - HP)
		return smoothstep(0.72, 0.45, h.z)
	}
	return 1.0
}

`

// foxShaderSurface 是各变体共用的后半段：整体距离场、五官、肉垫与手臂毛色、光照与主循环。
const foxShaderSurface = foxShaderMainSDF + foxShaderFace + foxShaderArmCoat + foxShaderShadeSource

// FoxFull 返回整只毛绒狐狸（含身体与尾巴）的着色器源码。
func FoxFull() string {
	return foxShaderCommonDecl + foxShaderPoseSource + foxShaderFullExtraDecl + foxShaderCommonSDF + foxShaderFullBodySDF + foxShaderSurface
}

// FoxHead 返回只画头与双爪的着色器源码，身体在屏幕外时用它省开销。
func FoxHead() string {
	return foxShaderCommonDecl + foxShaderPoseSource + foxShaderHeadExtraDecl + foxShaderCommonSDF + foxShaderHeadBodySDF + foxShaderSurface
}

// FoxPixel 返回像素狐狸采样遍的着色器源码。
func FoxPixel() string {
	return foxShaderCommonDecl + foxShaderPoseSource + foxShaderPixExtraDecl + foxShaderCommonSDF + foxShaderFullBodySDF + foxShaderSurface
}
