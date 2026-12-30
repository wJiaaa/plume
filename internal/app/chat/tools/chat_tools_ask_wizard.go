// chat_tools_ask_wizard.go 管理 ask_user 单题与多题向导状态、草稿同步、极简头部/翻页器与动态快捷键。
package tools

import (
	"fmt"
	"maps"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type askStepState struct {
	question   workflow.AskQuestion
	isMulti    bool
	selected   *ui.Signal[map[int]bool]
	customOn   *ui.Signal[bool]
	customText *ui.Signal[string]
	numberVal  *ui.Signal[*float64]
	notes      *ui.Signal[string]
	notesOpen  *ui.Signal[bool]
	previewIdx *ui.Signal[int]
	skipped    *ui.Signal[bool]
	draft      *askStepDraft
	keyPress   *askKeycapPressState
}

func (s *askStepState) getAnswer() (workflow.AskAnswer, bool) {
	return buildAskQuestionAnswer(
		s.question,
		s.selected.Get(),
		s.customOn.Get(),
		s.customText.Get(),
		s.numberVal.Get(),
		s.notes.Get(),
		s.skipped.Get(),
	)
}

func (s *askStepState) peekAnswer() (workflow.AskAnswer, bool) {
	return buildAskQuestionAnswer(
		s.question,
		s.selected.Peek(),
		s.customOn.Peek(),
		s.customText.Peek(),
		s.numberVal.Peek(),
		s.notes.Peek(),
		s.skipped.Peek(),
	)
}

type askCardState struct {
	step          *ui.Signal[int]
	steps         []*askStepState
	customFocused *ui.Signal[bool]
	focusTarget   *ui.Signal[string]
	wizardMinH    *ui.Signal[float32]
	customInput   ui.Element
	scroll        *ui.ScrollState
	draft         *askCardDraft
	reducedFn     func() bool
	byFn          func() string
}

func newAskCardState(
	c *ui.Context,
	ap *workflow.AskUserInput,
	draft *askCardDraft,
	reducedFn func() bool,
	byFn func() string,
) *askCardState {
	initStep := draft.step
	if initStep < 0 || initStep >= len(ap.Questions) {
		initStep = 0
	}
	steps := make([]*askStepState, len(ap.Questions))
	for i, q := range ap.Questions {
		sd := draft.steps[i]
		var initNum *float64
		if sd.numberVal != nil {
			v := *sd.numberVal
			initNum = &v
		}
		stepSt := &askStepState{
			question:   q,
			isMulti:    q.EffectiveKind() == workflow.AskKindChoice && q.SelectionMode == "multi",
			selected:   ui.NewSignalFunc(maps.Clone(sd.selected), maps.Equal),
			customOn:   ui.NewSignal(sd.customOn),
			customText: ui.NewSignal(sd.customText),
			numberVal:  ui.NewSignal(initNum),
			notes:      ui.NewSignal(sd.notes),
			notesOpen:  ui.NewSignal(sd.notesOpen || strings.TrimSpace(sd.notes) != ""),
			previewIdx: ui.NewSignal(sd.previewOptIdx),
			skipped:    ui.NewSignal(sd.skipped),
			draft:      sd,
			keyPress:   newAskKeycapPressState(c, len(q.Options)),
		}
		ui.Watch(stepSt.customText.Get, func(v, _ string) {
			stepSt.draft.customText = v
		})
		ui.Watch(stepSt.notes.Get, func(v, _ string) {
			stepSt.draft.notes = v
		})
		steps[i] = stepSt
	}
	st := &askCardState{
		step:          ui.NewSignal(initStep),
		steps:         steps,
		customFocused: ui.NewSignal(false),
		focusTarget:   ui.NewSignal(""),
		wizardMinH:    ui.NewSignal(float32(0)),
		scroll:        ui.NewScrollState(),
		draft:         draft,
		reducedFn:     reducedFn,
		byFn:          byFn,
	}
	ui.OnCleanup(st.dispose)
	return st
}

func (st *askCardState) dispose() {
	for _, stepSt := range st.steps {
		stepSt.keyPress.dispose()
	}
}

func (st *askCardState) isWizard() bool {
	return len(st.steps) > 1
}

func (st *askCardState) isInstantSingleChoice(stepSt *askStepState) bool {
	return !st.isWizard() && stepSt != nil && !stepSt.isMulti && stepSt.question.EffectiveKind() == workflow.AskKindChoice
}

func (st *askCardState) current() *askStepState {
	idx := st.step.Get()
	if idx < 0 || idx >= len(st.steps) {
		idx = 0
	}
	return st.steps[idx]
}

func (st *askCardState) peekCurrent() *askStepState {
	idx := st.step.Peek()
	if idx < 0 || idx >= len(st.steps) {
		idx = 0
	}
	return st.steps[idx]
}

func (st *askCardState) goToStep(idx int) {
	if idx < 0 || idx >= len(st.steps) || idx == st.step.Peek() {
		return
	}
	st.focusTarget.Set("")
	st.customFocused.Set(false)
	st.scroll.ScrollTo(0, 0)
	st.draft.step = idx
	st.step.Set(idx)
}

func (st *askCardState) toggleOption(stepIdx, optIdx int) {
	if stepIdx < 0 || stepIdx >= len(st.steps) {
		return
	}
	stepSt := st.steps[stepIdx]
	stepSt.skipped.Set(false)
	stepSt.draft.skipped = false
	if optIdx >= 0 && optIdx < len(stepSt.question.Options) && strings.TrimSpace(stepSt.question.Options[optIdx].Preview) != "" {
		stepSt.previewIdx.Set(optIdx)
		stepSt.draft.previewOptIdx = optIdx
	}
	cur := stepSt.selected.Peek()
	next := make(map[int]bool, len(cur)+1)
	if stepSt.isMulti {
		maps.Copy(next, cur)
		if next[optIdx] {
			delete(next, optIdx)
		} else {
			next[optIdx] = true
		}
		stepSt.selected.Set(next)
		stepSt.draft.selected = next
		return
	}
	next[optIdx] = true
	stepSt.selected.Set(next)
	stepSt.customOn.Set(false)
	st.focusTarget.Set("")
	stepSt.draft.selected = next
	stepSt.draft.customOn = false
}

func (st *askCardState) selectCustom(stepIdx int, toggleOffIfMulti bool) {
	if stepIdx < 0 || stepIdx >= len(st.steps) {
		return
	}
	stepSt := st.steps[stepIdx]
	stepSt.skipped.Set(false)
	stepSt.draft.skipped = false
	if stepSt.isMulti && toggleOffIfMulti && stepSt.customOn.Peek() {
		stepSt.customOn.Set(false)
		st.focusTarget.Set("")
		stepSt.draft.customOn = false
		return
	}
	stepSt.customOn.Set(true)
	stepSt.draft.customOn = true
	if !stepSt.isMulti {
		empty := map[int]bool{}
		stepSt.selected.Set(empty)
		stepSt.draft.selected = empty
	}
	st.focusTarget.Set("custom")
}

func (st *askCardState) setNumber(stepIdx int, val float64) {
	if stepIdx < 0 || stepIdx >= len(st.steps) {
		return
	}
	stepSt := st.steps[stepIdx]
	stepSt.skipped.Set(false)
	stepSt.draft.skipped = false
	v := val
	stepSt.numberVal.Set(&v)
	cp := val
	stepSt.draft.numberVal = &cp
}

func (st *askCardState) markSkipped(stepIdx int) {
	if stepIdx < 0 || stepIdx >= len(st.steps) {
		return
	}
	stepSt := st.steps[stepIdx]
	empty := map[int]bool{}
	stepSt.selected.Set(empty)
	stepSt.customOn.Set(false)
	stepSt.numberVal.Set(nil)
	stepSt.skipped.Set(true)
	st.focusTarget.Set("")
	stepSt.draft.selected = empty
	stepSt.draft.customOn = false
	stepSt.draft.numberVal = nil
	stepSt.draft.skipped = true
}

func (st *askCardState) stepReady(stepIdx int) bool {
	_, ok := st.steps[stepIdx].getAnswer()
	return ok
}

func (st *askCardState) allStepsReady() bool {
	for i := range st.steps {
		if !st.stepReady(i) {
			return false
		}
	}
	return len(st.steps) > 0
}

func (st *askCardState) firstUnansweredStep() int {
	for i, stepSt := range st.steps {
		if _, ok := stepSt.peekAnswer(); !ok {
			return i
		}
	}
	return -1
}

func (st *askCardState) buildReply() (workflow.AskUserReply, bool) {
	answers := make([]workflow.AskAnswer, len(st.steps))
	for i, stepSt := range st.steps {
		ans, ok := stepSt.peekAnswer()
		if !ok {
			return workflow.AskUserReply{}, false
		}
		answers[i] = ans
	}
	return workflow.AskUserReply{
		Outcome: workflow.AskOutcomeAnswered,
		Answers: answers,
	}, len(answers) > 0
}

func askNumberBounds(q workflow.AskQuestion) (minV, maxV, stepV float64) {
	minV, maxV, stepV = -1e12, 1e12, 1
	if q.Min != nil {
		minV = *q.Min
	}
	if q.Max != nil {
		maxV = *q.Max
	}
	if q.Step != nil && *q.Step > 0 {
		stepV = *q.Step
	}
	return minV, maxV, stepV
}

func defaultAskNumber(q workflow.AskQuestion) float64 {
	minV, maxV, _ := askNumberBounds(q)
	if 0 >= minV && 0 <= maxV {
		return 0
	}
	if q.Min != nil {
		return minV
	}
	return maxV
}

func (a *view) buildAskHeader(
	cp *pane.ChatPane,
	reqID string,
	st *askCardState,
	readSrc func() string,
	readExtra func() int,
	expiryReader ui.Reader[string],
	disabled bool,
	declineAll func(),
	pal ui.Reader[theme.Palette],
) {
	c := ui.Current()
	readMsgs := func() locales.Messages { return locales.In(c.Locale()) }
	metaStyle := approvalCardMetaStyle(pal)

	ui.Column().Key(paneScopedKey(cp, "ask-head-wrap-"+reqID)).Style(
		s.Width(s.Fill), s.Padding(13, 12, 6, 16), s.Gap(6),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
			ui.Box().Style(s.Padding(3, 0, 0, 0), s.NoShrink(true)).Children(func() {
				ui.Icon(icons.CircleHelp).Style(s.Width(14), s.Height(14), s.TextColor(palIcon(pal)))
			})
			ui.Text(func() string {
				if headline := strings.TrimSpace(st.current().question.Question); headline != "" {
					return headline
				}
				return readMsgs().AskUserCardTitle()
			}).Key(paneScopedKey(cp, "ask-head-"+reqID)).Style(
				s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium), s.LineHeight(1.45),
				s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0),
			)
			ui.Row().Style(s.NoShrink(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				if readSrc != nil {
					ui.Show(func() bool { return strings.TrimSpace(readSrc()) != "" }, func() {
						buildApprovalSourceBadge(paneScopedKey(cp, "approval-src-"+reqID), readSrc)
					})
				}
				a.renderQueuedMoreMeta(paneScopedKey(cp, "ask-more-"+reqID), readExtra, pal)
				renderExpiryMetaText(expiryReader, metaStyle)
				if st.isWizard() {
					ui.Show(func() bool { return st.current().skipped.Get() }, func() {
						buildAskMetaPill(func() string { return readMsgs().AskUserStepSkippedBadge() }, pal)
					})
					ui.Text(func() string {
						return readMsgs().AskUserStepProgress(st.step.Get()+1, len(st.steps))
					}).Style(
						s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightRegular), s.FontFeatures("tnum"),
						s.TextColor(palFaint(pal)), s.SingleLine(true), s.NoShrink(true),
					)
				}
				dismissFn := func() string { return readMsgs().AskUserDismissButton() }
				action.IconButton(action.IconSpec{
					Key:      paneScopedKey(cp, "ask-decline-"+reqID),
					Icon:     icons.Close,
					Label:    dismissFn,
					Tooltip:  dismissFn,
					Size:     22,
					IconSize: 13,
					Disabled: func() bool { return disabled },
					OnClick:  declineAll,
				})
			})
		})
		if st.isWizard() {
			a.buildAskWizardStepTabs(cp, reqID, st, pal)
		} else if st.byFn != nil {
			ui.Show(func() bool { return strings.TrimSpace(st.byFn()) != "" }, func() {
				ui.Text(func() string {
					return readMsgs().AskUserTimeoutAutoBy(strings.TrimSpace(st.byFn()))
				}).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.35), s.TextColor(palFaint(pal)))
			})
		}
	})
}

