// ppt_html.go 实现纯 Go PPTX / PPTM / PPSX / PPSM / POTX / POTM 静态安全 HTML 渲染：按 sldSz 等比分页、内联媒体、禁宏外链。
package documents

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"
)

const maxPreviewSlides = 120

type pptSlideRenderer struct {
	st       *htmlRenderState
	out      strings.Builder
	paraBuf  strings.Builder
	runBuf   strings.Builder
	inTbl    bool
	inPara   bool
	inRun    bool
	inRPr    bool
	inT      bool
	bold     bool
	italic   bool
	runHref  string
	firstPar bool
}

func parsePPTHTML(ctx context.Context, name string, raw []byte) (*Preview, error) {
	za, err := openZipSafe(ctx, raw)
	if err != nil {
		return nil, err
	}
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}

	aspectW, aspectH, slidePaths := parsePPTPresentation(za)
	if len(slidePaths) == 0 {
		slidePaths = collectMatchingEntries(za, "ppt/slides/slide", ".xml")
	}
	if len(slidePaths) == 0 {
		return nil, errors.New("未在演示文稿中找到有效幻灯片")
	}
	truncatedSlides := false
	totalSlides := len(slidePaths)
	if len(slidePaths) > maxPreviewSlides {
		slidePaths = slidePaths[:maxPreviewSlides]
		truncatedSlides = true
	}

	st := &htmlRenderState{
		ctx:         ctx,
		za:          za,
		baseDir:     "ppt/slides",
		outputLimit: MaxOutputBytes - 4096,
	}

	ratioCSS := fmt.Sprintf("%.4f / %.4f", aspectW, aspectH)
	if err := st.write(`<div class="deck">`); err != nil {
		return nil, err
	}

	for idx, sp := range slidePaths {
		if err := renderSlideSection(ctx, st, sp, idx+1, totalSlides, ratioCSS); err != nil {
			return nil, err
		}
	}

	if truncatedSlides {
		if err := st.write(fmt.Sprintf(`<div class="deck-note">仅展示前 %d 页（共 %d 页）</div>`, maxPreviewSlides, totalSlides)); err != nil {
			return nil, err
		}
	}
	if err := st.write(`</div>`); err != nil {
		return nil, err
	}

	full := wrapSafeDocumentHTML(name, pptBaseCSS, st.out.String())
	if len(full) > MaxOutputBytes {
		return nil, ErrOutputTooLarge
	}
	return &Preview{
		Kind:       KindHTML,
		HTML:       full,
		SlideCount: totalSlides,
	}, nil
}

func renderSlideSection(ctx context.Context, st *htmlRenderState, slidePath string, slideNo, totalSlides int, ratioCSS string) error {
	if err := checkCtx(ctx); err != nil {
		return err
	}
	data, err := st.za.readEntry(slidePath, 8*1024*1024)
	if err != nil {
		return nil
	}
	st.rels = parseOOXMLRels(st.za, relPathForEntry(slidePath))
	slideBody, err := renderPPTSlideContent(st, data)
	if err != nil {
		return err
	}
	notesText := extractSlideNotes(st.za, st.rels)
	card := fmt.Sprintf(
		`<section class="slide-wrap"><div class="slide-meta">%d / %d</div><article class="slide" style="aspect-ratio:%s">%s</article>`,
		slideNo, totalSlides, ratioCSS, slideBody,
	)
	if notesText != "" {
		card += `<div class="slide-notes"><strong>备注：</strong>` + html.EscapeString(notesText) + `</div>`
	}
	card += `</section>`
	return st.write(card)
}

func parsePPTPresentation(za *zipArchive) (aspectW, aspectH float64, slides []string) {
	aspectW, aspectH = 16, 9
	rels := parseOOXMLRels(za, "ppt/_rels/presentation.xml.rels")
	data, err := za.readEntry("ppt/presentation.xml", 4*1024*1024)
	if err != nil {
		return aspectW, aspectH, nil
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "sldSz":
			if w, h, ok := parseSlideAspectRatio(se.Attr); ok {
				aspectW, aspectH = w, h
			}
		case "sldId":
			if target, ok := resolveSlideRelTarget(se.Attr, rels); ok {
				slides = append(slides, target)
			}
		}
	}
	return aspectW, aspectH, slides
}

