// stage_view.go 负责主窗口对话舞台宽度计算与多窗格分屏顶栏/内容渲染器。
package shell

import (
	"cmp"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chattranscript "plume/internal/app/chat/transcript"
	chatcards "plume/internal/app/chat/transcript/cards"
	deskoverlays "plume/internal/app/desktop/overlays"
	deskstage "plume/internal/app/desktop/stage"
	deskupdater "plume/internal/app/desktop/updater"
	panelframe "plume/internal/app/panel/frame"
	sidebarrail "plume/internal/app/sidebar/rail"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func snapSplitProgress(raw float32, open bool) (float32, bool) {
	return panelframe.SnapSplitProgress(raw, open)
}

func (a *app) watchLayoutSignals() {
	_ = a.WatchStageNav()
	_ = a.WatchSidebarOpen()
	_ = a.WatchSidebarWidthRev()
	_ = a.WatchPanelGeomRev()
}

func (a *app) commitCollapsedSidebar() {
	a.SetSidebarOpen(false)
}

func (a *app) computeStageWidth(winW, curSidebarW, curPanelW, leftInset float32) float32 {
	if winW <= 0 {
		return 1
	}
	if curSidebarW < 0.5 {
		curSidebarW = 0
	}
	if curPanelW < 0.5 && !a.panelCtrl.IsPanelOpen() {
		curPanelW = 0
	}
	return max(float32(1), max(float32(0), winW-curSidebarW-leftInset-kit.CardInset-2*kit.MainFrameBorder)-curPanelW)
}

// syncStageGeometryForCurrentSession 在切会话恢复右侧面板状态后同步算出目标会话终态舞台宽度与主对话列宽，
// 确保第 1 帧渲染时中栏消息流、悬浮输入框与右侧面板一步到位对齐，无次帧水平跳动。
func (a *app) syncStageGeometryForCurrentSession() {
	ui.Untrack(func() struct{} {
		a.syncStageGeometryForCurrentSessionUntracked()
		return struct{}{}
	})
}

func (a *app) syncStageGeometryForCurrentSessionUntracked() {
	mainWin := a.MainWindow()
	winW := mainWin.LastWinW
	if winW <= 0 || a.Composer.Panes.IsSplit() {
		return
	}
	inlineF := boolToFloat32(a.SidebarOpen && winW >= kit.CompactWindowWidth)
	sidebarW, _ := sidebarrail.SidebarWidthFor(&a.App, winW)
	curSidebarW, leftInset := kit.SplitShellWidth(sidebarW, inlineF), kit.CardInset*(1-inlineF)
	panelW, _, _ := panelframe.PanelWidthFor(&a.panels.frame, winW, sidebarW*inlineF, a.lastChromeRight)
	topRowFullW := max(float32(0), winW-curSidebarW-kit.CardInset)
	frameBorders := 2 * kit.MainFrameBorder
	frameInnerW := max(float32(1), topRowFullW-leftInset-frameBorders)
	stacked := a.ChatSplit.StageH > 0 && panelframe.ShouldStackSinglePanel(&a.App, frameInnerW+frameBorders, a.ChatSplit.StageH, false, a.lastChromeRight)
	open := a.panelCtrl.IsPanelOpen()
	wantMax := open && a.panelCtrl.IsMaximized()
	slide := panelframe.PanelSlideLayout{
		Open: open, WantMax: wantMax, PanelProgress: boolToFloat32(open),
		MaxProgress: boolToFloat32(wantMax), FullyMaximized: wantMax, SingleStacked: stacked && !wantMax,
	}
	geom := slide.HorizontalGeometry(frameInnerW, topRowFullW, panelW)
	if slide.FullyMaximized {
		return
	}
	stageW := a.computeStageWidth(winW, curSidebarW, geom.BasePanelW, leftInset)
	a.ChatSplit.StageW = stageW
	cp := a.PrimaryPane()
	if cp == nil {
		return
	}
	cp.SetStageW(stageW)
	mainWin.EnvCard.SyncStageWidth(stageW)
	dockW := float32(0)
	if mainWin.EnvCard.CanDockWidth(stageW) {
		sv := a.ViewForPane(cp)
		if a.Prefs.EnvironmentCardPrefs().Open || (sv != nil && chatcards.HasRightDockedPlan(&a.App, sv, "")) {
			dockW = kit.SplitShellWidth(mainWin.EnvCard.DockLaneWidth(), 1)
		}
	}
	cp.SetMainColWidth(max(float32(0), stageW-dockW))
}

type topTitleKey struct {
	show, hasStage, isWS         bool
	sid, projID, projName, wsCWD string
	plugs                        uint64
}

func (a *app) topTitleKey() topTitleKey {
	_ = a.WatchStageNav()
	ps := a.PluginsSignals()
	_, _ = ps.WatchCatalog(), ps.WatchLightSlots()
	sb := a.SidebarSignals()
	_, _ = sb.WatchSessions(), sb.WatchProjects()
	_ = a.Workspace.WatchWorkspaceRev()
	_ = a.WatchViewsRev()
	if sig := a.ViewSignal(a.CurrentID, a.CurrentView()); sig != nil {
		_, _ = sig.WatchMessages(), sig.WatchMeta()
	}
	hasStage := a.IsSplitStageActive()
	var plugs uint64
	if a.extUI != nil {
		plugs = a.extUI.SlotSnapshotVersion()
	}
	if !a.sessions.HasActiveChatTitle() {
		return topTitleKey{hasStage: hasStage, plugs: plugs}
	}
	sid, projID, projName, wsCWD, isWS := a.CurrentID, "", "", "", false
	if pr := a.ProjectForSession(sid); pr != nil {
		projID, projName = pr.ID, pr.Name
	} else if sid != "" {
		if chatCWD := a.CurrentSessionCWD(); a.IsChatWorkspacePath(chatCWD) {
			wsCWD, isWS = chatCWD, true
		}
	}
	return topTitleKey{true, hasStage, isWS, sid, projID, projName, wsCWD, plugs}
}

func (a *app) stageColumnSigSlot(stageActive bool) float32 {
	base, split := a.ChatMaxWidth(), a.Composer.Panes.IsSplit()
	if !stageActive && !split {
		return base
	}
	mode := boolToFloat32(stageActive)*10000 + boolToFloat32(split)*20000
	share := cmp.Or(a.ChatSplit.Share, float32(0.5))
	return base + mode + float32(math.Round(float64(share)*1000))
}

func (a *app) buildStageBodySlot(palRes ui.Reader[theme.Palette], baseStageW func() float32, freeze func() bool, maxProgress func() float32, content func()) {
	panelframe.BuildFrozenStageSlot(
		"main-stage-clip", "main-stage-inner", baseStageW, freeze, freeze, maxProgress,
		func() (s.Color, bool) { return palRes.Peek().Shell, freeze() }, content,
	)
}

func (a *app) buildStageTopSlot(
	palRes ui.Reader[theme.Palette], baseTopW func() float32, freeze func() bool,
	maxProgress func() float32, vibrancy ui.Reader[bool], content func(),
) {
	panelframe.BuildFrozenStageSlot(
		"stage-top-clip", "stage-top-inner", baseTopW, freeze,
		func() bool { return freeze() || maxProgress() > 0 }, maxProgress,
		func() (s.Color, bool) { return palRes.Peek().WindowOuterColor(false), !vibrancy.Peek() }, content,
	)
}

func (a *app) buildTopTitleContent(palRes ui.Reader[theme.Palette], tk topTitleKey, stageW, targetStageW float32) {
	judgeW := cmp.Or(targetStageW, stageW)
	if tk.show {
		mainWin := a.MainWindow()
		if _, changed := mainWin.EnvCard.SyncStageWidthQuiet(judgeW); changed {
			ui.Current().Post(mainWin.EnvCard.Touch)
		}
		a.sessions.BuildChatTitleControl()
		ui.Spacer().Style(s.MinWidth(4))
		a.buildMainSessionToolbar(palRes, tk.isWS, tk.wsCWD, judgeW)
		return
	}
	ui.Spacer()
	// 新对话空白页没有会话标题时仍挂载 session_toolbar：插件可发布 SessionID="" 的全局顶栏控件（如模式下拉框）。
	if a.extUI != nil && a.MainWindow().ActivePluginRailPage == "" {
		a.extUI.BuildSessionToolbar(a.CurrentID)
	}
	sidebarrail.BuildTopRightMetersInline(&a.App, &a.sidebar.rail, stageW, false)
}

func (a *app) buildChatStageContent(palRes ui.Reader[theme.Palette], geomMemo *ui.Memo[shellFrameGeom]) {
	singleChat := func() {
		chattranscript.BuildChatPane(&a.App, &a.chat.transcript)
	}
	stageActiveMemo := ui.NewMemo(func() bool {
		_ = a.WatchStageNav()
		return a.stage != nil && a.stage.IsStageActive()
	})
	ui.DynamicOn(stageActiveMemo.Get, func(active bool) {
		if active && a.stage != nil {
			g := geomMemo.Peek()
			stageH := cmp.Or(a.ChatSplit.StageH, g.stageH)
			prevStageW := a.ChatSplit.StageW
			a.ChatSplit.StageW = g.stageW
			ok := a.stage.BuildStageBody(g.stageW, stageH, a.makeStagePaneRenderer(palRes))
			a.ChatSplit.StageW = prevStageW
			if ok {
				return
			}
		}
		singleChat()
	})
}

const pillHandoverSplit float32 = 0.35

func leftPillFade(mp float32) float32 {
	if mp <= 0 {
		return 1
	}
	return max(float32(0), min(float32(1), 1-mp/pillHandoverSplit))
}

func cornerPillFade(mp float32) float32 {
	if mp <= pillHandoverSplit {
		return 0
	}
	return max(float32(0), min(float32(1), (mp-pillHandoverSplit)/(1-pillHandoverSplit)))
}

type headerPillOwner uint8

const (
	headerPillOwnerNone headerPillOwner = iota
	headerPillOwnerLeft
	headerPillOwnerCorner
)

type headerUpdatePillFrame struct {
	owner     headerPillOwner
	width     float32
	alpha     float32
	clipLeft  float32
	clipWidth float32
	pillLeft  float32
	visibleW  float32
	inert     bool
}

// resolveHeaderUpdatePillFrame 统一计算顶栏单一更新胶囊实体的归属、裁切范围、位置、透明度与惰性态：
// 严格以 pillHandoverSplit(0.35) 零透明度点作为左槽与右上角槽原子切权边界，
// 使视觉透明度、IgnoreInput、AccessHidden 与 HeaderBtnHandle 锚点在任意进度下 100% 一致。
func resolveHeaderUpdatePillFrame(
	ls shellLayoutSnap, g shellFrameGeom,
	hasPill bool, pillW, pillPresence float32, cornerEligible bool,
) headerUpdatePillFrame {
	if !hasPill {
		return headerUpdatePillFrame{owner: headerPillOwnerNone, inert: true}
	}
	p := max(float32(0), min(float32(1), pillPresence))
	mp := max(float32(0), min(float32(1), g.slide.MaxProgress))
	topRowFullW := max(float32(0), ls.winW-g.curSidebarW-kit.CardInset)
	hasPanelToggle := !ls.inStandalonePage || ls.railPanel

	panelTopW := float32(0)
	if hasPanelToggle && !g.slide.SingleStacked {
		collapsed := !g.slide.FullyMaximized && g.geom.TopRowW < 0.5 && !ls.panelOpen
		if !collapsed {
			panelTopW = g.geom.TopRowW
		}
	}

	if hasPanelToggle && cornerEligible && mp > pillHandoverSplit {
		width := max(float32(0), pillW)
		reservedW := max(float32(0), pillW*mp)
		alpha := max(float32(0), min(float32(1), p*min(float32(1), width/24)*cornerPillFade(mp)))
		panelClipW := max(float32(0), panelTopW-ls.panelTogglePad)
		rightDiff := max(float32(0), ls.togglePillPad-ls.panelTogglePad)
		availW := max(float32(0), panelClipW-rightDiff*p*mp)
		// 右上角槽位保持胶囊完整目标宽并右缘对齐，由外层 clip 随预留槽宽展开裁切，
		// 既避免与面板全屏按钮重叠，又彻底消除中途还原时左缘按 pillW*Δmp 收缩引发的单帧跳变。
		clipW := min(availW, reservedW)
		rightEdge := max(float32(0), topRowFullW-ls.panelTogglePad-rightDiff*p*mp)
		clipLeft := max(float32(0), rightEdge-clipW)
		visibleW := min(width, clipW)
		return headerUpdatePillFrame{
			owner:     headerPillOwnerCorner,
			width:     width,
			alpha:     alpha,
			clipLeft:  clipLeft,
			clipWidth: clipW,
			pillLeft:  0,
			visibleW:  visibleW,
			inert:     alpha <= 0.001 || visibleW <= 0.5,
		}
	}

	width := max(float32(0), pillW)
	fade := float32(1)
	if hasPanelToggle && cornerEligible {
		fade = leftPillFade(mp)
	}
	alpha := max(float32(0), min(float32(1), p*min(float32(1), width/24)*fade))

	var clipW, rightEdge float32
	if !hasPanelToggle {
		clipW = topRowFullW
		rightEdge = max(float32(0), topRowFullW-ls.chromeEndPad)
	} else {
		clipW = max(float32(0), topRowFullW-panelTopW)
		padR := topRowRightPadFrom(ls, g, true)
		if mp > 0 && !g.slide.SingleStacked {
			basePanelW := kit.SplitShellWidth(ls.panelW, g.slide.PanelProgress)
			baseTopW := max(float32(1), topRowFullW-basePanelW)
			rightEdge = max(float32(0), baseTopW-padR)
		} else {
			rightEdge = max(float32(0), clipW-padR)
		}
	}
	pillLeft := max(float32(0), rightEdge-width)
	visibleW := max(float32(0), min(pillLeft+width, clipW)-pillLeft)
	return headerUpdatePillFrame{
		owner:     headerPillOwnerLeft,
		width:     width,
		alpha:     alpha,
		clipLeft:  0,
		clipWidth: clipW,
		pillLeft:  pillLeft,
		visibleW:  visibleW,
		inert:     alpha <= 0.001 || visibleW <= 0.5,
	}
}

func (a *app) buildMainTopRow(palRes ui.Reader[theme.Palette], vs *shellViewState) {
	a.watchHeaderUpdatePopoverAnchor(vs)
	hasPillOrAnim := func() bool {
		_ = a.UpdRev()
		return deskupdater.HasHeaderUpdatePill(&a.App) || vs.pillWidthAnim.Get() > 0.5 || vs.pillPresenceAnim.Get() > 0.01
	}
	pillFrameMemo := ui.NewMemo(func() headerUpdatePillFrame {
		has := hasPillOrAnim()
		ls, g := vs.layoutMemo.Get(), vs.geomMemo.Get()
		return resolveHeaderUpdatePillFrame(ls, g, has, vs.pillWidthAnim.Get(), vs.pillPresenceAnim.Get(), vs.cornerPillEligible())
	})
	leftPillSpacer := func(key string) {
		ui.Show(hasPillOrAnim, func() {
			ui.Box().Key(key).Style(
				s.NoShrink(true), s.Height(s.Fill),
				s.Width(func() s.Length {
					p := max(float32(0), min(float32(1), vs.pillPresenceAnim.Get()))
					return s.Px(max(float32(0), vs.pillWidthAnim.Get()) + 8*p)
				}),
			).DragWindow().AccessHidden(true)
		})
	}
	cornerPillWidth := func() float32 {
		if !vs.cornerPillEligible() || !hasPillOrAnim() {
			return 0
		}
		mp := max(float32(0), min(float32(1), vs.maxProgress()))
		if mp <= 0 {
			return 0
		}
		ls := vs.layoutMemo.Get()
		p := max(float32(0), min(float32(1), vs.pillPresenceAnim.Get()))
		rightDiff := max(float32(0), ls.togglePillPad-ls.panelTogglePad)
		return vs.pillWidthAnim.Get()*mp + (8+rightDiff)*p*mp
	}
	cornerPillSpacer := func() {
		ui.Show(func() bool {
			return vs.cornerPillEligible() && vs.maxProgress() > 0 && hasPillOrAnim()
		}, func() {
			ui.Box().Key("panel-corner-pill-spacer").Style(
				s.NoShrink(true), s.Height(s.Fill),
				s.Width(func() s.Length { return s.Px(cornerPillWidth()) }),
			).DragWindow().AccessHidden(true)
		})
	}
	ui.Row().Key("shell-top-row").Style(
		s.Height(func() s.Length { return s.Px(vs.layoutMemo.Get().topInsetH) }), s.NoShrink(true), s.Width(s.Fill),
		// 右侧面板自右向左展开，Justify(End) 确保全屏落位隐藏 stage-top-host 时顶栏右缘仍严格锚定右内缘。
		s.Padding(0, kit.CardInset, 0, 0), s.Align(s.Stretch), s.Justify(s.End), s.Overflow(s.Clip),
	).Children(func() {
		a.buildTSXRailPageHeaderHost(palRes, vs, leftPillSpacer)
		type topKey struct {
			standalone, singleStacked, splitTop, railPanel, tsxHeader bool
			railID                                                    string
		}
		topMemo := ui.NewMemo(func() topKey {
			_ = a.WatchStageNav()
			_ = a.PluginsSignals().WatchCatalog()
			ls, g := vs.layoutMemo.Get(), vs.geomMemo.Get()
			if ls.inStandalonePage {
				return topKey{standalone: true, railID: ls.railPageID, railPanel: ls.railPanel, tsxHeader: !ls.inExtensions && a.hasTSXRailPageHeader(ls.railPageID)}
			}
			return topKey{singleStacked: g.slide.SingleStacked, splitTop: a.stage != nil && a.stage.IsSplitRendered(ls.winW, g.stageW)}
		})
		ui.DynamicOn(topMemo.Get, func(tk topKey) {
			// 冻结宽度取未最大化时 stage-top-host 的完整宽度，并将右侧 10px 留白放进冻结层内部，
			// 避免宿主自身 padding 在最大化收尾不足 10px 时把 panel-top-row 向右顶出并在尾帧回弹。
			renderFrozenTopRow := func(pillKey string, content func()) {
				baseTopW := func() float32 {
					ls, g := vs.layoutMemo.Get(), vs.geomMemo.Get()
					basePanelW := float32(0)
					if !g.slide.SingleStacked {
						basePanelW = kit.SplitShellWidth(ls.panelW, g.slide.PanelProgress)
					}
					return max(float32(1), ls.winW-g.curSidebarW-kit.CardInset-basePanelW)
				}
				ui.Row().Key("stage-top-host").Style(
					s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Stretch), s.Overflow(s.Clip),
				).Hidden(func() bool { return vs.maxProgress() >= 1 }).Children(func() {
					a.buildStageTopSlot(palRes, baseTopW, vs.stageFrozen, vs.stageVeilProgress, vs.vibrancy, func() {
						ui.Row().Key("stage-top-pad").Style(
							s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Stretch),
							s.Padding(func() s.Edges {
								return s.Pad(0, topRowRightPad(vs, true), 0, 0)
							}),
						).Children(func() {
							content()
							leftPillSpacer(pillKey)
						})
					})
				})
			}
			if tk.standalone {
				if tk.tsxHeader {
					if tk.railPanel {
						a.buildPanelTopRow(vs, cornerPillSpacer, cornerPillWidth)
					}
					return
				}
				hasToggle := tk.railPanel
				pageToolbarFn := a.resolvePageToolbarFn(palRes)
				standaloneHeader := func(padRight func() float32) {
					ui.Row().Key("ext-top-drag").Style(
						s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center), s.Overflow(s.Clip),
						s.Padding(func() s.Edges {
							return s.Pad(0, padRight(), 0, vs.geomMemo.Get().titlePadLeft)
						}),
					).DragWindow().Children(func() {
						if tk.railID != "" && a.hasRailPageHeader(tk.railID) {
							ui.Row().Key("rail-page-header-slot").Style(
								s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center), s.Gap(6), s.Overflow(s.Clip),
							).DragWindow().Children(func() {
								a.buildRailPageHeader(tk.railID)
							})
						} else {
							if pageToolbarFn != nil {
								ui.Row().Key("page-toolbar-slot").Style(s.MinWidth(0), s.Shrink(1), s.Height(28), s.Align(s.Center), s.Gap(4), s.Overflow(s.Clip)).Children(pageToolbarFn)
							}
							ui.Spacer()
						}
						sidebarrail.BuildTopRightMetersInline(&a.App, &a.sidebar.rail, vs.layoutMemo.Peek().winW, false)
						if !hasToggle {
							leftPillSpacer("ext-top-pill-spacer")
						}
					})
				}
				if hasToggle {
					renderFrozenTopRow("ext-top-pill-spacer", func() {
						standaloneHeader(func() float32 { return 0 })
					})
					a.buildPanelTopRow(vs, cornerPillSpacer, cornerPillWidth)
					return
				}
				standaloneHeader(func() float32 { return topRowRightPad(vs, false) })
				return
			}
			renderFrozenTopRow("stage-top-pill-spacer", func() {
				if tk.splitTop {
					ui.DynamicOn(func() [3]float32 {
						g := vs.geomMemo.Get()
						return [3]float32{g.stageW, g.stageH, g.titlePadLeft}
					}, func(d [3]float32) {
						if a.stage != nil {
							a.stage.BuildStageTopRow(d[0], d[1], d[2], 0, a.makeStageTitleRenderer(palRes))
						}
					})
				} else {
					ui.Row().Key("chat-top-row").Style(
						s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center), s.Gap(6), s.Overflow(s.Clip),
						s.Padding(func() s.Edges { return s.Pad(0, 0, 0, vs.geomMemo.Get().titlePadLeft) }),
					).DragWindow().Children(func() {
						ui.DynamicOn(a.topTitleKey, func(tk topTitleKey) {
							a.buildTopTitleContent(palRes, tk, vs.geomMemo.Peek().stageW, vs.geomMemo.Peek().targetStageW)
						})
					})
				}
			})
			if !tk.singleStacked {
				a.buildPanelTopRow(vs, cornerPillSpacer, cornerPillWidth)
			}
		})
		a.buildHeaderUpdatePillHost(hasPillOrAnim, pillFrameMemo)
	})
}

