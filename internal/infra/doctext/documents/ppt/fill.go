// fill.go 解析 DrawingML 填充（纯色、线性渐变、图片填充）、描边线条与主题色修饰通道。
package ppt

import (
	"encoding/xml"
	"strings"

	"plume/internal/infra/doctext/documents/ooxml"
)

func parseDrawingSolidFill(dec *xml.Decoder, env pptParseEnv) pptFill {
	var f pptFill
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "srgbClr" || t.Name.Local == "schemeClr" || t.Name.Local == "sysClr" {
				if col := parseDrawingColorElement(dec, t, env.theme, env.clrMap); col != "" {
					f = pptFill{kind: "solid", color: col}
				}
			}
		case xml.EndElement:
			if t.Name.Local == "solidFill" {
				return f
			}
		}
	}
	return f
}

func parseDrawingGradFill(dec *xml.Decoder, env pptParseEnv) (pptFill, string) {
	var (
		stops    []pptGradStop
		ang      int64 = 5400000 // 默认 90deg（自上而下）
		curPos   float64
		inGS     bool
		firstHex string
	)
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			applyGradFillStart(dec, t, env, &inGS, &curPos, &ang, &stops, &firstHex)
		case xml.EndElement:
			switch t.Name.Local {
			case "gs":
				inGS = false
			case "gradFill":
				grad := buildCSSLinearGradient(ang, stops)
				if grad == "" {
					return pptFill{}, ""
				}
				return pptFill{kind: "grad", gradient: grad, stops: stops, angle: float64(ang) / 60000}, firstHex
			}
		}
	}
	return pptFill{}, ""
}

func applyGradFillStart(
	dec *xml.Decoder,
	t xml.StartElement,
	env pptParseEnv,
	inGS *bool,
	curPos *float64,
	ang *int64,
	stops *[]pptGradStop,
	firstHex *string,
) {
	switch t.Name.Local {
	case "gs":
		*inGS, *curPos = true, 0
		if p, ok := ooxml.ParseDrawingPercent(ooxml.AttrVal(t.Attr, "pos")); ok {
			*curPos = p * 100.0
		}
	case "lin":
		if a, ok := ooxml.ParseInt64Attr(t.Attr, "ang"); ok {
			*ang = a
		}
	case "srgbClr", "schemeClr", "sysClr":
		if !*inGS {
			return
		}
		col := parseDrawingColorElement(dec, t, env.theme, env.clrMap)
		if col == "" {
			return
		}
		if *firstHex == "" {
			*firstHex = col
		}
		*stops = append(*stops, pptGradStop{posPct: *curPos, color: col})
	}
}

func parseDrawingBlipFill(dec *xml.Decoder) string {
	embed := ""
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "blip" && embed == "" {
				embed = ooxml.AttrVal(t.Attr, "embed")
			}
		case xml.EndElement:
			if t.Name.Local == "blipFill" {
				return embed
			}
		}
	}
	return embed
}

func parseDrawingLine(dec *xml.Decoder, attrs []xml.Attr, env pptParseEnv) pptStroke {
	return parseDrawingLineNamed(dec, "ln", attrs, env)
}

func parseDrawingLineNamed(dec *xml.Decoder, endTag string, attrs []xml.Attr, env pptParseEnv) pptStroke {
	st := pptStroke{widthPt: 1.0, dash: "solid"}
	if w, ok := ooxml.ParseInt64Attr(attrs, "w"); ok && w > 0 {
		st.widthPt = ooxml.ClampFloat(float64(w)/12700.0, 0.75, 8.0)
	}
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			applyDrawingLineToken(dec, &st, t, env)
		case xml.EndElement:
			if t.Name.Local == endTag {
				return st
			}
		}
	}
	return st
}

func applyDrawingLineToken(dec *xml.Decoder, st *pptStroke, t xml.StartElement, env pptParseEnv) {
	switch t.Name.Local {
	case "noFill":
		st.none = true
	case "solidFill":
		if f := parseDrawingSolidFill(dec, env); f.kind == "solid" {
			st.color = f.color
		}
	case "prstDash":
		v := strings.ToLower(ooxml.AttrVal(t.Attr, "val"))
		if strings.Contains(v, "dot") && !strings.Contains(v, "dash") {
			st.dash = "dotted"
		} else if strings.Contains(v, "dash") {
			st.dash = "dashed"
		}
	case "headEnd":
		if v := strings.ToLower(ooxml.AttrVal(t.Attr, "type")); v != "" && v != "none" {
			st.headEnd = v
		}
	case "tailEnd":
		if v := strings.ToLower(ooxml.AttrVal(t.Attr, "type")); v != "" && v != "none" {
			st.tailEnd = v
		}
	}
}

func parseDrawingFirstColorIn(dec *xml.Decoder, endTag string, env pptParseEnv) string {
	col := ""
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if col == "" && (t.Name.Local == "srgbClr" || t.Name.Local == "schemeClr" || t.Name.Local == "sysClr") {
				col = parseDrawingColorElement(dec, t, env.theme, env.clrMap)
			}
		case xml.EndElement:
			if t.Name.Local == endTag {
				return col
			}
		}
	}
	return col
}

func parseDrawingColorElement(dec *xml.Decoder, start xml.StartElement, th ooxml.ThemeColors, clrMap map[string]string) string {
	var baseHex string
	switch start.Name.Local {
	case "srgbClr":
		baseHex = ooxml.NormalizeHexRGB(ooxml.AttrVal(start.Attr, "val"))
	case "schemeClr":
		baseHex = th.Resolve(ooxml.AttrVal(start.Attr, "val"), clrMap)
	case "sysClr":
		baseHex = ooxml.NormalizeHexRGB(ooxml.AttrVal(start.Attr, "lastClr"))
	}
	var mod ooxml.ColorModSpec
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			applyColorModToken(&mod, t)
		case xml.EndElement:
			if t.Name.Local == start.Name.Local {
				if baseHex == "" {
					return ""
				}
				return ooxml.FormatDrawingColor(baseHex, mod)
			}
		}
	}
	if baseHex == "" {
		return ""
	}
	return ooxml.FormatDrawingColor(baseHex, mod)
}

func applyColorModToken(mod *ooxml.ColorModSpec, t xml.StartElement) {
	p, ok := ooxml.ParseDrawingPercent(ooxml.AttrVal(t.Attr, "val"))
	if !ok {
		return
	}
	switch t.Name.Local {
	case "tint":
		mod.HasTint, mod.Tint = true, p
	case "shade":
		mod.HasShade, mod.Shade = true, p
	case "lumMod":
		mod.HasLumMod, mod.LumMod = true, p
	case "lumOff":
		mod.HasLumOff, mod.LumOff = true, p
	case "alpha":
		mod.HasAlpha, mod.Alpha = true, p
	}
}
