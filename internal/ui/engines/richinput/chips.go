// chips.go 定义富文本输入框的通用内联原子芯片模型、占位符扫描/改写与中间截断算法。
// 芯片测宽与 Painter 自绘见 chips_paint.go，文档交互与剪贴板拦截见 chips_interact.go。
package richinput

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/theme"
)

const (
	chipLinkPrefix            = "plume-chip://"
	chipMaxWidth      float32 = 240
	quoteChipMaxWidth float32 = 380
	chipMinMaxW       float32 = 96
	chipMarginX       float32 = 2
	chipPadX          float32 = 5
	quoteChipMarginX  float32 = 1
	quoteChipPadX     float32 = 3
	chipIconGap       float32 = 4
)

// ChipStyle 控制内联原子芯片的视觉形态与截断策略。
type ChipStyle uint8

const (
	// ChipStylePill 默认灰底胶囊（图片/文件附件，文件名中间截断）。
	ChipStylePill ChipStyle = iota
	// ChipStyleQuote 轻量行内引文令牌（常态透明底、强调色开双引号与正文、尾部截断、悬停/激活时柔和着色）。
	ChipStyleQuote
)

// InlineChip 描述嵌入富文本正文中的一枚原子占位芯片（如图片、文件附件、对话引用或词元引用）。
type InlineChip struct {
	ID    string
	Label string
	// Token 可选：写入外部 Markdown 占位符【Token】的内部标识；为空时回退 Label。
	Token string
	// RawToken 可选：直接以原样词元（如 @session:<id>）参与 Markdown 解析与写回，不套【…】方括号；
	// 启用后按词元边界与非反斜杠转义约束匹配，且允许同一 ID 在正文中重复出现多枚芯片。
	RawToken string
	// CopyText 可选：剪贴板外拷时的纯文本替换；为空时按 RawToken 或 PlaceholderFor(PlaceholderToken()) 回退。
	CopyText string
	Style    ChipStyle
	Icon     *ui.SVG
	// IconColor 可选：按当前主题色板实时解析图标颜色；为空或返回零色时按 Style 回退主题默认图标色。
	IconColor func(theme.Palette) style.Color
	// MaxWidth 可选：单枚芯片最大宽度上限；<=0 时按 Style 采用默认值。
	MaxWidth float32
	// TruncateTail 为 true 时采用尾部省略截断（不按文件扩展名做中间截断），适合会话标题等自然语言标签。
	TruncateTail bool
	// Active 为 true 时保持悬停态底色高亮（例如预览弹层正锚定在该芯片上）。
	Active bool
	// Muted 为 true 时将图标降透明至 0.42（对齐仅发送文件名/路径的 bodiless 附件视觉）。
	Muted bool
}

// PlaceholderToken 返回该芯片写入外部 Markdown 占位符【…】的内部标识。
func (c InlineChip) PlaceholderToken() string {
	if c.Token != "" {
		return c.Token
	}
	return c.Label
}

// SerializedText 返回该芯片序列化到 Markdown 正文中的原始记号。
func (c InlineChip) SerializedText() string {
	if c.RawToken != "" {
		return c.RawToken
	}
	return PlaceholderFor(c.PlaceholderToken())
}

// ChipMeta 挂载在 richtext.Attachment.Data 上，用于识别该内联对象属于输入框原子芯片。
type ChipMeta struct {
	ID       string
	CopyText string
	RawToken bool
}

// ChipPlaceholderHit 记录正文 UTF-8 字节区间 [Start, End) 命中的内联芯片占位符。
type ChipPlaceholderHit struct {
	Start int
	End   int
	Chip  InlineChip
}

type chipVisual struct {
	chip         InlineChip
	iconCol      style.Color
	display      string
	drawText     func(p *ui.Painter, x, y float32, c style.Color)
	fontSize     float32
	textW        float32
	textH        float32
	textBaseline float32
	ascent       float32
	descent      float32
	pillPadY     float32
	iconSize     float32
	width        float32
	height       float32
}

type drawnChipRect struct {
	ID   string
	Rect ui.Rect
}

// PlaceholderFor 返回写回外部 Markdown/纯文本存储格式的占位符记号（固定使用全角方括号）。
func PlaceholderFor(label string) string {
	return "【" + label + "】"
}

// ScanChipPlaceholders 按出现次序扫描 text 中与 chips 匹配的【label】占位符与原样词元（RawToken）。
// 【label】类芯片每份最多匹配一次，RawToken 类芯片允许重复匹配，未命中的普通文本原样保留。
func ScanChipPlaceholders(text string, chips []InlineChip) []ChipPlaceholderHit {
	if text == "" || len(chips) == 0 {
		return nil
	}
	taken := make([]bool, len(chips))
	return scanChipPlaceholdersWithTaken(text, chips, taken)
}

