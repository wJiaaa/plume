// dispatch_card.go 实现对齐 Electron DispatchCard 的交办提案卡：待选态为一列 34px 整行去处（含开新会话行尾内联送回开关与模型选择），选定后收束为单行过程行。
package sidechat

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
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

// BuildToolCard 在侧边聊天转录中渲染对齐 Electron 的提案卡（待选为整行列表，选定后收束为单行过程行）。
func (p *Plugin) BuildToolCard(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	if c == nil || !p.enabled.Load() {
		return
	}
	tr := msgFor(c, m)
	payload := parseDispatchPayload(req)
	if payload.ParentID == "" {
		payload.ParentID = p.resolveTopParentID(req.SessionID)
	}
	stateKey := "dispatch-" + req.SessionID + "-" + req.CallID
	cardKey := stateKey
	if pid := strings.TrimSpace(req.PaneID); pid != "" {
		cardKey = "dispatch-" + pid + "-" + req.SessionID + "-" + req.CallID
	}
	st := p.dispatchCardState(stateKey, payload)

	title := payload.Title
	if title == "" {
		title = tr.DispatchCardBadge()
	}

	if st.Destination != "" {
		p.buildResolvedDispatchRow(c, pal, tr, cardKey, title, st)
		return
	}

	ui.Column(c.Key(cardKey)).FillWidth().Radius(pal.RCard).Background(pal.Shell).
		Border(1, pal.LineSoft).Padding(theme.Space12).Children(func() {
		ui.Row(c.Key(cardKey + "-hdr")).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Icon(c, icons.CornerUpRight).Size(14, 14).TextColor(pal.InkMuted).Shrink(0)
			ui.Text(c, title).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
				TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
		})
		if inst := strings.TrimSpace(payload.Instruction); inst != "" {
			ui.Text(c, inst).Margin(theme.Space4, 0, 0, 0).
				FontSize(theme.FontSmall).LineHeight(1.45).TextColor(pal.InkMuted).Tooltip(inst)
		}
		p.buildDispatchDestinations(c, pal, tr, cardKey, payload, st)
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

func (p *Plugin) buildDispatchDestinations(
	c *ui.Context,
	pal theme.Palette,
	tr sideMessages,
	cardKey string,
	payload sidechatdomain.DispatchCardPayload,
	st *dispatchCardUIState,
) {
	parent, _ := p.lookupSessionSync(payload.ParentID)
	peers := sidechatdomain.ListVisiblePeers(context.Background(), p.allSessions(context.Background()), parent)

	ui.Column(c.Key(cardKey+"-dests")).FillWidth().Margin(theme.Space10, 0, 0, 0).Gap(theme.Space4).Children(func() {
		// 1. 交给主会话
		buildDispatchDestRow(c, pal, cardKey+"-to-main", icons.CornerUpRight, tr.DispatchToMain(), tr.DispatchToMainTip(), nil, func() {
			p.dispatchToMain(payload, st)
			c.Invalidate()
		})

		// 2. 交给同项目/同仓库已开会话接着做
		for _, peer := range peers {
			target := peer
			peerTitle := strings.TrimSpace(target.Title)
			if peerTitle == "" {
				peerTitle = target.ID
			}
			buildDispatchDestRow(c, pal, cardKey+"-peer-"+target.ID, icons.Repeat, tr.DispatchContinue(peerTitle), tr.DispatchContinueTip(), nil, func() {
				p.dispatchToExistingPeer(parent, target, payload, st)
				c.Invalidate()
			})
		}

		// 3. 开新会话（行尾内联「做完送回」与模型选择，对齐 Electron .plume-side-dest-model）
		p.buildNewSessionDestRow(c, pal, tr, cardKey, payload, st)

		// 4. 在这里做
		buildDispatchDestRow(c, pal, cardKey+"-do-here", icons.MessageSquare, tr.DispatchDoHere(), tr.DispatchDoHereTip(), nil, func() {
			p.dispatchDoHere(payload, st)
			c.Invalidate()
		})
	})
}

func buildDispatchDestRow(
	c *ui.Context,
	pal theme.Palette,
	key string,
	icon *ui.SVG,
	label, tip string,
	trailing func(),
	onPick func(),
) {
	row := ui.Row(c.Key(key)).FillWidth().Height(34).AlignItems(ui.Center).
		Padding(0, theme.Space4, 0, theme.Space10).Gap(theme.Space8).Radius(pal.RBtn)
	rowHovered := row.Hovered()
	bg := pal.Card
	if row.Pressed() {
		bg = pal.Elevated
	} else if rowHovered {
		bg = pal.CardHover
	}
	pal.Hover(row.Background(bg))

	row.Children(func() {
		pick := ui.ButtonBase(c.Key(key + "-pick")).Grow(1).MinWidth(0).FillHeight().
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(label).Tooltip(tip)
		pick.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				ui.Icon(c, icon).Size(15, 15).TextColor(pal.InkMuted).Shrink(0)
				ui.Text(c, label).FontSize(theme.FontSmall).TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
			})
		})
		pick.OnClick(onPick)

		if trailing != nil {
			trailing()
		}

		goOp := float32(0)
		if rowHovered || pick.Hovered() {
			goOp = 1
		}
		goWrap := ui.Box(c).Margin(0, theme.Space4, 0, 0).Shrink(0)
		pal.Hover(goWrap.Opacity(goOp))
		goWrap.Children(func() {
			ui.Icon(c, icons.Chevron).Size(13, 13).TextColor(pal.InkFaint)
		})
	})
}

