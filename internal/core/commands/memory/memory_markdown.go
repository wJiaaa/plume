// memory_markdown.go 按行解析并修改 learned.md / USER_MEMORY.md：程序只增删自己变更的条目，
// 用户手写的标题、空行、段落、表格与换行风格逐字节保留。
package memory

import (
	"slices"
	"strings"
)

const utf8BOM = "\uFEFF"

// markdownItem 是 Markdown 里的一条记忆，占用 [start, end) 行。
type markdownItem struct {
	content string
	start   int
	end     int
}

// normalizeMarkdownText 去掉 BOM 并统一换行，供解析与哈希使用；写回文件时仍以原文为准。
func normalizeMarkdownText(raw string) string {
	return strings.ReplaceAll(strings.TrimPrefix(raw, utf8BOM), "\r\n", "\n")
}

// scanMarkdownItems 从已去掉换行符的行里识别条目：列表项、普通段落行与表格行各算一条，标题与空行不算。
func scanMarkdownItems(lines []string) []markdownItem {
	var items []markdownItem
	open := false
	for i, line := range lines {
		if open {
			// 因为外部编辑器常会去掉空行的缩进空格，所以空行先跳过，后面仍有缩进续行时才并回同一条。
			if line == "" {
				continue
			}
			cont, ok := strings.CutPrefix(line, "  ")
			if !ok {
				cont, ok = strings.CutPrefix(line, "\t")
			}
			if ok {
				cur := &items[len(items)-1]
				cur.content += strings.Repeat("\n", i-cur.end+1) + cont
				cur.end = i + 1
				continue
			}
		}
		open = false
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		item := trimmed
		if rest, ok := strings.CutPrefix(line, "- "); ok {
			item = rest
		} else if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
			item = strings.TrimSpace(trimmed[2:])
		}
		if strings.TrimSpace(item) == "" {
			continue
		}
		items = append(items, markdownItem{content: item, start: i, end: i + 1})
		open = true
	}
	return items
}

func parseLearnedMarkdown(raw string) []string {
	items := scanMarkdownItems(strings.Split(normalizeMarkdownText(raw), "\n"))
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.content)
	}
	return out
}

// entriesInMarkdown 返回正文已经出现在 raw 里的条目，作为下一次写回时的对照基线。
func entriesInMarkdown(raw string, entries []Entry) []Entry {
	keys := make(map[string]bool)
	for _, content := range parseLearnedMarkdown(raw) {
		keys[normalizeMemoryKey(content)] = true
	}
	return slices.DeleteFunc(slices.Clone(entries), func(e Entry) bool {
		return !keys[normalizeMemoryKey(e.Content)]
	})
}

// updateMarkdown 把 raw 从 base 改到 next 并报告是否有变化；两边条目一致时原样返回，不做任何格式化。
func updateMarkdown(raw, header string, base, next []Entry) (string, bool) {
	same := slices.EqualFunc(base, next, func(a, b Entry) bool { return a.ID == b.ID && a.Content == b.Content })
	if same {
		return raw, false
	}
	if strings.TrimSpace(normalizeMarkdownText(raw)) == "" {
		contents := make([]string, 0, len(next))
		for _, e := range next {
			contents = append(contents, e.Content)
		}
		return renderMarkdownBullets(header, contents), true
	}
	p := newMarkdownPatch(raw)
	p.dropAndReplace(base, next)
	p.insertMissing(next)
	text := p.render()
	if len(next) == 0 {
		// 只剩程序自己写的默认标题时恢复成空文件，用户写的标题则留着。
		if rest := strings.TrimSpace(normalizeMarkdownText(text)); rest == "" || rest == strings.TrimSpace(header) {
			return "", true
		}
	}
	return text, true
}

// markdownPatch 记录对原文各行的改动；没有登记改动的行在 render 时原样输出。
type markdownPatch struct {
	lines    []string // 保留各自换行符的原始行
	plain    []string // 与 lines 一一对应、供解析与取前缀用的文本
	items    []markdownItem
	eol      string
	replaced map[int]string   // 条目下标 -> 新的整段文本
	removed  map[int]bool     // 条目下标 -> 删除
	inserted map[int][]string // 行号 -> 插到该行之前的文本
	tail     []string         // 追加到文件末尾的文本
}

