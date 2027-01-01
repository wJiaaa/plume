// chips_interact.go 实现富文本输入框内联芯片的光标插入、原地刷新与去重、悬停/右键坐标命中及剪贴板外拷保真。
package richinput

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

// PresentChipIDs 按正文出现顺序返回当前文档中全部内联芯片的 ID。
func (s *State) PresentChipIDs() []string {
	doc := s.EnsureDoc()
	var ids []string
	for _, para := range ui.Untrack(doc.Text).Paragraphs() {
		for _, r := range para.Runs {
			if meta, ok := chipMetaOf(r.Attributes); ok {
				ids = append(ids, meta.ID)
			}
		}
	}
	return ids
}

// InsertChipsAtCaret 在当前光标/选区处插入一组原子内联芯片，光标落于末枚芯片之后并同步写回 value。
// 若光标前紧贴非空白普通字符，则自动补一个前置空格。
func (s *State) InsertChipsAtCaret(chips []InlineChip, availW, fontSize, lineHeight float32, value *string) {
	if len(chips) == 0 {
		return
	}
	doc := s.EnsureDoc()
	if !s.initialized {
		s.SyncExternalWithChips(value, chips, availW, fontSize, lineHeight)
	}
	t := doc.Text()
	anchor, caret := doc.Selection()
	start, end := min(anchor, caret), max(anchor, caret)
	start = max(0, min(start, t.Len()))
	end = max(start, min(end, t.Len()))

	needLeadSpace := false
	if start > 0 {
		prevStr := t.Slice(start-1, start).String()
		prevRune, _ := utf8.DecodeRuneInString(prevStr)
		if prevRune != utf8.RuneError && !unicode.IsSpace(prevRune) && prevRune != richtext.ObjectReplacement {
			needLeadSpace = true
		}
	}

	obj := string(richtext.ObjectReplacement)
	doc.Edit(func(e *richtext.Edit) {
		pos := start
		if end > start {
			e.ReplaceString(start, end, "", richtext.Attributes{})
		}
		if needLeadSpace {
			e.ReplaceString(pos, pos, " ", richtext.Attributes{})
			pos++
		}
		for _, chip := range chips {
			at, _ := s.ensureChipAttachment(chip, availW, fontSize, lineHeight)
			attrs := richtext.Attributes{
				Attachment: at,
				Link:       chipLinkPrefix + chip.ID,
			}
			e.ReplaceString(pos, pos, obj, attrs)
			pos++
		}
		e.Select(pos, pos)
	})
	doc.SetTypingAttributes(richtext.Attributes{})
	s.writeBackMarkdown(value)
	s.bumpChips()
}

// ReplacePlainRangeWithChip 在文档 rune 坐标系中原地将 [startRune, endRune) 替换为单枚原子芯片（可选尾随空格），
// 单步可撤销并同步写回 value，供 @ 自动补全直接落位会话/实体芯片。
func (s *State) ReplacePlainRangeWithChip(
	startRune, endRune int,
	chip InlineChip,
	trailingSpace bool,
	availW, fontSize, lineHeight float32,
	value *string,
) {
	s.rememberChipMetrics(availW, fontSize, lineHeight)
	doc := s.EnsureDoc()
	n := doc.Text().Len()
	startRune = max(0, min(startRune, n))
	endRune = max(startRune, min(endRune, n))
	at, _ := s.ensureChipAttachment(chip, s.lastAvailW, s.lastFontSize, s.lastLineHeight)
	obj := string(richtext.ObjectReplacement)
	attrs := richtext.Attributes{
		Attachment: at,
		Link:       chipLinkPrefix + chip.ID,
	}
	doc.Edit(func(e *richtext.Edit) {
		e.Name("Autocomplete")
		e.ReplaceString(startRune, endRune, obj, attrs)
		pos := startRune + 1
		if trailingSpace {
			e.ReplaceString(pos, pos, " ", richtext.Attributes{})
			pos++
		}
		e.Select(pos, pos)
	})
	doc.SetTypingAttributes(richtext.Attributes{})
	s.writeBackMarkdown(value)
	s.bumpChips()
}

