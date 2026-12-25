// chat_tools_ask.go 渲染 Claude 风格 ask_user 内联/浮卡（512px 定宽、A/B/C/D 28px 键帽、44px 行高、单题单选直达与无分割线就地输入）。
package tools

import (
	"cmp"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	inlineAskCardMaxWidth        = float32(512)
	inlineAskPreviewCardMaxWidth = float32(700)
	askOptionMinRowHeight        = float32(44)
)

func askPayloadHasPreview(ap *workflow.AskUserInput) bool {
	if ap == nil {
		return false
	}
	for _, q := range ap.Questions {
		for _, opt := range q.Options {
			if strings.TrimSpace(opt.Preview) != "" {
				return true
			}
		}
	}
	return false
}

// buildAskUserCardFor 渲染 ask_user 单题或多题步进问答卡：
// 单题单选点击选项或按字母/数字键直接提交（省去多余底栏）；多选/多题/文本/数值保留轻量底栏。
func (a *view) buildAskUserCardFor(cp *state.ChatPane, pa *state.PendingApproval, readExtra func() int, readSrc func() string) {
	ap := pa.AskPayload
	if ap == nil || len(ap.Questions) == 0 {
		return
	}
	c, pal, blocked := ui.Current(), theme.Reader(), a.swapBlocked
	reqID := pa.Req.ID
	expiryReader := approvalExpirySignal(pa.ExpiresAt)
	draft := a.host.askDraft(reqID, ap)
	reducedMemo := ui.NewMemo(a.readEffectiveReduced)
	byFn := func() string {
		if readSrc == nil {
			return ""
		}
		return requestBy(readSrc())
	}
	st := newAskCardState(c, ap, draft, reducedMemo.Get, byFn)

	submitted := false
	submitAll := func() {
		if submitted || pa.Answering || a.host.ResolveAskUser == nil {
			return
		}
		if reply, ok := st.buildReply(); ok {
			submitted = true
			delete(a.host.askDrafts, reqID)
			a.host.ResolveAskUser(reqID, reply)
		}
	}
	declineAll := func() {
		if submitted || pa.Answering || a.host.ResolveAskUser == nil {
			return
		}
		submitted = true
		delete(a.host.askDrafts, reqID)
		a.host.ResolveAskUser(reqID, workflow.AskUserReply{Outcome: workflow.AskOutcomeDismissed})
	}
	primaryAction := func() {
		if submitted || pa.Answering {
			return
		}
		curIdx := st.step.Peek()
		curSt := st.peekCurrent()
		if curSt.question.EffectiveKind() == workflow.AskKindNumber && curSt.numberVal.Peek() == nil {
			st.setNumber(curIdx, defaultAskNumber(curSt.question))
		}
		if _, ok := curSt.peekAnswer(); !ok {
			return
		}
		if !st.isWizard() {
			submitAll()
			return
		}
		if curIdx < len(st.steps)-1 {
			st.goToStep(curIdx + 1)
			return
		}
		if missing := st.firstUnansweredStep(); missing >= 0 {
			st.goToStep(missing)
			return
		}
		submitAll()
	}
	skipAction := func() {
		if submitted || pa.Answering {
			return
		}
		curIdx := st.step.Peek()
		curSt := st.peekCurrent()
		if !curSt.question.AllowSkip {
			return
		}
		if !st.isWizard() {
			if a.host.ResolveAskUser != nil {
				submitted = true
				delete(a.host.askDrafts, reqID)
				a.host.ResolveAskUser(reqID, workflow.AskUserReply{
					Outcome: workflow.AskOutcomeAnswered,
					Answers: []workflow.AskAnswer{{
						QuestionID: curSt.question.ID,
						Skipped:    true,
						Notes:      strings.TrimSpace(curSt.notes.Peek()),
					}},
				})
			}
			return
		}
		st.markSkipped(curIdx)
		if curIdx < len(st.steps)-1 {
			st.goToStep(curIdx + 1)
			return
		}
		if missing := st.firstUnansweredStep(); missing >= 0 {
			st.goToStep(missing)
			return
		}
		submitAll()
	}

	maxW := inlineAskCardMaxWidth
	if askPayloadHasPreview(ap) {
		maxW = inlineAskPreviewCardMaxWidth
	}
	card := ui.Column().Key(paneScopedKey(cp, "ask-card-"+reqID)).Focusable()
	a.styleRequestCard(card, cp, maxW, locales.AskUserCardTitle)
	if st.isWizard() {
		cardSz := card.Size()
		ui.Watch(cardSz.Get, func(sz, _ ui.Size) {
			if sz.Height > st.wizardMinH.Peek()+0.5 {
				st.wizardMinH.Set(sz.Height)
			}
		})
		card.Style(s.MinHeight(func() s.Length { return s.Px(st.wizardMinH.Get()) }))
	}
	card.Children(func() {
		a.buildAskHeader(cp, reqID, st, readSrc, readExtra, expiryReader, pa.Answering, declineAll, pal)
		if ap.Action != nil && ap.Action.DisplayHost() != "" {
			ui.Box().Style(s.Width(s.Fill), s.Padding(2, 16, 4, 16)).Children(func() { buildAskActionURLRow(cp, a, pa) })
		}
		ui.DynamicOn(st.step.Get, func(stepIdx int) {
			if stepIdx < 0 || stepIdx >= len(st.steps) {
				return
			}
			stepSt := st.steps[stepIdx]
			switch stepSt.question.EffectiveKind() {
			case workflow.AskKindText:
				a.buildAskTextKindBody(cp, reqID, stepIdx, stepSt, st, pal, primaryAction)
			case workflow.AskKindNumber:
				a.buildAskNumberKindBody(cp, reqID, stepIdx, stepSt, st, pal, primaryAction)
			default:
				a.buildAskChoiceKindBody(cp, reqID, stepIdx, stepSt, st, pal, submitAll, primaryAction)
			}
			instant := st.isInstantSingleChoice(stepSt)
			if !st.isWizard() && !instant {
				a.buildAskSingleQuestionNotes(cp, reqID, stepIdx, stepSt, st, pal, primaryAction)
			}
			if !instant || stepSt.question.AllowSkip {
				a.buildAskFooter(cp, reqID, pa, stepIdx, stepSt, st, pal, instant, primaryAction, skipAction)
			}
		})
		// MyGo 1.0 ui.Shortcut 命中即消费按键截断 IME：必须通过响应式门控在任意输入框获焦或弹层开启时整组卸载。
		canConsumeMemo := ui.NewMemo(func() bool {
			_, _ = a.app.Signals.Watch(kit.DomainLayout), a.app.Signals.Watch(kit.DomainOverlays)
			_, _ = card.FocusWithin(), c.Root().FocusWithin()
			inputFocused := st.customFocused.Get() || st.focusTarget.Get() != "" || (st.customInput != (ui.Element{}) && st.customInput.Focused())
			return !inputFocused && (blocked == nil || !blocked.Get()) && a.canConsumeHumanCardShortcutForPane(cp) && !c.FocusTakesText()
		})
		ui.Show(canConsumeMemo, func() { a.registerAskCardShortcuts(st, submitAll, primaryAction, skipAction, declineAll) })
	})
}

