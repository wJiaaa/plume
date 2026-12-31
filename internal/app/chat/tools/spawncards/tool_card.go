// tool_card.go 渲染 spawn_session 与 hand_off_to_session 原生对话流工具卡片（BuildToolCard），
// 直接使用 collabdata.ExtractStreamedPreview、collabdata.SpawnProposalView 与 kit/modelpicker。
package spawncards

import (
	"cmp"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type spawnCardViewState struct {
	callID         string
	viewSessionID  string
	detSig         *ui.Signal[collabdata.SpawnProposalView]
	statusSig      *ui.Signal[collabdata.ProposalStatus]
	streamingSig   *ui.Signal[bool]
	useWorktreeSig *ui.Signal[bool]
	modelSig       *ui.Signal[string]
	effortSig      *ui.Signal[string]
	busySig        *ui.Signal[bool]
	busyApproveSig *ui.Signal[bool]
	errSig         *ui.Signal[string]
	openErrSig     *ui.Signal[string]
	wtDirty        bool
	modelDirty     bool
	effortDirty    bool
	disposed       bool
}

func (st *spawnCardViewState) proposalID() string {
	return cmp.Or(strings.TrimSpace(st.detSig.Peek().ProposalID), st.callID)
}

func (st *spawnCardViewState) originOrViewSession() string {
	return cmp.Or(strings.TrimSpace(st.detSig.Peek().OriginSessionID), st.viewSessionID)
}

// BuildToolCard 渲染 spawn_session 与 hand_off_to_session 原生对话流工具卡片。
func BuildToolCard(spec ToolCardSpec, host Host) {
	r := theme.Reader()
	panePfx := ""
	if pid := strings.TrimSpace(spec.PaneID); pid != "" {
		panePfx = pid + "-"
	}
	baseID := cmp.Or(strings.TrimSpace(spec.CallID), "card")
	sid := strings.TrimSpace(spec.SessionID)
	if canonicalToolName(spec.ToolName) == ToolHandOffToSession {
		buildHandOffToolCard(r, spec, host, "handoff-card-"+panePfx+sid+"-"+baseID)
		return
	}
	buildSpawnToolCard(r, spec, host, "spawn-card-"+panePfx+sid+"-"+baseID)
}

func buildSpawnToolCard(r ui.Reader[theme.Palette], spec ToolCardSpec, host Host, cardKey string) {
	if spec.Done && spec.IsError {
		title := collabdata.ExtractStreamedPreview(spec.Input, spec.Partial).Title
		buildToolErrorRow(r, cardKey, locales.ToolVerbSpawnSession, title, cmp.Or(strings.TrimSpace(spec.Result), strings.TrimSpace(spec.Summary)))
		return
	}

	uiCtx := ui.Current()
	initDet := hydrateInitialProposal(spec, host, false)
	initStreaming := !spec.Done || spec.Pending
	initStatus := initDet.EffectiveStatus(spec.SessionID, wallTimeFor(uiCtx))

	st := &spawnCardViewState{
		callID:         strings.TrimSpace(spec.CallID),
		viewSessionID:  strings.TrimSpace(spec.SessionID),
		detSig:         ui.NewSignal(initDet),
		statusSig:      ui.NewSignal(initStatus),
		streamingSig:   ui.NewSignal(initStreaming),
		useWorktreeSig: ui.NewSignal(initDet.UseWorktree && initDet.WorktreeAllowed()),
		modelSig:       ui.NewSignal(strings.TrimSpace(initDet.Model)),
		effortSig:      ui.NewSignal(modelpicker.NormalizeThinkingEffort(initDet.ThinkingEffort)),
		busySig:        ui.NewSignal(false),
		busyApproveSig: ui.NewSignal(false),
		errSig:         ui.NewSignal(strings.TrimSpace(initDet.ErrorText)),
		openErrSig:     ui.NewSignal(""),
	}

	var unsub func()
	if host.Subscribe != nil && host.ProposalView != nil {
		unsub = host.Subscribe(func() {
			if st.disposed {
				return
			}
			syncProposalFromHost(host, uiCtx, st)
		})
	}
	ui.OnCleanup(func() {
		st.disposed = true
		if unsub != nil {
			unsub()
		}
	})

	type phaseKey struct {
		streaming bool
		status    collabdata.ProposalStatus
		startedID string
		title     string
		running   bool
		failed    bool
	}

	ui.DynamicOn(func() phaseKey {
		det := st.detSig.Get()
		status := st.statusSig.Get()
		running, failed := inspectStartedStatus(det.StartedStatus)
		keyTitle := ""
		if status != collabdata.ProposalPending {
			keyTitle = strings.TrimSpace(det.Title)
		}
		return phaseKey{
			streaming: st.streamingSig.Get(),
			status:    status,
			startedID: strings.TrimSpace(det.StartedSessionID),
			title:     keyTitle,
			running:   running,
			failed:    failed,
		}
	}, func(pk phaseKey) {
		if pk.streaming {
			title := cmp.Or(collabdata.ExtractStreamedPreview(spec.Input, spec.Partial).Title, pk.title)
			buildFlowRow(r, spawnFlowRowSpec{
				key:     cardKey + "-writing",
				verb:    locales.ToolVerbSpawnSession,
				summary: title,
				running: true,
			})
			return
		}
		det := st.detSig.Peek()
		title := strings.TrimSpace(det.Title)
		switch pk.status {
		case collabdata.ProposalStarted:
			buildStartedSpawnRow(
				r, host, cardKey, locales.ToolVerbSpawnSession, title,
				det.StartedSessionID, pk.running, pk.failed, st.openErrSig, &st.disposed,
			)
		case collabdata.ProposalOfferWaiting:
			buildFlowRow(r, spawnFlowRowSpec{key: cardKey + "-noted", verb: locales.SpawnOfferOffered, summary: title, trailing: locales.SpawnOfferChoiceWaiting})
		case collabdata.ProposalOfferAccepted:
			buildFlowRow(r, spawnFlowRowSpec{key: cardKey + "-noted", verb: locales.SpawnOfferOffered, summary: title, trailing: locales.SpawnOfferChoiceNew})
		case collabdata.ProposalOfferDeclined:
			buildFlowRow(r, spawnFlowRowSpec{key: cardKey + "-noted", verb: locales.SpawnOfferOffered, summary: title, trailing: locales.SpawnOfferChoiceHere})
		case collabdata.ProposalInherited:
			buildFlowRow(r, spawnFlowRowSpec{key: cardKey + "-noted", verb: locales.SpawnCardNoted, summary: title, trailing: locales.SpawnCardInherited})
		case collabdata.ProposalWithdrawn:
			buildFlowRow(r, spawnFlowRowSpec{key: cardKey + "-noted", verb: locales.SpawnCardNoted, summary: title, trailing: locales.SpawnCardWithdrawn})
		case collabdata.ProposalDismissed:
			buildFlowRow(r, spawnFlowRowSpec{key: cardKey + "-noted", verb: locales.SpawnCardNoted, summary: title, trailing: locales.SpawnCardDismissed})
		case collabdata.ProposalExpired:
			buildFlowRow(r, spawnFlowRowSpec{key: cardKey + "-noted", verb: locales.SpawnCardNoted, summary: title, trailing: locales.SpawnCardExpired})
		default:
			buildPendingSpawnCard(r, host, st, cardKey)
		}
	})
}

func buildPendingSpawnCard(r ui.Reader[theme.Palette], host Host, st *spawnCardViewState, cardKey string) {
	ui.Box().Key(cardKey).Style(
		s.Width(s.Fill), s.MaxWidth(420), s.AlignSelf(s.Start), s.BorderWidth(1), s.Padding(12, 14),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.Line))
		}),
	).Children(func() {
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Padding(0, 24, 0, 0), s.Align(s.Start), s.Gap(theme.Space6)).Children(func() {
				ui.Icon(icons.SquarePen).Style(s.Width(14), s.Height(14), s.Margin(3, 0, 0, 0), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
				ui.Text(func() string {
					if t := strings.TrimSpace(st.detSig.Get().Title); t != "" {
						return t
					}
					return locales.ToolVerbSpawnSession()
				}).Style(
					s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
					s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0),
				)
			})

			ui.Show(func() bool { return strings.TrimSpace(st.detSig.Get().Summary) != "" }, func() {
				ui.Text(func() string { return strings.TrimSpace(st.detSig.Get().Summary) }).Style(
					s.Margin(theme.Space2, 0, 0, 0), s.FontSize(theme.FontCaption), s.LineHeight(1.45),
					s.TextColor(s.Palette.TextMuted), s.MaxLines(3),
				)
			})

			ui.Show(func() bool { return st.errSig.Get() != "" }, func() {
				ui.Text(st.errSig.Get).Style(
					s.Margin(theme.Space4, 0, 0, 0), s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Danger),
				)
			})

			ui.Row().Style(s.Width(s.Fill), s.Margin(theme.Space10, 0, 0, 0), s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
				buildPendingModelControl(r, host, st, cardKey)

				ui.Show(func() bool { return st.detSig.Get().WorktreeAllowed() }, func() {
					buildWorktreeToggle(r, cardKey+"-wt", st.useWorktreeSig.Get, st.busySig.Get, func(next bool) {
						if st.disposed || st.busySig.Peek() || st.statusSig.Peek() != collabdata.ProposalPending {
							return
						}
						st.wtDirty = true
						st.useWorktreeSig.Set(next)
						wt := next
						sendProposalOptions(host, st, collabdata.SpawnProposalUpdate{UseWorktree: &wt})
					})
				})

				ui.Spacer()

				buildSpawnActionBtn(r, spawnBtnSpec{
					key: cardKey + "-start",
					label: func() string {
						if st.busySig.Get() && st.busyApproveSig.Get() {
							return locales.SpawnCardStarting()
						}
						if st.errSig.Get() != "" {
							return locales.CommonRetry()
						}
						return locales.SpawnCardStart()
					},
					tooltip:  locales.SpawnCardStartTip,
					height:   theme.HeightMD,
					fontSize: theme.FontControl,
					primary:  true,
					disabled: func() bool {
						return st.busySig.Get() || st.statusSig.Get() != collabdata.ProposalPending
					},
					onClick: func() { approveProposal(host, st) },
				})
			})
		})

		ui.Box().Style(s.Position(s.Absolute), s.Top(10), s.Right(8)).Children(func() {
			action.IconButton(action.IconSpec{
				Key:        cardKey + "-dismiss",
				Icon:       icons.Close,
				Label:      locales.SpawnCardDismissTip,
				Tooltip:    locales.SpawnCardDismissTip,
				Size:       20,
				IconSize:   12,
				Disabled:   st.busySig.Get,
				ShrinkZero: true,
				OnClick:    func() { dismissProposal(host, st) },
			})
		})
	})
}

