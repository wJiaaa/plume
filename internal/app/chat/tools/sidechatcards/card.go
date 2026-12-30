// card.go 实现对话流内原生侧聊派单确认卡 BuildCard 入口与核心状态机：
// 覆盖流式准备态、工具错误回退、待确认 4 去向交办卡与 24px 落定单行流（运行扫光、冷重载重试恢复与目标会话跳转）。
package sidechatcards

import (
	"cmp"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type dispatchAttempt struct {
	destKey     string
	action      string
	target      string
	targetTitle string
	model       string
	effort      string
	reportBack  bool
}

type cardRenderMode struct {
	mode     uint8 // 0=streaming, 1=tool-error, 2=pending, 3=resolved-jump, 4=resolved-static
	targetID string
	dest     string
}

type cardController struct {
	spec        CardSpec
	host        Host
	cardKey     string
	r           ui.Reader[theme.Palette]
	scope       *modelpicker.Scope
	mounted     bool
	toolIsError bool
	toolResult  string

	pendingStreamSig *ui.Signal[bool]
	itemSig          *ui.Signal[collabdata.SideChatDispatchItem]
	peersSig         *ui.Signal[[]collabdata.SideChatPeerOption]
	busyDestSig      *ui.Signal[string]
	reportBackSig    *ui.Signal[bool]
	modelIDSig       *ui.Signal[string]
	effortSig        *ui.Signal[string]
	errTextSig       *ui.Signal[string]
	lastAttempt      *dispatchAttempt
	lastOverlayOpen  bool
}

// BuildCard 渲染对话流内原生侧边聊天派单确认卡（须在 UI 主线程调用，零 pluginapi）。
func BuildCard(spec CardSpec, host Host) {
	item, initPeers := decodeCardState(spec)
	liveHit := false
	if host.GetDispatch != nil {
		if live, ok := host.GetDispatch(item.TaskID, item.CallID); ok {
			item = mergeDispatchItem(item, live)
			liveHit = true
		}
	}
	if host.ListPeers != nil {
		initPeers = collabdata.EligiblePeers(item.ChildSessionID, host.ListPeers(item.ParentSessionID, item.ChildSessionID))
	}

	prefix := cmp.Or(strings.TrimSpace(spec.KeyPrefix), "sidechat-dispatch")
	paneSeg := collabdata.SanitizeKey(cmp.Or(strings.TrimSpace(spec.PaneID), "main"))
	idSeg := collabdata.SanitizeKey(cmp.Or(item.CallID, item.TaskID))
	cardKey := prefix + "-" + paneSeg + "-" + idSeg
	initStreaming := spec.Pending && !spec.Done && !liveHit && item.Destination == ""

	ctrl := &cardController{
		spec:             spec,
		host:             host,
		cardKey:          cardKey,
		r:                theme.Reader(),
		scope:            modelpicker.MountScope(),
		mounted:          true,
		toolIsError:      spec.IsError,
		toolResult:       strings.TrimSpace(spec.Result),
		pendingStreamSig: ui.NewSignal(initStreaming),
		itemSig:          ui.NewSignalFunc(item, collabdata.SideChatDispatchItem.Equal),
		peersSig:         ui.NewSignalFunc(initPeers, slices.Equal),
		busyDestSig:      ui.NewSignal(""),
		reportBackSig:    ui.NewSignal(true),
		modelIDSig:       ui.NewSignal(""),
		effortSig:        ui.NewSignal(""),
		errTextSig:       ui.NewSignal(""),
	}

	unsub := func() {}
	if host.WatchLocal != nil {
		if u := host.WatchLocal(ui.Current(), ctrl.refreshFromHost); u != nil {
			unsub = u
		}
	}
	ui.OnCleanup(func() {
		ctrl.mounted = false
		ctrl.syncOverlayState(false)
		unsub()
	})

	ctrl.buildRoot()
}

func (c *cardController) syncOverlayState(open bool) {
	if open == c.lastOverlayOpen {
		return
	}
	c.lastOverlayOpen = open
	if c.host.OnOverlayChange != nil {
		c.host.OnOverlayChange(open)
	}
}

func (c *cardController) refreshFromHost() {
	if !c.mounted {
		return
	}
	cur := c.itemSig.Peek()
	if c.host.GetDispatch != nil {
		if live, ok := c.host.GetDispatch(cur.TaskID, cur.CallID); ok {
			merged := mergeDispatchItem(cur, live)
			c.pendingStreamSig.Set(false)
			c.itemSig.Set(merged)
			if merged.ErrorText == "" {
				c.errTextSig.Set("")
			}
			cur = merged
		}
	}
	if c.host.ListPeers != nil {
		nextPeers := collabdata.EligiblePeers(cur.ChildSessionID, c.host.ListPeers(cur.ParentSessionID, cur.ChildSessionID))
		c.peersSig.Set(nextPeers)
	}
}

func (c *cardController) submitDispatch(att dispatchAttempt) {
	if !c.mounted || c.busyDestSig.Peek() != "" {
		return
	}
	cur := c.itemSig.Peek()
	if cur.Destination != "" && cur.Status != collabdata.DispatchFailed {
		return
	}
	if c.host.DispatchAction == nil {
		return
	}
	attCopy := att
	c.lastAttempt = &attCopy
	c.busyDestSig.Set(att.destKey)
	c.errTextSig.Set("")
	c.syncOverlayState(false)

	req := collabdata.SideChatDispatchActionRequest{
		Action:          att.action,
		CallID:          cur.CallID,
		TaskID:          cur.TaskID,
		ParentSessionID: cur.ParentSessionID,
		ChildSessionID:  cur.ChildSessionID,
		Title:           cur.Title,
		Instruction:     cur.Instruction,
		Target:          att.target,
		Model:           strings.TrimSpace(att.model),
		ThinkingEffort:  strings.TrimSpace(att.effort),
		ReportBack:      att.reportBack,
	}
	c.host.DispatchAction(req, func(res collabdata.SideChatDispatchActionResult, err error) {
		if !c.mounted {
			return
		}
		c.busyDestSig.Set("")
		if err != nil {
			c.errTextSig.Set(err.Error())
			return
		}
		c.lastAttempt = nil
		next := mergeDispatchItem(c.itemSig.Peek(), res.Item)
		if next.Destination == "" {
			switch att.action {
			case "enqueue", "main":
				next.Destination = "main"
			case "peer", "existing":
				next.Destination = "existing"
				next.TargetSessionID = cmp.Or(next.TargetSessionID, att.target)
				next.TargetTitle = cmp.Or(next.TargetTitle, att.targetTitle)
			case "new":
				next.Destination = "new"
			case "here":
				next.Destination = "here"
			}
		}
		next.ErrorText = ""
		c.pendingStreamSig.Set(false)
		c.itemSig.Set(next)
		c.errTextSig.Set("")
	})
}

func (c *cardController) buildRoot() {
	modeMemo := ui.NewMemo(func() cardRenderMode {
		it := c.itemSig.Get()
		streaming := c.pendingStreamSig.Get()
		if c.toolIsError && it.Destination == "" && it.Status == "" {
			return cardRenderMode{mode: 1}
		}
		if streaming && it.Destination == "" {
			return cardRenderMode{mode: 0}
		}
		isPending := it.Destination == "" &&
			it.Status != collabdata.DispatchDismissed &&
			it.Status != collabdata.DispatchStopped
		if isPending {
			return cardRenderMode{mode: 2}
		}
		if it.TargetSessionID != "" && (it.Destination == "new" || it.Destination == "existing") {
			return cardRenderMode{mode: 3, targetID: it.TargetSessionID, dest: it.Destination}
		}
		return cardRenderMode{mode: 4, dest: it.Destination}
	})

	ui.Column().Key(c.cardKey+"-root").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
		ui.DynamicOn(modeMemo.Get, func(rm cardRenderMode) {
			switch rm.mode {
			case 0:
				c.buildStreamingRow()
			case 1:
				c.buildToolErrorCard()
			case 2:
				c.buildPendingCard()
			case 3:
				c.buildResolvedRow(rm.targetID, rm.dest, true)
			case 4:
				c.buildResolvedRow("", rm.dest, false)
			}
		})
	})
}

