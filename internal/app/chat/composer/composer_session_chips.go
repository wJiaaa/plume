// composer_session_chips.go 实现输入框 @session:<id> 会话引用与 $skill 技能引用的内联芯片构造、实时芯片化与交互菜单。
package composer

import (
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/richinput"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildInlineEditChips 为用户气泡原地富文本编辑器构造当前消息的附件、@session: 与 $skill 内联芯片清单，
// 直接复用主输入框的芯片样式与 RawToken 契约，避免编辑态回退为裸占位符或原始 UUID。
func BuildInlineEditChips(a *state.App, msg *statetranscript.ChatMessage, text string, msgs locales.Messages) []richinput.InlineChip {
	if msg == nil {
		return nil
	}
	var out []richinput.InlineChip
	for _, f := range kit.ResolveSentAttachments(msg.Images, msg.FileRefs, msg.Text, msgs) {
		ic, iconColFn := kit.AttachmentIconAndColor(f.Name, f.Kind)
		out = append(out, richinput.InlineChip{
			ID:        f.Key,
			Label:     f.Label,
			Icon:      ic,
			IconColor: iconColFn,
			Muted:     f.Bodiless,
		})
	}
	if strings.Contains(text, "@session:") {
		fallback := kit.ExtractReferencedSessionTitles(msg.Text)
		seen := map[string]bool{}
		for _, refID := range kit.ExtractSessionMentionIDs(text) {
			if seen[refID] {
				continue
			}
			seen[refID] = true
			title := ""
			if a != nil {
				if sum, ok := a.FindSession(refID); ok && sum.SessionKind() != session.SessionKindChild {
					title = strings.TrimSpace(sum.Title)
					if title == "" {
						title = msgs.TrayNewSessionFallback()
					}
				}
			}
			if title == "" {
				title = strings.TrimSpace(fallback[refID])
			}
			if title != "" {
				out = append(out, makeInlineSessionChip(refID, title))
			}
		}
	}
	if strings.ContainsRune(text, '$') {
		refSkills := kit.ExtractReferencedSkills(msg.Text)
		seen := map[string]bool{}
		matchSkill := func(name string) (kit.SentSkillRef, bool) {
			key := strings.ToLower(strings.TrimSpace(name))
			if ref, ok := refSkills[key]; ok {
				return ref, true
			}
			if a != nil {
				if ref, ok := findLoadedSkillAcrossPanes(a, key); ok {
					return ref, true
				}
			}
			return kit.SentSkillRef{}, false
		}
		for _, sp := range kit.FindSkillMentionSpans(text, matchSkill) {
			key := strings.ToLower(sp.Skill.Name)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, makeInlineSkillChip(sp.Skill.Name))
		}
	}
	return out
}

func findLoadedSkillAcrossPanes(a *state.App, key string) (kit.SentSkillRef, bool) {
	var (
		matched kit.SentSkillRef
		ok      bool
	)
	newView(a, nil).forEachComposerPane(func(_ string, comp *pane.ComposerUIState) {
		if ok {
			return
		}
		for _, sk := range comp.Ac.Skills {
			if strings.EqualFold(sk.Name, key) {
				matched = kit.SentSkillRef{Name: sk.Name, Path: sk.Path}
				ok = true
				return
			}
		}
	})
	return matched, ok
}

func makeInlineSessionChip(sessionID, title string) richinput.InlineChip {
	return richinput.InlineChip{
		ID:           pane.SessionChipID(sessionID),
		Label:        title,
		RawToken:     "@session:" + sessionID,
		CopyText:     "@session:" + sessionID,
		Icon:         icons.MessagesSquare,
		IconColor:    func(cur theme.Palette) s.Color { return cur.Accent },
		TruncateTail: true,
	}
}

func makeInlineSkillChip(name string) richinput.InlineChip {
	label := "$" + name
	return richinput.InlineChip{
		ID:           pane.SkillChipID(name),
		Label:        label,
		RawToken:     label,
		CopyText:     label,
		Icon:         icons.Sparkles,
		IconColor:    func(cur theme.Palette) s.Color { return cur.Accent },
		TruncateTail: true,
	}
}

