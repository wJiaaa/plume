// html.go 实现纯 Go DOCX / DOCM / DOTX / DOTM 静态安全 HTML 渲染（含分页纸张、页眉页脚、脚注尾注、样式继承、合并表格与白名单内嵌图）。
package word

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"strings"

	"plume/internal/infra/doctext/documents/ooxml"
)

const (
	wordPageLazyThreshold     = 3
	wordInlinePageBreakMarker = "\x00PLUME_PAGE_BREAK\x00"
)

// ParseHTML 解析 Word OOXML 文档为受限只读静态 HTML 预览结果。
func ParseHTML(ctx context.Context, name string, raw []byte) (*ooxml.Preview, error) {
	za, err := ooxml.OpenZipSafe(ctx, raw)
	if err != nil {
		return nil, err
	}
	docXML, err := za.ReadEntry("word/document.xml", 16*1024*1024)
	if err != nil {
		return nil, errors.New("未在 Word 文档中找到 word/document.xml")
	}

	sheet := loadWordStyleSheet(za)
	st := &ooxml.HTMLRenderState{
		Ctx:         ctx,
		Archive:     za,
		BaseDir:     "word",
		Rels:        ooxml.ParseRels(za, "word/_rels/document.xml.rels"),
		OutputLimit: ooxml.MaxOutputBytes - 4096,
	}

	if err := appendHFSection(ctx, st, sheet, "word/header", "header"); err != nil {
		return nil, err
	}
	mainClass := "doc-body"
	if detectWordLandscape(docXML) {
		mainClass = "doc-body doc-landscape"
	}
	mainStyle := ""
	if defCSS := sheet.defaultRun.cssStyle(); defCSS != "" {
		mainStyle = ` style="` + defCSS + `"`
	}
	if err := st.Write(`<main class="` + mainClass + `"` + mainStyle + `>`); err != nil {
		return nil, err
	}
	if err := renderWordDocumentBody(st, sheet, docXML); err != nil {
		return nil, err
	}
	if err := st.Write(`</main>`); err != nil {
		return nil, err
	}
	if err := appendNotesSection(st, "word/footnotes.xml", "footnote", "脚注"); err != nil {
		return nil, err
	}
	if err := appendNotesSection(st, "word/endnotes.xml", "endnote", "尾注"); err != nil {
		return nil, err
	}
	if err := appendHFSection(ctx, st, sheet, "word/footer", "footer"); err != nil {
		return nil, err
	}

	full := ooxml.WrapSafeDocumentHTML(name, wordBaseCSS, st.OutputString())
	if len(full) > ooxml.MaxOutputBytes {
		return nil, ooxml.ErrOutputTooLarge
	}
	return &ooxml.Preview{Kind: ooxml.KindHTML, HTML: full}, nil
}

func renderWordFragmentWithSheet(st *ooxml.HTMLRenderState, sheet *wordStyleSheet, data []byte) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for tokCnt := 1; ; tokCnt++ {
		if tokCnt&4095 == 0 {
			if err := ooxml.CheckCtx(st.Ctx); err != nil {
				return err
			}
		}
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if err := handleWordFragmentElement(dec, st, sheet, se.Name.Local); err != nil {
			return err
		}
	}
	return nil
}

func handleWordFragmentElement(dec *xml.Decoder, st *ooxml.HTMLRenderState, sheet *wordStyleSheet, local string) error {
	switch local {
	case "Fallback", "del":
		_ = ooxml.SkipXMLElement(dec, local) // 跳过 AlternateContent 兼容回退分支与已删除修订，防内容重复
	case "tbl":
		tblHTML, err := parseAndRenderWordTable(dec, st, sheet, 0)
		if err != nil {
			return err
		}
		return st.Write(tblHTML)
	case "p":
		pHTML, _, _, err := parseWordParagraph(dec, st, sheet, false)
		if err != nil {
			return err
		}
		if pHTML != "" {
			return st.Write(pHTML)
		}
	}
	return nil
}

