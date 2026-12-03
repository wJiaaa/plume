// chat_composer.go 负责主输入框卡片、历史输入上下翻阅与当前上下文窗口用量计算。
package app

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/commands"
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

func resolveCommandArgHint(m locales.Messages, raw string, cmds []commands.DiskCommand) (invName, cmdName, argHint string, hasHint bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", "", false
	}
	inv, ok := commands.ParseInvocation(trimmed)
	if !ok || inv.Trigger != '/' || inv.Rest != "" {
		return "", "", "", false
	}
	entries := slashCommandEntries(m, cmds)
	entry, found := commands.ResolveEntry(entries, inv.Name)
	if !found {
		return inv.Name, "", "", false
	}
	return inv.Name, entry.Name, entry.ArgumentHint, entry.ArgumentHint != ""
}

// activeCommandArgHint 在输入行首已构成无参数 /命令且该命令声明了 argument-hint 时返回提示内容。
func (a *app) activeCommandArgHint(m locales.Messages) (string, string, bool) {
	invName, cmdName, argHint, hasHint := resolveCommandArgHint(m, a.input, a.ac.commands)
	if invName == "" {
		return "", "", false
	}
	wantKey := a.currentSessionCWD() + "\x00" + a.dataDir
	if invName != "clear" && invName != "commands" && (a.ac.extCacheKey != wantKey || a.ac.extCacheAt.IsZero()) {
		a.ensureLocalExtensionsLoaded()
	}
	if !hasHint {
		return "", "", false
	}
	return cmdName, argHint, true
}

func buildCommandArgHintRow(c *ui.Context, p palette, key string, padX float32, name, hint string) {
	ui.Row(c.Key(key)).FillWidth().Padding(0, padX, 6, padX).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, iconSquareTerminal).Size(12, 12).TextColor(p.inkFaint).Shrink(0)
		ui.Text(c, "/"+name+" "+hint).Font("monospace").FontSize(12).TextColor(p.inkFaint).SingleLine().Grow(1).MinWidth(0)
	})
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
	var cardW float32
	if centered {
		maxW = welcomeMaxWidth
		if a.chatSplit.stageW > 0 {
			cardW = min(maxW, max(0, a.chatSplit.stageW-48))
		}
		if cardW <= 0 {
			cardW = a.composerHandle.Bounds(c).W
		}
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
		if outerW > 0 {
			cardW = min(maxW, max(0, outerW-padLeft-padRight))
		}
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
							prevMainInput := a.input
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
							userTypedThisFrame := a.input != prevMainInput
							if a.pendingDraft != "" || a.pendingDraftSet {
								appliedDraft := a.pendingDraft
								fromPopout := a.pendingDraftFromPopout
								a.pendingDraft = ""
								a.pendingDraftSet = false
								a.pendingDraftFromPopout = false
								if fromPopout && userTypedThisFrame {
									// 若独立窗推送的同一帧本窗用户恰好键入新字，保留本窗新输入并同步回独立窗，避免吞字与双窗分裂。
									if a.currentID != "" {
										a.pushDraftToSessionWindow(a.currentID, a.input)
									}
								} else {
									input.ReplaceText(0, math.MaxInt, appliedDraft)
									a.input = appliedDraft
									// 主窗命令（撤回/自动补全/编辑排队/Git 填词）写入的草稿必须同步到独立会话窗。
									if !fromPopout && a.currentID != "" {
										a.pushDraftToSessionWindow(a.currentID, appliedDraft)
									}
								}
							} else if userTypedThisFrame && a.currentID != "" {
								a.pushDraftToSessionWindow(a.currentID, a.input)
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
									a.submitComposer(key.Text(), key.Mods == ui.Cmd, key.SetText)
									return true
								}
								return false
							})

							if hintName, argHint, ok := a.activeCommandArgHint(m); ok {
								buildCommandArgHintRow(c, p, "composer-arg-hint", 16, hintName, argHint)
							}

							trimmedInput := strings.TrimSpace(a.input)
							isBuiltinCmd := isLocalBuiltinSlashCommand(trimmedInput)
							hasPayload := trimmedInput != "" || len(a.attachments) > 0 || len(a.quotes) > 0
							canSend := isBuiltinCmd || (!loading && hasModel && a.agent != nil && hasPayload)
							submit := func() {
								a.submitComposer(a.input, false, nil)
							}

							a.buildComposerToolbar(c, p, cardW, hasModel, running, canSend, submit)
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