func parseSlideAspectRatio(attrs []xml.Attr) (float64, float64, bool) {
	var cx, cy float64
	for _, a := range attrs {
		switch a.Name.Local {
		case "cx":
			cx, _ = strconv.ParseFloat(a.Value, 64)
		case "cy":
			cy, _ = strconv.ParseFloat(a.Value, 64)
		}
	}
	if cx <= 0 || cy <= 0 {
		return 0, 0, false
	}
	// 归一化宽高比，防止异常极端尺寸撑破布局。
	r := cx / cy
	if r < 0.4 || r > 4.0 {
		return 0, 0, false
	}
	return r, 1, true
}

func resolveSlideRelTarget(attrs []xml.Attr, rels map[string]ooxmlRel) (string, bool) {
	for _, a := range attrs {
		if a.Name.Local != "id" || a.Name.Space == "" {
			continue
		}
		if rel, ok := rels[a.Value]; ok && !rel.External {
			return resolveOOXMLTarget("ppt", rel.Target), true
		}
	}
	return "", false
}

func renderPPTSlideContent(st *htmlRenderState, data []byte) (string, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	r := &pptSlideRenderer{st: st, firstPar: true}
	for tokCnt := 1; ; tokCnt++ {
		if tokCnt&4095 == 0 {
			if err := checkCtx(st.ctx); err != nil {
				return "", err
			}
		}
		tok, err := dec.Token()
		if err != nil {
			break
		}
		r.handleToken(tok)
	}
	if r.out.Len() == 0 {
		return `<div class="slide-empty">（空白页）</div>`, nil
	}
	return r.out.String(), nil
}

func (r *pptSlideRenderer) handleToken(tok xml.Token) {
	switch t := tok.(type) {
	case xml.StartElement:
		r.onStart(t)
	case xml.EndElement:
		r.onEnd(t.Name.Local)
	case xml.CharData:
		if r.inRun && r.inT {
			r.runBuf.WriteString(html.EscapeString(string(t)))
		}
	}
}

func (r *pptSlideRenderer) onStart(se xml.StartElement) {
	switch se.Name.Local {
	case "tbl":
		r.inTbl = true
		r.out.WriteString(`<table><tbody>`)
	case "tr":
		if r.inTbl {
			r.out.WriteString(`<tr>`)
		}
	case "tc":
		if r.inTbl {
			r.out.WriteString(`<td>`)
		}
	case "p":
		r.inPara = true
		r.paraBuf.Reset()
	case "r":
		r.startRun()
	case "rPr":
		r.startRunProps(se.Attr)
	case "hlinkClick":
		r.applyHyperlink(se.Attr)
	case "t":
		if r.inRun {
			r.inT = true
		}
	case "br":
		if r.inPara {
			r.paraBuf.WriteString("<br>")
		}
	case "blip":
		r.writeBlipImage(se.Attr)
	}
}

func (r *pptSlideRenderer) onEnd(local string) {
	switch local {
	case "t":
		r.inT = false
	case "rPr":
		r.inRPr = false
	case "r":
		if r.inRun {
			r.flushRun()
			r.inRun = false
		}
	case "p":
		r.flushParagraph()
	case "tc":
		if r.inTbl {
			r.out.WriteString(`</td>`)
		}
	case "tr":
		if r.inTbl {
			r.out.WriteString(`</tr>`)
		}
	case "tbl":
		if r.inTbl {
			r.out.WriteString(`</tbody></table>`)
			r.inTbl = false
		}
	}
}

func (r *pptSlideRenderer) startRun() {
	if !r.inPara {
		return
	}
	r.inRun = true
	r.bold, r.italic, r.runHref = false, false, ""
	r.runBuf.Reset()
}

func (r *pptSlideRenderer) startRunProps(attrs []xml.Attr) {
	if !r.inRun {
		return
	}
	r.inRPr = true
	for _, a := range attrs {
		isTrue := a.Value == "1" || strings.EqualFold(a.Value, "true")
		if a.Name.Local == "b" && isTrue {
			r.bold = true
		} else if a.Name.Local == "i" && isTrue {
			r.italic = true
		}
	}
}

func (r *pptSlideRenderer) applyHyperlink(attrs []xml.Attr) {
	if !r.inRPr && !r.inRun {
		return
	}
	for _, a := range attrs {
		if a.Name.Local != "id" {
			continue
		}
		if rel, ok := r.st.rels[a.Value]; ok {
			r.runHref = safeHyperlink(rel.Target)
		}
	}
}