type wordPageWriter struct {
	st             *ooxml.HTMLRenderState
	pageNum        int
	pageHasContent bool
}

func (pw *wordPageWriter) open() error {
	cls := "doc-page"
	if pw.pageNum > wordPageLazyThreshold {
		cls = "doc-page doc-page-lazy"
	}
	return pw.st.Write(fmt.Sprintf(`<section class="%s" data-page="%d">`, cls, pw.pageNum))
}

func (pw *wordPageWriter) turn() error {
	if err := pw.st.Write(fmt.Sprintf(`<div class="doc-page-no">%d</div></section>`, pw.pageNum)); err != nil {
		return err
	}
	pw.pageNum++
	pw.pageHasContent = false
	return pw.open()
}

func (pw *wordPageWriter) writeParagraph(pHTML string, breakBefore, breakAfter bool) error {
	if breakBefore && pw.pageHasContent {
		if err := pw.turn(); err != nil {
			return err
		}
	}
	if pHTML != "" {
		for idx, seg := range strings.Split(pHTML, wordInlinePageBreakMarker) {
			if idx > 0 {
				if err := pw.turn(); err != nil {
					return err
				}
			}
			if seg != "" {
				if err := pw.st.Write(seg); err != nil {
					return err
				}
				pw.pageHasContent = true
			}
		}
	}
	if breakAfter && pw.pageHasContent {
		return pw.turn()
	}
	return nil
}

func renderWordDocumentBody(st *ooxml.HTMLRenderState, sheet *wordStyleSheet, data []byte) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	pw := &wordPageWriter{st: st, pageNum: 1}
	if err := pw.open(); err != nil {
		return err
	}
	for tokCnt := 1; ; tokCnt++ {
		if tokCnt&4095 == 0 {
			if err := ooxml.CheckCtx(st.Ctx); err != nil {
				return err
			}
		}
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if err := handleWordBodyElement(dec, pw, sheet, se.Name.Local); err != nil {
			return err
		}
	}
	if pw.pageNum > 1 {
		return st.Write(fmt.Sprintf(`<div class="doc-page-no">%d</div></section>`, pw.pageNum))
	}
	return st.Write(`</section>`)
}

func handleWordBodyElement(dec *xml.Decoder, pw *wordPageWriter, sheet *wordStyleSheet, local string) error {
	switch local {
	case "Fallback", "del":
		_ = ooxml.SkipXMLElement(dec, local) // 跳过 AlternateContent 回退分支与修订删除段
	case "tbl":
		tblHTML, err := parseAndRenderWordTable(dec, pw.st, sheet, 0)
		if err != nil {
			return err
		}
		if err := pw.st.Write(tblHTML); err != nil {
			return err
		}
		pw.pageHasContent = true
	case "p":
		pHTML, breakBefore, breakAfter, err := parseWordParagraph(dec, pw.st, sheet, false)
		if err != nil {
			return err
		}
		return pw.writeParagraph(pHTML, breakBefore, breakAfter)
	}
	return nil
}

type wordParaParser struct {
	st          *ooxml.HTMLRenderState
	sheet       *wordStyleSheet
	themeColors ooxml.ThemeColors
	inCell      bool

	inPPr, inPBdr, inSectPr        bool
	inRun, inRPr, inT, inLink      bool
	sectBreakAfter, sectContinuous bool
	paraStyleID, runStyleID        string
	directPara                     wordParaStyle
	directList                     ooxml.WordListRef
	directRun                      wordRunStyle
	imgWidthPx                     int
	runBuf, curParaBuf             strings.Builder
	segments                       []string
	boxes                          []string // 段落里的文本框，排在段落之后
	boxDepth                       int
	err                            error
}

func (p *wordParaParser) effParaStyle() wordParaStyle {
	return p.directPara.mergeOver(p.sheet.resolveParaStyle(p.paraStyleID))
}

