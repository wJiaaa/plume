// validate.go 实现皮肤数据的严格解析、格式规范化与 WCAG 2.1 文字对比度校验。
package skinstudio

import (
	"math"
	"strconv"
	"strings"

	"plume/internal/core/skinstudio/background"
)

// Contrast 计算两个 #RRGGBB 颜色之间的 WCAG 2.1 对比度（范围 1.0–21.0）。
func Contrast(first, second string) float64 {
	a := relativeLuminance(first)
	b := relativeLuminance(second)
	hi, lo := a, b
	if b > a {
		hi, lo = b, a
	}
	return (hi + 0.05) / (lo + 0.05)
}

func relativeLuminance(hex string) float64 {
	r, g, b, ok := parseHex6(hex)
	if !ok {
		return 0
	}
	lin := func(v uint8) float64 {
		c := float64(v) / 255.0
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return lin(r)*0.2126 + lin(g)*0.7152 + lin(b)*0.0722
}

func parseHex6(hex string) (r, g, b uint8, ok bool) {
	if len(hex) != 7 || hex[0] != '#' {
		return 0, 0, 0, false
	}
	rv, err1 := strconv.ParseUint(hex[1:3], 16, 8)
	gv, err2 := strconv.ParseUint(hex[3:5], 16, 8)
	bv, err3 := strconv.ParseUint(hex[5:7], 16, 8)
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, 0, 0, false
	}
	return uint8(rv), uint8(gv), uint8(bv), true
}

func isHex6(s string) bool {
	_, _, _, ok := parseHex6(s)
	return ok
}

// ParseSkinMap 对 JSON 解码后的任意对象执行严格皮肤校验，规范化名称与十六进制大小写，
// 并验证全部表面与底纹的 WCAG 对比度。
func ParseSkinMap(raw map[string]any) (Skin, error) {
	if raw == nil {
		return Skin{}, newCodeError(ErrInvalidSkin, nil)
	}
	nameRaw, ok := raw["name"].(string)
	if !ok {
		return Skin{}, newCodeError(ErrInvalidName, nil)
	}
	name := strings.TrimSpace(nameRaw)
	if name == "" || len([]rune(name)) > 80 {
		return Skin{}, newCodeError(ErrInvalidName, nil)
	}
	base, ok := raw["base"].(string)
	if !ok || (base != "light" && base != "dark") {
		return Skin{}, newCodeError(ErrInvalidBase, nil)
	}
	colorsRaw, ok := raw["colors"].(map[string]any)
	if !ok {
		return Skin{}, newCodeError(ErrInvalidColors, nil)
	}
	colors, ok := parseSkinColorsMap(colorsRaw)
	if !ok {
		return Skin{}, newCodeError(ErrInvalidColors, nil)
	}

	var backdrop *Backdrop
	if bdVal, exists := raw["backdrop"]; exists {
		bdMap, ok := bdVal.(map[string]any)
		if !ok {
			return Skin{}, newCodeError(ErrInvalidBackdrop, nil)
		}
		from, ok1 := bdMap["from"].(string)
		to, ok2 := bdMap["to"].(string)
		if !ok1 || !ok2 || !isHex6(from) || !isHex6(to) {
			return Skin{}, newCodeError(ErrInvalidBackdrop, nil)
		}
		backdrop = &Backdrop{From: strings.ToUpper(from), To: strings.ToUpper(to)}
	}

	var tokens map[string]string
	if tokVal, exists := raw["tokens"]; exists {
		parsed, err := ParseTokenOverrides(tokVal)
		if err != nil {
			return Skin{}, err
		}
		tokens = parsed
	}

	var skinBG *background.SkinBackground
	if bgVal, exists := raw["background"]; exists && bgVal != nil {
		parsedBG, err := background.ParseSkinBackgroundMap(bgVal)
		if err != nil {
			return Skin{}, newCodeError(ErrInvalidBackground, err)
		}
		skinBG = parsedBG
	}

	return ValidateSkin(Skin{
		Name:       name,
		Base:       base,
		Colors:     colors,
		Backdrop:   backdrop,
		Tokens:     tokens,
		Background: skinBG,
	})
}