func (a *view) buildAskChoiceKindBody(
	cp *state.ChatPane,
	reqID string,
	stepIdx int,
	stepSt *askStepState,
	st *askCardState,
	pal ui.Reader[theme.Palette],
	submitAll func(),
	primaryAction func(),
) {
	c := ui.Current()
	q := stepSt.question
	instant := st.isInstantSingleChoice(stepSt)
	if a.inlineMode || len(q.Options) == 0 {
		// 消息流内联卡片严禁嵌套独立滚动条，所有选项与就地自由输入行平铺展现。
		ui.Column().Style(s.Width(s.Fill), s.Padding(2, 6, 8, 6), s.Gap(2)).Children(func() {
			for optIdx, opt := range q.Options {
				a.buildAskOptionRow(cp, reqID, stepIdx, optIdx, opt, stepSt, st, pal, instant, submitAll)
			}
			if q.AllowCustomInput {
				a.buildAskCustomRow(cp, reqID, stepIdx, stepSt, st, pal, instant, primaryAction)
			}
		})
	} else {
		// 浮卡/嵌入子窗格模式仅滚动选项列表，把就地自由输入行固定在列表正下方（无分割线）防止矮窗裁切。
		winSize := c.Size()
		maxScrollLen := func() s.Length {
			return s.Px(clampApprovalCardScrollMaxH(winSize.Get().Height, cp, 280, q.AllowCustomInput))
		}
		bottomPad := float32(8)
		if q.AllowCustomInput {
			bottomPad = 2
		}
		scrollWrap := layout.NativeScroll(paneScopedKey(cp, fmt.Sprintf("ask-scroll-%s-%d", reqID, stepIdx)), st.scroll, layout.NativeScrollOptions{
			FitContent: true, GuardNested: true, TopInset: 2,
			BottomInset:    func() float32 { return 4 },
			EdgeFadeColor:  func() s.Color { return pal.Get().Float },
			EdgeFadeHeight: 18,
			OnScrollElement: func(sc ui.Element) {
				sc.Style(s.MaxHeight(maxScrollLen))
			},
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(2, 6, bottomPad, 6), s.Gap(2)).Children(func() {
				for optIdx, opt := range q.Options {
					a.buildAskOptionRow(cp, reqID, stepIdx, optIdx, opt, stepSt, st, pal, instant, submitAll)
				}
			})
		})
		scrollWrap.Style(s.MaxHeight(maxScrollLen))
		if q.AllowCustomInput {
			ui.Box().Style(s.Width(s.Fill), s.Padding(0, 6, 8, 6)).Children(func() {
				a.buildAskCustomRow(cp, reqID, stepIdx, stepSt, st, pal, instant, primaryAction)
			})
		}
	}
	a.buildAskOptionPreviewPane(cp, reqID, stepIdx, stepSt, pal)
}