func (p *wordParaParser) flushRun() {
	if p.runBuf.Len() == 0 {
		return
	}
	base := p.sheet.resolveRunStyle(p.runStyleID).mergeOver(p.effParaStyle().run)
	chunk := formatWordRunChunk(p.runBuf.String(), p.directRun.mergeOver(base))
	p.runBuf.Reset()
	p.curParaBuf.WriteString(chunk)
}

func (p *wordParaParser) onStart(dec *xml.Decoder, t xml.StartElement) {
	switch t.Name.Local {
	case "Fallback", "del", "pPrChange", "rPrChange":
		_ = ooxml.SkipXMLElement(dec, t.Name.Local) // 防止双份插图、修订删文和修订前的旧格式串入正文
	case "txbxContent":
		p.err = p.readTextBox(dec)
	case "oMath", "oMathPara":
		p.writeMath(ooxml.ReadMathText(dec, t.Name.Local))
	case "chart":
		p.writeOmitted("这里有一张图表，请用默认应用查看")
	case "relIds":
		p.writeOmitted("这里有一张 SmartArt 图形，请用默认应用查看")
	case "pPr", "pBdr", "numPr", "ilvl", "numId", "pStyle", "sectPr", "type":
		p.onParaPropStart(t)
	case "hyperlink", "r", "rPr", "rStyle", "t", "tab", "br", "extent", "blip", "imagedata":
		p.onInlineStart(t)
	default:
		p.onStyleFallbackStart(t)
	}
}

func (p *wordParaParser) writeMath(text string) {
	if text == "" {
		return
	}
	p.flushRun()
	body := strings.ReplaceAll(html.EscapeString(text), "\n", "<br>")
	p.curParaBuf.WriteString(formatWordRunChunk(`<span class="doc-math">`+body+`</span>`, p.effParaStyle().run))
}

// writeOmitted 在画不出的内容原来的位置留一句提示，免得用户以为看到的是全文。
func (p *wordParaParser) writeOmitted(note string) {
	p.flushRun()
	p.curParaBuf.WriteString(`<span class="doc-img-omitted">` + html.EscapeString(note) + `</span>`)
}

func (p *wordParaParser) onParaPropStart(t xml.StartElement) {
	switch t.Name.Local {
	case "pPr":
		p.inPPr = true
	case "pBdr":
		p.inPBdr = p.inPPr
	case "numPr", "ilvl", "numId":
		if p.inPPr {
			p.directList.ApplyToken(t)
		}
	case "pStyle":
		if p.inPPr {
			p.paraStyleID = ooxml.AttrVal(t.Attr, "val")
			if tag := headingTagFromWordStyle(p.paraStyleID); tag != "" {
				p.directPara.headingTag = tag
			}
		}
	case "sectPr":
		if p.inPPr {
			p.inSectPr, p.sectBreakAfter = true, true
		}
	case "type":
		if p.inSectPr && strings.EqualFold(ooxml.AttrVal(t.Attr, "val"), "continuous") {
			p.sectContinuous = true
		}
	}
}

