// Package cards 承载对话流内的结构化交付卡片（文件交付卡、待办浮卡与计划审批卡）。
package cards

import (
	"fmt"
	"path/filepath"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	stateprefs "plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const deliveryDefaultRows = 5

type deliveryRenderKey struct {
	sig        string
	fileCount  int
	undoing    bool
	allCanUndo bool
	undoCount  int
}

// BuildDeliveryCard 在最末已结算回合底部渲染「文件交付卡」，默认收起为单行摘要栏，
// 点击顶栏平滑展开/收起列表；文件超过 5 个时列表内默认展示前 5 行并提供二级展开。
func BuildDeliveryCard(a *state.App, h *Host, view *state.SessionView, turnKey string, turnMsgs []*statetranscript.ChatMessage) {
	host := h.orEmpty()
	if a == nil || view == nil || len(turnMsgs) == 0 {
		return
	}
	a.AgentRuntime.Workflow.EnsureInit()
	mgr := a.AgentRuntime.Workflow.FileChanges
	if mgr == nil {
		return
	}
	cacheKey := view.UiKey() + ":" + turnKey

	resolveKey := func() deliveryRenderKey {
		if sig := a.ViewSignal(view.Id, view); sig != nil {
			_, _, _ = sig.WatchMessages(), sig.WatchRunning(), sig.WatchMeta()
		}
		_ = a.AgentRuntime.Workflow.Delivery.WatchRev()
		_ = a.AgentRuntime.Workflow.WatchUndoConfirmRev()
		_ = a.AgentRuntime.Workflow.WatchRevertModalRev()
		refs := CollectTurnChangeRefs(turnMsgs)
		if len(refs) == 0 {
			return deliveryRenderKey{}
		}
		cwd := a.SessionCWD(view.Id)
		contentKey, sig := statewf.DeliverySignature(view.Id, cwd, a.AgentRuntime.Workflow.Delivery.Revision, refs)
		entry := a.AgentRuntime.Workflow.Delivery.Entry(cacheKey)
		if entry.Signature == "" && len(entry.Summary.Files) == 0 {
			if pre, ok := a.AgentRuntime.Workflow.Delivery.LookupPrewarmed(contentKey); ok {
				// 命中会话加载或回合结算预热缓存：首帧直接落位完整摘要，避免 0px→44px 迟到撑开触发列表上顶；
				// 审核面板同步会通知面板预览信号，不能在 DynamicOn 键函数内同步写信号，延后至 Post。
				entry.Summary = pre.Summary
				entry.Signature = pre.Signature
				entry.SessionID = view.Id
				entry.CWD = cwd
				entry.PreviewDiffDoc = nil
				if h != nil && h.SyncDeliveryReviewSummary != nil && len(entry.Summary.Files) > 0 {
					ui.Current().Post(func() { hydrateRestoredReviewPanels(a, h, cacheKey, entry) })
				}
			}
		}
		if entry.Signature != sig {
			if !a.RT.HasDispatch() {
				entry.Summary, entry.Signature, entry.PendingSig = mgr.CollectTurnSummary(view.Id, cwd, refs), sig, ""
				entry.SessionID, entry.CWD, entry.PreviewDiffDoc = view.Id, cwd, nil
				a.AgentRuntime.Workflow.Delivery.StorePrewarmed(view.Id, contentKey, sig, entry.Summary)
				hydrateRestoredReviewPanels(a, h, cacheKey, entry)
			} else if entry.PendingSig != sig {
				// 在后台协程异步采集文件快照摘要，严禁在 UI 渲染主线程同步读盘。
				entry.PendingSig, entry.SessionID, entry.CWD = sig, view.Id, cwd
				sid, rt := view.Id, a.RT
				refsCopy := append([]*llm.FileChangeRef(nil), refs...)
				rt.Spawn(func() {
					collected := mgr.CollectTurnSummary(sid, cwd, refsCopy)
					rt.Dispatch(func() {
						if entry.PendingSig != sig {
							return
						}
						entry.Summary, entry.Signature, entry.PendingSig = collected, sig, ""
						entry.SessionID, entry.CWD, entry.PreviewDiffDoc = sid, cwd, nil
						a.AgentRuntime.Workflow.Delivery.StorePrewarmed(sid, contentKey, sig, collected)
						hydrateRestoredReviewPanels(a, h, cacheKey, entry)
						a.ViewSignal(sid, view).BumpMessages()
					})
				})
			}
		}
		sum := entry.Summary
		if len(sum.Files) == 0 {
			return deliveryRenderKey{}
		}
		allCanUndo, undoCount := true, 0
		for _, f := range sum.Files {
			if f.CanUndo {
				undoCount += len(f.ChangeIDs)
			} else {
				allCanUndo = false
			}
		}
		return deliveryRenderKey{
			sig:        entry.Signature,
			fileCount:  len(sum.Files),
			undoing:    entry.Undoing,
			allCanUndo: allCanUndo,
			undoCount:  undoCount,
		}
	}

	ui.DynamicOn(resolveKey, func(rk deliveryRenderKey) {
		if rk.fileCount == 0 {
			return
		}
		entry := a.AgentRuntime.Workflow.Delivery.Entry(cacheKey)
		sum := entry.Summary
		if len(sum.Files) == 0 {
			return
		}
		buildDeliveryCardContent(a, host, view, entry, cacheKey, sum, rk.allCanUndo)
	})
}

type deliveryCardCtx struct {
	host              *Host
	view              *state.SessionView
	ctrl              *deliveryHoverCtrl
	entry             *statewf.DeliveryEntry
	prefs             *stateprefs.Store
	cacheKey          string
	detailSize        float32
	captionSize       float32
	pal               ui.Reader[theme.Palette]
	readRed           func() bool
	readMsgs          func() locales.Messages
	resolvedCodeFont  func() string
	windowPopoutPane  func() *pane.ChatPane
	currentWindow     func() *state.WindowScope
	markConfirmTarget func(popoutPane *pane.ChatPane, sessionID string)
	focusMain         func(popoutPane *pane.ChatPane)
	toggleViewport    func(popoutPane *pane.ChatPane, v *state.SessionView, now time.Time, shrinking float32)
}

func buildDeliveryCardContent(a *state.App, host *Host, view *state.SessionView, entry *statewf.DeliveryEntry, cacheKey string, sum filechanges.Summary, allCanUndo bool) {
	c, pal := ui.Current(), theme.Reader()
	uiSize := ui.Untrack(a.Prefs.FontSizeValue)
	if entry.PreviewPath != "" {
		if _, ok := findChangedFile(sum.Files, entry.PreviewPath); !ok {
			entry.PreviewPath = ""
			entry.PreviewFocus = false
		}
	}
	ctrl := newDeliveryHoverCtrl(c, entry)
	ui.OnCleanup(ctrl.dispose)

	ctx := &deliveryCardCtx{
		host:             host,
		view:             view,
		ctrl:             ctrl,
		entry:            entry,
		prefs:            &a.Prefs,
		cacheKey:         cacheKey,
		detailSize:       max(float32(11.5), uiSize-1),
		captionSize:      max(float32(10.5), uiSize-2),
		pal:              pal,
		readRed:          reducedReader(a, pal, false),
		readMsgs:         localeMsgsReader(),
		resolvedCodeFont: a.ResolvedCodeFont,
		windowPopoutPane: a.WindowPopoutPane,
		currentWindow:    a.CurrentWindow,
		markConfirmTarget: func(popoutPane *pane.ChatPane, sessionID string) {
			markConfirmTargetForPane(a, popoutPane, sessionID)
		},
		focusMain: func(popoutPane *pane.ChatPane) {
			focusMainFromPopoutPane(a, popoutPane)
		},
		toggleViewport: a.ToggleBottomCardViewportFor,
	}

	var undoableIDs []string
	for _, f := range sum.Files {
		if f.CanUndo {
			undoableIDs = append(undoableIDs, f.ChangeIDs...)
		}
	}

	expandedSig := ui.NewSignal(entry.Expanded)
	showAllSig := ui.NewSignal(entry.ShowAll)
	popoutPane := ctx.windowPopoutPane()
	var bodyShown ui.Reader[float32]

	onToggle := func() {
		ctrl.clear()
		next := !expandedSig.Peek()
		shrinking := float32(0)
		if !next && bodyShown != nil {
			shrinking = bodyShown.Peek()
		}
		if view != nil {
			ctx.toggleViewport(popoutPane, view, ui.Current().Now(), shrinking)
		}
		entry.Expanded = next
		expandedSig.Set(next)
	}

	// 因为默认收起态为 36dp 单行紧凑条且展开后与同列代码/工具详情卡同属内联卡片族，
	// 所以外框保持 RBtn(10px) 圆角避免左侧光学内缩，表面与描边对齐方案 A 细线轻阶卡片语言。
	ui.Column().Key("delivery-card-"+cacheKey).Style(
		s.Width(s.Fill),
		s.NoShrink(true),
		s.Overflow(s.Clip),
		s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			bg := cur.Shell.MixOklab(cur.Ink, theme.Lerp(0, 0.036, cur.DarkMix))
			border := cur.Ink.Alpha(theme.Lerp(0.11, 0.11, cur.DarkMix))
			return s.Of(s.Radius(cur.RBtn), s.Background(bg), s.BorderColor(border))
		}),
	).Children(func() {
		buildDeliveryHeader(ctx, sum, allCanUndo, undoableIDs, expandedSig, onToggle)

		bodyShown = display.CollapseDynamic("delivery-body-"+cacheKey, expandedSig, ctx.readRed, func() {
			// 分割线放在折叠列表顶缘，确保默认收起态呈现干净的单行摘要卡片且展开时随内容平滑露出。
			ui.Column().Key("delivery-list-"+cacheKey).Style(
				s.Width(s.Fill), s.Padding(theme.CardInset), s.BorderWidth(1, 0, 0, 0),
				s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
					return cur.Ink.Alpha(theme.Lerp(0.065, 0.075, cur.DarkMix))
				})),
			).Children(func() {
				baseCount := min(len(sum.Files), deliveryDefaultRows)
				for idx, item := range sum.Files[:baseCount] {
					buildDeliveryFileRow(ctx, idx, item)
				}
				if len(sum.Files) > deliveryDefaultRows {
					extraShown := display.CollapseDynamic("delivery-extra-"+cacheKey, showAllSig, ctx.readRed, func() {
						for idx, item := range sum.Files[deliveryDefaultRows:] {
							buildDeliveryFileRow(ctx, deliveryDefaultRows+idx, item)
						}
					})
					buildDeliveryExpandFooter(ctx, showAllSig, len(sum.Files)-deliveryDefaultRows, extraShown)
				}
			})
		})
	})

	mountDeliveryRowContextMenu(ctx)
}