func (r *pptSlideRenderer) writeBlipImage(attrs []xml.Attr) {
	embedID := ""
	for _, a := range attrs {
		if a.Name.Local == "embed" {
			embedID = a.Value
		}
	}
	if uri := resolveSafeEmbeddedImage(r.st, embedID); uri != "" {
		r.out.WriteString(`<img class="slide-img" src="` + uri + `" alt="">`)
	}
}

func (r *pptSlideRenderer) flushRun() {
	if r.runBuf.Len() == 0 {
		return
	}
	s := r.runBuf.String()
	r.runBuf.Reset()
	if r.bold {
		s = "<strong>" + s + "</strong>"
	}
	if r.italic {
		s = "<em>" + s + "</em>"
	}
	if r.runHref != "" {
		s = `<a href="` + html.EscapeString(r.runHref) + `">` + s + `</a>`
	}
	r.paraBuf.WriteString(s)
}

func (r *pptSlideRenderer) flushParagraph() {
	if !r.inPara {
		return
	}
	r.inPara = false
	content := strings.TrimSpace(r.paraBuf.String())
	if content == "" {
		return
	}
	if r.inTbl {
		r.out.WriteString("<p>" + content + "</p>")
		return
	}
	if r.firstPar {
		r.out.WriteString(`<h2 class="slide-title">` + content + `</h2>`)
		r.firstPar = false
		return
	}
	r.out.WriteString(`<p class="slide-p">` + content + `</p>`)
}

func extractSlideNotes(za *zipArchive, rels map[string]ooxmlRel) string {
	for _, rel := range rels {
		if rel.External || !strings.Contains(rel.Target, "notesSlide") {
			continue
		}
		target := resolveOOXMLTarget("ppt/slides", rel.Target)
		data, err := za.readEntry(target, 1024*1024)
		if err != nil {
			continue
		}
		return extractNotesSlideXML(data)
	}
	return ""
}

func extractNotesSlideXML(data []byte) string {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var sb strings.Builder
	inT := false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "t" {
				inT = true
			}
		case xml.EndElement:
			if t.Name.Local == "t" {
				inT = false
			} else if t.Name.Local == "p" && sb.Len() > 0 {
				sb.WriteByte(' ')
			}
		case xml.CharData:
			if inT {
				sb.Write(t)
			}
		}
	}
	return strings.TrimSpace(sb.String())
}

const pptBaseCSS = `
:root{color-scheme:light dark;--bg:#f2f3f6;--card:#ffffff;--ink:#1b1d21;--muted:#646a74;--line:#dfe2e8;--accent:#2563eb;}
@media(prefers-color-scheme:dark){:root{--bg:#121316;--card:#1b1d22;--ink:#e7e9ee;--muted:#98a0ad;--line:#2d3039;--accent:#60a5fa;}}
*{box-sizing:border-box;}
body{margin:0;padding:20px;background:var(--bg);color:var(--ink);font:14px/1.6 -apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif;}
.deck{max-width:860px;margin:0 auto;display:flex;flex-direction:column;gap:20px;}
.slide-wrap{display:flex;flex-direction:column;gap:6px;}
.slide-meta{font-size:11.5px;color:var(--muted);font-variant-numeric:tabular-nums;}
.slide{width:100%;background:var(--card);border:1px solid var(--line);border-radius:8px;padding:28px 34px;overflow:auto;display:flex;flex-direction:column;gap:8px;}
.slide-title{margin:0 0 8px;font-size:1.35em;font-weight:600;line-height:1.35;}
.slide-p{margin:2px 0;}
.slide-img{max-width:100%;max-height:360px;object-fit:contain;border-radius:4px;margin:8px 0;}
.slide-notes{font-size:12px;color:var(--muted);padding:6px 10px;border-left:2px solid var(--line);}
.slide-empty{margin:auto;color:var(--muted);}
.deck-note{text-align:center;font-size:12px;color:var(--muted);padding:8px 0;}
a{color:var(--accent);text-decoration:underline;}
table{width:100%;border-collapse:collapse;margin:8px 0;font-size:13px;}
td,th{padding:5px 8px;border-bottom:1px solid var(--line);text-align:left;}
`
