// chat_user_bubble.go 渲染用户消息气泡及其原位行内编辑器。
package main

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/markdown"
)

// buildUserBubble 对齐旧 Plume UserBubble.tsx + BubbleText.tsx + MessageEditor.tsx：
// - 上方 80×80 正方形缩略图（点击进看图器）；
// - 气泡内支持 Markdown 渲染，超过 14 行自动折叠至 10 行并化开底部 3 行；
// - 点击编辑直接在气泡原地切换内嵌编辑框；
// - 底部操作行按钮常驻不消失（顺序：时间、复制、撤回、编辑、分叉），不可用时置灰并悬停说明原因。
func (a *app) buildUserBubble(c *ui.Context, view *sessionView, m *chatMessage, isLastUser, sessionRunning, freshMount bool, colW float32, p palette) {
	msgs := locales.In(c.Locale())
	row := ui.Column(c.Key(fmt.Sprintf("msg-%d", m.id))).FillWidth().AlignItems(ui.End)

	// 原地编辑模式（对齐 MessageEditor.tsx，编辑框不播气泡入场动画）。
	if m.inlineEditing {
		row.Children(func() {
			a.buildInlineMessageEditor(c, m, p)
		})
		return
	}

	applyUserBubbleArrive(c, row, m, freshMount, a.reduceMotion(c))

	bodySize := a.prefs.fontSizeValue()
	lineH := bodySize * (24.0 / 14.0)
	bubbleMaxW := colW * 0.75
	if colW < 520 {
		bubbleMaxW = colW * 0.85
	}

	row.Children(func() {
		// 气泡上方图片缩略图（80×80 正方形，点击进全屏看图器，对齐 AttachmentStrip thumbnail={80}）。
		if len(m.images) > 0 {
			var lbImages []lightboxImage
			for _, img := range m.images {
				name := img.Name
				if name == "" {
					name = msgs.ChatImageAttachmentFallback()
				}
				lbImages = append(lbImages, lightboxImage{title: name, path: img.Path})
			}
			ui.Row(c).Wrap().GapX(8).GapY(12).Justify(ui.End).Padding(0, 0, 8, 0).MaxWidthPercent(85).Children(func() {
				for idx, img := range m.images {
					imgIdx := idx
					if bmp, imgLoading := a.mediaBitmapState(img.Path); bmp != nil || imgLoading {
						tile := ui.ButtonBase(c.Key(fmt.Sprintf("uimg-%d-%d", m.id, idx))).Size(80, 80).Radius(p.rBtn).
							Border(1, p.line).Background(p.card).Clip().Cursor(ui.CursorPointer).Center().
							Label(msgs.ChatViewImageLabel(lbImages[idx].title)).Tooltip(lbImages[idx].title)
						if tile.Hovered() {
							tile.Border(1, p.lineFloat).Opacity(0.92)
						}
						tile.Children(func() {
							if bmp != nil {
								ui.Image(c, bmp).Fill().Fit(ui.Cover)
							} else {
								ui.Icon(c, iconImage).Size(18, 18).TextColor(p.inkFaint)
							}
						})
						tile.OnClick(func() { a.openImageLightbox(lbImages, imgIdx) })
					} else {
						name := img.Name
						if name == "" {
							name = msgs.ChatImageAttachmentFallback()
						}
						ui.Row(c).Height(32).Padding(0, 10, 0, 8).Gap(6).Radius(p.rBtn).Background(p.card).Border(1, p.line).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, iconImage).Size(14, 14).TextColor(p.inkMuted)
							ui.Text(c, name).FontSize(12).TextColor(p.ink).SingleLine().TruncateMiddle()
						})
					}
				}
			})
		}

		if m.text != "" {
			// 计算是否超过 14 行需要自动折叠（对齐 BubbleText.tsx FOLD_AT=14, FOLD_TO=10）。
			innerTextW := max(float32(140), bubbleMaxW-32)
			if m.bubbleMeasureText != m.text || math.Abs(float64(m.bubbleMeasureWidth-innerTextW)) > 0.5 || m.bubbleMeasureSize != bodySize {
				_, m.bubbleMeasuredH = c.MeasureText(innerTextW, ui.Span{Text: m.text, Size: bodySize})
				m.bubbleMeasureText = m.text
				m.bubbleMeasureWidth = innerTextW
				m.bubbleMeasureSize = bodySize
			}
			measuredH := m.bubbleMeasuredH
			explicitLines := strings.Count(m.text, "\n") + 1
			estLines := max(float32(explicitLines), measuredH/max(float32(12), bodySize*1.25))
			foldable := estLines > bubbleFoldAt
			folded := foldable && !m.bubbleExpanded

			ui.Column(c).MaxWidth(bubbleMaxW).Padding(10, 16).Radius(min(2*p.rBtn, 16)).Background(p.bubbleUserBg).Children(func() {
				bodyBox := ui.Box(c.Key(fmt.Sprintf("ubody-%d", m.id)))
				if folded {
					foldH := float32(bubbleFoldTo) * lineH
					bodyBox.MaxHeight(foldH).Clip().MaskLinearGradient(ui.LinearGradient{
						Angle: 180,
						Stops: []ui.GradientStop{
							{Color: ui.RGB(0, 0, 0), At: 0},
							{Color: ui.RGB(0, 0, 0), At: 0.70},
							{Color: ui.Transparent, At: 1},
						},
					})
				}
				bodyBox.Children(func() {
					a.bubbleMD.Theme = a.bubbleMarkdownTheme(p)
					a.bubbleMD.WrapCode = true
					a.bubbleMD.ShareSelection = true
					a.configureMarkdownOptions(c, &a.bubbleMD, p, a.currentSessionCWD(), m.id)
					markdown.View(c.Key(fmt.Sprintf("ubmd-%d", m.id)), m.text, &a.bubbleMD)
				})

				if foldable {
					toggleLabel := msgs.ChatExpandFull()
					if m.bubbleExpanded {
						toggleLabel = msgs.ChatCollapse()
					}
					btn := ui.ButtonBase(c.Key(fmt.Sprintf("ubfold-%d", m.id))).AlignSelf(ui.Start).
						Margin(6, 0, 0, -6).Height(22).Padding(0, 6).Radius(p.rSM).
						Center().Cursor(ui.CursorPointer).Label(toggleLabel)
					p.hover(btn)
					fg := p.inkMuted
					if btn.Hovered() {
						btn.Background(p.cardHover)
						fg = p.ink
					}
					btn.Children(func() {
						ui.Text(c, toggleLabel).FontSize(12).FontWeight(500).TextColor(fg)
					})
					btn.OnClick(func() {
						// 收起时最多收短整段正文那么高，先垫上，按住结束再修剪到用得着的那截。
						shrinking := float32(0)
						if m.bubbleExpanded {
							shrinking = bodyBox.Bounds().H
						}
						view.holdTranscript(c.Now(), shrinking)
						m.bubbleExpanded = !m.bubbleExpanded
					})
				}
			})
		}

		ui.Box(c).Padding(4, 4, 0, 0).Children(func() {
			a.buildUserMessageActions(c, m, row, isLastUser, sessionRunning, p)
		})
	})
}