// MaterializeRawTokenChipsInDoc 将当前文档普通文本 run 中已完整的 RawToken 词元（跳过代码块、行内代码与链接）
// 原地转换为原子内联芯片并保持选区偏移，供剪贴板粘贴或手输完整词元时实时芯片化。
func (s *State) MaterializeRawTokenChipsInDoc(chips []InlineChip, availW, fontSize, lineHeight float32, value *string) bool {
	if len(chips) == 0 {
		return false
	}
	s.rememberChipMetrics(availW, fontSize, lineHeight)
	doc := s.EnsureDoc()
	t := doc.Text()
	anchor, caret := doc.Selection()

	type rawChipOp struct {
		start int
		end   int
		chip  InlineChip
		base  richtext.Attributes
	}
	var ops []rawChipOp
	for paraStart, para := range t.Paragraphs() {
		if para.Style.CodeBlock {
			continue
		}
		pos := paraStart
		for _, r := range para.Runs {
			runLen := utf8.RuneCountInString(r.Text)
			if r.Attributes.Code || r.Attributes.Link != "" || r.Attributes.Attachment != nil || r.Text == "" {
				pos += runLen
				continue
			}
			hits := scanRawTokenChips(r.Text, chips)
			for _, hit := range hits {
				startR := pos + utf8.RuneCountInString(r.Text[:hit.Start])
				endR := pos + utf8.RuneCountInString(r.Text[:hit.End])
				if anchor == caret && caret > startR && caret < endR {
					continue
				}
				// 因为 $技能名 可能存在短名是长名前缀的情况（如 $flows 与 $flows-role-comment），
				// 所以光标停在词元末尾且后无边界字符时暂不抢先芯片化，待输入空白/标点或点选补全后再转换。
				if anchor == caret && caret == endR && hit.End == len(r.Text) && strings.HasPrefix(hit.Chip.RawToken, "$") {
					continue
				}
				ops = append(ops, rawChipOp{start: startR, end: endR, chip: hit.Chip, base: r.Attributes})
			}
			pos += runLen
		}
	}
	if len(ops) == 0 {
		return false
	}
	obj := string(richtext.ObjectReplacement)
	doc.Edit(func(e *richtext.Edit) {
		e.Name("Mention Chip")
		for i := len(ops) - 1; i >= 0; i-- {
			op := ops[i]
			at, _ := s.ensureChipAttachment(op.chip, s.lastAvailW, s.lastFontSize, s.lastLineHeight)
			chipAttr := richtext.Attributes{
				Weight:        op.base.Weight,
				Italic:        op.base.Italic,
				Strikethrough: op.base.Strikethrough,
				Attachment:    at,
				Link:          chipLinkPrefix + op.chip.ID,
			}
			oldLen := op.end - op.start
			e.ReplaceString(op.start, op.end, obj, chipAttr)
			anchor = remapRuneOffset(anchor, op.start, oldLen, 1)
			caret = remapRuneOffset(caret, op.start, oldLen, 1)
		}
		n := e.Text().Len()
		anchor = max(0, min(anchor, n))
		caret = max(0, min(caret, n))
		e.Select(anchor, caret)
	})
	doc.SetTypingAttributes(richtext.Attributes{})
	s.writeBackMarkdown(value)
	s.bumpChips()
	return true
}

// RemoveChipsByID 从文档中删除所有匹配 chipID 的内联芯片并吸收相邻多余空格。
func (s *State) RemoveChipsByID(chipID string, value *string) bool {
	if chipID == "" {
		return false
	}
	doc := s.EnsureDoc()
	t := doc.Text()
	var ops []chipEditOp
	for paraStart, para := range t.Paragraphs() {
		pos := paraStart
		paraEnd := paraStart
		for _, r := range para.Runs {
			paraEnd += utf8.RuneCountInString(r.Text)
		}
		for _, r := range para.Runs {
			n := utf8.RuneCountInString(r.Text)
			if meta, ok := chipMetaOf(r.Attributes); ok && meta.ID == chipID {
				delStart, delEnd := expandChipDeleteGap(t, paraStart, paraEnd, pos, pos+n)
				ops = append(ops, chipEditOp{pos: delStart, end: delEnd, replacement: ""})
			}
			pos += n
		}
	}
	if len(ops) == 0 {
		return false
	}
	anchor, caret := doc.Selection()
	doc.Edit(func(e *richtext.Edit) {
		e.Name("Remove Chip")
		for i := len(ops) - 1; i >= 0; i-- {
			op := ops[i]
			e.ReplaceString(op.pos, op.end, "", richtext.Attributes{})
			anchor = remapRuneOffset(anchor, op.pos, op.end-op.pos, 0)
			caret = remapRuneOffset(caret, op.pos, op.end-op.pos, 0)
		}
		n := e.Text().Len()
		e.Select(max(0, min(anchor, n)), max(0, min(caret, n)))
	})
	s.writeBackMarkdown(value)
	s.bumpChips()
	return true
}

