// composer_quote_chips.go 实现单个窗格输入草稿的行内引文芯片构造、光标落位、退格/撤销双向对账与孤立芯片清理。
package pane

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/richinput"
)

// AllocateQuoteID 生成不与已有引文清单及撤销暂存池冲突的唯一引文 ID，并同步推进可选计数器。
func AllocateQuoteID(prefix string, existing []DraftQuote, detached map[string]DraftQuote, counter *int) string {
	p := strings.TrimSpace(prefix)
	if p == "" {
		p = "q"
	}
	used := make(map[string]struct{}, len(existing)+len(detached))
	for _, q := range existing {
		if q.Id != "" {
			used[q.Id] = struct{}{}
		}
	}
	for id := range detached {
		if id != "" {
			used[id] = struct{}{}
		}
	}
	n := 0
	if counter != nil && *counter > 0 {
		n = *counter
	}
	for {
		n++
		cand := fmt.Sprintf("%s-%d", p, n)
		if _, exists := used[cand]; !exists {
			if counter != nil {
				*counter = n
			}
			return cand
		}
	}
}

// AllocAttachmentID 在当前草稿内分配单调递增的附件唯一 ID。
func (d *ComposerDraftState) AllocAttachmentID() string {
	if d == nil {
		return "att-1"
	}
	d.nextAttachmentID++
	return fmt.Sprintf("att-%d", d.nextAttachmentID)
}

// AllocQuoteID 为当前草稿分配默认 "q-" 前缀且不与活跃引文或撤销暂存池冲突的新引文 ID。
func (d *ComposerDraftState) AllocQuoteID() string {
	return d.NextUniqueQuoteID("q")
}

// NextUniqueQuoteID 为当前草稿分配不与活跃引文或撤销暂存池冲突的新引文 ID。
func (d *ComposerDraftState) NextUniqueQuoteID(prefix string) string {
	if d == nil {
		return AllocateQuoteID(prefix, nil, nil, nil)
	}
	return AllocateQuoteID(prefix, d.Quotes, d.QuoteChips.Detached, &d.nextQuoteID)
}

// FindQuoteByID 按引文 ID 查找当前草稿中的待发引文。
func (d *ComposerDraftState) FindQuoteByID(id string) (DraftQuote, bool) {
	if d == nil || id == "" {
		return DraftQuote{}, false
	}
	for _, q := range d.Quotes {
		if q.Id == id {
			return q, true
		}
	}
	return DraftQuote{}, false
}

// QuoteChipRect 返回指定引文芯片最近一帧绘制的窗口矩形（尚未绘制时回退已缓存的锚点矩形）。
func (d *ComposerDraftState) QuoteChipRect(id string) ui.Rect {
	if d == nil || id == "" {
		return ui.Rect{}
	}
	if r := d.ComposerField.ChipRect(QuoteChipID(id)); r.W > 0 && r.H > 0 {
		d.QuoteChips.AnchorRect = r
		return r
	}
	return d.QuoteChips.AnchorRect
}

// InlineQuoteChips 将当前草稿引文列表投影为 richinput 可渲染的行内引文芯片清单。
func (d *ComposerDraftState) InlineQuoteChips(quoteIcon *ui.SVG) []richinput.InlineChip {
	if d == nil || len(d.Quotes) == 0 {
		return nil
	}
	chips := make([]richinput.InlineChip, 0, len(d.Quotes))
	for _, q := range d.Quotes {
		id := QuoteChipID(q.Id)
		label := q.ChipLabel()
		if id == "" || label == "" {
			continue
		}
		chips = append(chips, richinput.InlineChip{
			ID:       id,
			Label:    label,
			Token:    q.ChipToken(),
			CopyText: q.CopyText(),
			Style:    richinput.ChipStyleQuote,
			Icon:     quoteIcon,
			Active:   d.QuotePreviewID == q.Id,
		})
	}
	return chips
}