func (a *view) lookupDraftSkill(ac *pane.ComposerAutocompleteState, name string) (pane.LocalSkill, bool) {
	if ac == nil || strings.TrimSpace(name) == "" {
		return pane.LocalSkill{}, false
	}
	for _, sk := range ac.Skills {
		if strings.EqualFold(sk.Name, name) {
			return sk, true
		}
	}
	return pane.LocalSkill{}, false
}

func (a *view) collectDraftSkillRefs(draft *pane.ComposerDraftState, ac *pane.ComposerAutocompleteState) []pane.LocalSkill {
	if draft == nil || ac == nil || len(ac.Skills) == 0 {
		return nil
	}
	hasInput := strings.ContainsRune(draft.Input, '$')
	hasPending := strings.ContainsRune(draft.PendingDraft, '$')
	present := draft.ComposerField.PresentChipIDs()
	if !hasInput && !hasPending && len(present) == 0 {
		return nil
	}
	var out []pane.LocalSkill
	var seen map[string]bool
	addName := func(raw string) {
		sk, ok := a.lookupDraftSkill(ac, raw)
		if !ok {
			return
		}
		key := strings.ToLower(sk.Name)
		if seen == nil {
			seen = make(map[string]bool, 4)
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, sk)
	}
	matchFn := func(name string) (kit.SentSkillRef, bool) {
		sk, ok := a.lookupDraftSkill(ac, name)
		if !ok {
			return kit.SentSkillRef{}, false
		}
		return kit.SentSkillRef{Name: sk.Name, Path: sk.Path}, true
	}
	if hasInput {
		for _, sp := range kit.FindSkillMentionSpans(draft.Input, matchFn) {
			addName(sp.Skill.Name)
		}
	}
	if hasPending {
		for _, sp := range kit.FindSkillMentionSpans(draft.PendingDraft, matchFn) {
			addName(sp.Skill.Name)
		}
	}
	for _, cid := range present {
		if name, ok := pane.ParseSkillChipID(cid); ok {
			addName(name)
		}
	}
	return out
}

func (a *view) buildInlineSkillChipsFor(draft *pane.ComposerDraftState, ac *pane.ComposerAutocompleteState) []richinput.InlineChip {
	refs := a.collectDraftSkillRefs(draft, ac)
	if len(refs) == 0 {
		return nil
	}
	chips := make([]richinput.InlineChip, 0, len(refs))
	for _, sk := range refs {
		chips = append(chips, makeInlineSkillChip(sk.Name))
	}
	return chips
}

func (a *view) skillChipsSignatureFor(draft *pane.ComposerDraftState, ac *pane.ComposerAutocompleteState) uint64 {
	refs := a.collectDraftSkillRefs(draft, ac)
	if len(refs) == 0 {
		return 0
	}
	var sig uint64 = 14695981039346656037
	for _, sk := range refs {
		sig = kit.FnvMixString(kit.FnvMixString(sig, sk.Name), sk.Path)
	}
	return sig
}

func (a *view) resolveSessionChipTitle(sessionID string, m locales.Messages) (string, bool) {
	if a == nil || a.app == nil || sessionID == "" {
		return "", false
	}
	sum, ok := a.app.FindSession(sessionID)
	if !ok || sum.SessionKind() == session.SessionKindChild {
		return "", false
	}
	if title := strings.TrimSpace(sum.Title); title != "" {
		return title, true
	}
	return m.TrayNewSessionFallback(), true
}

