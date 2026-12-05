// word_html.go 实现纯 Go DOCX / DOCM / DOTX / DOTM 静态安全 HTML 渲染（含页眉页脚、脚注尾注、表格、白名单内嵌图与 CSP）。
package documents

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"strings"
)

func parseWordHTML(ctx context.Context, name string, raw []byte) (*Preview, error) {
	za, err := openZipSafe(ctx, raw)
	if err != nil {
		return nil, err
	}
	docXML, err := za.readEntry("word/document.xml", 16*1024*1024)
	if err != nil {
		return nil, errors.New("未在 Word 文档中找到 word/document.xml")
	}

	st := &htmlRenderState{
		ctx:         ctx,
		za:          za,
		baseDir:     "word",
		rels:        parseOOXMLRels(za, "word/_rels/document.xml.rels"),
		outputLimit: MaxOutputBytes - 4096,
	}

	if err := appendWordHFSection(ctx, st, "word/header", "header"); err != nil {
		return nil, err
	}
	if err := st.write(`<main class="doc-body">`); err != nil {
		return nil, err
	}
	if err := renderWordXMLFragment(st, docXML); err != nil {
		return nil, err
	}
	if err := st.write(`</main>`); err != nil {
		return nil, err
	}
	if err := appendWordNotesSection(st, "word/footnotes.xml", "footnote", "脚注"); err != nil {
		return nil, err
	}
	if err := appendWordNotesSection(st, "word/endnotes.xml", "endnote", "尾注"); err != nil {
		return nil, err
	}
	if err := appendWordHFSection(ctx, st, "word/footer", "footer"); err != nil {
		return nil, err
	}

	full := wrapSafeDocumentHTML(name, wordBaseCSS, st.out.String())
	if len(full) > MaxOutputBytes {
		return nil, ErrOutputTooLarge
	}
	return &Preview{Kind: KindHTML, HTML: full}, nil
}

func appendWordHFSection(ctx context.Context, st *htmlRenderState, prefix, tag string) error {
	entries := collectMatchingEntries(st.za, prefix, ".xml")
	if len(entries) == 0 {
		return nil
	}
	var buf strings.Builder
	for _, ep := range entries {
		if err := checkCtx(ctx); err != nil {
			return err
		}
		remOut := st.outputLimit - st.out.Len() - buf.Len()
		if remOut <= 0 {
			return ErrOutputTooLarge
		}
		data, err := st.za.readEntry(ep, 2*1024*1024)
		if err != nil {
			if errors.Is(err, ErrParseTimeout) || errors.Is(err, context.Canceled) || errors.Is(err, ErrOutputTooLarge) {
				return err
			}
			continue
		}
		sub := &htmlRenderState{
			ctx:         ctx,
			za:          st.za,
			baseDir:     "word",
			rels:        parseOOXMLRels(st.za, relPathForEntry(ep)),
			imgBytes:    st.imgBytes,
			outputLimit: min(512*1024, remOut),
		}
		err = renderWordXMLFragment(sub, data)
		st.imgBytes = sub.imgBytes
		if err != nil {
			return err
		}
		if strings.TrimSpace(sub.out.String()) != "" {
			buf.WriteString(sub.out.String())
		}
	}
	if buf.Len() == 0 {
		return nil
	}
	return st.write(`<` + tag + ` class="doc-hf">` + buf.String() + `</` + tag + `>`)
}

func appendWordNotesSection(st *htmlRenderState, entryPath, elemName, title string) error {
	if err := checkCtx(st.ctx); err != nil {
		return err
	}
	data, err := st.za.readEntry(entryPath, 4*1024*1024)
	if err != nil {
		if errors.Is(err, ErrParseTimeout) || errors.Is(err, context.Canceled) || errors.Is(err, ErrOutputTooLarge) {
			return err
		}
		return nil
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	var (
		items      []string
		cur        strings.Builder
		inNote     bool
		noteID     string
		tokCnt     int
		notesBytes int
	)
	for {
		tokCnt++
		if tokCnt&4095 == 0 {
			if err := checkCtx(st.ctx); err != nil {
				return err
			}
		}
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == elemName {
				noteID = attrVal(t.Attr, "id")
				if noteID != "" && noteID != "-1" && noteID != "0" {
					inNote = true
					cur.Reset()
				}
			} else if inNote && t.Name.Local == "br" {
				cur.WriteString("<br>")
			}
		case xml.EndElement:
			if t.Name.Local == elemName && inNote {
				if txt := strings.TrimSpace(cur.String()); txt != "" {
					li := fmt.Sprintf(`<li><sup>[%s]</sup> %s</li>`, html.EscapeString(noteID), txt)
					notesBytes += len(li)
					if st.out.Len()+notesBytes > st.outputLimit {
						return ErrOutputTooLarge
					}
					items = append(items, li)
				}
				inNote = false
			}
		case xml.CharData:
			if inNote {
				esc := html.EscapeString(string(t))
				if st.out.Len()+notesBytes+cur.Len()+len(esc) > st.outputLimit {
					return ErrOutputTooLarge
				}
				cur.WriteString(esc)
			}
		}
	}
	if len(items) == 0 {
		return nil
	}
	return st.write(`<section class="doc-notes"><h4>` + html.EscapeString(title) + `</h4><ol>` + strings.Join(items, "") + `</ol></section>`)
}