func (a *app) buildHeaderUpdatePillHost(hasPillOrAnim func() bool, pillFrameMemo *ui.Memo[headerUpdatePillFrame]) {
	ui.Show(hasPillOrAnim, func() {
		inertFn := func() bool { return pillFrameMemo.Get().inert }
		var pillEl ui.Element
		ui.OnCleanup(func() {
			if pillEl.Valid() && a.HostRuntime.Upd.HeaderBtnHandle == pillEl {
				a.HostRuntime.Upd.HeaderBtnHandle = ui.Element{}
			}
		})
		ui.Box().Key("header-update-pill-clip").Style(
			s.Position(s.Absolute), s.Top(0), s.Bottom(0),
			s.Left(func() s.Length { return s.Px(pillFrameMemo.Get().clipLeft) }),
			s.Width(func() s.Length { return s.Px(pillFrameMemo.Get().clipWidth) }),
			s.Overflow(s.Clip), s.ZIndex(20),
		).PassThrough(true).Children(func() {
			ui.Row().Key("header-update-pill-slot").Style(
				s.Position(s.Absolute), s.Top(0), s.Bottom(0),
				s.Dynamic(func() s.Attr {
					f := pillFrameMemo.Get()
					if f.owner == headerPillOwnerCorner {
						return s.Right(0)
					}
					return s.Left(s.Px(f.pillLeft))
				}),
				s.Align(s.Center),
			).IgnoreInput(inertFn).AccessHidden(inertFn).Children(func() {
				deskupdater.BuildHeaderUpdatePillWithLayout(&a.App, &a.desktop.updater, deskupdater.HeaderUpdatePillLayoutSpec{
					Width:        func() float32 { return pillFrameMemo.Get().width },
					ContentAlpha: func() float32 { return pillFrameMemo.Get().alpha },
					IgnoreInput:  inertFn,
					OnHandle: func(el ui.Element) {
						pillEl = el
						a.HostRuntime.Upd.HeaderBtnHandle = el
					},
				})
			})
		})
	})
}