// buildInlineMessageEditor 对齐旧 Plume MessageEditor.tsx：在用户气泡原地展开与主输入框同源的编辑框。
func (a *app) buildInlineMessageEditor(c *ui.Context, m *chatMessage, p palette) {
	msgs := locales.In(c.Locale())
	box := ui.Column(c.Key(fmt.Sprintf("msgedit-%d", m.id))).FillWidth().Radius(min(2*p.rBtn, 16)).
		Border(1, p.lineSoft).Background(ui.Transparent).Padding(12, 16).Gap(8)
	box.Children(func() {
		in := ui.TextAreaBase(c.Key(fmt.Sprintf("msgedit-in-%d", m.id)), &m.inlineEditDraft).
			Label(msgs.ChatEditMessageLabel()).FontSize(a.prefs.fontSizeValue()).LineHeight(1.6).
			TextColor(p.ink).CaretColor(p.ink).Lines(1, 12).AutoFocus().
			Bind(&m.inlineEditHandle)
		if m.inlineEditFocus {
			m.inlineEditFocus = false
			m.inlineEditHandle.Focus(c)
		}
		if box.Shortcut(0, ui.KeyEscape) {
			a.cancelInlineEdit(m)
		}
		in.OnTextKey(func(key ui.TextKey) bool {
			if key.Key == ui.KeyEscape && key.Mods == 0 {
				a.cancelInlineEdit(m)
				return true
			}
			if key.Key == ui.KeyEnter && key.Mods == 0 {
				a.submitInlineEdit(m)
				return true
			}
			return false
		})

		canSubmit := strings.TrimSpace(m.inlineEditDraft) != "" || len(m.images) > 0
		ui.Row(c).FillWidth().Justify(ui.End).Gap(6).AlignItems(ui.Center).Children(func() {
			cancelBtn := ui.ButtonBase(c.Key(fmt.Sprintf("msgedit-cancel-%d", m.id))).Height(26).Padding(0, 10).Radius(p.rBtn).Gap(4).
				Center().Cursor(ui.CursorPointer).Label(msgs.CommonCancel()).Tooltip(msgs.ChatCancelShortcut())
			p.hover(cancelBtn)
			cancelFg := p.inkMuted
			if cancelBtn.Hovered() {
				cancelBtn.Background(p.cardHover)
				cancelFg = p.ink
			}
			cancelBtn.Children(func() {
				ui.Icon(c, iconClose).Size(13, 13).TextColor(cancelFg).Shrink(0)
				ui.Text(c, msgs.CommonCancel()).FontSize(12.5).FontWeight(500).TextColor(cancelFg).SingleLine()
			})
			cancelBtn.OnClick(func() { a.cancelInlineEdit(m) })

			// 对齐旧 Plume MessageEditor Button variant="primary" size="sm"：bg-ink text-shell 克制黑底。
			okBtn := ui.ButtonBase(c.Key(fmt.Sprintf("msgedit-ok-%d", m.id))).Height(26).Padding(0, 10).Radius(p.rBtn).Gap(4).
				Center().Label(msgs.CommonSend()).Tooltip(msgs.ChatSendShortcut()).Disabled(!canSubmit)
			p.hover(okBtn)
			okBg := p.ink
			if okBtn.Hovered() && canSubmit {
				okBg = p.ink.Alpha(0.86)
			}
			if !canSubmit {
				okBtn.Opacity(0.45)
			} else {
				okBtn.Cursor(ui.CursorPointer)
			}
			okBtn.Background(okBg).Children(func() {
				ui.Icon(c, iconCheck).Size(13, 13).TextColor(p.shell).Shrink(0)
				ui.Text(c, msgs.CommonSend()).FontSize(12.5).FontWeight(500).TextColor(p.shell).SingleLine()
			})
			okBtn.OnClick(func() { a.submitInlineEdit(m) })
		})
	})
}
