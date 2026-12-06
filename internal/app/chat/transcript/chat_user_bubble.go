// chat_user_bubble.go 渲染面向指定 ChatPane 的用户消息气泡及其原位行内编辑器。
package transcript

import (
	"fmt"
	"math"
	"strings"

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
func BuildStaticMarkdown(a *state.App, c *ui.Context, key, text string) {
	if c == nil || strings.TrimSpace(text) == "" {
		return
	}
	opts := &markdown.Options{}
	if a != nil && a.Composer.MdTheme != nil {
		opts.Theme = a.Composer.MdTheme
	}
	markdown.View(c.Key(key), text, opts)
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
// - 上方 80×80 正方形缩略图（点击进看图器、右键弹出只读附件菜单）；
// - 正文使用 SpokenText（绝不泄露发给模型的附件提示块）：命中【label】时走行内富文本交互芯片，未命中时使用目标窗格独占 Markdown 槽位；
// - 超过 14 行自动折叠至 10 行并化开底部 3 行；点击编辑直接在气泡原地切换内嵌编辑框，并优先派发到目标会话的 SubmitInlineEditFor。
func (a *view) buildUserBubbleFor(c *ui.Context, view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage, isLastUser, sessionRunning, freshMount bool, colW float32, p theme.Palette, chipCopyMap map[uint64]map[int]string) {
	msgs := locales.In(c.Locale())
	cwd := a.paneCWD(cp, view)
	row := ui.Column(paneKey(cp, c, fmt.Sprintf("msg-%d", m.Id))).FillWidth().AlignItems(ui.End)

	// 原地编辑模式（对齐 MessageEditor.tsx，编辑框不播气泡入场动画）。
	if m.InlineEditing {
		row.Children(func() {
			a.buildInlineMessageEditorFor(c, view, cp, m, p)
		})
		return
	}

	if m != nil {
		anim.ApplyUserBubbleArrive(c, row, m.Id, m.SentAt, freshMount, a.ReduceMotion(c))
	}

	bodySize := a.Prefs.FontSizeValue()
	lineH := bodySize * (24.0 / 14.0)
	bubbleMaxW := colW * 0.75
	if colW < 520 {
		bubbleMaxW = colW * 0.85
	}

	bubbleCache := ui.Local(row, "user-bubble-parsed", func() kit.SentBubbleCache { return kit.SentBubbleCache{} })
	bubbleCache.Ensure(m.Text, m.DisplayText, m.Images, m.FileRefs, c.Locale(), msgs)
	sentFiles := bubbleCache.Files
	var lbImages []state.LightboxImage
	if len(m.Images) > 0 {
		lbImages = make([]state.LightboxImage, 0, len(m.Images))
		for _, img := range m.Images {
			name := img.Name
			if name == "" {
				name = msgs.ChatImageAttachmentFallback()
			}
			lbImages = append(lbImages, state.LightboxImage{Title: name, Path: img.Path, FromBubble: true})
		}
	}

	row.Children(func() {
		// 气泡上方图片缩略图（80×80 正方形，点击进全屏看图器，对齐 AttachmentStrip thumbnail={80}）。
		if len(m.Images) > 0 {
			ui.Row(c).Wrap().GapX(8).GapY(12).Justify(ui.End).Padding(0, 0, 8, 0).MaxWidthPercent(85).Children(func() {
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
						tile := ui.ButtonBase(paneKey(cp, c, fmt.Sprintf("uimg-%d-%d", m.Id, idx))).Size(80, 80).Radius(p.RBtn).
							Border(1, p.Line).Background(p.Card).Clip().Cursor(ui.CursorPointer).Center().
							Label(msgs.ChatViewImageLabel(lbImages[idx].Title)).Tooltip(lbImages[idx].Title).
							ContextMenu(func(menu *ui.Menu) {
								composer.BuildSentAttachmentContextMenu(a.App, a.host.Composer, c, sentImg, previewImg, menu)
							})
						if tile.Hovered() {
							tile.Border(1, p.LineFloat).Opacity(0.92)
						}
						tile.Children(func() {
							if bmp != nil {
								ui.Image(c, bmp).Fill().Fit(ui.Cover)
							} else {
								ui.Icon(c, icons.Image).Size(18, 18).TextColor(p.InkFaint)
							}
						})
						tile.OnClick(previewImg)
					} else {
						name := img.Name
						if name == "" {
							name = msgs.ChatImageAttachmentFallback()
						}
						ui.Row(c).Height(32).Padding(0, 10, 0, 8).Gap(6).Radius(p.RBtn).Background(p.Card).Border(1, p.Line).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, icons.Image).Size(14, 14).TextColor(p.InkMuted)
							ui.Text(c, name).FontSize(12).TextColor(p.Ink).SingleLine().TruncateMiddle()
						})
					}
				}
			})
		}

		spoken := bubbleCache.Spoken
		if strings.TrimSpace(spoken) != "" {
			segs, hasChips := bubbleCache.Segments, bubbleCache.HasChips
			// 计算是否超过 14 行需要自动折叠（对齐 BubbleText.tsx FOLD_AT=14, FOLD_TO=10）。
			innerTextW := max(float32(140), bubbleMaxW-32)
			if m.BubbleMeasureText != spoken || math.Abs(float64(m.BubbleMeasureWidth-innerTextW)) > 0.5 || m.BubbleMeasureSize != bodySize {
				_, m.BubbleMeasuredH = c.MeasureText(innerTextW, ui.Span{Text: spoken, Size: bodySize})
				m.BubbleMeasureText = spoken
				m.BubbleMeasureWidth = innerTextW
				m.BubbleMeasureSize = bodySize
			}
			measuredH := m.BubbleMeasuredH
			explicitLines := strings.Count(spoken, "\n") + 1
			estLines := max(float32(explicitLines), measuredH/max(float32(12), bodySize*1.25))
			foldable := estLines > bubbleFoldAt
			folded := foldable && !m.BubbleExpanded

			ui.Column(c).MaxWidth(bubbleMaxW).Padding(10, 16).Radius(min(2*p.RBtn, 16)).Background(p.BubbleUserBg).Children(func() {
				bodyBox := ui.Box(paneKey(cp, c, fmt.Sprintf("ubody-%d", m.Id)))
				foldH := float32(bubbleFoldTo) * lineH
				if folded {
					bodyBox.MaxHeight(foldH).Clip()
				}
				bodyBox.Children(func() {
					if hasChips {
						sid := paneSessionID(cp, view)
						chipSegs := make([]display.InlineChipSegment, 0, len(segs))
						for segIdx, seg := range segs {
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
									Key:       paneScopedKey(cp, fmt.Sprintf("ubchip-%d-%d", m.Id, segIdx)),
									Label:     file.Label,
									Tooltip:   tip,
									Icon:      ic,
									IconColor: icCol,
									Muted:     file.Bodiless,
									OnClick: func() {
										composer.OpenSentAttachmentTargetFor(a.App, a.host.Composer, c, sid, file, previewFn)
									},
									ContextMenu: func(menu *ui.Menu) {
										composer.BuildSentAttachmentContextMenu(a.App, a.host.Composer, c, file, previewFn, menu)
									},
								},
							})
						}
						paraEl, copyMap := display.InlineChipParagraph(c, p, display.InlineChipParagraphSpec{
							Key:          paneScopedKey(cp, fmt.Sprintf("ubchips-%d", m.Id)),
							FontSize:     bodySize,
							LineHeight:   24.0 / 14.0,
							MaxChipW:     min(float32(240), max(float32(96), innerTextW-8)),
							TextColor:    p.Ink,
							ReduceMotion: a.ReduceMotion(c),
							Segments:     chipSegs,
						})
						if len(copyMap) > 0 && chipCopyMap != nil {
							chipCopyMap[paraEl.ID()] = copyMap
						}
					} else {
						bubbleMD := chatmd.OptionsForPane(a.App, a.host.Markdown, c, cp, p, cwd, m.Id, chatmd.KindBubble)
						markdown.View(paneKey(cp, c, fmt.Sprintf("ubmd-%d", m.Id)), spoken, bubbleMD)
					}
					// 合成实际气泡底色绘制纯 GPU 底部渐隐条，避免 MaskLinearGradient 触发 CPU ClipMask。
					if folded {
						fadeBg := p.BubbleUserBg.Over(p.Shell)
						ui.Box(paneKey(cp, c, fmt.Sprintf("ubfade-%d", m.Id))).
							Absolute().Left(0).Right(0).Bottom(0).Height(foldH * 0.30).
							IgnoreInput(true).ZIndex(10).
							Draw(func(painter *ui.Painter, r ui.Rect) {
								painter.FillGradient(r, anim.PlumeEdgeFadeGradient(fadeBg, 0), 0)
							})
					}
				})

				if foldable {
					toggleLabel := msgs.ChatExpandFull()
					if m.BubbleExpanded {
						toggleLabel = msgs.ChatCollapse()
					}
					btn := ui.ButtonBase(paneKey(cp, c, fmt.Sprintf("ubfold-%d", m.Id))).AlignSelf(ui.Start).
						Margin(6, 0, 0, -6).Height(22).Padding(0, 6).Radius(p.RSM).
						Center().Cursor(ui.CursorPointer).Label(toggleLabel)
					p.Hover(btn)
					fg := p.InkMuted
					if btn.Hovered() {
						btn.Background(p.CardHover)
						fg = p.Ink
					}
					btn.Children(func() {
						ui.Text(c, toggleLabel).FontSize(12).FontWeight(500).TextColor(fg)
					})
					btn.OnClick(func() {
						shrinking := float32(0)
						if m.BubbleExpanded {
							shrinking = bodyBox.Bounds().H
						}
						a.HoldTranscriptFor(cp, view, c.Now(), shrinking)
						m.BubbleExpanded = !m.BubbleExpanded
					})
				}
			})
		}

		ui.Box(c).Padding(4, 4, 0, 0).Children(func() {
			a.buildUserMessageActionsFor(c, view, cp, m, row, isLastUser, sessionRunning, p)
		})
	})
}

