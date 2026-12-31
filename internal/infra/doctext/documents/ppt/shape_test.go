package ppt

import (
	"encoding/xml"
	"math"
	"strings"
	"testing"

	"plume/internal/infra/doctext/documents/ooxml"
)

const pptNS = ` xmlns:p="p" xmlns:a="a"`

func parseShapes(body string) []pptShape {
	return parsePPTSlideXML([]byte(`<p:sld`+pptNS+`><p:cSld><p:spTree>`+body+`</p:spTree></p:cSld></p:sld>`), pptParseEnv{theme: ooxml.NewDefaultThemeColors()}).shapes
}

func renderShape(sh pptShape) string {
	return renderPPTShapeHTML(&ooxml.HTMLRenderState{}, &pptDeckContext{slideW: 1000, slideH: 1000}, &pptLayoutInfo{}, sh, false, false)
}

func shapeXML(xfrmAttrs, pos, geometry, fill string) string {
	return `<p:sp><p:spPr><a:xfrm` + xfrmAttrs + `>` + pos + `</a:xfrm>` + geometry + fill + `</p:spPr><p:txBody><a:p><a:r><a:t>字</a:t></a:r></a:p></p:txBody></p:sp>`
}

func TestGroupTurnMovesChildrenAroundGroupCenter(t *testing.T) {
	// 组的范围是 (0,0) 到 (400,200)，中心 (200,100)；图形在左上角，中心 (50,50)。
	group := func(attrs, childAttrs string) pptRect {
		child := shapeXML(childAttrs, `<a:off x="0" y="0"/><a:ext cx="100" cy="100"/>`, `<a:prstGeom prst="rect"/>`, "")
		shapes := parseShapes(`<p:grpSp><p:grpSpPr><a:xfrm` + attrs + `><a:off x="0" y="0"/><a:ext cx="400" cy="200"/><a:chOff x="0" y="0"/><a:chExt cx="400" cy="200"/></a:xfrm></p:grpSpPr>` + child + `</p:grpSp>`)
		if len(shapes) != 1 {
			t.Fatalf("组里应有 1 个图形：%v", shapes)
		}
		return shapes[0].rect
	}
	for _, tc := range []struct {
		name, group, child string
		cx, cy, rot        float64
		flipH, flipV       bool
	}{
		{"不转", "", "", 50, 50, 0, false, false},
		{"转 90 度", ` rot="5400000"`, "", 250, -50, 90, false, false},
		{"转 180 度", ` rot="10800000"`, "", 350, 150, 180, false, false},
		{"左右翻转", ` flipH="1"`, "", 350, 50, 0, true, false},
		{"翻转后图形自身的角度反向", ` flipH="1"`, ` rot="1800000"`, 350, 50, -30, true, false},
		{"上下翻转再转 90 度", ` flipV="1" rot="5400000"`, "", 150, -50, 90, false, true},
		{"两次翻转抵消", ` flipH="1"`, ` flipH="1"`, 350, 50, 0, false, false},
	} {
		r := group(tc.group, tc.child)
		if math.Abs(r.x+r.cx/2-tc.cx) > 0.01 || math.Abs(r.y+r.cy/2-tc.cy) > 0.01 || math.Abs(r.rotDeg-tc.rot) > 0.01 || r.flipH != tc.flipH || r.flipV != tc.flipV {
			t.Errorf("%s：中心应在 (%v,%v)、转 %v 度、翻转 %v/%v，得到 %+v", tc.name, tc.cx, tc.cy, tc.rot, tc.flipH, tc.flipV, r)
		}
	}
	html := renderShape(parseShapes(shapeXML(` flipH="1"`, `<a:off x="0" y="0"/><a:ext cx="100" cy="100"/>`, `<a:prstGeom prst="rightArrow"/>`, `<a:solidFill><a:srgbClr val="112233"/></a:solidFill>`))[0])
	if strings.Count(html, "scaleX(-1)") != 1 || !strings.Contains(html, `<svg class="slide-geom-svg" style="transform:scaleX(-1)"`) {
		t.Errorf("翻转只作用于轮廓，字不能镜像：%s", html)
	}
}

