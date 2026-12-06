// strips.go 实现 ComposerAboveContributor：在主输入框上方挂起 initiation="offer" 时渲染磨砂 OfferCard。
// 活跃派生会话进度条 HandedOffStrip 由宿主在待办卡片上方按 spawnedFrom 统一渲染（对齐 Electron Composer.tsx）。
package spawnsession

import (
	"strings"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/spawnsession"
	"plume/internal/ui/tokens/theme"
)

// BuildComposerAbove 仅在未接入宿主审批队列（app == nil）时兜底渲染 OfferCard；
// 正常运行时 OfferCard 由宿主统一审批队列（Overlays.Approvals + RequestCardContributor）调度，避免与审批卡叠层。
func (p *Plugin) BuildComposerAbove(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ComposerAboveReq) {
	if c == nil || !p.enabled.Load() || req.IsChild || strings.TrimSpace(req.SessionID) == "" {
		return
	}
	if offer, ok := p.svc.PendingOfferFor(req.SessionID); ok {
		if p.hasOfferInApprovals(offer.ID) {
			return
		}
		p.buildOfferCard(c, pal, m, req.PaneID, offer, 0)
	}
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