func buildDeliveryHeader(
	ctx *deliveryCardCtx,
	sum filechanges.Summary,
	allCanUndo bool,
	undoableIDs []string,
	expandedSig *ui.Signal[bool],
	onToggle func(),
) {
	h := ctx.host
	ctrl := ctx.ctrl
	entry := ctx.entry
	pal := ctx.pal
	readMsgs := ctx.readMsgs
	detailSize := ctx.detailSize
	captionSize := ctx.captionSize
	popoutPane := ctx.windowPopoutPane()

	hotSig := ui.NewSignal(false)
	onHover, onFocus := makeHotStateHandlers(hotSig)
	chevCol := anim.ChevronHoverColor(
		pal,
		hotSig,
		func(cur theme.Palette) s.Color { return cur.InkMuted },
		func(cur theme.Palette) s.Color { return cur.Ink },
	)
	chevDeg := theme.AnimateToOrJump(func() float32 {
		if expandedSig.Get() {
			return 90
		}
		return 0
	}, ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut}, ctx.readRed)

	titleFn := func() string { return readMsgs().DeliveryCardTitle(len(sum.Files)) }

	// 顶栏与下方文件列表共用 CardInset(4) + Space6(6) 内边距，使标题、文件名及同列工具卡片统一落在 11dp 内文基线；
	// 内部控件圆角严格遵循同心嵌套（RBtn 10 - CardInset 4 = RXS 6）。
	ui.Row().Key("delivery-hd-"+entry.TurnKey).Style(
		s.Width(s.Fill), s.MinHeight(36), s.Padding(theme.CardInset),
		s.Gap(theme.Space6), s.Align(s.Center),
	).Children(func() {
		toggle := primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        "delivery-toggle-" + ctx.cacheKey,
			Label:      titleFn,
			Tone:       primitive.ToneGhost,
			Radius:     primitive.RadiusXS,
			MinHeight:  theme.HeightCompact,
			Padding:    s.Padding(0, theme.Space6),
			Justify:    s.Start,
			Expanded:   expandedSig.Get,
			ExtraStyle: []s.Attr{s.Grow(1), s.MinWidth(0)},
			OnHover:    onHover,
			OnClick:    onToggle,
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Align(s.Center), s.Gap(7), s.MinWidth(0), s.MaxWidth(s.Percent(100))).Children(func() {
					ui.Icon(icons.Files).Style(s.Width(13), s.Height(13), s.Shrink(0), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.IconMuted })))
					ui.Text(titleFn).Style(
						s.FontSize(detailSize), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
						s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
					)
					ui.Row().Style(s.Shrink(0), s.Align(s.Center), s.Gap(6)).Children(func() {
						buildDeliveryCounts(sum.TotalAdded, sum.TotalRemoved, captionSize)
						ui.Icon(icons.Chevron).Key("delivery-chev-"+ctx.cacheKey).Style(
							s.Width(12), s.Height(12), s.Shrink(0), s.TextColor(chevCol.Get),
							ui.LivePose(func() s.Transform {
								return s.Transform{Rotate: chevDeg.Get(), OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}
							}),
						)
					})
				})
			},
		})
		toggle.OnFocus(onFocus)
		ui.Row().Style(s.Shrink(0), s.Align(s.Center), s.Gap(4)).Children(func() {
			if allCanUndo && len(undoableIDs) > 0 && h.RequestDeliveryUndo != nil {
				buildDeliveryHeadButton(deliveryHeadBtnSpec{
					Key:      "delivery-undo-all-" + entry.TurnKey,
					Label:    func() string { return readMsgs().DeliveryUndoButton() },
					Tooltip:  func() string { return readMsgs().DeliveryUndoAllTip() },
					Icon:     icons.Undo2,
					FontSize: captionSize,
					Loading:  entry.Undoing,
					OnClick: func() {
						ctrl.clear()
						ctx.markConfirmTarget(popoutPane, entry.SessionID)
						h.RequestDeliveryUndo(entry.SessionID, entry.CWD, entry.TurnKey, "", undoableIDs)
					},
				})
			}
			if h.OpenReviewPanel != nil {
				buildDeliveryHeadButton(deliveryHeadBtnSpec{
					Key:      "delivery-review-" + entry.TurnKey,
					Label:    func() string { return readMsgs().DeliveryReviewButton() },
					Tooltip:  func() string { return readMsgs().DeliveryReviewTab() },
					Icon:     icons.Files,
					FontSize: captionSize,
					Soft:     true,
					OnClick: func() {
						ctrl.clear()
						h.OpenReviewPanel(entry.SessionID, entry.CWD, entry.TurnKey, ui.Untrack(readMsgs).DeliveryReviewTab(), "", sum)
						ctx.focusMain(popoutPane)
					},
				})
			}
		})
	})
}

