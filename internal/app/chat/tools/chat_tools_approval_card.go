// chat_tools_approval_card.go 渲染细线轻阶工具审批卡外壳、语义顶栏、内凹命令/Diff 预览槽与 600ms 防误触键盘门控。
package tools

import (
	"encoding/json"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// approvalShortcutCooldown 防止审批卡刚弹出瞬间用户在别处按键（Enter/Esc/N）误批或误拒（600ms 窗口）。
const (
	approvalShortcutCooldown     = 600 * time.Millisecond
	inlineApprovalCardMaxWidth   = float32(480)
	approvalKeycapHideWidth      = float32(440)
	inlineDiffPreviewHeight      = float32(200)
	inlineDiffExpandedMaxHeight  = float32(520)
	approvalCardNarrowBreakpoint = float32(380)
)

func approvalClockNow(c *ui.Context) time.Time {
	if c != nil {
		if now := c.Now(); !now.IsZero() {
			return now
		}
	}
	return time.Now()
}

// effectiveApprovalAllowAlways 依据红线保护、非工具来信约束与 AllowAlways 决定审批卡是否允许展示长期授权选项。
// 离开沙箱的申请能不能记住由审批流程核验，结果就在 AllowAlways 里，这里不再另判。
func effectiveApprovalAllowAlways(pa *state.PendingApproval) bool {
	if pa == nil || !pa.AllowFeedback {
		return false
	}
	req := pa.Req
	if req.MustAskHuman || req.BypassNonExempt {
		return false
	}
	return req.AllowAlways
}

func (a *view) buildApprovalCard(
	cp *pane.ChatPane,
	pa *state.PendingApproval,
	readSrc func() string,
	readExtra func() int,
	sid string,
	pal ui.Reader[theme.Palette],
) {
	c := ui.Current()
	req := pa.Req
	expiryReader := approvalExpirySignal(pa.ExpiresAt)
	metaStyle := approvalCardMetaStyle(pal)
	feedbackOpen := ui.NewSignal(false)
	feedbackText := ui.NewSignal("")
	feedbackFocused := ui.NewSignal(false)
	feedbackFocusTarget := ui.NewSignal("")
	splitMenuOpen := ui.NewSignal(false)
	var feedbackInput ui.Element
	var allowOnceBtn ui.Element

	card := ui.Column().Key(paneScopedKey(cp, "approval-card-"+req.ID)).Focusable()
	a.styleRequestCard(card, cp, inlineApprovalCardMaxWidth, func() string { return locales.ApprovalDialogLabel(req.Title) })
	cardSize := card.Size()
	winSize := c.Size()
	estCardW := func() float32 {
		if w := cardSize.Get().Width; w > 0 {
			return w
		}
		avail := winSize.Get().Width
		if cp != nil {
			_ = cp.EnsureStageW().Get()
			if cp.StageW > 0 {
				avail = cp.StageW
			}
		}
		if a.inlineMode && avail > 0 {
			pl, pr := kit.ChatColumnInsets(avail, a.app.ChatMaxWidth())
			avail = max(0, avail-pl-pr)
			if avail > inlineApprovalCardMaxWidth {
				avail = inlineApprovalCardMaxWidth
			}
		}
		return avail
	}
	isNarrow := ui.NewMemo(func() bool {
		w := estCardW()
		return w > 0 && w < approvalCardNarrowBreakpoint
	})
	showKeysMemo := ui.NewMemo(func() bool {
		w := estCardW()
		return w <= 0 || w >= approvalKeycapHideWidth
	})

	card.Children(func() {
		a.buildApprovalCardHeader(cp, pa, readSrc, readExtra, expiryReader, metaStyle, isNarrow, pal)
		a.buildApprovalCardBody(
			cp, pa, sid, pal, isNarrow, showKeysMemo,
			feedbackOpen, feedbackText, feedbackFocused, feedbackFocusTarget, splitMenuOpen,
			&feedbackInput, &allowOnceBtn,
		)
	})
	a.registerApprovalCardShortcuts(
		cp, pa, sid, card,
		feedbackOpen, feedbackFocused, feedbackFocusTarget, splitMenuOpen,
		&feedbackInput, &allowOnceBtn,
	)
}

func (a *view) buildApprovalCardHeader(
	cp *pane.ChatPane,
	pa *state.PendingApproval,
	readSrc func() string,
	readExtra func() int,
	expiryReader ui.Reader[string],
	metaStyle s.Attr,
	isNarrow ui.Reader[bool],
	pal ui.Reader[theme.Palette],
) {
	req := pa.Req
	protected := a.isProtectedRequestCard(pa)
	leadIcon := ToolSemanticIcon(req.ToolName)
	if protected {
		leadIcon = icons.ShieldAlert
	} else if pa.DiffDoc != nil {
		leadIcon = icons.FileCode
	}
	iconColor := palIcon(pal)
	if protected {
		iconColor = theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Danger })
	}
	ui.Row().Key(paneScopedKey(cp, "approval-head-"+req.ID)).Style(
		s.Width(s.Fill),
		s.NoShrink(true),
		s.Gap(8),
		s.Align(s.Center),
		s.Dynamic(func() s.Attr {
			if isNarrow.Get() {
				return s.Padding(10, 12, 9, 12)
			}
			return s.Padding(12, 16, 10, 16)
		}),
	).Children(func() {
		ui.Icon(leadIcon).Style(s.Width(14), s.Height(14), s.TextColor(iconColor), s.NoShrink(true))
		ui.Text(req.Title).Style(
			s.FontSize(theme.FontTitle),
			s.FontWeight(theme.WeightMedium),
			s.LineHeight(1.38),
			s.TextColor(s.Palette.Text),
			s.MaxLines(2),
			s.Grow(1),
			s.MinWidth(0),
		)
		buildApprovalSourceBadge(paneScopedKey(cp, "approval-src-"+req.ID), readSrc)
		renderExpiryMetaText(expiryReader, metaStyle)
		a.renderQueuedMoreMeta(paneScopedKey(cp, "approval-more-"+req.ID), readExtra, pal)
	})
	renderInlineHairlineDivider(pal, func() float32 {
		if isNarrow.Get() {
			return 12
		}
		return 16
	})
}