func (p *Plugin) buildNewSessionDestRow(
	c *ui.Context,
	pal theme.Palette,
	tr sideMessages,
	cardKey string,
	payload sidechatdomain.DispatchCardPayload,
	st *dispatchCardUIState,
) {
	modelDisplay := p.modelDisplayLabel(st.ModelID, tr.DispatchModelInherit())
	buildDispatchDestRow(c, pal, cardKey+"-to-new", icons.SquarePen, tr.DispatchToNew(), tr.DispatchToNewTip(), func() {
		ui.Row(c.Key(cardKey + "-new-controls")).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
			// 做完送回开关（图标按钮，对齐 Electron ComposerToggle iconOnly）
			reportTip := tr.DispatchReportBackOffTip()
			reportFg := pal.InkFaint
			reportBg := ui.Transparent
			if st.ReportBack {
				reportTip = tr.DispatchReportBackOnTip()
				reportFg = pal.Accent
				reportBg = pal.AccentDim
			}
			repBtn := ui.ButtonBase(c.Key(cardKey+"-report-back")).Size(24, 24).Radius(pal.RSM).
				Center().Cursor(ui.CursorPointer).Shrink(0).Label(tr.DispatchReportBack()).Tooltip(reportTip)
			if repBtn.Hovered() && !st.ReportBack {
				reportBg = pal.Elevated
				reportFg = pal.Ink
			}
			pal.Hover(repBtn.Background(reportBg))
			repBtn.Children(func() {
				ui.Icon(c, icons.CornerDownLeft).Size(14, 14).TextColor(reportFg)
			})
			repBtn.OnClick(func() {
				st.ReportBack = !st.ReportBack
				c.Invalidate()
			})

			// 模型选择按钮
			mdlBtn := ui.ButtonBase(c.Key(cardKey+"-model-select")).Height(24).Padding(0, theme.Space6).
				Radius(pal.RSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).Shrink(0).
				Label(modelDisplay).Tooltip(tr.DispatchModelLabel()).Bind(&st.ModelBtnHandle)
			mdlBg := ui.Transparent
			if st.ModelMenuOpen || mdlBtn.Hovered() {
				mdlBg = pal.Elevated
			}
			pal.Hover(mdlBtn.Background(mdlBg))
			mdlBtn.Children(func() {
				ui.Text(c, modelDisplay).FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine().MaxWidth(110)
			})
			mdlBtn.OnClick(func() {
				st.ModelMenuOpen = !st.ModelMenuOpen
				c.Invalidate()
			})
		})
	}, func() {
		p.dispatchToNewSession(payload, st)
		c.Invalidate()
	})
}

func (p *Plugin) buildResolvedDispatchRow(
	c *ui.Context,
	pal theme.Palette,
	tr sideMessages,
	cardKey, title string,
	st *dispatchCardUIState,
) {
	ic := icons.CornerUpRight
	chosenTitle := tr.DispatchDoneMain()
	switch st.Destination {
	case "existing":
		ic = icons.Repeat
		targetName := strings.TrimSpace(st.TargetTitle)
		if targetName == "" {
			if sum, ok := p.lookupSessionSync(st.TargetSessionID); ok && strings.TrimSpace(sum.Title) != "" {
				targetName = sum.Title
			} else {
				targetName = st.TargetSessionID
			}
		}
		chosenTitle = tr.DispatchDoneExisting(targetName)
	case "new":
		ic = icons.SquarePen
		chosenTitle = tr.DispatchDoneNew()
	case "here":
		ic = icons.MessageSquare
		chosenTitle = tr.DispatchDoneHere()
	}

	canJump := st.TargetSessionID != "" && (st.Destination == "new" || st.Destination == "existing")
	if canJump {
		targetID := st.TargetSessionID
		targetLabel := strings.TrimSpace(st.TargetTitle)
		if targetLabel == "" {
			targetLabel = title
		}
		btn := ui.ButtonBase(c.Key(cardKey+"-jump-"+targetID)).FillWidth().Height(28).
			Padding(0, theme.Space6).Radius(pal.RSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).
			Label(tr.DispatchOpenSessionTip() + ": " + targetLabel)
		bg := ui.Transparent
		if btn.Hovered() {
			bg = pal.CardHover
		}
		pal.Hover(btn.Background(bg))
		btn.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Icon(c, ic).Size(13, 13).TextColor(pal.InkMuted).Shrink(0)
				ui.Text(c, chosenTitle).FontSize(theme.FontSmall).TextColor(pal.Ink).SingleLine().Shrink(0)
				ui.Text(c, title).FontSize(theme.FontSmall).TextColor(pal.InkMuted).SingleLine().Grow(1).MinWidth(0)
				ui.Icon(c, icons.Chevron).Size(12, 12).TextColor(pal.InkFaint).Shrink(0)
			})
		})
		btn.OnClick(func() { p.openSession(targetID) })
		return
	}

	ui.Row(c.Key(cardKey+"-done")).FillWidth().Height(26).Padding(0, theme.Space6).
		AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
		ui.Icon(c, ic).Size(13, 13).TextColor(pal.InkMuted).Shrink(0)
		ui.Text(c, chosenTitle).FontSize(theme.FontSmall).TextColor(pal.Ink).SingleLine().Shrink(0)
		ui.Text(c, title).FontSize(theme.FontSmall).TextColor(pal.InkMuted).SingleLine().Grow(1).MinWidth(0)
	})
}