func (c *cardController) buildStreamingRow() {
	reducedFn := theme.ReducedOf(c.r)
	faintCol := theme.ColorOf(c.r, palFaint)
	inkCol := theme.ColorOf(c.r, palInk)
	labelFn := func() string {
		preview := collabdata.ExtractStreamedPreview(c.spec.Input, c.spec.Partial)
		if t := cmp.Or(preview.Title, preview.Prompt, c.itemSig.Get().Title); t != "" {
			return t
		}
		return locales.SideChatDispatchPreparing()
	}

	ui.Row().Key(c.cardKey+"-streaming").Style(s.Align(s.Center), s.Gap(theme.Space6), s.Height(24)).Children(func() {
		ui.Icon(icons.Forward).Style(s.Width(13), s.Height(13), s.TextColor(faintCol), s.NoShrink(true))
		primitive.Text(primitive.TextSpec{
			Value:         labelFn,
			FontSize:      13,
			Color:         faintCol,
			GlideLitColor: inkCol,
			SingleLine:    true,
			Glide:         func() bool { return !reducedFn() },
		})
	})
}

func (c *cardController) buildToolErrorCard() {
	feedback.Banner(feedback.BannerSpec{
		Key:   c.cardKey + "-tool-error",
		Tone:  feedback.BannerDanger,
		Icon:  icons.TriangleAlert,
		Title: locales.SideChatDispatchBadge,
		Detail: func() string {
			return cmp.Or(c.itemSig.Get().ErrorText, c.toolResult)
		},
	})
}