// AddQuote 归一化并追加一条待发对话引用签（统一 600 rune 截断与来源归类，供主屏、分屏与独立会话窗单轨复用）。
func (d *ComposerDraftState) AddQuote(rawText, from, idPrefix string) (DraftQuote, bool) {
	if d == nil {
		return DraftQuote{}, false
	}
	text := strings.TrimSpace(rawText)
	if text == "" {
		return DraftQuote{}, false
	}
	if r := []rune(text); len(r) > 600 {
		text = string(r[:600]) + "…"
	}
	if from != "user" {
		from = "assistant"
	}
	if idPrefix == "" {
		idPrefix = "q"
	}
	q := DraftQuote{
		Id:            d.NextUniqueQuoteID(idPrefix),
		Text:          text,
		From:          from,
		PendingInsert: true,
	}
	d.Quotes = append(d.Quotes, q)
	return q, true
}

// StashDetachedQuote 将卸下的引文暂存至撤销恢复池，供用户在输入框按 Cmd+Z 时无损捞回。
func (d *ComposerDraftState) StashDetachedQuote(q DraftQuote) {
	if d == nil || q.Id == "" {
		return
	}
	if d.QuoteChips.Detached == nil {
		d.QuoteChips.Detached = map[string]DraftQuote{}
	}
	q.PendingInsert = false
	d.QuoteChips.Detached[q.Id] = q
}

// RemoveQuoteByID 从草稿引文清单移除指定引文并暂存至撤销池；返回是否命中以及是否关闭了预览弹层。
func (d *ComposerDraftState) RemoveQuoteByID(id string) (removed, closedPreview bool) {
	if d == nil || id == "" {
		return false, false
	}
	next := make([]DraftQuote, 0, len(d.Quotes))
	for _, item := range d.Quotes {
		if item.Id == id {
			d.StashDetachedQuote(item)
			removed = true
			continue
		}
		next = append(next, item)
	}
	if !removed {
		return false, false
	}
	d.Quotes = next
	if d.QuotePreviewID == id {
		d.QuotePreviewID = ""
		d.QuoteChips.AnchorRect = ui.Rect{}
		closedPreview = true
	}
	d.QuoteChips.Version++
	return true, closedPreview
}

// SyncInsertedChips 将当前编辑器文档中已存在的芯片按前缀分流刷新至附件/引文已落位集合。
func (d *ComposerDraftState) SyncInsertedChips() {
	if d == nil {
		return
	}
	present := d.ComposerField.PresentChipIDs()
	if len(present) == 0 {
		d.AttachmentChips.Inserted = nil
		d.QuoteChips.Inserted = nil
		return
	}
	var nextAtt, nextQuote map[string]bool
	for _, id := range present {
		if qid, isQuote := ParseQuoteChipID(id); isQuote {
			if nextQuote == nil {
				nextQuote = map[string]bool{}
			}
			nextQuote[qid] = true
			continue
		}
		if _, isSession := ParseSessionChipID(id); isSession {
			continue
		}
		if _, isSkill := ParseSkillChipID(id); isSkill {
			continue
		}
		if nextAtt == nil {
			nextAtt = map[string]bool{}
		}
		nextAtt[id] = true
	}
	d.AttachmentChips.Inserted = nextAtt
	d.QuoteChips.Inserted = nextQuote
}

// MaterializePendingQuotes 将标记为 PendingInsert 的新增引文按当前光标位置插入编辑器正文。
func (d *ComposerDraftState) MaterializePendingQuotes(quoteIcon *ui.SVG, availW, fontSize, lineH float32) bool {
	if d == nil || len(d.Quotes) == 0 {
		return false
	}
	present := d.ComposerField.PresentChipIDs()
	presentSet := make(map[string]bool, len(present))
	for _, id := range present {
		presentSet[id] = true
	}
	var toInsert []richinput.InlineChip
	for i := range d.Quotes {
		q := &d.Quotes[i]
		if !q.PendingInsert {
			continue
		}
		q.PendingInsert = false
		cid := QuoteChipID(q.Id)
		label := q.ChipLabel()
		if cid == "" || label == "" {
			continue
		}
		if d.QuoteChips.Inserted == nil {
			d.QuoteChips.Inserted = map[string]bool{}
		}
		d.QuoteChips.Inserted[q.Id] = true
		if presentSet[cid] {
			continue
		}
		toInsert = append(toInsert, richinput.InlineChip{
			ID:       cid,
			Label:    label,
			Token:    q.ChipToken(),
			CopyText: q.CopyText(),
			Style:    richinput.ChipStyleQuote,
			Icon:     quoteIcon,
			Active:   d.QuotePreviewID == q.Id,
		})
	}
	if len(toInsert) == 0 {
		return false
	}
	d.ComposerField.InsertChipsAtCaret(toInsert, availW, fontSize, lineH, &d.Input)
	d.QuoteChips.Version++
	return true
}

