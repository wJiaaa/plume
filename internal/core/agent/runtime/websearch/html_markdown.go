// html_markdown.go 基于 golang.org/x/net/html 标准 HTML5 分词器将不可信网页转为简洁 Markdown：
// 正确处理自闭合/嵌套噪声标签，保留并转义安全 http(s) 超链接，原样保护代码块缩进与行内对齐空白，且严格保证线性内存与时间复杂度。
package websearch

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	xhtml "golang.org/x/net/html"
)

const maxHTMLDepth = 64

// htmlDropTags 列出整段内容均属非正文噪声且成对出现的元素。
var htmlDropTags = map[string]bool{
	"script":   true,
	"style":    true,
	"noscript": true,
	"svg":      true,
	"canvas":   true,
	"template": true,
	"iframe":   true,
	"object":   true,
	"nav":      true,
}

var htmlBlockTags = map[string]bool{
	"p": true, "div": true, "section": true, "article": true,
	"header": true, "footer": true, "main": true, "aside": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"blockquote": true, "pre": true, "table": true, "ul": true, "ol": true,
	"dl": true, "form": true, "figure": true, "hr": true,
}

var (
	htmlSpaceRe        = regexp.MustCompile(`\s+`)
	htmlTrailSpaceNLRe = regexp.MustCompile(`[ \t]+\n`)
	htmlMultiBlankNLRe = regexp.MustCompile(`\n{3,}`)
	htmlInnerSpacesRe  = regexp.MustCompile(`(\S)[ \t]{2,}`)
)

type listFrame struct {
	ordered bool
	count   int
}

type linkFrame struct {
	href string
	text strings.Builder
}

type htmlMDConverter struct {
	out           strings.Builder
	prose         []byte
	preBuf        strings.Builder
	preDepth      int
	preInCell     bool
	headerPending bool
	row           []string
	cell          *strings.Builder
	lists         []listFrame
	links         []*linkFrame
	dropping      string
	dropDepth     int
}

// HTMLToMarkdown 将不可信网页 HTML 转换为简洁易读的 Markdown 文本。
// 使用合规 HTML5 分词器处理自闭合标签与实体转义，并对嵌套与块边界保持线性复杂度。
func HTMLToMarkdown(rawHTML string) string {
	conv := &htmlMDConverter{}
	z := xhtml.NewTokenizer(strings.NewReader(rawHTML))
	for {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			break
		}
		conv.consume(tt, z)
	}
	return conv.finish()
}

func (c *htmlMDConverter) consume(tt xhtml.TokenType, z *xhtml.Tokenizer) {
	switch tt {
	case xhtml.TextToken:
		c.handleText(string(z.Text()))
	case xhtml.SelfClosingTagToken:
		nameBytes, _ := z.TagName()
		name := strings.ToLower(string(nameBytes))
		// HTML5 中 <script/>/<style/> 并非真正自闭合，tokenizer 会继续以 rawtext 解析直至闭合标签；
		// 跳过 NextIsNotRawText 并按开始标签置位 dropping，避免脚本/样式正文泄漏到输出。
		if name == "script" || name == "style" {
			c.handleStartTag(name, "")
			return
		}
		// 其余如 <svg/>/<iframe/> 需显式退出 rawtext，避免误吞后续正文。
		z.NextIsNotRawText()
		c.handleSelfClosingTag(name)
	case xhtml.StartTagToken:
		nameBytes, hasAttr := z.TagName()
		name := strings.ToLower(string(nameBytes))
		href := ""
		if name == "a" && hasAttr {
			href = readLinkHrefAttr(z)
		}
		c.handleStartTag(name, href)
	case xhtml.EndTagToken:
		nameBytes, _ := z.TagName()
		c.handleEndTag(strings.ToLower(string(nameBytes)))
	}
}

func readLinkHrefAttr(z *xhtml.Tokenizer) string {
	for {
		k, v, more := z.TagAttr()
		if strings.EqualFold(string(k), "href") {
			return safeMarkdownLinkHref(string(v))
		}
		if !more {
			return ""
		}
	}
}

func safeMarkdownLinkHref(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n<>") {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return ""
	}
	// 对合法 URL 中的圆括号做百分号编码，既保留 Wikipedia 等合法链接又杜绝破坏 Markdown 链接语法。
	escaped := strings.ReplaceAll(trimmed, "(", "%28")
	return strings.ReplaceAll(escaped, ")", "%29")
}

