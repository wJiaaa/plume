// chat_user_bubble.go 渲染面向指定 ChatPane 的用户消息气泡及其原位行内编辑器。
package transcript

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer"
	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildStaticMarkdown 使用应用当前的 Markdown 主题渲染一段只读静态 Markdown 正文（供子会话任务简报与报告卡复用）。
func BuildStaticMarkdown(a *state.App, key, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	opts := &markdown.Options{}
	if a != nil && a.Composer.MdTheme != nil {
		opts.Theme = a.Composer.MdTheme
	}
	markdown.View(text, opts).Key(key)
}

// isChildFirstUserMsg 判断 m 是否为子会话自定义任务简报钩子应当接管的主 Agent 派发消息（首条或 origin=="parent"）。
func isChildFirstUserMsg(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage) bool {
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

func isChildSuppressedReply(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage) bool {
	if cp == nil || cp.Child.FilterReplyText == nil || m == nil {
		return false
	}
	return strings.TrimSpace(cp.Child.FilterReplyText(m.Id, isLastAssistantMsg(view, m.Id), m.Text)) == ""
}

// buildUserBubbleFor 为目标 ChatPane 渲染用户消息气泡：
// 上方 80×80 正方形缩略图、SpokenText 行内附件芯片或 Markdown 气泡、超过 14 行自动折叠与原地行内编辑器。
func (a *view) buildUserBubbleFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	m *state.ChatMessage,
	isLastUser, sessionRunning, freshMount bool,
	arriveTracker *anim.UserBubbleArriveTracker,
	readColW func() float32,
	p theme.Palette,
	chipCopyMap map[ui.Element]map[int]string,
) {
	c := ui.Current()
	loc := c.Locale()
	msgs := locales.In(loc)
	cwd := a.paneCWD(cp, view)
	reduced := a.ReduceMotion() || p.Reduced

	row := ui.Column().Key(paneScopedKey(cp, fmt.Sprintf("msg-%d", m.Id))).Style(s.Width(s.Fill), s.Align(s.End))
	rowHovered := ui.NewSignal(false)
	row.OnHover(rowHovered.Set)

	editingMemo := ui.NewMemo(func() bool {
		a.watchDomains(kit.DomainChat)
		return m != nil && m.InlineEditing
	})
	if m != nil && !m.InlineEditing {
		anim.ApplyUserBubbleArrive(arriveTracker, row, m.Id, m.SentAt, freshMount, reduced)
	}

	var bubbleCache kit.SentBubbleCache
	bubbleCache.Ensure(m.Text, m.DisplayText, m.Images, m.FileRefs, loc, msgs)
	sentFiles := bubbleCache.Files
	var lbImages []state.LightboxImage
	for _, img := range m.Images {
		name := img.Name
		if name == "" {
			name = msgs.ChatImageAttachmentFallback()
		}
		lbImages = append(lbImages, state.LightboxImage{Title: name, Path: img.Path, FromBubble: true})
	}

	row.Children(func() {
		ui.DynamicOn(editingMemo.Get, func(editing bool) {
			if editing {
				a.buildInlineMessageEditorFor(view, cp, m, p)
				return
			}
			a.buildUserBubbleImagesFor(cp, m, sentFiles, lbImages, msgs, p)
			a.buildUserBubbleBodyFor(view, cp, m, &bubbleCache, lbImages, cwd, readColW, msgs, reduced, p, chipCopyMap)
			ui.Box().Style(s.Padding(4, 4, 0, 0)).Children(func() {
				a.buildUserMessageActionsFor(view, cp, m, row, rowHovered.Get, isLastUser, sessionRunning, p)
			})
		})
	})
}

