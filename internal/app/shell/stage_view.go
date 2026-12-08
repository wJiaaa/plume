// stage_view.go 负责主窗口对话舞台宽度计算、多窗格分屏顶栏/内容渲染器及壳层外部引擎运行器。
package shell

import (
	"cmp"
	"context"
	"math"
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chattranscript "plume/internal/app/chat/transcript"
	deskoverlays "plume/internal/app/desktop/overlays"
	panelframe "plume/internal/app/panel/frame"
	turnengine "plume/internal/app/shell/turnctl/engine"
	"plume/internal/app/shell/turnhost"
	sidebarrail "plume/internal/app/sidebar/rail"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func snapSplitProgress(raw float32, open bool) (float32, bool) {
	return panelframe.SnapSplitProgress(raw, open)
}
func (a *app) computeStageWidth(winW, curSidebarW, curPanelW, leftInset float32) float32 {
	if winW <= 0 {
		return 1
	}
	if curSidebarW < 0.5 {
		curSidebarW = 0
	}
	if curPanelW < 0.5 && !a.Panels.PanelOpen {
		curPanelW = 0
	}
	return max(float32(1), max(float32(0), winW-curSidebarW-leftInset-kit.CardInset-2)-curPanelW)
}

type topTitleKey struct {
	show, hasStage, hasTop, isWS        bool
	sid, title, projID, projName, wsCWD string
	plugs                               int
}

func (a *app) topTitleKey() topTitleKey {
	a.watchDomains(kit.DomainChat, kit.DomainSidebar, kit.DomainPlugins)
	var stage stateplugins.StageLayoutContributor
	plugs := 0
	if a.RT != nil && a.RT.Plugins != nil {
		stage, plugs = a.RT.Plugins.ActiveStageLayout(), len(a.RT.Plugins.EnabledPlugins())
	}
	_, hasTop := stage.(stateplugins.StageTopRowContributor)
	if !(a.sessions.HasActiveChatTitle() && (stage == nil || hasTop)) {
		return topTitleKey{hasStage: stage != nil, hasTop: hasTop, plugs: plugs}
	}
	sid, title, projID, projName, wsCWD, isWS := a.CurrentID, "", "", "", "", false
	if sid != "" {
		title = a.sessions.SessionTitleByID(sid)
	}
	if pr := a.ProjectForSession(sid); pr != nil {
		projID, projName = pr.ID, pr.Name
	} else if sid != "" {
		if chatCWD := a.CurrentSessionCWD(); a.IsChatWorkspacePath(chatCWD) {
			wsCWD, isWS = chatCWD, true
		}
	}
	return topTitleKey{true, stage != nil, hasTop, isWS, sid, title, projID, projName, wsCWD, plugs}
}
func (a *app) stageColumnSigSlot(stageActive bool) float32 {
	base, mode, share := a.ChatMaxWidth(), float32(0), a.ChatSplit.Share
	if !stageActive && !a.Composer.Panes.IsSplit() {
		return base
	}
	if stageActive {
		mode += 10000
	}
	if a.Composer.Panes.IsSplit() {
		mode += 20000
	}
	if share <= 0 {
		share = 0.5
	}
	return base + mode + float32(math.Round(float64(share)*1000))
}
func (a *app) buildStageBodySlot(p theme.Palette, baseStageW func() float32, freeze func() bool, maxProgress func() float32, content func()) {
	panelframe.BuildFrozenStageSlot("main-stage-clip", "main-stage-inner", baseStageW, freeze, freeze, maxProgress, func() (s.Color, bool) { return p.Shell, freeze() }, content)
}
func (a *app) buildStageTopSlot(p theme.Palette, baseTopW func() float32, freeze func() bool, maxProgress func() float32, vibrancy ui.Reader[bool], content func()) {
	panelframe.BuildFrozenStageSlot("stage-top-clip", "stage-top-inner", baseTopW, freeze, func() bool { return freeze() || maxProgress() > 0 }, maxProgress, func() (s.Color, bool) { return p.WindowOuterColor(false), !vibrancy.Peek() }, content)
}

func (a *app) buildChatStageContent(p theme.Palette, m locales.Messages, inCardChatTop bool, geomMemo *ui.Memo[shellFrameGeom]) {
	singleChat := func() {
		if !inCardChatTop {
			chattranscript.BuildChatPane(&a.App, &a.chat.transcript, p)
			return
		}
		ui.Column().Key("chat-col").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
			titleMemo := ui.NewMemo(a.topTitleKey)
			ui.Row().Key("chat-top-row").Style(
				s.Height(kit.MainToolbarHeight), s.NoShrink(true), s.Width(s.Fill), s.Align(s.Center), s.Gap(6),
				s.Padding(func() s.Edges { return s.Pad(0, geomMemo.Get().chatPadRight, 0, 10) }),
				s.When(func() bool { return titleMemo.Get().show }, s.Of(s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineFloat))),
			).Children(func() {
				ui.DynamicOn(titleMemo.Get, func(tk topTitleKey) {
					stageW := geomMemo.Peek().stageW
					if tk.show {
						a.Overlays.EnvCard.SyncStageWidth(stageW)
						a.sessions.BuildChatTitleControl(p)
						ui.Spacer().Style(s.MinWidth(4))
						a.buildMainSessionToolbar(p, m, stageW)
					} else {
						ui.Spacer()
						sidebarrail.BuildTopRightMetersInline(&a.App, &a.sidebar.rail, p, stageW, false)
					}
				})
			})
			ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				prevH := a.ChatSplit.StageH
				a.ChatSplit.StageH = max(float32(0), prevH-kit.MainToolbarHeight)
				chattranscript.BuildChatPane(&a.App, &a.chat.transcript, p)
				a.ChatSplit.StageH = prevH
			})
		})
	}
	stageActiveMemo := ui.NewMemo(func() bool {
		a.watchDomains(kit.DomainLayout, kit.DomainPlugins)
		return a.RT != nil && a.RT.Plugins != nil && a.RT.Plugins.ActiveStageLayout() != nil
	})
	ui.DynamicOn(stageActiveMemo.Get, func(active bool) {
		if active && a.RT != nil && a.RT.Plugins != nil {
			if sl := a.RT.Plugins.ActiveStageLayout(); sl != nil {
				g := geomMemo.Peek()
				stageH := g.stageH
				if a.ChatSplit.StageH > 0 {
					stageH = a.ChatSplit.StageH
				}
				a.ChatSplit.StageW = g.stageW
				ok := sl.BuildStageBody(p, g.stageW, stageH, a.makeStagePaneRenderer(p, g.chatPadRight))
				a.ChatSplit.StageW = 0
				if ok {
					return
				}
			}
		}
		singleChat()
	})
}