// buildAskWizardStepTabs 仅在多题向导下渲染轻量可点击步骤页签，支持展示题头与按题号直跳。
func (a *view) buildAskWizardStepTabs(cp *pane.ChatPane, reqID string, st *askCardState, pal ui.Reader[theme.Palette]) {
	c := ui.Current()
	readMsgs := func() locales.Messages { return locales.In(c.Locale()) }
	ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center), s.Wrap(true)).Children(func() {
		for idx, stepSt := range st.steps {
			i := idx
			step := stepSt
			header := strings.TrimSpace(step.question.Header)
			displayText := header
			if displayText == "" {
				displayText = fmt.Sprintf("%d", i+1)
			}
			activeMemo := ui.NewMemo(func() bool { return st.step.Get() == i })
			readyMemo := ui.NewMemo(func() bool { return !step.skipped.Get() && st.stepReady(i) })
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:        paneScopedKey(cp, fmt.Sprintf("ask-step-tab-%s-%d", reqID, i)),
				Label:      func() string { return readMsgs().AskUserStepLabel(i + 1) },
				Tone:       primitive.ToneBare,
				Radius:     primitive.RadiusSM,
				Height:     22,
				Padding:    s.Padding(0, 7),
				Gap:        4,
				ShrinkZero: true,
				Active:     activeMemo.Get,
				ExtraStyle: []s.Attr{
					s.Dynamic(func() s.Attr {
						cur := pal.Get()
						d := cur.DarkMix
						if activeMemo.Get() {
							return s.Of(
								s.Background(cur.Ink.Alpha(theme.Lerp(0.08, 0.14, d))),
								theme.HoverAttr(cur.Animating),
							)
						}
						return s.Of(
							s.Background(s.Transparent),
							s.Hover(s.Background(cur.Ink.Alpha(theme.Lerp(0.04, 0.08, d)))),
							theme.HoverAttr(cur.Animating),
						)
					}),
				},
				OnClick: func() { st.goToStep(i) },
				Children: func(_ primitive.InteractiveState) {
					ui.Show(readyMemo.Get, func() {
						ui.Icon(icons.Check).Style(s.Width(11), s.Height(11), s.TextColor(palAccent(pal)), s.NoShrink(true))
					})
					ui.Text(displayText).Style(
						s.FontSize(theme.FontCaption), s.SingleLine(true),
						s.Dynamic(func() s.Attr {
							cur := pal.Get()
							if activeMemo.Get() {
								return s.Of(s.FontWeight(theme.WeightMedium), s.TextColor(cur.Ink))
							}
							return s.Of(s.FontWeight(theme.WeightRegular), s.TextColor(cur.InkFaint))
						}),
					)
				},
			})
		}
	})
}