// ReplaceChipWithText 将文档中匹配 chipID 的内联芯片原地替换为纯文本 replacement（单步可 Cmd+Z 撤销），
// 并将光标落在展开文本末尾，同时同步写回 value。
func (s *State) ReplaceChipWithText(chipID, replacement string, value *string) bool {
	if chipID == "" {
		return false
	}
	doc := s.EnsureDoc()
	t := doc.Text()
	var ops []chipEditOp
	for paraStart, para := range t.Paragraphs() {
		pos := paraStart
		for _, r := range para.Runs {
			n := utf8.RuneCountInString(r.Text)
			if meta, ok := chipMetaOf(r.Attributes); ok && meta.ID == chipID {
				ops = append(ops, chipEditOp{pos: pos, end: pos + n, replacement: replacement})
			}
			pos += n
		}
	}
	if len(ops) == 0 {
		return false
	}
	repLen := utf8.RuneCountInString(replacement)
	lastCaret := ops[len(ops)-1].pos
	doc.Edit(func(e *richtext.Edit) {
		e.Name("Unfold Chip")
		delta := 0
		for i := len(ops) - 1; i >= 0; i-- {
			op := ops[i]
			e.ReplaceString(op.pos, op.end, op.replacement, richtext.Attributes{})
			if i < len(ops)-1 {
				delta += repLen - (op.end - op.pos)
			}
		}
		caret := lastCaret + delta + repLen
		n := e.Text().Len()
		caret = max(0, min(caret, n))
		e.Select(caret, caret)
	})
	doc.SetTypingAttributes(richtext.Attributes{})
	s.writeBackMarkdown(value)
	s.bumpChips()
	return true
}

type chipEditOp struct {
	pos         int
	end         int
	replacement string
}

// chipMetaDataEqual 仅在 ChipMeta 可比较前提下校验 Attachment.Data，避免对任意动态类型做 != 触发 panic。
func chipMetaDataEqual(a, b any) bool {
	am, aOK := a.(ChipMeta)
	bm, bOK := b.(ChipMeta)
	if !aOK && !bOK {
		return a == nil && b == nil
	}
	return aOK && bOK && am == bm
}

// SyncChipsInDoc 将当前文档内已有芯片的外观、标签与尺寸同步到最新 chips 清单，同时强制去重（每个 ID 仅保留首个）。
// 当 removeMissing 为 true 时，会从文档中删除已不在 chips 清单中的芯片并清理产生的相邻多余空格。
// 仅在存在结构删除/去重时产生单步 doc.Edit，纯改名/改宽度/改图标零污染撤销栈。
func (s *State) SyncChipsInDoc(chips []InlineChip, removeMissing bool, availW, fontSize, lineHeight float32, value *string) bool {
	doc := s.EnsureDoc()
	byID := make(map[string]InlineChip, len(chips))
	for _, ch := range chips {
		byID[ch.ID] = ch
	}

	t := doc.Text()
	seen := make(map[string]bool, len(chips))
	var ops []chipEditOp
	visualChanged := false

	for paraStart, para := range t.Paragraphs() {
		pos := paraStart
		paraEnd := paraStart
		for _, r := range para.Runs {
			paraEnd += utf8.RuneCountInString(r.Text)
		}
		for _, r := range para.Runs {
			n := utf8.RuneCountInString(r.Text)
			meta, ok := chipMetaOf(r.Attributes)
			if !ok {
				pos += n
				continue
			}
			target, exists := byID[meta.ID]
			if !exists {
				if removeMissing {
					delStart, delEnd := expandChipDeleteGap(t, paraStart, paraEnd, pos, pos+n)
					ops = append(ops, chipEditOp{pos: delStart, end: delEnd, replacement: ""})
				}
				pos += n
				continue
			}
			if seen[meta.ID] && target.RawToken == "" {
				// 同一附件或引文在正文中最多绑定 1 枚芯片；重复粘贴出的克隆降级为普通占位文本。
				rep := target.CopyText
				if rep == "" {
					rep = PlaceholderFor(target.PlaceholderToken())
				}
				ops = append(ops, chipEditOp{pos: pos, end: pos + n, replacement: rep})
				pos += n
				continue
			}
			seen[meta.ID] = true
			at, changed := s.ensureChipAttachment(target, availW, fontSize, lineHeight)
			if changed {
				visualChanged = true
			}
			// 若文档持有历史撤销/重做带来的旧指针，原地同步全部字段并收编进缓存表，避免新增撤销步或每帧重复触发重排。
			if prevAt := r.Attributes.Attachment; prevAt != nil && prevAt != at {
				if prevAt.Name != at.Name || prevAt.Width != at.Width || prevAt.Height != at.Height ||
					prevAt.URL != at.URL || prevAt.KeepBuilt != at.KeepBuilt || !chipMetaDataEqual(prevAt.Data, at.Data) {
					visualChanged = true
				}
				*prevAt = *at
				s.chipAttachments[target.ID] = prevAt
			}
			pos += n
		}
	}

	if len(ops) > 0 {
		anchor, caret := doc.Selection()
		doc.Edit(func(e *richtext.Edit) {
			for i := len(ops) - 1; i >= 0; i-- {
				op := ops[i]
				oldLen := op.end - op.pos
				newLen := utf8.RuneCountInString(op.replacement)
				e.ReplaceString(op.pos, op.end, op.replacement, richtext.Attributes{})
				anchor = remapRuneOffset(anchor, op.pos, oldLen, newLen)
				caret = remapRuneOffset(caret, op.pos, oldLen, newLen)
			}
			n := e.Text().Len()
			anchor = max(0, min(anchor, n))
			caret = max(0, min(caret, n))
			e.Select(anchor, caret)
		})
		s.writeBackMarkdown(value)
		s.bumpChips()
		return true
	}

	if visualChanged {
		s.writeBackMarkdown(value)
		s.bumpChips()
		return true
	}
	s.pruneChipCaches()
	return false
}