func (a *view) collectDraftSessionRefIDs(draft *pane.ComposerDraftState) []string {
	if draft == nil {
		return nil
	}
	hasInput := strings.Contains(draft.Input, "@session:")
	hasPending := strings.Contains(draft.PendingDraft, "@session:")
	present := draft.ComposerField.PresentChipIDs()
	if !hasInput && !hasPending && len(present) == 0 {
		return nil
	}
	var ids []string
	var seen map[string]bool
	add := func(sid string) {
		if sid == "" {
			return
		}
		if seen == nil {
			seen = make(map[string]bool, 4)
		}
		if seen[sid] {
			return
		}
		seen[sid] = true
		ids = append(ids, sid)
	}
	if hasInput {
		for _, sid := range kit.ExtractSessionMentionIDs(draft.Input) {
			add(sid)
		}
	}
	if hasPending {
		for _, sid := range kit.ExtractSessionMentionIDs(draft.PendingDraft) {
			add(sid)
		}
	}
	for _, cid := range present {
		if sid, ok := pane.ParseSessionChipID(cid); ok {
			add(sid)
		}
	}
	return ids
}

func (a *view) buildInlineSessionChipsFor(draft *pane.ComposerDraftState, m locales.Messages) []richinput.InlineChip {
	ids := a.collectDraftSessionRefIDs(draft)
	if len(ids) == 0 {
		return nil
	}
	chips := make([]richinput.InlineChip, 0, len(ids))
	for _, sid := range ids {
		title, ok := a.resolveSessionChipTitle(sid, m)
		if !ok {
			continue
		}
		chips = append(chips, makeInlineSessionChip(sid, title))
	}
	return chips
}

func (a *view) sessionChipsSignatureFor(draft *pane.ComposerDraftState, m locales.Messages) uint64 {
	ids := a.collectDraftSessionRefIDs(draft)
	if len(ids) == 0 {
		return 0
	}
	var sig uint64 = 14695981039346656037
	for _, sid := range ids {
		title, ok := a.resolveSessionChipTitle(sid, m)
		if !ok {
			continue
		}
		sig = kit.FnvMixString(kit.FnvMixString(sig, sid), title)
	}
	return sig
}

func (a *view) materializeRawSessionChipsFor(pc paneComposer, cardW float32, loc string) bool {
	if pc.draft == nil {
		return false
	}
	var chips []richinput.InlineChip
	if strings.Contains(pc.draft.Input, "@session:") {
		chips = append(chips, a.buildInlineSessionChipsFor(pc.draft, locales.In(loc))...)
	}
	if strings.ContainsRune(pc.draft.Input, '$') {
		chips = append(chips, a.buildInlineSkillChipsFor(pc.draft, pc.ac)...)
	}
	if len(chips) == 0 {
		return false
	}
	availW, fs, lh := a.composerChipMetrics(cardW)
	return pc.draft.ComposerField.MaterializeRawTokenChipsInDoc(chips, availW, fs, lh, &pc.draft.Input)
}

func (a *view) openSkillChipTargetFor(pc paneComposer, skillName string) {
	sk, ok := a.lookupDraftSkill(pc.ac, skillName)
	if !ok || strings.TrimSpace(sk.Path) == "" {
		return
	}
	base := filepath.Base(sk.Path)
	a.openSentAttachmentTargetFor(pc.sid(), kit.SentAttachment{
		Name:  base,
		Label: "$" + sk.Name,
		Path:  sk.Path,
		Kind:  kit.DetectAttachmentKind(base, ""),
	}, nil)
}

func (a *view) removeSkillChipFor(pc paneComposer, skillName string) {
	if pc.draft == nil || skillName == "" {
		return
	}
	if !pc.draft.ComposerField.RemoveChipsByID(pane.SkillChipID(skillName), &pc.draft.Input) {
		return
	}
	a.syncDraftCrossWindow(pc)
	pc.cp.EnsureComposer().ComposerSignals().BumpDraft()
}