func (a *view) registerAskCardShortcuts(
	st *askCardState,
	submitAll func(),
	primaryAction func(),
	skipAction func(),
	declineAction func(),
) {
	ui.DynamicOn(st.step.Get, func(stepIdx int) {
		if stepIdx < 0 || stepIdx >= len(st.steps) {
			return
		}
		stepSt := st.steps[stepIdx]
		q := stepSt.question
		instantChoice := st.isInstantSingleChoice(stepSt)
		if q.EffectiveKind() == workflow.AskKindChoice {
			digitKeys := []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9}
			letterKeys := []ui.Key{ui.KeyA, ui.KeyB, ui.KeyC, ui.KeyD, ui.KeyE, ui.KeyF, ui.KeyG, ui.KeyH, ui.KeyI}
			maxSlot := len(q.Options)
			if q.AllowCustomInput && maxSlot < len(digitKeys) {
				maxSlot++
			}
			triggerSlot := func(i int) {
				if i < len(q.Options) {
					stepSt.keyPress.press(i, a.app.ReduceMotion())
					st.toggleOption(stepIdx, i)
					if instantChoice {
						submitAll()
					}
				} else if q.AllowCustomInput && i == len(q.Options) {
					stepSt.keyPress.press(len(q.Options), a.app.ReduceMotion())
					st.selectCustom(stepIdx, false)
				}
			}
			for idx := range min(maxSlot, len(digitKeys)) {
				i := idx
				ui.Shortcut(0, digitKeys[i], func() { triggerSlot(i) })
				ui.Shortcut(0, letterKeys[i], func() { triggerSlot(i) })
			}
			if q.AllowCustomInput {
				ui.Shortcut(0, ui.Key0, func() {
					stepSt.keyPress.press(len(q.Options), a.app.ReduceMotion())
					st.selectCustom(stepIdx, false)
				})
			}
		}
		if st.isWizard() {
			ui.Shortcut(0, ui.KeyLeft, func() {
				if cur := st.step.Peek(); cur > 0 {
					st.goToStep(cur - 1)
				}
			})
			ui.Shortcut(0, ui.KeyRight, func() {
				if cur := st.step.Peek(); cur < len(st.steps)-1 {
					st.goToStep(cur + 1)
				}
			})
			ui.Shortcut(0, ui.KeyTab, func() {
				st.goToStep((st.step.Peek() + 1) % len(st.steps))
			})
			ui.Shortcut(ui.Shift, ui.KeyTab, func() {
				st.goToStep((st.step.Peek() + len(st.steps) - 1) % len(st.steps))
			})
		}
		ui.Shortcut(0, ui.KeyEscape, func() {
			if q.AllowSkip {
				skipAction()
			} else {
				declineAction()
			}
		})
		ui.Shortcut(0, ui.KeyEnter, primaryAction)
	})
}