func (a *view) buildAskTextKindBody(
	cp *state.ChatPane,
	reqID string,
	stepIdx int,
	stepSt *askStepState,
	st *askCardState,
	pal ui.Reader[theme.Palette],
	primaryAction func(),
) {
	c := ui.Current()
	q := stepSt.question
	placeholderFn := func() string {
		if ph := strings.TrimSpace(q.Placeholder); ph != "" {
			return ph
		}
		return locales.In(c.Locale()).AskUserTextPlaceholder()
	}
	ui.OnCleanup(func() {
		st.customFocused.Set(false)
		st.customInput = ui.Element{}
	})
	ui.Box().Style(s.Width(s.Fill), s.Padding(4, 16, 8, 16)).Children(func() {
		_, ta := form.TextArea(form.TextAreaSpec{
			BoxKey:      paneScopedKey(cp, fmt.Sprintf("ask-text-box-%s-%d", reqID, stepIdx)),
			InputKey:    paneScopedKey(cp, fmt.Sprintf("ask-text-in-%s-%d", reqID, stepIdx)),
			Value:       stepSt.customText,
			Label:       placeholderFn,
			Placeholder: placeholderFn,
			MinLines:    3,
			MaxLines:    6,
			FontSize:    theme.FontControl,
			LineHeight:  1.45,
			Ref:         &st.customInput,
			OnChange: func(v string) {
				if stepSt.skipped.Peek() && strings.TrimSpace(v) != "" {
					stepSt.skipped.Set(false)
					stepSt.draft.skipped = false
				}
			},
			OnTextKey: func(k ui.TextKey) bool {
				if k.Key == ui.KeyEnter && k.Mods == ui.Cmd {
					stepSt.customText.Set(k.Text())
					primaryAction()
					return true
				}
				if k.Key == ui.KeyEscape && k.Mods == 0 {
					st.focusTarget.Set("")
					return true
				}
				return false
			},
		})
		ta.FocusBind(st.focusTarget, "text").OnFocus(st.customFocused.Set)
	})
}