func buildPendingModelControl(r ui.Reader[theme.Palette], host Host, st *spawnCardViewState, cardKey string) {
	if host.Models == nil {
		ui.Text(func() string {
			if m := strings.TrimSpace(st.modelSig.Get()); m != "" {
				return m
			}
			return locales.SpawnCardModelDefault()
		}).Style(
			s.FontSize(theme.FontSmall), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
		)
		return
	}
	ui.Box().Style(
		s.Overflow(s.Clip),
		s.Shrink(1),
		s.MinWidth(0),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RBtn),
				s.Background(cur.Ink.Alpha(theme.Lerp(0.04, 0.06, cur.DarkMix))),
			)
		}),
	).Children(func() {
		buildSpawnModelPicker(
			r, host, cardKey+"-model", st.originOrViewSession(),
			st.modelSig, st.effortSig, st.busySig.Get, false,
			func(chosen string) {
				if st.disposed || st.busySig.Peek() || st.statusSig.Peek() != collabdata.ProposalPending {
					return
				}
				next := strings.TrimSpace(chosen)
				st.modelDirty = true
				st.modelSig.Set(next)
				upd := collabdata.SpawnProposalUpdate{Model: strPtr(next)}
				info := resolveThinkingInfo(host, st.originOrViewSession(), next)
				if clamped, changed := modelpicker.ClampThinkingEffort(st.effortSig.Peek(), info); changed {
					st.effortDirty = true
					st.effortSig.Set(clamped)
					upd.ThinkingEffort = strPtr(clamped)
				}
				sendProposalOptions(host, st, upd)
			},
			func(val string) {
				if st.disposed || st.busySig.Peek() || st.statusSig.Peek() != collabdata.ProposalPending {
					return
				}
				st.effortDirty = true
				sendProposalOptions(host, st, collabdata.SpawnProposalUpdate{ThinkingEffort: strPtr(val)})
			},
		)
	})
}