type deliveryHeadBtnSpec struct {
	Key      string
	Label    func() string
	Tooltip  func() string
	Icon     *ui.SVG
	FontSize float32
	Soft     bool
	Loading  bool
	OnClick  func()
}

// buildDeliveryHeadButton 渲染交付卡顶栏右侧紧凑操作钮（26px 高、与外框 RBtn 同心嵌套的 RXS 圆角），
// 次操作钮采用微底细边，在明暗细线轻阶顶栏上均具备清晰层次。
func buildDeliveryHeadButton(spec deliveryHeadBtnSpec) {
	pal := theme.Reader()
	tone := primitive.ToneSubtle
	var extra []s.Attr
	if spec.Soft {
		tone = primitive.ToneBare
		extra = append(extra, theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			bg := cur.Ink.Alpha(theme.Lerp(0.035, 0.065, cur.DarkMix))
			border := cur.Ink.Alpha(theme.Lerp(0.11, 0.12, cur.DarkMix))
			return s.Of(
				s.Background(bg),
				s.BorderWidth(1),
				s.BorderColor(border),
				s.TextColor(cur.Ink),
				s.Hover(s.Background(cur.Ink.Alpha(theme.Lerp(0.07, 0.11, cur.DarkMix))), s.BorderColor(cur.LineFloat)),
				s.Pressed(s.Background(cur.Ink.Alpha(theme.Lerp(0.11, 0.16, cur.DarkMix)))),
				theme.HoverAttr(cur.Animating),
			)
		}))
	}
	if spec.Loading {
		extra = append(extra, s.Opacity(0.6))
	}
	boxSpec := primitive.ClickableBoxSpec{
		Key:        spec.Key,
		Label:      spec.Label,
		Tooltip:    spec.Tooltip,
		Tone:       tone,
		Radius:     primitive.RadiusXS,
		Height:     theme.HeightCompact,
		Padding:    s.Padding(0, theme.Space10),
		Justify:    s.Center,
		Disabled:   func() bool { return spec.Loading },
		ExtraStyle: extra,
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				if spec.Icon != nil {
					ui.Icon(spec.Icon).Style(s.Width(13), s.Height(13), s.Shrink(0))
				}
				ui.Text(spec.Label).Style(s.FontSize(spec.FontSize), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
			})
		},
	}
	if !spec.Loading {
		boxSpec.OnClick = spec.OnClick
	}
	primitive.ClickableBox(boxSpec)
}