func (c *cardController) buildPendingCard() {
	titleFn := func() string {
		return cmp.Or(c.itemSig.Get().Title, locales.SideChatDispatchBadge())
	}
	instFn := func() string {
		return c.itemSig.Get().Instruction
	}

	ui.Column().Key(c.cardKey).Style(
		s.Width(s.Fill), s.MaxWidth(420), s.BorderWidth(1), s.Padding(10, 12),
		theme.StyleOf(c.r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.Background(cur.Card.Alpha(0.30)), s.BorderColor(cur.Line))
		}),
	).Children(func() {
		ui.Row().Key(c.cardKey+"-hdr").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Icon(icons.Forward).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
			ui.Text(titleFn).Style(
				s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
				s.TextColor(s.Palette.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			)
		})

		ui.Show(func() bool { return instFn() != "" }, func() {
			ui.Text(instFn).Style(
				s.Margin(2, 0, 0, 0), s.FontSize(theme.FontCaption),
				s.LineHeight(1.45), s.TextColor(s.Palette.TextMuted), s.MaxLines(3),
			).Tooltip(instFn)
		})

		c.buildDestinationRows()
		c.buildPendingErrorNotice()
	})
}

func (c *cardController) resolvedRowLabel() string {
	it := c.itemSig.Get()
	switch it.Destination {
	case "existing":
		return locales.SideChatDispatchDoneExisting(cmp.Or(it.TargetTitle, it.TargetSessionID))
	case "new":
		return locales.SideChatDispatchDoneNew()
	case "here":
		return locales.SideChatDispatchDoneHere()
	case "main":
		return locales.SideChatDispatchDoneMain()
	default:
		if it.Status == collabdata.DispatchDismissed {
			return locales.SideChatDispatchDoneDismissed()
		}
		if it.Status == collabdata.DispatchStopped {
			return locales.SideChatDispatchDoneStopped()
		}
		return locales.SideChatDispatchDoneMain()
	}
}

