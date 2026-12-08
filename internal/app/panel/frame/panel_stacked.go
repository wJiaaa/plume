// panel_stacked.go 负责单屏窄窗下的「对话在上、面板在下」上下排判定、纵向拖拽调高与竖向全屏展开/折叠过渡。
package frame

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// MainStageLayout 描述主舞台与底部堆叠面板的响应式几何与状态源，
// 使横排/上下排切换、面板开合与竖向全屏展开/折叠期间仅更新样式与底部面板子树，chatContent 始终零重挂载。
type MainStageLayout struct {
	StageH        func() float32
	PanelProgress func() float32
	MaxProgress   func() float32
	Stacked       func() bool
	Compact       func() bool
}

type stackedStageSnap struct {
	stageH        float32
	panelProgress float32
	maxProgress   float32
	stacked       bool
	compact       bool
	panelOpen     bool
	panelH        float32
	targetH       float32
	shownH        float32
	bodyH         float32
	baseChatH     float32
	chatH         float32
	stackGap      float32
	chatStageH    float32
	showPanel     bool
	canVertResize bool
}

// ShouldStackSinglePanel 判断单屏主窗口工作区宽度不足以同时容纳最小对话列与最小面板列时，是否应采用对话在上、面板在下的上下排轴向。
// 判定仅依赖几何尺寸与非全屏态，不绑定 PanelOpen，确保面板在窄窗执行关闭动画期间仍留在底部平滑收起，不会中途跳回右侧并排。
func ShouldStackSinglePanel(a *state.App, availableW, stageH float32, maximized bool) bool {
	if a == nil || maximized {
		return false
	}
	if availableW <= 0 || availableW >= kit.ContentMinWidth+kit.PanelMinWidth {
		return false
	}
	return stageH <= 0 || stageH >= paneStackedChatMin+paneStackedPanelMin+paneStackedGap
}

// SingleStackedPanelHeight 按当前会话 VerticalShare 计算单屏上下排时的面板高度并夹紧到安全上下界。
func SingleStackedPanelHeight(a *state.App, stageH float32) float32 {
	if stageH <= 0 {
		return paneStackedPanelMin
	}
	share := paneDefaultShare
	if a != nil && a.Panels.SessionPanels != nil {
		if st := a.Panels.SessionPanels[a.CurrentID]; st != nil && st.VerticalShare > 0 {
			share = min(paneMaxShare, max(paneMinShare, st.VerticalShare))
		}
	}
	maxH := max(paneStackedPanelMin, stageH-paneStackedChatMin-paneStackedGap)
	return min(maxH, max(paneStackedPanelMin, float32(math.Round(float64(stageH*share)))))
}

func computeStackedStageSnap(a *state.App, cfg MainStageLayout) stackedStageSnap {
	_ = a.Signals.Watch(kit.DomainPanel)
	_ = a.Signals.Watch(kit.DomainLayout)
	var snap stackedStageSnap
	if cfg.StageH != nil {
		snap.stageH = cfg.StageH()
	}
	if cfg.PanelProgress != nil {
		snap.panelProgress = cfg.PanelProgress()
	}
	if cfg.MaxProgress != nil {
		snap.maxProgress = cfg.MaxProgress()
	}
	if cfg.Stacked != nil {
		snap.stacked = cfg.Stacked()
	}
	if cfg.Compact != nil {
		snap.compact = cfg.Compact()
	}
	snap.panelOpen = a.Panels.PanelOpen
	if snap.stacked {
		snap.panelH = SingleStackedPanelHeight(a, snap.stageH)
		fullH := max(snap.panelH, snap.stageH)
		snap.targetH = kit.LerpFloat32(snap.panelH, fullH, snap.maxProgress)
		if snap.maxProgress > 0 && snap.maxProgress < 1 {
			snap.targetH = float32(math.Round(float64(snap.targetH)))
		}
		snap.shownH = kit.SplitShellWidth(snap.targetH, snap.panelProgress)
		snap.bodyH = max(float32(0), kit.SplitShellWidth(snap.targetH, 1)-1)
		snap.baseChatH = max(float32(0), snap.stageH-snap.panelH-paneStackedGap)
		snap.chatH = snap.baseChatH
	}
	snap.showPanel = snap.stacked && snap.shownH >= 1
	if snap.showPanel {
		snap.stackGap = float32(math.Round(float64(paneStackedGap * max(float32(0), 1-snap.maxProgress))))
	}
	snap.chatStageH = snap.stageH
	if snap.stacked {
		if snap.maxProgress > 0 && snap.baseChatH > 0 {
			snap.chatStageH = snap.baseChatH
		} else if snap.showPanel {
			snap.chatStageH = max(float32(0), snap.stageH-snap.shownH-snap.stackGap)
		}
	}
	snap.canVertResize = snap.stacked && snap.panelOpen && !a.Panels.PanelHeader.Maximized &&
		snap.panelProgress >= 0.99 && snap.maxProgress <= 0.01 &&
		snap.stageH >= paneStackedChatMin+paneStackedPanelMin+paneStackedGap
	return snap
}