func escapeMarkdownLinkLabel(label string) string {
	label = strings.ReplaceAll(label, `[`, `\[`)
	return strings.ReplaceAll(label, `]`, `\]`)
}

func (c *htmlMDConverter) handleText(text string) {
	if c.dropping != "" || text == "" {
		return
	}
	if c.preDepth > 0 {
		c.preBuf.WriteString(text)
		return
	}
	cleaned := htmlSpaceRe.ReplaceAllString(text, " ")
	if strings.TrimSpace(cleaned) == "" {
		c.writeSpaceIfNeeded()
		return
	}
	if c.atLineStart() {
		cleaned = strings.TrimLeft(cleaned, " ")
	}
	c.write(cleaned)
}

func (c *htmlMDConverter) handleSelfClosingTag(name string) {
	if c.dropping != "" {
		return
	}
	if c.preDepth > 0 {
		if name == "br" {
			c.preBuf.WriteByte('\n')
		}
		return
	}
	switch name {
	case "br":
		if c.cell != nil {
			c.cell.WriteString(" ")
		} else {
			c.newline()
		}
	case "hr":
		c.flushLinks()
		c.blankLine()
		c.write("---")
		c.blankLine()
	}
}

func (c *htmlMDConverter) handleStartTag(name, href string) {
	if c.dropping != "" {
		if name == c.dropping {
			c.dropDepth++
		}
		return
	}
	if htmlDropTags[name] {
		c.dropping = name
		c.dropDepth = 1
		return
	}
	if c.preDepth > 0 {
		c.handleStartTagInPre(name)
		return
	}
	if c.handleTableOrListStart(name) {
		return
	}
	c.handleInlineOrBlockStart(name, href)
}

func (c *htmlMDConverter) handleStartTagInPre(name string) {
	switch name {
	case "pre":
		c.preDepth++
	case "br":
		c.preBuf.WriteByte('\n')
	}
}

func (c *htmlMDConverter) handleTableOrListStart(name string) bool {
	switch name {
	case "ul", "ol":
		c.flushLinks()
		if len(c.lists) < maxHTMLDepth {
			c.lists = append(c.lists, listFrame{ordered: name == "ol"})
		}
		c.blankLine()
		return true
	case "li":
		c.flushLinks()
		c.startListItem()
		return true
	case "table":
		c.flushLinks()
		c.headerPending = false
		c.blankLine()
		return true
	case "tr":
		c.flushLinks()
		// HTML5 允许省略 </tr>，新 <tr> 开始前先刷出上一行避免丢行。
		c.flushTableRow()
		return true
	case "th":
		c.flushLinks()
		c.endTableCell()
		c.cell = &strings.Builder{}
		c.headerPending = true
		return true
	case "td":
		c.flushLinks()
		c.endTableCell()
		c.cell = &strings.Builder{}
		return true
	}
	return false
}

func (c *htmlMDConverter) handleInlineOrBlockStart(name, href string) {
	switch name {
	case "a":
		// 禁止嵌套链接损坏 Markdown 语法：已有未闭合 <a> 时先收尾前一个。
		c.flushLinks()
		c.links = append(c.links, &linkFrame{href: href})
	case "h1", "h2", "h3", "h4", "h5", "h6":
		c.flushLinks()
		c.blankLine()
		c.write(strings.Repeat("#", int(name[1]-'0')) + " ")
	case "blockquote":
		c.flushLinks()
		c.blankLine()
		c.write("> ")
	case "pre":
		c.flushLinks()
		c.enterPre()
		c.preDepth = 1
	case "hr":
		c.flushLinks()
		c.blankLine()
		c.write("---")
		c.blankLine()
	case "br":
		if c.cell != nil {
			c.cell.WriteString(" ")
		} else {
			c.newline()
		}
	default:
		if htmlBlockTags[name] {
			c.flushLinks()
			c.blankLine()
		}
	}
}