func newMarkdownPatch(raw string) *markdownPatch {
	p := &markdownPatch{
		lines:    strings.SplitAfter(raw, "\n"),
		eol:      "\n",
		replaced: map[int]string{},
		removed:  map[int]bool{},
		inserted: map[int][]string{},
	}
	if strings.Contains(raw, "\r\n") {
		p.eol = "\r\n"
	}
	for _, line := range p.lines {
		p.plain = append(p.plain, strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"))
	}
	p.plain[0] = strings.TrimPrefix(p.plain[0], utf8BOM)
	p.items = scanMarkdownItems(p.plain)
	return p
}

// find 返回仍保留的条目里与 content 对应的下标：先找逐字相同的，再找只差大小写或空白的。
func (p *markdownPatch) find(content string) int {
	loose, key := -1, normalizeMemoryKey(content)
	for i, it := range p.items {
		if _, changed := p.replaced[i]; changed || p.removed[i] {
			continue
		}
		if it.content == content {
			return i
		}
		if loose < 0 && normalizeMemoryKey(it.content) == key {
			loose = i
		}
	}
	return loose
}

// dropAndReplace 按编号对照 base 与 next：正文变了的原位替换，不再保留的删掉所在行。
func (p *markdownPatch) dropAndReplace(base, next []Entry) {
	kept := make(map[string]string, len(next))
	keys := make(map[string]bool, len(next))
	for _, e := range next {
		kept[e.ID] = e.Content
		keys[normalizeMemoryKey(e.Content)] = true
	}
	for _, e := range base {
		content, still := kept[e.ID]
		if still && content == e.Content {
			continue
		}
		at := p.find(e.Content)
		if at < 0 {
			continue
		}
		if still {
			p.replaced[at] = p.renderInPlace(at, content)
		} else {
			p.removed[at] = true
		}
		if keys[normalizeMemoryKey(e.Content)] {
			continue
		}
		// 用户写过几遍的同一行要一起处理，否则下次读取会把旧内容当成新条目捡回来。
		for dup := p.find(e.Content); dup >= 0; dup = p.find(e.Content) {
			p.removed[dup] = true
		}
	}
}

// insertMissing 补上文件里还没有的条目：恢复到中间位置的插在前一条之后，其余追加到末尾。
func (p *markdownPatch) insertMissing(next []Entry) {
	at := make([]int, len(next))
	last := -1
	for i, e := range next {
		at[i] = p.locate(e.Content)
		if at[i] >= 0 {
			last = i
		}
	}
	line := -1
	for i, e := range next {
		if at[i] >= 0 {
			line = p.items[at[i]].end
			continue
		}
		text := renderMarkdownItem("- ", e.Content, p.eol)
		if i > last {
			p.tail = append(p.tail, text)
			continue
		}
		if line < 0 {
			for _, later := range at[i:] {
				if later >= 0 {
					line = p.items[later].start
					break
				}
			}
		}
		p.inserted[line] = append(p.inserted[line], text)
	}
}

// locate 返回改动之后承载 content 的条目下标，包含刚被替换成 content 的条目。
func (p *markdownPatch) locate(content string) int {
	key := normalizeMemoryKey(content)
	for i := range p.items {
		if text, ok := p.replaced[i]; ok && slices.ContainsFunc(parseLearnedMarkdown(text), func(got string) bool {
			return normalizeMemoryKey(got) == key
		}) {
			return i
		}
	}
	return p.find(content)
}

// renderInPlace 沿用原来的行首写法（列表符、表格行、普通段落），新内容放不进原写法时退回列表项。
func (p *markdownPatch) renderInPlace(at int, content string) string {
	first := strings.TrimRight(p.plain[p.items[at].start], " \t")
	old, _, _ := strings.Cut(p.items[at].content, "\n")
	if prefix, ok := strings.CutSuffix(first, strings.TrimRight(old, " \t")); ok {
		text := renderMarkdownItem(prefix, content, p.eol)
		if got := parseLearnedMarkdown(text); len(got) == 1 && got[0] == content {
			return text
		}
	}
	return renderMarkdownItem("- ", content, p.eol)
}

func (p *markdownPatch) render() string {
	startOf := make(map[int]int, len(p.items))
	for i, it := range p.items {
		startOf[it.start] = i
	}
	var b strings.Builder
	for i := 0; i < len(p.lines); {
		for _, text := range p.inserted[i] {
			b.WriteString(text)
		}
		at, isItem := startOf[i]
		text, isReplaced := p.replaced[at]
		switch {
		case isItem && isReplaced:
			b.WriteString(text)
			i = p.items[at].end
		case isItem && p.removed[at]:
			i = p.items[at].end
		default:
			b.WriteString(p.lines[i])
			i++
		}
	}
	// 原文最后一行没有换行符时，插在它后面的内容也归到末尾处理。
	tail := append(p.inserted[len(p.lines)], p.tail...)
	if len(tail) == 0 {
		return b.String()
	}
	out := b.String()
	if out != "" && !strings.HasSuffix(out, "\n") {
		out += p.eol
	}
	return out + strings.Join(tail, "")
}

func renderMarkdownItem(prefix, content, eol string) string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	return prefix + strings.Join(lines, eol+"  ") + eol
}
