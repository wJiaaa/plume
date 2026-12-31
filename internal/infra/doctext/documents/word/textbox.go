// textbox.go 渲染段落里的文本框：框内有自己的段落和表格，读完后回到外层段落继续。
package word

import (
	"encoding/xml"
	"io"
	"strings"

	"plume/internal/infra/doctext/documents/ooxml"
)

// maxTextBoxDepth 限制文本框层层嵌套的深度；Word 自己不允许嵌套，更深的只会来自恶意文件。
const maxTextBoxDepth = 4

// readTextBox 从 <w:txbxContent> 后读到对应结束标签，把内容作为独立的框追加到当前段落之后。
func (p *wordParaParser) readTextBox(dec *xml.Decoder) error {
	if p.boxDepth >= maxTextBoxDepth {
		return ooxml.SkipXMLElement(dec, "txbxContent")
	}
	var body strings.Builder
	for tokCnt := 1; ; tokCnt++ {
		if tokCnt&4095 == 0 {
			if err := ooxml.CheckCtx(p.st.Ctx); err != nil {
				return err
			}
		}
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil // 文件残缺时保留已读到的内容，外层会在同一处停下
		}
		if end, ok := tok.(xml.EndElement); ok && end.Name.Local == "txbxContent" {
			break
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		var part string
		switch start.Name.Local {
		case "Fallback", "del":
			err = ooxml.SkipXMLElement(dec, start.Name.Local)
		case "p":
			// 框内不分页，所以按单元格内的段落渲染。
			part, _, _, err = parseWordParagraphAt(dec, p.st, p.sheet, true, p.boxDepth+1)
		case "tbl":
			part, err = parseAndRenderWordTable(dec, p.st, p.sheet, 1)
		}
		if err != nil {
			return err
		}
		body.WriteString(part)
	}
	if body.Len() > 0 {
		p.boxes = append(p.boxes, `<div class="doc-textbox">`+body.String()+`</div>`)
	}
	return nil
}
