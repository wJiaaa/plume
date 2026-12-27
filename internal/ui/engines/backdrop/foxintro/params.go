package foxintro

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// Params 描述毛绒狐狸单次渲染遍所需的全部画布尺寸、裁剪框与着色器参数。
// 坐标字段 C 与 Box 均遵循样片 WebGL 左下角像素坐标系，渲染时自动换算到 MyGo 坐标系。
type Params struct {
	CanvasW int
	CanvasH int
	Box     [4]float32

	C     [2]float32
	S     float32
	T     float32
	Fur   float32
	Pix   float32
	HP    [3]float32
	HR    [9]float32
	Gaze  [2]float32
	Lid   [4]float32
	Ear   [4]float32
	Mouth [4]float32
	Snif  float32
	Pupil float32

	PP  [2][3]float32
	PR  [2][9]float32
	Sh  [2][3]float32
	El  [2][3]float32
	Toe [2][3]float32
	UpA [2]float32
	// ArmShape 依次是手腕半径、肩部半径、肩与身体的融合宽度、肩部毛长比例；全零表示沿用样片的粗细。
	ArmShape [4]float32
	// PawScale 是爪子大小；零表示沿用样片的大小。
	PawScale float32

	KeyD [3]float32
	KeyC [3]float32
	RimC [3]float32
	RimL [3]float32
	AmbU [3]float32
	AmbD [3]float32
	UpC  [3]float32
	Up   float32

	Body float32
	BP   [3]float32
	BR   [9]float32
	Tail [3]float32
	Leg  [4]float32
	// Warp 是整只狐狸在画面内倾斜与拉伸的逆矩阵减单位阵，零值表示不变形。
	Warp [4]float32
}

// FrameRecord 对应样片标准答案 uniforms.jsonl 中的单时刻记录。
type FrameRecord struct {
	Time   float64
	HasFox bool
	Fox    Params
	HasPx  bool
	Px     Params
}

// Scale 返回按比例缩放画布尺寸、投影中心、像素缩放与绘制框后的参数副本。
func (p Params) Scale(factor float32) Params {
	if factor <= 0 {
		return p
	}
	out := p
	out.CanvasW = int(math.Round(float64(p.CanvasW) * float64(factor)))
	out.CanvasH = int(math.Round(float64(p.CanvasH) * float64(factor)))
	out.C = [2]float32{p.C[0] * factor, p.C[1] * factor}
	out.S = p.S * factor
	out.Box = [4]float32{
		p.Box[0] * factor,
		p.Box[1] * factor,
		p.Box[2] * factor,
		p.Box[3] * factor,
	}
	return out
}

// BoxRect 将左下角像素坐标的 Box 转换为 MyGo 左上角坐标矩形，并裁剪至画布边界内。
// 若画布尺寸或框体无效，返回空矩形。
func (p Params) BoxRect() ui.Rect {
	if p.CanvasW <= 0 || p.CanvasH <= 0 {
		return ui.Rect{}
	}
	cw := float32(p.CanvasW)
	ch := float32(p.CanvasH)
	x0 := clampF32(p.Box[0], 0, cw)
	x1 := clampF32(p.Box[2], 0, cw)
	y0 := clampF32(p.Box[1], 0, ch)
	y1 := clampF32(p.Box[3], 0, ch)
	if x1 <= x0 || y1 <= y0 {
		return ui.Rect{}
	}
	return ui.Rect{
		X: x0,
		Y: ch - y1,
		W: x1 - x0,
		H: y1 - y0,
	}
}

// ApplyToValues 将全部参数写入预分配的 shader.Values，供每帧零分配复用。
func (p Params) ApplyToValues(v *shader.Values) {
	if v == nil {
		return
	}
	p.applyToUniformSet(v, foxUniformHandles())
}

