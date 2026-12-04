// composer_attachments.go 实现主输入框内联附件芯片的编号、光标插入、增删双向联动、Cmd+Z 撤销恢复与语言切换同步。
package composer

import (
	"os"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/richinput"
	"plume/internal/ui/tokens/theme"
)

const composerDefaultLineHeight float32 = 20.0 / 14.0

func resolveAttachmentKind(att state.PendingAttachment) kit.AttachmentKind {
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

func relabelPendingAttachments(atts []state.PendingAttachment, m locales.Messages) {
	seen := make(map[kit.AttachmentKind]int, len(atts))
	for i := range atts {
		kind := resolveAttachmentKind(atts[i])
		atts[i].Kind = kind
		seen[kind]++
		atts[i].Label = kit.AttachmentDisplayName(atts[i].Name, kind, seen[kind], m)
	}
}

func (a *view) ensureAttachmentLabels(m locales.Messages) {
	need := false
	for i := range a.Attachments {
		if a.Attachments[i].Kind == "" || a.Attachments[i].Label == "" {
			need = true
			break
		}
	}
	if !need {
		return
	}
	seen := make(map[kit.AttachmentKind]int, len(a.Attachments))
	for i := range a.Attachments {
		kind := resolveAttachmentKind(a.Attachments[i])
		a.Attachments[i].Kind = kind
		seen[kind]++
		if a.Attachments[i].Label == "" {
			a.Attachments[i].Label = kit.AttachmentDisplayName(a.Attachments[i].Name, kind, seen[kind], m)
		}
	}
}

func (a *view) buildInlineAttachmentChips(m locales.Messages, p theme.Palette) []richinput.InlineChip {
	if len(a.Attachments) == 0 {
		return nil
	}
	a.ensureAttachmentLabels(m)
	chips := make([]richinput.InlineChip, len(a.Attachments))
	for i, att := range a.Attachments {
		ic, col := kit.AttachmentIconAndColor(att.Name, att.Kind, p)
		chips[i] = richinput.InlineChip{
			ID:        att.Id,
			Label:     att.Label,
			Icon:      ic,
			IconColor: col,
			Muted:     att.Bodiless,
		}
	}
	return chips
}

func (a *view) composerChipMetrics(cardW float32) (availW, fontSize, lineH float32) {
	fontSize = a.Prefs.FontSizeValue()
	if fontSize <= 0 {
		fontSize = 14
	}
	lineH = composerDefaultLineHeight
	if cardW > 32 {
		availW = cardW - 32
	}
	return availW, fontSize, lineH
}

func (a *view) hasImageAttachments() bool {
	for _, att := range a.Attachments {
		if att.IsImage {
			return true
		}
	}
	return false
}

func (a *view) syncInsertedChipSet() {
	present := a.ComposerField.PresentChipIDs()
	if len(present) == 0 {
		a.AttachmentChips.Inserted = nil
		return
	}
	next := make(map[string]bool, len(present))
	for _, id := range present {
		next[id] = true
	}
	a.AttachmentChips.Inserted = next
}

// attachPendingAttachments 为新追加的一批附件续编同门类占位名，并在输入框光标处同步落下原子内联芯片。
func (a *view) attachPendingAttachments(added []state.PendingAttachment, locale string) {
	if len(added) == 0 {
		return
	}
	if locale == "" {
		locale = a.AttachmentChips.LastLocale
	}
	if locale == "" {
		locale = i18n.Locale()
	}
	m := locales.In(locale)
	a.ensureAttachmentLabels(m)

	// 已有附件的 Label 保持不变，只从已有同门类数量继续给新附件起名，避免打乱正文中现有标记。
	seen := make(map[kit.AttachmentKind]int, len(a.Attachments)+len(added))
	for _, att := range a.Attachments {
		seen[resolveAttachmentKind(att)]++
	}
	p := theme.Compute(false, theme.AccentBlue, 0)
	newChips := make([]richinput.InlineChip, len(added))
	if a.AttachmentChips.Inserted == nil {
		a.AttachmentChips.Inserted = map[string]bool{}
	}
	for i := range added {
		kind := resolveAttachmentKind(added[i])
		added[i].Kind = kind
		seen[kind]++
		if added[i].Label == "" {
			added[i].Label = kit.AttachmentDisplayName(added[i].Name, kind, seen[kind], m)
		}
		a.Attachments = append(a.Attachments, added[i])
		a.AttachmentChips.Inserted[added[i].Id] = true
		ic, col := kit.AttachmentIconAndColor(added[i].Name, kind, p)
		newChips[i] = richinput.InlineChip{
			ID:        added[i].Id,
			Label:     added[i].Label,
			Icon:      ic,
			IconColor: col,
			Muted:     added[i].Bodiless,
		}
	}
	_, fontSize, lineH := a.composerChipMetrics(0)
	a.ComposerField.InsertChipsAtCaret(newChips, 0, fontSize, lineH, &a.Input)
	a.AttachmentChips.LastLocale = locale
	a.AttachmentChips.Version++
	if a.CurrentID != "" && a.Bus.PushDraftToSessionWindow != nil {
		a.Bus.PushDraftToSessionWindow(a.CurrentID, a.Input)
	}
}

// reconcileAttachmentsFromEditor 仅在用户主动编辑输入框时触发：
// - 撤销（Cmd+Z）带回已卸芯片时从暂存池捞回原附件；
// - 曾落位芯片从正文消失时同步卸下对应附件进暂存池并重编剩余同门类序号；
// - 未落位（unplaced）的附件不受影响。
func (a *view) reconcileAttachmentsFromEditor(c *ui.Context, cardW float32, p theme.Palette) {
	if len(a.Attachments) == 0 && len(a.AttachmentChips.Detached) == 0 {
		return
	}
	m := locales.In(c.Locale())
	present := a.ComposerField.PresentChipIDs()
	presentSet := make(map[string]bool, len(present))
	for _, id := range present {
		presentSet[id] = true
	}

	activeByID := make(map[string]state.PendingAttachment, len(a.Attachments))
	for _, att := range a.Attachments {
		activeByID[att.Id] = att
	}

	changed := false
	// 1. 优先检测 Cmd+Z 撤销恢复出来的芯片，从暂存池按文档顺序捞回。
	var restored []state.PendingAttachment
	for _, id := range present {
		if _, active := activeByID[id]; active {
			continue
		}
		if det, ok := a.AttachmentChips.Detached[id]; ok {
			restored = append(restored, det)
			delete(a.AttachmentChips.Detached, id)
			activeByID[id] = det
			changed = true
		}
	}

	// 2. 组装更新后的附件切片：若发生恢复则按文档出现次序重排已落位附件 + 保留 unplaced 附件；
	//    否则保留原顺序并卸载曾落位但此刻已消失的孤儿附件。
	var next []state.PendingAttachment
	if len(restored) > 0 {
		addedSet := make(map[string]bool, len(activeByID))
		for _, id := range present {
			if att, ok := activeByID[id]; ok && !addedSet[id] {
				next = append(next, att)
				addedSet[id] = true
			}
		}
		for _, att := range a.Attachments {
			if addedSet[att.Id] {
				continue
			}
			if a.AttachmentChips.Inserted[att.Id] {
				a.stashDetachedAttachment(att)
				continue
			}
			next = append(next, att)
			addedSet[att.Id] = true
		}
	} else {
		next = make([]state.PendingAttachment, 0, len(a.Attachments))
		for _, att := range a.Attachments {
			if a.AttachmentChips.Inserted[att.Id] && !presentSet[att.Id] {
				a.stashDetachedAttachment(att)
				changed = true
				continue
			}
			next = append(next, att)
		}
	}

	a.syncInsertedChipSet()
	if !changed {
		return
	}
	relabelPendingAttachments(next, m)
	a.Attachments = next
	a.AttachmentChips.Version++
	availW, fontSize, lineH := a.composerChipMetrics(cardW)
	chips := a.buildInlineAttachmentChips(m, p)
	a.ComposerField.SyncChipsInDoc(chips, false, availW, fontSize, lineH, &a.Input)
	if a.CurrentID != "" && a.Bus.PushDraftToSessionWindow != nil {
		a.Bus.PushDraftToSessionWindow(a.CurrentID, a.Input)
	}
}

func (a *view) stashDetachedAttachment(att state.PendingAttachment) {
	if a.AttachmentChips.Detached == nil {
		a.AttachmentChips.Detached = map[string]state.PendingAttachment{}
	}
	a.AttachmentChips.Detached[att.Id] = att
}

// detachAttachment 从顶部图片条 × 或芯片右键「移除」卸下指定附件，同步删除正文芯片并重编剩余序号。
func (a *view) detachAttachment(c *ui.Context, cardW float32, p theme.Palette, id string) {
	if id == "" {
		return
	}
	next := make([]state.PendingAttachment, 0, len(a.Attachments))
	removed := false
	for _, att := range a.Attachments {
		if att.Id == id {
			a.stashDetachedAttachment(att)
			delete(a.AttachmentChips.Inserted, id)
			removed = true
			continue
		}
		next = append(next, att)
	}
	if !removed {
		return
	}
	m := locales.In(c.Locale())
	relabelPendingAttachments(next, m)
	a.Attachments = next
	a.AttachmentChips.Version++
	availW, fontSize, lineH := a.composerChipMetrics(cardW)
	chips := a.buildInlineAttachmentChips(m, p)
	a.ComposerField.SyncChipsInDoc(chips, true, availW, fontSize, lineH, &a.Input)
	a.syncInsertedChipSet()
	if a.CurrentID != "" && a.Bus.PushDraftToSessionWindow != nil {
		a.Bus.PushDraftToSessionWindow(a.CurrentID, a.Input)
	}
}

// syncAttachmentLocaleOnChange 在界面语言切换时重算自动编号占位名并原地改写正文芯片。
func (a *view) syncAttachmentLocaleOnChange(c *ui.Context, cardW float32, p theme.Palette) {
	loc := c.Locale()
	if loc == "" || loc == a.AttachmentChips.LastLocale {
		return
	}
	prev := a.AttachmentChips.LastLocale
	a.AttachmentChips.LastLocale = loc
	if prev == "" || len(a.Attachments) == 0 {
		return
	}
	m := locales.In(loc)
	relabelPendingAttachments(a.Attachments, m)
	a.AttachmentChips.Version++
	availW, fontSize, lineH := a.composerChipMetrics(cardW)
	chips := a.buildInlineAttachmentChips(m, p)
	a.ComposerField.SyncChipsInDoc(chips, false, availW, fontSize, lineH, &a.Input)
	if a.CurrentID != "" && a.Bus.PushDraftToSessionWindow != nil {
		a.Bus.PushDraftToSessionWindow(a.CurrentID, a.Input)
	}
}

func (a *view) findAttachmentByID(id string) (state.PendingAttachment, bool) {
	for _, att := range a.Attachments {
		if att.Id == id {
			return att, true
		}
	}
	return state.PendingAttachment{}, false
}

func (a *view) previewImageAttachment(att state.PendingAttachment) {
	var lbImages []state.LightboxImage
	targetIdx := -1
	for _, item := range a.Attachments {
		if !item.IsImage {
			continue
		}
		if item.Id == att.Id {
			targetIdx = len(lbImages)
		}
		lbImages = append(lbImages, state.LightboxImage{Title: item.Name, Path: item.MediaPath})
	}
	if targetIdx >= 0 && len(lbImages) > 0 {
		a.OpenImageLightbox(lbImages, targetIdx)
	}
}

func (a *view) checkSentPathExists(m locales.Messages, label, name, srcPath string) bool {
	if strings.TrimSpace(srcPath) == "" {
		return false
	}
	if _, err := os.Stat(srcPath); err != nil {
		display := label
		if display == "" {
			display = name
		}
		a.PushToast(ui.Toast{Title: m.ChatAttachmentGoneToast(display), Type: "warning"})
		return false
	}
	return true
}

func (a *view) checkAttachmentPathExists(m locales.Messages, att state.PendingAttachment) bool {
	return a.checkSentPathExists(m, att.Label, att.Name, att.SourcePath)
}
