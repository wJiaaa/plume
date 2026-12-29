// offer_card.go 渲染 480px 左对齐两段式静默内联另开会话询问卡（BuildOffer），
// 直连统一审批队列（HostManagedMotion、ExtraCount、ExpiresAt）、kit/modelpicker 与 OfferCoordinator 排他防重。
package spawncards

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/collabdata"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

const offerCardMaxWidth float32 = 480

type offerViewState struct {
	offerSig       *ui.Signal[collabdata.OfferView]
	useWorktreeSig *ui.Signal[bool]
	modelSig       *ui.Signal[string]
	effortSig      *ui.Signal[string]
	busySig        *ui.Signal[bool]
	settledSig     *ui.Signal[bool]
	expiredSig     *ui.Signal[bool]
	errSig         *ui.Signal[string]
	expiresAtSig   *ui.Signal[time.Time]
	wtDirty        bool
	modelDirty     bool
	effortDirty    bool
	claimID        uint64
	disposed       bool
}

type offerRenderSpec struct {
	key               string
	sessionID         string
	hostManagedMotion bool
	extraCount        func() int
	titleFn           func() string
	useWorktreeSig    *ui.Signal[bool]
	worktreeAllowed   func() bool
	modelSig          *ui.Signal[string]
	effortSig         *ui.Signal[string]
	expiredSig        *ui.Signal[bool]
	errSig            *ui.Signal[string]
	expiryMemo        *ui.Memo[string]
	disabledFn        func() bool
	reducedFn         func() bool
	host              Host
	onWorktreeToggle  func(bool)
	onModelChoose     func(string)
	onEffortChoose    func(string)
	onDecision        func(action collabdata.SpawnOfferAction)
}

// BuildOffer 渲染另开会话询问卡（request_card 槽位），直调 Host 回调并在 OfferCoordinator 上登记排他认领。
func BuildOffer(spec OfferCardSpec, host Host) {
	r := theme.Reader()
	uiCtx := ui.Current()
	reducedFn := theme.ReducedOf(r)

	initOffer := resolveInitialOffer(spec, host)
	initExpires := resolveOfferExpiry(spec.ExpiresAt, initOffer.ExpiresAt)
	initExpired := collabdata.IsTimestampExpired(uiNow(uiCtx), initExpires)
	initSettled := !initOffer.IsPending() || spec.Coordinator.IsSettled(initOffer.SessionID, initOffer.ID())
	initWT := initOffer.UseWorktree && initOffer.WorktreeAllowed()

	st := &offerViewState{
		offerSig:       ui.NewSignal(initOffer),
		useWorktreeSig: ui.NewSignal(initWT),
		modelSig:       ui.NewSignal(strings.TrimSpace(initOffer.Model)),
		effortSig:      ui.NewSignal(modelpicker.NormalizeThinkingEffort(initOffer.ThinkingEffort)),
		busySig:        ui.NewSignal(false),
		settledSig:     ui.NewSignal(initSettled),
		expiredSig:     ui.NewSignal(initExpired),
		errSig:         ui.NewSignal(strings.TrimSpace(initOffer.ErrorText)),
		expiresAtSig:   ui.NewSignal(initExpires),
	}

	if !spec.SkipCoordinatorClaim && !initSettled && !initExpired && initOffer.ID() != "" {
		st.claimID = spec.Coordinator.RegisterClaim(spec.WindowID, spec.PaneID, initOffer.SessionID, initOffer.ID())
		spec.Coordinator.scheduleNotify(uiCtx)
	}

	unsubCoord := spec.Coordinator.Subscribe(func() {
		if st.disposed {
			return
		}
		cur := st.offerSig.Peek()
		if cur.ID() != "" && spec.Coordinator.IsSettled(cur.SessionID, cur.ID()) {
			st.settledSig.Set(true)
		}
	})

	var unsubHost func()
	if host.Subscribe != nil {
		unsubHost = host.Subscribe(func() {
			if st.disposed {
				return
			}
			syncOfferFromHost(spec, host, uiCtx, st)
		})
	}

	ui.OnCleanup(func() {
		st.disposed = true
		if unsubHost != nil {
			unsubHost()
		}
		unsubCoord()
		spec.Coordinator.ReleaseClaim(st.claimID, uiCtx)
		st.claimID = 0
	})

	onOfferExpired := func() {
		if st.disposed {
			return
		}
		cur := st.offerSig.Peek()
		spec.Coordinator.MarkSettled(cmp.Or(cur.SessionID, spec.SessionID), cur.ID())
		spec.Coordinator.ReleaseClaim(st.claimID, uiCtx)
		st.claimID = 0
	}
	expiryMemo := mountOfferExpiryMemo(st.expiresAtSig, st.expiredSig, &st.disposed, onOfferExpired)

	panePfx := ""
	if pid := strings.TrimSpace(spec.PaneID); pid != "" {
		panePfx = pid + "-"
	}
	barKey := "spawn-offer-bar-" + panePfx + cmp.Or(initOffer.ID(), strings.TrimSpace(spec.RequestID), "offer")

	controlsDisabled := func() bool {
		return st.busySig.Get() || st.settledSig.Get() || st.expiredSig.Get()
	}

	submitDecision := func(act collabdata.SpawnOfferAction) {
		submitOfferDecision(spec, host, uiCtx, st, act)
	}

	renderCard := func() {
		renderOfferCard(r, makeOfferRenderSpec(spec, host, st, barKey, expiryMemo, controlsDisabled, reducedFn, submitDecision))
	}

	if spec.HostManagedMotion {
		renderCard()
		return
	}
	ui.Show(func() bool { return !st.settledSig.Get() }, renderCard)
}

