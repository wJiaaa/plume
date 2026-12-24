// view.go 定义 transcript 包的内部视图上下文、入口构造与窗格顶部提示条。
package transcript

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	app  *state.App
	host *Host
}

func (a *view) matchToolCard(req stateplugins.ToolCardReq) bool {
	if a == nil {
		return false
	}
	if ch := a.host.Cards; ch != nil && ch.MatchToolCard != nil {
		return ch.MatchToolCard(req)
	}
	return false
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

func (a *view) watchDomains(domains ...kit.UIDomain) {
	if a == nil {
		return
	}
	for _, d := range domains {
		_ = a.app.Signals.Watch(d)
	}
}

func (a *view) paneCWD(cp *pane.ChatPane, sv *state.SessionView) string {
	if sid := paneSessionID(cp, sv); sid != "" {
		return a.app.SessionCWD(sid)
	}
	return a.app.CurrentSessionCWD()
}

func (a *view) reducedReader(r ui.Reader[theme.Palette]) func() bool {
	pr := theme.ReducedOf(r)
	return func() bool { return (a != nil && a.app.ReduceMotion()) || pr() }
}

func (a *view) getErrorText() string {
	if a == nil {
		return ""
	}
	return a.app.ErrorText
}

func (a *view) clearErrorText() {
	if a != nil {
		a.app.ErrorText = ""
	}
}

func (a *view) setChatPaneHandle(el ui.Element) {
	if a != nil {
		a.app.ChatPaneHandle = el
	}
}

func (a *view) addQuoteForPane(cp *pane.ChatPane, rawText, from string) {
	if cp == nil {
		cp = a.app.ActivePane()
	}
	if cp == nil || (cp.IsPrimary() && !a.app.Composer.Panes.IsSplit()) {
		if a.host.AddQuote != nil {
			a.host.AddQuote(rawText, from)
			return
		}
		if cp == nil {
			return
		}
	}
	text := strings.TrimSpace(rawText)
	if text == "" {
		return
	}
	comp := cp.EnsureComposer()
	comp.NextQuoteID++
	comp.Quotes = append(comp.Quotes, state.DraftQuote{Id: fmt.Sprintf("%s-q-%d", cp.ID, comp.NextQuoteID), Text: text, From: from, PendingInsert: true})
	if comp.InputHandle.Valid() {
		comp.InputHandle.Focus()
	}
	a.app.Signals.Notify(kit.DomainComposer)
	if cp.IsPopout() && cp.SessionID != "" && a.host.SyncSessionWindowDraft != nil {
		a.host.SyncSessionWindowDraft(cp.SessionID)
	}
}

func (cp *ChildPane) bindVisibilityAndClaim(
	a *state.App,
	entry *childPaneEntry,
	id string,
	chatPane *pane.ChatPane,
	opts ChildPaneOptions,
	canWrite bool,
) {
	entry.regGen++
	gen := entry.regGen
	compRef := &a.Composer
	applyVisible := func(vis bool) {
		effOpts := opts
		if !vis {
			effOpts.ClaimApprovals = false
		}
		cp.syncClaim(a, entry, id, effOpts)
		if vis && canWrite && !opts.Popout {
			a.RegisterVisibleChildPane(chatPane)
			return
		}
		unregisterVisibleChildPane(compRef, chatPane)
	}
	if opts.Visible == nil {
		applyVisible(true)
		if canWrite && !opts.Popout {
			// 因为重渲染会先建新节点再清理旧节点，所以按递增 regGen 守卫 OnCleanup 避免旧回调误删新注册项。
			ui.OnCleanup(func() {
				if entry.regGen == gen {
					unregisterVisibleChildPane(compRef, chatPane)
				}
			})
		}
		return
	}
	applyVisible(ui.Untrack(opts.Visible))
	first := true
	ui.Watch(opts.Visible, func(next, _ bool) {
		if first {
			first = false
			return
		}
		if entry.regGen == gen {
			applyVisible(next)
		}
	})
	ui.OnCleanup(func() {
		if entry.regGen == gen {
			applyVisible(false)
		}
	})
}

// buildMemoryUpdateHintBanner 在最近被后台整理进项目记忆的顶层会话顶部渲染可一键预览、可关闭的轻提示条。
func (a *view) buildMemoryUpdateHintBanner(cp *pane.ChatPane, readMsgs func() locales.Messages) {
	if cp != nil && cp.IsChild() {
		return
	}
	type memHintSnap struct {
		sid, summaryPath, fileName string
		ok                         bool
	}
	hintMemo := ui.NewMemo(func() memHintSnap {
		a.watchDomains(kit.DomainChat, kit.DomainPlugins)
		sid := paneSessionID(cp, a.app.CurrentView())
		if sid == "" {
			return memHintSnap{}
		}
		hint, ok := a.app.AgentRuntime.MemoryPreview.SessionHint(sid)
		return memHintSnap{sid: sid, summaryPath: hint.SummaryPath, fileName: hint.FileName, ok: ok}
	})
	ui.Show(func() bool { return hintMemo.Get().ok }, func() {
		pal := theme.Reader()
		ui.Box().Key(paneScopedKey(cp, "memory-updated-banner")).Style(
			s.Width(s.Fill),
			s.Padding(8, 16, 0, 16),
			theme.MotionAttr(motion.CollapseSpec()),
		).Children(func() {
			feedback.NoticeBar(feedback.NoticeBarSpec{
				Key:     paneScopedKey(cp, "memory-updated-notice"),
				Tone:    feedback.NoticeInfo,
				Icon:    icons.Brain,
				Compact: true,
				Text: func() string {
					sn := hintMemo.Get()
					return readMsgs().MemoryUpdatedBanner(sn.fileName)
				},
				Actions: func() {
					curP := pal.Peek()
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
						if a.host.OpenMemoryPreview != nil {
							action.Button(action.ButtonSpec{
								Key:   paneScopedKey(cp, "memory-updated-view"),
								Label: func() string { return readMsgs().MemoryUpdatedViewAction() },
								Tone:  action.ToneSecondary,
								Size:  action.SizeSM,
								OnClick: func() {
									sn := hintMemo.Peek()
									if sn.ok && a.host.OpenMemoryPreview != nil {
										a.host.OpenMemoryPreview(sn.summaryPath, sn.fileName)
									}
								},
							})
						}
						action.IconButton(action.IconSpec{
							Key:      paneScopedKey(cp, "memory-updated-dismiss"),
							Icon:     icons.Close,
							Label:    func() string { return readMsgs().CommonDismissToast() },
							Size:     24,
							IconSize: 12,
							Radius:   curP.RSM,
							OnClick: func() {
								sn := hintMemo.Peek()
								if sn.sid != "" {
									a.app.AgentRuntime.MemoryPreview.DismissSessionHint(sn.sid)
									a.app.Signals.Notify(kit.DomainChat, kit.DomainPlugins)
								}
							},
						})
					})
				},
			})
		})
	})
}

