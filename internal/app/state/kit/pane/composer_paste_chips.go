// composer_paste_chips.go 封装大段粘贴文本内联芯片的命名、多语标签重算、原地编辑、展开还原与移除操作。
package pane

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/richinput"
)

// ResolveAttachmentKind 归一化单条待发附件的语义门类。
func ResolveAttachmentKind(att PendingAttachment) kit.AttachmentKind {
	if att.Kind != "" {
		return att.Kind
	}
	if att.IsFolder {
		return kit.AttachmentKindFolder
	}
	if att.IsImage {
		return kit.AttachmentKindImage
	}
	return kit.DetectAttachmentKind(att.Name, att.MediaType)
}

// RelabelAttachmentsWithLocale 按当前语言重新计算附件清单中的占位名与粘贴文本标签，保证同门类序号与多枚粘贴块不冲突。
func RelabelAttachmentsWithLocale(atts []PendingAttachment, m locales.Messages) {
	seen := make(map[kit.AttachmentKind]int, len(atts))
	pastedIdx := 0
	for i := range atts {
		kind := ResolveAttachmentKind(atts[i])
		atts[i].Kind = kind
		if atts[i].IsPastedText() {
			pastedIdx++
			atts[i].Label = kit.PastedTextLabel(atts[i].TextBody, pastedIdx, m)
			continue
		}
		seen[kind]++
		atts[i].Label = kit.AttachmentDisplayName(atts[i].Name, kind, seen[kind], m)
	}
}

// EnsureAttachmentLabels 仅在存在空门类或空标签时补全待发附件展示名。
func EnsureAttachmentLabels(atts []PendingAttachment, m locales.Messages) {
	need := false
	for i := range atts {
		if atts[i].Kind == "" || atts[i].Label == "" {
			need = true
			break
		}
	}
	if !need {
		return
	}
	seen := make(map[kit.AttachmentKind]int, len(atts))
	pastedIdx := 0
	for i := range atts {
		kind := ResolveAttachmentKind(atts[i])
		atts[i].Kind = kind
		if atts[i].IsPastedText() {
			pastedIdx++
			if atts[i].Label == "" {
				atts[i].Label = kit.PastedTextLabel(atts[i].TextBody, pastedIdx, m)
			}
			continue
		}
		seen[kind]++
		if atts[i].Label == "" {
			atts[i].Label = kit.AttachmentDisplayName(atts[i].Name, kind, seen[kind], m)
		}
	}
}

// NextUniquePastedName 生成不与当前草稿活跃附件或撤销池碰撞的唯一粘贴文本内部名（格式 pasted-<n>.txt），
// 保证同一条消息内多枚粘贴块在发送、回看与撤回恢复时互不串内容。
func (d *ComposerDraftState) NextUniquePastedName() string {
	used := map[string]struct{}{}
	if d != nil {
		for _, att := range d.Attachments {
			if att.Name != "" {
				used[att.Name] = struct{}{}
			}
		}
		for _, att := range d.AttachmentChips.Detached {
			if att.Name != "" {
				used[att.Name] = struct{}{}
			}
		}
	}
	for n := 1; ; n++ {
		cand := fmt.Sprintf("pasted-%d.txt", n)
		if _, exists := used[cand]; !exists {
			return cand
		}
	}
}

// FindAttachmentByID 按附件 ID 查找当前草稿中的待发附件。
func (d *ComposerDraftState) FindAttachmentByID(id string) (PendingAttachment, bool) {
	if d == nil || id == "" {
		return PendingAttachment{}, false
	}
	for _, att := range d.Attachments {
		if att.Id == id {
			return att, true
		}
	}
	return PendingAttachment{}, false
}

// AttachmentChipRect 返回指定附件芯片最近一帧绘制的窗口矩形（尚未绘制时回退已缓存的锚点矩形）。
func (d *ComposerDraftState) AttachmentChipRect(id string) ui.Rect {
	if d == nil || id == "" {
		return ui.Rect{}
	}
	if r := d.ComposerField.ChipRect(id); r.W > 0 && r.H > 0 {
		d.AttachmentChips.AnchorRect = r
		return r
	}
	return d.AttachmentChips.AnchorRect
}

// InlineAttachmentChips 将当前草稿附件列表投影为 richinput 可渲染的行内芯片清单（粘贴文本附带完整复制正文与激活态）。
func (d *ComposerDraftState) InlineAttachmentChips(m locales.Messages) []richinput.InlineChip {
	if d == nil || len(d.Attachments) == 0 {
		return nil
	}
	EnsureAttachmentLabels(d.Attachments, m)
	chips := make([]richinput.InlineChip, len(d.Attachments))
	for i, att := range d.Attachments {
		ic, colFn := kit.AttachmentIconAndColor(att.Name, att.Kind)
		chip := richinput.InlineChip{
			ID:        att.Id,
			Label:     att.Label,
			Icon:      ic,
			IconColor: colFn,
			Muted:     att.Bodiless,
		}
		if att.IsPastedText() {
			chip.CopyText = att.TextBody
			chip.Active = d.PastePreviewID == att.Id
		}
		chips[i] = chip
	}
	return chips
}

