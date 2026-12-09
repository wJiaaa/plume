// dispatch_card.go 实现对齐 Electron DispatchCard 的交办提案卡：待选态为一列 34px 整行去处（含开新会话行尾内联送回开关与模型选择），选定后收束为单行过程行。
package sidechat

import (
	"context"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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
func (p *Plugin) BuildDeliveryRow(_ theme.Palette, _ locales.Messages, _ stateplugins.DeliveryRowReq) {
}

type dispatchViewPhase struct {
	enabled     bool
	dest        string
	targetID    string
	targetTitle string
	running     bool
	failed      bool
	errText     string
	peerKey     string
}

func peerListSignature(peers []string) string {
	return strings.Join(peers, "\x00")
}

// BuildToolCard 在侧边聊天转录中渲染对齐 Electron 的提案卡（待选为整行列表，选定后收束为单行过程行）。
func (p *Plugin) BuildToolCard(pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	if !p.enabled.Load() {
		return
	}
	tr := msgFor(m)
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
	stRev := st.ensureRev()
	revSig := p.mountUISignal()

	title := payload.Title
	if title == "" {
		title = tr.DispatchCardBadge()
	}

	phaseMemo := ui.NewMemo(func() dispatchViewPhase {
		_ = revSig.Get()
		_ = stRev.Get()
		if p.app != nil {
			_ = p.app.Signals.Watch(kit.DomainChat)
		}
		if !p.enabled.Load() {
			return dispatchViewPhase{}
		}
		ph := dispatchViewPhase{
			enabled:     true,
			dest:        st.Destination,
			targetID:    st.TargetSessionID,
			targetTitle: st.TargetTitle,
		}
		if st.Destination == "" {
			peers := p.listSideChatSpawnedSessions(context.Background(), payload.ChildID)
			if len(peers) > 0 {
				parts := make([]string, 0, len(peers))
				for _, peer := range peers {
					parts = append(parts, peer.ID+":"+peer.Title)
				}
				ph.peerKey = peerListSignature(parts)
			}
			return ph
		}
		if st.Destination == "new" {
			ph.running, ph.failed, ph.errText = p.inspectDispatchedNewSession(st)
		}
		return ph
	})

	ui.DynamicOn(phaseMemo.Get, func(ph dispatchViewPhase) {
		if !ph.enabled {
			return
		}
		if ph.dest != "" {
			p.buildResolvedDispatchRow(pal, tr, cardKey, title, st, ph)
			return
		}
		p.buildPendingDispatchCard(pal, m, tr, cardKey, title, payload, st, stRev)
	})
}

func (p *Plugin) buildPendingDispatchCard(
	pal theme.Palette,
	m locales.Messages,
	tr sideMessages,
	cardKey, title string,
	payload sidechatdomain.DispatchCardPayload,
	st *dispatchCardUIState,
	stRev *ui.Signal[uint64],
) {
	ui.Column().Key(cardKey).Style(
		s.Width(s.Fill), s.MaxWidth(420), s.Radius(pal.RCard),
		s.Background(pal.Card.Alpha(0.30)), s.BorderWidth(1), s.BorderColor(pal.Line), s.Padding(10, 12),
	).Children(func() {
		ui.Row().Key(cardKey+"-hdr").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Icon(icons.Forward).Style(s.Width(14), s.Height(14), s.TextColor(pal.InkMuted), s.NoShrink(true))
			ui.Text(title).Style(
				s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
				s.TextColor(pal.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
		})
		if inst := strings.TrimSpace(payload.Instruction); inst != "" {
			ui.Text(inst).Style(
				s.Margin(2, 0, 0, 0), s.FontSize(theme.FontCaption),
				s.LineHeight(1.45), s.TextColor(pal.InkMuted), s.MaxLines(3),
			).Tooltip(inst)
		}
		p.buildDispatchDestinations(pal, m, tr, cardKey, payload, st, stRev)
	})

	p.buildModelPickerPopover(pal, cardKey+"-model-pop", &st.mp, func() string {
		_ = stRev.Get()
		return st.ModelID
	}, tr.DispatchModelInherit(), func(id string) {
		st.ModelID = id
		st.bump()
	}, func() {
		st.bump()
	})

	kit.PopoverHost(pal, func() bool {
		_ = stRev.Get()
		return st.EffortMenuOpen
	}, kit.PopoverHostOptions{}, func() {
		p.buildEffortPickerPopover(pal, m, cardKey+"-effort-pop", st.effortAnchor, st.ThinkingEffort, tr.DispatchEffortInherit(), func(eff string) {
			st.ThinkingEffort = eff
			st.EffortMenuOpen = false
			st.bump()
		}, func() {
			st.EffortMenuOpen = false
			st.bump()
		})
	})
}

func (p *Plugin) buildDispatchDestinations(
	pal theme.Palette,
	m locales.Messages,
	tr sideMessages,
	cardKey string,
	payload sidechatdomain.DispatchCardPayload,
	st *dispatchCardUIState,
	stRev *ui.Signal[uint64],
) {
	spawnedPeers := p.listSideChatSpawnedSessions(context.Background(), payload.ChildID)
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion())
	anyBusy := func() bool {
		_ = stRev.Get()
		return st.BusyDest != ""
	}
	isBusy := func(dest string) func() bool {
		return func() bool {
			_ = stRev.Get()
			return st.BusyDest == dest
		}
	}

	ui.Column().Key(cardKey+"-dests").Style(
		s.Width(s.Fill), s.Margin(theme.Space10, 0, 0, 0), s.Gap(theme.Space4),
	).Children(func() {
		// 1. 交给主会话
		buildDispatchDestRow(pal, cardKey+"-to-main", icons.Forward, tr.DispatchToMain(), tr.DispatchToMainTip(), isBusy("main"), anyBusy, reduced, nil, func() {
			p.dispatchToMain(payload, st)
		})

		// 2. 仅列出由当前这段侧边聊天打开且未归档的会话；点击向当前侧边聊天发消息触发 send_to_session。
		for _, peer := range spawnedPeers {
			target := peer
			peerTitle := strings.TrimSpace(target.Title)
			if peerTitle == "" {
				peerTitle = target.ID
			}
			buildDispatchDestRow(pal, cardKey+"-peer-"+target.ID, icons.Repeat, tr.DispatchContinue(peerTitle), tr.DispatchContinueTip(), isBusy("existing:"+target.ID), anyBusy, reduced, nil, func() {
				p.dispatchToExistingPeer(target, payload, st, tr)
			})
		}

		// 3. 开新会话（行尾内联「做完送回」、模型选择与思考档位选择）
		p.buildNewSessionDestRow(pal, m, tr, cardKey, payload, st, stRev, anyBusy, reduced)

		// 4. 在这里做
		buildDispatchDestRow(pal, cardKey+"-do-here", icons.MessageCircle, tr.DispatchDoHere(), tr.DispatchDoHereTip(), isBusy("here"), anyBusy, reduced, nil, func() {
			p.dispatchDoHere(payload, st)
		})
	})
}