func (a *app) buildMacTopRow(p theme.Palette, m locales.Messages, vs *shellViewState) {
	ui.Row().Key("shell-top-row").Style(
		s.Height(func() s.Length { return s.Px(vs.layoutMemo.Get().topInsetH) }), s.NoShrink(true), s.Width(s.Fill),
		s.Padding(0, kit.CardInset, 0, 0), s.Align(s.Stretch),
	).Children(func() {
		type topKey struct {
			standalone, fullyMax, singleStacked, splitTop bool
			railID                                        string
		}
		topMemo := ui.NewMemo(func() topKey {
			ls, g := vs.layoutMemo.Get(), vs.geomMemo.Get()
			if ls.inStandalonePage {
				return topKey{standalone: true, railID: ls.railPageID}
			}
			var splitTop bool
			if !g.slide.FullyMaximized && a.RT != nil && a.RT.Plugins != nil {
				if ts, ok := a.RT.Plugins.ActiveStageLayout().(stateplugins.StageTopRowContributor); ok {
					splitTop = ts.IsSplitRendered(ls.winW, g.stageW)
				}
			}
			return topKey{fullyMax: g.slide.FullyMaximized, singleStacked: g.slide.SingleStacked, splitTop: splitTop}
		})
		ui.DynamicOn(topMemo.Get, func(tk topKey) {
			if tk.standalone {
				pageToolbarFn := a.resolvePageToolbarFn(p, m, a.resolveActiveRailPage(m))
				ui.Row().Key("ext-top-drag").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center), s.Padding(func() s.Edges { return s.Pad(0, 14, 0, vs.geomMemo.Get().titlePadLeft) })).DragWindow().Children(func() {
					if pageToolbarFn != nil {
						ui.Row().Key("page-toolbar-slot").Style(s.Height(28), s.Align(s.Center), s.Gap(4)).Children(pageToolbarFn)
					}
					ui.Spacer()
					sidebarrail.BuildTopRightMetersInline(&a.App, &a.sidebar.rail, p, vs.layoutMemo.Peek().winW, false)
				})
				return
			}
			if !tk.fullyMax {
				baseTopW := func() float32 {
					g := vs.geomMemo.Get()
					if g.curSidebarW < 0.5 {
						return g.stageW + 1
					}
					return g.stageW
				}
				freezeTop := func() bool { g := vs.geomMemo.Get(); return !g.slide.SingleStacked && g.slide.MaxProgress > 0 }
				a.buildStageTopSlot(p, baseTopW, freezeTop, func() float32 { return vs.geomMemo.Get().slide.MaxProgress }, vs.vibrancy, func() {
					if tk.splitTop {
						ui.Dynamic(func() {
							g := vs.geomMemo.Get()
							if a.RT != nil && a.RT.Plugins != nil {
								if ts, ok := a.RT.Plugins.ActiveStageLayout().(stateplugins.StageTopRowContributor); ok {
									ts.BuildStageTopRow(p, g.stageW, g.stageH, g.titlePadLeft, g.chatPadRight, a.makeStageTitleRenderer(p))
								}
							}
						})
						return
					}
					ui.Row().Key("chat-top-row").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(func() s.Edges { g := vs.geomMemo.Get(); return s.Pad(0, g.chatPadRight, 0, g.titlePadLeft) })).DragWindow().Children(func() {
						ui.DynamicOn(a.topTitleKey, func(tk topTitleKey) {
							stageW := vs.geomMemo.Peek().stageW
							if tk.show {
								a.Overlays.EnvCard.SyncStageWidth(stageW)
								a.sessions.BuildChatTitleControl(p)
								ui.Spacer().Style(s.MinWidth(4))
								a.buildMainSessionToolbar(p, m, stageW)
							} else {
								ui.Spacer()
								sidebarrail.BuildTopRightMetersInline(&a.App, &a.sidebar.rail, p, stageW, false)
							}
						})
					})
				})
			}
			if !tk.singleStacked {
				panelframe.BuildPanelTopRowLive(&a.App, &a.panels.frame, p, panelframe.PanelTopRowLiveLayout{
					PanelW: func() float32 { return 1 + vs.geomMemo.Get().geom.TargetInnerW }, PanelProgress: func() float32 { return vs.geomMemo.Get().slide.PanelProgress },
					MaxProgress: func() float32 { return vs.geomMemo.Get().slide.MaxProgress }, LeftPad: func() float32 { return vs.geomMemo.Get().panelTopLeftPad },
					RightPad: func() float32 { return vs.layoutMemo.Get().panelTogglePad }, Compact: func() bool { return vs.layoutMemo.Get().narrowDrawer },
				})
			}
		})
	})
}

