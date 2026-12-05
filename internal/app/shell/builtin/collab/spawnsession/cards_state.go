// cards_state.go 提供 SpawnCard 折叠态单行视图、运行中平滑扫光叠加层与已开启会话状态查询辅助。
package spawnsession

import (
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	domain "plume/internal/plugin/builtin/collab/spawnsession"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type startedRowStatus struct {
	running bool
	failed  bool
	label   string
	tone    display.BadgeTone
}

func (p *Plugin) inspectStartedRowStatus(sessionID string, txt uiStrings) startedRowStatus {
	label, tone := p.statusLabelAndTone(sessionID, txt)
	out := startedRowStatus{label: label, tone: tone}
	if p.app == nil || strings.TrimSpace(sessionID) == "" {
		return out
	}
	sum, ok := p.app.FindSession(sessionID)
	if !ok || sum.Archived {
		return out
	}
	st := p.inspectLinkedSession(sum, p.svc.Now())
	out.running = st.running
	out.failed = st.failed
	return out
}

func (p *Plugin) buildCollapsedSpawnCard(c *ui.Context, pal theme.Palette, txt uiStrings, cardKey string, prop domain.Proposal, draft *cardDraftState) {
	ui.Row(c.Key(cardKey+"-collapsed")).FillWidth().MinHeight(34).Padding(theme.Space6, theme.Space10).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
		ui.Icon(c, icons.GitFork).Size(14, 14).TextColor(pal.Accent).Shrink(0)
		ui.Text(c, prop.Title).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
			TextColor(pal.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		action.Button(c, pal, action.ButtonSpec{
			Key:   cardKey + "-expand",
			Label: txt.cardExpandBtn,
			Icon:  icons.ChevronDown,
			Tone:  action.ToneGhost,
			Size:  action.SizeXS,
			OnClick: func() {
				p.uiMu.Lock()
				draft.collapsed = false
				p.uiMu.Unlock()
				c.Invalidate()
			},
		})
	})
}

// buildSpawnRunningShimmer 在已开启新会话单行运行中时绘制平滑扫光与柔和脉冲背景（遵守减弱动效与主题红线）。
func buildSpawnRunningShimmer(c *ui.Context, pal theme.Palette, key string, reduced bool) {
	box := ui.Box(c.Key(key)).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(pal.RCard).Clip()
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		if reduced {
			painter.Fill(r, pal.Accent.Alpha(0.08), pal.RCard)
			return
		}
		painter.AnimationFrameRate(30)
		phase := float32(math.Mod(float64(painter.Now().UnixMilli()), 1800.0) / 1800.0)
		pulse := float32(0.5 + 0.5*math.Sin(float64(phase)*2*math.Pi))
		painter.Fill(r, pal.Accent.Alpha(0.04+0.05*pulse), pal.RCard)
		bandW := max(float32(42), r.W*0.26)
		bandX := r.X - bandW + (r.W+bandW*2)*phase
		painter.Fill(ui.Rect{X: bandX, Y: r.Y, W: bandW, H: r.H}, pal.Accent.Alpha(0.11), pal.RCard)
	})
}

func (p *Plugin) buildInheritedSpawnCard(c *ui.Context, pal theme.Palette, txt uiStrings, cardKey, title string) {
	ui.Row(c.Key(cardKey)).FillWidth().MinHeight(34).Padding(theme.Space6, theme.Space10).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).AlignItems(ui.Center).Gap(theme.Space8).
		Opacity(0.75).Children(func() {
		ui.Icon(c, icons.GitFork).Size(13.5, 13.5).TextColor(pal.InkFaint).Shrink(0)
		ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
			TextColor(pal.InkMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		display.Badge(c, pal, display.BadgeSpec{
			Key:  cardKey + "-inherited",
			Text: txt.cardInheritedNote,
			Tone: display.BadgeNeutral,
			Dot:  true,
		})
	})
}

func (p *Plugin) buildMutedSpawnRow(c *ui.Context, pal theme.Palette, cardKey, title, badge string, tone display.BadgeTone) {
	ui.Row(c.Key(cardKey)).FillWidth().MinHeight(32).Padding(theme.Space6, theme.Space10).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).AlignItems(ui.Center).Gap(theme.Space8).
		Opacity(0.70).Children(func() {
		ui.Icon(c, icons.GitFork).Size(13, 13).TextColor(pal.InkFaint).Shrink(0)
		ui.Text(c, title).FontSize(theme.FontSmall).TextColor(pal.InkMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		display.Badge(c, pal, display.BadgeSpec{Key: cardKey + "-badge", Text: badge, Tone: tone})
	})
}

func (p *Plugin) statusLabelAndTone(sessionID string, txt uiStrings) (string, display.BadgeTone) {
	if p.app == nil || strings.TrimSpace(sessionID) == "" {
		return "", display.BadgeNeutral
	}
	sum, ok := p.app.FindSession(sessionID)
	if !ok {
		return "", display.BadgeNeutral
	}
	if sum.Archived {
		return txt.statusArchived, display.BadgeNeutral
	}
	st := p.inspectLinkedSession(sum, p.svc.Now())
	switch {
	case st.waiting:
		return txt.statusWaiting, display.BadgeWarning
	case st.running:
		return txt.statusRunning, display.BadgeInfo
	case st.failed:
		return txt.statusFailed, display.BadgeDanger
	default:
		return txt.statusDone, display.BadgeSuccess
	}
}

func (*Plugin) hoverWrap(pal theme.Palette, el ui.Element, bg ui.Color) {
	pal.Hover(el.Background(bg))
}
