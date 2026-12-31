// formula_text.go 整理表格里的公式原文：没有存结果的公式直接显示原文，不求值。
package doctext

import (
	"encoding/xml"
	"regexp"
	"strconv"
	"strings"
)

// SheetFormulas 记住一张表里的共享公式，把只写了编号的单元格还原成自己的公式原文。
type SheetFormulas struct {
	shared map[string]sharedFormula
}

type sharedFormula struct {
	text     string
	row, col int
}

// Text 返回单元格的公式原文（带等号）。shareID 是共享公式的编号，没有就传空；row、col 都从 0 数。
func (f *SheetFormulas) Text(body, shareID string, row, col int) string {
	body = strings.TrimSpace(body)
	if shareID != "" {
		if body != "" {
			if f.shared == nil {
				f.shared = map[string]sharedFormula{}
			}
			f.shared[shareID] = sharedFormula{text: body, row: row, col: col}
		} else if base, ok := f.shared[shareID]; ok {
			body = shiftFormulaRefs(base.text, row-base.row, col-base.col)
		}
	}
	if body == "" {
		return ""
	}
	return "=" + body
}

var formulaRefRe = regexp.MustCompile(`"(?:[^"]|"")*"|'(?:[^']|'')*'|[0-9]+(?:\.[0-9]*)?(?:[Ee][+-]?[0-9]+)?|[A-Za-z_][A-Za-z0-9_.]*\(|\$?[A-Za-z]{1,3}\$?[0-9]+\b|[A-Za-z_\\][A-Za-z0-9_.\\]*`)

var formulaCellRe = regexp.MustCompile(`^(\$?)([A-Za-z]{1,3})(\$?)([0-9]+)$`)

// shiftFormulaRefs 把公式里的相对引用挪动指定的行列数；字符串、表名、函数名和带 $ 的部分不动。
func shiftFormulaRefs(text string, dRow, dCol int) string {
	return formulaRefRe.ReplaceAllStringFunc(text, func(tok string) string {
		m := formulaCellRe.FindStringSubmatch(tok)
		if m == nil {
			return tok
		}
		colName, rowText := m[2], m[4]
		if m[1] == "" {
			col := parseExcelColIndex(colName) + dCol
			if col < 0 {
				return "#REF!"
			}
			colName = excelColName(col)
		}
		if m[3] == "" {
			row, err := strconv.Atoi(rowText)
			if err != nil || row+dRow < 1 {
				return "#REF!"
			}
			rowText = strconv.Itoa(row + dRow)
		}
		return m[1] + colName + m[3] + rowText
	})
}

func excelColName(col int) string {
	name := ""
	for n := col + 1; n > 0; n = (n - 1) / 26 {
		name = string(rune('A'+(n-1)%26)) + name
	}
	return name
}

var odfRefRe = regexp.MustCompile(`\[([^\]"]*)\]`)

// ODFFormulaText 从单元格属性里取没有算过的公式，改写成表格里常见的写法：of:=[.C2]*[.D2] 变成 =C2*D2。
// 写了结果类型的单元格是算过的，结果为空也返回空。
func ODFFormulaText(attrs []xml.Attr) string {
	if xmlAttr(attrs, "value-type") != "" {
		return ""
	}
	return odfFormulaText(xmlAttr(attrs, "formula"))
}

func odfFormulaText(raw string) string {
	text := strings.TrimSpace(raw)
	if head, rest, ok := strings.Cut(text, ":"); ok && strings.HasPrefix(rest, "=") {
		if head == "of" || head == "oooc" || head == "msoxl" {
			text = rest
		}
	}
	if !strings.HasPrefix(text, "=") {
		return ""
	}
	return odfRefRe.ReplaceAllStringFunc(text, func(ref string) string {
		parts := strings.Split(ref[1:len(ref)-1], ":")
		for i, part := range parts {
			parts[i] = strings.TrimPrefix(part, ".")
		}
		return strings.Join(parts, ":")
	})
}