func (a *view) buildAskNumberKindBody(
	cp *state.ChatPane,
	reqID string,
	stepIdx int,
	stepSt *askStepState,
	st *askCardState,
	pal ui.Reader[theme.Palette],
	primaryAction func(),
) {
	c := ui.Current()
	q := stepSt.question
	minV, maxV, stepV := askNumberBounds(q)
	initVal := defaultAskNumber(q)
	if cur := stepSt.numberVal.Peek(); cur != nil {
		initVal = *cur
	}
	numSig := ui.NewSignal(initVal)
	ui.Column().Style(s.Width(s.Fill), s.Padding(4, 16, 8, 16), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10), s.Wrap(true)).Children(func() {
			form.NumberField(form.NumberFieldSpec{
				Key:   paneScopedKey(cp, fmt.Sprintf("ask-num-%s-%d", reqID, stepIdx)),
				Label: cmp.Or(strings.TrimSpace(q.Placeholder), strings.TrimSpace(q.Header), q.Question),
				Value: numSig,
				Min:   minV,
				Max:   maxV,
				Step:  stepV,
				Width: 132,
				Unit:  q.Unit,
				OnChange: func(next float64) {
					st.setNumber(stepIdx, next)
				},
			})
			if hintFn := askNumberRangeHintFn(c, q); hintFn != nil {
				ui.Text(hintFn).Style(s.FontSize(theme.FontLabel), s.TextColor(palFaint(pal)))
			}
		})
	})
	_ = primaryAction
}

func (a *view) buildAskOptionRow(
	cp *state.ChatPane,
	reqID string,
	stepIdx, optIdx int,
	o workflow.AskOption,
	stepSt *askStepState,
	st *askCardState,
	pal ui.Reader[theme.Palette],
	instantSubmit bool,
	submitAll func(),
) {
	pickedMemo := ui.NewMemo(func() bool { return stepSt.selected.Get()[optIdx] })
	hoveredSig := ui.NewSignal(false)
	isMulti := stepSt.isMulti
	action.RowSurface(primitive.ClickableBoxSpec{
		Key:      paneScopedKey(cp, fmt.Sprintf("ask-opt-%s-%d-%d", reqID, stepIdx, optIdx)),
		Label:    func() string { return o.Label },
		Tone:     primitive.ToneBare,
		Radius:   primitive.RadiusBtn,
		Padding:  s.Padding(7, 10),
		Selected: pickedMemo.Get,
		ExtraStyle: []s.Attr{
			s.MinHeight(askOptionMinRowHeight),
			s.Dynamic(func() s.Attr { return askChoiceAttr(pal.Get(), pickedMemo.Get(), st.reducedFn()) }),
		},
		OnHover: func(hovered bool) {
			hoveredSig.Set(hovered)
			if hovered && strings.TrimSpace(o.Preview) != "" {
				stepSt.previewIdx.Set(optIdx)
				stepSt.draft.previewOptIdx = optIdx
			}
		},
		OnClick: func() {
			st.toggleOption(stepIdx, optIdx)
			if instantSubmit {
				submitAll()
			}
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(s.Width(s.Fill), s.Gap(11), s.Align(s.Center)).Children(func() {
				renderAskKeycap(
					paneScopedKey(cp, fmt.Sprintf("ask-key-%s-%d-%d", reqID, stepIdx, optIdx)),
					pal, askLetterLabel(optIdx), isMulti, pickedMemo, stepSt.keyPress.signal(optIdx), st.reducedFn, 0,
				)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
						ui.Text(o.Label).Style(s.FontSize(theme.FontBody), s.LineHeight(1.38), s.TextColor(palInk(pal)), s.Dynamic(func() s.Attr {
							if pickedMemo.Get() {
								return s.FontWeight(theme.WeightMedium)
							}
							return s.FontWeight(theme.WeightRegular)
						}))
						if o.Recommended {
							ui.Box().Style(s.Padding(1, 6), s.NoShrink(true), theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
								return s.Of(s.Radius(cur.RPill), s.Background(cur.Accent.Alpha(theme.Lerp(0.10, 0.18, cur.DarkMix))))
							})).Children(func() {
								ui.Text(locales.AskUserRecommendedBadge).Style(s.FontSize(11), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
									s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
										return cur.Accent.Mix(s.RGB(255, 255, 255), theme.Lerp(0, 0.28, cur.DarkMix))
									})))
							})
						}
					})
					if o.Description != "" {
						ui.Text(o.Description).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.38), s.TextColor(palFaint(pal)))
					}
				})
				if !isMulti {
					ui.Box().Style(s.Width(18), s.Height(18), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Show(pickedMemo, func() {
							renderAskCheckEnter(
								paneScopedKey(cp, fmt.Sprintf("ask-check-%s-%d-%d", reqID, stepIdx, optIdx)),
								14, palAccent(pal), st.reducedFn,
							)
						})
						ui.Show(func() bool { return !pickedMemo.Get() && hoveredSig.Get() }, func() {
							ui.Icon(icons.ArrowRight).Style(s.Width(14), s.Height(14), s.TextColor(palFaint(pal)))
						})
					})
				}
			})
		},
	})
}

