// composer_view.go 实现 V08（BuildComposer）：主输入框上方另开会话询问卡回退槽位（composer_above / spawn-composer-above），
// 仅消费 composer.updated 的 pending offer 业务状态，复用共用静默内联 OfferCard，并按 v.SessionID 严格隔离且与 V06 排他决策。
package spawnsession

import (
	"encoding/json"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

type composerViewState struct {
	offerSig            *ui.Signal[offerCardPayload]
	coordRevSig         *ui.Signal[uint64]
	busyOfferIDSig      *ui.Signal[string]
	offerUseWorktreeSig *ui.Signal[bool]
	offerModelSig       *ui.Signal[string]
	offerEffortSig      *ui.Signal[string]
	offerExpiresAtSig   *ui.Signal[time.Time]
	offerExpiredSig     *ui.Signal[bool]
	offerErrSig         *ui.Signal[string]
	offerWTDirty        bool
	offerModelDirty     bool
	offerEffortDirty    bool
	disposed            bool
}

// BuildComposer 渲染主输入框上方另开会话询问卡回退槽位（V08：composer_above / spawn-composer-above）。
// 仅在存在未被 V06 接管的 pending offer 时复用静默内联 OfferCard（经 deps.ModelPicker 选模型），
// 不再在输入框上方展示关联/来源会话横幅，并按 v.SessionID 严格隔离且与 V06 保持同请求排他决策。
func BuildComposer(v pluginsurface.View, deps Deps) {
	r := theme.Reader()
	uiCtx := currentUIContext()
	reducedFn := theme.ReducedOf(r)
	st := &composerViewState{
		offerSig:            ui.NewSignal(offerCardPayload{}),
		coordRevSig:         ui.NewSignal[uint64](0),
		busyOfferIDSig:      ui.NewSignal(""),
		offerUseWorktreeSig: ui.NewSignal(false),
		offerModelSig:       ui.NewSignal(""),
		offerEffortSig:      ui.NewSignal(""),
		offerExpiresAtSig:   ui.NewSignal(time.Time{}),
		offerExpiredSig:     ui.NewSignal(false),
		offerErrSig:         ui.NewSignal(""),
	}

	if initPayload, ok := parseComposerPayload(v.InitialContext); ok {
		applyComposerStateInitial(v.SessionID, uiCtx, st, initPayload)
	}

	unsubCoord := offerCoord.subscribe(func() {
		if st.disposed {
			return
		}
		st.coordRevSig.Update(func(n uint64) uint64 { return n + 1 })
	})

	var unsubEvents func()
	if v.Subscribe != nil {
		unsubEvents = v.Subscribe(func(topic string, payload json.RawMessage) {
			if st.disposed || strings.TrimSpace(topic) != topicComposerUpdated {
				return
			}
			parsed, ok := parseComposerPayload(payload)
			if !ok {
				return
			}
			applyComposerStateLive(v.SessionID, uiCtx, st, parsed)
		})
	}

	ui.OnCleanup(func() {
		st.disposed = true
		if unsubEvents != nil {
			unsubEvents()
		}
		unsubCoord()
	})

	onOfferExpired := func() {
		if st.disposed {
			return
		}
		cur := st.offerSig.Peek()
		offerCoord.markSettled(firstNonEmpty(cur.SessionID, v.SessionID), cur.id())
	}
	expiryMemo := mountOfferExpiryMemo(st.offerExpiresAtSig, st.offerExpiredSig, &st.disposed, onOfferExpired)

	panePfx := ""
	if pid := strings.TrimSpace(v.PaneID); pid != "" {
		panePfx = pid + "-"
	}
	stripKey := "spawn-composer-" + panePfx + firstNonEmpty(v.SessionID, v.SurfaceID, "above")

	visibleOffer := func() (offerCardPayload, bool) {
		_ = st.coordRevSig.Get()
		offer := st.offerSig.Get()
		oid := offer.id()
		if oid == "" || !offer.isPending() {
			return offerCardPayload{}, false
		}
		if st.offerExpiredSig.Get() || isTimestampExpiredFor(uiCtx, st.offerExpiresAtSig.Get()) {
			return offerCardPayload{}, false
		}
		sid := firstNonEmpty(offer.SessionID, v.SessionID)
		if offerCoord.isHostedByOfferView(v.WindowID, v.PaneID, sid, oid) {
			return offerCardPayload{}, false
		}
		if st.busyOfferIDSig.Get() != oid && offerCoord.isOfferBusyOrSettled(sid, oid) {
			return offerCardPayload{}, false
		}
		return offer, true
	}

	submitOffer := func(method string) {
		if st.disposed || st.busyOfferIDSig.Peek() != "" || v.Call == nil {
			return
		}
		offer := st.offerSig.Peek()
		oid := offer.id()
		if oid == "" || !offer.isPending() {
			return
		}
		if st.offerExpiredSig.Peek() || isTimestampExpiredFor(uiCtx, st.offerExpiresAtSig.Peek()) {
			st.offerSig.Set(offerCardPayload{})
			return
		}
		sid := firstNonEmpty(offer.SessionID, v.SessionID)
		if offerCoord.isHostedByOfferView(v.WindowID, v.PaneID, sid, oid) {
			return
		}

		st.busyOfferIDSig.Set(oid)
		st.offerErrSig.Set("")
		if !offerCoord.beginDecision(sid, oid) {
			st.busyOfferIDSig.Set("")
			if offerCoord.isOfferSettled(sid, oid) {
				st.offerSig.Set(offerCardPayload{})
			}
			return
		}

		meta := cardActionMeta{
			OfferID:    oid,
			ProposalID: firstNonEmpty(offer.ProposalID, oid),
			SessionID:  sid,
		}
		if method == rpcOfferAccept {
			sup := offer.WorktreeSupported
			wt := st.offerUseWorktreeSig.Peek() && (sup == nil || *sup)
			meta.UseWorktree = &wt
			meta.Model = strPtr(strings.TrimSpace(st.offerModelSig.Peek()))
			meta.ThinkingEffort = strPtr(normalizeEffort(st.offerEffortSig.Peek()))
		}

		v.Call(method, marshalArgs(meta), func(_ json.RawMessage, err error) {
			if err != nil {
				offerCoord.finishDecision(sid, oid, false)
				if !st.disposed {
					st.busyOfferIDSig.Set("")
					st.offerErrSig.Set(err.Error())
				}
				return
			}
			offerCoord.finishDecision(sid, oid, true)
			if !st.disposed {
				st.busyOfferIDSig.Set("")
				st.offerSig.Set(offerCardPayload{})
				st.offerExpiresAtSig.Set(time.Time{})
				st.offerErrSig.Set("")
			}
		})
	}

	offerDisabled := func() bool {
		return st.busyOfferIDSig.Get() != "" || st.offerExpiredSig.Get()
	}

	ui.Show(func() bool {
		_, hasOffer := visibleOffer()
		return hasOffer
	}, func() {
		ui.Column().Key(stripKey).Style(s.Width(s.Fill)).Children(func() {
			renderOfferCard(r, offerCardSpec{
				key:               stripKey + "-offer",
				sessionID:         v.SessionID,
				hostManagedMotion: false,
				titleFn:           func() string { return strings.TrimSpace(st.offerSig.Get().Title) },
				useWorktreeSig:    st.offerUseWorktreeSig,
				worktreeAllowed: func() bool {
					sup := st.offerSig.Get().WorktreeSupported
					return sup == nil || *sup
				},
				modelSig:   st.offerModelSig,
				effortSig:  st.offerEffortSig,
				expiredSig: st.offerExpiredSig,
				errSig:     st.offerErrSig,
				expiryMemo: expiryMemo,
				disabledFn: offerDisabled,
				reducedFn:  reducedFn,
				deps:       deps,
				onWorktreeToggle: func(next bool) {
					if st.disposed || st.busyOfferIDSig.Peek() != "" || st.offerExpiredSig.Peek() {
						return
					}
					st.offerWTDirty = true
					st.offerUseWorktreeSig.Set(next)
				},
				onModelChoose: func(chosen string) {
					if st.disposed || st.busyOfferIDSig.Peek() != "" || st.offerExpiredSig.Peek() {
						return
					}
					next := strings.TrimSpace(chosen)
					st.offerModelDirty = true
					st.offerModelSig.Set(next)
					if clamped, changed := clampEffortForModel(st.offerEffortSig.Peek(), deps.ResolveThinking, v.SessionID, next); changed {
						st.offerEffortDirty = true
						st.offerEffortSig.Set(clamped)
					}
				},
				onEffortChoose: func(_ string) {
					if st.disposed || st.busyOfferIDSig.Peek() != "" || st.offerExpiredSig.Peek() {
						return
					}
					st.offerEffortDirty = true
				},
				onDecision: submitOffer,
			})
		})
	})
}

func applyComposerStateInitial(viewSessionID string, uiCtx *ui.Context, st *composerViewState, payload composerStatePayload) {
	if !acceptsComposerPayload(viewSessionID, payload) {
		return
	}
	offer := filterComposerOffer(viewSessionID, payload)
	exp := resolveOfferExpiry(time.Time{}, offer.ExpiresAt)
	initWT := offer.UseWorktree
	if offer.WorktreeSupported != nil && !*offer.WorktreeSupported {
		initWT = false
	}
	st.offerSig = ui.NewSignal(offer)
	st.offerUseWorktreeSig = ui.NewSignal(initWT)
	st.offerModelSig = ui.NewSignal(strings.TrimSpace(offer.Model))
	st.offerEffortSig = ui.NewSignal(normalizeEffort(offer.ThinkingEffort))
	st.offerExpiresAtSig = ui.NewSignal(exp)
	st.offerExpiredSig = ui.NewSignal(isTimestampExpiredFor(uiCtx, exp))
}

func applyComposerStateLive(viewSessionID string, uiCtx *ui.Context, st *composerViewState, payload composerStatePayload) {
	if !acceptsComposerPayload(viewSessionID, payload) {
		return
	}
	offer := filterComposerOffer(viewSessionID, payload)
	prevOffer := st.offerSig.Peek()
	exp := resolveOfferExpiry(time.Time{}, offer.ExpiresAt)

	st.offerSig.Set(offer)
	st.offerExpiresAtSig.Set(exp)
	st.offerExpiredSig.Set(isTimestampExpiredFor(uiCtx, exp))

	if offer.id() != prevOffer.id() {
		st.offerWTDirty = false
		st.offerModelDirty = false
		st.offerEffortDirty = false
		nextWT := offer.UseWorktree
		if offer.WorktreeSupported != nil && !*offer.WorktreeSupported {
			nextWT = false
		}
		st.offerUseWorktreeSig.Set(nextWT)
		st.offerModelSig.Set(strings.TrimSpace(offer.Model))
		st.offerEffortSig.Set(normalizeEffort(offer.ThinkingEffort))
		st.offerErrSig.Set("")
	} else {
		if offer.WorktreeSupported != nil && !*offer.WorktreeSupported {
			st.offerUseWorktreeSig.Set(false)
		} else if !st.offerWTDirty {
			st.offerUseWorktreeSig.Set(offer.UseWorktree)
		}
		if !st.offerModelDirty && strings.TrimSpace(offer.Model) != "" {
			st.offerModelSig.Set(strings.TrimSpace(offer.Model))
		}
		if !st.offerEffortDirty && strings.TrimSpace(offer.ThinkingEffort) != "" {
			st.offerEffortSig.Set(normalizeEffort(offer.ThinkingEffort))
		}
	}
	if offer.id() == "" || !offer.isPending() {
		st.busyOfferIDSig.Set("")
	}
}

func acceptsComposerPayload(viewSessionID string, payload composerStatePayload) bool {
	vSID := strings.TrimSpace(viewSessionID)
	pSID := strings.TrimSpace(payload.SessionID)
	if vSID != "" && pSID != "" && vSID != pSID {
		return false
	}
	if payload.Offer != nil {
		oSID := strings.TrimSpace(payload.Offer.SessionID)
		if vSID != "" && oSID != "" && vSID != oSID {
			return false
		}
	}
	return true
}

func filterComposerOffer(viewSessionID string, payload composerStatePayload) offerCardPayload {
	if payload.Offer == nil {
		return offerCardPayload{}
	}
	vSID := strings.TrimSpace(viewSessionID)
	o := *payload.Offer
	if vSID == "" || o.SessionID == "" || o.SessionID == vSID {
		return o
	}
	return offerCardPayload{}
}
