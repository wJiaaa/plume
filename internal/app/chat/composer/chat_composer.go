// chat_composer.go 负责主输入框卡片、历史输入上下翻阅与当前上下文窗口用量计算。
package composer

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	chatrun "plume/internal/app/chat/running"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/richinput"
	"plume/internal/ui/tokens/theme"
)

// userInputHistory 收集当前会话用户发过的历史文案（最新在前），供空输入框 ↑/↓ 翻阅。
func (a *view) userInputHistory() []string {
	view := a.CurrentView()
	if view == nil {
		return nil
	}
	var out []string
	for i := len(view.Messages) - 1; i >= 0; i-- {
		if view.Messages[i].Mine {
			if t := strings.TrimSpace(view.Messages[i].Text); t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}

// activeCommandArgHint 在输入行首已构成无参数 /命令且该命令声明了 argument-hint 时返回提示内容。
func (a *view) activeCommandArgHint(m locales.Messages) (string, string, bool) {
	invName, cmdName, argHint, hasHint := kit.ResolveCommandArgHint(m, a.Input, a.Ac.Commands)
	if invName == "" {
		return "", "", false
	}
	wantKey := a.CurrentSessionCWD() + "\x00" + a.DataDir
	if invName != "clear" && invName != "commands" && invName != "compact" && invName != "plan" && (a.Ac.ExtCacheKey != wantKey || a.Ac.ExtCacheAt.IsZero()) {
		a.ensureLocalExtensionsLoaded()
	}
	if !hasHint {
		return "", "", false
	}
	return cmdName, argHint, true
}

// handleComposerHistoryKey 处理空框 ↑/↓/Esc 翻阅历史用户消息，统一读写 ComposerField 并同步到独立窗。
func (a *view) handleComposerHistoryKey(key ui.Key, mods ui.Modifiers) bool {
	curText := a.ComposerField.Markdown()
	// 若用户已修改回溯出来的历史文案，退出历史导航模式，避免后续方向键覆盖刚编辑的内容。
	if a.InputHistoryCursor >= 0 {
		hist := a.userInputHistory()
		if a.InputHistoryCursor >= len(hist) || curText != hist[a.InputHistoryCursor] {
			a.InputHistoryCursor = -1
			a.InputHistoryBackup = ""
		}
	}
	setHistoryText := func(text string) {
		a.ComposerField.SetMarkdown(text, &a.Input)
		if a.CurrentID != "" {
			a.Bus.PushDraftToSessionWindow(a.CurrentID, a.Input)
		}
	}
	if key == ui.KeyUp && mods == 0 && len(a.Attachments) == 0 && (strings.TrimSpace(curText) == "" || a.InputHistoryCursor >= 0) {
		hist := a.userInputHistory()
		if len(hist) > 0 {
			if a.InputHistoryCursor < 0 {
				a.InputHistoryBackup = curText
				a.InputHistoryCursor = 0
			} else if a.InputHistoryCursor+1 < len(hist) {
				a.InputHistoryCursor++
			} else if a.InputHistoryCursor >= len(hist) {
				a.InputHistoryCursor = len(hist) - 1
			}
			setHistoryText(hist[a.InputHistoryCursor])
			return true
		}
		a.InputHistoryCursor = -1
	}
	if key == ui.KeyDown && mods == 0 && a.InputHistoryCursor >= 0 {
		hist := a.userInputHistory()
		if a.InputHistoryCursor >= len(hist) {
			a.InputHistoryCursor = len(hist) - 1
		}
		a.InputHistoryCursor--
		if a.InputHistoryCursor < 0 {
			setHistoryText(a.InputHistoryBackup)
			a.InputHistoryBackup = ""
		} else {
			setHistoryText(hist[a.InputHistoryCursor])
		}
		return true
	}
	if key == ui.KeyEscape && mods == 0 && a.InputHistoryCursor >= 0 {
		backup := a.InputHistoryBackup
		a.InputHistoryCursor = -1
		a.InputHistoryBackup = ""
		setHistoryText(backup)
		return true
	}
	return false
}

// buildComposer 对齐旧 Plume Composer.tsx + ComposerShell.tsx + QueuedMessages.tsx + QuoteChip.tsx + AttachmentStrip.tsx。
func (a *view) buildComposer(c *ui.Context, p theme.Palette, centered bool) {
	m := locales.In(c.Locale())
	view := a.CurrentView()
	loading := view != nil && view.Loading
	running := view != nil && view.Cancel != nil
	_, hasModel := a.ActiveModel()

	outer := ui.Row(c.Key("composer-dock")).FillWidth().Justify(ui.Center)
	maxW := a.ChatMaxWidth()
	var cardW float32
	if centered {
		maxW = kit.WelcomeMaxWidth
		if a.ChatSplit.StageW > 0 {
			cardW = min(maxW, max(0, a.ChatSplit.StageW-48))
		}
		if cardW <= 0 {
			cardW = a.ComposerHandle.Bounds(c).W
		}
	} else {
		// 和消息流一样优先使用当前帧舞台宽度，保证开合动画与首帧挂起时输入框和正文严格对齐。
		outerW := a.ChatSplit.StageW
		if outerW <= 0 {
			outerW = outer.Bounds().W
		}
		if outerW <= 0 {
			outerW = a.ChatPaneHandle.Bounds(c).W
		}
		padLeft, padRight := kit.ChatColumnInsets(outerW, maxW)
		outer.Padding(0, padRight, 19, padLeft)
		if outerW > 0 {
			cardW = min(maxW, max(0, outerW-padLeft-padRight))
		}
		if !a.ComposerArriveAt.IsZero() && !a.ReduceMotion(c) {
			from := ui.Pose{}
			if c.Now().Sub(a.ComposerArriveAt) < kit.FreshWindow {
				from = ui.Pose{Y: 16, Fade: 1}
			}
			anim.AnimateFrom(c, outer, from, ui.Pose{}, ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut})
		}
	}

	outer.Children(func() {
		ui.Column(c.Key("composer-stack")).Grow(1).MinWidth(0).MaxWidth(maxW).Gap(8).Children(func() {
			if !centered && view != nil {
				colW := a.ChatSplit.StageW
				if colW <= 0 {
					colW = outer.Bounds().W
				}
				cards.BuildInlineTodoCard(a.App, c, view, colW, p)
			}
			if !centered && a.Bus.BuildSetupStatusBar != nil {
				a.Bus.BuildSetupStatusBar(c, p)
			}
			if !centered && a.Bus.BuildComposerExtWidgets != nil {
				a.Bus.BuildComposerExtWidgets(c, p)
			}
			chattools.BuildApprovalBanner(a.App, c, p)
			if view != nil && len(view.Queue) > 0 {
				a.buildQueueStrip(c, view, p)
			}
			ui.Box(c.Key("composer-tray-wrap")).FillWidth().Children(func() {
				if centered {
					chatrun.BuildWelcomePeek(a.App, c, p)
				}
				trayRadius := min(2*p.RBtn, 16)
				// 外层灰色托盘包住顶部工作区条与内部输入卡片，只由外层投射阴影避免两层间出现暗缝（对齐旧 Plume .plume-composer-tray）。
				ui.Column(c.Key("composer-tray")).FillWidth().Radius(trayRadius).
					Background(p.ComposerTray).
					Shadow(0, 20, 25, -5, ui.RGBA(0, 0, 0, 0.05)).
					Shadow(0, 8, 10, -6, ui.RGBA(0, 0, 0, 0.05)).
					Children(func() {
						a.Bus.BuildComposerWorkspaceBar(c, p)

						card := ui.Column(c.Key("composer-card")).FillWidth().Radius(trayRadius).
							Background(p.Float).
							Bind(&a.ComposerHandle)
						p.Hover(card)
						cardFocused := a.ComposerHandle.FocusWithin(c)

						card.Children(func() {
							if a.InputHistoryCursor >= 0 {
								hist := a.userInputHistory()
								if len(hist) == 0 {
									a.InputHistoryCursor = -1
								} else {
									if a.InputHistoryCursor >= len(hist) {
										a.InputHistoryCursor = len(hist) - 1
									}
									ui.Row(c.Key("history-banner")).FillWidth().Padding(10, 16, 0, 16).Gap(6).AlignItems(ui.Center).Children(func() {
										ui.Text(c, m.ChatHistoryPosition(a.InputHistoryCursor+1, len(hist))).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum")
									})
								}
							}

							if len(a.Quotes) > 0 {
								a.buildQuoteStrip(c, p)
							}
							a.syncAttachmentLocaleOnChange(c, cardW, p)
							if a.hasImageAttachments() {
								a.buildAttachmentStrip(c, cardW, p)
							}

							placeholder := m.ChatComposerPlaceholder()
							if running {
								placeholder = m.ChatComposerPlaceholderBusy()
							}
							availW, fontSize, lineH := a.composerChipMetrics(cardW)
							chips := a.buildInlineAttachmentChips(m, p)
							prevSynced := a.ComposerField.LastSyncedMD
							userTypedThisFrame := a.ComposerField.SyncExternalWithChips(&a.Input, chips, availW, fontSize, lineH)
							if userTypedThisFrame {
								a.reconcileAttachmentsFromEditor(c, cardW, p)
								chips = a.buildInlineAttachmentChips(m, p)
							} else if a.ComposerField.LastSyncedMD != prevSynced {
								// 外部主动改写 a.Input（如切会话或测试直接写 Input）时刷新已落位芯片集合，不误删 unplaced 附件。
								a.syncInsertedChipSet()
							}
							if a.PendingDraft != "" || a.PendingDraftSet {
								appliedDraft := a.PendingDraft
								fromPopout := a.PendingDraftFromPopout
								a.PendingDraft = ""
								a.PendingDraftSet = false
								a.PendingDraftFromPopout = false
								if fromPopout && userTypedThisFrame {
									// 若独立窗推送的同一帧本窗用户恰好键入新字，保留本窗新输入并同步回独立窗，避免吞字与双窗分裂。
									if a.CurrentID != "" {
										a.Bus.PushDraftToSessionWindow(a.CurrentID, a.Input)
									}
								} else {
									a.ComposerField.ReplaceMarkdownWithChips(appliedDraft, &a.Input, chips, availW, fontSize, lineH)
									a.syncInsertedChipSet()
									// 主窗命令（撤回/自动补全/编辑排队/Git 填词）写入的草稿必须同步到独立会话窗。
									if !fromPopout && a.CurrentID != "" {
										a.Bus.PushDraftToSessionWindow(a.CurrentID, appliedDraft)
									}
								}
							} else if userTypedThisFrame && a.CurrentID != "" {
								a.Bus.PushDraftToSessionWindow(a.CurrentID, a.Input)
							}
							if a.Ac.PendingCursor >= 0 {
								a.ComposerField.SetCaret(a.Ac.PendingCursor)
								a.Ac.PendingCursor = -1
							} else if a.PendingFocusEnd {
								a.ComposerField.SetCaretEnd()
								a.PendingFocusEnd = false
							}

							var skillNames []string
							if len(a.Ac.Skills) > 0 {
								skillNames = make([]string, len(a.Ac.Skills))
								for i, sk := range a.Ac.Skills {
									skillNames[i] = sk.Name
								}
							}
							_, winH := c.Size()
							var maxHeight float32
							if winH > 0 {
								maxHeight = winH / 3
							}
							tokensVersion := (a.Ac.ExtCacheGen << 20) ^ (len(a.Ac.Commands) << 10) ^ len(a.Ac.Skills)

							prevAfterSync := a.Input
							input := richinput.View(c, &a.ComposerField, &a.Input, p, richinput.Options{
								Key:           "composer-input",
								Label:         m.ChatComposerLabel(),
								Placeholder:   placeholder,
								FontSize:      fontSize,
								LineHeight:    lineH,
								CodeFont:      a.ResolvedCodeFont(),
								CodeFontSize:  a.Prefs.CodeFontSizeValue(),
								MinLines:      2,
								MaxLines:      8,
								MaxHeight:     maxHeight,
								PadTop:        12,
								PadRight:      16,
								PadBottom:     12,
								PadLeft:       16,
								AutoFocus:     centered,
								Handle:        &a.InputHandle,
								TokensVersion: tokensVersion,
								Chips:         chips,
								ChipsVersion:  a.AttachmentChips.Version,
								OnChipClick: func(id string, _ ui.Rect) {
									if att, ok := a.findAttachmentByID(id); ok {
										a.openAttachmentTarget(c, att)
									}
								},
								OnChipContextMenu: func(id string, menu *ui.Menu) {
									if att, ok := a.findAttachmentByID(id); ok {
										a.buildAttachmentContextMenu(c, cardW, p, att, menu)
									}
								},
								TokenMatcher: func(paraIndex int, style richtext.ParagraphStyle, text string) []richinput.TokenSpan {
									return kit.MatchComposerCommandTokens(m, a.Ac.Commands, skillNames, paraIndex, style, text)
								},
								OnPasteImage: a.Bus.TryPasteClipboardImage,
								OnSubmit: func(later bool) {
									a.Bus.SubmitComposer(a.Input, later, func(s string) {
										a.ComposerField.SetMarkdown(s, &a.Input)
									})
								},
								OnKey: func(key ui.Key, mods ui.Modifiers) bool {
									if a.handleAutocompleteKey(key, mods) {
										return true
									}
									return a.handleComposerHistoryKey(key, mods)
								},
							})
							a.ComposerFocusedLast = input.Focused()
							if input.Focused() {
								// 新挂载首帧 AutoFocus 同步落焦时父链尚未 commit，FocusWithin 会滞后一帧；
								// 这里同步计入聚焦态，避免首帧画暗灰边框、下帧再闪成强调色。
								cardFocused = true
							}
							if a.PendingFocus {
								a.InputHandle.Focus(c)
								a.PendingFocus = false
							}
							editedAfterView := a.ComposerField.SyncExternalWithChips(&a.Input, chips, availW, fontSize, lineH)
							if editedAfterView {
								a.reconcileAttachmentsFromEditor(c, cardW, p)
							}
							if editedAfterView || a.Input != prevAfterSync {
								if a.CurrentID != "" {
									a.Bus.PushDraftToSessionWindow(a.CurrentID, a.Input)
								}
							}
							a.syncComposerAutocomplete(c)

							if hintName, argHint, ok := a.activeCommandArgHint(m); ok {
								kit.BuildCommandArgHintRow(c, p, "composer-arg-hint", 16, hintName, argHint)
							}

							trimmedInput := strings.TrimSpace(a.Input)
							isBuiltinCmd := kit.IsOfflineExecutableCommand(trimmedInput)
							hasPayload := trimmedInput != "" || len(a.Attachments) > 0 || len(a.Quotes) > 0
							canSend := isBuiltinCmd || (!loading && hasModel && a.Agent != nil && hasPayload)
							submit := func() {
								a.Bus.SubmitComposer(a.Input, false, func(s string) {
									a.ComposerField.SetMarkdown(s, &a.Input)
								})
							}

							a.buildComposerToolbar(c, p, cardW, hasModel, running, canSend, submit)
						})
						borderCol := p.Ink.Alpha(0.10)
						if cardFocused {
							const accentWeight, inkAlpha = float32(0.34), float32(0.15)
							outAlpha := accentWeight + (1-accentWeight)*inkAlpha
							borderCol = p.Ink.Mix(p.Accent, accentWeight/outAlpha).Alpha(outAlpha)
						} else if card.Hovered() {
							borderCol = p.Ink.Alpha(0.15)
						}
						card.Border(1, borderCol)
					})
			})
		})
	})
}
