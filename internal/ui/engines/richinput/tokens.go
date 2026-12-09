// tokens.go 实现行内词元范围扫描（@mention、裸 URL）与基于字节边界的无损 Span 着色。
// 核心入口为 FindMentionByteRanges、FindURLByteRanges 与 ApplyTokenSpans；行内链接实时转换见 tokens_link.go。
package richinput

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/theme"
)

// TokenKind 标识输入框段落内词元高亮的语义类型。
type TokenKind uint8

const (
	// TokenCommand 表示斜杠命令（/cmd）或技能触发词（$skill）。
	TokenCommand TokenKind = iota
	// TokenMention 表示文件或符号引用（@path、@"path with space"）。
	TokenMention
	// TokenURL 表示正文中的裸 HTTP/HTTPS URL。
	TokenURL
	// TokenSyntax 表示未转换的原始 Markdown 语法标记字符（柔和次级着色）。
	TokenSyntax
)

// TokenSpan 描述段落在 UTF-8 字节坐标系中的词元高亮区间 [StartByte, EndByte)。
type TokenSpan struct {
	StartByte int
	EndByte   int
	Kind      TokenKind
}

// TokenMatcher 由调用方注入，用于补充段落内的业务词元区间（如 /命令、$技能）。
type TokenMatcher func(paraIndex int, style richtext.ParagraphStyle, text string) []TokenSpan

// FindMentionByteRanges 查找段落内位于行首或空白之后的 @mention 字节范围。
// 支持 @"..."、@'...'（含转义）与 @[^\s]+，且不误匹配邮箱地址（如 a@b.com）。
func FindMentionByteRanges(text string) []TokenSpan {
	var spans []TokenSpan
	for i := 0; i < len(text); {
		if text[i] != '@' {
			_, size := utf8.DecodeRuneInString(text[i:])
			i += size
			continue
		}
		if i > 0 {
			prev, _ := utf8.DecodeLastRuneInString(text[:i])
			if !isTokenBoundaryRune(prev) {
				i++
				continue
			}
		}
		j := i + 1
		if j >= len(text) {
			break
		}
		if text[j] == '"' || text[j] == '\'' {
			quote := text[j]
			closed := -1
			for k := j + 1; k < len(text); {
				if text[k] == '\\' && k+1 < len(text) {
					k += 2
					continue
				}
				if text[k] == quote {
					closed = k
					break
				}
				_, size := utf8.DecodeRuneInString(text[k:])
				k += size
			}
			if closed > j+1 {
				spans = append(spans, TokenSpan{StartByte: i, EndByte: closed + 1, Kind: TokenMention})
				i = closed + 1
				continue
			}
			i = j + 1
			continue
		}
		r, _ := utf8.DecodeRuneInString(text[j:])
		if isTokenBoundaryRune(r) {
			i = j
			continue
		}
		k := j
		for k < len(text) {
			nr, size := utf8.DecodeRuneInString(text[k:])
			if isTokenBoundaryRune(nr) {
				break
			}
			k += size
		}
		spans = append(spans, TokenSpan{StartByte: i, EndByte: k, Kind: TokenMention})
		i = k
	}
	return spans
}

// FindURLByteRanges 查找段落内位于行首、空白或开括号后的裸 http:// 或 https:// URL，
// 并自动剔除末尾常见中英文标点。
func FindURLByteRanges(text string) []TokenSpan {
	var spans []TokenSpan
	for i := 0; i < len(text); {
		schemeLen := urlSchemePrefixLen(text[i:])
		if schemeLen == 0 {
			_, size := utf8.DecodeRuneInString(text[i:])
			i += size
			continue
		}
		if i > 0 {
			prev, _ := utf8.DecodeLastRuneInString(text[:i])
			if !isURLStartBoundary(prev) {
				i++
				continue
			}
		}
		end := i + schemeLen
		for end < len(text) {
			r, size := utf8.DecodeRuneInString(text[end:])
			if isURLHardStop(r) {
				break
			}
			end += size
		}
		end = trimTrailingURLPunct(text, i, end)
		if end > i+schemeLen {
			spans = append(spans, TokenSpan{StartByte: i, EndByte: end, Kind: TokenURL})
			i = end
			continue
		}
		i += schemeLen
	}
	return spans
}

