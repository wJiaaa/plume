// session_markdown.go 给用户气泡里的命令、@提及、技能与会话引用着色并接上点按，另含主对话回复的流式入场配置，以及复制回答时带上本轮展示过的网页。
package transcript

import (
	"cmp"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/chat/composer"
	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/richinput"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type userBubbleTokenSpec struct {
	cp             *pane.ChatPane
	msg            *state.ChatMessage
	spoken         string
	files          []kit.SentAttachment
	lbImages       []state.LightboxImage
	cwd            string
	sid            string
	bodySize       float32
	maxChipW       float32
	reduced        bool
	msgs           locales.Messages
	pal            ui.Reader[theme.Palette]
	resolveSession kit.SessionRefResolver
	attCtxMenu     *overlay.PointMenuController[userBubbleAttMenuPayload]
	chipCopyMap    map[ui.Element]map[int]string
	chipMediaMap   map[ui.Element]map[int]llm.Content
}

// attachUserBubbleInlineTokens 将附件、@session:、$skill、@工作区文件/目录、插件 @提及与行首 /命令
// 统一接入气泡 Markdown 的 InlineTokens 钩子，使内联芯片与 Markdown 引用块、粗体、列表、代码块原生共存。
func (a *view) attachUserBubbleInlineTokens(opts *markdown.Options, spec userBubbleTokenSpec) {
	if opts == nil || spec.spoken == "" {
		return
	}
	c := ui.Current()
	fallbackSessions := kit.ExtractReferencedSessionTitles(spec.msg.Text)
	referencedSkills := kit.ExtractReferencedSkills(spec.msg.Text)
	resolveSkill := func(name string) (kit.SentSkillRef, bool) {
		key := strings.ToLower(strings.TrimSpace(name))
		if key == "" {
			return kit.SentSkillRef{}, false
		}
		if ref, ok := referencedSkills[key]; ok {
			return ref, true
		}
		for _, sk := range a.app.Composer.Ac.Skills {
			if strings.EqualFold(sk.Name, key) {
				return kit.SentSkillRef{Name: sk.Name, Path: sk.Path}, true
			}
		}
		return kit.SentSkillRef{}, false
	}

	// 因为用户气泡内出现 $skill 与其他 $（如多个技能或公式符号）同段时会被 ExtDollarMath 吞成行内公式，
	// 所以只要命中至少一枚技能引用就关闭单美元行内公式（保留 $$ 与 \(...\)）。
	if strings.ContainsRune(spec.spoken, '$') && len(kit.FindSkillMentionSpans(spec.spoken, resolveSkill)) > 0 {
		opts.Extensions &^= parser.ExtDollarMath
	}

	// 预先在整段 spoken 上完成一次性【附件】匹配，确保主题切换重算 InlineTokens 时始终幂等且不重复消费附件。
	var attHits []richinput.ChipPlaceholderHit
	if len(spec.files) > 0 && strings.Contains(spec.spoken, "【") {
		attChips := make([]richinput.InlineChip, len(spec.files))
		for i, f := range spec.files {
			attChips[i] = richinput.InlineChip{ID: strconv.Itoa(i), Label: f.Label}
		}
		attHits = richinput.ScanChipPlaceholders(spec.spoken, attChips)
	}

	cleanedParas := map[ui.Element]bool{}
	registerChipMount := func(copyText string, imgCopy *llm.Content) func(ui.Element, int) {
		return func(paraEl ui.Element, runeOff int) {
			if !paraEl.Valid() {
				return
			}
			if !cleanedParas[paraEl] {
				cleanedParas[paraEl] = true
				el := paraEl
				ui.OnCleanup(func() {
					delete(cleanedParas, el)
					if spec.chipCopyMap != nil {
						delete(spec.chipCopyMap, el)
					}
					if spec.chipMediaMap != nil {
						delete(spec.chipMediaMap, el)
					}
				})
			}
			if spec.chipCopyMap != nil && copyText != "" {
				if spec.chipCopyMap[paraEl] == nil {
					spec.chipCopyMap[paraEl] = make(map[int]string, 4)
				}
				spec.chipCopyMap[paraEl][runeOff] = copyText
			}
			if spec.chipMediaMap != nil && imgCopy != nil {
				if spec.chipMediaMap[paraEl] == nil {
					spec.chipMediaMap[paraEl] = make(map[int]llm.Content, 2)
				}
				spec.chipMediaMap[paraEl][runeOff] = *imgCopy
			}
		}
	}

	makeChipToken := func(start, end int, copyText string, chipItem *display.InlineChipItem, imgCopy *llm.Content) markdown.InlineToken {
		return markdown.InlineToken{
			Start:    start,
			End:      end,
			CopyText: copyText,
			Build: func() {
				display.InlineChipBox(display.InlineChipBoxSpec{
					Chip: chipItem, FontSize: spec.bodySize, LineHeight: 24.0 / 14.0,
					MaxChipW: spec.maxChipW, ReduceMotion: spec.reduced,
				})
			},
			OnMount: registerChipMount(copyText, imgCopy),
		}
	}

	opts.InlineTokens = func(seg string, docOffset int) []markdown.InlineToken {
		if seg == "" {
			return nil
		}
		curP := spec.pal.Peek()
		segEnd := docOffset + len(seg)
		var out []markdown.InlineToken

		// 1. 附件占位符【label】
		for _, hit := range attHits {
			if hit.Start < docOffset || hit.End > segEnd {
				continue
			}
			idx, err := strconv.Atoi(hit.Chip.ID)
			if err != nil || idx < 0 || idx >= len(spec.files) {
				continue
			}
			file := spec.files[idx]
			ic, iconColFn := kit.AttachmentIconAndColor(file.Name, file.Kind)
			tip := ""
			if file.Bodiless {
				tip = spec.msgs.ChatAttachmentFilenameOnly()
			}
			var previewFn func()
			var imgCopy *llm.Content
			if file.IsImage && file.ImageIndex >= 0 && file.ImageIndex < len(spec.lbImages) {
				targetIdx := file.ImageIndex
				previewFn = func() { a.app.OpenImageLightboxFor(paneID(spec.cp), spec.lbImages, targetIdx) }
			}
			if file.IsImage && file.ImageIndex >= 0 && file.ImageIndex < len(spec.msg.Images) {
				copiedImg := spec.msg.Images[file.ImageIndex]
				if strings.TrimSpace(copiedImg.Label) == "" {
					copiedImg.Label = file.Label
				}
				imgCopy = &copiedImg
			}
			copyText := "【" + file.Label + "】"
			chipItem := &display.InlineChipItem{
				Key:       paneScopedKey(spec.cp, fmt.Sprintf("ubchip-%d-%d", spec.msg.Id, hit.Start)),
				Label:     file.Label,
				Tooltip:   tip,
				CopyText:  copyText,
				Icon:      ic,
				IconColor: iconColFn,
				Muted:     file.Bodiless,
				OnClick:   func() { composer.OpenSentAttachmentTargetFor(a.app, a.host.Composer, spec.sid, file, previewFn) },
				OnContextMenu: func(pt ui.Point) {
					if spec.attCtxMenu != nil {
						spec.attCtxMenu.Open(pt, file.Label, userBubbleAttMenuPayload{target: file, onPreviewImage: previewFn})
					}
				},
			}
			out = append(out, makeChipToken(hit.Start-docOffset, hit.End-docOffset, copyText, chipItem, imgCopy))
		}

		// 2. 历史会话引用 @session:<id>
		if strings.Contains(seg, "@session:") {
			for _, sp := range kit.FindSessionMentionSpans(seg) {
				title, exists := "", false
				if spec.resolveSession != nil {
					if liveTitle, ok := spec.resolveSession(sp.SessionID); ok {
						title = strings.TrimSpace(liveTitle)
						exists = true
					}
				}
				if title == "" && len(fallbackSessions) > 0 {
					title = strings.TrimSpace(fallbackSessions[sp.SessionID])
				}
				if !exists && title == "" {
					continue
				}
				if title == "" {
					title = sp.SessionID
				}
				var openFn func()
				if exists && a.host.OpenSession != nil {
					targetSID := sp.SessionID
					openFn = func() { a.host.OpenSession(targetSID) }
				}
				copyText := "@session:" + sp.SessionID
				chipItem := &display.InlineChipItem{
					Key:          paneScopedKey(spec.cp, fmt.Sprintf("ubsess-%d-%d", spec.msg.Id, docOffset+sp.Start)),
					Label:        title,
					Tooltip:      title,
					CopyText:     copyText,
					TruncateTail: true,
					Icon:         icons.MessagesSquare,
					IconColor:    func(cur theme.Palette) s.Color { return cur.Accent },
					Muted:        !exists,
					OnClick:      openFn,
				}
				out = append(out, makeChipToken(sp.Start, sp.End, copyText, chipItem, nil))
			}
		}

		// 3. 本地技能引用 $skill
		if strings.ContainsRune(seg, '$') {
			for _, sp := range kit.FindSkillMentionSpans(seg, resolveSkill) {
				sk := sp.Skill
				copyText := "$" + sk.Name
				var openFn func()
				if sk.Path != "" {
					base := filepath.Base(sk.Path)
					target := kit.SentAttachment{
						Name:  base,
						Label: copyText,
						Path:  sk.Path,
						Kind:  kit.DetectAttachmentKind(base, ""),
					}
					openFn = func() { composer.OpenSentAttachmentTargetFor(a.app, a.host.Composer, spec.sid, target, nil) }
				}
				chipItem := &display.InlineChipItem{
					Key:          paneScopedKey(spec.cp, fmt.Sprintf("ubskill-%d-%d", spec.msg.Id, docOffset+sp.Start)),
					Label:        copyText,
					Tooltip:      cmp.Or(sk.Path, copyText),
					CopyText:     copyText,
					TruncateTail: true,
					Icon:         icons.Sparkles,
					IconColor:    func(cur theme.Palette) s.Color { return cur.Accent },
					OnClick:      openFn,
				}
				out = append(out, makeChipToken(sp.Start, sp.End, copyText, chipItem, nil))
			}
		}

		// 4. 工作区 @文件/目录引用与插件 @提及
		if strings.ContainsRune(seg, '@') {
			for _, sp := range kit.FindAtMentionSpans(seg) {
				if strings.EqualFold(sp.Target, "compact") {
					out = append(out, markdown.InlineToken{Start: sp.Start, End: sp.End, Color: curP.Accent})
					continue
				}
				cleanTarget := strings.TrimRight(sp.Target, `/\`)
				ref := chatmd.ResolveWorkspaceFileRefFor(a.app, spec.cwd, spec.sid, cleanTarget, c)
				if ref.Ok || kit.LooksLikeFileMentionTarget(sp.Target) {
					isDir := ref.IsDir || strings.HasSuffix(sp.Target, "/") || strings.HasSuffix(sp.Target, `\`)
					label := filepath.Base(cleanTarget)
					if label == "" || label == "." || label == string(filepath.Separator) {
						label = sp.Target
					}
					kind := kit.DetectAttachmentKind(label, "")
					if isDir {
						kind = kit.AttachmentKindFolder
					}
					ic, iconColFn := kit.AttachmentIconAndColor(label, kind)
					var openFn func()
					if ref.Ok && ref.AbsPath != "" {
						target := kit.SentAttachment{
							Name:     label,
							Label:    label,
							Path:     ref.AbsPath,
							Kind:     kind,
							IsFolder: isDir,
						}
						openFn = func() { composer.OpenSentAttachmentTargetFor(a.app, a.host.Composer, spec.sid, target, nil) }
					}
					copyText := sp.Raw
					chipItem := &display.InlineChipItem{
						Key:       paneScopedKey(spec.cp, fmt.Sprintf("ubfile-%d-%d", spec.msg.Id, docOffset+sp.Start)),
						Label:     label,
						Tooltip:   sp.Target,
						CopyText:  copyText,
						Icon:      ic,
						IconColor: iconColFn,
						Muted:     !ref.Ok,
						OnClick:   openFn,
					}
					out = append(out, makeChipToken(sp.Start, sp.End, copyText, chipItem, nil))
					continue
				}
				// 插件或角色 @提及：沿用输入框 TokenMention 的浅蓝圆角胶囊着色。
				out = append(out, markdown.InlineToken{
					Start:      sp.Start,
					End:        sp.End,
					Color:      curP.Accent,
					Background: curP.Accent.Alpha(0.09),
					Radius:     curP.RXS,
					PadX:       2,
				})
			}
		}

		// 5. 行首透传 /命令高亮
		if docOffset == 0 {
			if st, ed, _, ok := kit.FindLeadingSlashCommandSpan(seg); ok {
				out = append(out, markdown.InlineToken{
					Start: st,
					End:   ed,
					Color: curP.Accent,
				})
			}
		}

		if len(out) <= 1 {
			return out
		}
		slices.SortFunc(out, func(a, b markdown.InlineToken) int {
			if a.Start != b.Start {
				return a.Start - b.Start
			}
			return b.End - a.End
		})
		dedup := out[:0]
		lastEnd := 0
		for _, tok := range out {
			if tok.Start < lastEnd {
				continue
			}
			dedup = append(dedup, tok)
			lastEnd = tok.End
		}
		return dedup
	}
}

// replyReveal 返回主对话回复的流式入场配置：节拍器放出多少字就画多少（Direct），逐字淡入，效果取用户的流式设置。
func replyReveal(a *state.App, reduced bool) *markdown.Reveal {
	fade := anim.PaceFade
	if reduced {
		fade = -1
	}
	return &markdown.Reveal{
		Unit:         markdown.ByCharacter,
		Fade:         fade,
		Phrase:       32 * time.Millisecond,
		Rush:         120 * time.Millisecond,
		Direct:       true,
		CompleteTail: true,
		StreamEffect: func() markdown.StreamTextConfig { return ui.Untrack(a.Prefs.ResolvedStreamText) },
	}
}

// replyToolResults 返回回答 m 所在这一轮里、到 m 为止的全部工具调用。
func replyToolResults(view *state.SessionView, m *state.ChatMessage) []*state.ToolCallEntry {
	if view == nil {
		return m.ToolCalls
	}
	end := slices.Index(view.Messages, m)
	if end < 0 {
		return m.ToolCalls
	}
	start := end
	for start > 0 && !view.Messages[start-1].Mine {
		start--
	}
	var calls []*state.ToolCallEntry
	for _, step := range view.Messages[start : end+1] {
		calls = append(calls, step.ToolCalls...)
	}
	return calls
}

// copyReplyWithPages 复制回答；这一轮展示过网页时连同截图和文字一起放进剪贴板。
func (a *view) copyReplyWithPages(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage, reply string, msgs locales.Messages) {
	c := ui.Current()
	var parts []string
	var shots []llm.Content
	for _, call := range replyToolResults(view, m) {
		if call == nil || len(call.Details) == 0 {
			continue
		}
		text, png, ok := a.host.PageCopy(paneSessionID(cp, view), call.Details)
		if !ok {
			continue
		}
		parts = append(parts, text)
		if len(png) > 0 {
			shots = append(shots, llm.Content{Type: "image", MediaType: "image/png", Data: base64.StdEncoding.EncodeToString(png)})
		}
	}
	if reply != "" {
		parts = append(parts, reply)
	}
	text := strings.Join(parts, "\n\n")
	if len(shots) > 0 && a.host.Composer != nil && a.host.Composer.BuildMessageClipboardData != nil {
		if data, ok := a.host.Composer.BuildMessageClipboardData(text, shots, nil, "", msgs); ok {
			c.Clipboard().SetData(data)
			return
		}
	}
	c.WriteClipboard(text)
}