func (c *htmlMDConverter) handleEndTag(name string) {
	if c.dropping != "" {
		if name == c.dropping {
			c.dropDepth--
			if c.dropDepth <= 0 {
				c.dropping = ""
				c.dropDepth = 0
			}
		}
		return
	}
	if c.preDepth > 0 {
		if name == "pre" {
			c.preDepth--
			if c.preDepth == 0 {
				c.exitPre()
			}
		}
		return
	}
	switch name {
	case "a":
		c.endLink()
	case "th", "td":
		c.flushLinks()
		c.endTableCell()
	case "tr":
		c.flushLinks()
		c.flushTableRow()
	case "table":
		c.flushLinks()
		c.flushTableRow()
		c.blankLine()
	case "ul", "ol":
		c.flushLinks()
		if len(c.lists) > 0 {
			c.lists = c.lists[:len(c.lists)-1]
		}
		c.blankLine()
	case "li":
		c.flushLinks()
		c.newline()
	default:
		if htmlBlockTags[name] {
			c.flushLinks()
			c.blankLine()
		}
	}
}

func (c *htmlMDConverter) startListItem() {
	c.newline()
	if len(c.lists) == 0 {
		c.write("- ")
		return
	}
	depth := len(c.lists) - 1
	frame := &c.lists[depth]
	frame.count++
	indent := strings.Repeat("  ", depth)
	if frame.ordered {
		c.write(fmt.Sprintf("%s%d. ", indent, frame.count))
	} else {
		c.write(indent + "- ")
	}
}

func (c *htmlMDConverter) flushLinks() {
	for len(c.links) > 0 {
		c.endLink()
	}
}

func (c *htmlMDConverter) endLink() {
	if len(c.links) == 0 {
		return
	}
	frame := c.links[len(c.links)-1]
	c.links = c.links[:len(c.links)-1]
	label := strings.TrimSpace(htmlSpaceRe.ReplaceAllString(frame.text.String(), " "))
	if label == "" {
		return
	}
	if frame.href != "" && label != frame.href {
		c.write("[" + escapeMarkdownLinkLabel(label) + "](" + frame.href + ")")
		return
	}
	c.write(label)
}

func (c *htmlMDConverter) endTableCell() {
	if c.cell == nil {
		return
	}
	val := strings.TrimSpace(htmlSpaceRe.ReplaceAllString(c.cell.String(), " "))
	val = strings.ReplaceAll(val, "|", `\|`)
	c.row = append(c.row, val)
	c.cell = nil
}

func (c *htmlMDConverter) flushTableRow() {
	c.endTableCell()
	if len(c.row) == 0 {
		return
	}
	c.prose = append(c.prose, "| "+strings.Join(c.row, " | ")+" |\n"...)
	if c.headerPending {
		seps := make([]string, len(c.row))
		for i := range seps {
			seps[i] = "---"
		}
		c.prose = append(c.prose, "| "+strings.Join(seps, " | ")+" |\n"...)
		c.headerPending = false
	}
	c.row = c.row[:0]
}

func (c *htmlMDConverter) enterPre() {
	c.preBuf.Reset()
	if c.cell != nil {
		c.preInCell = true
		return
	}
	c.preInCell = false
	c.blankLine()
	c.flushProseToOut(true)
}

func (c *htmlMDConverter) exitPre() {
	code := strings.Trim(c.preBuf.String(), "\r\n")
	c.preBuf.Reset()
	if c.preInCell {
		c.preInCell = false
		flat := strings.TrimSpace(htmlSpaceRe.ReplaceAllString(code, " "))
		if flat != "" && c.cell != nil {
			if c.cell.Len() > 0 {
				c.cell.WriteByte(' ')
			}
			c.cell.WriteString(wrapInlineCode(flat))
		}
		return
	}
	if c.out.Len() > 0 && !strings.HasSuffix(c.out.String(), "\n\n") {
		if strings.HasSuffix(c.out.String(), "\n") {
			c.out.WriteByte('\n')
		} else {
			c.out.WriteString("\n\n")
		}
	}
	fence := codeFenceFor(code)
	c.out.WriteString(fence)
	c.out.WriteByte('\n')
	c.out.WriteString(code)
	if !strings.HasSuffix(code, "\n") {
		c.out.WriteByte('\n')
	}
	c.out.WriteString(fence)
	c.out.WriteString("\n\n")
}

func longestBacktickRun(s string) int {
	best, cur := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			cur++
			if cur > best {
				best = cur
			}
		} else {
			cur = 0
		}
	}
	return best
}

func codeFenceFor(code string) string {
	return strings.Repeat("`", max(3, longestBacktickRun(code)+1))
}