func buildDeliveryFileRow(ctx *deliveryCardCtx, idx int, f filechanges.ChangedFile) {
	h := ctx.host
	ctrl := ctx.ctrl
	entry := ctx.entry
	cacheKey := ctx.cacheKey
	detailSize := ctx.detailSize
	captionSize := ctx.captionSize
	pal := ctx.pal
	popoutPane := ctx.windowPopoutPane()
	openSig := ctrl.registerRow(f.Path)
	ui.OnCleanup(func() { ctrl.unregisterRow(f.Path, openSig) })

	rowKey := fmt.Sprintf("delivery-row-%s-%d", cacheKey, idx)
	row := ui.Row().Key(rowKey).Focusable().Style(
		s.Width(s.Fill), s.Height(theme.HeightMD), s.Padding(0, theme.Space6),
		s.Gap(theme.Space10), s.Align(s.Center), s.Cursor(theme.ControlCursor()), theme.HoverOf(pal),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			bg := s.Transparent
			if openSig.Get() {
				bg = cur.CardHover
			}
			return s.Of(
				s.Radius(cur.RXS), s.Background(bg),
				s.Hover(s.Background(cur.CardHover)),
				s.Focused(s.Background(cur.CardHover)),
				s.Pressed(s.Background(cur.Elevated)),
			)
		}),
	)

	row.OnHover(func(in bool) { ctrl.trackRowHover(f.Path, in) })
	row.OnFocus(func(in bool) {
		// 因为 Element.FocusVisible 是响应式信号读取，在事件回调内须用 ui.Untrack 隔离，避免触发未追踪告警。
		visible := in && ui.Untrack(row.FocusVisible)
		ctrl.setRowFocus(f.Path, openSig, in, visible)
	})
	row.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && (ev.Button == 0 || ev.Button == 1) {
			ctrl.suppressAndClear(f.Path)
		}
	})
	attachDeliveryRowContextMenu(ctx, row, f)
	if h.OpenReviewPanel != nil {
		row.OnClick(func() {
			ctrl.suppressAndClear(f.Path)
			h.OpenReviewPanel(entry.SessionID, entry.CWD, entry.TurnKey, filepath.Base(f.DisplayPath), f.Path, entry.Summary)
			ctx.focusMain(popoutPane)
		})
	}

	row.Children(func() {
		buildDeliveryFileName(f.DisplayPath, detailSize)
		buildDeliveryCounts(f.Added, f.Removed, captionSize)
	})
	attachDeliveryPreviewCard(ctx, row, idx, f, openSig)
}

