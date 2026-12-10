// strips.go 实现 ComposerAboveContributor：在主输入框上方挂起 initiation="offer" 时渲染磨砂 OfferCard。
// 活跃派生会话进度条 HandedOffStrip 由宿主在待办卡片上方按 spawnedFrom 统一渲染（对齐 Electron Composer.tsx）。
package spawnsession

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/spawnsession"
)

func formatOfferExpiry(now time.Time, m locales.Messages, expiresAtMs int64) (string, time.Duration) {
	if expiresAtMs <= 0 {
		return "", 0
	}
	rem := time.UnixMilli(expiresAtMs).Sub(now)
	if rem <= 0 {
		return "", 0
	}
	secs := int(rem.Seconds())
	wait := rem % time.Second
	if wait <= 0 {
		wait = time.Second
	}
	return m.ApprovalExpiresIn(fmt.Sprintf("%d:%02d", secs/60, secs%60)), wait
}

func mountOfferExpirySignal(readM func() locales.Messages, expiresAtMs int64) *ui.Memo[string] {
	if expiresAtMs <= 0 {
		return nil
	}
	c := currentUIContext()
	if c == nil {
		return nil
	}
	tickSig := ui.NewSignal[uint64](0)
	_, wait := formatOfferExpiry(c.Now(), ui.Untrack(readM), expiresAtMs)
	if wait > 0 {
		var cancel func()
		var schedule func(time.Duration)
		schedule = func(d time.Duration) {
			cancel = c.After(d, func() {
				tickSig.Update(func(v uint64) uint64 { return v + 1 })
				_, nextWait := formatOfferExpiry(c.Now(), ui.Untrack(readM), expiresAtMs)
				if nextWait > 0 {
					schedule(nextWait)
				}
			})
		}
		schedule(wait)
		ui.OnCleanup(func() {
			if cancel != nil {
				cancel()
			}
		})
	}
	return ui.NewMemo(func() string {
		_ = tickSig.Get()
		text, _ := formatOfferExpiry(c.Now(), readM(), expiresAtMs)
		return text
	})
}

func (p *Plugin) mountUISignal() *ui.Signal[uint64] {
	if p == nil {
		return ui.NewSignal[uint64](0)
	}
	return p.uiMounts.Mount()
}

func (p *Plugin) notifyUIMounts() {
	if p == nil {
		return
	}
	_ = p.uiMounts.Notify()
}

// BuildComposerAbove 仅在未接入宿主审批队列（app == nil）时兜底渲染 OfferCard；
// 正常运行时 OfferCard 由宿主统一审批队列（Overlays.Approvals + RequestCardContributor）调度，避免与审批卡叠层。
func (p *Plugin) BuildComposerAbove(m locales.Messages, req stateplugins.ComposerAboveReq) {
	if !p.enabled.Load() || req.IsChild || strings.TrimSpace(req.SessionID) == "" {
		return
	}
	revSig := p.mountUISignal()
	ui.DynamicOn(func() string {
		_ = revSig.Get()
		if !p.enabled.Load() {
			return ""
		}
		if offer, ok := p.svc.PendingOfferFor(req.SessionID); ok && !p.hasOfferInApprovals(offer.ID) {
			return offer.ID
		}
		return ""
	}, func(offerID string) {
		if offerID == "" || !p.enabled.Load() {
			return
		}
		if offer, ok := p.svc.PendingOfferByID(offerID); ok {
			if p.hasOfferInApprovals(offer.ID) {
				return
			}
			p.buildOfferCard(m, req.PaneID, offer, nil, false)
		}
	})
}

func (p *Plugin) ensureOfferDraft(offer domain.PendingOffer) *cardDraftState {
	st := p.offerOpts[offer.ID]
	if st == nil {
		st = &cardDraftState{
			initialized:    true,
			useWorktree:    offer.UseWorktree,
			modelID:        strings.TrimSpace(offer.Model),
			thinkingEffort: strings.TrimSpace(offer.ThinkingEffort),
		}
		p.offerOpts[offer.ID] = st
	}
	return st
}
