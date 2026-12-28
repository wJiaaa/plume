// bar.go 实现主输入框上方另开会话 Offer 回退槽位（Build）：
// 严格按 SessionID 隔离、在审批请求卡已托管或已结案/超时时 0px 退让，并经 host.BuildOfferCard 单一路径委托渲染 Offer 卡片。
package spawnbar

import (
	"cmp"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/collabdata"
)

type barViewState struct {
	offerSig       *ui.Signal[collabdata.OfferView]
	coordRevSig    *ui.Signal[uint64]
	busyOfferIDSig *ui.Signal[string]
	expiresAtSig   *ui.Signal[time.Time]
	expiredSig     *ui.Signal[bool]
	disposed       bool
}

// Build 渲染主输入框上方的另开会话 Offer 回退槽位（仅在模块启用、注入了 BuildOfferCard 且存在未被审批请求卡托管的挂起 Offer 时可见，其余保持 0px）。
func Build(spec Spec, host Host) {
	if spec.IsChild || host.BuildOfferCard == nil {
		return
	}
	uiCtx := ui.Current()
	sid := strings.TrimSpace(spec.SessionID)

	initOffer := loadInitialOffer(spec, host, sid)
	initExp := offerExpiryTime(initOffer)
	st := &barViewState{
		offerSig:       ui.NewSignal(initOffer),
		coordRevSig:    ui.NewSignal[uint64](0),
		busyOfferIDSig: ui.NewSignal(""),
		expiresAtSig:   ui.NewSignal(initExp),
		expiredSig:     ui.NewSignal(collabdata.IsTimestampExpired(uiNow(uiCtx), initExp)),
	}

	var unsubCoord func()
	if host.SubscribeCoordinator != nil {
		unsubCoord = host.SubscribeCoordinator(func() {
			if !st.disposed {
				st.coordRevSig.Update(func(v uint64) uint64 { return v + 1 })
			}
		})
	}
	var unsubHost func()
	if host.Subscribe != nil {
		unsubHost = host.Subscribe(func() {
			if !st.disposed {
				refreshBarOffer(sid, host, uiCtx, st)
			}
		})
	}
	stopTimer := mountExpiryGuard(uiCtx, st, func() {
		if st.disposed {
			return
		}
		cur := st.offerSig.Peek()
		if host.MarkSettled != nil {
			host.MarkSettled(cmp.Or(cur.SessionID, sid), cur.ID())
		}
	})
	ui.OnCleanup(func() {
		st.disposed = true
		stopTimer()
		if unsubHost != nil {
			unsubHost()
		}
		if unsubCoord != nil {
			unsubCoord()
		}
	})

	panePfx := ""
	if pid := strings.TrimSpace(spec.PaneID); pid != "" {
		panePfx = pid + "-"
	}
	stripKey := "spawn-composer-" + panePfx + cmp.Or(sid, "above")

	ui.Show(func() bool {
		_, ok := isOfferVisible(spec, host, uiCtx, sid, st)
		return ok
	}, func() {
		ui.Column().Key(stripKey).Style(s.Width(s.Fill)).Children(func() {
			ui.DynamicOn(func() string {
				return st.offerSig.Get().ID()
			}, func(oid string) {
				if oid == "" {
					return
				}
				host.BuildOfferCard(OfferMount{
					WindowID:  spec.WindowID,
					PaneID:    spec.PaneID,
					SessionID: sid,
					Offer:     st.offerSig.Peek(),
					OnBusyChange: func(busy bool) {
						if st.disposed {
							return
						}
						if busy {
							st.busyOfferIDSig.Set(oid)
							return
						}
						if st.busyOfferIDSig.Peek() == oid {
							st.busyOfferIDSig.Set("")
						}
					},
				})
			})
		})
	})
}

func isOfferVisible(spec Spec, host Host, uiCtx *ui.Context, sid string, st *barViewState) (collabdata.OfferView, bool) {
	_ = st.coordRevSig.Get()
	if host.Enabled != nil && !host.Enabled() {
		return collabdata.OfferView{}, false
	}
	offer := st.offerSig.Get()
	oid := offer.ID()
	if oid == "" || !offer.IsPending() {
		return collabdata.OfferView{}, false
	}
	if st.expiredSig.Get() || collabdata.IsTimestampExpired(uiNow(uiCtx), st.expiresAtSig.Get()) {
		return collabdata.OfferView{}, false
	}
	effSID := cmp.Or(offer.SessionID, sid)
	if host.IsHostedByOfferView != nil && host.IsHostedByOfferView(spec.WindowID, spec.PaneID, effSID, oid) {
		return collabdata.OfferView{}, false
	}
	if st.busyOfferIDSig.Get() != oid && host.IsOfferBusyOrSettled != nil && host.IsOfferBusyOrSettled(effSID, oid) {
		return collabdata.OfferView{}, false
	}
	return offer, true
}

func loadInitialOffer(spec Spec, host Host, sid string) collabdata.OfferView {
	if spec.InitialOffer != nil && matchesSession(sid, *spec.InitialOffer) {
		return *spec.InitialOffer
	}
	if host.PendingOffer != nil && sid != "" {
		if live, ok := host.PendingOffer(sid); ok && matchesSession(sid, live) {
			return live
		}
	}
	return collabdata.OfferView{}
}

func refreshBarOffer(sid string, host Host, uiCtx *ui.Context, st *barViewState) {
	if host.PendingOffer == nil {
		return
	}
	var next collabdata.OfferView
	if live, ok := host.PendingOffer(sid); ok && matchesSession(sid, live) {
		next = live
	}
	exp := offerExpiryTime(next)
	st.offerSig.Set(next)
	st.expiresAtSig.Set(exp)
	st.expiredSig.Set(collabdata.IsTimestampExpired(uiNow(uiCtx), exp))
	if next.ID() == "" || !next.IsPending() {
		st.busyOfferIDSig.Set("")
	}
}

func matchesSession(viewSID string, offer collabdata.OfferView) bool {
	oSID := strings.TrimSpace(offer.SessionID)
	return viewSID == "" || oSID == "" || viewSID == oSID
}

func offerExpiryTime(o collabdata.OfferView) time.Time {
	if o.ExpiresAt > 0 {
		return time.UnixMilli(o.ExpiresAt)
	}
	return time.Time{}
}

func uiNow(c *ui.Context) time.Time {
	if c != nil {
		return c.Now()
	}
	return time.Time{}
}

func mountExpiryGuard(c *ui.Context, st *barViewState, onExpired func()) func() {
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	var arm func(time.Time)
	arm = func(target time.Time) {
		stop()
		if c == nil || target.IsZero() || st.disposed {
			return
		}
		rem := target.Sub(c.Now())
		if rem <= 0 {
			return
		}
		cancel = c.After(rem, func() {
			if st.disposed {
				return
			}
			st.expiredSig.Set(true)
			if onExpired != nil {
				onExpired()
			}
		})
	}
	arm(ui.Untrack(st.expiresAtSig.Get))
	first := true
	ui.Watch(st.expiresAtSig.Get, func(next, _ time.Time) {
		// 跳过 ui.Watch 挂载首帧同步触发，仅响应后续截止时间变更。
		if first {
			first = false
			return
		}
		if next.IsZero() {
			stop()
			return
		}
		if collabdata.IsTimestampExpired(uiNow(c), next) {
			stop()
			st.expiredSig.Set(true)
			if onExpired != nil {
				onExpired()
			}
			return
		}
		st.expiredSig.Set(false)
		arm(next)
	})
	return stop
}