func parseSkinColorsMap(raw map[string]any) (SkinColors, bool) {
	readHex := func(key string) (string, bool) {
		v, ok := raw[key].(string)
		if !ok || !isHex6(v) {
			return "", false
		}
		return strings.ToUpper(v), true
	}
	var c SkinColors
	dsts := []struct {
		key string
		dst *string
	}{
		{"bgRoot", &c.BgRoot},
		{"bgMain", &c.BgMain},
		{"bgSidebar", &c.BgSidebar},
		{"bgElevated", &c.BgElevated},
		{"bgHover", &c.BgHover},
		{"bgActive", &c.BgActive},
		{"textPrimary", &c.TextPrimary},
		{"textSecondary", &c.TextSecondary},
		{"textTertiary", &c.TextTertiary},
		{"accent", &c.Accent},
		{"accentDim", &c.AccentDim},
		{"border", &c.Border},
	}
	for _, item := range dsts {
		v, ok := readHex(item.key)
		if !ok {
			return SkinColors{}, false
		}
		*item.dst = v
	}
	return c, true
}

// ValidateSkin 对强类型 Skin 执行完整格式、白名单与 WCAG 对比度校验，返回规范化后的副本。
func ValidateSkin(in Skin) (Skin, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || len([]rune(name)) > 80 {
		return Skin{}, newCodeError(ErrInvalidName, nil)
	}
	if in.Base != "light" && in.Base != "dark" {
		return Skin{}, newCodeError(ErrInvalidBase, nil)
	}
	norm := func(s string) (string, bool) {
		if !isHex6(s) {
			return "", false
		}
		return strings.ToUpper(s), true
	}
	c := in.Colors
	fields := []*string{
		&c.BgRoot, &c.BgMain, &c.BgSidebar, &c.BgElevated, &c.BgHover, &c.BgActive,
		&c.TextPrimary, &c.TextSecondary, &c.TextTertiary, &c.Accent, &c.AccentDim, &c.Border,
	}
	for _, f := range fields {
		v, ok := norm(*f)
		if !ok {
			return Skin{}, newCodeError(ErrInvalidColors, nil)
		}
		*f = v
	}

	var bd *Backdrop
	if in.Backdrop != nil {
		from, ok1 := norm(in.Backdrop.From)
		to, ok2 := norm(in.Backdrop.To)
		if !ok1 || !ok2 {
			return Skin{}, newCodeError(ErrInvalidBackdrop, nil)
		}
		bd = &Backdrop{From: from, To: to}
	}

	var tokens map[string]string
	if len(in.Tokens) > 0 {
		rawTok := make(map[string]any, len(in.Tokens))
		for k, v := range in.Tokens {
			rawTok[k] = v
		}
		parsed, err := ParseTokenOverrides(rawTok)
		if err != nil {
			return Skin{}, err
		}
		tokens = parsed
	}

	var skinBG *background.SkinBackground
	if in.Background != nil {
		parsedBG, err := background.ValidateSkinBackground(in.Background)
		if err != nil {
			return Skin{}, newCodeError(ErrInvalidBackground, err)
		}
		skinBG = parsedBG
	}

	backgrounds := []string{c.BgRoot, c.BgMain, c.BgSidebar, c.BgElevated, c.BgHover, c.BgActive}
	if bd != nil {
		backgrounds = append(backgrounds, bd.From, bd.To)
	}
	for _, bg := range backgrounds {
		if Contrast(c.TextPrimary, bg) < 4.5 || Contrast(c.TextSecondary, bg) < 4.5 || Contrast(c.TextTertiary, bg) < 3.0 {
			return Skin{}, newCodeError(ErrLowContrast, nil)
		}
	}

	return Skin{
		Name:       name,
		Base:       in.Base,
		Colors:     c,
		Backdrop:   bd,
		Tokens:     tokens,
		Background: skinBG,
	}, nil
}