// BuildMainStageLayout 在主卡片内维护稳定的「对话舞台 + 可选底部堆叠面板」槽位树：
// 无论横排与上下排切换、面板开合还是窄窗竖向全屏展开/折叠，chatContent 始终留在同一父节点路径下，避免重挂载导致入场动效重播或输入框丢焦。
func BuildMainStageLayout(a *state.App, h *Host, p theme.Palette, cfg MainStageLayout, chatContent func()) {
	v := &view{App: a, host: h.orEmpty()}
	snapMemo := ui.NewMemo(func() stackedStageSnap {
		return computeStackedStageSnap(a, cfg)
	})

	ui.Effect(func() {
		snap := snapMemo.Get()
		if snap.stacked {
			v.pruneDisabledPluginTabs(false)
			a.Panels.PanelLastBodyW = 0
			if !snap.showPanel && !snap.panelOpen {
				a.Panels.PanelRect = ui.Rect{}
			}
		}
		if snap.stacked || snap.chatStageH > 0 {
			a.ChatSplit.StageH = snap.chatStageH
		}
		if !snap.canVertResize && a.Panels.SessionPanels != nil {
			if st := a.Panels.SessionPanels[a.CurrentID]; st != nil {
				st.VertDragActive, st.VertDragDeltaY = false, 0
			}
		}
	})

	host := ui.Box().Key("single-stacked-host").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
	host.Children(func() {
		col := ui.Column().Key("single-stacked-col").Style(
			s.Width(s.Fill), s.Height(s.Fill),
			s.Dynamic(func() s.Attr {
				return s.Gap(snapMemo.Get().stackGap)
			}),
		)
		col.Children(func() {
			chatClip := ui.Row().Key("single-stacked-chat").Style(
				s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch),
				s.When(func() bool {
					snap := snapMemo.Get()
					return snap.stacked && snap.maxProgress > 0
				}, s.Overflow(s.Clip)),
			).IgnoreInput(func() bool {
				snap := snapMemo.Get()
				return snap.stacked && snap.maxProgress > 0
			})
			chatClip.Children(func() {
				chatInner := ui.Row().Key("single-stacked-chat-inner").Style(
					s.Width(s.Fill), s.Align(s.Stretch),
					s.Dynamic(func() s.Attr {
						snap := snapMemo.Get()
						if snap.stacked && snap.maxProgress > 0 && snap.baseChatH > 0 {
							return s.Of(s.Height(snap.baseChatH), s.NoShrink(true))
						}
						return s.Of(s.Grow(1), s.MinHeight(0))
					}),
				)
				chatInner.DrawOver(func(painter *ui.Painter, r ui.Rect) {
					snap := snapMemo.Peek()
					if snap.stacked && snap.maxProgress > 0 && snap.baseChatH > 0 {
						painter.Fill(r, p.Shell.Alpha(min(float32(1), snap.maxProgress)), 0)
					}
				})
				initSnap := snapMemo.Peek()
				prevStageH := a.ChatSplit.StageH
				if initSnap.stacked || initSnap.chatStageH > 0 {
					a.ChatSplit.StageH = initSnap.chatStageH
				}
				chatInner.Children(chatContent)
				a.ChatSplit.StageH = prevStageH
			})

			ui.Show(func() bool { return snapMemo.Get().showPanel }, func() {
				v.buildStackedBottomPanel(p, snapMemo)
			})
		})

		ui.Show(func() bool { return snapMemo.Get().canVertResize }, func() {
			v.buildStackedVertResizer(snapMemo)
		})
	})
}