func (a *app) resolveStagePane(req stateplugins.PaneRenderReq) *pane.ChatPane {
	m, id := a.EnsurePanes(), req.PaneID
	if id == "" || id == "left" {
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
	if req.Width > 0 {
		cp.StageW = req.Width
	}
	if req.Height > 0 {
		cp.StageH = req.Height
	}
	return cp
}
func (a *app) buildStagePaneTitleControls(p theme.Palette, req stateplugins.StagePaneTopRowReq) {
	cp, keySuffix := a.resolveStagePane(stateplugins.PaneRenderReq{PaneID: req.PaneID, SessionID: req.SessionID}), req.PaneID
	if keySuffix == "" {
		keySuffix = req.Side
	}
	a.sessions.BuildChatTitleControlForPane(p, req.SessionID, cp)
	ui.Spacer().Style(s.MinWidth(4))
	if req.SessionID != "" {
		if req.Focused && cp.StageW > 0 {
			a.Overlays.EnvCard.SyncStageWidth(cp.StageW)
		}
		deskoverlays.BuildEnvironmentToggleFor(&a.App, &a.desktop.overlays, p, req.SessionID, "split-"+keySuffix+"-", req.Focused)
	}
	if req.Split && req.OnClose != nil {
		kit.IconButton(p, kit.IconButtonSpec{Key: "split-close-" + keySuffix, Icon: icons.Close, Label: req.CloseTip, Tooltip: req.CloseTip, Size: 28, IconSize: 13, Radius: p.RBtn, ShrinkZero: true, OnClick: req.OnClose})
	}
}
func (a *app) makeStageTitleRenderer(p theme.Palette) func(stateplugins.StagePaneTopRowReq) {
	return func(req stateplugins.StagePaneTopRowReq) {
		ui.Row().Key("split-"+req.PaneID+"-top-full").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(0, req.PadRight, 0, req.PadLeft)).DragWindow().Children(func() { a.buildStagePaneTitleControls(p, req) })
	}
}
func (a *app) makeStagePaneRenderer(p theme.Palette, rightPad float32) func(stateplugins.PaneRenderReq) {
	return func(req stateplugins.PaneRenderReq) {
		cp := a.resolveStagePane(req)
		if req.SessionID != "" && a.Views[req.SessionID] == nil && a.RT != nil && a.RT.Store != nil {
			a.sessions.ShowSession(req.SessionID)
		}
		prevRender, prevStageW, prevStageH := a.Overlays.RenderPane, a.ChatSplit.StageW, a.ChatSplit.StageH
		a.Overlays.RenderPane = cp
		defer func() {
			a.Overlays.RenderPane, a.ChatSplit.StageW, a.ChatSplit.StageH = prevRender, prevStageW, prevStageH
		}()
		if req.Width > 0 {
			cp.StageW, a.ChatSplit.StageW = req.Width, req.Width
		}
		if req.Height > 0 {
			cp.StageH, a.ChatSplit.StageH = req.Height, req.Height
		}
		if !req.Split || runtime.GOOS == "darwin" {
			chattranscript.BuildChatPaneFor(&a.App, &a.chat.transcript, p, cp)
			return
		}
		keyPrefix, padRight := "split-"+cp.ID+"-", float32(8)
		if cp.ID == pane.SecondaryID && rightPad > padRight {
			padRight = rightPad
		}
		ui.Column().Key(keyPrefix+"card-col").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			topAttrs := []s.Attr{s.Height(kit.MainToolbarHeight), s.NoShrink(true), s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(0, padRight, 0, 10), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineFloat)}
			if !req.Focused {
				topAttrs = append(topAttrs, s.Opacity(0.6))
			}
			ui.Row().Key(keyPrefix + "card-top").Style(topAttrs...).Children(func() {
				a.buildStagePaneTitleControls(p, stateplugins.StagePaneTopRowReq{PaneID: cp.ID, SessionID: req.SessionID, Focused: req.Focused, Split: true, Width: req.Width, Height: req.Height, CloseTip: req.HeaderSlot.CloseTip, OnClose: req.HeaderSlot.OnClose, OnFocus: req.OnFocus})
			})
			ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() { chattranscript.BuildChatPaneFor(&a.App, &a.chat.transcript, p, cp) })
		})
	}
}

