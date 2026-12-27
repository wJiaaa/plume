// shader.go 负责各渲染遍着色器的参数句柄绑定；着色器源码在子包 shaders。
package foxintro

import "github.com/egoist/mygo/ui/shader"

type foxUniformSet struct {
	hasPix    bool
	hasPixCut bool
	hasBody   bool

	canvasH shader.Uniform
	c       shader.Uniform
	warp    shader.Uniform
	s       shader.Uniform
	t       shader.Uniform
	fur     shader.Uniform
	pix     shader.Uniform
	pixCut  shader.Uniform
	hp      shader.Uniform
	hr      shader.Uniform
	gaze    shader.Uniform
	lid     shader.Uniform
	ear     shader.Uniform
	mouth   shader.Uniform
	snif    shader.Uniform
	pupil   shader.Uniform

	pp0  shader.Uniform
	pp1  shader.Uniform
	pr0  shader.Uniform
	pr1  shader.Uniform
	sh0  shader.Uniform
	sh1  shader.Uniform
	el0  shader.Uniform
	el1  shader.Uniform
	toe0 shader.Uniform
	toe1 shader.Uniform
	upA  shader.Uniform

	armShape shader.Uniform
	pawScale shader.Uniform

	keyD shader.Uniform
	keyC shader.Uniform
	rimC shader.Uniform
	rimL shader.Uniform
	ambU shader.Uniform
	ambD shader.Uniform
	upC  shader.Uniform
	up   shader.Uniform

	body shader.Uniform
	bp   shader.Uniform
	br   shader.Uniform
	tail shader.Uniform
	leg  shader.Uniform

	earM0   shader.Uniform
	earM1   shader.Uniform
	earC0   shader.Uniform
	earC1   shader.Uniform
	armPA0  shader.Uniform
	armPA1  shader.Uniform
	armA0   shader.Uniform
	armA1   shader.Uniform
	armB0   shader.Uniform
	armB1   shader.Uniform
	armK0   shader.Uniform
	armK1   shader.Uniform
	armSeg0 shader.Uniform
	armSeg1 shader.Uniform
	lidCZ   shader.Uniform
	lipWVal shader.Uniform
	legCS   shader.Uniform
	tongueY shader.Uniform
}

func foxUniformHandles() *foxUniformSet {
	v := mustShaders().fox
	if err := v.compile(); err != nil {
		panic(err)
	}
	return &v.u
}

func foxHeadUniformHandles() *foxUniformSet {
	return &mustShaders().foxHeadU
}

