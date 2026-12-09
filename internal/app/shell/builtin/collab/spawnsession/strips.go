// strips.go 实现 ComposerAboveContributor：在主输入框上方挂起 initiation="offer" 时渲染磨砂 OfferCard。
// 活跃派生会话进度条 HandedOffStrip 由宿主在待办卡片上方按 spawnedFrom 统一渲染（对齐 Electron Composer.tsx）。
package spawnsession

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/spawnsession"
	"plume/internal/ui/tokens/theme"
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

func mountOfferExpirySignal(m locales.Messages, expiresAtMs int64) *ui.Signal[string] {
	if expiresAtMs <= 0 {
		return nil
	}
	c := ui.Current()
	if c == nil {
		return nil
	}
	text, wait := formatOfferExpiry(c.Now(), m, expiresAtMs)
	sig := ui.NewSignal(text)
	if wait <= 0 {
		return sig
	}
	var cancel func()
	var schedule func(time.Duration)
	schedule = func(d time.Duration) {
		cancel = c.After(d, func() {
			nextText, nextWait := formatOfferExpiry(c.Now(), m, expiresAtMs)
			sig.Set(nextText)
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
	return sig
}

type uiMount struct {
	ctx *ui.Context
	rev *ui.Signal[uint64]
}

func (p *Plugin) mountUISignal() *ui.Signal[uint64] {
	rev := ui.NewSignal[uint64](0)
	c := ui.Current()
	if p == nil || c == nil {
		return rev
	}
	m := &uiMount{ctx: c, rev: rev}
	p.mu.Lock()
	p.uiMounts = append(p.uiMounts, m)
	p.mu.Unlock()
	ui.OnCleanup(func() {
		p.mu.Lock()
		for i, cur := range p.uiMounts {
			if cur == m {
				p.uiMounts = slices.Delete(p.uiMounts, i, i+1)
				break
			}
		}
		p.mu.Unlock()
	})
	return rev
}

func (p *Plugin) notifyUIMounts() {
	if p == nil {
		return
	}
	p.mu.RLock()
	var mounts []*uiMount
	if len(p.uiMounts) > 0 {
		mounts = append([]*uiMount(nil), p.uiMounts...)
	}
	p.mu.RUnlock()
	for _, m := range mounts {
		mount := m
		if mount.ctx != nil {
			mount.ctx.Post(func() {
				mount.rev.Update(func(v uint64) uint64 { return v + 1 })
			})
		}
	}
}

// BuildComposerAbove 仅在未接入宿主审批队列（app == nil）时兜底渲染 OfferCard；
// 正常运行时 OfferCard 由宿主统一审批队列（Overlays.Approvals + RequestCardContributor）调度，避免与审批卡叠层。
func (p *Plugin) BuildComposerAbove(pal theme.Palette, m locales.Messages, req stateplugins.ComposerAboveReq) {
	if !p.enabled.Load() || req.IsChild || strings.TrimSpace(req.SessionID) == "" {
		return
	}
	revSig := p.mountUISignal()
	ui.DynamicOn(revSig.Get, func(uint64) {
		if !p.enabled.Load() {
			return
		}
		if offer, ok := p.svc.PendingOfferFor(req.SessionID); ok {
			if p.hasOfferInApprovals(offer.ID) {
				return
			}
			p.buildOfferCard(pal, m, req.PaneID, offer, nil, false)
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