func (a *app) resolveStagePane(req deskstage.PaneRenderReq) *pane.ChatPane {
	m, id := a.EnsurePanes(), cmp.Or(req.PaneID, pane.PrimaryID)
	if id == "left" {
		id = pane.PrimaryID
	} else if id == "right" {
		id = pane.SecondaryID
	}
	cp := m.PaneByID(id)
	if cp == nil {
		cp = pane.NewChatPane(id, pane.ModeFull)
		if id == pane.SecondaryID {
			m.Secondary = cp
		}
	}
	cp.Mode, cp.SessionID = pane.ModeFull, req.SessionID
	if req.IsChild {
		cp.Mode = pane.ModeChild
	}
	cp.StageW, cp.StageH = cmp.Or(req.Width, cp.StageW), cmp.Or(req.Height, cp.StageH)
	return cp
}

func (a *app) buildStagePaneTitleControls(palRes ui.Reader[theme.Palette], req deskstage.StagePaneTopRowReq) {
	cp, keySuffix := a.resolveStagePane(deskstage.PaneRenderReq{PaneID: req.PaneID, SessionID: req.SessionID}), cmp.Or(req.PaneID, req.Side)
	a.sessions.BuildChatTitleControlForPane(req.SessionID, cp)
	ui.Spacer().Style(s.MinWidth(4))
	if req.SessionID != "" {
		// 仅将环境开关按钮纳入 Focused 重建键，切焦时立即重绑 ToggleBtn 与按下态且不中断非焦点关闭按钮点击。
		type envToggleKey struct {
			sid     string
			focused bool
		}
		ui.DynamicOn(func() envToggleKey {
			_ = a.WatchStageNav()
			return envToggleKey{sid: req.SessionID, focused: a.IsActivePane(cp)}
		}, func(k envToggleKey) {
			stageW := cmp.Or(cp.StageW, req.Width)
			if k.focused && stageW > 0 {
				mainWin := a.MainWindow()
				if _, changed := mainWin.EnvCard.SyncStageWidthQuiet(stageW); changed {
					ui.Current().Post(mainWin.EnvCard.Touch)
				}
			}
			deskoverlays.BuildEnvironmentToggleFor(&a.App, &a.desktop.overlays, k.sid, "split-"+keySuffix+"-", k.focused)
		})
	}
	if req.Split && req.OnClose != nil {
		action.IconButton(action.IconSpec{
			Key: "split-close-" + keySuffix, Icon: icons.Close, Label: req.CloseTip, Tooltip: req.CloseTip,
			Size: 28, IconSize: 13, Radius: palRes.Peek().RBtn, ShrinkZero: true, OnClick: req.OnClose,
		})
	}
}