func (p Params) applyToUniformSet(v *shader.Values, u *foxUniformSet) {
	v.Float(u.canvasH, float32(p.CanvasH))
	v.Vec2(u.c, p.C[0], p.C[1])
	v.Vec4(u.warp, p.Warp[0], p.Warp[1], p.Warp[2], p.Warp[3])
	v.Float(u.s, p.S)
	v.Float(u.t, p.T)
	v.Float(u.fur, p.Fur)
	v.Vec3(u.hp, p.HP[0], p.HP[1], p.HP[2])
	v.Floats(u.hr, p.HR[:]...)
	v.Vec2(u.gaze, p.Gaze[0], p.Gaze[1])
	v.Vec4(u.lid, p.Lid[0], p.Lid[1], p.Lid[2], p.Lid[3])
	v.Vec4(u.ear, p.Ear[0], p.Ear[1], p.Ear[2], p.Ear[3])
	v.Vec4(u.mouth, p.Mouth[0], p.Mouth[1], p.Mouth[2], p.Mouth[3])
	v.Float(u.snif, p.Snif)
	v.Float(u.pupil, p.Pupil)

	v.Vec3(u.pp0, p.PP[0][0], p.PP[0][1], p.PP[0][2])
	v.Vec3(u.pp1, p.PP[1][0], p.PP[1][1], p.PP[1][2])
	v.Floats(u.pr0, p.PR[0][:]...)
	v.Floats(u.pr1, p.PR[1][:]...)
	v.Vec3(u.sh0, p.Sh[0][0], p.Sh[0][1], p.Sh[0][2])
	v.Vec3(u.sh1, p.Sh[1][0], p.Sh[1][1], p.Sh[1][2])
	v.Vec3(u.el0, p.El[0][0], p.El[0][1], p.El[0][2])
	v.Vec3(u.el1, p.El[1][0], p.El[1][1], p.El[1][2])
	v.Vec3(u.toe0, p.Toe[0][0], p.Toe[0][1], p.Toe[0][2])
	v.Vec3(u.toe1, p.Toe[1][0], p.Toe[1][1], p.Toe[1][2])
	v.Vec2(u.upA, p.UpA[0], p.UpA[1])
	arm := p.ArmShape
	if arm == ([4]float32{}) {
		arm = armShapeSample
	}
	v.Vec4(u.armShape, arm[0], arm[1], arm[2], arm[3])
	paw := p.PawScale
	if paw == 0 {
		paw = pawScaleSample
	}
	v.Float(u.pawScale, paw)

	v.Vec3(u.keyD, p.KeyD[0], p.KeyD[1], p.KeyD[2])
	v.Vec3(u.keyC, p.KeyC[0], p.KeyC[1], p.KeyC[2])
	v.Vec3(u.rimC, p.RimC[0], p.RimC[1], p.RimC[2])
	v.Vec3(u.rimL, p.RimL[0], p.RimL[1], p.RimL[2])
	v.Vec3(u.ambU, p.AmbU[0], p.AmbU[1], p.AmbU[2])
	v.Vec3(u.ambD, p.AmbD[0], p.AmbD[1], p.AmbD[2])
	v.Vec3(u.upC, p.UpC[0], p.UpC[1], p.UpC[2])
	v.Float(u.up, p.Up)

	// 每帧预计算几何常量，避免 GPU 步进循环中重复三角函数、矩阵转置和贝塞尔系数求值。
	pre := computePrecomp(p)
	v.Floats(u.earM0, pre.earM[0][:]...)
	v.Floats(u.earM1, pre.earM[1][:]...)
	v.Vec3(u.earC0, pre.earC[0][0], pre.earC[0][1], pre.earC[0][2])
	v.Vec3(u.earC1, pre.earC[1][0], pre.earC[1][1], pre.earC[1][2])

	a0 := pre.arm[0]
	a1 := pre.arm[1]
	v.Vec3(u.armPA0, a0.pa[0], a0.pa[1], a0.pa[2])
	v.Vec3(u.armPA1, a1.pa[0], a1.pa[1], a1.pa[2])
	v.Vec3(u.armA0, a0.a[0], a0.a[1], a0.a[2])
	v.Vec3(u.armA1, a1.a[0], a1.a[1], a1.a[2])
	v.Vec3(u.armB0, a0.b[0], a0.b[1], a0.b[2])
	v.Vec3(u.armB1, a1.b[0], a1.b[1], a1.b[2])
	v.Vec3(u.armK0, a0.k[0], a0.k[1], a0.k[2])
	v.Vec3(u.armK1, a1.k[0], a1.k[1], a1.k[2])
	v.Vec4(u.armSeg0, a0.seg[0], a0.seg[1], a0.seg[2], a0.seg[3])
	v.Vec4(u.armSeg1, a1.seg[0], a1.seg[1], a1.seg[2], a1.seg[3])

	v.Vec2(u.lidCZ, 1-smoothstepF32(0, 0.5, p.Lid[0]), 1-smoothstepF32(0, 0.5, p.Lid[1]))
	lipW := 0.165 + 0.040*p.Mouth[0] + 0.016*(p.Mouth[1]-1.0)
	v.Float(u.lipWVal, lipW)
	lipAtW := float32(-0.352 + (0.012 + 0.030*float64(p.Mouth[1])*(1.0+0.9*float64(p.Mouth[2]))) + 0.010*float64(p.Mouth[0]))
	v.Float(u.tongueY, lipAtW-0.012-0.175*p.Mouth[0]+0.040)

	if u.hasPix {
		v.Float(u.pix, p.Pix)
	}
	if u.hasPixCut {
		cut := float32(0.35)
		if p.Pix > 1.5 {
			cut = 0.68
		}
		v.Float(u.pixCut, cut)
	}
	if u.hasBody {
		v.Float(u.body, p.Body)
		v.Vec3(u.bp, p.BP[0], p.BP[1], p.BP[2])
		v.Floats(u.br, p.BR[:]...)
		v.Vec3(u.tail, p.Tail[0], p.Tail[1], p.Tail[2])
		v.Vec4(u.leg, p.Leg[0], p.Leg[1], p.Leg[2], p.Leg[3])
		v.Vec4(u.legCS,
			float32(math.Cos(float64(p.Leg[0]))),
			float32(math.Sin(float64(p.Leg[0]))),
			float32(math.Cos(float64(p.Leg[2]))),
			float32(math.Sin(float64(p.Leg[2]))),
		)
	}
}