// buildInlineMessageEditorFor 在用户气泡原地展开编辑框，提交时优先调用会话级 SubmitInlineEditFor。
func (a *view) buildInlineMessageEditorFor(c *ui.Context, view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage, p theme.Palette) {
	msgs := locales.In(c.Locale())
	sid := paneSessionID(cp, view)
	submitEdit := func() {
		a.SetConfirmTarget(paneID(cp), sid)
		if sid != "" && a.host.SubmitInlineEditFor != nil {
			a.host.SubmitInlineEditFor(sid, m)
		} else if a.host.SubmitInlineEdit != nil {
			a.host.SubmitInlineEdit(m)
		}
	}
	cancelEdit := func() {
		if a.host.CancelInlineEdit != nil {
			a.host.CancelInlineEdit(m)
		}
	}

	box := ui.Column(paneKey(cp, c, fmt.Sprintf("msgedit-%d", m.Id))).FillWidth().Radius(min(2*p.RBtn, 16)).
		Border(1, p.LineSoft).Background(ui.Transparent).Padding(12, 16).Gap(8)
	box.Children(func() {
		in := ui.TextAreaBase(paneKey(cp, c, fmt.Sprintf("msgedit-in-%d", m.Id)), &m.InlineEditDraft).
			Label(msgs.ChatEditMessageLabel()).FontSize(a.Prefs.FontSizeValue()).LineHeight(1.6).
			TextColor(p.Ink).CaretColor(p.Ink).Lines(1, 12).AutoFocus().
			Bind(&m.InlineEditHandle).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		anim.ProtectInnerScroll(c, in)
		if m.InlineEditFocus {
			m.InlineEditFocus = false
			m.InlineEditHandle.Focus(c)
		}
		if box.Shortcut(0, ui.KeyEscape) {
			cancelEdit()
		}
		in.OnTextKey(func(key ui.TextKey) bool {
			if key.Key == ui.KeyEscape && key.Mods == 0 {
				cancelEdit()
				return true
			}
			if key.Key == ui.KeyEnter && key.Mods == 0 {
				submitEdit()
				return true
			}
			return false
		})

		canSubmit := strings.TrimSpace(m.InlineEditDraft) != "" || len(m.Images) > 0 || len(m.FileRefs) > 0
		ui.Row(c).FillWidth().Justify(ui.End).Gap(6).AlignItems(ui.Center).Children(func() {
			action.Button(c, p, action.ButtonSpec{
				Key:        paneScopedKey(cp, fmt.Sprintf("msgedit-cancel-%d", m.Id)),
				Label:      msgs.CommonCancel(),
				Tooltip:    msgs.ChatCancelShortcut(),
				Icon:       icons.Close,
				IconSize:   13,
				Tone:       action.ToneGhost,
				Size:       action.SizeMD,
				FontWeight: 500,
				OnClick:    cancelEdit,
			})
			action.Button(c, p, action.ButtonSpec{
				Key:        paneScopedKey(cp, fmt.Sprintf("msgedit-ok-%d", m.Id)),
				Label:      msgs.CommonSend(),
				Tooltip:    msgs.ChatSendShortcut(),
				Icon:       icons.Check,
				IconSize:   13,
				Tone:       action.TonePrimary,
				Size:       action.SizeMD,
				FontWeight: 500,
				Disabled:   !canSubmit,
				OnClick:    submitEdit,
			})
		})
	})
}