func TestCustomGeometryDrawsRealOutline(t *testing.T) {
	const pos = `<a:off x="0" y="0"/><a:ext cx="200" cy="100"/>`
	const fill = `<a:solidFill><a:srgbClr val="112233"/></a:solidFill>`
	render := func(paths string) string {
		return renderShape(parseShapes(shapeXML("", pos, `<a:custGeom><a:gdLst><a:gd name="x" fmla="val 1"/></a:gdLst><a:pathLst>`+paths+`</a:pathLst></a:custGeom>`, fill))[0])
	}
	html := render(`<a:path w="200" h="100"><a:moveTo><a:pt x="0" y="0"/></a:moveTo><a:lnTo><a:pt x="200" y="50"/></a:lnTo>` +
		`<a:cubicBezTo><a:pt x="100" y="100"/><a:pt x="50" y="100"/><a:pt x="0" y="50"/></a:cubicBezTo><a:quadBezTo><a:pt x="0" y="25"/><a:pt x="20" y="10"/></a:quadBezTo><a:close/></a:path>`)
	if !strings.Contains(html, `<path d="M0.00,0.00 L100.00,50.00 C50.00,100.00 25.00,100.00 0.00,50.00 Q0.00,25.00 10.00,10.00 Z" fill="#112233"`) || strings.Contains(html, "background:") {
		t.Errorf("应按路径画轮廓，不能有实心背景：%s", html)
	}
	// 没写画布大小时坐标就是形状尺寸；半圆从左端顺时针画到右端，写明不填充的路径不填。
	html = render(`<a:path fill="none"><a:moveTo><a:pt x="0" y="50"/></a:moveTo><a:arcTo wR="100" hR="50" stAng="10800000" swAng="10800000"/></a:path>`)
	if !strings.Contains(html, `d="M0.00,50.00 A50.00,50.00 0 0,1 50.00,0.00 A50.00,50.00 0 0,1 100.00,50.00" fill="none"`) {
		t.Errorf("弧线不对：%s", html)
	}
	// 坐标写成公式名的认不出：只描外框，字色也不能按深色底来配。
	html = render(`<a:path w="200" h="100"><a:moveTo><a:pt x="x" y="0"/></a:moveTo></a:path>`)
	if strings.Contains(html, "background:") || strings.Contains(html, "color:#F8FAFC") || !strings.Contains(html, "border:1.3px solid #112233") {
		t.Errorf("认不出的轮廓应只描外框：%s", html)
	}
}

func TestVectorShapeKeepsTranslucentGradient(t *testing.T) {
	gradient := func(pos, color string) string {
		return `<a:gs pos="` + pos + `"><a:srgbClr val="` + color + `"><a:alpha val="50000"/></a:srgbClr></a:gs>`
	}
	fill := `<a:gradFill><a:gsLst>` + gradient("0", "FF0000") + gradient("100000", "0000FF") + `</a:gsLst><a:lin ang="0"/></a:gradFill>`
	html := renderShape(parseShapes(shapeXML("", `<a:off x="0" y="0"/><a:ext cx="100" cy="100"/>`, `<a:prstGeom prst="diamond"/>`, fill))[0])
	for _, want := range []string{
		`x1="0.000" y1="0.500" x2="1.000" y2="0.500"`,
		`<stop offset="0.0%" stop-color="rgba(255,0,0,0.500)"/><stop offset="100.0%" stop-color="rgba(0,0,255,0.500)"/>`,
		`fill="url(#grad-`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("渐变图形缺少 %q：%s", want, html)
		}
	}
}

func TestTitleBoldFollowsMasterUnlessStated(t *testing.T) {
	const master = `<p:sldMaster` + pptNS + `><p:txStyles><p:titleStyle><a:lvl1pPr><a:defRPr sz="4400" b="1"/></a:lvl1pPr></p:titleStyle></p:txStyles></p:sldMaster>`
	title, _ := extractPPTMasterTextStyles([]byte(master), ooxml.NewDefaultThemeColors(), nil)
	for attrs, bold := range map[string]bool{``: true, ` sz="5400"`: true, ` sz="5400" b="0"`: false, ` b="0"`: false, ` b="1"`: true} {
		dec := xml.NewDecoder(strings.NewReader(`<a:r` + pptNS + `><a:rPr` + attrs + `/><a:t>标题</a:t></a:r>`))
		if _, err := dec.Token(); err != nil {
			t.Fatal(err)
		}
		html := formatSinglePPTRun(parseDrawingRun(dec, "r", pptParseEnv{}), 960, title, false)
		if strings.Contains(html, "<strong>") != bold {
			t.Errorf("属性 %q 时加粗应为 %v：%s", attrs, bold, html)
		}
	}
}

func TestSlideFormulaKeepsMeaning(t *testing.T) {
	const formula = `<m:oMath xmlns:m="m"><m:f><m:num><m:r><m:t>a</m:t></m:r></m:num><m:den><m:r><m:t>b</m:t></m:r></m:den></m:f><m:sSup><m:e><m:r><m:t>x</m:t></m:r></m:e><m:sup><m:r><m:t>2</m:t></m:r></m:sup></m:sSup></m:oMath>`
	shapes := parseShapes(`<p:sp><p:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="100" cy="100"/></a:xfrm></p:spPr><p:txBody><a:p><a:r><a:t>前</a:t></a:r>` + formula + `<a:r><a:t>后</a:t></a:r></a:p></p:txBody></p:sp>`)
	if html := renderShape(shapes[0]); !strings.Contains(html, ">前</span>") || !strings.Contains(html, ">(a/b)x^2</span>") || !strings.Contains(html, ">后</span>") {
		t.Errorf("公式应保留分数和平方，前后的字也不能丢：%s", html)
	}
}
