// dispatch_card.go 实现 plume.side-chat 的 ChatCardContributor，渲染 4 去处交办卡（交给主会话 / 交给已开会话接着做 / 开新会话含「做完送回」与模型选择 / 在这里做）及目标会话跳转行。
package sidechat

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// MatchToolCard 声明接管 dispatch_task 工具调用卡片的原生交互渲染。
func (p *Plugin) MatchToolCard(req stateplugins.ToolCardReq) bool {
	return p.enabled.Load() && req.ToolName == sidechatdomain.ToolDispatchTask
}

// MatchDeliveryRow 侧边聊天不接管通用后台投递行。
func (p *Plugin) MatchDeliveryRow(_ stateplugins.DeliveryRowReq) bool { return false }

// BuildDeliveryRow 保持空实现。
func (p *Plugin) BuildDeliveryRow(_ *ui.Context, _ theme.Palette, _ locales.Messages, _ stateplugins.DeliveryRowReq) {
}

func (p *Plugin) dispatchCardState(cardKey string, payload sidechatdomain.DispatchCardPayload) *dispatchCardUIState {
	p.mu.Lock()
	defer p.mu.Unlock()
	if st, ok := p.dispatchCards[cardKey]; ok && st != nil {
		return st
	}
	st := &dispatchCardUIState{ReportBack: true}
	if payload.Mode == "direct" {
		st.Destination = "main"
		st.TargetSessionID = payload.ParentID
	}
	p.dispatchCards[cardKey] = st
	return st
}

func parseDispatchPayload(req stateplugins.ToolCardReq) sidechatdomain.DispatchCardPayload {
	var out sidechatdomain.DispatchCardPayload
	if len(req.Details) > 0 {
		_ = json.Unmarshal(req.Details, &out)
	}
	if out.Title == "" || out.Instruction == "" {
		var in struct {
			Title       string `json:"title"`
			Instruction string `json:"instruction"`
			Direct      bool   `json:"direct"`
		}
		if len(req.Input) > 0 && json.Unmarshal(req.Input, &in) == nil {
			if out.Title == "" {
				out.Title = strings.TrimSpace(in.Title)
			}
			if out.Instruction == "" {
				out.Instruction = strings.TrimSpace(in.Instruction)
			}
			if out.Mode == "" {
				if in.Direct {
					out.Mode = "direct"
				} else {
					out.Mode = "card"
				}
			}
		}
	}
	if out.CallID == "" {
		out.CallID = req.CallID
	}
	if out.ChildID == "" {
		out.ChildID = req.SessionID
	}
	return out
}

// BuildToolCard 在侧边聊天转录中渲染扁平克制的 4 去处 DispatchCard 交互卡与已开会话跳转行。
func (p *Plugin) BuildToolCard(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	if c == nil || !p.enabled.Load() {
		return
	}
	tr := msgFor(c, m)
	payload := parseDispatchPayload(req)
	if payload.ParentID == "" {
		payload.ParentID = p.resolveTopParentID(req.SessionID)
	}
	cardKey := "dispatch-" + req.SessionID + "-" + req.CallID
	st := p.dispatchCardState(cardKey, payload)

	title := payload.Title
	if title == "" {
		title = tr.DispatchCardBadge()
	}

	ui.Column(c.Key(cardKey)).FillWidth().Radius(pal.RCard).Background(pal.Card).
		Border(1, pal.LineSoft).Padding(theme.Space12).Gap(theme.Space8).Children(func() {
		p.buildDispatchHeader(c, pal, tr, cardKey, title, st)
		if inst := strings.TrimSpace(payload.Instruction); inst != "" {
			ui.Text(c, inst).FontSize(theme.FontSmall).LineHeight(1.45).TextColor(pal.InkMuted)
		}
		if st.Destination == "" {
			p.buildDispatchChoices(c, pal, tr, cardKey, payload, st)
		}
		if st.TargetSessionID != "" {
			p.buildDispatchTargetRow(c, pal, tr, cardKey, st)
		}
	})
}