func buildEarMat(s, ex, ey float64) [9]float32 {
	c1, s1 := math.Cos(-0.40-ex), math.Sin(-0.40-ex)
	c2, s2 := math.Cos(0.06+ey), math.Sin(0.06+ey)
	const c3, s3 = 0.9872272833756269, -0.15931820661424598
	transform := func(x, y, z float64) [3]float32 {
		x *= s
		x, y = c1*x+s1*y, -s1*x+c1*y
		y, z = c2*y+s2*z, -s2*y+c2*z
		x, z = c3*x+s3*z, -s3*x+c3*z
		return [3]float32{float32(x), float32(y), float32(z)}
	}
	col0 := transform(1, 0, 0)
	col1 := transform(0, 1, 0)
	col2 := transform(0, 0, 1)
	return [9]float32{
		col0[0], col0[1], col0[2],
		col1[0], col1[1], col1[2],
		col2[0], col2[1], col2[2],
	}
}

func earWorldCenter(hp [3]float32, hr [9]float32, s float32, earM [9]float32) [3]float32 {
	// earM 为正交矩阵，局部中心 (0, 0.42, 0) 映射回头部空间的偏移为 0.42 * row1(earM)。
	hx := 0.56*s + 0.42*earM[1]
	hy := 0.52 + 0.42*earM[4]
	hz := -0.02 + 0.42*earM[7]
	return [3]float32{
		hp[0] + hr[0]*hx + hr[1]*hy + hr[2]*hz,
		hp[1] + hr[3]*hx + hr[4]*hy + hr[5]*hz,
		hp[2] + hr[6]*hx + hr[7]*hy + hr[8]*hz,
	}
}

type precomputedArm struct {
	pa, a, b, k [3]float32
	seg         [4]float32
}

type foxPrecomp struct {
	earM  [2][9]float32
	earC  [2][3]float32
	arm   [2]precomputedArm
	armPA [2][3]float32
}

func computePrecomp(p Params) foxPrecomp {
	var out foxPrecomp
	out.earM[0] = buildEarMat(-1, float64(p.Ear[0]), float64(p.Ear[1]))
	out.earM[1] = buildEarMat(1, float64(p.Ear[2]), float64(p.Ear[3]))
	out.earC[0] = earWorldCenter(p.HP, p.HR, -1, out.earM[0])
	out.earC[1] = earWorldCenter(p.HP, p.HR, 1, out.earM[1])
	out.arm[0] = precomputeArm(p.PP[0], p.PR[0], p.El[0], p.Sh[0])
	out.arm[1] = precomputeArm(p.PP[1], p.PR[1], p.El[1], p.Sh[1])
	out.armPA[0] = out.arm[0].pa
	out.armPA[1] = out.arm[1].pa
	return out
}