func (a *app) makeStageTitleRenderer(palRes ui.Reader[theme.Palette]) func(deskstage.StagePaneTopRowReq) {
	return func(req deskstage.StagePaneTopRowReq) {
		ui.Row().Key("split-"+req.PaneID+"-top-full").Style(
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center), s.Gap(6), s.Overflow(s.Clip),
			s.Padding(0, req.PadRight, 0, req.PadLeft),
		).DragWindow().Children(func() { a.buildStagePaneTitleControls(palRes, req) })
	}
}

func (a *app) makeStagePaneRenderer(palRes ui.Reader[theme.Palette]) func(deskstage.PaneRenderReq) {
	return func(req deskstage.PaneRenderReq) {
		cp := a.resolveStagePane(req)
		if req.SessionID != "" && a.Views[req.SessionID] == nil && a.RT != nil && a.RT.Data != nil && a.RT.Data.Store != nil {
			a.sessions.ShowSession(req.SessionID)
		}
		mainWin := a.MainWindow()
		prevRender, prevStageW, prevStageH := mainWin.RenderPane, a.ChatSplit.StageW, a.ChatSplit.StageH
		mainWin.RenderPane = cp
		defer func() {
			mainWin.RenderPane, a.ChatSplit.StageW, a.ChatSplit.StageH = prevRender, prevStageW, prevStageH
		}()
		if req.Width > 0 {
			cp.StageW, a.ChatSplit.StageW = req.Width, req.Width
		}
		if req.Height > 0 {
			cp.StageH, a.ChatSplit.StageH = req.Height, req.Height
		}
		chattranscript.BuildChatPaneFor(&a.App, &a.chat.transcript, cp)
	}
}

