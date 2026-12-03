// chat_composer.go 负责主输入框卡片、历史输入上下翻阅与当前上下文窗口用量计算。
package main

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
)

// userInputHistory 收集当前会话用户发过的历史文案（最新在前），供空输入框 ↑/↓ 翻阅。
func (a *app) userInputHistory() []string {
	view := a.currentView()
	if view == nil {
		return nil
	}
	var out []string
	for i := len(view.messages) - 1; i >= 0; i-- {
		if view.messages[i].mine {
			if t := strings.TrimSpace(view.messages[i].text); t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}

// contextUsageSummary 计算当前会话最近一次回复的上下文占比与各项读数。
type contextUsageInfo struct {
	usedTokens  int
	windowTotal int
	ratio       float64
	input       int
	output      int
	cacheRead   int
	cacheWrite  int
}

func (a *app) currentContextUsage() (contextUsageInfo, bool) {
	model, ok := a.activeModel()
	if !ok || model.contextTokens <= 0 {
		return contextUsageInfo{}, false
	}
	view := a.currentView()
	if view == nil || len(view.messages) == 0 {
		return contextUsageInfo{}, false
	}
	lastUsageIdx := -1
	var lastUsage *llm.Usage
	for i := len(view.messages) - 1; i >= 0; i-- {
		if !view.messages[i].mine && view.messages[i].done && view.messages[i].usage != nil && view.messages[i].usage.Total > 0 {
			lastUsageIdx = i
			lastUsage = view.messages[i].usage
			break
		}
	}
	if lastUsage == nil {
		return contextUsageInfo{}, false
	}
	used := lastUsage.Total
	for i := lastUsageIdx + 1; i < len(view.messages); i++ {
		used += estimateTokens(view.messages[i].text)
	}
	return contextUsageInfo{
		usedTokens:  used,
		windowTotal: model.contextTokens,
		ratio:       float64(used) / float64(model.contextTokens),
		input:       lastUsage.Input,
		output:      lastUsage.Output,
		cacheRead:   lastUsage.CacheRead,
		cacheWrite:  lastUsage.CacheWrite,
	}, true
}

// buildComposer 对齐旧 Plume Composer.tsx + ComposerShell.tsx + QueuedMessages.tsx + QuoteChip.tsx + AttachmentStrip.tsx。
func (a *app) buildComposer(c *ui.Context, p palette, centered bool) {
	m := locales.In(c.Locale())
	view := a.currentView()
	loading := view != nil && view.loading
	running := view != nil && view.cancel != nil
	_, hasModel := a.activeModel()

	outer := ui.Row(c.Key("composer-dock")).FillWidth().Justify(ui.Center)
	maxW := a.chatMaxWidth()
	if centered {
		maxW = welcomeMaxWidth
	} else {
		// 和消息流一样优先使用当前帧舞台宽度，保证开合动画与首帧挂起时输入框和正文严格对齐。
		outerW := a.chatSplit.stageW
		if outerW <= 0 {
			outerW = outer.Bounds().W
		}
		if outerW <= 0 {
			outerW = a.chatPaneHandle.Bounds(c).W
		}
		padLeft, padRight := chatColumnInsets(outerW, maxW)
		outer.Padding(0, padRight, 19, padLeft)
		if !a.composerArriveAt.IsZero() && !a.reduceMotion(c) {
			from := ui.Pose{}
			if c.Now().Sub(a.composerArriveAt) < freshWindow {
				from = ui.Pose{Y: 16, Fade: 1}
			}
			animateFrom(c, outer, from, ui.Pose{}, ui.Animation{Duration: plumeDurationBase, Ease: easePlumeOut})
		}
	}

	outer.Children(func() {
		ui.Column(c.Key("composer-stack")).Grow(1).MinWidth(0).MaxWidth(maxW).Gap(8).Children(func() {
			a.buildApprovalBanner(c, p)
			if view != nil && len(view.queue) > 0 {
				a.buildQueueStrip(c, view, p)
			}
			ui.Box(c.Key("composer-tray-wrap")).FillWidth().Children(func() {
				if centered {
					a.buildWelcomePeek(c, p)
				}
				trayRadius := min(2*p.rBtn, 16)
				// 外层灰色托盘包住顶部工作区条与内部输入卡片，只由外层投射阴影避免两层间出现暗缝（对齐旧 Plume .plume-composer-tray）。
				ui.Column(c.Key("composer-tray")).FillWidth().Radius(trayRadius).
					Background(p.composerTray).
					Shadow(0, 20, 25, -5, ui.RGBA(0, 0, 0, 0.05)).
					Shadow(0, 8, 10, -6, ui.RGBA(0, 0, 0, 0.05)).
					Children(func() {
						a.buildComposerWorkspaceBar(c, p)

						card := ui.Column(c.Key("composer-card")).FillWidth().Radius(trayRadius).
							Background(p.float).
							Bind(&a.composerHandle)
						p.hover(card)
						cardFocused := a.composerHandle.FocusWithin(c)

						card.Children(func() {
							if a.inputHistoryCursor >= 0 {
								hist := a.userInputHistory()
								if len(hist) == 0 {
									a.inputHistoryCursor = -1
								} else {
									if a.inputHistoryCursor >= len(hist) {
										a.inputHistoryCursor = len(hist) - 1
									}
									ui.Row(c.Key("history-banner")).FillWidth().Padding(10, 16, 0, 16).Gap(6).AlignItems(ui.Center).Children(func() {
										ui.Text(c, m.ChatHistoryPosition(a.inputHistoryCursor+1, len(hist))).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum")
									})
								}
							}

							if len(a.quotes) > 0 {
								a.buildQuoteStrip(c, p)
							}
							if len(a.attachments) > 0 {
								a.buildAttachmentStrip(c, p)
							}

							placeholder := m.ChatComposerPlaceholder()
							if running {
								placeholder = m.ChatComposerPlaceholderBusy()
							}
							input := ui.TextAreaBase(c.Key("composer-input"), &a.input).
								Label(m.ChatComposerLabel()).Placeholder(placeholder).
								PlaceholderColor(p.inkFaint).
								FontSize(a.prefs.fontSizeValue()).LineHeight(20.0/14.0).TextColor(p.ink).CaretColor(p.ink).
								Padding(12, 16, 12, 16).Lines(2, 8).
								Bind(&a.inputHandle).
								ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
							if centered {
								input.AutoFocus()
							}
							a.composerFocusedLast = input.Focused()
							if input.Focused() {
								// 新挂载首帧 AutoFocus 同步落焦时父链尚未 commit，FocusWithin 会滞后一帧；
								// 这里同步计入聚焦态，避免首帧画暗灰边框、下帧再闪成强调色。
								cardFocused = true
							}
							if a.pendingDraft != "" || a.pendingDraftSet {
								input.ReplaceText(0, math.MaxInt, a.pendingDraft)
								a.pendingDraft = ""
								a.pendingDraftSet = false
							}
							if a.ac.pendingCursor >= 0 {
								pos := a.ac.pendingCursor
								input.SetTextSelection(pos, pos)
								a.ac.pendingCursor = -1
							} else if a.pendingFocusEnd {
								n := utf8.RuneCountInString(a.input)
								input.SetTextSelection(n, n)
								a.pendingFocusEnd = false
							}
							if a.pendingFocus {
								a.inputHandle.Focus(c)
								a.pendingFocus = false
							}
							a.syncComposerAutocomplete(c, input)
							input.OnTextKey(func(key ui.TextKey) bool {
								if a.handleAutocompleteTextKey(key) {
									return true
								}
								if key.Key == ui.KeyV && key.Mods == ui.Cmd {
									if a.tryPasteClipboardImage() {
										return true
									}
									return false
								}
								// 若用户已修改回溯出来的历史文案，退出历史导航模式，避免后续方向键覆盖刚编辑的内容。
								if a.inputHistoryCursor >= 0 {
									hist := a.userInputHistory()
									if a.inputHistoryCursor >= len(hist) || key.Text() != hist[a.inputHistoryCursor] {
										a.inputHistoryCursor = -1
										a.inputHistoryBackup = ""
									}
								}
								if key.Key == ui.KeyUp && key.Mods == 0 && len(a.attachments) == 0 && (strings.TrimSpace(key.Text()) == "" || a.inputHistoryCursor >= 0) {
									hist := a.userInputHistory()
									if len(hist) > 0 {
										if a.inputHistoryCursor < 0 {
											a.inputHistoryBackup = key.Text()
											a.inputHistoryCursor = 0
										} else if a.inputHistoryCursor+1 < len(hist) {
											a.inputHistoryCursor++
										} else if a.inputHistoryCursor >= len(hist) {
											a.inputHistoryCursor = len(hist) - 1
										}
										key.SetText(hist[a.inputHistoryCursor])
										return true
									}
									a.inputHistoryCursor = -1
								}
								if key.Key == ui.KeyDown && key.Mods == 0 && a.inputHistoryCursor >= 0 {
									hist := a.userInputHistory()
									if a.inputHistoryCursor >= len(hist) {
										a.inputHistoryCursor = len(hist) - 1
									}
									a.inputHistoryCursor--
									if a.inputHistoryCursor < 0 {
										key.SetText(a.inputHistoryBackup)
										a.inputHistoryBackup = ""
									} else {
										key.SetText(hist[a.inputHistoryCursor])
									}
									return true
								}
								if key.Key == ui.KeyEscape && key.Mods == 0 && a.inputHistoryCursor >= 0 {
									backup := a.inputHistoryBackup
									a.inputHistoryCursor = -1
									a.inputHistoryBackup = ""
									key.SetText(backup)
									return true
								}
								if key.Key == ui.KeyEnter && (key.Mods == 0 || key.Mods == ui.Cmd) {
									text := strings.TrimSpace(key.Text())
									if text == "/clear" && len(a.attachments) == 0 && len(a.quotes) == 0 {
										key.SetText("")
										a.openSession("")
										return true
									}
									if loading || !hasModel || a.agent == nil || (text == "" && len(a.attachments) == 0 && len(a.quotes) == 0) {
										return true
									}
									key.SetText("")
									a.sendFromComposer(text)
									return true
								}
								return false
							})

							hasPayload := strings.TrimSpace(a.input) != "" || len(a.attachments) > 0 || len(a.quotes) > 0
							canSend := !loading && hasModel && a.agent != nil && hasPayload
							submit := func() {
								text := strings.TrimSpace(a.input)
								if loading || !hasModel || a.agent == nil || (text == "" && len(a.attachments) == 0 && len(a.quotes) == 0) {
									return
								}
								a.sendFromComposer(text)
							}

							ui.Row(c).Padding(0, 16, 12, 12).AlignItems(ui.Center).Gap(4).Children(func() {
								// 左侧工具栏：+ 添加附件按钮（对齐 useComposerAttachments Plus 16px）+ 权限签。
								attBtn := ui.ButtonBase(c.Key("composer-attach")).Size(28, 28).Radius(p.rBtn).Center().
									Cursor(ui.CursorPointer).Label(m.AppAttachDialogTitle()).Tooltip(m.ChatAttachTooltip())
								p.hover(attBtn)
								attFg := p.ink
								if attBtn.Hovered() {
									attBtn.Background(p.cardHover)
								}
								attBtn.Children(func() {
									ui.Icon(c, iconPlus).Size(16, 16).TextColor(attFg)
								})
								attBtn.OnClick(a.addAttachmentsFromDialog)
								studioBtn := ui.ButtonBase(c.Key("composer-skin-studio")).Size(28, 28).Radius(p.rBtn).Center().
									Cursor(ui.CursorPointer).Label(m.SkinStudioTitle()).Tooltip(m.SkinStudioTitle())
								p.hover(studioBtn)
								if studioBtn.Hovered() {
									studioBtn.Background(p.cardHover)
								}
								studioBtn.Children(func() {
									ui.Icon(c, iconPalette).Size(16, 16).TextColor(p.ink)
								})
								studioBtn.OnClick(func() { a.openSkinStudioPanel(c) })
								a.buildPermissionTrigger(c, p)

								ui.Spacer(c)

								// 右侧工具栏：上下文圆环 + 模型选择 + 推理强度 + 原地互换的发送/停止按钮。
								if ctxInfo, ok := a.currentContextUsage(); ok {
									a.buildContextRingTrigger(c, ctxInfo, p)
								}
								if hasModel {
									a.buildModelTrigger(c, p)
									a.buildThinkingTrigger(c, p)
								} else {
									a.buildConnectMagpieButton(c, p)
								}

								// 发送与停止始终是同一枚 28×28 按钮（对齐 ComposerSend，不在旁边另冒药丸按钮）。
								action := ui.ButtonBase(c.Key("send-stop")).Size(28, 28).Radius(p.rBtn).Center()
								icon, iconSize, iconColor := iconSend, float32(15), p.shell
								switch {
								case running:
									bg := p.elevated
									if action.Hovered() {
										bg = p.cardHover
									}
									action.Background(bg).Cursor(ui.CursorPointer).Label(m.CommonStop()).Tooltip(m.CommonStop())
									icon, iconSize, iconColor = iconStop, 18, p.ink
									action.OnClick(a.stopCurrent)
								case canSend:
									bg := p.ink
									if action.Hovered() {
										bg = p.ink.Alpha(0.80)
									}
									action.Background(bg).Cursor(ui.CursorPointer).Label(m.CommonSend()).Tooltip(m.CommonSend())
									action.OnClick(submit)
								default:
									action.Background(p.ink.Alpha(0.50)).Disabled(true).Label(m.CommonSend()).Tooltip(m.CommonSend())
								}
								action.Children(func() {
									ui.Icon(c, icon).Size(iconSize, iconSize).TextColor(iconColor)
								})
							})
						})
						borderCol := p.ink.Alpha(0.10)
						if cardFocused {
							const accentWeight, inkAlpha = float32(0.34), float32(0.15)
							outAlpha := accentWeight + (1-accentWeight)*inkAlpha
							borderCol = p.ink.Mix(p.accent, accentWeight/outAlpha).Alpha(outAlpha)
						} else if card.Hovered() {
							borderCol = p.ink.Alpha(0.15)
						}
						card.Border(1, borderCol)
					})
			})
		})
	})
}