func buildHandOffToolCard(r ui.Reader[theme.Palette], spec ToolCardSpec, host Host, cardKey string) {
	if spec.Done && spec.IsError {
		title := collabdata.ExtractStreamedPreview(spec.Input, spec.Partial).Title
		buildToolErrorRow(r, cardKey, locales.ToolVerbHandOffSession, title, cmp.Or(strings.TrimSpace(spec.Result), strings.TrimSpace(spec.Summary)))
		return
	}

	initDet := hydrateInitialProposal(spec, host, true)
	detSig := ui.NewSignal(initDet)
	streamingSig := ui.NewSignal(!spec.Done || spec.Pending)
	openErrSig := ui.NewSignal("")
	disposed := false

	var unsub func()
	if host.Subscribe != nil && host.ProposalView != nil {
		unsub = host.Subscribe(func() {
			if disposed {
				return
			}
			cur := detSig.Peek()
			pid := cmp.Or(strings.TrimSpace(cur.ProposalID), strings.TrimSpace(spec.CallID))
			if pid == "" {
				return
			}
			live, ok := host.ProposalView(spec.SessionID, pid)
			if !ok {
				return
			}
			merged := mergeProposalView(cur, live)
			if !cur.Equal(merged) {
				detSig.Set(merged)
			}
			streamingSig.Set(false)
		})
	}
	ui.OnCleanup(func() {
		disposed = true
		if unsub != nil {
			unsub()
		}
	})

	type handOffKey struct {
		streaming bool
		title     string
		startedID string
		running   bool
		failed    bool
	}

	ui.DynamicOn(func() handOffKey {
		det := detSig.Get()
		running, failed := inspectStartedStatus(det.StartedStatus)
		return handOffKey{
			streaming: streamingSig.Get(),
			title:     strings.TrimSpace(det.Title),
			startedID: strings.TrimSpace(det.StartedSessionID),
			running:   running,
			failed:    failed,
		}
	}, func(hk handOffKey) {
		if hk.streaming {
			title := cmp.Or(collabdata.ExtractStreamedPreview(spec.Input, spec.Partial).Title, hk.title)
			buildFlowRow(r, spawnFlowRowSpec{
				key:     cardKey + "-writing",
				verb:    locales.ToolVerbHandOffSession,
				summary: title,
				running: true,
			})
			return
		}
		buildStartedSpawnRow(
			r, host, cardKey, locales.ToolVerbHandOffSession, hk.title,
			hk.startedID, hk.running, hk.failed, openErrSig, &disposed,
		)
	})
}

