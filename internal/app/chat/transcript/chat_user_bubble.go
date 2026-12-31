// chat_user_bubble.go 渲染面向指定 ChatPane 的用户消息气泡及其原位行内编辑器。
package transcript

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/app/chat/composer"
	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/chat/transcript/viewport"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/richinput"
	uicomposer "plume/internal/ui/engines/richinput/composer"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type userBubbleAttMenuPayload struct {
	target         kit.SentAttachment
	onPreviewImage func()
}

// BuildStaticMarkdown 使用应用当前的 Markdown 主题渲染一段只读静态 Markdown 正文（供子会话任务简报与报告卡复用）。
func BuildStaticMarkdown(a *state.App, h *Host, key, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	opts := &markdown.Options{HardBreaks: true}
	if a != nil && theme.IsBound() {
		pal := theme.Reader()
		mdHost := h.orEmpty().Markdown
		opts.Theme = func() *markdown.Theme { return chatmd.ReplyMarkdownTheme(a, mdHost, pal.Get()) }
	}
	markdown.View(text, opts).Key(key)
}

// isChildFirstUserMsg 判断 m 是否为子会话自定义任务简报钩子应当接管的主 Agent 派发消息（首条或 origin=="parent"）。
func isChildFirstUserMsg(view *state.SessionView, cp *pane.ChatPane, m *statetranscript.ChatMessage) bool {
	if cp == nil || cp.Child.RenderFirstUserMsg == nil || m == nil || view == nil || !m.Mine {
		return false
	}
	if m.Origin == "parent" {
		return true
	}
	for _, other := range view.Messages {
		if other != nil && other.Mine {
			return other.Id == m.Id
		}
	}
	return false
}

// paneUserText 返回用户消息在这个窗格里给人看的正文：宿主给了 UserText 时按它改写，改写成空串时照原文。
func paneUserText(cp *pane.ChatPane, m *statetranscript.ChatMessage) string {
	text := m.SpokenText()
	if cp != nil && cp.Child.UserText != nil {
		if shown := cp.Child.UserText(text); strings.TrimSpace(shown) != "" {
			return shown
		}
	}
	return text
}

// isLastAssistantMsg 判断 msgID 是否为当前会话视图中最后一条非用户消息。
func isLastAssistantMsg(view *state.SessionView, msgID int) bool {
	if view == nil {
		return false
	}
	for i := len(view.Messages) - 1; i >= 0; i-- {
		if m := view.Messages[i]; m != nil && !m.Mine {
			return m.Id == msgID
		}
	}
	return false
}

func isChildSuppressedReply(view *state.SessionView, cp *pane.ChatPane, m *statetranscript.ChatMessage) bool {
	if cp == nil || cp.Child.FilterReplyText == nil || m == nil {
		return false
	}
	return strings.TrimSpace(cp.Child.FilterReplyText(m.Id, isLastAssistantMsg(view, m.Id), m.Text)) == ""
}

func (a *view) resolveBubbleSessionFor(msgs locales.Messages) kit.SessionRefResolver {
	return func(sid string) (string, bool) {
		sum, ok := a.app.FindSession(sid)
		if !ok || sum.SessionKind() == session.SessionKindChild {
			return "", false
		}
		if title := strings.TrimSpace(sum.Title); title != "" {
			return title, true
		}
		return msgs.TrayNewSessionFallback(), true
	}
}

func paneAllowsInlineEdit(cp *pane.ChatPane, editing bool) bool {
	return editing && (cp == nil || cp.Child.CanStartOwnTurn())
}