func submitOfferDecision(spec OfferCardSpec, host Host, uiCtx *ui.Context, st *offerViewState, act collabdata.SpawnOfferAction) {
	if st.disposed || st.busySig.Peek() || st.settledSig.Peek() || st.expiredSig.Peek() || host.ResolveOffer == nil {
		return
	}
	cur := st.offerSig.Peek()
	oid := cmp.Or(cur.ID(), strings.TrimSpace(spec.RequestID))
	sid := cmp.Or(cur.SessionID, strings.TrimSpace(spec.SessionID))
	if oid == "" {
		return
	}
	st.busySig.Set(true)
	st.errSig.Set("")
	// 先通知外部委托槽锁定忙碌态，再抢占 Coordinator.BeginDecision，防止异步提交期间被误判为「他处忙碌」而瞬时卸载。
	if spec.OnBusyChange != nil {
		spec.OnBusyChange(true)
	}
	if !spec.Coordinator.BeginDecision(sid, oid) {
		st.busySig.Set(false)
		if spec.OnBusyChange != nil {
			spec.OnBusyChange(false)
		}
		if spec.Coordinator.IsSettled(sid, oid) {
			st.settledSig.Set(true)
		}
		return
	}
	dec := collabdata.SpawnOfferDecision{Action: act}
	if act == collabdata.SpawnOfferAccept {
		wt := st.useWorktreeSig.Peek() && cur.WorktreeAllowed()
		dec.UseWorktree = &wt
		dec.Model = strings.TrimSpace(st.modelSig.Peek())
		dec.HasModelSet = true
		dec.ThinkingEffort = modelpicker.NormalizeThinkingEffort(st.effortSig.Peek())
		dec.HasEffortSet = true
	}
	host.ResolveOffer(sid, oid, dec, func(err error) {
		if err != nil {
			spec.Coordinator.FinishDecision(sid, oid, false)
			if spec.OnBusyChange != nil {
				spec.OnBusyChange(false)
			}
			if !st.disposed {
				st.busySig.Set(false)
				st.errSig.Set(err.Error())
			}
			return
		}
		spec.Coordinator.FinishDecision(sid, oid, true)
		spec.Coordinator.ReleaseClaim(st.claimID, uiCtx)
		st.claimID = 0
		if spec.OnBusyChange != nil {
			spec.OnBusyChange(false)
		}
		if !st.disposed {
			st.busySig.Set(false)
			st.settledSig.Set(true)
		}
	})
}