func (p *wordParaParser) onInlineStart(t xml.StartElement) {
	switch t.Name.Local {
	case "hyperlink":
		if rel, ok := p.st.Rels[ooxml.AttrVal(t.Attr, "id")]; ok {
			if href := ooxml.SafeHyperlink(rel.Target); href != "" {
				p.inLink = true
				p.curParaBuf.WriteString(`<a href="` + html.EscapeString(href) + `">`)
			}
		}
	case "r":
		p.inRun, p.runStyleID, p.directRun, p.imgWidthPx = true, "", wordRunStyle{}, 0
		p.runBuf.Reset()
	case "rPr":
		p.inRPr = p.inRun
	case "rStyle":
		if p.inRPr {
			p.runStyleID = ooxml.AttrVal(t.Attr, "val")
		}
	case "t":
		p.inT = p.inRun
	case "tab":
		if p.inRun {
			p.runBuf.WriteString("&emsp;")
		}
	case "br":
		if p.inRun {
			if !p.inCell && strings.EqualFold(ooxml.AttrVal(t.Attr, "type"), "page") {
				p.flushRun()
				p.segments = append(p.segments, p.curParaBuf.String())
				p.curParaBuf.Reset()
			} else {
				p.runBuf.WriteString("<br>")
			}
		}
	case "extent":
		if p.inRun {
			if cx, ok := ooxml.ParseInt64Attr(t.Attr, "cx"); ok && cx > 0 {
				if px := int(cx / 9525); px > 16 && px < 2400 {
					p.imgWidthPx = px
				}
			}
		}
	case "blip", "imagedata":
		p.curParaBuf.WriteString(renderWordInlineImageToken(p.st, t.Attr, p.imgWidthPx))
	}
}

func (p *wordParaParser) onStyleFallbackStart(t xml.StartElement) {
	if p.inRPr {
		applyWordRunPropToken(&p.directRun, t, p.themeColors)
	} else if p.inPBdr {
		applyWordBorderSide(&p.directPara.borders, t.Name.Local, t.Attr, p.themeColors)
	} else if p.inPPr && !p.inSectPr {
		applyWordParaPropToken(&p.directPara, t, p.themeColors)
	}
}

func (p *wordParaParser) onEnd(local string) (done bool) {
	switch local {
	case "t":
		p.inT = false
	case "rPr":
		p.inRPr = false
	case "r":
		if p.inRun {
			p.flushRun()
			p.inRun = false
		}
	case "hyperlink":
		if p.inLink {
			p.curParaBuf.WriteString("</a>")
			p.inLink = false
		}
	case "pBdr":
		p.inPBdr = false
	case "sectPr":
		p.inSectPr = false
	case "pPr":
		p.inPPr = false
	case "p":
		return true
	}
	return false
}

// parseWordParagraph 从 <w:p> 后读取直到 </w:p>，返回段落 HTML 及段前/段后分页标记。
func parseWordParagraph(dec *xml.Decoder, st *ooxml.HTMLRenderState, sheet *wordStyleSheet, inCell bool) (string, bool, bool, error) {
	return parseWordParagraphAt(dec, st, sheet, inCell, 0)
}

func parseWordParagraphAt(dec *xml.Decoder, st *ooxml.HTMLRenderState, sheet *wordStyleSheet, inCell bool, boxDepth int) (string, bool, bool, error) {
	p := &wordParaParser{
		boxDepth:    boxDepth,
		st:          st,
		sheet:       sheet,
		themeColors: wordThemeOf(sheet),
		inCell:      inCell,
	}
	for tokCnt := 1; ; tokCnt++ {
		if tokCnt&4095 == 0 {
			if err := ooxml.CheckCtx(st.Ctx); err != nil {
				return "", false, false, err
			}
		}
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if p.onStart(dec, t); p.err != nil {
				return "", false, false, p.err
			}
		case xml.EndElement:
			if p.onEnd(t.Name.Local) {
				pSt := p.effParaStyle()
				p.segments = append(p.segments, p.curParaBuf.String())
				pSt.list = wordListsOf(sheet).Place(p.paraStyleID, p.directList)
				rendered := formatWordParagraphSegments(p.segments, pSt, sheet, inCell) + strings.Join(p.boxes, "")
				return rendered, !inCell && pSt.pageBreakBefore, !inCell && p.sectBreakAfter && !p.sectContinuous, nil
			}
		case xml.CharData:
			if p.inRun && p.inT {
				p.runBuf.WriteString(html.EscapeString(string(t)))
			}
		}
	}
	return "", false, false, nil
}