func (c *cardController) buildResolvedRow(targetID, dest string, canJump bool) {
	reducedFn := theme.ReducedOf(c.r)
	ic := resolveDestIcon(dest, c.itemSig.Peek().Status)
	chosenLabelFn := c.resolvedRowLabel
	titleFn := func() string {
		return cmp.Or(c.itemSig.Get().Title, locales.SideChatDispatchBadge())
	}
	isRunningFn := func() bool {
		return c.itemSig.Get().Status == collabdata.DispatchRunning
	}
	isFailedFn := func() bool {
		it := c.itemSig.Get()
		return it.Status == collabdata.DispatchFailed || strings.TrimSpace(it.ErrorText) != ""
	}
	tipFn := func() string {
		return cmp.Or(strings.TrimSpace(c.itemSig.Get().ErrorText), strings.TrimSpace(c.errTextSig.Get()))
	}

	renderInner := func(interactive bool) {
		fgAttr := func(base, hover func(theme.Palette) s.Color) s.Attr {
			if !interactive {
				return s.TextColor(theme.ColorOf(c.r, base))
			}
			return s.Of(
				theme.StyleOf(c.r, func(cur theme.Palette) s.Attr {
					hc := hover(cur)
					return s.Of(
						s.TextColor(base(cur)),
						s.GroupHover(s.TextColor(hc)),
						s.GroupFocusWithin(s.TextColor(hc)),
					)
				}),
				theme.HoverOf(c.r),
			)
		}

		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MaxWidth(s.Percent(100))).Children(func() {
			ui.Icon(ic).Style(s.Width(13), s.Height(13), fgAttr(palFaint, palMuted), s.NoShrink(true))
			ui.Text(chosenLabelFn).Style(
				s.FontSize(13), fgAttr(palFaint, palMuted), s.SingleLine(true), s.NoShrink(true),
			)
			ui.Box().Style(
				s.Width(2), s.Height(2), s.Radius(1), s.NoShrink(true),
				theme.StyleOf(c.r, func(cur theme.Palette) s.Attr {
					if interactive {
						return s.Of(
							s.Background(cur.InkFaint.Alpha(0.45)),
							s.GroupHover(s.Background(cur.InkMuted.Alpha(0.45))),
						)
					}
					return s.Background(cur.InkFaint.Alpha(0.45))
				}),
			)
			ui.Show(isRunningFn, func() {
				ui.Box().Style(s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip)).Children(func() {
					primitive.Text(primitive.TextSpec{
						Value:         titleFn,
						FontSize:      13,
						Color:         theme.ColorOf(c.r, palFaint),
						GlideLitColor: theme.ColorOf(c.r, palInk),
						TabularNums:   true,
						SingleLine:    true,
						Glide:         func() bool { return !reducedFn() },
					})
				})
			}, func() {
				ui.Text(titleFn).Style(
					s.FontSize(13), fgAttr(palFaint, palMuted),
					s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
			})
			ui.Show(isFailedFn, func() {
				ui.Text(locales.SideChatDispatchStatusFailed).Style(
					s.FontSize(13), s.TextColor(s.Palette.Danger),
					s.Margin(0, 0, 0, 2), s.SingleLine(true), s.NoShrink(true),
				)
			})
			if canJump {
				ui.Icon(icons.Chevron).Style(
					s.Width(12), s.Height(12),
					fgAttr(
						func(cur theme.Palette) s.Color { return cur.InkFaint.Alpha(0.80) },
						func(cur theme.Palette) s.Color { return cur.InkMuted.Alpha(0.80) },
					),
					s.NoShrink(true),
				)
			}
		})
	}

	if canJump && c.host.OpenSession != nil {
		c.buildJumpableResolvedRow(targetID, tipFn, isFailedFn, renderInner)
		return
	}

	ui.Row().Key(c.cardKey+"-done").Style(
		s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Height(24), s.Align(s.Center), s.Gap(theme.Space4),
	).Tooltip(tipFn).Children(func() {
		renderInner(false)
		ui.Show(isFailedFn, func() { c.buildRetryIconButton("-done-retry") })
	})
	c.buildResolvedErrorNotice()
}

func (c *cardController) buildJumpableResolvedRow(
	targetID string,
	tipFn func() string,
	isFailedFn func() bool,
	renderInner func(interactive bool),
) {
	// 重试按钮必须与 ClickableBox 并列放在外层 Row 内，既保证可跳转失败卡片可独立重试又避免嵌套点击误触。
	ui.Row().Key(c.cardKey+"-jump-row").Style(
		s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Height(24), s.Align(s.Center), s.Gap(theme.Space4),
	).Children(func() {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key: c.cardKey + "-jump-" + collabdata.SanitizeKey(targetID),
			Label: func() string {
				it := c.itemSig.Get()
				lbl := cmp.Or(it.TargetTitle, it.Title, locales.SideChatDispatchBadge())
				return locales.SideChatDispatchOpenSession() + ": " + lbl
			},
			Tooltip: tipFn,
			Tone:    primitive.ToneBare,
			Radius:  primitive.RadiusSM,
			Height:  24,
			Align:   s.Center,
			ExtraStyle: []s.Attr{
				s.Shrink(1),
				s.MinWidth(0),
				s.MaxWidth(s.Percent(100)),
				theme.HoverOf(c.r),
			},
			OnClick: func() { c.host.OpenSession(targetID) },
			Children: func(_ primitive.InteractiveState) {
				renderInner(true)
			},
		})
		ui.Show(isFailedFn, func() { c.buildRetryIconButton("-jump-retry") })
	})
	c.buildResolvedErrorNotice()
}