func (a *view) buildStackedBottomPanel(p theme.Palette, snapMemo *ui.Memo[stackedStageSnap]) {
	shell := ui.Column().Key("panel-shell").Ref(&a.Panels.PanelHandle).Style(
		s.Height(func() s.Length { return s.Px(snapMemo.Get().shownH) }),
		s.NoShrink(true), s.Width(s.Fill), s.Background(p.Shell),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(func() s.Color {
			return p.LineFloat.Alpha(max(float32(0), 1-snapMemo.Get().maxProgress))
		}),
		s.Overflow(s.Clip),
	).IgnoreInput(func() bool { return !snapMemo.Get().panelOpen })

	shellSize := shell.Size()
	ui.Effect(func() {
		_ = shellSize.Get()
		_ = snapMemo.Get()
		if shell.Valid() {
			a.Panels.PanelRect = shell.Bounds()
		}
	})
	ui.OnCleanup(func() {
		a.Panels.PanelRect = ui.Rect{}
	})

	shell.Children(func() {
		// 内部保持目标定高并由外层按 shownH 裁切，避免开合滑行期间开始页居中抖动或终端逐帧触发 SIGWINCH。
		body := ui.Column().Key("panel-body").Style(
			s.Height(func() s.Length { return s.Px(snapMemo.Get().bodyH) }),
			s.NoShrink(true), s.Width(s.Fill), s.Background(p.Shell),
		).IgnoreInput(func() bool { return !snapMemo.Get().panelOpen })
		body.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			if prog := snapMemo.Peek().panelProgress; prog < 0.999 {
				painter.Fill(r, p.Shell.Alpha(1-prog), 0)
			}
		})
		body.Children(func() {
			ui.Row().Key("panel-stacked-header").Style(
				s.Height(kit.MainToolbarHeight), s.NoShrink(true), s.Width(s.Fill),
				s.Align(s.Center), s.Padding(0, 8, 0, 10),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineFloat),
			).Children(func() {
				initSnap := snapMemo.Peek()
				a.buildPanelHeaderControls(p, initSnap.compact, p.Shell, func() bool { return initSnap.maxProgress > 0 })
			})
			a.buildPanelPane(p, nil, nil)
		})
	})
}

func (a *view) buildStackedVertResizer(snapMemo *ui.Memo[stackedStageSnap]) {
	st := a.ensureSessionPanelWidthSlot(a.CurrentID)
	m := locales.In(currentLocale())
	var dragStartWinY float32
	hit := ui.Box().Key("single-panel-vert-resizer").Role(ui.RoleSplitter).Label(m.PanelResizeLabel()).Style(
		s.Position(s.Absolute), s.Left(0), s.Right(0),
		s.Top(func() s.Length { return s.Px(max(float32(0), snapMemo.Get().chatH-2)) }),
		s.Height(paneSplitterHit), s.ZIndex(20), s.Cursor(s.CursorResizeRow),
	)
	hit.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			if ev.Clicks == 2 {
				st.VertDragActive, st.VertDragDeltaY = false, 0
				st.VerticalShare = paneDefaultShare
				a.Signals.Notify(kit.DomainLayout)
				return
			}
			st.VertDragActive = true
			st.VertDragStartH = snapMemo.Peek().panelH
			st.VertDragDeltaY = 0
			dragStartWinY = ev.Window.Y
		case ui.PointerMove:
			if !st.VertDragActive {
				return
			}
			st.VertDragDeltaY = ev.Window.Y - dragStartWinY
			stageH := snapMemo.Peek().stageH
			if math.Abs(float64(st.VertDragDeltaY)) > 1 && stageH > 0 {
				maxH := max(paneStackedPanelMin, stageH-paneStackedChatMin-paneStackedGap)
				nextH := min(maxH, max(paneStackedPanelMin, st.VertDragStartH-st.VertDragDeltaY))
				st.VerticalShare = min(paneMaxShare, max(paneMinShare, nextH/stageH))
				a.Signals.Notify(kit.DomainLayout)
			}
		case ui.PointerRelease, ui.PointerCancel:
			if st.VertDragActive {
				st.VertDragActive, st.VertDragDeltaY = false, 0
			}
		}
	})
	ui.OnCleanup(func() {
		st.VertDragActive, st.VertDragDeltaY = false, 0
	})
}