func renderWordInlineImageToken(st *ooxml.HTMLRenderState, attrs []xml.Attr, imgWidthPx int) string {
	relID := ooxml.AttrVal(attrs, "embed")
	if relID == "" {
		relID = ooxml.AttrVal(attrs, "id")
	}
	res := ooxml.ResolveEmbeddedImageDetailed(st, st.BaseDir, st.Rels, relID)
	if res.URI != "" {
		styleAttr := ""
		if imgWidthPx > 0 {
			styleAttr = fmt.Sprintf(` style="width:%dpx"`, imgWidthPx)
		}
		return `<img class="doc-img" loading="lazy" decoding="async"` + styleAttr + ` src="` + res.URI + `" alt="">`
	}
	if res.OmittedReason != "" {
		return `<div class="doc-img-omitted">` + html.EscapeString(res.OmittedReason) + `</div>`
	}
	return ""
}

func formatWordRunChunk(chunk string, rSt wordRunStyle) string {
	if rSt.bold {
		chunk = "<strong>" + chunk + "</strong>"
	}
	if rSt.italic {
		chunk = "<em>" + chunk + "</em>"
	}
	if rSt.underline {
		chunk = "<u>" + chunk + "</u>"
	}
	if rSt.strike {
		chunk = "<s>" + chunk + "</s>"
	}
	if rSt.vertAlign == "superscript" {
		chunk = "<sup>" + chunk + "</sup>"
	} else if rSt.vertAlign == "subscript" {
		chunk = "<sub>" + chunk + "</sub>"
	}
	if css := rSt.cssStyle(); css != "" {
		chunk = `<span style="` + css + `">` + chunk + `</span>`
	}
	return chunk
}

func formatWordParagraphSegments(segments []string, pSt wordParaStyle, sheet *wordStyleSheet, inCell bool) string {
	tag := pSt.headingTag
	if tag == "" {
		tag = "p"
	}
	css := pSt.cssStyle(inCell)
	if pSt.list.Active && tag == "p" && pSt.list.Level > 0 && !pSt.indentLeftSet {
		pad := fmt.Sprintf("padding-left:%dpx", min(pSt.list.Level, 6)*18)
		if css != "" {
			css += ";" + pad
		} else {
			css = pad
		}
	}
	openTag := "<" + tag + ">"
	if css != "" {
		openTag = `<` + tag + ` style="` + css + `">`
	}
	closeTag := "</" + tag + ">"

	empty := strings.TrimSpace(strings.Join(segments, "")) == ""
	marker := wordParagraphMarker(pSt, sheet, tag, empty)
	var parts []string
	for idx, seg := range segments {
		content := strings.TrimSpace(seg)
		if content == "" && (marker == "" || idx > 0) {
			if len(segments) > 1 {
				parts = append(parts, "")
			}
			continue
		}
		if idx == 0 {
			content = marker + content
		}
		parts = append(parts, openTag+content+closeTag)
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, wordInlinePageBreakMarker)
}

func wordListsOf(sheet *wordStyleSheet) *ooxml.WordLists {
	if sheet == nil {
		return nil
	}
	return sheet.lists
}

// wordParagraphMarker 返回段落前的序号或圆点。空段落的序号照样占一个数并显示，和 Word 一致；空段落的圆点不显示。
func wordParagraphMarker(pSt wordParaStyle, sheet *wordStyleSheet, tag string, empty bool) string {
	if !pSt.list.Active {
		return ""
	}
	marker, numbered := wordListsOf(sheet).Next(pSt.list)
	if marker == "" || (!numbered && (empty || tag != "p")) {
		return ""
	}
	attrs := `class="doc-bullet"`
	if tag != "p" {
		attrs = `class="doc-num"`
	}
	if css := pSt.run.cssStyle(); css != "" {
		attrs += ` style="` + css + `"` // 序号和正文同色同字号，段落样式里没写就用默认的
	}
	return "<span " + attrs + ">" + html.EscapeString(marker) + "</span>"
}