func newPluginEngineRunner(rt *pluginruntime.Runtime) turnengine.Runner {
	return turnengine.NewRuntimeRunner(rt)
}

func (a *app) wireSessionSyncBarrier() {
	s := &a.App
	if s.RT == nil || a.turns == nil {
		return
	}
	lifeCtx := cmp.Or(s.RT.LifeCtx, context.Background())
	barrier := a.turns.SyncBarrier()
	s.RT.OnSessionTruncated = func(sid string) { barrier.OnSessionTruncated(lifeCtx, sid) }
	s.RT.OnSessionForked = func(src, dst string) { barrier.OnSessionForked(lifeCtx, src, dst) }
	if s.RT.Store != nil {
		s.RT.Store.OnDeleted(func(sid string) { barrier.OnSessionDeleted(lifeCtx, sid) })
	}
}

func (a *app) makeSyncOpenPanelsWithBarrier() func(bool) {
	s := &a.App
	lastBranch := map[string]string{}
	return func(force bool) {
		panelframe.SyncOpenPanelsWorkspace(s, &a.panels.frame, force)
		cwd := s.CurrentSessionCWD()
		if cur := s.Workspace.BranchCache[cwd].Current; cwd != "" && cur != "" {
			if prev, seen := lastBranch[cwd]; seen && prev != cur {
				a.notifyBranchWorkspaceMutated(cwd)
			}
			lastBranch[cwd] = cur
		}
		turnhost.OnWorkspaceOrSessionChanged(s, s.CurrentID, cwd)
	}
}

func (a *app) executeDeliveryUndoWithBarrier() {
	s := &a.App
	if req := s.AgentRuntime.Workflow.UndoConfirm; req != nil && strings.TrimSpace(req.CWD) != "" && a.turns != nil {
		var paths []string
		if p := strings.TrimSpace(req.Single); p != "" {
			paths = []string{p}
		} else if mgr := s.AgentRuntime.Workflow.FileChanges; mgr != nil && mgr.Store != nil {
			for _, id := range req.ChangeIDs {
				if rec, err := mgr.Store.Load(req.SessionID, id); err == nil && rec.Path != "" {
					paths = append(paths, rec.Path)
				}
			}
		}
		a.turns.SyncBarrier().OnWorkspaceMutated(req.CWD, paths...)
	}
	turnhost.ExecuteDeliveryUndo(s, &a.turnHost)
}

func (a *app) executeRevertWithFilesWithBarrier(undoFiles bool) {
	s := &a.App
	if undoFiles && a.turns != nil {
		if st := s.AgentRuntime.Workflow.RevertModal; st != nil && !st.Checking && !st.Submitting && strings.TrimSpace(st.CWD) != "" {
			var paths []string
			for _, f := range st.Plan.Files {
				if p := strings.TrimSpace(f.Path); p != "" {
					paths = append(paths, p)
				}
			}
			a.turns.SyncBarrier().OnWorkspaceMutated(st.CWD, paths...)
		}
	}
	turnhost.ExecuteRevertWithFiles(s, &a.turnHost, undoFiles, a.turns.StartTurn)
}

func (a *app) notifyBranchWorkspaceMutated(cwd string) {
	if a != nil && a.turns != nil && strings.TrimSpace(cwd) != "" {
		a.turns.SyncBarrier().OnWorkspaceMutated(cwd, ".git/HEAD")
	}
}