func buildStartedSpawnRow(
	r ui.Reader[theme.Palette],
	host Host,
	cardKey string,
	verbFn func() string,
	title, targetID string,
	running, failed bool,
	openErrSig *ui.Signal[string],
	disposed *bool,
) {
	targetID = strings.TrimSpace(targetID)
	title = strings.TrimSpace(title)
	var trailingFn func() string
	if failed {
		trailingFn = locales.SpawnCardFailed
	}
	labelFn := func() string {
		if failed {
			f := locales.SpawnCardFailed()
			if title != "" {
				return title + " · " + f
			}
			return f
		}
		if title != "" {
			return title
		}
		return verbFn()
	}

	var onClick func()
	if targetID != "" && host.OpenSession != nil {
		onClick = func() {
			if disposed != nil && *disposed {
				return
			}
			openErrSig.Set("")
			if err := host.OpenSession(targetID); err != nil && (disposed == nil || !*disposed) {
				openErrSig.Set(err.Error())
			}
		}
	}

	ui.Column().Style(s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Gap(theme.Space2)).Children(func() {
		buildFlowRow(r, spawnFlowRowSpec{
			key:            cardKey + "-started",
			verb:           verbFn,
			summary:        title,
			trailing:       trailingFn,
			trailingDanger: failed,
			running:        running,
			showChevron:    targetID != "",
			label:          labelFn,
			onClick:        onClick,
		})
		ui.Show(func() bool { return openErrSig.Get() != "" }, func() {
			ui.Text(openErrSig.Get).Style(
				s.FontSize(theme.FontCaption),
				s.TextColor(s.Palette.Danger),
			)
		})
	})
}

func buildToolErrorRow(r ui.Reader[theme.Palette], cardKey string, verbFn func() string, title, errText string) {
	errMsg := strings.TrimSpace(errText)
	trailing := locales.SpawnCardFailed
	if errMsg != "" {
		trailing = func() string { return errMsg }
	}
	buildFlowRow(r, spawnFlowRowSpec{
		key:            cardKey + "-err",
		verb:           verbFn,
		summary:        strings.TrimSpace(title),
		trailing:       trailing,
		trailingDanger: true,
	})
}

func sendProposalOptions(host Host, st *spawnCardViewState, opts collabdata.SpawnProposalUpdate) {
	pid := st.proposalID()
	if host.UpdateProposalOptions == nil || pid == "" {
		return
	}
	host.UpdateProposalOptions(st.originOrViewSession(), pid, opts, func(err error) {
		if err != nil && !st.disposed {
			st.errSig.Set(err.Error())
		}
	})
}