func bindUniformSet(s *shader.Shader, hasPix, hasPixCut, hasBody bool) foxUniformSet {
	u := foxUniformSet{
		hasPix:    hasPix,
		hasPixCut: hasPixCut,
		hasBody:   hasBody,
		canvasH:   s.Uniform("CanvasH"),
		c:         s.Uniform("C"),
		warp:      s.Uniform("Warp"),
		s:         s.Uniform("S"),
		t:         s.Uniform("T"),
		fur:       s.Uniform("Fur"),
		hp:        s.Uniform("HP"),
		hr:        s.Uniform("HR"),
		gaze:      s.Uniform("Gaze"),
		lid:       s.Uniform("Lid"),
		ear:       s.Uniform("Ear"),
		mouth:     s.Uniform("Mouth"),
		snif:      s.Uniform("Snif"),
		pupil:     s.Uniform("Pupil"),

		pp0:  s.Uniform("PP0"),
		pp1:  s.Uniform("PP1"),
		pr0:  s.Uniform("PR0"),
		pr1:  s.Uniform("PR1"),
		sh0:  s.Uniform("Sh0"),
		sh1:  s.Uniform("Sh1"),
		el0:  s.Uniform("El0"),
		el1:  s.Uniform("El1"),
		toe0: s.Uniform("Toe0"),
		toe1: s.Uniform("Toe1"),
		upA:  s.Uniform("UpA"),

		armShape: s.Uniform("ArmShape"),
		pawScale: s.Uniform("PawScale"),

		keyD: s.Uniform("KeyD"),
		keyC: s.Uniform("KeyC"),
		rimC: s.Uniform("RimC"),
		rimL: s.Uniform("RimL"),
		ambU: s.Uniform("AmbU"),
		ambD: s.Uniform("AmbD"),
		upC:  s.Uniform("UpC"),
		up:   s.Uniform("Up"),

		earM0:   s.Uniform("EarM0"),
		earM1:   s.Uniform("EarM1"),
		earC0:   s.Uniform("EarC0"),
		earC1:   s.Uniform("EarC1"),
		armPA0:  s.Uniform("ArmPA0"),
		armPA1:  s.Uniform("ArmPA1"),
		armA0:   s.Uniform("ArmA0"),
		armA1:   s.Uniform("ArmA1"),
		armB0:   s.Uniform("ArmB0"),
		armB1:   s.Uniform("ArmB1"),
		armK0:   s.Uniform("ArmK0"),
		armK1:   s.Uniform("ArmK1"),
		armSeg0: s.Uniform("ArmSeg0"),
		armSeg1: s.Uniform("ArmSeg1"),
		lidCZ:   s.Uniform("LidCZ"),
		lipWVal: s.Uniform("LipWVal"),
		tongueY: s.Uniform("TongueY"),
	}
	if hasPix {
		u.pix = s.Uniform("Pix")
	}
	if hasPixCut {
		u.pixCut = s.Uniform("PixCut")
	}
	if hasBody {
		u.body = s.Uniform("Body")
		u.bp = s.Uniform("BP")
		u.br = s.Uniform("BR")
		u.tail = s.Uniform("Tail")
		u.leg = s.Uniform("Leg")
		u.legCS = s.Uniform("LegCS")
	}
	return u
}

type compBgGlUniformSet struct {
	mode    shader.Uniform
	dstSize shader.Uniform
	res     shader.Uniform
	rad     shader.Uniform
	time    shader.Uniform
	sw      shader.Uniform
	style   shader.Uniform
	glow    shader.Uniform
	arc     shader.Uniform
	arcB    shader.Uniform
}

type compScUniformSet struct {
	res        shader.Uniform
	scale      shader.Uniform
	win        shader.Uniform
	rad        shader.Uniform
	winA       shader.Uniform
	bow        shader.Uniform
	bowC       shader.Uniform
	grid       shader.Uniform
	pixOn      shader.Uniform
	rip0       shader.Uniform
	rip1       shader.Uniform
	rip2       shader.Uniform
	rev        shader.Uniform
	blank      shader.Uniform
	seam       shader.Uniform
	bgRect     shader.Uniform
	glRect     shader.Uniform
	hasUI      shader.Uniform
	winStyle   shader.Uniform
	shadowA    shader.Uniform
	contentA   shader.Uniform
	layoutNorm shader.Uniform
	maskRect   shader.Uniform
	feather    shader.Uniform
	paint      shader.Uniform
	featherTex shader.Uniform
	trafficA   shader.Uniform
	trafficB   shader.Uniform
	foxBox     shader.Uniform
	pxBox      shader.Uniform
	jelly      shader.Uniform
	jellyTop   shader.Uniform
}

type ptUniformSet struct {
	res shader.Uniform
	win shader.Uniform
}

type blurUniformSet struct {
	pxl   shader.Uniform
	th    shader.Uniform
	hasPt shader.Uniform
}

type finUniformSet struct {
	bloom     shader.Uniform
	dimA      shader.Uniform
	veil      shader.Uniform
	cutoutWin shader.Uniform
	flat      shader.Uniform
	feather   shader.Uniform
	paintOn   shader.Uniform
	uiMatch   shader.Uniform
	winStyle  shader.Uniform
	rad       shader.Uniform
	time      shader.Uniform
	res       shader.Uniform
	win       shader.Uniform
	winA      shader.Uniform
	trafficA  shader.Uniform
	trafficB  shader.Uniform
	hasPt     shader.Uniform
}