func (p *Plugin) buildNewSessionDestRow(
	pal theme.Palette,
	m locales.Messages,
	tr sideMessages,
	cardKey string,
	payload sidechatdomain.DispatchCardPayload,
	st *dispatchCardUIState,
	stRev *ui.Signal[uint64],
	disabledFn func() bool,
	reduced bool,
) {
	enabledFn := func() bool { return !disabledFn() }
	reportOn := func() bool {
		_ = stRev.Get()
		return st.ReportBack
	}
	mdlOpenSig := st.mp.OpenSignal()

	buildDispatchDestRow(pal, cardKey+"-to-new", icons.SquarePen, tr.DispatchToNew(), tr.DispatchToNewTip(), func() bool {
		_ = stRev.Get()
		return st.BusyDest == "new"
	}, disabledFn, reduced, func() {
		ui.Row().Key(cardKey+"-new-controls").Style(s.NoShrink(true), s.Align(s.Center), s.Gap(2)).Children(func() {
			// 做完送回开关（图标按钮，对齐 Electron ComposerToggle size="sm" 26×26 iconOnly）
			repBtn := ui.ButtonBase().Key(cardKey+"-report-back").Group().Style(
				s.Width(26), s.Height(26), s.Radius(pal.RBtn),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.Background(s.Transparent),
				s.When(reportOn, s.Background(pal.AccentDim)),
				s.When(func() bool { return enabledFn() && !reportOn() },
					s.Cursor(s.CursorPointer), s.Hover(s.Background(pal.Elevated)),
				),
				s.When(func() bool { return enabledFn() && reportOn() },
					s.Cursor(s.CursorPointer), s.Hover(s.Background(pal.Accent.Alpha(0.15))),
				),
			).Label(tr.DispatchReportBack()).Tooltip(func() string {
				if reportOn() {
					return tr.DispatchReportBackOnTip()
				}
				return tr.DispatchReportBackOffTip()
			}).Disabled(disabledFn)
			pal.Hover(repBtn).Children(func() {
				ui.Icon(icons.CornerDownLeft).Style(
					s.Width(16), s.Height(16), s.TextColor(pal.InkFaint),
					s.When(reportOn, s.TextColor(pal.Accent)),
					s.When(func() bool { return enabledFn() && !reportOn() }, s.GroupHover(s.TextColor(pal.Ink))),
					theme.HoverAttr(pal.Animating),
				)
			})
			repBtn.OnClick(func() {
				if !disabledFn() {
					st.ReportBack = !st.ReportBack
					st.bump()
				}
			})

			// 模型选择按钮（对齐 Electron ui.ModelControls：厂商标 + Ink 字色 + 下拉箭头）
			mdlBtn := ui.ButtonBase().Key(cardKey+"-model-select").Style(
				s.Height(26), s.Padding(0, 6), s.Radius(pal.RBtn),
				s.Align(s.Center), s.Shrink(1), s.MinWidth(0), s.Background(s.Transparent),
				s.When(enabledFn, s.Cursor(s.CursorPointer), s.Hover(s.Background(pal.CardHover))),
				s.When(func() bool { return enabledFn() && mdlOpenSig.Get() }, s.Background(pal.CardHover)),
			).Label(func() string {
				_ = stRev.Get()
				return p.modelDisplayLabel(st.ModelID, tr.DispatchModelInherit())
			}).Tooltip(tr.DispatchModelLabel()).Disabled(disabledFn).Ref(&st.mp.Anchor)
			pal.Hover(mdlBtn).Children(func() {
				ui.DynamicOn(stRev.Get, func(uint64) {
					modelDisplay := p.modelDisplayLabel(st.ModelID, tr.DispatchModelInherit())
					mdlInfo, hasMdl := p.resolveDispatchModelInfo(st.ModelID)
					ui.Row().Style(s.Align(s.Center), s.Gap(3), s.MinWidth(0)).Children(func() {
						if hasMdl {
							kit.BuildModelBrandIcon(kit.BrandOfModel(mdlInfo.ModelID, mdlInfo.Name), 12, pal)
						}
						ui.Text(modelDisplay).Style(
							s.FontSize(12.5), s.TextColor(pal.Ink),
							s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(96),
						)
						ui.Icon(icons.ChevronDown).Style(s.Width(12), s.Height(12), s.TextColor(pal.InkMuted), s.NoShrink(true))
					})
				})
			})
			mdlBtn.OnClick(func() {
				if !disabledFn() {
					st.EffortMenuOpen = false
					st.mp.Toggle()
					st.bump()
				}
			})

			// 思考档位选择按钮（对齐 Electron EffortTrigger：Brain 图标 + Ink 字色 + 下拉箭头）
			effBtn := ui.ButtonBase().Key(cardKey+"-effort-select").Style(
				s.Height(26), s.Padding(0, 6), s.Radius(pal.RBtn),
				s.Align(s.Center), s.NoShrink(true), s.Background(s.Transparent),
				s.When(enabledFn, s.Cursor(s.CursorPointer), s.Hover(s.Background(pal.CardHover))),
				s.When(func() bool {
					_ = stRev.Get()
					return enabledFn() && st.EffortMenuOpen
				}, s.Background(pal.CardHover)),
			).Label(func() string {
				_ = stRev.Get()
				return p.effortDisplayLabel(st.ThinkingEffort, tr, m)
			}).Tooltip(tr.DispatchEffortLabel()).Disabled(disabledFn).Ref(&st.effortAnchor)
			pal.Hover(effBtn).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
					ui.Icon(icons.Brain).Style(s.Width(13), s.Height(13), s.TextColor(pal.Ink), s.NoShrink(true))
					ui.Text(func() string {
						_ = stRev.Get()
						return p.effortDisplayLabel(st.ThinkingEffort, tr, m)
					}).Style(s.FontSize(12.5), s.TextColor(pal.Ink), s.SingleLine(true), s.MaxWidth(64))
					ui.Icon(icons.ChevronDown).Style(s.Width(12), s.Height(12), s.TextColor(pal.InkMuted), s.NoShrink(true))
				})
			})
			effBtn.OnClick(func() {
				if !disabledFn() {
					st.EffortMenuOpen = !st.EffortMenuOpen
					if st.EffortMenuOpen {
						st.mp.Close()
					}
					st.bump()
				}
			})
		})
	}, func() {
		p.dispatchToNewSession(payload, st)
	})
}
