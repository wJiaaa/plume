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
		if err := checkCtx(ctx); err != nil {
			return nil, err
		}
		data, err := za.readEntry(sp, 8*1024*1024)
		if err != nil {
			continue
		}
		st.rels = parseOOXMLRels(za, relPathForEntry(sp))
		slideBody, err := renderPPTSlideContent(st, data)
		if err != nil {
			return nil, err
		}
		notesText := extractSlideNotes(za, st.rels)
		card := fmt.Sprintf(
			`<section class="slide-wrap"><div class="slide-meta">%d / %d</div><article class="slide" style="aspect-ratio:%s">%s</article>`,
			idx+1, totalSlides, ratioCSS, slideBody,
		)
		if notesText != "" {
			card += `<div class="slide-notes"><strong>备注：</strong>` + html.EscapeString(notesText) + `</div>`
		}
		card += `</section>`
		if err := st.write(card); err != nil {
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
			var cx, cy float64
			for _, a := range se.Attr {
				if a.Name.Local == "cx" {
					cx, _ = strconv.ParseFloat(a.Value, 64)
				} else if a.Name.Local == "cy" {
					cy, _ = strconv.ParseFloat(a.Value, 64)
				}
			}
			if cx > 0 && cy > 0 {
				// 归一化宽高比，防止异常极端尺寸撑破布局。
				r := cx / cy
				if r >= 0.4 && r <= 4.0 {
					aspectW, aspectH = r, 1
				}
			}
		case "sldId":
			for _, a := range se.Attr {
				if a.Name.Local == "id" && a.Name.Space != "" {
					if rel, ok := rels[a.Value]; ok && !rel.External {
						slides = append(slides, resolveOOXMLTarget("ppt", rel.Target))
					}
				}
			}
		}
	}
	return aspectW, aspectH, slides
}

func renderPPTSlideContent(st *htmlRenderState, data []byte) (string, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var (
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
		firstPar = true
		tokCnt   int
	)
	flushRun := func() {
		if runBuf.Len() == 0 {
			return
		}
		s := runBuf.String()
		runBuf.Reset()
		if bold {
			s = "<strong>" + s + "</strong>"
		}
		if italic {
			s = "<em>" + s + "</em>"
		}
		if runHref != "" {
			s = `<a href="` + html.EscapeString(runHref) + `">` + s + `</a>`
		}
		paraBuf.WriteString(s)
	}

	for {
		tokCnt++
		if tokCnt&4095 == 0 {
			if err := checkCtx(st.ctx); err != nil {
				return "", err
			}
		}
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "tbl":
				inTbl = true
				out.WriteString(`<table><tbody>`)
			case "tr":
				if inTbl {
					out.WriteString(`<tr>`)
				}
			case "tc":
				if inTbl {
					out.WriteString(`<td>`)
				}
			case "p":
				inPara = true
				paraBuf.Reset()
			case "r":
				if inPara {
					inRun = true
					bold, italic, runHref = false, false, ""
					runBuf.Reset()
				}
			case "rPr":
				if inRun {
					inRPr = true
					for _, a := range t.Attr {
						if a.Name.Local == "b" && (a.Value == "1" || strings.EqualFold(a.Value, "true")) {
							bold = true
						} else if a.Name.Local == "i" && (a.Value == "1" || strings.EqualFold(a.Value, "true")) {
							italic = true
						}
					}
				}
			case "hlinkClick":
				if inRPr || inRun {
					for _, a := range t.Attr {
						if a.Name.Local == "id" {
							if rel, ok := st.rels[a.Value]; ok {
								runHref = safeHyperlink(rel.Target)
							}
						}
					}
				}
			case "t":
				if inRun {
					inT = true
				}
			case "br":
				if inPara {
					paraBuf.WriteString("<br>")
				}
			case "blip":
				embedID := ""
				for _, a := range t.Attr {
					if a.Name.Local == "embed" {
						embedID = a.Value
					}
				}
				if uri := resolveSafeEmbeddedImage(st, embedID); uri != "" {
					out.WriteString(`<img class="slide-img" src="` + uri + `" alt="">`)
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inT = false
			case "rPr":
				inRPr = false
			case "r":
				if inRun {
					flushRun()
					inRun = false
				}
			case "p":
				if inPara {
					content := strings.TrimSpace(paraBuf.String())
					if content != "" {
						if inTbl {
							out.WriteString("<p>" + content + "</p>")
						} else if firstPar {
							out.WriteString(`<h2 class="slide-title">` + content + `</h2>`)
							firstPar = false
						} else {
							out.WriteString(`<p class="slide-p">` + content + `</p>`)
						}
					}
					inPara = false
				}
			case "tc":
				if inTbl {
					out.WriteString(`</td>`)
				}
			case "tr":
				if inTbl {
					out.WriteString(`</tr>`)
				}
			case "tbl":
				if inTbl {
					out.WriteString(`</tbody></table>`)
					inTbl = false
				}
			}
		case xml.CharData:
			if inRun && inT {
				runBuf.WriteString(html.EscapeString(string(t)))
			}
		}
	}
	if out.Len() == 0 {
		return `<div class="slide-empty">（空白页）</div>`, nil
	}
	return out.String(), nil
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
	return ""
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