func scanChipPlaceholdersWithTaken(text string, chips []InlineChip, taken []bool) []ChipPlaceholderHit {
	if text == "" || len(chips) == 0 {
		return nil
	}
	hasRaw := false
	for _, ch := range chips {
		if ch.RawToken != "" {
			hasRaw = true
			break
		}
	}
	var bracketHits []ChipPlaceholderHit
	if strings.Contains(text, "【") {
		const openStr, closeStr = "【", "】"
		for at := 0; at < len(text); {
			relStart := strings.Index(text[at:], openStr)
			if relStart < 0 {
				break
			}
			start := at + relStart
			afterOpen := start + len(openStr)
			relEnd := strings.Index(text[afterOpen:], closeStr)
			if relEnd < 0 {
				break
			}
			end := afterOpen + relEnd
			label := text[afterOpen:end]
			matched := -1
			for i, ch := range chips {
				if ch.RawToken != "" {
					continue
				}
				tok := ch.PlaceholderToken()
				if !taken[i] && tok != "" && tok == label {
					matched = i
					break
				}
			}
			if matched < 0 {
				// 未命中附件列表的普通中文方括号从开括号后继续向后扫描，确保「【a【b.md】」仍能识别内层。
				at = afterOpen
				continue
			}
			taken[matched] = true
			bracketHits = append(bracketHits, ChipPlaceholderHit{
				Start: start,
				End:   end + len(closeStr),
				Chip:  chips[matched],
			})
			at = end + len(closeStr)
		}
	}
	if !hasRaw {
		return bracketHits
	}
	rawHits := scanRawTokenChips(text, chips)
	if len(rawHits) == 0 {
		return bracketHits
	}
	if len(bracketHits) == 0 {
		return rawHits
	}
	merged := make([]ChipPlaceholderHit, 0, len(bracketHits)+len(rawHits))
	merged = append(merged, bracketHits...)
	merged = append(merged, rawHits...)
	slices.SortFunc(merged, func(a, b ChipPlaceholderHit) int {
		if a.Start != b.Start {
			return a.Start - b.Start
		}
		return b.End - a.End
	})
	out := merged[:0]
	cursor := 0
	for _, h := range merged {
		if h.Start < cursor {
			continue
		}
		out = append(out, h)
		cursor = h.End
	}
	return out
}

func scanRawTokenChips(text string, chips []InlineChip) []ChipPlaceholderHit {
	rawChips := make([]InlineChip, 0, len(chips))
	for _, ch := range chips {
		if ch.RawToken != "" && strings.Contains(text, ch.RawToken) {
			rawChips = append(rawChips, ch)
		}
	}
	if len(rawChips) == 0 {
		return nil
	}
	// 最长词元优先，避免短前缀抢占长词元。
	slices.SortStableFunc(rawChips, func(a, b InlineChip) int {
		return len(b.RawToken) - len(a.RawToken)
	})
	var hits []ChipPlaceholderHit
	for i := 0; i < len(text); {
		matched := false
		for _, ch := range rawChips {
			tok := ch.RawToken
			if !strings.HasPrefix(text[i:], tok) {
				continue
			}
			end := i + len(tok)
			if !isRawTokenMatchBoundary(text, i, end) {
				continue
			}
			hits = append(hits, ChipPlaceholderHit{Start: i, End: end, Chip: ch})
			i = end
			matched = true
			break
		}
		if matched {
			continue
		}
		_, size := utf8.DecodeRuneInString(text[i:])
		i += size
	}
	return hits
}

func isRawTokenMatchBoundary(text string, start, end int) bool {
	if start > 0 {
		backslashes := 0
		for j := start - 1; j >= 0 && text[j] == '\\'; j-- {
			backslashes++
		}
		if backslashes%2 == 1 {
			return false
		}
		prev, _ := utf8.DecodeLastRuneInString(text[:start])
		if !unicode.IsSpace(prev) && prev != richtext.ObjectReplacement && !strings.ContainsRune("([{<\"'（【「《,;:，；：\\", prev) {
			return false
		}
	}
	if end < len(text) {
		next, size := utf8.DecodeRuneInString(text[end:])
		if isRawTokenWordRune(next) {
			return false
		}
		// 仅当句点后紧跟词元字符（如 foo.bar）时视为未结束词元；句尾标点 "." 放行。
		if next == '.' && end+size < len(text) {
			afterDot, _ := utf8.DecodeRuneInString(text[end+size:])
			if isRawTokenWordRune(afterDot) {
				return false
			}
		}
	}
	return true
}

func isRawTokenWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_'
}

// RenameChipPlaceholders 根据改名前清单 before 与改名映射 nextLabel 重写 text 中的占位符；
// nextLabel 返回 (_, false) 表示该项已卸下，移除其占位符并收敛多余空格。
func RenameChipPlaceholders(text string, before []InlineChip, nextLabel func(id string) (string, bool)) string {
	hits := ScanChipPlaceholders(text, before)
	if len(hits) == 0 {
		return text
	}
	var b strings.Builder
	cursor := 0
	removedAny := false
	for _, hit := range hits {
		b.WriteString(text[cursor:hit.Start])
		if next, keep := nextLabel(hit.Chip.ID); keep && next != "" {
			b.WriteString(PlaceholderFor(next))
		} else {
			removedAny = true
		}
		cursor = hit.End
	}
	b.WriteString(text[cursor:])
	out := b.String()
	if !removedAny {
		return out
	}
	return collapseGapSpaces(out)
}