// expandChipDeleteGap 在删除 [start, end) 芯片时顺带吸收因此产生的双空格或段首/段尾孤立单空格。
func expandChipDeleteGap(t richtext.Text, paraStart, paraEnd, start, end int) (int, int) {
	prevSpace := start > paraStart && isHorizontalSpaceRune(runeAt(t, start-1))
	nextSpace := end < paraEnd && isHorizontalSpaceRune(runeAt(t, end))
	switch {
	case prevSpace && nextSpace:
		if end+1 == paraEnd {
			return start - 1, end + 1
		}
		return start, end + 1
	case prevSpace && end == paraEnd:
		return start - 1, end
	case nextSpace && start == paraStart:
		return start, end + 1
	default:
		return start, end
	}
}

func runeAt(t richtext.Text, idx int) rune {
	if idx < 0 || idx >= t.Len() {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(t.Slice(idx, idx+1).String())
	return r
}

func isHorizontalSpaceRune(r rune) bool {
	return r == ' ' || r == '\t'
}

func remapRuneOffset(offset, start, oldLen, newLen int) int {
	if offset <= start {
		return offset
	}
	if offset < start+oldLen {
		return start + newLen
	}
	return offset + (newLen - oldLen)
}

func (s *State) writeBackMarkdown(value *string) {
	doc := s.EnsureDoc()
	md := SerializeMarkdown(doc.Text())
	if value != nil {
		*value = md
	}
	s.LastSyncedMD = md
	s.LastDocVersion = doc.Version()
	s.initialized = true
	s.pruneChipCaches()
}

// upsertDrawnChip 记录本帧已绘制的芯片实例矩形；同 ID 多实例（如重复 $skill/@session:）各自独立保留。
func (s *State) upsertDrawnChip(id string, rect ui.Rect) {
	for i := range s.drawnChips {
		if s.drawnChips[i].ID == id && sameChipRect(s.drawnChips[i].Rect, rect) {
			s.drawnChips[i].Rect = rect
			return
		}
	}
	s.drawnChips = append(s.drawnChips, drawnChipRect{ID: id, Rect: rect})
}

// pruneChipCaches 仅保留当前文档中仍存在的芯片 ID，及时回收已删除或被替换芯片的绘制矩形、视觉测量与 Attachment 缓存。
func (s *State) pruneChipCaches() {
	if s == nil {
		return
	}
	if len(s.drawnChips) == 0 && len(s.chipVisuals) == 0 && len(s.chipAttachments) == 0 {
		return
	}
	ids := s.PresentChipIDs()
	if len(ids) == 0 {
		s.drawnChips = s.drawnChips[:0]
		s.chipVisuals = nil
		s.chipAttachments = nil
		s.hoveredChipID = ""
		s.hoveredChipRect = ui.Rect{}
		s.contextChipID = ""
		return
	}
	keep := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		keep[id] = struct{}{}
	}
	if len(s.drawnChips) > 0 {
		out := s.drawnChips[:0]
		for _, dc := range s.drawnChips {
			if _, ok := keep[dc.ID]; ok {
				out = append(out, dc)
			}
		}
		s.drawnChips = out
	}
	for id := range s.chipVisuals {
		if _, ok := keep[id]; !ok {
			delete(s.chipVisuals, id)
		}
	}
	for id := range s.chipAttachments {
		if _, ok := keep[id]; !ok {
			delete(s.chipAttachments, id)
		}
	}
	if s.hoveredChipID != "" {
		if _, ok := keep[s.hoveredChipID]; !ok {
			s.hoveredChipID = ""
			s.hoveredChipRect = ui.Rect{}
		}
	}
	if s.contextChipID != "" {
		if _, ok := keep[s.contextChipID]; !ok {
			s.contextChipID = ""
		}
	}
}

