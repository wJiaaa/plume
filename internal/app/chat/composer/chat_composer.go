// chat_composer.go 负责主输入框卡片、历史输入上下翻阅与当前上下文窗口用量计算。
package composer

import (
	"math"
	"plume/internal/app/state"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	chatrun "plume/internal/app/chat/running"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"

	chattools "plume/internal/app/chat/tools"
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

func (a *view) currentContextUsage() (state.ContextUsageInfo, bool) {
	// 始终以「下一轮将发送的目标模型」窗口作分母，换小窗口模型时立刻反映真实压力。
	model, ok := a.ActiveModel()
	if !ok || model.ContextTokens <= 0 {
		return state.ContextUsageInfo{}, false
	}
	view := a.CurrentView()
	if view == nil || len(view.Messages) == 0 {
		return state.ContextUsageInfo{}, false
	}
	lastUsageIdx := -1
	var lastUsage *llm.Usage
	for i := len(view.Messages) - 1; i >= 0; i-- {
		if !view.Messages[i].Mine && view.Messages[i].Done && view.Messages[i].Usage != nil && view.Messages[i].Usage.Total > 0 {
			lastUsageIdx = i
			lastUsage = view.Messages[i].Usage
			break
		}
	}
	// 优先采用实测 Usage（保留 Input/Output/Cache 明细与后续消息累加）；仅当压缩发生在最新实测回复之后时，才用压缩后的瘦身估算覆盖旧实测总值。
	var segments []state.ContextSegment
	var memFiles []session.MemoryFileToken
	estTotal := 0
	compactedAfterUsage := false
	if est := view.ContextEstimate; est != nil {
		memFiles = est.MemoryFiles
		memTok := est.Conventions + est.Memory
		rawSegs := []state.ContextSegment{
			{Key: "systemPrompt", Tokens: est.SystemPrompt},
			{Key: "memoryFiles", Tokens: memTok},
			{Key: "tools", Tokens: est.Tools},
			{Key: "mcpTools", Tokens: est.MCPTools},
			{Key: "skills", Tokens: est.Skills},
			{Key: "messages", Tokens: est.Messages},
		}
		for _, s := range rawSegs {
			if s.Tokens > 0 {
				segments = append(segments, s)
				estTotal += s.Tokens
			}
		}
		if est.Compacted {
			var lastMsgTs int64
			if lastUsageIdx >= 0 {
				msg := view.Messages[lastUsageIdx]
				if !msg.FinishedAt.IsZero() {
					lastMsgTs = msg.FinishedAt.UnixMilli()
				} else if !msg.CreatedAt.IsZero() {
					lastMsgTs = msg.CreatedAt.UnixMilli()
				}
			}
			if lastMsgTs == 0 || est.At == 0 || est.At >= lastMsgTs {
				compactedAfterUsage = true
			}
		}
	}
	if lastUsage == nil && estTotal == 0 {
		return state.ContextUsageInfo{}, false
	}
	used := estTotal
	measured := false
	var inTok, outTok, crTok, cwTok int
	if lastUsage != nil && !compactedAfterUsage {
		used = lastUsage.Total
		for i := lastUsageIdx + 1; i < len(view.Messages); i++ {
			used += chatrun.EstimateTokens(view.Messages[i].Text)
		}
		measured = true
		inTok, outTok, crTok, cwTok = lastUsage.Input, lastUsage.Output, lastUsage.CacheRead, lastUsage.CacheWrite
	}
	return state.ContextUsageInfo{
		UsedTokens:  used,
		WindowTotal: model.ContextTokens,
		Ratio:       float64(used) / float64(model.ContextTokens),
		Measured:    measured,
		Input:       inTok,
		Output:      outTok,
		CacheRead:   crTok,
		CacheWrite:  cwTok,
		Segments:    segments,
		MemoryFiles: memFiles,
	}, true
}

// activeCommandArgHint 在输入行首已构成无参数 /命令且该命令声明了 argument-hint 时返回提示内容。
func (a *view) activeCommandArgHint(m locales.Messages) (string, string, bool) {
	invName, cmdName, argHint, hasHint := kit.ResolveCommandArgHint(m, a.Input, a.Ac.Commands)
	if invName == "" {
		return "", "", false
	}
	wantKey := a.CurrentSessionCWD() + "\x00" + a.DataDir
	if invName != "clear" && invName != "commands" && invName != "compact" && (a.Ac.ExtCacheKey != wantKey || a.Ac.ExtCacheAt.IsZero()) {
		a.ensureLocalExtensionsLoaded()
	}
	if !hasHint {
		return "", "", false
	}
	return cmdName, argHint, true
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
							if len(a.Attachments) > 0 {
								a.buildAttachmentStrip(c, p)
							}

							placeholder := m.ChatComposerPlaceholder()
							if running {
								placeholder = m.ChatComposerPlaceholderBusy()
							}
							prevMainInput := a.Input
							input := ui.TextAreaBase(c.Key("composer-input"), &a.Input).
								Label(m.ChatComposerLabel()).Placeholder(placeholder).
								PlaceholderColor(p.InkFaint).
								FontSize(a.Prefs.FontSizeValue()).LineHeight(20.0/14.0).TextColor(p.Ink).CaretColor(p.Ink).
								Padding(12, 16, 12, 16).Lines(2, 8).
								Bind(&a.InputHandle).
								ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
							if centered {
								input.AutoFocus()
							}
							a.ComposerFocusedLast = input.Focused()
							if input.Focused() {
								// 新挂载首帧 AutoFocus 同步落焦时父链尚未 commit，FocusWithin 会滞后一帧；
								// 这里同步计入聚焦态，避免首帧画暗灰边框、下帧再闪成强调色。
								cardFocused = true
							}
							userTypedThisFrame := a.Input != prevMainInput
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
									input.ReplaceText(0, math.MaxInt, appliedDraft)
									a.Input = appliedDraft
									// 主窗命令（撤回/自动补全/编辑排队/Git 填词）写入的草稿必须同步到独立会话窗。
									if !fromPopout && a.CurrentID != "" {
										a.Bus.PushDraftToSessionWindow(a.CurrentID, appliedDraft)
									}
								}
							} else if userTypedThisFrame && a.CurrentID != "" {
								a.Bus.PushDraftToSessionWindow(a.CurrentID, a.Input)
							}
							if a.Ac.PendingCursor >= 0 {
								pos := a.Ac.PendingCursor
								input.SetTextSelection(pos, pos)
								a.Ac.PendingCursor = -1
							} else if a.PendingFocusEnd {
								n := utf8.RuneCountInString(a.Input)
								input.SetTextSelection(n, n)
								a.PendingFocusEnd = false
							}
							if a.PendingFocus {
								a.InputHandle.Focus(c)
								a.PendingFocus = false
							}
							a.syncComposerAutocomplete(c, input)
							input.OnTextKey(func(key ui.TextKey) bool {
								if a.handleAutocompleteTextKey(key) {
									return true
								}
								if key.Key == ui.KeyV && key.Mods == ui.Cmd {
									if a.Bus.TryPasteClipboardImage() {
										return true
									}
									return false
								}
								// 若用户已修改回溯出来的历史文案，退出历史导航模式，避免后续方向键覆盖刚编辑的内容。
								if a.InputHistoryCursor >= 0 {
									hist := a.userInputHistory()
									if a.InputHistoryCursor >= len(hist) || key.Text() != hist[a.InputHistoryCursor] {
										a.InputHistoryCursor = -1
										a.InputHistoryBackup = ""
									}
								}
								if key.Key == ui.KeyUp && key.Mods == 0 && len(a.Attachments) == 0 && (strings.TrimSpace(key.Text()) == "" || a.InputHistoryCursor >= 0) {
									hist := a.userInputHistory()
									if len(hist) > 0 {
										if a.InputHistoryCursor < 0 {
											a.InputHistoryBackup = key.Text()
											a.InputHistoryCursor = 0
										} else if a.InputHistoryCursor+1 < len(hist) {
											a.InputHistoryCursor++
										} else if a.InputHistoryCursor >= len(hist) {
											a.InputHistoryCursor = len(hist) - 1
										}
										key.SetText(hist[a.InputHistoryCursor])
										return true
									}
									a.InputHistoryCursor = -1
								}
								if key.Key == ui.KeyDown && key.Mods == 0 && a.InputHistoryCursor >= 0 {
									hist := a.userInputHistory()
									if a.InputHistoryCursor >= len(hist) {
										a.InputHistoryCursor = len(hist) - 1
									}
									a.InputHistoryCursor--
									if a.InputHistoryCursor < 0 {
										key.SetText(a.InputHistoryBackup)
										a.InputHistoryBackup = ""
									} else {
										key.SetText(hist[a.InputHistoryCursor])
									}
									return true
								}
								if key.Key == ui.KeyEscape && key.Mods == 0 && a.InputHistoryCursor >= 0 {
									backup := a.InputHistoryBackup
									a.InputHistoryCursor = -1
									a.InputHistoryBackup = ""
									key.SetText(backup)
									return true
								}
								if key.Key == ui.KeyEnter && (key.Mods == 0 || key.Mods == ui.Cmd) {
									a.Bus.SubmitComposer(key.Text(), key.Mods == ui.Cmd, key.SetText)
									return true
								}
								return false
							})

							if hintName, argHint, ok := a.activeCommandArgHint(m); ok {
								kit.BuildCommandArgHintRow(c, p, "composer-arg-hint", 16, hintName, argHint)
							}

							trimmedInput := strings.TrimSpace(a.Input)
							isBuiltinCmd := kit.IsLocalBuiltinSlashCommand(trimmedInput)
							hasPayload := trimmedInput != "" || len(a.Attachments) > 0 || len(a.Quotes) > 0
							canSend := isBuiltinCmd || (!loading && hasModel && a.Agent != nil && hasPayload)
							submit := func() {
								a.Bus.SubmitComposer(a.Input, false, nil)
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