// buildUserBubbleFor 为目标 ChatPane 渲染用户消息气泡：
// 上方 80×80 正方形缩略图、SpokenText 行内附件芯片或 Markdown 气泡、超过 14 行自动折叠与原地行内编辑器。
func (a *view) buildUserBubbleFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	m *statetranscript.ChatMessage,
	readLastUser, readRunning func() bool,
	freshMount bool,
	arriveTracker *anim.UserBubbleArriveTracker,
	turnTracker *viewport.TurnAnchorTracker,
	jumpFlash *viewport.JumpFlashTracker,
	readColW func() float32,
	chipCopyMap map[ui.Element]map[int]string,
	chipMediaMap map[ui.Element]map[int]llm.Content,
) {
	c, pal := ui.Current(), theme.Reader()
	readMsgs := localeMsgsReader()
	readRed := a.reducedReader(pal)
	cwd, reduced := a.paneCWD(cp, view), ui.Untrack(readRed)

	row := ui.Column().Key(paneScopedKey(cp, fmt.Sprintf("msg-%d", m.Id))).Style(s.Width(s.Fill), s.Align(s.End))

	if !m.InlineEditing {
		vp := a.app.TranscriptViewportFor(cp, view)
		if !viewport.ApplyTurnAnchorBubbleArrive(turnTracker, vp, row, m.Id, m.SentAt, freshMount, reduced) {
			anim.ApplyUserBubbleArrive(arriveTracker, row, m.Id, m.SentAt, freshMount, reduced)
		}
	}

	type bubbleKey struct {
		editing    bool
		persistErr bool
		locale     string
		fromPlugin string
		sessionSig uint64
	}
	resolveBubbleSession := func(sid string, msgs locales.Messages) (string, bool) {
		sum, ok := a.app.FindSession(sid)
		if !ok || sum.SessionKind() == session.SessionKindChild {
			return "", false
		}
		if title := strings.TrimSpace(sum.Title); title != "" {
			return title, true
		}
		return msgs.TrayNewSessionFallback(), true
	}
	hasSessionMention := strings.Contains(m.Text, "@session:")
	row.Children(func() {
		ui.DynamicOn(func() bubbleKey {
			if sig := a.app.ViewSignal(paneSessionID(cp, view), view); sig != nil {
				_, _ = sig.WatchMessages(), sig.WatchMeta()
			}
			key := bubbleKey{editing: m.InlineEditing, persistErr: m.PersistError != "", fromPlugin: m.FromPlugin}
			if !key.editing && (len(m.Images) > 0 || len(m.FileRefs) > 0 || hasSessionMention) {
				key.locale = c.Locale()
			}
			if !key.editing && hasSessionMention {
				_ = a.app.SidebarSignals().WatchSessions()
				msgs := locales.In(key.locale)
				var sig uint64 = 14695981039346656037
				for _, sid := range kit.ExtractSessionMentionIDs(m.Text) {
					title, exists := resolveBubbleSession(sid, msgs)
					sig = kit.FnvMixBool(kit.FnvMixString(kit.FnvMixString(sig, sid), title), exists)
				}
				key.sessionSig = sig
			}
			return key
		}, func(key bubbleKey) {
			if paneAllowsInlineEdit(cp, key.editing) {
				a.buildInlineMessageEditorFor(view, cp, m, pal, readMsgs)
				return
			}
			messages := ui.Untrack(readMsgs)
			display := m.DisplayText
			if cp != nil && cp.Child.UserText != nil {
				display = paneUserText(cp, m)
			}
			bubble := kit.ResolveSentBubbleWithSessions(m.Text, display, m.Images, m.FileRefs, messages, func(sid string) (string, bool) {
				return resolveBubbleSession(sid, messages)
			})
			lbImages := make([]stateoverlay.LightboxImage, 0, len(m.Images))
			for _, image := range m.Images {
				name := image.Name
				if name == "" {
					name = messages.ChatImageAttachmentFallback()
				}
				lbImages = append(lbImages, stateoverlay.LightboxImage{Title: name, Path: image.Path, FromBubble: true})
			}
			// 将悬停命中收敛在紧贴气泡与操作条的内层列上，避免左侧空白区触发时间戳闪现，同时保持气泡移向操作条不断开。
			contentHovered := ui.NewSignal(false)
			content := ui.Column().Key(paneScopedKey(cp, fmt.Sprintf("msg-hit-%d", m.Id))).Style(
				s.Align(s.End), s.MaxWidth(s.Percent(100)),
			).OnHover(contentHovered.Set)
			attCtxMenu := overlay.NewPointMenuController[userBubbleAttMenuPayload]()
			pastedPreview := newPastedTextPreviewController()
			content.Children(func() {
				if m.FromPlugin == "plume.side-chat" {
					ui.Text(func() string { return readMsgs().ChatFromSideChat() }).Style(s.FontSize(11), s.TextColor(palFaint(pal)))
				} else if m.FromPlugin != "" {
					ui.Text(func() string { return readMsgs().StewardRelaySource(m.FromPlugin) }).Style(s.FontSize(11), s.TextColor(palFaint(pal)))
				}
				a.buildUserBubbleImagesFor(cp, m, bubble.Files, lbImages, readMsgs, pal, attCtxMenu)
				a.buildUserBubbleBodyFor(view, cp, m, bubble, lbImages, cwd, readColW, readMsgs, readRed, pal, func(sid string) (string, bool) {
					return resolveBubbleSession(sid, messages)
				}, chipCopyMap, chipMediaMap, attCtxMenu, pastedPreview, jumpFlash)
				if strings.TrimSpace(bubble.Spoken) == "" && jumpFlash != nil {
					jumpFlash.Attach(content, m.Id, pal, func(cur theme.Palette) float32 { return cur.RBtn }, readRed)
				}
				if key.persistErr {
					ui.Row().Style(s.Padding(4, 4, 0, 0), s.Align(s.Center), s.Gap(4)).Children(func() {
						ui.Text(func() string { return readMsgs().ChatSteerPersistPendingNote() }).Style(
							s.FontSize(theme.FontCaption),
							s.TextColor(s.Palette.Danger),
						)
					})
				}
				ui.Box().Style(s.Padding(4, 4, 0, 0)).Children(func() {
					a.buildUserMessageActionsFor(view, cp, m, content, contentHovered.Get, readLastUser, readRunning)
				})
			})
			attCtxMenu.Host(paneScopedKey(cp, fmt.Sprintf("ub-att-ctx-%d", m.Id)), overlay.PopoverWidthCompact, func(p userBubbleAttMenuPayload, closeMenu func()) {
				composer.RenderSentAttachmentMenu(a.app, a.host.Composer, p.target, p.onPreviewImage, closeMenu)
			})
			pastedPreview.Host(a.app, paneScopedKey(cp, fmt.Sprintf("ub-paste-preview-%d", m.Id)), cp)
		})
	})
}