func (p *Plugin) buildDispatchHeader(c *ui.Context, pal theme.Palette, tr sideMessages, cardKey, title string, st *dispatchCardUIState) {
	statusText := tr.DispatchPending()
	tone := display.BadgeInfo
	switch st.Destination {
	case "main":
		statusText, tone = tr.DispatchDoneMain(), display.BadgeSuccess
	case "existing":
		statusText, tone = tr.DispatchDoneExisting(), display.BadgeSuccess
	case "new":
		statusText, tone = tr.DispatchDoneNew(), display.BadgeSuccess
	case "here":
		statusText, tone = tr.DispatchDoneHere(), display.BadgeNeutral
	}
	ui.Row(c.Key(cardKey + "-hdr")).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
		ui.Icon(c, icons.Send).Size(13.5, 13.5).TextColor(pal.Accent).Shrink(0)
		ui.Text(c, title).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
		display.Badge(c, pal, display.BadgeSpec{
			Key:      cardKey + "-status",
			Text:     statusText,
			Tone:     tone,
			Dot:      true,
			FontSize: theme.FontMicro,
		})
	})
}

func (p *Plugin) buildDispatchChoices(
	c *ui.Context,
	pal theme.Palette,
	tr sideMessages,
	cardKey string,
	payload sidechatdomain.DispatchCardPayload,
	st *dispatchCardUIState,
) {
	ui.Row(c.Key(cardKey + "-actions")).FillWidth().Wrap().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
		action.Button(c, pal, action.ButtonSpec{
			Key:   cardKey + "-to-main",
			Label: tr.DispatchToMain(),
			Icon:  icons.CornerUpRight,
			Tone:  action.TonePrimary,
			Size:  action.SizeSM,
			OnClick: func() {
				p.dispatchToMain(payload, st)
				c.Invalidate()
			},
		})
		existingTone := action.ToneOutline
		if st.PickingExisting {
			existingTone = action.ToneSecondary
		}
		action.Button(c, pal, action.ButtonSpec{
			Key:   cardKey + "-to-existing",
			Label: tr.DispatchToExisting(),
			Icon:  icons.MessagesSquare,
			Tone:  existingTone,
			Size:  action.SizeSM,
			OnClick: func() {
				st.PickingExisting = !st.PickingExisting
				if st.PickingExisting {
					st.NewSessionOpen = false
				}
				c.Invalidate()
			},
		})
		newTone := action.ToneOutline
		if st.NewSessionOpen {
			newTone = action.ToneSecondary
		}
		action.Button(c, pal, action.ButtonSpec{
			Key:   cardKey + "-to-new",
			Label: tr.DispatchToNew(),
			Icon:  icons.Plus,
			Tone:  newTone,
			Size:  action.SizeSM,
			OnClick: func() {
				st.NewSessionOpen = !st.NewSessionOpen
				if st.NewSessionOpen {
					st.PickingExisting = false
				}
				c.Invalidate()
			},
		})
		action.Button(c, pal, action.ButtonSpec{
			Key:   cardKey + "-do-here",
			Label: tr.DispatchDoHere(),
			Icon:  icons.Play,
			Tone:  action.ToneGhost,
			Size:  action.SizeSM,
			OnClick: func() {
				p.dispatchDoHere(payload, st)
				c.Invalidate()
			},
		})
	})

	if st.PickingExisting {
		p.buildExistingPeersPicker(c, pal, tr, cardKey, payload, st)
	}
	if st.NewSessionOpen {
		p.buildNewSessionConfig(c, pal, tr, cardKey, payload, st)
	}
}

func (p *Plugin) buildExistingPeersPicker(
	c *ui.Context,
	pal theme.Palette,
	tr sideMessages,
	cardKey string,
	payload sidechatdomain.DispatchCardPayload,
	st *dispatchCardUIState,
) {
	parent, _ := p.lookupSessionSync(payload.ParentID)
	peers := sidechatdomain.ListVisiblePeers(context.Background(), p.allSessions(context.Background()), parent)

	ui.Column(c.Key(cardKey+"-peers")).FillWidth().Padding(theme.Space8).Gap(theme.Space4).
		Radius(pal.RSM).Background(pal.Shell).Border(1, pal.LineSoft).Children(func() {
		ui.Text(c, tr.DispatchPickSessionHint()).FontSize(theme.FontLabel).TextColor(pal.InkFaint)
		if len(peers) == 0 {
			ui.Text(c, tr.DispatchNoVisiblePeers()).FontSize(theme.FontLabel).TextColor(pal.InkMuted)
			return
		}
		for _, peer := range peers {
			target := peer
			peerTitle := strings.TrimSpace(target.Title)
			if peerTitle == "" {
				peerTitle = target.ID
			}
			row := ui.ButtonBase(c.Key(cardKey+"-peer-"+target.ID)).FillWidth().Height(26).
				Padding(0, theme.Space8).Radius(pal.RSM).AlignItems(ui.Center).
				Cursor(ui.CursorPointer).Label(peerTitle)
			if row.Hovered() {
				pal.Hover(row.Background(pal.CardHover))
			} else {
				pal.Hover(row.Background(ui.Transparent))
			}
			row.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					ui.Icon(c, icons.MessageSquare).Size(12, 12).TextColor(pal.InkMuted).Shrink(0)
					ui.Text(c, peerTitle).FontSize(theme.FontSmall).TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
					ui.Icon(c, icons.ArrowUpRight).Size(12, 12).TextColor(pal.InkFaint).Shrink(0)
				})
			})
			row.OnClick(func() {
				p.dispatchToExistingPeer(parent, target, payload, st)
				c.Invalidate()
			})
		}
	})
}