func buildDeliveryExpandFooter(
	ctx *deliveryCardCtx,
	showAllSig *ui.Signal[bool],
	hiddenCount int,
	extraShown ui.Reader[float32],
) {
	view := ctx.view
	ctrl := ctx.ctrl
	entry := ctx.entry
	cacheKey := ctx.cacheKey
	captionSize := ctx.captionSize
	readRed := ctx.readRed
	pal := ctx.pal
	readMsgs := ctx.readMsgs
	popoutPane := ctx.windowPopoutPane()
	labelFn := func() string {
		if showAllSig.Get() {
			return readMsgs().DeliveryCollapseFiles()
		}
		return readMsgs().DeliveryShowMoreFiles(hiddenCount)
	}
	action.RowSurface(primitive.ClickableBoxSpec{
		Key:      "delivery-expand-" + cacheKey,
		Label:    labelFn,
		Tone:     primitive.ToneSubtle,
		Radius:   primitive.RadiusXS,
		Height:   theme.HeightSM,
		Padding:  s.Padding(0, theme.Space6),
		Gap:      theme.Space4,
		Justify:  s.Center,
		Expanded: showAllSig.Get,
		OnClick: func() {
			ctrl.clear()
			next := !showAllSig.Peek()
			shrinking := float32(0)
			if !next && extraShown != nil {
				shrinking = extraShown.Peek()
			}
			if view != nil {
				ctx.toggleViewport(popoutPane, view, ui.Current().Now(), shrinking)
			}
			entry.ShowAll = next
			showAllSig.Set(next)
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Text(labelFn).Style(s.FontSize(captionSize), s.SingleLine(true))
			anim.RotatingDropdownChevron(showAllSig, 13, palMuted(pal), ui.Untrack(readRed))
		},
	})
}