// ReconcileQuotesFromEditor 在用户编辑输入框后同步引文清单：退格删除芯片即卸载，Cmd+Z 撤销从暂存池无损恢复。
func (d *ComposerDraftState) ReconcileQuotesFromEditor() (changed, closedPreview bool) {
	if d == nil || (len(d.Quotes) == 0 && len(d.QuoteChips.Detached) == 0) {
		return false, false
	}
	var presentIDs []string
	presentSet := map[string]bool{}
	for _, cid := range d.ComposerField.PresentChipIDs() {
		if qid, ok := ParseQuoteChipID(cid); ok {
			presentIDs = append(presentIDs, qid)
			presentSet[qid] = true
		}
	}
	activeByID := make(map[string]DraftQuote, len(d.Quotes))
	for _, q := range d.Quotes {
		activeByID[q.Id] = q
	}
	restored := false
	for _, id := range presentIDs {
		if _, active := activeByID[id]; active {
			continue
		}
		if det, ok := d.QuoteChips.Detached[id]; ok {
			delete(d.QuoteChips.Detached, id)
			activeByID[id] = det
			restored = true
			changed = true
		}
	}
	var next []DraftQuote
	if restored {
		added := make(map[string]bool, len(activeByID))
		for _, id := range presentIDs {
			if q, ok := activeByID[id]; ok && !added[id] {
				next = append(next, q)
				added[id] = true
			}
		}
		for _, q := range d.Quotes {
			if added[q.Id] {
				continue
			}
			if d.QuoteChips.Inserted[q.Id] {
				d.StashDetachedQuote(q)
				continue
			}
			next = append(next, q)
			added[q.Id] = true
		}
	} else {
		next = make([]DraftQuote, 0, len(d.Quotes))
		for _, q := range d.Quotes {
			if d.QuoteChips.Inserted[q.Id] && !presentSet[q.Id] {
				d.StashDetachedQuote(q)
				if d.QuotePreviewID == q.Id {
					d.QuotePreviewID = ""
					d.QuoteChips.AnchorRect = ui.Rect{}
					closedPreview = true
				}
				changed = true
				continue
			}
			next = append(next, q)
		}
	}
	d.SyncInsertedChips()
	if !changed {
		return false, closedPreview
	}
	d.Quotes = next
	d.QuoteChips.Version++
	return true, closedPreview
}

// PruneRemovedQuoteChips 清理外部移除引文后仍残留在编辑器文档中的孤立引文芯片。
func (d *ComposerDraftState) PruneRemovedQuoteChips(allChips []richinput.InlineChip, availW, fontSize, lineH float32) bool {
	if d == nil || len(d.QuoteChips.Inserted) == 0 {
		return false
	}
	active := make(map[string]bool, len(d.Quotes))
	for _, q := range d.Quotes {
		active[q.Id] = true
	}
	hasOrphan := false
	for _, cid := range d.ComposerField.PresentChipIDs() {
		if qid, ok := ParseQuoteChipID(cid); ok && !active[qid] {
			hasOrphan = true
			break
		}
	}
	if !hasOrphan {
		return false
	}
	d.ComposerField.SyncChipsInDoc(allChips, true, availW, fontSize, lineH, &d.Input)
	d.SyncInsertedChips()
	d.QuoteChips.Version++
	return true
}