func makeOfferRenderSpec(
	spec OfferCardSpec,
	host Host,
	st *offerViewState,
	barKey string,
	expiryMemo *ui.Memo[string],
	disabledFn, reducedFn func() bool,
	onDecision func(collabdata.SpawnOfferAction),
) offerRenderSpec {
	return offerRenderSpec{
		key:               barKey,
		sessionID:         cmp.Or(st.offerSig.Peek().SessionID, strings.TrimSpace(spec.SessionID)),
		hostManagedMotion: spec.HostManagedMotion,
		extraCount:        spec.ExtraCount,
		titleFn:           func() string { return strings.TrimSpace(st.offerSig.Get().Title) },
		useWorktreeSig:    st.useWorktreeSig,
		worktreeAllowed:   func() bool { return st.offerSig.Get().WorktreeAllowed() },
		modelSig:          st.modelSig,
		effortSig:         st.effortSig,
		expiredSig:        st.expiredSig,
		errSig:            st.errSig,
		expiryMemo:        expiryMemo,
		disabledFn:        disabledFn,
		reducedFn:         reducedFn,
		host:              host,
		onWorktreeToggle: func(next bool) {
			if st.disposed || st.busySig.Peek() || st.settledSig.Peek() || st.expiredSig.Peek() {
				return
			}
			st.wtDirty = true
			st.useWorktreeSig.Set(next)
		},
		onModelChoose: func(chosen string) {
			if st.disposed || st.busySig.Peek() || st.settledSig.Peek() || st.expiredSig.Peek() {
				return
			}
			next := strings.TrimSpace(chosen)
			st.modelDirty = true
			st.modelSig.Set(next)
			info := resolveThinkingInfo(host, cmp.Or(st.offerSig.Peek().SessionID, spec.SessionID), next)
			if clamped, changed := modelpicker.ClampThinkingEffort(st.effortSig.Peek(), info); changed {
				st.effortDirty = true
				st.effortSig.Set(clamped)
			}
		},
		onEffortChoose: func(_ string) {
			if st.disposed || st.busySig.Peek() || st.settledSig.Peek() || st.expiredSig.Peek() {
				return
			}
			st.effortDirty = true
		},
		onDecision: onDecision,
	}
}

func resolveInitialOffer(spec OfferCardSpec, host Host) collabdata.OfferView {
	out := spec.Offer
	if out.ID() == "" {
		if parsed, ok := decodeOfferPayload(spec.Payload); ok {
			out = parsed
		}
	}
	sid := cmp.Or(strings.TrimSpace(out.SessionID), strings.TrimSpace(spec.SessionID))
	if host.PendingOffer != nil && sid != "" {
		if live, ok := host.PendingOffer(sid); ok {
			if out.ID() == "" || live.ID() == out.ID() {
				out = live
			}
		}
	}
	out.OfferID = cmp.Or(strings.TrimSpace(out.OfferID), strings.TrimSpace(spec.RequestID))
	out.ProposalID = cmp.Or(strings.TrimSpace(out.ProposalID), out.OfferID)
	out.SessionID = cmp.Or(strings.TrimSpace(out.SessionID), sid)
	out.Title = cmp.Or(strings.TrimSpace(out.Title), strings.TrimSpace(spec.Title), strings.TrimSpace(spec.Summary))
	if out.Status == "" {
		out.Status = collabdata.ProposalPending
	}
	return out
}

func syncOfferFromHost(spec OfferCardSpec, host Host, uiCtx *ui.Context, st *offerViewState) {
	if host.PendingOffer == nil {
		return
	}
	cur := st.offerSig.Peek()
	sid := cmp.Or(cur.SessionID, strings.TrimSpace(spec.SessionID))
	live, ok := host.PendingOffer(sid)
	if !ok || (cur.ID() != "" && live.ID() != "" && live.ID() != cur.ID()) || !live.IsPending() {
		st.busySig.Set(false)
		st.settledSig.Set(true)
		spec.Coordinator.MarkSettled(sid, cur.ID())
		spec.Coordinator.ReleaseClaim(st.claimID, uiCtx)
		st.claimID = 0
		return
	}
	if !cur.Equal(live) {
		st.offerSig.Set(live)
		if !live.WorktreeAllowed() {
			st.useWorktreeSig.Set(false)
		} else if !st.wtDirty {
			st.useWorktreeSig.Set(live.UseWorktree)
		}
		if !st.modelDirty && strings.TrimSpace(live.Model) != "" {
			st.modelSig.Set(strings.TrimSpace(live.Model))
		}
		if !st.effortDirty && strings.TrimSpace(live.ThinkingEffort) != "" {
			st.effortSig.Set(modelpicker.NormalizeThinkingEffort(live.ThinkingEffort))
		}
		if live.ExpiresAt > 0 {
			exp := time.UnixMilli(live.ExpiresAt)
			st.expiresAtSig.Set(exp)
			if collabdata.IsTimestampExpired(uiNow(uiCtx), exp) {
				st.expiredSig.Set(true)
			}
		}
	}
}