func precomputeArm(pp [3]float32, pr [9]float32, el, sh [3]float32) precomputedArm {
	var out precomputedArm
	out.pa = [3]float32{
		pp[0] - (pr[1]*0.06 + pr[2]*0.02),
		pp[1] - (pr[4]*0.06 + pr[5]*0.02),
		pp[2] - (pr[7]*0.06 + pr[8]*0.02),
	}
	out.a = [3]float32{el[0] - out.pa[0], el[1] - out.pa[1], el[2] - out.pa[2]}
	out.b = [3]float32{out.pa[0] - 2*el[0] + sh[0], out.pa[1] - 2*el[1] + sh[1], out.pa[2] - 2*el[2] + sh[2]}
	bb := float64(out.b[0])*float64(out.b[0]) + float64(out.b[1])*float64(out.b[1]) + float64(out.b[2])*float64(out.b[2])
	var kk float64
	if bb > 1e-12 {
		kk = 1.0 / bb
	}
	ab := float64(out.a[0])*float64(out.b[0]) + float64(out.a[1])*float64(out.b[1]) + float64(out.a[2])*float64(out.b[2])
	aa := float64(out.a[0])*float64(out.a[0]) + float64(out.a[1])*float64(out.a[1]) + float64(out.a[2])*float64(out.a[2])
	out.k = [3]float32{float32(kk), float32(kk * ab), float32(2.0 * aa)}

	dx, dy, dz := sh[0]-pp[0], sh[1]-pp[1], sh[2]-pp[2]
	ss := float64(dx)*float64(dx) + float64(dy)*float64(dy) + float64(dz)*float64(dz)
	var invSS float32
	if ss > 1e-12 {
		invSS = float32(1.0 / ss)
	}
	out.seg = [4]float32{dx, dy, dz, invSS}
	return out
}

func smoothstepF32(e0, e1, x float32) float32 {
	t := clampF32((x-e0)/(e1-e0), 0, 1)
	return t * t * (3 - 2*t)
}

// DecodeHDRChannel 将 8-bit 平方根压缩编码值还原为 [0, 4] 线性 HDR 辐射值。
func DecodeHDRChannel(v uint8) float32 {
	x := float32(v) / 255.0
	return x * x * 4.0
}

// DecodeHDR 将 8-bit 编码的 RGB 字节还原为线性 HDR 三通道辐射值。
func DecodeHDR(r, g, b uint8) [3]float32 {
	return [3]float32{
		DecodeHDRChannel(r),
		DecodeHDRChannel(g),
		DecodeHDRChannel(b),
	}
}

// ToneMap 按样片 fin.glsl 的 tm() 公式对线性 HDR 颜色做柔和高光压缩。
func ToneMap(c [3]float32) [3]float32 {
	k := max(c[0], max(c[1], c[2]))
	const s = float32(0.76)
	if k < s {
		return c
	}
	const d = 1.0 - s
	n := 1.0 - d*d/(k+d-s)
	scale := n / k
	r, g, b := c[0]*scale, c[1]*scale, c[2]*scale
	desat := 1.0 - 1.0/(0.15*(k-n)+1.0)
	return [3]float32{
		r + (n-r)*desat,
		g + (n-g)*desat,
		b + (n-b)*desat,
	}
}

// ToneMapSRGB 将 8-bit 编码的狐狸渲染像素还原线性 HDR，再执行 tm() 色调映射与 1/2.2 伽马。
func ToneMapSRGB(r, g, b uint8) [3]uint8 {
	mapped := ToneMap(DecodeHDR(r, g, b))
	return [3]uint8{
		gammaToByte(mapped[0]),
		gammaToByte(mapped[1]),
		gammaToByte(mapped[2]),
	}
}

func gammaToByte(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	g := math.Pow(float64(v), 1.0/2.2)
	n := int(math.Round(g * 255.0))
	if n < 0 {
		return 0
	}
	if n > 255 {
		return 255
	}
	return uint8(n)
}

type rawJSONLLine struct {
	T      float64       `json:"t"`
	Passes []rawJSONPass `json:"passes"`
}

type rawJSONPass struct {
	Pass string          `json:"pass"`
	To   string          `json:"to"`
	Size []int           `json:"size"`
	Box  []float32       `json:"box"`
	U    rawJSONUniforms `json:"u"`
}

type rawJSONUniforms struct {
	UC     []float32 `json:"uC"`
	US     float32   `json:"uS"`
	UT     float32   `json:"uT"`
	UFur   float32   `json:"uFur"`
	UPix   float32   `json:"uPix"`
	UHP    []float32 `json:"uHP"`
	UHR    []float32 `json:"uHR"`
	UGaze  []float32 `json:"uGaze"`
	ULid   []float32 `json:"uLid"`
	UEar   []float32 `json:"uEar"`
	UMouth []float32 `json:"uMouth"`
	USnif  float32   `json:"uSnif"`
	UPP    []float32 `json:"uPP"`
	UPR    []float32 `json:"uPR"`
	USh    []float32 `json:"uSh"`
	UEl    []float32 `json:"uEl"`
	UToe   []float32 `json:"uToe"`
	UUpA   []float32 `json:"uUpA"`
	UKeyD  []float32 `json:"uKeyD"`
	UKeyC  []float32 `json:"uKeyC"`
	URimC  []float32 `json:"uRimC"`
	URimL  []float32 `json:"uRimL"`
	UAmbU  []float32 `json:"uAmbU"`
	UAmbD  []float32 `json:"uAmbD"`
	UUpC   []float32 `json:"uUpC"`
	UUp    float32   `json:"uUp"`
	UBody  float32   `json:"uBody"`
	UBP    []float32 `json:"uBP"`
	UBR    []float32 `json:"uBR"`
	UTail  []float32 `json:"uTail"`
	ULeg   []float32 `json:"uLeg"`
}