func (a *view) renderSkillChipMenuFor(pc paneComposer, skillName string, closeMenu func()) {
	add := func(key string, title func() string, danger bool, run func()) {
		overlay.MenuItem(overlay.MenuItemSpec{
			Key: key, Title: title, Danger: danger,
			OnClick: func() {
				closeMenu()
				run()
			},
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		if sk, ok := a.lookupDraftSkill(pc.ac, skillName); ok && strings.TrimSpace(sk.Path) != "" {
			add("skill-open", locales.ChatAttachmentMenuOpen, false, func() {
				a.openSkillChipTargetFor(pc, skillName)
			})
			overlay.MenuSeparator()
		}
		add("skill-rm", locales.CommonRemove, true, func() {
			a.removeSkillChipFor(pc, skillName)
		})
	})
}

// composerTokensVersionFor 聚合本地扩展、插件/引擎斜杠命令、插件美元命令与 MCP 提示词版本，
// 确保所有已注册的 / 与 $ 命令在增删或切换引擎后立即同步输入框高亮。
func (a *view) composerTokensVersionFor(pc paneComposer, m locales.Messages) int {
	compSig := pc.cp.EnsureComposer().ComposerSignals()
	_, _, _ = compSig.WatchAutocompleteRev(), compSig.WatchDraftRev(), a.app.ModelCatalogRev()
	ps := a.app.PluginsSignals()
	_, _ = ps.WatchRules(), ps.WatchCatalog()
	h := uint64(pc.ac.ExtCacheGen)<<20 ^ uint64(len(pc.ac.Commands))<<10 ^ uint64(len(pc.ac.Skills))
	h ^= a.mcpPromptsSignature(pane.TriggerSlash)
	for _, e := range a.slashCommandEntriesFor(pc.sid(), m, pc.ac.Commands) {
		h = kit.FnvMixString(h, e.Name)
	}
	if a.host.DollarCommands != nil {
		for _, e := range a.host.DollarCommands(m) {
			h = kit.FnvMixString(h, e.Name)
		}
	}
	return int(h)
}

// composerMatchTokensFor 汇总内置、磁盘、插件、外部引擎、MCP 全部斜杠命令与全部技能/插件美元命令，
// 交给 kit.MatchComposerTokens 执行统一的输入框词元着色。
func (a *view) composerMatchTokensFor(
	pc paneComposer,
	m locales.Messages,
	paraIndex int,
	style richtext.ParagraphStyle,
	text string,
) []richinput.TokenSpan {
	slashEntries := a.slashCommandEntriesFor(pc.sid(), m, pc.ac.Commands)
	slashNames := make([]string, 0, len(slashEntries)+4)
	for _, e := range slashEntries {
		slashNames = append(slashNames, e.Name)
	}
	if mgr := a.mcpManager(); mgr != nil {
		for _, promptCmd := range mgr.ListPromptCommands() {
			slashNames = append(slashNames, promptCmd.CommandName)
		}
	}
	var dollarNames []string
	if len(pc.ac.Skills) > 0 {
		dollarNames = make([]string, 0, len(pc.ac.Skills)+4)
		for _, sk := range pc.ac.Skills {
			dollarNames = append(dollarNames, sk.Name)
		}
	}
	if a.host.DollarCommands != nil {
		for _, e := range a.host.DollarCommands(m) {
			dollarNames = append(dollarNames, e.Name)
		}
	}
	return kit.MatchComposerTokens(slashNames, dollarNames, paraIndex, style, text)
}

func queueItemPreview(q session.QueueItem, m locales.Messages) string {
	return queueItemPreviewFor(nil, q, m)
}

func (a *view) queueItemPreview(q session.QueueItem, m locales.Messages) string {
	if a == nil {
		return queueItemPreviewFor(nil, q, m)
	}
	return queueItemPreviewFor(a.app, q, m)
}

func queueItemPreviewFor(app *state.App, q session.QueueItem, m locales.Messages) string {
	resolveSession := func(sid string) (string, bool) {
		if app == nil {
			return "", false
		}
		sum, ok := app.FindSession(sid)
		if !ok || sum.SessionKind() == session.SessionKindChild {
			return "", false
		}
		if title := strings.TrimSpace(sum.Title); title != "" {
			return title, true
		}
		return m.TrayNewSessionFallback(), true
	}
	preview := strings.TrimSpace(q.Preview)
	if preview == "" {
		preview = strings.TrimSpace(kit.ResolveReadableSpokenText(q.Text, q.DisplayText, resolveSession))
	} else if strings.Contains(preview, "@session:") {
		preview = strings.TrimSpace(kit.ResolveReadableSpokenText(q.Text, preview, resolveSession))
	}
	if nl := strings.IndexAny(preview, "\r\n"); nl >= 0 {
		preview = preview[:nl]
	}
	if preview == "" && len(q.Attachments) > 0 {
		return m.ChatQueueAttachmentsPreview(len(q.Attachments))
	}
	return preview
}

// buildQueuePreviewSpans 为排队单行预览中的 @提及、$技能与行首 /命令附加主题强调色，避免与输入框和气泡脱节。
func buildQueuePreviewSpans(preview string, pal ui.Reader[theme.Palette]) []ui.Span {
	if preview == "" {
		return nil
	}
	cur := pal.Get()
	baseStyle := s.Of(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightMedium), s.TextColor(cur.Ink))
	type tokRange struct {
		start, end int
		pill       bool
	}
	var hits []tokRange
	if st, ed, _, ok := kit.FindLeadingSlashCommandSpan(preview); ok {
		hits = append(hits, tokRange{start: st, end: ed})
	}
	for _, sp := range kit.FindSkillMentionSpans(preview, func(name string) (kit.SentSkillRef, bool) {
		return kit.SentSkillRef{Name: name}, true
	}) {
		hits = append(hits, tokRange{start: sp.Start, end: sp.End})
	}
	for _, sp := range kit.FindAtMentionSpans(preview) {
		hits = append(hits, tokRange{start: sp.Start, end: sp.End, pill: true})
	}
	if len(hits) == 0 {
		return []ui.Span{{Text: preview, Style: baseStyle}}
	}
	slices.SortFunc(hits, func(a, b tokRange) int {
		if a.start != b.start {
			return a.start - b.start
		}
		return b.end - a.end
	})
	spans := make([]ui.Span, 0, len(hits)*2+1)
	cursor := 0
	for _, h := range hits {
		if h.start < cursor {
			continue
		}
		if h.start > cursor {
			spans = append(spans, ui.Span{Text: preview[cursor:h.start], Style: baseStyle})
		}
		tokStyle := s.Of(baseStyle, s.TextColor(cur.Accent))
		if h.pill {
			tokStyle = s.Of(tokStyle, s.Background(cur.Accent.Alpha(0.09)), s.Radius(cur.RXS), s.Padding(0, 2))
		}
		spans = append(spans, ui.Span{Text: preview[h.start:h.end], Style: tokStyle})
		cursor = h.end
	}
	if cursor < len(preview) {
		spans = append(spans, ui.Span{Text: preview[cursor:], Style: baseStyle})
	}
	return spans
}