func (a *view) buildApprovalCardBody(
	cp *pane.ChatPane,
	pa *state.PendingApproval,
	sid string,
	pal ui.Reader[theme.Palette],
	isNarrow ui.Reader[bool],
	showKeys ui.Reader[bool],
	feedbackOpen *ui.Signal[bool],
	feedbackText *ui.Signal[string],
	feedbackFocused *ui.Signal[bool],
	feedbackFocusTarget *ui.Signal[string],
	splitMenuOpen *ui.Signal[bool],
	feedbackInput *ui.Element,
	allowOnceBtn *ui.Element,
) {
	c := ui.Current()
	req, reqID := pa.Req, pa.Req.ID
	allowAlways := effectiveApprovalAllowAlways(pa)
	decide := func(verdict agent.ApprovalVerdict, feedback string) {
		splitMenuOpen.Set(false)
		a.decideApproval(cp, reqID, sid, agent.ApprovalDecision{
			Verdict:  verdict,
			Feedback: strings.TrimSpace(feedback),
			Source:   agent.SourceHuman,
		})
	}

	renderContent := func() {
		ui.Column().Style(
			s.Width(s.Fill),
			s.Gap(10),
			s.Dynamic(func() s.Attr {
				if isNarrow.Get() {
					return s.Padding(10, 12, 8, 12)
				}
				return s.Padding(12, 16, 10, 16)
			}),
		).Children(func() {
			if a.isProtectedRequestCard(pa) {
				ui.Row().Style(
					s.Width(s.Fill), s.Padding(7, 10), s.Gap(7), s.Align(s.Center), s.BorderWidth(1),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(
							s.Radius(cur.RSM),
							s.Background(cur.Danger.Alpha(theme.Lerp(0.07, 0.12, cur.DarkMix))),
							s.BorderColor(cur.Danger.Alpha(theme.Lerp(0.24, 0.34, cur.DarkMix))),
						)
					}),
				).Children(func() {
					ui.Icon(icons.ShieldAlert).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.Danger), s.NoShrink(true))
					ui.Text(func() string { return locales.In(c.Locale()).ApprovalProtectedFocusHint() }).Style(
						s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.Danger), s.Grow(1), s.MinWidth(0),
					)
				})
			}
			if sum := approvalShownSummary(req, pa.DiffDoc != nil); sum != "" {
				ui.Text(sum).Style(s.FontSize(theme.FontControl), s.LineHeight(1.48), s.TextColor(s.Palette.TextMuted))
			}
			if req.Reason != "" && strings.TrimSpace(req.Reason) != strings.TrimSpace(req.Detail) {
				ui.Text(req.Reason).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(palFaint(pal)))
			}
			a.buildApprovalCardDetailContent(cp, pa, pal)
		})
	}

	if a.inlineMode {
		// 消息流内联卡片严禁嵌套独立滚动条，正文档位自然撑开（命令与长 Diff 通过就地展开控制高度）。
		renderContent()
	} else {
		winSize := c.Size()
		maxBodyLen := func() s.Length {
			return s.Px(clampApprovalCardScrollMaxH(winSize.Get().Height, cp, 240, feedbackOpen.Get()))
		}
		scrollWrap := layout.NativeScroll(paneScopedKey(cp, "approval-body-scroll-"+req.ID), nil, layout.NativeScrollOptions{
			FitContent: true, GuardNested: true, TopInset: 2,
			BottomInset:    func() float32 { return 4 },
			EdgeFadeColor:  func() s.Color { return pal.Get().Float },
			EdgeFadeHeight: 16,
			OnScrollElement: func(sc ui.Element) {
				sc.Style(s.MaxHeight(maxBodyLen))
			},
		}, renderContent)
		scrollWrap.Style(s.MaxHeight(maxBodyLen))
	}

	if pa.AllowFeedback {
		a.buildApprovalFeedbackBox(cp, pa, pal, isNarrow, feedbackOpen, feedbackText, feedbackFocused, feedbackFocusTarget, feedbackInput, decide)
	}
	a.buildApprovalCardActions(cp, pa, pal, isNarrow, showKeys, allowAlways, feedbackOpen, feedbackFocusTarget, splitMenuOpen, allowOnceBtn, decide)
}