// StashDetachedAttachment 将卸下的附件暂存至撤销恢复池，供用户在输入框按 Cmd+Z 时无损捞回。
func (d *ComposerDraftState) StashDetachedAttachment(att PendingAttachment) {
	if d == nil || att.Id == "" {
		return
	}
	if d.AttachmentChips.Detached == nil {
		d.AttachmentChips.Detached = map[string]PendingAttachment{}
	}
	d.AttachmentChips.Detached[att.Id] = att
}

// UpdatePastedAttachmentText 更新指定粘贴文本芯片的正文与字数统计，并同步刷新输入框中芯片标签（不污染撤销栈）。
func (d *ComposerDraftState) UpdatePastedAttachmentText(
	id, nextText string,
	m locales.Messages,
	availW, fontSize, lineH float32,
) bool {
	if d == nil || id == "" {
		return false
	}
	norm := kit.NormalizePastedText(nextText)
	if strings.TrimSpace(norm) == "" {
		return false
	}
	idx := -1
	for i := range d.Attachments {
		if d.Attachments[i].Id == id && d.Attachments[i].IsPastedText() {
			idx = i
			break
		}
	}
	if idx < 0 || d.Attachments[idx].TextBody == norm {
		return false
	}
	d.Attachments[idx].TextBody = norm
	d.Attachments[idx].TotalChars = utf8.RuneCountInString(norm)
	RelabelAttachmentsWithLocale(d.Attachments, m)
	d.AttachmentChips.Version++
	d.ComposerField.SyncChipsInDoc(d.InlineAttachmentChips(m), false, availW, fontSize, lineH, &d.Input)
	return true
}

// UnfoldPastedAttachment 将指定粘贴文本芯片在编辑器原位展开为普通纯文本（单步可 Cmd+Z 撤销），
// 并暂存原附件到撤销池、重编剩余芯片与按需关闭预览弹层。
func (d *ComposerDraftState) UnfoldPastedAttachment(
	id string,
	m locales.Messages,
	availW, fontSize, lineH float32,
) (unfolded, closedPreview bool) {
	if d == nil || id == "" {
		return false, false
	}
	var target PendingAttachment
	next := make([]PendingAttachment, 0, len(d.Attachments))
	found := false
	for _, att := range d.Attachments {
		if att.Id == id && att.IsPastedText() {
			target = att
			found = true
			continue
		}
		next = append(next, att)
	}
	if !found {
		return false, false
	}
	d.StashDetachedAttachment(target)
	delete(d.AttachmentChips.Inserted, id)
	if d.PastePreviewID == id {
		d.PastePreviewID = ""
		d.AttachmentChips.AnchorRect = ui.Rect{}
		closedPreview = true
	}
	RelabelAttachmentsWithLocale(next, m)
	d.Attachments = next
	d.AttachmentChips.Version++
	if !d.ComposerField.ReplaceChipWithText(id, target.TextBody, &d.Input) {
		// 编辑器未落位芯片时退回到草稿尾部拼接，避免丢失粘贴原文。
		if d.Input != "" && !strings.HasSuffix(d.Input, "\n") && !strings.HasSuffix(d.Input, " ") {
			d.Input += " "
		}
		d.Input += target.TextBody
	}
	d.ComposerField.SyncChipsInDoc(d.InlineAttachmentChips(m), false, availW, fontSize, lineH, &d.Input)
	d.SyncInsertedChips()
	return true, closedPreview
}

// RemoveAttachmentChipByID 移除指定附件芯片并暂存至撤销池，同步重编剩余芯片与清理预览状态。
func (d *ComposerDraftState) RemoveAttachmentChipByID(
	id string,
	m locales.Messages,
	availW, fontSize, lineH float32,
) (removed, closedPreview bool) {
	if d == nil || id == "" {
		return false, false
	}
	next := make([]PendingAttachment, 0, len(d.Attachments))
	for _, att := range d.Attachments {
		if att.Id == id {
			d.StashDetachedAttachment(att)
			delete(d.AttachmentChips.Inserted, id)
			removed = true
			continue
		}
		next = append(next, att)
	}
	if !removed {
		return false, false
	}
	if d.PastePreviewID == id {
		d.PastePreviewID = ""
		d.AttachmentChips.AnchorRect = ui.Rect{}
		closedPreview = true
	}
	RelabelAttachmentsWithLocale(next, m)
	d.Attachments = next
	d.AttachmentChips.Version++
	// 仅按目标 ID 删除芯片并用 removeMissing=false 同步剩余附件，避免误删引文/会话/技能等其他芯片。
	d.ComposerField.RemoveChipsByID(id, &d.Input)
	d.ComposerField.SyncChipsInDoc(d.InlineAttachmentChips(m), false, availW, fontSize, lineH, &d.Input)
	d.SyncInsertedChips()
	return true, closedPreview
}