func (a *view) buildAskCustomRow(
	cp *state.ChatPane,
	reqID string,
	stepIdx int,
	stepSt *askStepState,
	st *askCardState,
	pal ui.Reader[theme.Palette],
	instantSubmit bool,
	primaryAction func(),
) {
	c := ui.Current()
	readMsgs := func() locales.Messages { return locales.In(c.Locale()) }
	optCount := len(stepSt.question.Options)
	letter := askLetterLabel(optCount)
	customPlaceholder := strings.TrimSpace(stepSt.question.Placeholder)
	hasCustomText := ui.NewMemo(func() bool { return strings.TrimSpace(stepSt.customText.Get()) != "" })
	ui.OnCleanup(func() {
		st.customFocused.Set(false)
		st.customInput = ui.Element{}
	})
	ui.Row().Key(paneScopedKey(cp, fmt.Sprintf("ask-custom-%s-%d", reqID, stepIdx))).Style(
		s.Width(s.Fill), s.MinHeight(askOptionMinRowHeight), s.Padding(6, 10), s.Gap(11), s.Align(s.Center),
		s.Dynamic(func() s.Attr { return askChoiceAttr(pal.Get(), stepSt.customOn.Get(), st.reducedFn()) }),
	).Children(func() {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        paneScopedKey(cp, fmt.Sprintf("ask-other-lbl-%s-%d", reqID, stepIdx)),
			Label:      func() string { return readMsgs().AskUserOtherLabel() },
			Tone:       primitive.ToneBare,
			Width:      28,
			Height:     28,
			Justify:    s.Center,
			Padding:    s.Padding(0),
			ShrinkZero: true,
			OnClick:    func() { st.selectCustom(stepIdx, true) },
			Children: func(_ primitive.InteractiveState) {
				renderAskKeycap(
					paneScopedKey(cp, fmt.Sprintf("ask-key-%s-%d-custom", reqID, stepIdx)),
					pal, letter, stepSt.isMulti, stepSt.customOn, stepSt.keyPress.signal(optCount), st.reducedFn, 0,
				)
			},
		})
		// 因为 TextInputBase 仅在自身高度大于单行行高时自动垂直居中文本与光标，所以直接作为外层 Row 子项承载 24px 高度。
		inp := ui.TextInputBase(stepSt.customText).Placeholder(func() string {
			if customPlaceholder != "" {
				return customPlaceholder
			}
			return readMsgs().AskUserSomethingElse()
		}).OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyEnter && k.Mods == 0 {
				stepSt.customText.Set(k.Text())
				if stepSt.skipped.Peek() {
					stepSt.skipped.Set(false)
					stepSt.draft.skipped = false
				}
				if strings.TrimSpace(k.Text()) != "" {
					st.selectCustom(stepIdx, false)
					primaryAction()
				}
				return true
			}
			if k.Key == ui.KeyEscape && k.Mods == 0 {
				st.focusTarget.Set("")
				return true
			}
			return false
		})
		inp.Key(paneScopedKey(cp, fmt.Sprintf("ask-custom-in-%s-%d", reqID, stepIdx))).Style(
			s.Grow(1), s.MinWidth(0), s.Height(24), s.FontSize(theme.FontBody),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Of(s.TextColor(cur.Ink), s.PlaceholderColor(cur.InkFaint)) }),
		).Ref(&st.customInput).FocusBind(st.focusTarget, "custom").ContextMenu(theme.EditContextMenu).OnFocus(func(focused bool) {
			st.customFocused.Set(focused)
			if focused && (!stepSt.customOn.Peek() || stepSt.skipped.Peek()) {
				st.selectCustom(stepIdx, false)
			}
		})
		if instantSubmit {
			ui.Show(hasCustomText.Get, func() {
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:        paneScopedKey(cp, fmt.Sprintf("ask-custom-send-%s-%d", reqID, stepIdx)),
					Label:      func() string { return readMsgs().AskUserSendButton() },
					Tone:       primitive.TonePrimary,
					Radius:     primitive.RadiusSM,
					Width:      26,
					Height:     26,
					Justify:    s.Center,
					ShrinkZero: true,
					OnClick: func() {
						st.selectCustom(stepIdx, false)
						primaryAction()
					},
					Children: func(_ primitive.InteractiveState) {
						ui.Icon(icons.CornerDownLeft).Style(
							s.Width(13), s.Height(13),
							s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Shell })),
						)
					},
				})
			})
		}
	})
}