func approveProposal(host Host, st *spawnCardViewState) {
	if st.disposed || st.busySig.Peek() || st.statusSig.Peek() != collabdata.ProposalPending || host.ApproveProposal == nil {
		return
	}
	pid := st.proposalID()
	if pid == "" {
		return
	}
	st.busySig.Set(true)
	st.busyApproveSig.Set(true)
	st.errSig.Set("")
	wt := st.useWorktreeSig.Peek() && st.detSig.Peek().WorktreeAllowed()
	opts := collabdata.SpawnProposalUpdate{
		UseWorktree:    &wt,
		Model:          strPtr(strings.TrimSpace(st.modelSig.Peek())),
		ThinkingEffort: strPtr(modelpicker.NormalizeThinkingEffort(st.effortSig.Peek())),
	}
	host.ApproveProposal(st.originOrViewSession(), pid, opts, func(resp ApproveResult, err error) {
		if st.disposed {
			return
		}
		st.busySig.Set(false)
		st.busyApproveSig.Set(false)
		if err != nil {
			st.errSig.Set(err.Error())
			return
		}
		cur := st.detSig.Peek()
		cur.StartedSessionID = cmp.Or(strings.TrimSpace(resp.SessionID), cur.StartedSessionID)
		cur.WorktreePath = cmp.Or(strings.TrimSpace(resp.WorktreePath), cur.WorktreePath)
		cur.WorktreeBranch = cmp.Or(strings.TrimSpace(resp.WorktreeBranch), cur.WorktreeBranch)
		cur.Status = collabdata.ProposalStarted
		cur.ErrorText = ""
		st.detSig.Set(cur)
		st.statusSig.Set(collabdata.ProposalStarted)
	})
}

func dismissProposal(host Host, st *spawnCardViewState) {
	if st.disposed || st.busySig.Peek() || st.statusSig.Peek() != collabdata.ProposalPending || host.DismissProposal == nil {
		return
	}
	pid := st.proposalID()
	if pid == "" {
		return
	}
	st.busySig.Set(true)
	st.busyApproveSig.Set(false)
	st.errSig.Set("")
	host.DismissProposal(st.originOrViewSession(), pid, func(err error) {
		if st.disposed {
			return
		}
		st.busySig.Set(false)
		if err != nil {
			st.errSig.Set(err.Error())
			return
		}
		cur := st.detSig.Peek()
		cur.Status = collabdata.ProposalDismissed
		cur.ErrorText = ""
		st.detSig.Set(cur)
		st.statusSig.Set(collabdata.ProposalDismissed)
	})
}

func syncProposalFromHost(host Host, uiCtx *ui.Context, st *spawnCardViewState) {
	pid := st.proposalID()
	if pid == "" {
		return
	}
	live, ok := host.ProposalView(st.viewSessionID, pid)
	if !ok {
		return
	}
	cur := st.detSig.Peek()
	merged := mergeProposalView(cur, live)
	nextStatus := merged.EffectiveStatus(st.viewSessionID, wallTimeFor(uiCtx))
	if !cur.Equal(merged) {
		st.detSig.Set(merged)
	}
	st.streamingSig.Set(false)
	st.statusSig.Set(nextStatus)

	if !merged.WorktreeAllowed() {
		st.useWorktreeSig.Set(false)
	} else if !st.wtDirty && nextStatus == collabdata.ProposalPending {
		st.useWorktreeSig.Set(merged.UseWorktree)
	}
	if !st.modelDirty && nextStatus == collabdata.ProposalPending && strings.TrimSpace(live.Model) != "" {
		st.modelSig.Set(strings.TrimSpace(live.Model))
	}
	if !st.effortDirty && nextStatus == collabdata.ProposalPending && strings.TrimSpace(live.ThinkingEffort) != "" {
		st.effortSig.Set(modelpicker.NormalizeThinkingEffort(live.ThinkingEffort))
	}
	if nextStatus != collabdata.ProposalPending {
		st.busySig.Set(false)
		st.busyApproveSig.Set(false)
		st.errSig.Set("")
	} else if !st.busySig.Peek() && strings.TrimSpace(live.ErrorText) != "" {
		st.errSig.Set(strings.TrimSpace(live.ErrorText))
	}
}

func inspectStartedStatus(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "running", "working", "active":
		return true, false
	case "failed", "error":
		return false, true
	default:
		return false, false
	}
}

func wallTimeFor(c *ui.Context) time.Time {
	if c != nil {
		if now := c.Now(); now.Year() >= 2020 {
			return now
		}
	}
	return time.Now()
}