func (s *State) hitChipAtWindowPoint(wx, wy float32) (string, ui.Rect, bool) {
	clip, hasClip := s.chipHitClipRect()
	if hasClip && (wx < clip.X || wx > clip.X+clip.W || wy < clip.Y || wy > clip.Y+clip.H) {
		return "", ui.Rect{}, false
	}
	for i := len(s.drawnChips) - 1; i >= 0; i-- {
		dc := s.drawnChips[i]
		r := dc.Rect
		if hasClip {
			r = r.Intersect(clip)
		}
		if r.W > 0 && r.H > 0 && wx >= r.X && wx <= r.X+r.W && wy >= r.Y && wy <= r.Y+r.H {
			return dc.ID, dc.Rect, true
		}
	}
	return "", ui.Rect{}, false
}

func (s *State) chipRectByID(id string) ui.Rect {
	for i := len(s.drawnChips) - 1; i >= 0; i-- {
		if s.drawnChips[i].ID == id {
			return s.drawnChips[i].Rect
		}
	}
	return ui.Rect{}
}

// ChipRect 返回指定 ID 内联芯片最近一帧绘制的窗口坐标矩形（若尚未绘制则返回零矩形）。
func (s *State) ChipRect(id string) ui.Rect {
	return s.chipRectByID(id)
}

// chipAwarePlainText 将 richtext.Text 转为保留【label】占位符的纯文本（解决 MyGo 默认复制清空 U+FFFC 问题）。
func chipAwarePlainText(t richtext.Text) string {
	var b strings.Builder
	first := true
	for _, para := range t.Paragraphs() {
		if !first {
			b.WriteByte('\n')
		}
		first = false
		for _, r := range para.Runs {
			if at := r.Attributes.Attachment; at != nil {
				if meta, ok := chipMetaOf(r.Attributes); ok {
					switch {
					case meta.CopyText != "":
						b.WriteString(meta.CopyText)
					case meta.RawToken:
						b.WriteString(at.Name)
					default:
						b.WriteString(PlaceholderFor(at.Name))
					}
					continue
				}
			}
			cleaned := strings.ReplaceAll(r.Text, string(richtext.ObjectReplacement), "")
			b.WriteString(replaceLineSeparator(cleaned))
		}
	}
	return b.String()
}

func selectionHasChip(t richtext.Text) bool {
	for _, para := range t.Paragraphs() {
		for _, r := range para.Runs {
			if _, ok := chipMetaOf(r.Attributes); ok {
				return true
			}
		}
	}
	return false
}

func selectedChipIDs(t richtext.Text) []string {
	var ids []string
	for _, para := range t.Paragraphs() {
		for _, r := range para.Runs {
			if meta, ok := chipMetaOf(r.Attributes); ok {
				ids = append(ids, meta.ID)
			}
		}
	}
	return ids
}

// handleChipCopyOrCut 当选区包含内联芯片时接管 copy/cut，确保外部粘贴保留【label】且不克隆重复的内部 ID；
// 若调用方提供 buildCopyData（如携带图片附件的多格式载荷），优先使用其返回的剪贴板数据。
func handleChipCopyOrCut(
	doc *richtext.Document,
	c *ui.Context,
	isCut bool,
	buildCopyData func(plain, markdown string, chipIDs []string) (transfer.Data, bool),
) bool {
	if doc == nil {
		return false
	}
	anchor, caret := doc.Selection()
	a, z := min(anchor, caret), max(anchor, caret)
	if a == z {
		return false
	}
	slice := doc.Text().Slice(a, z)
	if !selectionHasChip(slice) {
		return false
	}
	plain := chipAwarePlainText(slice)
	md := SerializeMarkdown(slice)
	wroteCustom := false
	if buildCopyData != nil {
		if data, ok := buildCopyData(plain, md, selectedChipIDs(slice)); ok {
			c.Clipboard().SetData(data)
			wroteCustom = true
		}
	}
	if !wroteCustom {
		c.Clipboard().SetData(transfer.New(transfer.NewItem(
			transfer.Bytes(transfer.Text, []byte(plain)),
			transfer.Bytes(transfer.Markdown, []byte(md)),
		)))
	}
	if isCut {
		doc.Edit(func(e *richtext.Edit) {
			e.ReplaceString(a, z, "", richtext.Attributes{})
			e.Select(a, a)
		})
	}
	return true
}