func (a *view) buildAskFooter(
	cp *state.ChatPane,
	reqID string,
	pa *state.PendingApproval,
	stepIdx int,
	stepSt *askStepState,
	st *askCardState,
	pal ui.Reader[theme.Palette],
	instantSkipOnly bool,
	primaryAction func(),
	skipAction func(),
) {
	c := ui.Current()
	readMsgs := func() locales.Messages { return locales.In(c.Locale()) }
	q := stepSt.question
	canProceedMemo := ui.NewMemo(func() bool {
		if q.EffectiveKind() == workflow.AskKindNumber {
			return true
		}
		return st.stepReady(stepIdx)
	})
	isLastStep := stepIdx == len(st.steps)-1

	ui.Row().Style(s.Width(s.Fill), s.Padding(2, 12, 10, 14), s.Gap(8), s.Align(s.Center)).Children(func() {
		if !instantSkipOnly {
			statusText := func() string {
				m := readMsgs()
				if stepSt.isMulti {
					cnt := 0
					for _, on := range stepSt.selected.Get() {
						if on {
							cnt++
						}
					}
					if stepSt.customOn.Get() && strings.TrimSpace(stepSt.customText.Get()) != "" {
						cnt++
					}
					if cnt > 0 {
						return m.AskUserSelectedCount(cnt)
					}
				}
				return ""
			}
			ui.Text(statusText).Style(
				s.FontSize(theme.FontCaption), s.TextColor(palFaint(pal)), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
		} else {
			ui.Spacer()
		}
		if st.isWizard() && stepIdx > 0 {
			action.Button(action.ButtonSpec{
				Key:        paneScopedKey(cp, fmt.Sprintf("ask-prev-%s-%d", reqID, stepIdx)),
				Label:      func() string { return readMsgs().AskUserPrevButton() },
				Tone:       action.ToneGhost,
				Size:       action.SizeMD,
				FontWeight: theme.WeightMedium,
				Disabled:   func() bool { return pa.Answering },
				OnClick:    func() { st.goToStep(stepIdx - 1) },
			})
		}
		if q.AllowSkip {
			action.Button(action.ButtonSpec{
				Key:        paneScopedKey(cp, fmt.Sprintf("ask-skip-%s-%d", reqID, stepIdx)),
				Label:      func() string { return readMsgs().AskUserSkipButton() },
				Tone:       action.ToneGhost,
				Size:       action.SizeMD,
				FontWeight: theme.WeightMedium,
				Disabled:   func() bool { return pa.Answering },
				OnClick:    skipAction,
			})
		}
		if !instantSkipOnly {
			action.Button(action.ButtonSpec{
				Key: paneScopedKey(cp, fmt.Sprintf("ask-submit-%s-%d", reqID, stepIdx)),
				Label: func() string {
					m := readMsgs()
					if st.isWizard() {
						if isLastStep && st.allStepsReady() {
							return m.AskUserSubmitAllButton()
						}
						return m.AskUserNextButton()
					}
					if stepSt.customOn.Get() || q.EffectiveKind() == workflow.AskKindText {
						return m.AskUserSendButton()
					}
					return m.AskUserSubmitButton()
				},
				Tone:       action.TonePrimary,
				Size:       action.SizeMD,
				FontWeight: theme.WeightMedium,
				Disabled:   func() bool { return pa.Answering || !canProceedMemo.Get() },
				OnClick:    primaryAction,
			})
		}
	})
}
