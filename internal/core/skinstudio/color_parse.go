// color_parse.go 将安全 CSS 颜色表达式（hex/rgb/hsl/oklab/oklch/var/color-mix）求值为 sRGB RGBA，
// 并实现 OKLCH 色调推导（对齐 tone.ts）与 12 色+tokens 的完整语义色板求值。
package skinstudio

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// RGBA 是零 UI 依赖的规范 sRGB 颜色值（通道范围 0..255，Alpha 0..1）。
type RGBA struct {
	R uint8
	G uint8
	B uint8
	A float32
}

// OKLCHToHex 将 OKLCH(l, c, h) 转换为 sRGB 大写 #RRGGBB（超出色域通道截断到 [0,1]）。
func OKLCHToHex(l, c, h float64) string {
	col := oklchToRGBA(l, c, h, 1)
	return fmt.Sprintf("#%02X%02X%02X", col.R, col.G, col.B)
}

func oklchToRGBA(l, c, h, alpha float64) RGBA {
	angle := h * math.Pi / 180.0
	return oklabToRGBA(l, c*math.Cos(angle), c*math.Sin(angle), alpha)
}

func oklabToRGBA(l, a, b, alpha float64) RGBA {
	L := math.Pow(l+0.3963377774*a+0.2158037573*b, 3)
	M := math.Pow(l-0.1055613458*a-0.0638541728*b, 3)
	S := math.Pow(l-0.0894841775*a-1.291485548*b, 3)

	linR := 4.0767416621*L - 3.3077115913*M + 0.2309699292*S
	linG := -1.2684380046*L + 2.6097574011*M - 0.3413193965*S
	linB := -0.0041960863*L - 0.7034186147*M + 1.707614701*S

	return RGBA{
		R: linearToSRGBByte(linR),
		G: linearToSRGBByte(linG),
		B: linearToSRGBByte(linB),
		A: clampAlpha(alpha),
	}
}

func linearToSRGBByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	var enc float64
	if v <= 0.0031308 {
		enc = 12.92 * v
	} else {
		enc = 1.055*math.Pow(v, 1.0/2.4) - 0.055
	}
	if enc >= 1 {
		return 255
	}
	if enc <= 0 {
		return 0
	}
	return uint8(math.Round(enc * 255.0))
}

func clampAlpha(a float64) float32 {
	if a <= 0 {
		return 0
	}
	if a >= 1 {
		return 1
	}
	return float32(a)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// ParseCSSColor 求值单个安全 CSS 颜色表达式；resolver 用于解析 var(--plume-*) 引用。
func ParseCSSColor(raw string, resolver func(token string) (RGBA, bool)) (RGBA, bool) {
	return parseCSSColorDepth(raw, resolver, 0)
}

func parseCSSColorDepth(raw string, resolver func(token string) (RGBA, bool), depth int) (RGBA, bool) {
	if depth > 6 {
		return RGBA{}, false
	}
	value := strings.TrimSpace(raw)
	if value == "" {
		return RGBA{}, false
	}
	lower := strings.ToLower(value)
	if lower == "transparent" {
		return RGBA{0, 0, 0, 0}, true
	}
	if lower == "currentcolor" {
		if resolver != nil {
			if c, ok := resolver("fg"); ok {
				return c, true
			}
		}
		return RGBA{}, false
	}
	if value[0] == '#' {
		return parseHexAny(value)
	}
	if m := reVarColor.FindStringSubmatch(value); m != nil {
		if resolver == nil {
			return RGBA{}, false
		}
		return resolver(m[1])
	}
	if strings.HasPrefix(lower, "color-mix(") && strings.HasSuffix(value, ")") {
		return evalColorMix(value[len("color-mix("):len(value)-1], resolver, depth+1)
	}
	m := reColorFn.FindStringSubmatch(value)
	if m == nil {
		return RGBA{}, false
	}
	fn := strings.ToLower(m[1])
	body := strings.TrimSpace(m[2])
	switch fn {
	case "rgb", "rgba":
		return evalRGBFunc(body)
	case "hsl", "hsla":
		return evalHSLFunc(body)
	case "oklch":
		return evalOKLCHFunc(body)
	case "oklab":
		return evalOKLabFunc(body)
	default:
		return RGBA{}, false
	}
}

func parseHexAny(hex string) (RGBA, bool) {
	h := hex[1:]
	switch len(h) {
	case 3:
		r, e1 := strconv.ParseUint(h[0:1]+h[0:1], 16, 8)
		g, e2 := strconv.ParseUint(h[1:2]+h[1:2], 16, 8)
		b, e3 := strconv.ParseUint(h[2:3]+h[2:3], 16, 8)
		if e1 != nil || e2 != nil || e3 != nil {
			return RGBA{}, false
		}
		return RGBA{uint8(r), uint8(g), uint8(b), 1}, true
	case 4:
		r, e1 := strconv.ParseUint(h[0:1]+h[0:1], 16, 8)
		g, e2 := strconv.ParseUint(h[1:2]+h[1:2], 16, 8)
		b, e3 := strconv.ParseUint(h[2:3]+h[2:3], 16, 8)
		a, e4 := strconv.ParseUint(h[3:4]+h[3:4], 16, 8)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
			return RGBA{}, false
		}
		return RGBA{uint8(r), uint8(g), uint8(b), float32(a) / 255.0}, true
	case 6:
		r, g, b, ok := parseHex6(hex)
		if !ok {
			return RGBA{}, false
		}
		return RGBA{r, g, b, 1}, true
	case 8:
		r, e1 := strconv.ParseUint(h[0:2], 16, 8)
		g, e2 := strconv.ParseUint(h[2:4], 16, 8)
		b, e3 := strconv.ParseUint(h[4:6], 16, 8)
		a, e4 := strconv.ParseUint(h[6:8], 16, 8)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
			return RGBA{}, false
		}
		return RGBA{uint8(r), uint8(g), uint8(b), float32(a) / 255.0}, true
	default:
		return RGBA{}, false
	}
}