func bindCompBgGlUniforms(s *shader.Shader) compBgGlUniformSet {
	return compBgGlUniformSet{
		mode:    s.Uniform("Mode"),
		dstSize: s.Uniform("DstSize"),
		res:     s.Uniform("Res"),
		rad:     s.Uniform("Rad"),
		time:    s.Uniform("Time"),
		sw:      s.Uniform("Sw"),
		style:   s.Uniform("Style"),
		glow:    s.Uniform("Glow"),
		arc:     s.Uniform("Arc"),
		arcB:    s.Uniform("ArcB"),
	}
}

func bindCompScUniforms(s *shader.Shader) compScUniformSet {
	return compScUniformSet{
		res:        s.Uniform("Res"),
		scale:      s.Uniform("Scale"),
		win:        s.Uniform("Win"),
		rad:        s.Uniform("Rad"),
		winA:       s.Uniform("WinA"),
		bow:        s.Uniform("Bow"),
		bowC:       s.Uniform("BowC"),
		grid:       s.Uniform("Grid"),
		pixOn:      s.Uniform("PixOn"),
		rip0:       s.Uniform("Rip0"),
		rip1:       s.Uniform("Rip1"),
		rip2:       s.Uniform("Rip2"),
		rev:        s.Uniform("Rev"),
		blank:      s.Uniform("Blank"),
		seam:       s.Uniform("Seam"),
		bgRect:     s.Uniform("BgRect"),
		glRect:     s.Uniform("GlRect"),
		hasUI:      s.Uniform("HasUI"),
		winStyle:   s.Uniform("WinStyle"),
		jelly:      s.Uniform("Jelly"),
		jellyTop:   s.Uniform("JellyTop"),
		shadowA:    s.Uniform("ShadowA"),
		contentA:   s.Uniform("ContentA"),
		layoutNorm: s.Uniform("LayoutNorm"),
		maskRect:   s.Uniform("MaskRect"),
		feather:    s.Uniform("Feather"),
		paint:      s.Uniform("Paint"),
		featherTex: s.Uniform("FeatherTex"),
		trafficA:   s.Uniform("TrafficA"),
		trafficB:   s.Uniform("TrafficB"),
		foxBox:     s.Uniform("FoxBox"),
		pxBox:      s.Uniform("PxBox"),
	}
}

func bindPtUniforms(s *shader.Shader) ptUniformSet {
	return ptUniformSet{
		res: s.Uniform("Res"),
		win: s.Uniform("Win"),
	}
}

func bindBlurUniforms(s *shader.Shader) blurUniformSet {
	return blurUniformSet{
		pxl:   s.Uniform("Pxl"),
		th:    s.Uniform("Th"),
		hasPt: s.Uniform("HasPt"),
	}
}

func bindFinUniforms(s *shader.Shader) finUniformSet {
	return finUniformSet{
		bloom:     s.Uniform("Bloom"),
		dimA:      s.Uniform("DimA"),
		veil:      s.Uniform("Veil"),
		cutoutWin: s.Uniform("CutoutWin"),
		flat:      s.Uniform("Flat"),
		feather:   s.Uniform("Feather"),
		paintOn:   s.Uniform("PaintOn"),
		uiMatch:   s.Uniform("UIMatch"),
		winStyle:  s.Uniform("WinStyle"),
		rad:       s.Uniform("Rad"),
		time:      s.Uniform("Time"),
		res:       s.Uniform("Res"),
		win:       s.Uniform("Win"),
		winA:      s.Uniform("WinA"),
		trafficA:  s.Uniform("TrafficA"),
		trafficB:  s.Uniform("TrafficB"),
		hasPt:     s.Uniform("HasPt"),
	}
}

func getCompBgGlHandles() *compBgGlUniformSet { return &mustShaders().compBgGlU }

func getCompScHandles() *compScUniformSet { return &mustShaders().compScU }

func getPtHandles() *ptUniformSet { return &mustShaders().ptU }

func getBlurHandles() *blurUniformSet { return &mustShaders().blurU }

func getFinHandles() *finUniformSet { return &mustShaders().finU }