// BuildSingleStackedLayout 在单屏窄窗下渲染「对话在上、面板在下」的上下排容器（4px 间距、自带标签行与纵向拖拽调高）。
func BuildSingleStackedLayout(a *state.App, h *Host, p theme.Palette, stageH, panelProgress float32, compact bool, chatContent func()) {
	BuildMainStageLayout(a, h, p, MainStageLayout{
		StageH:        func() float32 { return stageH },
		PanelProgress: func() float32 { return panelProgress },
		MaxProgress:   func() float32 { return 0 },
		Stacked:       func() bool { return true },
		Compact:       func() bool { return compact },
	}, chatContent)
}

// SplitProgressSnapEps 定义侧栏/面板弹簧滑行尾帧的吸附阈值，消除亚像素抖动导致的重排。
const SplitProgressSnapEps float32 = 0.002

// SnapSplitProgress 钳制弹簧滑行进度并吸附极小尾帧，返回吸附后的进度及是否仍在运动。
func SnapSplitProgress(raw float32, open bool) (float32, bool) {
	p := min(float32(1), max(float32(0), raw))
	if open && p >= 1-SplitProgressSnapEps {
		return 1, false
	}
	if !open && p <= SplitProgressSnapEps {
		return 0, false
	}
	return p, true
}

// PanelSlideLayout 汇总当前帧右侧面板的开关、全屏与上下排滑行状态。
type PanelSlideLayout struct {
	Open, WantMax, MaxMoving, FullyMaximized, SingleStacked bool
	PanelProgress, MaxProgress                              float32
}

// PanelHorizontalGeometry 描述横排右侧面板在当前滑行帧的目标内宽与对话剩余宽度。
type PanelHorizontalGeometry struct {
	RegularInnerW, FullInnerW, TargetInnerW, CurPanelW, BasePanelW, ChatRemainingW float32
}

// HorizontalGeometry 计算横排右侧面板在当前帧的几何尺寸。
func (sl PanelSlideLayout) HorizontalGeometry(frameInnerW, curSidebarW, panelW float32) PanelHorizontalGeometry {
	if sl.SingleStacked {
		return PanelHorizontalGeometry{}
	}
	regularInnerW := max(float32(0), panelW-1)
	fullInnerW := regularInnerW
	if frameInnerW > 0 {
		fullInnerW = max(regularInnerW, frameInnerW-curSidebarW)
	}
	targetInnerW := kit.LerpFloat32(regularInnerW, fullInnerW, sl.MaxProgress)
	if sl.MaxProgress > 0 && sl.MaxProgress < 1 {
		targetInnerW = float32(math.Round(float64(targetInnerW)))
	}
	curPanelW := kit.SplitShellWidth(targetInnerW, sl.PanelProgress)
	return PanelHorizontalGeometry{
		RegularInnerW: regularInnerW, FullInnerW: fullInnerW, TargetInnerW: targetInnerW,
		CurPanelW: curPanelW, BasePanelW: kit.SplitShellWidth(regularInnerW, sl.PanelProgress),
		ChatRemainingW: max(float32(0), fullInnerW-curPanelW),
	}
}

// BuildFrozenStageSlot 为主舞台或 macOS 顶行包一层稳定键控槽位：全屏展开/折叠途中定宽裁剪并柔和淡隐，全程零重挂 content。
func BuildFrozenStageSlot(clipKey, innerKey string, baseW func() float32, freeze, clipCond func() bool, maxProgress func() float32, veilColor func() (s.Color, bool), content func()) {
	clip := ui.Row().Key(clipKey).Style(
		s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Stretch),
		s.When(clipCond, s.Overflow(s.Clip)),
	).IgnoreInput(clipCond)
	clip.Children(func() {
		inner := ui.Row().Key(innerKey).Style(
			s.Height(s.Fill), s.Align(s.Stretch),
			s.Dynamic(func() s.Attr {
				if freeze() {
					if w := baseW(); w > 0 {
						return s.Of(s.Width(w), s.NoShrink(true))
					}
				}
				return s.Of(s.Grow(1), s.MinWidth(0))
			}),
		)
		inner.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			if col, ok := veilColor(); ok {
				if mp := maxProgress(); mp > 0 {
					painter.Fill(r, col.Alpha(min(float32(1), mp)), 0)
				}
			}
		})
		ui.Watch(maxProgress, func(_, _ float32) { inner.Repaint() })
		inner.Children(content)
	})
}