func (p *Plugin) buildNewSessionConfig(
	c *ui.Context,
	pal theme.Palette,
	tr sideMessages,
	cardKey string,
	payload sidechatdomain.DispatchCardPayload,
	st *dispatchCardUIState,
) {
	reduced := p.app != nil && p.app.ReduceMotion(c)
	modelDisplay := p.modelDisplayLabel(st.ModelID, tr.DispatchModelInherit())

	ui.Column(c.Key(cardKey+"-new-cfg")).FillWidth().Padding(theme.Space8).Gap(theme.Space8).
		Radius(pal.RSM).Background(pal.Shell).Border(1, pal.LineSoft).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, tr.DispatchReportBack()).FontSize(theme.FontSmall).TextColor(pal.Ink).Grow(1).MinWidth(0)
			form.Switch(c, pal, cardKey+"-report-back", tr.DispatchReportBack(), st.ReportBack, reduced, func(on bool) {
				st.ReportBack = on
			})
		})

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, tr.DispatchModelLabel()).FontSize(theme.FontSmall).TextColor(pal.InkMuted).Shrink(0)
			form.Select(c, pal, form.SelectSpec{
				Key:       cardKey + "-model-select",
				Label:     tr.DispatchModelLabel(),
				Value:     modelDisplay,
				FillWidth: true,
				Height:    theme.HeightSM,
				Open:      st.ModelMenuOpen,
				Anchor:    &st.ModelBtnHandle,
				OnClick: func() {
					st.ModelMenuOpen = !st.ModelMenuOpen
				},
			})
		})

		ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
			action.Button(c, pal, action.ButtonSpec{
				Key:   cardKey + "-launch-new",
				Label: tr.DispatchToNew() + " →",
				Icon:  icons.ArrowUpRight,
				Tone:  action.ToneAccent,
				Size:  action.SizeSM,
				OnClick: func() {
					p.dispatchToNewSession(payload, st)
					c.Invalidate()
				},
			})
		})
	})

	if st.ModelMenuOpen {
		p.buildModelPickerPopover(c, pal, cardKey+"-model-pop", st.ModelBtnHandle, st.ModelID, tr.DispatchModelInherit(), func(id string) {
			st.ModelID = id
			st.ModelMenuOpen = false
		}, func() {
			st.ModelMenuOpen = false
		})
	}
}

func (p *Plugin) buildDispatchTargetRow(c *ui.Context, pal theme.Palette, tr sideMessages, cardKey string, st *dispatchCardUIState) {
	label := strings.TrimSpace(st.TargetTitle)
	if label == "" {
		if sum, ok := p.lookupSessionSync(st.TargetSessionID); ok && strings.TrimSpace(sum.Title) != "" {
			label = sum.Title
		} else {
			label = st.TargetSessionID
		}
	}
	row := ui.ButtonBase(c.Key(cardKey+"-jump-"+st.TargetSessionID)).FillWidth().Height(28).
		Padding(0, theme.Space8).Radius(pal.RSM).Background(pal.Shell).Border(1, pal.LineSoft).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(tr.DispatchOpenSessionTip() + ": " + label)
	if row.Hovered() {
		pal.Hover(row.Background(pal.CardHover))
	} else {
		pal.Hover(row.Background(pal.Shell))
	}
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(pal.Ok).Shrink(0)
			ui.Text(c, label).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
			ui.Icon(c, icons.ArrowUpRight).Size(12.5, 12.5).TextColor(pal.InkMuted).Shrink(0)
		})
	})
	targetID := st.TargetSessionID
	row.OnClick(func() { p.openSession(targetID) })
}
