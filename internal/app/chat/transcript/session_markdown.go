// session_markdown.go 给插件原生视图（拍档群聊）按主对话回复的样子画一段正文：Markdown 选项、看大图左右翻与流式放字的节拍都和主对话相同。
// 核心入口为 BuildSessionMarkdown 与 SessionMarkdownOptions；replyReveal 是主对话回复与插件正文共用的入场配置。
package transcript

import (
	"cmp"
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
	stateoverlay "plume/internal/app/state/interaction/overlay"
	statetranscript "plume/internal/app/state/interaction/transcript"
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

// BuildSessionMarkdown 用主对话正文的同一套 Markdown 选项渲染插件原生视图里的一段正文：代码块、文件链接、表格与图片都和主对话一致。
// 文件链接与图片按 cwd、sessionID 解析；stream 非 nil 时按主对话回复的节拍流式渲染、done 返回真后收尾；bubble 为真时按用户气泡样式。
// settled 非 nil 时实时写入这段正文是否已全部放完（静态正文、空文、减少动效与放完积压字均立即写入 true）。
func BuildSessionMarkdown(a *state.App, h *Host, key, sessionID, cwd, text string, stream func() string, done func() bool, settled *ui.Signal[bool], bubble bool) {
	src := func() string { return text }
	if stream != nil {
		src = stream
	}
	opts := SessionMarkdownOptions(a, h, sessionID, cwd, bubble, src)
	switch rp := h.finishingPace(sessionID, text); {
	case stream != nil:
		buildPacedStream(a, h.replyPaceFor(sessionID, ui.Current().Now()), key, opts, stream, done, settled)
	case rp != nil:
		// 回复刚落定时流式那行可能还有字没放出来：落定这行接着同一条时间线放完，不一下子整段蹦出来。
		buildPacedStream(a, rp, key, opts, src, func() bool { return true }, settled)
	case strings.TrimSpace(text) != "":
		markdown.View(text, opts).Key(key)
		markStaticSettled(settled)
	default:
		markStaticSettled(settled)
	}
}

func markStaticSettled(settled *ui.Signal[bool]) {
	if settled == nil || settled.Peek() {
		return
	}
	// 通过 Post 异步写回，避免在构建体内直接写外部信号或挂无依赖 StaticEffect。
	ui.Current().Post(func() { settled.Set(true) })
}

// SessionMarkdownOptions 返回 BuildSessionMarkdown 用的 Markdown 选项：与主对话回复（或用户气泡）同一套，
// 图片点开看大图、文件链接点开预览（视频在预览里播放）、代码块带复制与高亮，都按 cwd、sessionID 解析。
// text 返回整段正文，点开一张图时收齐这段正文里的全部本机图片，像主对话回复那样左右翻。
func SessionMarkdownOptions(a *state.App, h *Host, sessionID, cwd string, bubble bool, text func() string) *markdown.Options {
	var mdHost *chatmd.Host
	if h != nil {
		mdHost = h.Markdown
	}
	kind := chatmd.KindReply
	if bubble {
		kind = chatmd.KindBubble
	}
	// 消息号传 0：插件正文不挂主对话按消息绑定的选择卡，```choices 按普通代码块显示。
	opts := chatmd.OptionsForSession(a, mdHost, theme.Peek(), cwd, sessionID, 0, kind)
	// 没有消息号就找不到同一条回复里的其它图，所以按正文本身收图，与文档预览走同一个入口。
	if mdHost != nil && mdHost.OpenDocumentMarkdownImageLightbox != nil && text != nil {
		open := mdHost.OpenDocumentMarkdownImageLightbox
		opts.OpenImage = func(info markdown.ImageInfo) { open(cwd, text(), info.URL, cmp.Or(info.Alt, info.Title)) }
	}
	if bubble {
		pal := theme.Reader()
		opts.InlineTokens = func(seg string, docOffset int) []markdown.InlineToken {
			return scanSimpleBubbleInlineTokens(seg, docOffset, pal.Peek())
		}
	}
	return opts
}

// scanSimpleBubbleInlineTokens 为拍档群聊等轻量用户气泡着色 @成员/@所有人、@文件提及与行首 /命令，
// 视觉样式与输入框 richinput 的 TokenMention / TokenCommand 完全一致。
func scanSimpleBubbleInlineTokens(seg string, docOffset int, cur theme.Palette) []markdown.InlineToken {
	if seg == "" {
		return nil
	}
	var out []markdown.InlineToken
	if docOffset == 0 {
		if st, ed, _, ok := kit.FindLeadingSlashCommandSpan(seg); ok {
			out = append(out, markdown.InlineToken{
				Start: st,
				End:   ed,
				Color: cur.Accent,
			})
		}
	}
	for _, sp := range kit.FindAtMentionSpans(seg) {
		out = append(out, markdown.InlineToken{
			Start:      sp.Start,
			End:        sp.End,
			Color:      cur.Accent,
			Background: cur.Accent.Alpha(0.09),
			Radius:     cur.RXS,
			PadX:       2,
		})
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

type userBubbleTokenSpec struct {
	cp             *pane.ChatPane
	msg            *statetranscript.ChatMessage
	spoken         string
	files          []kit.SentAttachment
	lbImages       []stateoverlay.LightboxImage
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

// replyPace 是一个会话正在放字的回复的时间线。流式那行与回复落定后的那行共用它，切走再回来接着放，
// 和主对话同一条回复从流式到落定不换节拍一样。
type replyPace struct {
	pace *anim.StreamPace
	// fed 是交给节拍器排过的正文；finishing 表示流已结束、只剩没放完的字；used 是最近一次推进的时刻。
	fed       string
	finishing bool
	used      time.Time
}

// replyPaceKeep 是时间线闲置多久后清掉：切走后再没回来的流不一直占着。
const replyPaceKeep = 10 * time.Minute

// feed 把流来的正文交给时间线：接着来的字照排；只是短了一截（宿主去首尾空白、交接记录整段收走）时仍按长的那份排，
// 节拍器见到变短会从头重放；不是接着来的字（会话开了新的一轮）就换一条新的时间线。
func (rp *replyPace) feed(raw string) {
	switch {
	case strings.HasPrefix(raw, rp.fed):
		rp.fed = raw
	case !strings.HasPrefix(rp.fed, raw):
		rp.pace, rp.fed, rp.finishing = nil, raw, false
	}
}

// replyPaceFor 取会话的放字时间线，没有就新建，并顺手清掉闲置太久的；没有会话时每次给一条新的。
func (h *Host) replyPaceFor(sessionID string, now time.Time) *replyPace {
	if h == nil || sessionID == "" {
		return &replyPace{}
	}
	for sid, rp := range h.replyPaces {
		if sid != sessionID && now.Sub(rp.used) > replyPaceKeep {
			delete(h.replyPaces, sid)
		}
	}
	rp := h.replyPaces[sessionID]
	if rp == nil {
		if h.replyPaces == nil {
			h.replyPaces = map[string]*replyPace{}
		}
		rp = &replyPace{}
		h.replyPaces[sessionID] = rp
	}
	return rp
}

// finishingPace 返回会话里流已结束、但 text 还没放完的时间线；text 不是那段流的正文时返回 nil。
func (h *Host) finishingPace(sessionID, text string) *replyPace {
	if h == nil || sessionID == "" {
		return nil
	}
	rp := h.replyPaces[sessionID]
	if rp == nil || !rp.finishing || rp.pace == nil || rp.pace.MaxShown() >= len(text) {
		return nil
	}
	if !strings.HasPrefix(rp.fed, text) && !strings.HasPrefix(text, rp.fed) {
		return nil
	}
	return rp
}

// buildPacedStream 照主对话回复的节拍流式画正文：新到的字交给会话的时间线，按用户流式设置里的单位与速度平滑放出，
// 已放出过的字挂上时直接显示、不再淡入一遍。
func buildPacedStream(a *state.App, rp *replyPace, key string, opts *markdown.Options, stream func() string, done func() bool, settled *ui.Signal[bool]) {
	c := ui.Current()
	reducedPal := theme.ReducedOf(theme.Reader())
	reduced := func() bool {
		rp := reducedPal()
		return a.ReduceMotion() || rp
	}
	finished := func() bool { return done != nil && done() }
	eval := func(now time.Time) (string, bool, bool, time.Time) {
		raw, fin := ui.Untrack(stream), ui.Untrack(finished)
		rp.feed(raw)
		rp.finishing, rp.used = fin, now
		cfg := ui.Untrack(a.Prefs.ResolvedStreamText)
		shown, wake := anim.AdvanceReplyPrefixFor(&rp.pace, rp.fed, fin, now, ui.Untrack(reduced), string(cfg.ActiveUnit()), cfg.ActiveSpeed())
		if shown < len(raw) {
			return raw[:shown], false, false, wake
		}
		return raw, fin, fin, wake
	}
	rp.feed(ui.Untrack(stream))
	prevShown := rp.pace.MaxShown()
	initText, initDone, initSettled, initWake := eval(c.Now())
	textSig, doneSig := ui.NewSignal(initText), ui.NewSignal(initDone)
	var cancelWake func()
	var advance func(time.Time)
	needFrame := false
	loop := ui.OnFrame(func(f ui.Frame) bool {
		needFrame = false
		advance(f.Now)
		return needFrame
	})
	loop.Stop()
	stopWake := func() {
		if cancelWake != nil {
			cancelWake()
			cancelWake = nil
		}
		needFrame = false
		loop.Stop()
	}
	ui.OnCleanup(stopWake)
	// 下一个字很快就到时逐帧推，远一些就定时醒来，和主对话回复一样不空转。
	scheduleWake := func(now, wake time.Time) {
		if wake.IsZero() {
			return
		}
		if wait := wake.Sub(now); wait <= 25*time.Millisecond {
			needFrame = true
			loop.Start()
			return
		}
		cancelWake = c.After(wake.Sub(now), func() {
			cancelWake = nil
			advance(c.Now())
		})
	}
	advance = func(now time.Time) {
		stopWake()
		text, fin, isSettled, wake := eval(now)
		textSig.Set(text)
		doneSig.Set(fin)
		if settled != nil {
			settled.Set(isSettled)
		}
		scheduleWake(now, wake)
	}
	scheduleWake(c.Now(), initWake)
	ui.Watch(func() uint64 {
		cfg := a.Prefs.ResolvedStreamText()
		h := kit.FnvMixUint64(kit.FnvMixString(kit.FnvMixString(fnvMixStreamText(0, stream()), string(cfg.Effect)), string(cfg.ActiveUnit())), uint64(cfg.ActiveSpeed()))
		return kit.FnvMixBool(kit.FnvMixBool(h, finished()), reduced())
	}, func(_, _ uint64) { advance(c.Now()) })
	if settled != nil && settled.Peek() != initSettled {
		c.Post(func() { settled.Set(initSettled) })
	}
	opts.Reveal = replyReveal(a, ui.Untrack(reduced))
	markdown.StreamFrom(textSig, doneSig, min(len(initText), prevShown), opts).Key(key)
}