func renderOfferCard(r ui.Reader[theme.Palette], spec offerRenderSpec) {
	card := ui.Column().Key(spec.key).Style(
		s.Width(s.Fill),
		s.MaxWidth(offerCardMaxWidth),
		s.AlignSelf(s.Start),
		s.BorderWidth(1),
		s.Overflow(s.Clip),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RCard),
				s.Background(cur.Card),
				s.BorderColor(cur.Line),
			)
		}),
	).Role(ui.RoleDialog).Label(locales.SpawnOfferHeadline)

	if !spec.hostManagedMotion {
		theme.ApplyMotion(card, floatCardTransition(ui.Untrack(spec.reducedFn)))
	}

	card.Children(func() {
		buildOfferCardHeader(r, spec)

		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(theme.Space12, theme.Space16, 14, theme.Space16),
			s.Gap(theme.Space10),
		).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
				ui.Show(func() bool { return spec.titleFn != nil && spec.titleFn() != "" }, func() {
					ui.Text(spec.titleFn).Style(
						s.FontSize(theme.FontBody), s.LineHeight(1.48), s.TextColor(s.Palette.Text),
					)
				})
				buildOfferConfigRow(r, spec)
			})

			ui.Show(func() bool { return spec.errSig != nil && spec.errSig.Get() != "" }, func() {
				ui.Text(spec.errSig.Get).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.Danger),
				)
			})

			buildOfferDecisionBar(r, spec)
		})
	})
}

func buildOfferCardHeader(r ui.Reader[theme.Palette], spec offerRenderSpec) {
	faintCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	metaAttr := s.Of(
		s.FontSize(theme.FontLabel),
		s.TextColor(faintCol),
		s.FontFeatures("tnum"),
		s.SingleLine(true),
		s.NoShrink(true),
	)

	ui.Row().Key(spec.key+"-head").Style(
		s.Width(s.Fill),
		s.NoShrink(true),
		s.Padding(11, theme.Space16),
		s.Gap(theme.Space8),
		s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Background(cur.Ink.Alpha(theme.Lerp(0.032, 0.04, cur.DarkMix))),
				s.BorderColor(cur.LineSoft),
			)
		}),
	).Children(func() {
		ui.Text(locales.SpawnOfferHeadline).Style(
			s.FontSize(theme.FontTitle),
			s.FontWeight(theme.WeightMedium),
			s.LineHeight(1.38),
			s.TextColor(s.Palette.Text),
			s.MaxLines(2),
			s.Grow(1),
			s.MinWidth(0),
		)
		ui.Show(func() bool { return spec.expiredSig != nil && spec.expiredSig.Get() }, func() {
			ui.Text(locales.SpawnCardExpired).Style(metaAttr)
		})
		ui.Show(func() bool {
			if spec.expiredSig != nil && spec.expiredSig.Get() {
				return false
			}
			return spec.expiryMemo != nil && spec.expiryMemo.Get() != ""
		}, func() {
			ui.Text(func() string { return spec.expiryMemo.Get() }).Style(metaAttr)
		})
		ui.Show(func() bool { return spec.extraCount != nil && spec.extraCount() > 0 }, func() {
			ui.Text(func() string { return fmt.Sprintf("+%d", spec.extraCount()) }).Style(metaAttr)
		})
	})
}

func buildOfferConfigRow(r ui.Reader[theme.Palette], spec offerRenderSpec) {
	hasModel := spec.host.Models != nil && spec.modelSig != nil
	hasWorktree := func() bool {
		return spec.useWorktreeSig != nil && (spec.worktreeAllowed == nil || spec.worktreeAllowed())
	}
	ui.Show(func() bool { return hasModel || hasWorktree() }, func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Gap(theme.Space6),
			s.Wrap(true),
		).Children(func() {
			if hasModel {
				ui.Box().Style(
					s.Overflow(s.Clip),
					s.NoShrink(true),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(
							s.Radius(cur.RBtn),
							s.Background(cur.Ink.Alpha(theme.Lerp(0.04, 0.06, cur.DarkMix))),
						)
					}),
				).Children(func() {
					buildSpawnModelPicker(
						r, spec.host, spec.key+"-model", spec.sessionID,
						spec.modelSig, spec.effortSig, spec.disabledFn, true,
						spec.onModelChoose, spec.onEffortChoose,
					)
				})
			}
			ui.Show(hasWorktree, func() {
				buildWorktreeToggle(r, spec.key+"-wt", spec.useWorktreeSig.Get, spec.disabledFn, spec.onWorktreeToggle)
			})
		})
	})
}