func headingTagFromWordStyle(style string) string {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case "title", "heading1", "heading 1", "标题 1", "标题1", "1":
		return "h1"
	case "subtitle", "heading2", "heading 2", "标题 2", "标题2", "2":
		return "h2"
	case "heading3", "heading 3", "标题 3", "标题3", "3":
		return "h3"
	case "heading4", "heading 4", "标题 4", "标题4", "4":
		return "h4"
	default:
		return ""
	}
}

const wordBaseCSS = `
:root{color-scheme:light dark;--canvas:#eff1f5;--paper:#ffffff;--paper-ink:#1b1d21;--paper-line:#dde1e8;--muted:#60656f;--line:#d8dde6;--accent:#2563eb;--shadow:0 2px 10px rgba(15,23,42,0.06);}
@media(prefers-color-scheme:dark){:root{--canvas:#131519;--paper:#f8f9fb;--paper-ink:#1b1d21;--paper-line:#d8dde6;--muted:#98a0ad;--line:#2b2e36;--accent:#2563eb;--shadow:0 4px 18px rgba(0,0,0,0.36);}}
*{box-sizing:border-box;}
body{margin:0;padding:20px 24px;background:var(--canvas);color:var(--paper-ink);font:14px/1.68 -apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif;word-break:break-word;}
.doc-body{max-width:820px;margin:0 auto;display:flex;flex-direction:column;gap:18px;}
.doc-body.doc-landscape{max-width:1040px;}
.doc-page{position:relative;background:var(--paper);color:var(--paper-ink);border:1px solid var(--paper-line);border-radius:6px;padding:36px 44px 40px;box-shadow:var(--shadow);contain:layout style;}
.doc-page-lazy{content-visibility:auto;contain-intrinsic-size:auto 920px;}
.doc-page-no{position:absolute;right:18px;bottom:12px;font-size:11px;color:#8a92a0;font-variant-numeric:tabular-nums;}
.doc-hf{max-width:820px;margin:0 auto 12px;padding:8px 14px;border-bottom:1px solid var(--line);color:var(--muted);font-size:12px;}
footer.doc-hf{margin:16px auto 0;border-bottom:none;border-top:1px solid var(--line);}
h1,h2,h3,h4{margin:1.1em 0 0.45em;line-height:1.35;font-weight:600;}
h1{font-size:1.5em;}h2{font-size:1.28em;}h3{font-size:1.12em;}
p{margin:0.4em 0;}
.doc-bullet{display:inline-block;min-width:1.25em;padding-right:4px;color:#646a74;}
.doc-num{display:inline-block;margin-right:0.5em;}
.doc-math{font-family:"Cambria Math","Times New Roman",serif;}
a{color:var(--accent);text-decoration:underline;}
table{width:100%;border-collapse:collapse;margin:14px 0;font-size:13px;table-layout:auto;}
td,th{padding:6px 10px;border-bottom:1px solid var(--paper-line);vertical-align:top;text-align:left;}
th{font-weight:600;}
table.doc-tbl-styled td,table.doc-tbl-styled th{border-bottom:none;}
td p:first-child,th p:first-child{margin-top:0;}
td p:last-child,th p:last-child{margin-bottom:0;}
.doc-img{max-width:100%;height:auto;display:block;margin:10px 0;border-radius:4px;}
.doc-img-omitted{display:block;margin:10px 0;padding:10px 14px;border:1px dashed var(--paper-line);border-radius:6px;background:rgba(148,163,184,0.08);color:var(--muted);font-size:12px;}
.doc-textbox{margin:10px 0;padding:6px 12px;border:1px solid var(--paper-line);border-radius:4px;}
.doc-notes{max-width:820px;margin:18px auto 0;padding:12px 16px;border-top:1px solid var(--line);font-size:12.5px;color:var(--muted);}
.doc-notes ol{padding-left:18px;margin:6px 0;}
`