func wrapInlineCode(code string) string {
	delim := strings.Repeat("`", longestBacktickRun(code)+1)
	if strings.HasPrefix(code, "`") || strings.HasSuffix(code, "`") {
		return delim + " " + code + " " + delim
	}
	return delim + code + delim
}

func (c *htmlMDConverter) write(s string) {
	if len(c.links) > 0 {
		c.links[len(c.links)-1].text.WriteString(s)
		return
	}
	if c.cell != nil {
		c.cell.WriteString(s)
		return
	}
	c.prose = append(c.prose, s...)
}

func (c *htmlMDConverter) writeSpaceIfNeeded() {
	if len(c.links) > 0 {
		cur := c.links[len(c.links)-1].text.String()
		if cur == "" || strings.HasSuffix(cur, " ") || strings.HasSuffix(cur, "\n") {
			return
		}
		c.write(" ")
		return
	}
	if c.cell != nil {
		cur := c.cell.String()
		if cur == "" || strings.HasSuffix(cur, " ") || strings.HasSuffix(cur, "\n") {
			return
		}
		c.write(" ")
		return
	}
	if len(c.prose) == 0 {
		return
	}
	last := c.prose[len(c.prose)-1]
	if last == ' ' || last == '\n' {
		return
	}
	c.prose = append(c.prose, ' ')
}

func (c *htmlMDConverter) atLineStart() bool {
	if len(c.links) > 0 {
		return c.links[len(c.links)-1].text.Len() == 0
	}
	if c.cell != nil {
		return c.cell.Len() == 0
	}
	n := len(c.prose)
	if n == 0 || c.prose[n-1] == '\n' {
		return true
	}
	if n >= 2 && c.prose[n-1] == ' ' {
		prev := c.prose[n-2]
		return prev == '#' || prev == '-' || prev == '>'
	}
	return false
}

func (c *htmlMDConverter) newline() {
	if len(c.links) > 0 || c.cell != nil {
		return
	}
	if len(c.prose) > 0 && c.prose[len(c.prose)-1] != '\n' {
		c.prose = append(c.prose, '\n')
	}
}

// blankLine 原地裁剪行尾空格并补齐段落空行，摊销复杂度 O(1)，杜绝重复 Reset+全量拷贝引发 O(N²) DoS。
func (c *htmlMDConverter) blankLine() {
	if len(c.links) > 0 || c.cell != nil {
		return
	}
	for len(c.prose) > 0 && (c.prose[len(c.prose)-1] == ' ' || c.prose[len(c.prose)-1] == '\t') {
		c.prose = c.prose[:len(c.prose)-1]
	}
	n := len(c.prose)
	if n == 0 {
		return
	}
	if n >= 2 && c.prose[n-1] == '\n' && c.prose[n-2] == '\n' {
		return
	}
	if c.prose[n-1] == '\n' {
		c.prose = append(c.prose, '\n')
	} else {
		c.prose = append(c.prose, '\n', '\n')
	}
}

// flushProseToOut 仅对正文段落执行行尾去空格与多余空行归一，绝不触碰已落入 c.out 的代码块原文。
func (c *htmlMDConverter) flushProseToOut(keepTrailingGap bool) {
	if len(c.prose) == 0 {
		return
	}
	s := normalizeProseMarkdown(string(c.prose))
	c.prose = c.prose[:0]
	if s == "" {
		return
	}
	if c.out.Len() > 0 && !strings.HasSuffix(c.out.String(), "\n\n") {
		if strings.HasSuffix(c.out.String(), "\n") {
			c.out.WriteByte('\n')
		} else {
			c.out.WriteString("\n\n")
		}
	}
	c.out.WriteString(s)
	if keepTrailingGap {
		c.out.WriteString("\n\n")
	}
}

func normalizeProseMarkdown(raw string) string {
	s := htmlTrailSpaceNLRe.ReplaceAllString(raw, "\n")
	s = htmlMultiBlankNLRe.ReplaceAllString(s, "\n\n")
	s = htmlInnerSpacesRe.ReplaceAllString(s, "$1 ")
	return strings.TrimSpace(s)
}

func (c *htmlMDConverter) finish() string {
	if c.preDepth > 0 {
		c.preDepth = 0
		c.exitPre()
	}
	c.flushLinks()
	c.flushTableRow()
	c.flushProseToOut(false)
	return strings.TrimSpace(c.out.String())
}