func (a *view) buildUserBubbleImagesFor(cp *pane.ChatPane, m *state.ChatMessage, sentFiles []kit.SentAttachment, lbImages []state.LightboxImage, msgs locales.Messages, p theme.Palette) {
	if len(m.Images) == 0 {
		return
	}
	ui.Row().Style(s.Wrap(true), s.GapX(8), s.GapY(12), s.Justify(s.End), s.Padding(0, 0, 8, 0), s.MaxWidth(s.Percent(85))).Children(func() {
		for idx, img := range m.Images {
			imgIdx := idx
			var sentImg kit.SentAttachment
			if idx < len(sentFiles) {
				sentImg = sentFiles[idx]
			}
			previewImg := func() { a.OpenImageLightboxFor(paneID(cp), lbImages, imgIdx) }
			var bmp *ui.Bitmap
			var imgLoading bool
			if a.host.MediaThumbBitmapState != nil {
				bmp, imgLoading = a.host.MediaThumbBitmapState(img.Path, state.MediaThumbLargeMax)
			}
			if bmp != nil || imgLoading {
				hovered := ui.NewSignal(false)
				tile := ui.ButtonBase().Key(paneScopedKey(cp, fmt.Sprintf("uimg-%d-%d", m.Id, idx))).Style(
					s.Width(80), s.Height(80), s.Radius(p.RBtn), s.BorderWidth(1), s.Background(p.Card),
					s.Overflow(s.Clip), s.Cursor(s.CursorPointer), s.Align(s.Center), s.Justify(s.Center),
					s.Dynamic(func() s.Attr {
						if hovered.Get() {
							return s.Of(s.BorderColor(p.LineFloat), s.Opacity(0.92))
						}
						return s.BorderColor(p.Line)
					}),
				).Label(msgs.ChatViewImageLabel(lbImages[idx].Title)).Tooltip(lbImages[idx].Title).
					OnHover(hovered.Set).OnClick(previewImg).
					ContextMenu(func(menu *ui.Menu) {
						composer.BuildSentAttachmentContextMenu(a.App, a.host.Composer, sentImg, previewImg, menu)
					})
				tile.Children(func() {
					if bmp != nil {
						ui.Image(bmp).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
					} else {
						ui.Icon(icons.Image).Style(s.Width(18), s.Height(18), s.TextColor(p.InkFaint))
					}
				})
			} else {
				name := img.Name
				if name == "" {
					name = msgs.ChatImageAttachmentFallback()
				}
				ui.Row().Style(
					s.Height(32), s.Padding(0, 10, 0, 8), s.Gap(6), s.Radius(p.RBtn),
					s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Line), s.Align(s.Center),
				).Children(func() {
					ui.Icon(icons.Image).Style(s.Width(14), s.Height(14), s.TextColor(p.InkMuted))
					ui.Text(name).Style(s.FontSize(12), s.TextColor(p.Ink), s.SingleLine(true)).TruncateMiddle()
				})
			}
		}
	})
}

func (a *view) buildUserBubbleBodyFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	m *state.ChatMessage,
	bubbleCache *kit.SentBubbleCache,
	lbImages []state.LightboxImage,
	cwd string,
	readColW func() float32,
	msgs locales.Messages,
	reduced bool,
	p theme.Palette,
	chipCopyMap map[ui.Element]map[int]string,
) {
	spoken := bubbleCache.Spoken
	if strings.TrimSpace(spoken) == "" {
		return
	}
	c := ui.Current()
	bodySize := a.Prefs.FontSizeValue()
	lineH := bodySize * (24.0 / 14.0)
	foldH := float32(bubbleFoldTo) * lineH
	calcMaxW := func() float32 {
		colW := readColW()
		if colW < 520 {
			return colW * 0.85
		}
		return colW * 0.75
	}
	initMaxW := ui.Untrack(calcMaxW)
	innerTextW := max(float32(140), initMaxW-32)
	if m.BubbleMeasureText != spoken || math.Abs(float64(m.BubbleMeasureWidth-innerTextW)) > 0.5 || m.BubbleMeasureSize != bodySize {
		m.BubbleMeasuredH = c.ShapeText(spoken, s.FontSize(bodySize), innerTextW).Height
		m.BubbleMeasureText, m.BubbleMeasureWidth, m.BubbleMeasureSize = spoken, innerTextW, bodySize
	}
	explicitLines := strings.Count(spoken, "\n") + 1
	estLines := max(float32(explicitLines), m.BubbleMeasuredH/max(float32(12), bodySize*1.25))
	foldable := estLines > bubbleFoldAt
	expandedSig := ui.NewSignal(m.BubbleExpanded)
	foldedFn := func() bool { return foldable && !expandedSig.Get() }

	ui.Column().Style(
		s.MaxWidth(func() s.Length { return s.Px(calcMaxW()) }),
		s.Padding(10, 16), s.Radius(p.RBubble), s.Background(p.BubbleUserBg),
	).Children(func() {
		bodyBox := ui.Box().Key(paneScopedKey(cp, fmt.Sprintf("ubody-%d", m.Id))).Style(s.Dynamic(func() s.Attr {
			if foldedFn() {
				return s.Of(s.MaxHeight(foldH), s.Overflow(s.Clip))
			}
			return s.Attr{}
		}))
		bodyBox.Children(func() {
			if bubbleCache.HasChips {
				sid := paneSessionID(cp, view)
				chipSegs := make([]display.InlineChipSegment, 0, len(bubbleCache.Segments))
				for segIdx, seg := range bubbleCache.Segments {
					if seg.File == nil {
						chipSegs = append(chipSegs, display.InlineChipSegment{Text: seg.Text})
						continue
					}
					file := *seg.File
					ic, icCol := kit.AttachmentIconAndColor(file.Name, file.Kind, p)
					tip := ""
					if file.Bodiless {
						tip = msgs.ChatAttachmentFilenameOnly()
					}
					var previewFn func()
					if file.IsImage && file.ImageIndex >= 0 && file.ImageIndex < len(lbImages) {
						targetIdx := file.ImageIndex
						previewFn = func() { a.OpenImageLightboxFor(paneID(cp), lbImages, targetIdx) }
					}
					chipSegs = append(chipSegs, display.InlineChipSegment{
						Chip: &display.InlineChipItem{
							Key: paneScopedKey(cp, fmt.Sprintf("ubchip-%d-%d", m.Id, segIdx)), Label: file.Label,
							Tooltip: tip, Icon: ic, IconColor: icCol, Muted: file.Bodiless,
							OnClick: func() { composer.OpenSentAttachmentTargetFor(a.App, a.host.Composer, sid, file, previewFn) },
							ContextMenu: func(menu *ui.Menu) {
								composer.BuildSentAttachmentContextMenu(a.App, a.host.Composer, file, previewFn, menu)
							},
						},
					})
				}
				paraEl, copyMap := display.InlineChipParagraph(p, display.InlineChipParagraphSpec{
					Key: paneScopedKey(cp, fmt.Sprintf("ubchips-%d", m.Id)), FontSize: bodySize, LineHeight: 24.0 / 14.0,
					MaxChipW: min(float32(240), max(float32(96), innerTextW-8)), TextColor: p.Ink, ReduceMotion: reduced, Segments: chipSegs,
				})
				if len(copyMap) > 0 && chipCopyMap != nil {
					chipCopyMap[paraEl] = copyMap
					ui.OnCleanup(func() { delete(chipCopyMap, paraEl) })
				}
			} else {
				bubbleMD := chatmd.OptionsForPane(a.App, a.host.Markdown, cp, p, cwd, m.Id, chatmd.KindBubble)
				markdown.View(spoken, bubbleMD).Key(paneScopedKey(cp, fmt.Sprintf("ubmd-%d", m.Id)))
			}
			// 合成实际气泡底色绘制纯 GPU 底部渐隐条，避免 MaskLinearGradient 触发 CPU ClipMask。
			ui.Show(foldedFn, func() {
				fadeBg := p.BubbleUserBg.Over(p.Shell)
				ui.Box().Key(paneScopedKey(cp, fmt.Sprintf("ubfade-%d", m.Id))).Style(
					s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Height(foldH*0.30), s.ZIndex(10),
				).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
					painter.FillGradient(r, anim.PlumeEdgeFadeGradient(fadeBg, 0), 0)
				})
			})
		})

		if foldable {
			btnHovered := ui.NewSignal(false)
			toggleLabel := func() string {
				if expandedSig.Get() {
					return msgs.ChatCollapse()
				}
				return msgs.ChatExpandFull()
			}
			btn := ui.ButtonBase().Key(paneScopedKey(cp, fmt.Sprintf("ubfold-%d", m.Id))).Style(
				s.AlignSelf(s.Start), s.Margin(6, 0, 0, -6), s.Height(22), s.Padding(0, 6), s.Radius(p.RSM),
				s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), theme.HoverAttr(p.Animating),
				s.Dynamic(func() s.Attr {
					if btnHovered.Get() {
						return s.Background(p.CardHover)
					}
					return s.Background(s.Transparent)
				}),
			).Label(toggleLabel).OnHover(btnHovered.Set).OnClick(func() {
				shrinking := float32(0)
				if m.BubbleExpanded {
					shrinking = bodyBox.Bounds().H
				}
				a.HoldTranscriptFor(cp, view, c.Now(), shrinking)
				m.BubbleExpanded = !m.BubbleExpanded
				expandedSig.Set(m.BubbleExpanded)
			})
			btn.Children(func() {
				ui.Text(toggleLabel).Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.TextColor(func() s.Color {
					if btnHovered.Get() {
						return p.Ink
					}
					return p.InkMuted
				}))
			})
		}
	})
}

