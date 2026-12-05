// dispatch_card.go 实现对齐 Electron DispatchCard 的交办提案卡：待选态为一列 34px 整行去处（含开新会话行尾内联送回开关与模型选择），选定后收束为单行过程行。
package sidechat

import (
	"context"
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
		p.buildDispatchDestinations(c, pal, m, tr, cardKey, payload, st)
	})

	if st.ModelMenuOpen {
		p.buildModelPickerPopover(c, pal, cardKey+"-model-pop", st.ModelBtnHandle, st.ModelID, tr.DispatchModelInherit(), func(id string) {
			st.ModelID = id
			st.ModelMenuOpen = false
		}, func() {
			st.ModelMenuOpen = false
		})
	}
	if st.EffortMenuOpen {
		p.buildEffortPickerPopover(c, pal, m, cardKey+"-effort-pop", st.EffortBtnHandle, st.ThinkingEffort, tr.DispatchEffortInherit(), func(eff string) {
			st.ThinkingEffort = eff
			st.EffortMenuOpen = false
		}, func() {
			st.EffortMenuOpen = false
		})
	}
}

func (p *Plugin) buildDispatchDestinations(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	tr sideMessages,
	cardKey string,
	payload sidechatdomain.DispatchCardPayload,
	st *dispatchCardUIState,
) {
	spawnedPeers := p.listSideChatSpawnedSessions(context.Background(), payload.ChildID)

	ui.Column(c.Key(cardKey+"-dests")).FillWidth().Margin(theme.Space10, 0, 0, 0).Gap(theme.Space4).Children(func() {
		// 1. 交给主会话
		buildDispatchDestRow(c, pal, cardKey+"-to-main", icons.CornerUpRight, tr.DispatchToMain(), tr.DispatchToMainTip(), nil, func() {
			p.dispatchToMain(payload, st)
			c.Invalidate()
		})

		// 2. 仅列出由当前这段侧边聊天打开且未归档的会话；点击向当前侧边聊天发消息触发 send_to_session。
		for _, peer := range spawnedPeers {
			target := peer
			peerTitle := strings.TrimSpace(target.Title)
			if peerTitle == "" {
				peerTitle = target.ID
			}
			buildDispatchDestRow(c, pal, cardKey+"-peer-"+target.ID, icons.Repeat, tr.DispatchContinue(peerTitle), tr.DispatchContinueTip(), nil, func() {
				p.dispatchToExistingPeer(target, payload, st, tr)
				c.Invalidate()
			})
		}

		// 3. 开新会话（行尾内联「做完送回」、模型选择与思考档位选择）
		p.buildNewSessionDestRow(c, pal, m, tr, cardKey, payload, st)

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
	m locales.Messages,
	tr sideMessages,
	cardKey string,
	payload sidechatdomain.DispatchCardPayload,
	st *dispatchCardUIState,
) {
	modelDisplay := p.modelDisplayLabel(st.ModelID, tr.DispatchModelInherit())
	effortDisplay := p.effortDisplayLabel(st.ThinkingEffort, tr, m)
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
				ui.Text(c, modelDisplay).FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine().MaxWidth(96)
			})
			mdlBtn.OnClick(func() {
				st.ModelMenuOpen = !st.ModelMenuOpen
				if st.ModelMenuOpen {
					st.EffortMenuOpen = false
				}
				c.Invalidate()
			})

			// 思考档位选择按钮
			effBtn := ui.ButtonBase(c.Key(cardKey+"-effort-select")).Height(24).Padding(0, theme.Space6).
				Radius(pal.RSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).Shrink(0).
				Label(effortDisplay).Tooltip(tr.DispatchEffortLabel()).Bind(&st.EffortBtnHandle)
			effBg := ui.Transparent
			if st.EffortMenuOpen || effBtn.Hovered() {
				effBg = pal.Elevated
			}
			pal.Hover(effBtn.Background(effBg))
			effBtn.Children(func() {
				ui.Text(c, effortDisplay).FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine().MaxWidth(72)
			})
			effBtn.OnClick(func() {
				st.EffortMenuOpen = !st.EffortMenuOpen
				if st.EffortMenuOpen {
					st.ModelMenuOpen = false
				}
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

	running, failed, errText := false, false, ""
	if st.Destination == "new" {
		running, failed, errText = p.inspectDispatchedNewSession(st)
	}
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))
	icCol := pal.InkMuted
	titleCol := pal.Ink
	statusText := ""
	statusCol := pal.InkMuted
	if running {
		icCol = pal.Accent
		statusText = tr.DispatchStatusRunning()
		statusCol = pal.Accent
	} else if failed {
		ic = icons.TriangleAlert
		icCol = pal.Danger
		titleCol = pal.Danger
		statusText = tr.DispatchStatusFailed()
		if errText != "" {
			statusText += " · " + errText
		}
		statusCol = pal.Danger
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
			Label(tr.DispatchOpenSessionTip() + ": " + targetLabel).Clip()
		if errText != "" {
			btn.Tooltip(errText)
		}
		bg := ui.Transparent
		if failed {
			bg = pal.Danger.Alpha(0.10)
			btn.Border(1, pal.Danger.Alpha(0.45))
		}
		if btn.Hovered() {
			bg = pal.CardHover
		}
		pal.Hover(btn.Background(bg))
		btn.Children(func() {
			if running {
				buildRunningShimmerOverlay(c, pal, cardKey+"-shimmer", reduced)
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Icon(c, ic).Size(13, 13).TextColor(icCol).Shrink(0)
				ui.Text(c, chosenTitle).FontSize(theme.FontSmall).TextColor(titleCol).SingleLine().Shrink(0)
				ui.Text(c, title).FontSize(theme.FontSmall).TextColor(pal.InkMuted).SingleLine().Grow(1).MinWidth(0)
				if statusText != "" {
					ui.Text(c, statusText).FontSize(theme.FontCaption).TextColor(statusCol).SingleLine().MaxWidth(120)
				}
				ui.Icon(c, icons.Chevron).Size(12, 12).TextColor(pal.InkFaint).Shrink(0)
			})
		})
		btn.OnClick(func() { p.openSession(targetID) })
		return
	}

	row := ui.Row(c.Key(cardKey+"-done")).FillWidth().Height(26).Padding(0, theme.Space6).
		Radius(pal.RSM).AlignItems(ui.Center).Gap(theme.Space6)
	if failed {
		row.Background(pal.Danger.Alpha(0.10)).Border(1, pal.Danger.Alpha(0.45))
		if errText != "" {
			row.Tooltip(errText)
		}
	}
	row.Children(func() {
		ui.Icon(c, ic).Size(13, 13).TextColor(icCol).Shrink(0)
		ui.Text(c, chosenTitle).FontSize(theme.FontSmall).TextColor(titleCol).SingleLine().Shrink(0)
		ui.Text(c, title).FontSize(theme.FontSmall).TextColor(pal.InkMuted).SingleLine().Grow(1).MinWidth(0)
		if statusText != "" {
			ui.Text(c, statusText).FontSize(theme.FontCaption).TextColor(statusCol).SingleLine().MaxWidth(140)
		}
	})
}