func (a *view) buildUserBubbleImagesFor(
	cp *pane.ChatPane,
	m *statetranscript.ChatMessage,
	sentFiles []kit.SentAttachment,
	lbImages []stateoverlay.LightboxImage,
	readMsgs func() locales.Messages,
	pal ui.Reader[theme.Palette],
	attCtxMenu *overlay.PointMenuController[userBubbleAttMenuPayload],
) {
	videoFiles := collectBubbleVideoFiles(a, sentFiles)
	if len(m.Images) == 0 && len(videoFiles) == 0 {
		return
	}
	ui.Row().Style(s.Wrap(true), s.GapX(8), s.GapY(12), s.Justify(s.End), s.Padding(0, 0, 8, 0), s.MaxWidth(s.Percent(85))).Children(func() {
		for idx, item := range m.Images {
			img, imgIdx := item, idx
			var sentImg kit.SentAttachment
			if idx < len(sentFiles) {
				sentImg = sentFiles[idx]
			}
			var tileEl ui.Element
			previewImg := func() {
				copied := append([]stateoverlay.LightboxImage(nil), lbImages...)
				if imgIdx >= 0 && imgIdx < len(copied) && tileEl.Valid() {
					copied[imgIdx].OriginRect = tileEl.Bounds()
					copied[imgIdx].OriginRadius = pal.Peek().RBtn
				}
				a.app.OpenImageLightboxFor(paneID(cp), copied, imgIdx)
			}
			hovered := ui.NewSignal(false)
			tile := primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:     paneScopedKey(cp, fmt.Sprintf("uimg-%d-%d", m.Id, idx)),
				Label:   func() string { return readMsgs().ChatViewImageLabel(lbImages[imgIdx].Title) },
				Tooltip: func() string { return lbImages[imgIdx].Title },
				Tone:    primitive.ToneBare,
				Radius:  primitive.RadiusBtn,
				Width:   80,
				Height:  80,
				Justify: s.Center,
				Ref:     &tileEl,
				OnHover: hovered.Set,
				ExtraStyle: []s.Attr{
					s.BorderWidth(1), s.Overflow(s.Clip),
					s.Opacity(func() float32 {
						if hovered.Get() {
							return 0.92
						}
						return 1
					}),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						if hovered.Get() {
							return s.Of(s.Background(cur.Card), s.BorderColor(cur.LineFloat))
						}
						return s.Of(s.Background(cur.Card), s.BorderColor(cur.Line))
					}),
				},
				OnClick: previewImg,
				Children: func(_ primitive.InteractiveState) {
					bmpMemo := ui.NewMemo(func() *ui.Bitmap {
						if a.host.MediaThumbBitmapState == nil {
							return nil
						}
						if bmp, _ := a.host.MediaThumbBitmapState(img.Path, state.MediaThumbCardMax); bmp != nil {
							return bmp
						}
						_ = a.app.Composer.MediaBitmaps.EnsureVersion().Get()
						bmp, _ := a.host.MediaThumbBitmapState(img.Path, state.MediaThumbCardMax)
						return bmp
					})
					ui.DynamicOn(bmpMemo.Get, func(bmp *ui.Bitmap) {
						if bmp != nil {
							ui.Image(bmp).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
						} else {
							ui.Icon(icons.Image).Style(s.Width(18), s.Height(18), s.TextColor(palFaint(pal)))
						}
					})
				},
			})
			if attCtxMenu != nil {
				overlay.BindRightClick(tile, func(pt ui.Point) {
					attCtxMenu.Open(pt, sentImg.Label, userBubbleAttMenuPayload{target: sentImg, onPreviewImage: previewImg})
				})
			}
		}
		for idx, vf := range videoFiles {
			a.buildUserBubbleVideoTile(cp, m.Id, idx, vf, pal, attCtxMenu)
		}
	})
}

func (a *view) buildUserBubbleBodyFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	m *statetranscript.ChatMessage,
	bubble kit.SentBubble,
	lbImages []stateoverlay.LightboxImage,
	cwd string,
	readColW func() float32,
	readMsgs func() locales.Messages,
	readRed func() bool,
	pal ui.Reader[theme.Palette],
	resolveSession kit.SessionRefResolver,
	chipCopyMap map[ui.Element]map[int]string,
	chipMediaMap map[ui.Element]map[int]llm.Content,
	attCtxMenu *overlay.PointMenuController[userBubbleAttMenuPayload],
	pastedPreview *pastedTextPreviewController,
	jumpFlash *viewport.JumpFlashTracker,
) {
	spoken := bubble.Spoken
	if strings.TrimSpace(spoken) == "" {
		return
	}
	c, curP := ui.Current(), pal.Peek()
	bodySize := ui.Untrack(a.app.Prefs.FontSizeValue)
	lineH := bodySize * (24.0 / 14.0)
	foldH := float32(bubbleFoldTo) * lineH
	// 窄列按 85% 放宽阅读空间，宽列收敛到 75%；在 520..589px 过渡区保持单调不回缩（442px = 520*0.85）。
	calcMaxW := func() float32 {
		colW := readColW()
		if colW <= 0 {
			return 0
		}
		return max(colW*0.75, min(colW*0.85, 520*0.85))
	}
	initMaxW := ui.Untrack(calcMaxW)
	innerTextW := max(float32(140), initMaxW-32)
	explicitLines := strings.Count(spoken, "\n") + 1
	estLines := float32(explicitLines)
	if explicitLines > bubbleFoldAt || len(spoken) >= 240 {
		if m.BubbleMeasureText != spoken || math.Abs(float64(m.BubbleMeasureWidth-innerTextW)) > 0.5 || m.BubbleMeasureSize != bodySize {
			m.BubbleMeasuredH = c.ShapeText(spoken, s.FontSize(bodySize), innerTextW).Height
			m.BubbleMeasureText, m.BubbleMeasureWidth, m.BubbleMeasureSize = spoken, innerTextW, bodySize
		}
		estLines = max(estLines, m.BubbleMeasuredH/max(float32(12), bodySize*1.25))
	}
	foldable := estLines > bubbleFoldAt
	expandedSig := ui.NewSignal(m.BubbleExpanded)
	if foldable && cp != nil {
		find := cp.EnsureFind()
		firstFindWatch := true
		ui.Watch(find.WatchRev, func(_, _ uint64) {
			if firstFindWatch {
				firstFindWatch = false
				return
			}
			if m.BubbleExpanded && !expandedSig.Peek() {
				expandedSig.Set(true)
			}
		})
	}
	foldedFn := func() bool { return foldable && !expandedSig.Get() }

	bubbleCol := ui.Column().Style(
		s.MaxWidth(func() s.Length { return s.Px(calcMaxW()) }), s.Padding(10, 16),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RBubble), s.Background(cur.BubbleUserBg)) }),
	)
	if jumpFlash != nil {
		jumpFlash.Attach(bubbleCol, m.Id, pal, func(cur theme.Palette) float32 { return cur.RBubble }, readRed)
	}
	bubbleCol.Children(func() {
		bodyBox := ui.Box().Key(paneScopedKey(cp, fmt.Sprintf("ubody-%d", m.Id))).Style(s.Dynamic(func() s.Attr {
			if foldedFn() {
				return s.Of(s.MaxHeight(foldH), s.Overflow(s.Clip))
			}
			return s.Attr{}
		}))
		bodyBox.Children(func() {
			sid, msgs := paneSessionID(cp, view), ui.Untrack(readMsgs)
			bubbleMD := chatmd.OptionsForPane(a.app, a.host.Markdown, cp, curP, cwd, m.Id, chatmd.KindBubble)
			a.attachUserBubbleInlineTokens(bubbleMD, userBubbleTokenSpec{
				cp:             cp,
				msg:            m,
				spoken:         spoken,
				files:          bubble.Files,
				lbImages:       lbImages,
				cwd:            cwd,
				sid:            sid,
				bodySize:       bodySize,
				maxChipW:       min(float32(240), max(float32(96), innerTextW-8)),
				reduced:        ui.Untrack(readRed),
				msgs:           msgs,
				pal:            pal,
				resolveSession: resolveSession,
				attCtxMenu:     attCtxMenu,
				pastedPreview:  pastedPreview,
				chipCopyMap:    chipCopyMap,
				chipMediaMap:   chipMediaMap,
			})
			markdown.View(spoken, bubbleMD).Key(paneScopedKey(cp, fmt.Sprintf("ubmd-%d", m.Id)))
			ui.Show(foldedFn, func() {
				fadeBox := ui.Box().Key(paneScopedKey(cp, fmt.Sprintf("ubfade-%d", m.Id))).Style(
					s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Height(foldH*0.30), s.ZIndex(10),
				).IgnoreInput(true)
				fadeBox.Draw(func(painter *ui.Painter, r ui.Rect) {
					cur := pal.Peek()
					painter.FillGradient(r, layout.EdgeFadeGradient(cur.BubbleUserBg.Over(cur.Shell), 0), 0)
				})
				theme.RepaintOn(fadeBox, pal)
			})
		})

		if foldable {
			toggleLabel := func() string {
				if expandedSig.Get() {
					return readMsgs().ChatCollapse()
				}
				return readMsgs().ChatExpandFull()
			}
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:        paneScopedKey(cp, fmt.Sprintf("ubfold-%d", m.Id)),
				Label:      toggleLabel,
				Tone:       primitive.ToneGhost,
				Radius:     primitive.RadiusSM,
				Height:     22,
				Padding:    s.Padding(0, 6),
				Justify:    s.Center,
				ExtraStyle: []s.Attr{s.AlignSelf(s.Start), s.Margin(6, 0, 0, -6)},
				OnClick: func() {
					shrinking := float32(0)
					if m.BubbleExpanded {
						shrinking = max(0, bodyBox.Bounds().H-foldH)
					}
					a.app.HoldTranscriptFor(cp, view, c.Now(), shrinking)
					m.BubbleExpanded = !m.BubbleExpanded
					expandedSig.Set(m.BubbleExpanded)
				},
				Children: func(st primitive.InteractiveState) {
					ui.Text(toggleLabel).Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.TextColor(func() s.Color {
						cur := pal.Get()
						if st.Hovered() {
							return cur.Ink
						}
						return cur.InkMuted
					}))
				},
			})
		}
	})
}