func (a *view) buildApprovalCardDetailContent(cp *pane.ChatPane, pa *state.PendingApproval, pal ui.Reader[theme.Palette]) {
	c, req := ui.Current(), pa.Req
	if pa.DiffDoc != nil {
		ds := newInlineDiffState(pa.DiffDoc)
		curP := pal.Peek()
		ui.Untrack(func() struct{} {
			ds.Indicators = a.app.Prefs.DiffIndicators()
			ds.Theme = chatmd.PlumeEditorTheme(a.app, curP, curP.Shell)
			ds.Font = editor.Font{
				Family: a.app.ResolvedCodeFont(),
				Size:   max(float32(11.5), a.app.Prefs.CodeFontSizeValue()-1),
			}
			ds.LineHeight = a.app.Prefs.CodeLineHeightValue()
			return struct{}{}
		})
		if theme.IsBound() {
			// 因为 StaticReader / ThemedBox 作用域内色板静态不可变，所以通过 theme.WatchOn 跳过无效 Watch 避免 StaticEffects；
			// 过渡动画期间按量化 DarkMix 步进节流，避免换肤 60fps 每帧触发 ds.Refresh()。
			firstSync, lastMix := true, theme.QuantizedDarkMix(curP.DarkMix)
			theme.WatchOn(pal, func(cur, _ theme.Palette) {
				if firstSync {
					firstSync = false
					return
				}
				mix := theme.QuantizedDarkMix(cur.DarkMix)
				if cur.Animating && mix == lastMix {
					return
				}
				lastMix = mix
				ds.Theme = ui.Untrack(func() *editor.Theme { return chatmd.PlumeEditorTheme(a.app, cur, cur.Shell) })
				ds.Refresh()
			})
		}
		diffExpanded := ui.NewSignal(false)
		isLongDiff := !pa.DiffFits || max(strings.Count(req.DiffOld, "\n"), strings.Count(req.DiffNew, "\n")) > 10
		ui.Column().Key(paneScopedKey(cp, "approval-diffbox-"+req.ID)).Style(
			s.Width(s.Fill), s.Overflow(s.Clip), s.BorderWidth(1),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Radius(cur.RSM),
					s.BorderColor(inlineWellBorder(cur)),
					s.Background(chatmd.PlumeEditorTheme(a.app, cur, inlineWellSurface(cur)).Background),
				)
			}),
		).Children(func() {
			if !isLongDiff {
				ui.Box().Style(s.Width(s.Fill), s.MaxHeight(220)).Children(func() {
					kit.DiffView(ds).Key(paneScopedKey(cp, "approval-diff-"+req.ID)).Style(s.Width(s.Fill))
				})
				return
			}
			if !a.inlineMode {
				ui.Box().Style(s.Width(s.Fill), s.Height(inlineDiffPreviewHeight)).Children(func() {
					kit.DiffView(ds).Key(paneScopedKey(cp, "approval-diff-"+req.ID)).Style(s.Width(s.Fill), s.Height(s.Fill))
				})
				return
			}
			// 消息流内联模式不在卡片内嵌套独立滚动条：默认展示 200px 预览，支持就地展开/收起。
			ui.Box().Style(s.Width(s.Fill), s.Overflow(s.Clip), s.Dynamic(func() s.Attr {
				if diffExpanded.Get() {
					return s.MaxHeight(inlineDiffExpandedMaxHeight)
				}
				return s.MaxHeight(inlineDiffPreviewHeight)
			})).Children(func() {
				kit.DiffView(ds).Key(paneScopedKey(cp, "approval-diff-"+req.ID)).Style(s.Width(s.Fill))
			})
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:       paneScopedKey(cp, "approval-diff-toggle-"+req.ID),
				Tone:      primitive.ToneBare,
				FillWidth: true,
				Justify:   s.Center,
				Padding:   s.Padding(6, 10),
				Label: func() string {
					m := locales.In(c.Locale())
					if diffExpanded.Get() {
						return m.ApprovalDiffCollapse()
					}
					return m.ApprovalDiffExpand()
				},
				ExtraStyle: []s.Attr{
					s.BorderWidth(1, 0, 0, 0),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(
							s.BorderColor(inlineHairline(cur)),
							s.Background(s.Transparent),
							s.Hover(s.Background(cur.CardHover)),
							theme.HoverAttr(cur.Animating),
						)
					}),
				},
				OnClick: func() { diffExpanded.Set(!diffExpanded.Peek()) },
				Children: func(_ primitive.InteractiveState) {
					ui.Text(func() string {
						m := locales.In(c.Locale())
						if diffExpanded.Get() {
							return m.ApprovalDiffCollapse()
						}
						return m.ApprovalDiffExpand()
					}).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted))
				},
			})
		})
		return
	}
	if req.Detail == "" {
		return
	}
	if req.ToolName == "bash" {
		a.buildCommandCodeBox(paneScopedKey(cp, "approval-cmd-"+req.ID), req.Detail, true)
		return
	}
	if d := strings.TrimSpace(req.Detail); strings.HasPrefix(d, "{") || strings.HasPrefix(d, "[") {
		a.buildJSONCodeBox(paneScopedKey(cp, "approval-json-"+req.ID), json.RawMessage(req.Detail), true)
		return
	}
	ui.Box().Key(paneScopedKey(cp, "approval-detail-"+req.ID)).Style(
		s.Width(s.Fill), s.MinWidth(0), s.Overflow(s.Clip), s.Padding(9, 12), s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RSM), s.Background(inlineWellSurface(cur)), s.BorderColor(inlineWellBorder(cur)))
		}),
	).Children(func() {
		ui.Text(strings.TrimSpace(req.Detail)).Style(
			s.Width(s.Fill), s.MinWidth(0),
			s.Dynamic(func() s.Attr { return s.Font(a.app.ResolvedCodeFont()) }),
			s.FontSize(theme.FontCaption), s.LineHeight(1.48), s.TextColor(s.Palette.TextMuted),
		).Selectable()
	})
}