func collapseGapSpaces(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := false
	newlineRun := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == '\n' {
			prevSpace = false
			newlineRun++
			if newlineRun <= 2 {
				b.WriteByte('\n')
			}
			continue
		}
		newlineRun = 0
		if r == ' ' || r == '\t' {
			if prevSpace {
				continue
			}
			prevSpace = true
			b.WriteByte(' ')
			continue
		}
		prevSpace = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// splitChipExtension 拆分扩展名（扩展名过长或含空格视为普通名称，对齐 Electron nameParts）。
func splitChipExtension(name string) (stem, ext string) {
	dot := strings.LastIndexByte(name, '.')
	if dot <= 0 || dot >= len(name)-1 {
		return name, ""
	}
	cand := name[dot+1:]
	if len(cand) > 8 || strings.IndexFunc(cand, unicode.IsSpace) >= 0 {
		return name, ""
	}
	return name[:dot], name[dot:]
}

// TruncateChipLabel 在 maxTextW 宽度上限内对标签做中间截断（优先保留扩展名），返回展示文本与测量宽高。
func TruncateChipLabel(label string, maxTextW float32, st style.Attr) (string, float32, float32) {
	disp, _, w, h, _ := shapeTruncatedChipLabel(label, maxTextW, st, false)
	return disp, w, h
}

// TruncateChipLabelEnd 在 maxTextW 宽度上限内对正文摘要做尾部截断并追加省略号，供行内引文令牌使用。
func TruncateChipLabelEnd(label string, maxTextW float32, st style.Attr) (string, float32, float32) {
	disp, _, w, h, _ := shapeTruncatedChipLabel(label, maxTextW, st, true)
	return disp, w, h
}

func shapeTruncatedChipLabel(label string, maxTextW float32, st style.Attr, tailOnly bool) (string, func(*ui.Painter, float32, float32, style.Color), float32, float32, float32) {
	if label == "" {
		label = " "
	}
	full := ui.ShapeText(label, st, 0)
	layoutResult := func(disp string) (string, func(*ui.Painter, float32, float32, style.Color), float32, float32, float32) {
		l := ui.ShapeText(disp, st, 0)
		var bl float32
		if len(l.Lines) > 0 && l.Lines[0].Baseline > 0 {
			bl = l.Lines[0].Baseline
		}
		return disp, func(p *ui.Painter, x, y float32, c style.Color) { p.Text(l, x, y, c) }, l.Width, l.Height, bl
	}

	if maxTextW <= 0 || full.Width <= maxTextW {
		var bl float32
		if len(full.Lines) > 0 && full.Lines[0].Baseline > 0 {
			bl = full.Lines[0].Baseline
		}
		return label, func(p *ui.Painter, x, y float32, c style.Color) { p.Text(full, x, y, c) }, full.Width, full.Height, bl
	}

	if tailOnly {
		runes := []rune(label)
		if len(runes) <= 1 {
			return layoutResult(label)
		}
		lo, hi := 1, len(runes)-1
		best := string(runes[:1]) + "…"
		for lo <= hi {
			mid := (lo + hi) / 2
			cand := strings.TrimRight(string(runes[:mid]), " \t")
			if cand == "" {
				cand = string(runes[:mid])
			}
			cand += "…"
			if ui.ShapeText(cand, st, 0).Width <= maxTextW {
				best = cand
				lo = mid + 1
			} else {
				hi = mid - 1
			}
		}
		return layoutResult(best)
	}

	stem, ext := splitChipExtension(label)
	stemRunes := []rune(stem)
	if len(stemRunes) <= 1 {
		runes := []rune(label)
		if len(runes) <= 2 {
			return layoutResult(label)
		}
		lo, hi := 1, len(runes)-1
		best := string(runes[:1]) + "…"
		for lo <= hi {
			mid := (lo + hi) / 2
			cand := string(runes[:mid]) + "…"
			if ui.ShapeText(cand, st, 0).Width <= maxTextW {
				best = cand
				lo = mid + 1
			} else {
				hi = mid - 1
			}
		}
		return layoutResult(best)
	}

	// 对 stem 做二分保留前缀 + "…" + ext，保证扩展名始终完整可见。
	lo, hi := 1, len(stemRunes)-1
	best := string(stemRunes[:1]) + "…" + ext
	for lo <= hi {
		mid := (lo + hi) / 2
		cand := string(stemRunes[:mid]) + "…" + ext
		if ui.ShapeText(cand, st, 0).Width <= maxTextW {
			best = cand
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return layoutResult(best)
}

func chipMetaOf(a richtext.Attributes) (ChipMeta, bool) {
	if a.Attachment == nil {
		return ChipMeta{}, false
	}
	meta, ok := a.Attachment.Data.(ChipMeta)
	return meta, ok && meta.ID != ""
}