func urlSchemePrefixLen(s string) int {
	if len(s) >= 8 && strings.EqualFold(s[:8], "https://") {
		return 8
	}
	if len(s) >= 7 && strings.EqualFold(s[:7], "http://") {
		return 7
	}
	return 0
}

func isTokenBoundaryRune(r rune) bool {
	return unicode.IsSpace(r) || r == richtext.ObjectReplacement
}

func isURLStartBoundary(r rune) bool {
	if isTokenBoundaryRune(r) {
		return true
	}
	return strings.ContainsRune("([{<（【《「『\"'", r)
}

func isURLHardStop(r rune) bool {
	if isTokenBoundaryRune(r) {
		return true
	}
	return strings.ContainsRune("<>\"'`，。；：！？（）《》【】「」『』、", r)
}

func trimTrailingURLPunct(text string, start, end int) int {
	for end > start {
		r, size := utf8.DecodeLastRuneInString(text[start:end])
		if !strings.ContainsRune(".,;:!?)]}>，。；：！？）》】", r) {
			break
		}
		// URL 内已配对的右括号（如 Wikipedia 词条）不裁剪，仅裁剪多余闭合括号。
		if r == ')' && strings.Count(text[start:end], "(") >= strings.Count(text[start:end], ")") {
			break
		}
		if r == ']' && strings.Count(text[start:end], "[") >= strings.Count(text[start:end], "]") {
			break
		}
		if r == '}' && strings.Count(text[start:end], "{") >= strings.Count(text[start:end], "}") {
			break
		}
		end -= size
	}
	return end
}

// ApplyTokenSpans 按字节边界切分并着色 spans 中的词元区间。
// 严格保持所有字符 1:1 不增不删以维持 richtext 光标映射，并跳过行内代码与已带下划线的链接 span。
func ApplyTokenSpans(spans []ui.Span, tokens []TokenSpan, codeFont string, p theme.Palette) []ui.Span {
	if len(spans) == 0 || len(tokens) == 0 {
		return spans
	}
	totalBytes := 0
	for _, s := range spans {
		totalBytes += len(s.Text)
	}
	if totalBytes == 0 {
		return spans
	}

	normalized := normalizeTokenSpans(tokens, totalBytes)
	if len(normalized) == 0 {
		return spans
	}
	// 若命令/引用词元跨越多个 span（例如 `/` 后紧贴带 Underline 的 IME 预编辑 span），
	// 避免对半截词元施加胶囊 Padding(0, 2) 撑出 `/ plan` 假空格裂隙。
	normalized = filterSplitPillTokens(spans, normalized, codeFont)
	if len(normalized) == 0 {
		return spans
	}

	out := make([]ui.Span, 0, len(spans)+len(normalized)*2)
	pos := 0
	ti := 0
	for _, sp := range spans {
		sStart := pos
		sEnd := pos + len(sp.Text)
		pos = sEnd

		rs := s.Resolve(sp.Style)
		isCode := codeFont != "" && rs.Font() != "" && rs.Font() == codeFont
		isObject := sp.ObjectWidth > 0 || sp.Text == string(richtext.ObjectReplacement)
		if len(sp.Text) == 0 || isCode || rs.Underline() || isObject {
			out = append(out, sp)
			continue
		}

		for ti < len(normalized) && normalized[ti].EndByte <= sStart {
			ti++
		}
		if ti >= len(normalized) || normalized[ti].StartByte >= sEnd {
			out = append(out, sp)
			continue
		}

		cursor := sStart
		for ti < len(normalized) && normalized[ti].StartByte < sEnd {
			tok := normalized[ti]
			ovStart := max(cursor, tok.StartByte)
			ovEnd := min(sEnd, tok.EndByte)
			relStart := ovStart - sStart
			relEnd := ovEnd - sStart
			if relStart > relEnd || !isUTF8Boundary(sp.Text, relStart) || !isUTF8Boundary(sp.Text, relEnd) {
				if tok.EndByte <= sEnd {
					ti++
					continue
				}
				break
			}
			if ovStart > cursor {
				plain := sp
				plain.Text = sp.Text[cursor-sStart : relStart]
				out = append(out, plain)
			}
			if ovEnd > ovStart {
				styled := sp
				styled.Text = sp.Text[relStart:relEnd]
				applyTokenStyle(&styled, tok.Kind, p)
				out = append(out, styled)
				cursor = ovEnd
			}
			if tok.EndByte <= sEnd {
				ti++
			} else {
				break
			}
		}
		if cursor < sEnd {
			tail := sp
			tail.Text = sp.Text[cursor-sStart:]
			out = append(out, tail)
		}
	}
	return out
}