// topRowRightPad 计算顶行左段右侧留白：
// 无面板开关时避让窗口按钮区 8px；有面板开关时避让面板开关 8px，面板展开后只留 10px，最大化冻结滑行期间保持原留白不变。
func topRowRightPad(vs *shellViewState, hasToggle bool) float32 {
	return topRowRightPadFrom(vs.layoutMemo.Get(), vs.geomMemo.Get(), hasToggle)
}

func topRowRightPadFrom(ls shellLayoutSnap, g shellFrameGeom, hasToggle bool) float32 {
	if !hasToggle {
		return ls.chromeEndPad
	}
	pw := float32(0)
	if !g.slide.SingleStacked {
		if g.slide.MaxProgress > 0 {
			pw = kit.SplitShellWidth(ls.panelW, g.slide.PanelProgress)
		} else if g.geom.TopRowW >= 0.5 {
			pw = g.geom.TopRowW
		}
	}
	return max(float32(10), ls.togglePillPad-pw)
}

// buildPanelTopRow 在顶栏右段画右侧面板的标签行，宽度随面板开合滑动；对话页与借用面板的插件页共用。
func (a *app) buildPanelTopRow(vs *shellViewState, cornerPillSpacer func(), cornerPillWidth func() float32) {
	panelframe.BuildPanelTopRowLive(&a.panels.frame, panelframe.PanelTopRowLiveLayout{
		PanelW: func() float32 { return vs.geomMemo.Get().geom.TopRowTargetW }, PanelProgress: vs.panelProgress,
		MaxProgress: vs.maxProgress, LeftPad: func() float32 { return vs.geomMemo.Get().panelTopLeftPad },
		RightPad: func() float32 { return vs.layoutMemo.Get().panelTogglePad },
		Compact:  vs.narrowDrawer, Trailing: cornerPillSpacer, TrailingWidth: cornerPillWidth,
	})
}