// ParseUniformsLine 解析 uniforms.jsonl 中的单行 JSON，提取 fox 与 px 两个狐狸渲染遍参数。
func ParseUniformsLine(line []byte) (FrameRecord, error) {
	var raw rawJSONLLine
	if err := json.Unmarshal(line, &raw); err != nil {
		return FrameRecord{}, fmt.Errorf("foxintro: parse uniforms line: %w", err)
	}
	rec := FrameRecord{Time: raw.T}
	for _, pass := range raw.Passes {
		if pass.Pass != "fox" {
			continue
		}
		p := pass.toParams()
		switch pass.To {
		case "fox":
			rec.HasFox = true
			rec.Fox = p
		case "px":
			rec.HasPx = true
			rec.Px = p
		}
	}
	return rec, nil
}

// LoadUniformsJSONL 按行解析 uniforms.jsonl 流，返回全部时刻的狐狸参数记录。
func LoadUniformsJSONL(r io.Reader) ([]FrameRecord, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var out []FrameRecord
	lineNo := 0
	for sc.Scan() {
		lineNo++
		b := sc.Bytes()
		if len(b) == 0 {
			continue
		}
		rec, err := ParseUniformsLine(b)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNo, err)
		}
		out = append(out, rec)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("foxintro: scan uniforms jsonl: %w", err)
	}
	return out, nil
}

func (r rawJSONPass) toParams() Params {
	var p Params
	if len(r.Size) >= 2 {
		p.CanvasW = r.Size[0]
		p.CanvasH = r.Size[1]
	}
	copy4(&p.Box, r.Box)
	u := r.U
	copy2(&p.C, u.UC)
	p.S = u.US
	p.T = u.UT
	p.Fur = u.UFur
	p.Pix = u.UPix
	copy3(&p.HP, u.UHP)
	copy9(&p.HR, u.UHR)
	copy2(&p.Gaze, u.UGaze)
	copy4(&p.Lid, u.ULid)
	copy4(&p.Ear, u.UEar)
	copy4(&p.Mouth, u.UMouth)
	p.Snif = u.USnif

	copy2x3(&p.PP, u.UPP)
	copy2x9(&p.PR, u.UPR)
	copy2x3(&p.Sh, u.USh)
	copy2x3(&p.El, u.UEl)
	copy2x3(&p.Toe, u.UToe)
	copy2(&p.UpA, u.UUpA)

	copy3(&p.KeyD, u.UKeyD)
	copy3(&p.KeyC, u.UKeyC)
	copy3(&p.RimC, u.URimC)
	copy3(&p.RimL, u.URimL)
	copy3(&p.AmbU, u.UAmbU)
	copy3(&p.AmbD, u.UAmbD)
	copy3(&p.UpC, u.UUpC)
	p.Up = u.UUp

	p.Body = u.UBody
	copy3(&p.BP, u.UBP)
	copy9(&p.BR, u.UBR)
	copy3(&p.Tail, u.UTail)
	copy4(&p.Leg, u.ULeg)
	return p
}

func copy2(dst *[2]float32, src []float32) { copy(dst[:], src) }
func copy3(dst *[3]float32, src []float32) { copy(dst[:], src) }
func copy4(dst *[4]float32, src []float32) { copy(dst[:], src) }
func copy9(dst *[9]float32, src []float32) { copy(dst[:], src) }

func copy2x3(dst *[2][3]float32, src []float32) {
	if len(src) >= 3 {
		copy(dst[0][:], src[0:3])
	}
	if len(src) >= 6 {
		copy(dst[1][:], src[3:6])
	}
}

func copy2x9(dst *[2][9]float32, src []float32) {
	if len(src) >= 9 {
		copy(dst[0][:], src[0:9])
	}
	if len(src) >= 18 {
		copy(dst[1][:], src[9:18])
	}
}

func clampF32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