func splitColorArgs(body string) (ch []string, alphaStr string, ok bool) {
	slash := strings.Split(body, "/")
	if len(slash) > 2 {
		return nil, "", false
	}
	main := strings.TrimSpace(slash[0])
	if strings.Contains(main, ",") {
		for _, p := range strings.Split(main, ",") {
			ch = append(ch, strings.TrimSpace(p))
		}
	} else {
		ch = strings.Fields(main)
	}
	if len(slash) == 2 {
		alphaStr = strings.TrimSpace(slash[1])
	} else if len(ch) == 4 {
		alphaStr = ch[3]
		ch = ch[:3]
	}
	if len(ch) != 3 {
		return nil, "", false
	}
	return ch, alphaStr, true
}

func parseAlphaArg(s string) (float64, bool) {
	if s == "" || s == "none" {
		return 1, true
	}
	if strings.HasSuffix(s, "%") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
		return clamp01(v / 100.0), err == nil
	}
	v, err := strconv.ParseFloat(s, 64)
	return clamp01(v), err == nil
}

func parseUnitOrPercent(s string, pctBase float64) (float64, bool) {
	if s == "none" {
		return 0, true
	}
	if strings.HasSuffix(s, "%") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
		return (v / 100.0) * pctBase, err == nil
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

func parseAngleDeg(s string) (float64, bool) {
	if s == "none" {
		return 0, true
	}
	switch {
	case strings.HasSuffix(s, "deg"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "deg"), 64)
		return v, err == nil
	case strings.HasSuffix(s, "rad"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "rad"), 64)
		return v * 180.0 / math.Pi, err == nil
	case strings.HasSuffix(s, "turn"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "turn"), 64)
		return v * 360.0, err == nil
	case strings.HasSuffix(s, "grad"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "grad"), 64)
		return v * 0.9, err == nil
	default:
		v, err := strconv.ParseFloat(s, 64)
		return v, err == nil
	}
}

func evalRGBFunc(body string) (RGBA, bool) {
	ch, alphaStr, ok := splitColorArgs(body)
	if !ok {
		return RGBA{}, false
	}
	r, ok1 := parseUnitOrPercent(ch[0], 255)
	g, ok2 := parseUnitOrPercent(ch[1], 255)
	b, ok3 := parseUnitOrPercent(ch[2], 255)
	a, ok4 := parseAlphaArg(alphaStr)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return RGBA{}, false
	}
	toByte := func(v float64) uint8 {
		if v <= 0 {
			return 0
		}
		if v >= 255 {
			return 255
		}
		return uint8(math.Round(v))
	}
	return RGBA{toByte(r), toByte(g), toByte(b), clampAlpha(a)}, true
}

func evalHSLFunc(body string) (RGBA, bool) {
	ch, alphaStr, ok := splitColorArgs(body)
	if !ok {
		return RGBA{}, false
	}
	h, ok1 := parseAngleDeg(ch[0])
	s, ok2 := parseUnitOrPercent(ch[1], 1)
	l, ok3 := parseUnitOrPercent(ch[2], 1)
	a, ok4 := parseAlphaArg(alphaStr)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return RGBA{}, false
	}
	h = math.Mod(math.Mod(h, 360)+360, 360)
	s = clamp01(s)
	l = clamp01(l)
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h/60.0, 2)-1))
	m := l - c/2
	var r1, g1, b1 float64
	switch {
	case h < 60:
		r1, g1, b1 = c, x, 0
	case h < 120:
		r1, g1, b1 = x, c, 0
	case h < 180:
		r1, g1, b1 = 0, c, x
	case h < 240:
		r1, g1, b1 = 0, x, c
	case h < 300:
		r1, g1, b1 = x, 0, c
	default:
		r1, g1, b1 = c, 0, x
	}
	return RGBA{
		R: uint8(math.Round(clamp01(r1+m) * 255)),
		G: uint8(math.Round(clamp01(g1+m) * 255)),
		B: uint8(math.Round(clamp01(b1+m) * 255)),
		A: clampAlpha(a),
	}, true
}

func evalOKLCHFunc(body string) (RGBA, bool) {
	ch, alphaStr, ok := splitColorArgs(body)
	if !ok {
		return RGBA{}, false
	}
	l, ok1 := parseUnitOrPercent(ch[0], 1)
	c, ok2 := parseUnitOrPercent(ch[1], 0.4)
	h, ok3 := parseAngleDeg(ch[2])
	a, ok4 := parseAlphaArg(alphaStr)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return RGBA{}, false
	}
	return oklchToRGBA(l, c, h, a), true
}

func evalOKLabFunc(body string) (RGBA, bool) {
	ch, alphaStr, ok := splitColorArgs(body)
	if !ok {
		return RGBA{}, false
	}
	l, ok1 := parseUnitOrPercent(ch[0], 1)
	av, ok2 := parseUnitOrPercent(ch[1], 0.4)
	bv, ok3 := parseUnitOrPercent(ch[2], 0.4)
	a, ok4 := parseAlphaArg(alphaStr)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return RGBA{}, false
	}
	return oklabToRGBA(l, av, bv, a), true
}
