// dispatch_card.go 实现对齐 Electron DispatchCard 的交办提案卡：待选态为一列 34px 整行去处（含开新会话行尾内联送回开关与模型选择），选定后收束为单行过程行。
package sidechat

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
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

	ui.Column(c.Key(cardKey)).FillWidth().MaxWidth(420).Radius(pal.RCard).
		Background(pal.Card.Alpha(0.30)).Border(1, pal.Line).Padding(10, 12).Children(func() {
		ui.Row(c.Key(cardKey + "-hdr")).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Icon(c, icons.Forward).Size(14, 14).TextColor(pal.InkMuted).Shrink(0)
			ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
				TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
		})
		if inst := strings.TrimSpace(payload.Instruction); inst != "" {
			ui.Text(c, inst).Margin(2, 0, 0, 0).
				FontSize(theme.FontCaption).LineHeight(1.45).TextColor(pal.InkMuted).MaxLines(3).Tooltip(inst)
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
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))
	anyBusy := st.BusyDest != ""

	ui.Column(c.Key(cardKey+"-dests")).FillWidth().Margin(theme.Space10, 0, 0, 0).Gap(theme.Space4).Children(func() {
		// 1. 交给主会话
		buildDispatchDestRow(c, pal, cardKey+"-to-main", icons.Forward, tr.DispatchToMain(), tr.DispatchToMainTip(), st.BusyDest == "main", anyBusy, reduced, nil, func() {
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
			buildDispatchDestRow(c, pal, cardKey+"-peer-"+target.ID, icons.Repeat, tr.DispatchContinue(peerTitle), tr.DispatchContinueTip(), st.BusyDest == "existing:"+target.ID, anyBusy, reduced, nil, func() {
				p.dispatchToExistingPeer(target, payload, st, tr)
				c.Invalidate()
			})
		}

		// 3. 开新会话（行尾内联「做完送回」、模型选择与思考档位选择）
		p.buildNewSessionDestRow(c, pal, m, tr, cardKey, payload, st, anyBusy, reduced)

		// 4. 在这里做
		buildDispatchDestRow(c, pal, cardKey+"-do-here", icons.MessageCircle, tr.DispatchDoHere(), tr.DispatchDoHereTip(), st.BusyDest == "here", anyBusy, reduced, nil, func() {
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
	busy, disabled, reduced bool,
	trailing func(),
	onPick func(),
) {
	row := ui.Row(c.Key(key)).FillWidth().Height(34).AlignItems(ui.Center).
		Padding(0, theme.Space4, 0, theme.Space10).Gap(theme.Space8).Radius(pal.RBtn)
	rowHovered := !disabled && row.Hovered()
	bg := pal.Card
	if !disabled && row.Pressed() {
		bg = pal.Elevated
	} else if rowHovered {
		bg = pal.CardHover
	}
	pal.Hover(row.Background(bg))

	row.Children(func() {
		pick := ui.ButtonBase(c.Key(key + "-pick")).Grow(1).MinWidth(0).FillHeight().
			AlignItems(ui.Center).Label(label).Tooltip(tip).Disabled(disabled)
		if !disabled {
			pick.Cursor(ui.CursorPointer)
		}
		pick.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				if busy {
					anim.DrawStatusSpinner(c, 15, pal.InkMuted, reduced)
				} else {
					ui.Icon(c, icon).Size(15, 15).TextColor(pal.InkMuted).Shrink(0)
				}
				ui.Text(c, label).FontSize(theme.FontSmall).TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
			})
		})
		if !disabled {
			pick.OnClick(onPick)
		}

		if trailing != nil {
			trailing()
			return
		}

		goOp := float32(0)
		if rowHovered || (!disabled && pick.Hovered()) {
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
	disabled, reduced bool,
) {
	modelDisplay := p.modelDisplayLabel(st.ModelID, tr.DispatchModelInherit())
	effortDisplay := p.effortDisplayLabel(st.ThinkingEffort, tr, m)
	buildDispatchDestRow(c, pal, cardKey+"-to-new", icons.SquarePen, tr.DispatchToNew(), tr.DispatchToNewTip(), st.BusyDest == "new", disabled, reduced, func() {
		ui.Row(c.Key(cardKey + "-new-controls")).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
			// 做完送回开关（图标按钮，对齐 Electron ComposerToggle size="sm" 26×26 iconOnly）
			reportTip := tr.DispatchReportBackOffTip()
			reportFg := pal.InkFaint
			reportBg := ui.Transparent
			if st.ReportBack {
				reportTip = tr.DispatchReportBackOnTip()
				reportFg = pal.Accent
				reportBg = pal.AccentDim
			}
			repBtn := ui.ButtonBase(c.Key(cardKey+"-report-back")).Size(26, 26).Radius(pal.RBtn).
				Center().Shrink(0).Label(tr.DispatchReportBack()).Tooltip(reportTip).Disabled(disabled)
			if !disabled {
				repBtn.Cursor(ui.CursorPointer)
				if repBtn.Hovered() {
					if st.ReportBack {
						reportBg = pal.Accent.Alpha(0.15)
					} else {
						reportBg = pal.Elevated
						reportFg = pal.Ink
					}
				}
			}
			pal.Hover(repBtn.Background(reportBg))
			repBtn.Children(func() {
				ui.Icon(c, icons.CornerDownLeft).Size(16, 16).TextColor(reportFg)
			})
			if !disabled {
				repBtn.OnClick(func() {
					st.ReportBack = !st.ReportBack
					c.Invalidate()
				})
			}

			// 模型选择按钮（对齐 Electron ui.ModelControls：厂商标 + Ink 字色 + 下拉箭头）
			mdlInfo, hasMdl := p.resolveDispatchModelInfo(st.ModelID)
			mdlBtn := ui.ButtonBase(c.Key(cardKey+"-model-select")).Height(26).Padding(0, 6).
				Radius(pal.RBtn).AlignItems(ui.Center).Shrink(1).MinWidth(0).
				Label(modelDisplay).Tooltip(tr.DispatchModelLabel()).Disabled(disabled).Bind(&st.ModelBtnHandle)
			mdlBg := ui.Transparent
			if !disabled {
				mdlBtn.Cursor(ui.CursorPointer)
				if st.ModelMenuOpen || mdlBtn.Hovered() {
					mdlBg = pal.CardHover
				}
			}
			pal.Hover(mdlBtn.Background(mdlBg)).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(3).MinWidth(0).Children(func() {
					if hasMdl {
						kit.BuildModelBrandIcon(c, kit.BrandOfModel(mdlInfo.ModelID, mdlInfo.Name), 12, pal)
					}
					ui.Text(c, modelDisplay).FontSize(12.5).TextColor(pal.Ink).SingleLine().Ellipsis("…").MaxWidth(96)
					ui.Icon(c, icons.ChevronDown).Size(12, 12).TextColor(pal.InkMuted).Shrink(0)
				})
			})
			if !disabled {
				mdlBtn.OnClick(func() {
					st.ModelMenuOpen = !st.ModelMenuOpen
					if st.ModelMenuOpen {
						st.EffortMenuOpen = false
					}
					c.Invalidate()
				})
			}

			// 思考档位选择按钮（对齐 Electron EffortTrigger：Brain 图标 + Ink 字色 + 下拉箭头）
			effBtn := ui.ButtonBase(c.Key(cardKey+"-effort-select")).Height(26).Padding(0, 6).
				Radius(pal.RBtn).AlignItems(ui.Center).Shrink(0).
				Label(effortDisplay).Tooltip(tr.DispatchEffortLabel()).Disabled(disabled).Bind(&st.EffortBtnHandle)
			effBg := ui.Transparent
			if !disabled {
				effBtn.Cursor(ui.CursorPointer)
				if st.EffortMenuOpen || effBtn.Hovered() {
					effBg = pal.CardHover
				}
			}
			pal.Hover(effBtn.Background(effBg)).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(3).Children(func() {
					ui.Icon(c, icons.Brain).Size(13, 13).TextColor(pal.Ink).Shrink(0)
					ui.Text(c, effortDisplay).FontSize(12.5).TextColor(pal.Ink).SingleLine().MaxWidth(64)
					ui.Icon(c, icons.ChevronDown).Size(12, 12).TextColor(pal.InkMuted).Shrink(0)
				})
			})
			if !disabled {
				effBtn.OnClick(func() {
					st.EffortMenuOpen = !st.EffortMenuOpen
					if st.EffortMenuOpen {
						st.ModelMenuOpen = false
					}
					c.Invalidate()
				})
			}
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
	ic := icons.Forward
	chosenTitle := tr.DispatchDoneMain()
	switch st.Destination {
	case "existing":
		ic = icons.Repeat
		targetName := strings.TrimSpace(st.TargetTitle)
		if targetName == "" {
			if sum, ok := p.lookupSessionUI(st.TargetSessionID); ok && strings.TrimSpace(sum.Title) != "" {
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
		ic = icons.MessageCircle
		chosenTitle = tr.DispatchDoneHere()
	}

	running, failed, errText := false, false, ""
	if st.Destination == "new" {
		running, failed, errText = p.inspectDispatchedNewSession(st)
	}
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))
	trailing := ""
	if failed {
		trailing = tr.DispatchStatusFailed()
	}
	canJump := st.TargetSessionID != "" && (st.Destination == "new" || st.Destination == "existing")

	renderInner := func(fg ui.Color) {
		ui.Row(c).AlignItems(ui.Center).Gap(6).MaxWidthPercent(100).Children(func() {
			ui.Icon(c, ic).Size(13, 13).TextColor(fg).Shrink(0)
			ui.Text(c, chosenTitle).FontSize(13).TextColor(fg).SingleLine().Shrink(0)
			if title != "" {
				ui.Box(c).Size(2, 2).Radius(1).Background(fg.Alpha(0.45)).Shrink(0)
				if running {
					anim.PlumeGlideText(c, title, 13, pal.InkFaint, pal.Ink, reduced)
				} else {
					ui.Text(c, title).FontSize(13).TextColor(fg).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				}
			}
			if trailing != "" {
				ui.Text(c, trailing).FontSize(13).TextColor(pal.Danger).Margin(0, 0, 0, 2).SingleLine().Shrink(0)
			}
			if canJump {
				ui.Icon(c, icons.Chevron).Size(12, 12).TextColor(fg.Alpha(0.80)).Shrink(0)
			}
		})
	}

	if canJump {
		targetID := st.TargetSessionID
		targetLabel := strings.TrimSpace(st.TargetTitle)
		if targetLabel == "" {
			targetLabel = title
		}
		btn := ui.ButtonBase(c.Key(cardKey + "-jump-" + targetID)).AlignSelf(ui.Start).MaxWidthPercent(100).Height(24).
			Padding(0).Radius(pal.RSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).
			Label(tr.DispatchOpenSessionTip() + ": " + targetLabel)
		if errText != "" {
			btn.Tooltip(errText)
		}
		fg := anim.ChevronHoverColor(pal, btn, "side-dispatch-fg", btn.Hovered() || btn.Focused(), pal.InkFaint, pal.InkMuted)
		pal.Hover(btn).Children(func() {
			renderInner(fg)
		})
		btn.OnClick(func() { p.openSession(targetID) })
		return
	}

	row := ui.Row(c.Key(cardKey + "-done")).AlignSelf(ui.Start).MaxWidthPercent(100).Height(24).
		AlignItems(ui.Center)
	if errText != "" {
		row.Tooltip(errText)
	}
	row.Children(func() {
		renderInner(pal.InkFaint)
	})
}