func renderWordXMLFragment(st *htmlRenderState, data []byte) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	type runStyle struct{ bold, italic, underline, strike bool }
	var (
		inPara, inRun, inRPr, inPPr, inT, inLink, isList bool
		paraTag                                          string
		paraBuf, runBuf                                  strings.Builder
		rStyle                                           runStyle
		tokCnt                                           int
	)
	flushRun := func() {
		if runBuf.Len() == 0 {
			return
		}
		chunk := runBuf.String()
		runBuf.Reset()
		if rStyle.bold {
			chunk = "<strong>" + chunk + "</strong>"
		}
		if rStyle.italic {
			chunk = "<em>" + chunk + "</em>"
		}
		if rStyle.underline {
			chunk = "<u>" + chunk + "</u>"
		}
		if rStyle.strike {
			chunk = "<s>" + chunk + "</s>"
		}
		paraBuf.WriteString(chunk)
	}

	for {
		tokCnt++
		if tokCnt&4095 == 0 {
			if err := checkCtx(st.ctx); err != nil {
				return err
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
				if err := st.write(`<table><tbody>`); err != nil {
					return err
				}
			case "tr":
				if err := st.write(`<tr>`); err != nil {
					return err
				}
			case "tc":
				if err := st.write(`<td>`); err != nil {
					return err
				}
			case "p":
				inPara, paraTag, isList = true, "p", false
				paraBuf.Reset()
			case "pPr":
				inPPr = inPara
			case "pStyle":
				if inPPr {
					if tag := headingTagFromWordStyle(attrVal(t.Attr, "val")); tag != "" {
						paraTag = tag
					}
				}
			case "numPr":
				if inPPr {
					isList = true
				}
			case "hyperlink":
				if inPara {
					if rel, ok := st.rels[attrVal(t.Attr, "id")]; ok {
						if href := safeHyperlink(rel.Target); href != "" {
							inLink = true
							paraBuf.WriteString(`<a href="` + html.EscapeString(href) + `">`)
						}
					}
				}
			case "r":
				if inPara {
					inRun, rStyle = true, runStyle{}
					runBuf.Reset()
				}
			case "rPr":
				inRPr = inRun
			case "b":
				if inRPr && !isOOXMLOff(t.Attr) {
					rStyle.bold = true
				}
			case "i":
				if inRPr && !isOOXMLOff(t.Attr) {
					rStyle.italic = true
				}
			case "u":
				if inRPr && !isOOXMLNone(t.Attr) {
					rStyle.underline = true
				}
			case "strike":
				if inRPr && !isOOXMLOff(t.Attr) {
					rStyle.strike = true
				}
			case "t":
				inT = inRun
			case "tab":
				if inRun {
					runBuf.WriteString("&emsp;")
				}
			case "br":
				if inRun {
					runBuf.WriteString("<br>")
				}
			case "blip":
				if inPara {
					if uri := resolveSafeEmbeddedImage(st, attrVal(t.Attr, "embed")); uri != "" {
						paraBuf.WriteString(`<img class="doc-img" src="` + uri + `" alt="">`)
					}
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
			case "hyperlink":
				if inLink {
					paraBuf.WriteString("</a>")
					inLink = false
				}
			case "pPr":
				inPPr = false
			case "p":
				if inPara {
					if content := strings.TrimSpace(paraBuf.String()); content != "" {
						prefix := ""
						if isList && paraTag == "p" {
							prefix = `<span class="doc-bullet">•</span>`
						}
						if err := st.write("<" + paraTag + ">" + prefix + content + "</" + paraTag + ">"); err != nil {
							return err
						}
					}
					inPara = false
				}
			case "tc":
				if err := st.write(`</td>`); err != nil {
					return err
				}
			case "tr":
				if err := st.write(`</tr>`); err != nil {
					return err
				}
			case "tbl":
				if err := st.write(`</tbody></table>`); err != nil {
					return err
				}
			}
		case xml.CharData:
			if inRun && inT {
				runBuf.WriteString(html.EscapeString(string(t)))
			}
		}
	}
	return nil
}

func headingTagFromWordStyle(style string) string {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case "title", "heading1", "heading 1", "1":
		return "h1"
	case "subtitle", "heading2", "heading 2", "2":
		return "h2"
	case "heading3", "heading 3", "3":
		return "h3"
	case "heading4", "heading 4", "4":
		return "h4"
	default:
		return ""
	}
}

const wordBaseCSS = `
:root{color-scheme:light dark;--bg:#ffffff;--ink:#1b1d21;--muted:#60656f;--line:#e4e6eb;--accent:#2563eb;}
@media(prefers-color-scheme:dark){:root{--bg:#16171a;--ink:#e7e9ee;--muted:#98a0ad;--line:#2b2e36;--accent:#60a5fa;}}
*{box-sizing:border-box;}
body{margin:0;padding:24px 28px;background:var(--bg);color:var(--ink);font:14px/1.68 -apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif;word-break:break-word;}
.doc-body{max-width:780px;margin:0 auto;}
.doc-hf{max-width:780px;margin:0 auto 16px;padding:8px 12px;border-bottom:1px solid var(--line);color:var(--muted);font-size:12px;}
footer.doc-hf{margin:20px auto 0;border-bottom:none;border-top:1px solid var(--line);}
h1,h2,h3,h4{margin:1.2em 0 0.5em;line-height:1.35;font-weight:600;}
h1{font-size:1.5em;}h2{font-size:1.28em;}h3{font-size:1.12em;}
p{margin:0.45em 0;}
.doc-bullet{display:inline-block;width:1.1em;color:var(--muted);}
a{color:var(--accent);text-decoration:underline;}
table{width:100%;border-collapse:collapse;margin:14px 0;font-size:13px;}
td,th{padding:6px 10px;border-bottom:1px solid var(--line);vertical-align:top;text-align:left;}
.doc-img{max-width:100%;height:auto;display:block;margin:10px 0;border-radius:4px;}
.doc-notes{max-width:780px;margin:24px auto 0;padding-top:12px;border-top:1px solid var(--line);font-size:12.5px;color:var(--muted);}
.doc-notes ol{padding-left:18px;margin:6px 0;}
`