// SpliceAgentStatusGroups 将按回合归属的状态胶囊插入各回合正文/工具之后、思考/运行状态行与操作栏/交付卡/计划卡之前。
func SpliceAgentStatusGroups(
	items []statetranscript.TranscriptItem,
	sessionKey string,
	startRound, endRound int,
	hasLater bool,
	groups []stateplugins.TranscriptStatusGroup,
) ([]statetranscript.TranscriptItem, map[string][]string) {
	return stateplugins.SpliceTranscriptStatusRows(items, sessionKey, startRound, endRound, hasLater, groups,
		func(it statetranscript.TranscriptItem) int { return it.RoundIdx },
		func(it statetranscript.TranscriptItem) bool {
			return it.Kind == statetranscript.ItemTail || it.Kind == statetranscript.ItemFooter || it.Kind == statetranscript.ItemDelivery ||
				it.Kind == statetranscript.ItemTodoCard || it.Kind == statetranscript.ItemConversationCard ||
				it.Kind == statetranscript.ItemSlack
		},
		func(rowKey, groupKey string, roundIdx int) statetranscript.TranscriptItem {
			return statetranscript.TranscriptItem{Kind: statetranscript.ItemAgentStatus, Key: rowKey, GroupKey: groupKey, TopGap: 8, Turn: -1, RoundIdx: roundIdx}
		})
}

// hydrateRestoredReviewPanels 将异步水合完成的交付摘要通过宿主回调同步回已恢复的审核面板标签。
func hydrateRestoredReviewPanels(a *state.App, h *Host, turnKey string, entry *statewf.DeliveryEntry) {
	if a == nil || h == nil || h.SyncDeliveryReviewSummary == nil || entry == nil || turnKey == "" || len(entry.Summary.Files) == 0 {
		return
	}
	h.SyncDeliveryReviewSummary(entry.SessionID, turnKey, entry.Summary, entry.Undoing)
}

func findChangedFile(files []filechanges.ChangedFile, path string) (filechanges.ChangedFile, bool) {
	for _, f := range files {
		if f.Path == path {
			return f, true
		}
	}
	return filechanges.ChangedFile{}, false
}

func focusMainFromPopoutPane(a *state.App, popoutPane *pane.ChatPane) {
	if a == nil || popoutPane == nil {
		return
	}
	if a.RT.HasDispatch() {
		a.RT.Dispatch(func() {})
	}
	if a.Host.FocusMainWindow != nil {
		a.Host.FocusMainWindow()
	}
}

func markConfirmTargetForPane(a *state.App, popoutPane *pane.ChatPane, sessionID string) {
	if a == nil {
		return
	}
	if popoutPane != nil {
		a.WindowForPane(popoutPane).SetConfirmTarget(popoutPane.ID, sessionID)
		return
	}
	a.CurrentWindow().SetConfirmTarget("", sessionID)
}