// buildChatPaneBanners 在不可压缩容器内挂载报错、管家与记忆更新提示条，并把实高读取器绑定到当前 ChatPane。
func (a *view) buildChatPaneBanners(cp *pane.ChatPane, readMsgs func() locales.Messages, pal ui.Reader[theme.Palette]) {
	bannerHost := ui.Column().Key(paneScopedKey(cp, "pane-banners")).Style(s.Width(s.Fill), s.NoShrink(true))
	bannerSize := bannerHost.Size()
	// 因为欢迎页通过同帧响应式的 LiveStageH 计算居中高度（不再优先读滞后一帧的 scSize），
	// 所以记录提示条容器的实高读取器供欢迎页扣减，并用世代号避免重挂载时旧清理覆盖新绑定。
	cp.BannerHGen++
	bannerHGen := cp.BannerHGen
	prevBannerH := cp.BannerH
	cp.BannerH = func() float32 { return bannerSize.Get().Height }
	ui.OnCleanup(func() {
		if cp.BannerHGen == bannerHGen {
			cp.BannerH = prevBannerH
		}
	})
	bannerHost.Children(func() {
		errMemo := ui.NewMemo(func() string {
			a.watchDomains(kit.DomainChat, kit.DomainOverlays)
			return a.getErrorText()
		})
		ui.Show(func() bool { return errMemo.Get() != "" }, func() {
			ui.Row().Key(paneScopedKey(cp, "error-banner")).Style(
				s.Width(s.Fill), s.Padding(8, 16), s.Gap(8), s.Align(s.Center),
				s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Danger.Alpha(0.10) })),
				theme.MotionAttr(motion.CollapseSpec()),
			).Children(func() {
				ui.Text(errMemo.Get).Style(s.FontSize(12.5), s.TextColor(palDanger(pal)), s.Grow(1), s.MinWidth(0)).Selectable()
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key: paneScopedKey(cp, "error-dismiss"), Tone: primitive.ToneBare,
					Radius: primitive.RadiusSM, Width: 22, Height: 22, Justify: s.Center,
					Label: func() string { return readMsgs().CommonDismissToast() },
					OnClick: func() {
						a.clearErrorText()
						a.app.Signals.Notify(kit.DomainChat, kit.DomainOverlays)
					},
					Children: func(_ primitive.InteractiveState) {
						ui.Icon(icons.Close).Style(s.Width(12), s.Height(12), s.TextColor(palDanger(pal)))
					},
				})
			})
		})
		stewardMemo := ui.NewMemo(func() string {
			a.watchDomains(kit.DomainChat, kit.DomainPlugins)
			if st := a.app.AgentRuntime.Steward; st.Active {
				if st.RelayNotice != "" {
					return st.RelayNotice
				}
				return readMsgs().StewardActiveNotice(st.DisplayName)
			}
			if summary, ok := a.app.FindSession(paneSessionID(cp, a.app.CurrentView())); ok && summary.Steward != "" {
				return readMsgs().SessionStewardActiveNotice(summary.Steward)
			}
			return ""
		})
		ui.Show(func() bool { return stewardMemo.Get() != "" }, func() {
			ui.Row().Key(paneScopedKey(cp, "steward-active-banner")).Style(
				s.Width(s.Fill), s.Padding(8, 16), s.Gap(8), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(s.Background(cur.Accent.Alpha(0.11)), s.BorderColor(cur.Accent.Alpha(0.28)))
				}),
				theme.MotionAttr(motion.CollapseSpec()),
			).Children(func() {
				ui.Icon(icons.ShieldCheck).Style(s.Width(14), s.Height(14), s.TextColor(palAccent(pal)), s.NoShrink(true))
				ui.Text(stewardMemo.Get).Style(s.FontSize(12.5), s.TextColor(palInk(pal)), s.Grow(1), s.MinWidth(0))
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key: paneScopedKey(cp, "steward-stop-btn"), Tone: primitive.ToneCard,
					Radius: primitive.RadiusSM, Height: 24, Padding: s.Padding(0, 10), Justify: s.Center,
					Label: func() string { return readMsgs().StewardStopButton() },
					OnClick: func() {
						if a.app.AgentRuntime.Steward.Active && a.host.StopSteward != nil {
							a.host.StopSteward()
						} else if summary, ok := a.app.FindSession(paneSessionID(cp, a.app.CurrentView())); ok && summary.Steward != "" && a.host.StopSessionSteward != nil {
							a.host.StopSessionSteward(summary.ID)
						}
					},
					Children: func(_ primitive.InteractiveState) {
						ui.Text(func() string { return readMsgs().StewardStopButton() }).Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.TextColor(palInk(pal)))
					},
				})
			})
		})
		a.buildMemoryUpdateHintBanner(cp, readMsgs)
	})
}
