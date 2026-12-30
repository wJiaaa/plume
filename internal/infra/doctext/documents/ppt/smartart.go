// smartart.go 解析并渲染 PPTX SmartArt：优先复用 diagrams/drawing*.xml 预排版形状树并仿射投影，缺失时退化为 data*.xml 节点卡片。
package ppt

import (
	"bytes"
	"encoding/xml"
	"html"
	"strings"

	"plume/internal/infra/doctext/documents/ooxml"
)

const maxPPTSmartArtNodes = 32

func buildPPTSmartArtShapes(rect pptRect, env pptParseEnv, dataRelID string) []pptShape {
	if drawn := parsePPTSmartArtDrawingShapes(rect, env, dataRelID); len(drawn) > 0 {
		return drawn
	}
	items := parsePPTSmartArtDataTexts(env, dataRelID)
	if len(items) == 0 {
		items = []string{"SmartArt 图形（请用默认应用查看完整版式）"}
	}
	return []pptShape{{
		kind:          "smartart",
		rect:          rect,
		smartArtItems: items,
	}}
}

func parsePPTSmartArtDrawingShapes(frameRect pptRect, env pptParseEnv, dataRelID string) []pptShape {
	if env.za == nil {
		return nil
	}
	drawPath := resolveSmartArtDrawingPath(env, dataRelID)
	if drawPath == "" {
		return nil
	}
	data, err := env.za.ReadEntry(drawPath, 4*1024*1024)
	if err != nil {
		return nil
	}
	subEnv := env
	subEnv.baseDir = "ppt/diagrams"
	subEnv.rels = ooxml.ParseRels(env.za, ooxml.RelPathForEntry(drawPath))
	parsed := parsePPTSlideXML(data, subEnv)
	if len(parsed.shapes) == 0 {
		return nil
	}
	projectSmartArtShapes(parsed.shapes, frameRect)
	return parsed.shapes
}

func resolveSmartArtDrawingPath(env pptParseEnv, dataRelID string) string {
	var dataNum string
	if rel, ok := env.rels[dataRelID]; ok && !rel.External {
		dataPath := ooxml.ResolveOOXMLTarget(env.baseDir, rel.Target)
		dataNum = extractTrailingDigits(strings.TrimSuffix(dataPath, ".xml"))
	}
	fallback := ""
	for _, rel := range env.rels {
		if rel.External || !strings.Contains(rel.Target, "diagrams/drawing") {
			continue
		}
		target := ooxml.ResolveOOXMLTarget(env.baseDir, rel.Target)
		if target == "" {
			continue
		}
		drawNum := extractTrailingDigits(strings.TrimSuffix(target, ".xml"))
		if dataNum != "" && drawNum == dataNum {
			return target
		}
		if dataNum == "" && fallback == "" {
			fallback = target
		}
	}
	if dataNum != "" {
		cand := "ppt/diagrams/drawing" + dataNum + ".xml"
		if env.za.HasEntry(cand) {
			return cand
		}
	}
	return fallback
}

func extractTrailingDigits(s string) string {
	end := len(s)
	start := end
	for start > 0 && s[start-1] >= '0' && s[start-1] <= '9' {
		start--
	}
	return s[start:end]
}

func projectSmartArtShapes(shapes []pptShape, frameRect pptRect) {
	if !frameRect.valid {
		return
	}
	minX, minY, maxX, maxY := 1e18, 1e18, -1e18, -1e18
	anyValid := false
	for _, sh := range shapes {
		if !sh.rect.valid {
			continue
		}
		anyValid = true
		minX = min(minX, sh.rect.x)
		minY = min(minY, sh.rect.y)
		maxX = max(maxX, sh.rect.x+sh.rect.cx)
		maxY = max(maxY, sh.rect.y+sh.rect.cy)
	}
	if !anyValid || maxX <= minX || maxY <= minY {
		return
	}
	chRect := pptRect{valid: true, x: minX, y: minY, cx: maxX - minX, cy: maxY - minY}
	projectGroupChildren(shapes, frameRect, chRect)
}

func parsePPTSmartArtDataTexts(env pptParseEnv, dataRelID string) []string {
	if env.za == nil {
		return nil
	}
	rel, ok := env.rels[dataRelID]
	if !ok || rel.External {
		return nil
	}
	dataPath := ooxml.ResolveOOXMLTarget(env.baseDir, rel.Target)
	data, err := env.za.ReadEntry(dataPath, 2*1024*1024)
	if err != nil {
		return nil
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	var (
		items       []string
		inPt, inT   bool
		cur         strings.Builder
		seenNonText bool
	)
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "pt":
				ptType := strings.ToLower(ooxml.AttrVal(t.Attr, "type"))
				inPt = ptType == "" || ptType == "node" || ptType == "asst"
				seenNonText = false
				cur.Reset()
			case "t":
				if inPt {
					inT = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inT = false
			case "p":
				if inPt && seenNonText {
					cur.WriteByte(' ')
				}
			case "pt":
				if inPt {
					if txt := strings.TrimSpace(cur.String()); txt != "" && len(items) < maxPPTSmartArtNodes {
						items = append(items, txt)
					}
				}
				inPt = false
			}
		case xml.CharData:
			if inPt && inT {
				cur.Write(t)
				seenNonText = true
			}
		}
	}
	return items
}

func renderPPTSmartArtCardHTML(deck *pptDeckContext, sh pptShape) string {
	var body strings.Builder
	for i, item := range sh.smartArtItems {
		if i > 0 {
			body.WriteString(`<span class="slide-sa-arrow">→</span>`)
		}
		body.WriteString(`<div class="slide-sa-node">` + html.EscapeString(item) + `</div>`)
	}
	if !sh.rect.valid {
		return `<div class="slide-flow-block slide-smartart">` + body.String() + `</div>`
	}
	return `<div class="slide-el slide-smartart" style="` + pptBoxPositionCSS(deck, sh.rect) + `">` + body.String() + `</div>`
}
