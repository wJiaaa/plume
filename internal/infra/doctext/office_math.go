// office_math.go 把 Office 公式（OMML）转写成一行文字给模型读，保住分数、上下标、根号的意思。
package doctext

import (
	"encoding/xml"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxMathDepth 限制公式层层嵌套的深度，更深的部分跳过，防止恶意文件撑爆调用栈。
const maxMathDepth = 48

type mathNode struct {
	name  string
	text  string
	ratio bool // 最外层是没加括号的分数，和别的符号紧挨着时要补括号
}

// readMathText 从 <m:oMath> 或 <m:oMathPara> 的开始标签之后读到对应结束标签，返回线性写法，
// 如 (a+b)/(2c)、x^2。同一段里的多个公式用换行分开。
// 预览侧的 documents/ooxml/math.go 是同一套规则：两个包按依赖约束互不引用，改动时两边一起改，
// documents 包的 TestWordMathKeepsMeaning 用同一张表核对两边。
func readMathText(dec *xml.Decoder, local string) string {
	return readMathNode(dec, local, 0).text
}

func readMathNode(dec *xml.Decoder, name string, depth int) mathNode {
	if depth > maxMathDepth {
		_ = dec.Skip() // 文件残缺时后续读取会在同一处停下，这里不用再报
		return mathNode{name: name}
	}
	props := map[string]string{}
	var kids []mathNode
	for {
		tok, err := dec.Token()
		if err != nil {
			return composeMath(name, kids, props)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			local := t.Name.Local
			switch {
			case local == "del" || local == "Fallback":
				_ = dec.Skip() // 已删修订和兼容副本；残缺同上
			case strings.HasSuffix(local, "Pr"):
				readMathProps(dec, props)
			default:
				kids = append(kids, readMathNode(dec, local, depth+1))
			}
		case xml.CharData:
			if name == "t" {
				kids = append(kids, mathNode{text: string(t)})
			}
		case xml.EndElement:
			return composeMath(name, kids, props)
		}
	}
}

func readMathProps(dec *xml.Decoder, props map[string]string) {
	for depth := 1; depth > 0; {
		tok, err := dec.Token()
		if err != nil {
			return
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			props[t.Name.Local] = xmlAttr(t.Attr, "val")
		case xml.EndElement:
			depth--
		}
	}
}

func composeMath(name string, kids []mathNode, props map[string]string) mathNode {
	arg := func(part string) string {
		for _, k := range kids {
			if k.name == part {
				return k.text
			}
		}
		return ""
	}
	list := func(part, sep string) string {
		var items []string
		for _, k := range kids {
			if k.name == part {
				items = append(items, k.text)
			}
		}
		return strings.Join(items, sep)
	}
	prop := func(key, fallback string) string {
		if v, ok := props[key]; ok {
			return v
		}
		return fallback
	}
	script := func(mark, part string) string {
		if text := arg(part); text != "" {
			return mark + mathOperand(text)
		}
		return ""
	}

	out := mathNode{name: name}
	switch name {
	case "f":
		if prop("type", "") == "noBar" {
			out.text = arg("num") + "; " + arg("den")
			break
		}
		out.text, out.ratio = mathOperand(arg("num"))+"/"+mathOperand(arg("den")), true
	case "sSup", "sSub", "sSubSup":
		out.text = mathOperand(arg("e")) + script("_", "sub") + script("^", "sup")
	case "sPre":
		out.text = script("_", "sub") + script("^", "sup") + arg("e")
	case "limLow":
		out.text = arg("e") + script("_", "lim")
	case "limUpp":
		out.text = arg("e") + script("^", "lim")
	case "rad":
		out.text = "√"
		if deg := arg("deg"); deg != "" {
			out.text += "[" + deg + "]"
		}
		out.text += mathBracket(arg("e"))
	case "nary":
		out.text = prop("chr", "∫") + script("_", "sub") + script("^", "sup") + mathBracket(arg("e"))
	case "func":
		out.text = arg("fName") + mathBracket(arg("e"))
	case "d":
		out.text = prop("begChr", "(") + list("e", prop("sepChr", "|")) + prop("endChr", ")")
	case "m":
		out.text = "[" + list("mr", "; ") + "]"
	case "mr":
		out.text = list("e", ", ")
	case "eqArr":
		out.text = list("e", "; ")
	case "acc":
		out.text = mathOperand(arg("e")) + prop("chr", "\u0302")
	case "bar":
		mark := "\u0332"
		if prop("pos", "bot") == "top" {
			mark = "\u0305"
		}
		out.text = mathOperand(arg("e")) + mark
	case "oMathPara":
		out.text = list("oMath", "\n")
	default:
		out.text, out.ratio = joinMath(kids)
	}
	return out
}

// joinMath 依次拼接。分数和字母、数字、括号紧挨着时补括号：a/b 后面跟 x 直接拼成 a/bx，意思就变了。
func joinMath(kids []mathNode) (string, bool) {
	parts := make([]mathNode, 0, len(kids))
	for _, k := range kids {
		if k.text != "" {
			parts = append(parts, k)
		}
	}
	if len(parts) == 1 {
		return parts[0].text, parts[0].ratio
	}
	var b strings.Builder
	for i, k := range parts {
		if k.ratio {
			var before, after rune
			if i > 0 {
				before, _ = utf8.DecodeLastRuneInString(parts[i-1].text)
			}
			if i < len(parts)-1 {
				after, _ = utf8.DecodeRuneInString(parts[i+1].text)
			}
			if mathTight(before) || mathTight(after) || before == '/' || before == '÷' {
				k.text = "(" + k.text + ")"
			}
		}
		b.WriteString(k.text)
	}
	return b.String(), false
}

func mathTight(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("()[]{}√∫∑∏", r)
}

// mathOperand 给分子、底数、指数这类操作数按需加括号：单个符号和纯数字不加。
func mathOperand(s string) string {
	base := strings.TrimRightFunc(s, func(r rune) bool { return unicode.Is(unicode.Mn, r) })
	if utf8.RuneCountInString(base) <= 1 || strings.Trim(s, "0123456789.") == "" {
		return s
	}
	return mathBracket(s)
}

func mathBracket(s string) string {
	if s == "" || mathEnclosed(s) {
		return s
	}
	return "(" + s + ")"
}

// mathEnclosed 判断整串是否已经被同一对圆括号包住；(a)(b) 不算。
func mathEnclosed(s string) bool {
	if !strings.HasPrefix(s, "(") || !strings.HasSuffix(s, ")") {
		return false
	}
	depth := 0
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth == 0 {
			return i == len(s)-1
		}
	}
	return false
}