func normalizeTokenSpans(tokens []TokenSpan, totalBytes int) []TokenSpan {
	valid := make([]TokenSpan, 0, len(tokens))
	for _, tok := range tokens {
		if tok.StartByte < 0 || tok.StartByte >= totalBytes {
			continue
		}
		end := min(tok.EndByte, totalBytes)
		if end <= tok.StartByte {
			continue
		}
		tok.EndByte = end
		valid = append(valid, tok)
	}
	if len(valid) == 0 {
		return nil
	}
	slices.SortFunc(valid, func(a, b TokenSpan) int {
		if a.StartByte != b.StartByte {
			return a.StartByte - b.StartByte
		}
		if a.Kind != b.Kind {
			return int(a.Kind) - int(b.Kind)
		}
		return b.EndByte - a.EndByte
	})
	dedup := valid[:0]
	lastEnd := 0
	for _, tok := range valid {
		if tok.StartByte < lastEnd {
			continue
		}
		dedup = append(dedup, tok)
		lastEnd = tok.EndByte
	}
	return dedup
}

func filterSplitPillTokens(spans []ui.Span, tokens []TokenSpan, codeFont string) []TokenSpan {
	if len(spans) <= 1 {
		return tokens
	}
	type spanRange struct {
		start, end int
		skippable  bool
	}
	ranges := make([]spanRange, len(spans))
	pos := 0
	for i, sp := range spans {
		rs := s.Resolve(sp.Style)
		isCode := codeFont != "" && rs.Font() != "" && rs.Font() == codeFont
		isObject := sp.ObjectWidth > 0 || sp.Text == string(richtext.ObjectReplacement)
		ranges[i] = spanRange{
			start:     pos,
			end:       pos + len(sp.Text),
			skippable: len(sp.Text) == 0 || isCode || rs.Underline() || isObject,
		}
		pos += len(sp.Text)
	}
	out := tokens[:0]
	for _, tok := range tokens {
		if tok.Kind != TokenCommand && tok.Kind != TokenMention {
			out = append(out, tok)
			continue
		}
		contained := false
		for _, r := range ranges {
			if !r.skippable && r.start <= tok.StartByte && tok.EndByte <= r.end {
				contained = true
				break
			}
		}
		if contained {
			out = append(out, tok)
		}
	}
	return out
}

func isUTF8Boundary(s string, idx int) bool {
	return idx == 0 || idx == len(s) || (idx > 0 && idx < len(s) && utf8.RuneStart(s[idx]))
}

func applyTokenStyle(sp *ui.Span, kind TokenKind, p theme.Palette) {
	switch kind {
	case TokenCommand:
		// 斜杠命令与技能词元仅保留纯净主题蓝文字，去除底色块、圆角与水平 Padding，
		// 兼顾极简清爽观感与杜绝任何 IME 组合态假空格裂隙。
		sp.Style = s.Of(sp.Style, s.TextColor(p.Accent))
	case TokenMention:
		// 显式预留水平内边距，让排版为引用词元胶囊留出空间，避免相邻词元背景在空格处重叠黏连。
		sp.Style = s.Of(sp.Style,
			s.TextColor(p.Accent),
			s.Background(p.Accent.Alpha(0.09)),
			s.Radius(p.RXS),
			s.Padding(0, 2),
		)
	case TokenURL:
		sp.Style = s.Of(sp.Style,
			s.TextColor(p.Accent),
			s.FontWeight(s.Medium),
		)
	case TokenSyntax:
		sp.Style = s.Of(sp.Style, s.TextColor(p.InkFaint))
	}
}
