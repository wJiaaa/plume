// verify_tsx_lexer.go 为外部 TSX 静态安全扫描器提供 JS/TS 注释剥离、模板字面量插值扫描、引号/花括号平衡与关键字词法辅助函数。
package trust

import "strings"

func findFromClause(src string, start int) (int, bool) {
	depth := 0
	for i := start; i < len(src); {
		c := src[i]
		if c == '\'' || c == '"' {
			i = skipPlainQuoted(src, i)
			continue
		}
		if c == '`' {
			i = skipTemplateLiteral(src, i)
			continue
		}
		if c == ';' || (c == '\n' && depth == 0 && i > start && looksLikeStmtBreak(src, start, i)) {
			return 0, false
		}
		switch c {
		case '{', '(', '[':
			depth++
			i++
		case '}', ')', ']':
			if depth > 0 {
				depth--
			}
			i++
		default:
			if depth == 0 && hasKeywordAt(src, i, "from") {
				return i, true
			}
			i++
		}
	}
	return 0, false
}

func looksLikeStmtBreak(src string, start, nl int) bool {
	seg := strings.TrimSpace(src[start:nl])
	if seg == "" {
		return false
	}
	last := seg[len(seg)-1]
	if last == ',' || last == '{' || last == '(' || last == '}' {
		return false
	}
	for _, kw := range []string{"const", "let", "var", "function", "class", "default", "interface", "enum"} {
		if strings.HasPrefix(seg, kw+" ") || strings.HasPrefix(seg, kw+"\t") || seg == kw {
			return true
		}
	}
	return false
}

func stripJSComments(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	stripJSCommentsInto(&b, src)
	return b.String()
}

func stripJSCommentsInto(b *strings.Builder, src string) {
	n := len(src)
	for i := 0; i < n; {
		c := src[i]
		if c == '\'' || c == '"' {
			end := skipPlainQuoted(src, i)
			b.WriteString(src[i:end])
			i = end
			continue
		}
		if c == '`' {
			i = stripTemplateLiteralCommentsInto(b, src, i)
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '/' {
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				if src[i] == '\n' {
					b.WriteByte('\n')
				}
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(c)
		i++
	}
}

func stripTemplateLiteralCommentsInto(b *strings.Builder, src string, start int) int {
	n := len(src)
	b.WriteByte('`')
	i := start + 1
	for i < n {
		if src[i] == '\\' && i+1 < n {
			b.WriteString(src[i : i+2])
			i += 2
			continue
		}
		if src[i] == '`' {
			b.WriteByte('`')
			return i + 1
		}
		if src[i] == '$' && i+1 < n && src[i+1] == '{' {
			b.WriteString("${")
			exprStart := i + 2
			exprEnd := findMatchingBrace(src, exprStart)
			stripJSCommentsInto(b, src[exprStart:exprEnd])
			if exprEnd < n {
				b.WriteByte('}')
				i = exprEnd + 1
			} else {
				i = n
			}
			continue
		}
		b.WriteByte(src[i])
		i++
	}
	return n
}

func skipPlainQuoted(src string, start int) int {
	quote := src[start]
	i := start + 1
	for i < len(src) {
		if src[i] == '\\' {
			i += 2
			continue
		}
		if src[i] == quote {
			return i + 1
		}
		i++
	}
	return len(src)
}

func skipTemplateLiteral(src string, start int) int {
	n := len(src)
	i := start + 1
	for i < n {
		if src[i] == '\\' {
			i += 2
			continue
		}
		if src[i] == '`' {
			return i + 1
		}
		if src[i] == '$' && i+1 < n && src[i+1] == '{' {
			exprEnd := findMatchingBrace(src, i+2)
			if exprEnd < n {
				i = exprEnd + 1
			} else {
				return n
			}
			continue
		}
		i++
	}
	return n
}

func findMatchingBrace(src string, start int) int {
	n := len(src)
	depth := 1
	for i := start; i < n; {
		c := src[i]
		if c == '\'' || c == '"' {
			i = skipPlainQuoted(src, i)
			continue
		}
		if c == '`' {
			i = skipTemplateLiteral(src, i)
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '/' {
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
			continue
		}
		switch c {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return n
}

func readQuotedString(src string, start int) (string, int) {
	end := skipPlainQuoted(src, start)
	if end <= start+1 {
		return "", end
	}
	return src[start+1 : end-1], end
}

func skipSpaces(src string, i int) int {
	for i < len(src) && (src[i] == ' ' || src[i] == '\t' || src[i] == '\r' || src[i] == '\n') {
		i++
	}
	return i
}

func hasKeywordAt(src string, pos int, kw string) bool {
	if pos < 0 || pos+len(kw) > len(src) || src[pos:pos+len(kw)] != kw {
		return false
	}
	if pos > 0 && isIdentPart(src[pos-1]) {
		return false
	}
	end := pos + len(kw)
	if end < len(src) && isIdentPart(src[end]) {
		return false
	}
	return true
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}