// buildInlineMessageEditorFor 在用户气泡原地展开编辑框，提交时优先调用会话级 SubmitInlineEditFor。
func (a *view) buildInlineMessageEditorFor(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage, p theme.Palette) {
	msgs := locales.In(ui.Current().Locale())
	sid := paneSessionID(cp, view)
	draftSig := ui.NewSignal(m.InlineEditDraft)
	ui.Watch(draftSig.Get, func(val, _ string) { m.InlineEditDraft = val })

	submitEdit := func() {
		m.InlineEditDraft = draftSig.Peek()
		a.SetConfirmTarget(paneID(cp), sid)
		if sid != "" && a.host.SubmitInlineEditFor != nil {
			a.host.SubmitInlineEditFor(sid, m)
		} else if a.host.SubmitInlineEdit != nil {
			a.host.SubmitInlineEdit(m)
		}
		a.Signals.Notify(kit.DomainChat)
	}
	cancelEdit := func() {
		if a.host.CancelInlineEdit != nil {
			a.host.CancelInlineEdit(m)
		}
		a.Signals.Notify(kit.DomainChat)
	}

	box := ui.Column().Key(paneScopedKey(cp, fmt.Sprintf("msgedit-%d", m.Id))).Style(
		s.Width(s.Fill), s.Radius(p.RBubble), s.BorderWidth(1), s.BorderColor(p.LineFloat),
		s.Background(p.Card), s.Padding(12, 16), s.Gap(8),
	).OnShortcut(0, ui.KeyEscape, cancelEdit)
	box.Children(func() {
		in := ui.TextAreaBase(draftSig).Lines(1, 12)
		in.Key(paneScopedKey(cp, fmt.Sprintf("msgedit-in-%d", m.Id))).Label(msgs.ChatEditMessageLabel()).Style(
			s.FontSize(a.Prefs.FontSizeValue()), s.LineHeight(1.6), s.TextColor(p.Ink), s.CaretColor(p.Ink),
		).AutoFocus().ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		m.InlineEditHandle = in.Element
		anim.ProtectInnerScroll(in.Element)
		if m.InlineEditFocus {
			m.InlineEditFocus = false
			in.Focus()
		}
		in.OnKey(func(ev ui.KeyEvent) bool {
			if ev.Key == ui.KeyEscape && ev.Mods == 0 {
				cancelEdit()
				return true
			}
			if ev.Key == ui.KeyEnter && ev.Mods == 0 {
				submitEdit()
				return true
			}
			return false
		})

		canSubmitMemo := ui.NewMemo(func() bool {
			return strings.TrimSpace(draftSig.Get()) != "" || len(m.Images) > 0 || len(m.FileRefs) > 0
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(6), s.Align(s.Center)).Children(func() {
			action.Button(p, action.ButtonSpec{
				Key: paneScopedKey(cp, fmt.Sprintf("msgedit-cancel-%d", m.Id)), Label: msgs.CommonCancel(),
				Tooltip: msgs.ChatCancelShortcut(), Icon: icons.Close, IconSize: 13,
				Tone: action.ToneGhost, Size: action.SizeMD, FontWeight: theme.WeightMedium, OnClick: cancelEdit,
			})
			ui.DynamicOn(canSubmitMemo.Get, func(canSubmit bool) {
				action.Button(p, action.ButtonSpec{
					Key: paneScopedKey(cp, fmt.Sprintf("msgedit-ok-%d", m.Id)), Label: msgs.CommonSend(),
					Tooltip: msgs.ChatSendShortcut(), Icon: icons.Check, IconSize: 13,
					Tone: action.TonePrimary, Size: action.SizeMD, FontWeight: theme.WeightMedium,
					Disabled: !canSubmit, OnClick: submitEdit,
				})
			})
		})
	})
}