func (a *view) openSessionChipTargetFor(sessionID string) {
	if sessionID == "" || a.host.SessionActions == nil {
		return
	}
	a.host.SessionActions.OpenSession(sessionID)
}

func (a *view) removeSessionChipFor(pc paneComposer, sessionID string) {
	if pc.draft == nil || sessionID == "" {
		return
	}
	if !pc.draft.ComposerField.RemoveChipsByID(pane.SessionChipID(sessionID), &pc.draft.Input) {
		return
	}
	a.syncDraftCrossWindow(pc)
	pc.cp.EnsureComposer().ComposerSignals().BumpDraft()
}

func (a *view) renderSessionChipMenuFor(pc paneComposer, sessionID string, closeMenu func()) {
	add := func(key string, title func() string, danger bool, run func()) {
		overlay.MenuItem(overlay.MenuItemSpec{
			Key: key, Title: title, Danger: danger,
			OnClick: func() {
				closeMenu()
				run()
			},
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		if a.host.SessionActions != nil {
			add("sess-open", locales.ChatAttachmentMenuOpen, false, func() {
				a.openSessionChipTargetFor(sessionID)
			})
			overlay.MenuSeparator()
		}
		add("sess-rm", locales.CommonRemove, true, func() {
			a.removeSessionChipFor(pc, sessionID)
		})
	})
}