// buildInlineMessageEditorFor 在用户气泡原地展开富文本编辑框（保留附件、@session:、$skill 芯片与词元高亮），
// 提交时按显式窗格调用 SubmitInlineEdit。
func (a *view) buildInlineMessageEditorFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	m *statetranscript.ChatMessage,
	pal ui.Reader[theme.Palette],
	readMsgs func() locales.Messages,
) {
	sid := paneSessionID(cp, view)
	fontSize := ui.Untrack(a.app.Prefs.FontSizeValue)
	if fontSize <= 0 {
		fontSize = uicomposer.DefaultFontSize
	}
	referencedSkills := kit.ExtractReferencedSkills(m.Text)
	buildEditChips := func(text string, msgs locales.Messages) []richinput.InlineChip {
		return composer.BuildInlineEditChips(a.app, m, text, msgs)
	}

	var editField richinput.State
	var editEl ui.Element
	initMsgs := ui.Untrack(readMsgs)
	ui.Untrack(func() struct{} {
		editField.SyncExternalWithChips(&m.InlineEditDraft, buildEditChips(m.InlineEditDraft, initMsgs), 0, fontSize, uicomposer.DefaultLineHeight)
		return struct{}{}
	})
	draftSig := ui.NewSignal(m.InlineEditDraft)
	chipsRevSig := ui.NewSignal(0)
	ui.Watch(draftSig.Get, func(val, _ string) {
		if val == m.InlineEditDraft {
			return
		}
		m.InlineEditDraft = val
		if strings.Contains(val, "@session:") || strings.ContainsRune(val, '$') {
			chips := buildEditChips(val, ui.Untrack(readMsgs))
			if editField.MaterializeRawTokenChipsInDoc(chips, 0, fontSize, uicomposer.DefaultLineHeight, &m.InlineEditDraft) {
				if draftSig.Peek() != m.InlineEditDraft {
					draftSig.Set(m.InlineEditDraft)
				}
				chipsRevSig.Set(chipsRevSig.Peek() + 1)
			}
		}
	})

	submitEdit := func() {
		m.InlineEditDraft = draftSig.Peek()
		a.app.WindowForPane(cp).SetConfirmTarget(paneID(cp), sid)
		if a.host.SubmitInlineEdit != nil {
			a.host.SubmitInlineEdit(cp, m)
		}
		a.app.ViewSignal(sid, view).BumpMeta()
	}
	cancelEdit := func() {
		if a.host.CancelInlineEdit != nil {
			a.host.CancelInlineEdit(m)
		}
		a.app.ViewSignal(sid, view).BumpMeta()
	}

	hovered := ui.NewSignal(false)
	box := ui.Column().Key(paneScopedKey(cp, fmt.Sprintf("msgedit-%d", m.Id)))
	box.Style(
		s.Width(s.Fill), s.Overflow(s.Clip), s.BorderWidth(1), theme.HoverOf(pal),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			// 编辑框打开即聚焦，外观按用户要求固定对齐底部输入框的静止态，不随聚焦加深描边或阴影。
			return uicomposer.CardSurface(cur, false, hovered.Get())
		}),
	).OnHover(hovered.Set).OnKey(func(ev ui.KeyEvent) bool {
		if ev.Key == ui.KeyEscape && ev.Mods == 0 {
			cancelEdit()
			return true
		}
		return false
	})
	box.Children(func() {
		richinput.View(&editField, draftSig, pal, richinput.Options{
			Key:          paneScopedKey(cp, fmt.Sprintf("msgedit-in-%d", m.Id)),
			Label:        func() string { return readMsgs().ChatEditMessageLabel() },
			FontSize:     fontSize,
			LineHeight:   uicomposer.DefaultLineHeight,
			CodeFont:     ui.Untrack(a.app.ResolvedCodeFont),
			CodeFontSize: ui.Untrack(a.app.Prefs.CodeFontSizeValue),
			MinLines:     1,
			MaxLines:     12,
			PadTop:       uicomposer.InputPadTop,
			PadRight:     uicomposer.InputPadRight,
			PadBottom:    uicomposer.InputPadBottom,
			PadLeft:      uicomposer.InputPadLeft,
			AutoFocus:    true,
			Ref:          &editEl,
			Chips:        func() []richinput.InlineChip { return buildEditChips(draftSig.Peek(), ui.Untrack(readMsgs)) },
			ChipsVersion: chipsRevSig.Get,
			TokenMatcher: func(paraIndex int, style richtext.ParagraphStyle, text string) []richinput.TokenSpan {
				skillNames := make([]string, 0, len(a.app.Composer.Ac.Skills)+len(referencedSkills))
				for _, sk := range a.app.Composer.Ac.Skills {
					skillNames = append(skillNames, sk.Name)
				}
				for _, ref := range referencedSkills {
					skillNames = append(skillNames, ref.Name)
				}
				return kit.MatchComposerCommandTokens(ui.Untrack(readMsgs), a.app.Composer.Ac.Commands, skillNames, paraIndex, style, text)
			},
			OnSubmit: func(_ bool) { submitEdit() },
			OnKey: func(key ui.Key, mods ui.Modifiers) bool {
				if key == ui.KeyEscape && mods == 0 {
					cancelEdit()
					return true
				}
				return false
			},
		})
		m.InlineEditHandle = editEl
		if m.InlineEditFocus {
			m.InlineEditFocus = false
			if editEl.Valid() {
				editEl.Focus()
			}
		}

		readRed := a.reducedReader(pal)
		canSubmitMemo := ui.NewMemo(func() bool {
			return strings.TrimSpace(draftSig.Get()) != "" || len(m.Images) > 0 || len(m.FileRefs) > 0
		})
		ui.Row().Style(
			s.Width(s.Fill),
			s.Padding(uicomposer.BarPadTop, uicomposer.BarPadRight, uicomposer.BarPadBottom, uicomposer.BarPadLeft),
			s.Align(s.Center), s.Justify(s.End), s.Gap(uicomposer.BarGap),
		).Children(func() {
			uicomposer.ToolButton(uicomposer.ToolButtonSpec{
				Key:     paneScopedKey(cp, fmt.Sprintf("msgedit-cancel-%d", m.Id)),
				Icon:    icons.Close,
				Label:   func() string { return readMsgs().CommonCancel() },
				Tooltip: func() string { return readMsgs().ChatCancelShortcut() },
				OnClick: cancelEdit,
				Reduced: readRed,
			})
			uicomposer.SendButton(uicomposer.SendButtonSpec{
				Key: paneScopedKey(cp, fmt.Sprintf("msgedit-ok-%d", m.Id)),
				Mode: func() uicomposer.SendMode {
					if canSubmitMemo.Get() {
						return uicomposer.SendReady
					}
					return uicomposer.SendIdle
				},
				SendLabel:   func() string { return readMsgs().CommonSend() },
				SendTooltip: func() string { return readMsgs().ChatSendShortcut() },
				OnSend:      submitEdit,
				Reduced:     readRed,
			})
		})
	})
}
