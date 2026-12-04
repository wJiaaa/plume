// chat_user_bubble.go 渲染用户消息气泡及其原位行内编辑器。
package transcript

import (
	"fmt"
	"math"
	"plume/internal/app/state"
	"strings"

	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildUserBubble 对齐旧 Plume UserBubble.tsx + BubbleText.tsx + MessageEditor.tsx：
// - 上方 80×80 正方形缩略图（点击进看图器）；
// - 气泡内支持 Markdown 渲染，超过 14 行自动折叠至 10 行并化开底部 3 行；
// - 点击编辑直接在气泡原地切换内嵌编辑框；
// - 底部操作行按钮常驻不消失（顺序：时间、复制、撤回、编辑、分叉），不可用时置灰并悬停说明原因。
func (a *view) buildUserBubble(c *ui.Context, view *state.SessionView, m *state.ChatMessage, isLastUser, sessionRunning, freshMount bool, colW float32, p theme.Palette) {
	msgs := locales.In(c.Locale())
	row := ui.Column(c.Key(fmt.Sprintf("msg-%d", m.Id))).FillWidth().AlignItems(ui.End)

	// 原地编辑模式（对齐 MessageEditor.tsx，编辑框不播气泡入场动画）。
	if m.InlineEditing {
		row.Children(func() {
			a.buildInlineMessageEditor(c, m, p)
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

	row.Children(func() {
		// 气泡上方图片缩略图（80×80 正方形，点击进全屏看图器，对齐 AttachmentStrip thumbnail={80}）。
		if len(m.Images) > 0 {
			var lbImages []state.LightboxImage
			for _, img := range m.Images {
				name := img.Name
				if name == "" {
					name = msgs.ChatImageAttachmentFallback()
				}
				lbImages = append(lbImages, state.LightboxImage{Title: name, Path: img.Path})
			}
			ui.Row(c).Wrap().GapX(8).GapY(12).Justify(ui.End).Padding(0, 0, 8, 0).MaxWidthPercent(85).Children(func() {
				for idx, img := range m.Images {
					imgIdx := idx
					if bmp, imgLoading := a.Bus.MediaThumbBitmapState(img.Path, state.MediaThumbLargeMax); bmp != nil || imgLoading {
						tile := ui.ButtonBase(c.Key(fmt.Sprintf("uimg-%d-%d", m.Id, idx))).Size(80, 80).Radius(p.RBtn).
							Border(1, p.Line).Background(p.Card).Clip().Cursor(ui.CursorPointer).Center().
							Label(msgs.ChatViewImageLabel(lbImages[idx].Title)).Tooltip(lbImages[idx].Title)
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
						tile.OnClick(func() { a.OpenImageLightbox(lbImages, imgIdx) })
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

		if m.Text != "" {
			// 计算是否超过 14 行需要自动折叠（对齐 BubbleText.tsx FOLD_AT=14, FOLD_TO=10）。
			innerTextW := max(float32(140), bubbleMaxW-32)
			if m.BubbleMeasureText != m.Text || math.Abs(float64(m.BubbleMeasureWidth-innerTextW)) > 0.5 || m.BubbleMeasureSize != bodySize {
				_, m.BubbleMeasuredH = c.MeasureText(innerTextW, ui.Span{Text: m.Text, Size: bodySize})
				m.BubbleMeasureText = m.Text
				m.BubbleMeasureWidth = innerTextW
				m.BubbleMeasureSize = bodySize
			}
			measuredH := m.BubbleMeasuredH
			explicitLines := strings.Count(m.Text, "\n") + 1
			estLines := max(float32(explicitLines), measuredH/max(float32(12), bodySize*1.25))
			foldable := estLines > bubbleFoldAt
			folded := foldable && !m.BubbleExpanded

			ui.Column(c).MaxWidth(bubbleMaxW).Padding(10, 16).Radius(min(2*p.RBtn, 16)).Background(p.BubbleUserBg).Children(func() {
				bodyBox := ui.Box(c.Key(fmt.Sprintf("ubody-%d", m.Id)))
				foldH := float32(bubbleFoldTo) * lineH
				if folded {
					bodyBox.MaxHeight(foldH).Clip()
				}
				bodyBox.Children(func() {
					a.BubbleMD.Theme = chatmd.BubbleMarkdownTheme(a.App, p)
					a.BubbleMD.WrapCode = true
					a.BubbleMD.ShareSelection = true
					chatmd.ConfigureMarkdownOptions(a.App, c, &a.BubbleMD, p, a.CurrentSessionCWD(), m.Id)
					markdown.View(c.Key(fmt.Sprintf("ubmd-%d", m.Id)), m.Text, &a.BubbleMD)
					// 合成实际气泡底色绘制纯 GPU 底部渐隐条，避免 MaskLinearGradient 触发 CPU ClipMask。
					if folded {
						fadeBg := p.BubbleUserBg.Over(p.Shell)
						ui.Box(c.Key(fmt.Sprintf("ubfade-%d", m.Id))).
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
					btn := ui.ButtonBase(c.Key(fmt.Sprintf("ubfold-%d", m.Id))).AlignSelf(ui.Start).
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
						// 收起时最多收短整段正文那么高，先垫上，按住结束再修剪到用得着的那截。
						shrinking := float32(0)
						if m.BubbleExpanded {
							shrinking = bodyBox.Bounds().H
						}
						view.HoldTranscript(c.Now(), shrinking)
						m.BubbleExpanded = !m.BubbleExpanded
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
func (a *view) buildInlineMessageEditor(c *ui.Context, m *state.ChatMessage, p theme.Palette) {
	msgs := locales.In(c.Locale())
	box := ui.Column(c.Key(fmt.Sprintf("msgedit-%d", m.Id))).FillWidth().Radius(min(2*p.RBtn, 16)).
		Border(1, p.LineSoft).Background(ui.Transparent).Padding(12, 16).Gap(8)
	box.Children(func() {
		in := ui.TextAreaBase(c.Key(fmt.Sprintf("msgedit-in-%d", m.Id)), &m.InlineEditDraft).
			Label(msgs.ChatEditMessageLabel()).FontSize(a.Prefs.FontSizeValue()).LineHeight(1.6).
			TextColor(p.Ink).CaretColor(p.Ink).Lines(1, 12).AutoFocus().
			Bind(&m.InlineEditHandle).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if m.InlineEditFocus {
			m.InlineEditFocus = false
			m.InlineEditHandle.Focus(c)
		}
		if box.Shortcut(0, ui.KeyEscape) {
			a.Bus.CancelInlineEdit(m)
		}
		in.OnTextKey(func(key ui.TextKey) bool {
			if key.Key == ui.KeyEscape && key.Mods == 0 {
				a.Bus.CancelInlineEdit(m)
				return true
			}
			if key.Key == ui.KeyEnter && key.Mods == 0 {
				a.Bus.SubmitInlineEdit(m)
				return true
			}
			return false
		})

		canSubmit := strings.TrimSpace(m.InlineEditDraft) != "" || len(m.Images) > 0 || len(m.FileRefs) > 0
		ui.Row(c).FillWidth().Justify(ui.End).Gap(6).AlignItems(ui.Center).Children(func() {
			action.Button(c, p, action.ButtonSpec{
				Key:        fmt.Sprintf("msgedit-cancel-%d", m.Id),
				Label:      msgs.CommonCancel(),
				Tooltip:    msgs.ChatCancelShortcut(),
				Icon:       icons.Close,
				IconSize:   13,
				Tone:       action.ToneGhost,
				Size:       action.SizeMD,
				FontWeight: 500,
				OnClick:    func() { a.Bus.CancelInlineEdit(m) },
			})
			action.Button(c, p, action.ButtonSpec{
				Key:        fmt.Sprintf("msgedit-ok-%d", m.Id),
				Label:      msgs.CommonSend(),
				Tooltip:    msgs.ChatSendShortcut(),
				Icon:       icons.Check,
				IconSize:   13,
				Tone:       action.TonePrimary,
				Size:       action.SizeMD,
				FontWeight: 500,
				Disabled:   !canSubmit,
				OnClick:    func() { a.Bus.SubmitInlineEdit(m) },
			})
		})
	})
}