// registerApprovalCardShortcuts 绑定审批卡键盘快捷键并施加两项硬防误触门控：
//  1. 卡片首次展示后的 600ms 冷却期内忽略快捷键（Enter/Cmd+Enter/Shift+Cmd+Enter/Esc/N），防止弹窗弹出瞬间承接用户旧按键；
//  2. 受保护红线卡（BypassNonExempt / MustAskHuman / IsEscalation）禁止卡片未获焦时单按 Enter 直接放行，
//     首次 Enter 仅将焦点移入「允许一次」按钮，冷却后二次 Enter 才确认放行。
func (a *view) registerApprovalCardShortcuts(
	cp *pane.ChatPane,
	pa *state.PendingApproval,
	sid string,
	card ui.Element,
	feedbackOpen *ui.Signal[bool],
	feedbackFocused *ui.Signal[bool],
	feedbackFocusTarget *ui.Signal[string],
	splitMenuOpen *ui.Signal[bool],
	feedbackInput *ui.Element,
	allowOnceBtn *ui.Element,
) {
	c, blocked := ui.Current(), a.swapBlocked
	allowAlways := effectiveApprovalAllowAlways(pa)
	canConsume := ui.NewMemo(func() bool {
		_ = a.app.WatchStageNav()
		_, _ = card.FocusWithin(), c.Root().FocusWithin()
		fbActive := feedbackFocused.Get() || feedbackFocusTarget.Get() == "deny-reason" || (feedbackInput != nil && *feedbackInput != (ui.Element{}) && feedbackInput.Focused())
		return !pa.Answering && !fbActive && !splitMenuOpen.Get() && (blocked == nil || !blocked.Get()) && a.canConsumeHumanCardShortcutForPane(cp) && !c.FocusTakesText()
	})
	cooldownElapsed := func() bool {
		if pa.ShownAt.IsZero() {
			return false
		}
		return approvalClockNow(c).Sub(pa.ShownAt) >= approvalShortcutCooldown
	}
	confirmOnce := func() {
		if !cooldownElapsed() {
			return
		}
		if a.isProtectedRequestCard(pa) && !card.FocusWithin() {
			if allowOnceBtn != nil && allowOnceBtn.Valid() {
				allowOnceBtn.Focus(ui.FocusOptions{FocusVisible: true})
			} else if card.Valid() {
				card.Focus(ui.FocusOptions{FocusVisible: true})
			}
			return
		}
		a.decideApproval(cp, pa.Req.ID, sid, agent.ApprovalDecision{
			Verdict: agent.VerdictAllowOnce,
			Source:  agent.SourceHuman,
		})
	}
	ui.Show(canConsume, func() {
		ui.Shortcut(0, ui.KeyEnter, confirmOnce)
		ui.Shortcut(ui.Cmd, ui.KeyEnter, confirmOnce)
		if allowAlways {
			ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyEnter, func() {
				if !cooldownElapsed() {
					return
				}
				a.decideApproval(cp, pa.Req.ID, sid, agent.ApprovalDecision{
					Verdict: agent.VerdictAllowAlways,
					Source:  agent.SourceHuman,
				})
			})
		}
		ui.Shortcut(0, ui.KeyEscape, func() {
			if !cooldownElapsed() {
				return
			}
			a.decideApproval(cp, pa.Req.ID, sid, agent.ApprovalDecision{
				Verdict: agent.VerdictDeny,
				Source:  agent.SourceHuman,
			})
		})
		if pa.AllowFeedback {
			ui.Shortcut(0, ui.KeyN, func() {
				if !cooldownElapsed() {
					return
				}
				feedbackOpen.Set(true)
				feedbackFocusTarget.Set("deny-reason")
			})
		}
	})
}