func (c *cardController) buildRetryIconButton(keySuffix string) {
	action.IconButton(action.IconSpec{
		Key:        c.cardKey + keySuffix,
		Icon:       icons.RotateCcw,
		Label:      locales.CommonRetry,
		Tooltip:    locales.CommonRetry,
		Size:       20,
		IconSize:   11,
		ShrinkZero: true,
		OnClick:    c.recoverFailedDispatch,
	})
}

func (c *cardController) recoverFailedDispatch() {
	if c.lastAttempt != nil {
		c.submitDispatch(*c.lastAttempt)
		return
	}
	// 冷重载后无本次尝试记忆，重置回待确认态让用户重新选择去向，绝不硬派 main。
	cur := c.itemSig.Peek()
	cur.Destination = ""
	cur.Status = collabdata.DispatchPending
	cur.ErrorText = ""
	c.itemSig.Set(cur)
	c.errTextSig.Set("")
}

func (c *cardController) buildResolvedErrorNotice() {
	ui.Show(func() bool { return strings.TrimSpace(c.errTextSig.Get()) != "" }, func() {
		ui.Text(c.errTextSig.Get).Key(c.cardKey+"-resolved-err").Style(
			s.FontSize(theme.FontLabel), s.TextColor(s.Palette.Danger),
		)
	})
}

func resolveDestIcon(dest string, st collabdata.SideChatDispatchStatus) *ui.SVG {
	switch dest {
	case "existing":
		return icons.Repeat
	case "new":
		return icons.SquarePen
	case "here":
		return icons.MessageCircle
	default:
		if st == collabdata.DispatchDismissed || st == collabdata.DispatchStopped {
			return icons.XCircle
		}
		return icons.Forward
	}
}

func mergeDispatchItem(cur, incoming collabdata.SideChatDispatchItem) collabdata.SideChatDispatchItem {
	out := cur
	// CallID 与 TaskID 为不可变派单标识，仅在本地为空时回填，绝不覆盖既有值。
	out.CallID = cmp.Or(cur.CallID, strings.TrimSpace(incoming.CallID))
	out.TaskID = cmp.Or(cur.TaskID, strings.TrimSpace(incoming.TaskID))
	out.QueueItemID = cmp.Or(strings.TrimSpace(incoming.QueueItemID), cur.QueueItemID)
	out.ParentSessionID = cmp.Or(strings.TrimSpace(incoming.ParentSessionID), cur.ParentSessionID)
	out.ChildSessionID = cmp.Or(strings.TrimSpace(incoming.ChildSessionID), cur.ChildSessionID)
	out.Title = cmp.Or(strings.TrimSpace(incoming.Title), cur.Title)
	out.Instruction = cmp.Or(strings.TrimSpace(incoming.Instruction), cur.Instruction)
	if incoming.Status != "" {
		out.Status = collabdata.NormalizeDispatchStatus(string(incoming.Status))
	}
	out.Destination = cmp.Or(strings.ToLower(strings.TrimSpace(incoming.Destination)), cur.Destination)
	out.TargetSessionID = cmp.Or(strings.TrimSpace(incoming.TargetSessionID), cur.TargetSessionID)
	out.TargetTitle = cmp.Or(strings.TrimSpace(incoming.TargetTitle), cur.TargetTitle)
	out.ErrorText = strings.TrimSpace(incoming.ErrorText)
	if incoming.UpdatedAt > 0 {
		out.UpdatedAt = incoming.UpdatedAt
	}
	return out
}

func palInk(cur theme.Palette) s.Color   { return cur.Ink }
func palMuted(cur theme.Palette) s.Color { return cur.InkMuted }
func palFaint(cur theme.Palette) s.Color { return cur.InkFaint }
