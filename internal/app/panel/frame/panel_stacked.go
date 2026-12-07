// panel_stacked.go 负责单屏窄窗下的「对话在上、面板在下」上下排判定、纵向拖拽调高与竖向全屏展开/折叠过渡。
package frame

import (
	"math"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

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

// BuildMainStageLayout 在主卡片内维护稳定的「对话舞台 + 可选底部堆叠面板」槽位树：
// 无论横排与上下排切换、面板开合还是窄窗竖向全屏展开/折叠，chatContent 始终留在同一父节点路径下，避免重挂载导致入场动效重播或输入框丢焦。
func BuildMainStageLayout(a *state.App, h *Host, c *ui.Context, p theme.Palette, stageH, panelProgress, maxProgress float32, stacked, compact bool, chatContent func()) {
	v := &view{App: a, host: h.orEmpty()}
	var panelH, targetH, shownH, baseChatH float32
	if stacked {
		v.pruneDisabledPluginTabs(c)
		panelH = SingleStackedPanelHeight(a, stageH)
		fullH := max(panelH, stageH)
		targetH = kit.LerpFloat32(panelH, fullH, maxProgress)
		if maxProgress > 0 && maxProgress < 1 {
			targetH = float32(math.Round(float64(targetH)))
		}
		shownH = kit.SplitShellWidth(targetH, panelProgress)
		baseChatH = max(float32(0), stageH-panelH-paneStackedGap)
		a.Panels.PanelLastBodyW = 0
	}
	showPanel := stacked && shownH >= 1
	if stacked && !showPanel && !a.Panels.PanelOpen {
		a.Panels.PanelRect = ui.Rect{}
	}
	canVertResize := stacked && a.Panels.PanelOpen && !a.Panels.PanelHeader.Maximized &&
		panelProgress >= 0.99 && maxProgress <= 0.01 &&
		stageH >= paneStackedChatMin+paneStackedPanelMin+paneStackedGap
	if !canVertResize && a.Panels.SessionPanels != nil {
		if st := a.Panels.SessionPanels[a.CurrentID]; st != nil {
			st.VertDragActive, st.VertDragDeltaY = false, 0
		}
	}

	var stackGap float32
	if showPanel {
		stackGap = float32(math.Round(float64(paneStackedGap * max(float32(0), 1-maxProgress))))
	}
	chatStageH := stageH
	if stacked {
		if maxProgress > 0 && baseChatH > 0 {
			chatStageH = baseChatH
		} else if showPanel {
			chatStageH = max(float32(0), stageH-shownH-stackGap)
		}
	}

	host := ui.Box(c.Key("single-stacked-host")).Grow(1).MinWidth(0).FillHeight()
	host.Children(func() {
		col := ui.Column(c.Key("single-stacked-col")).Fill()
		if stackGap > 0 {
			col.Gap(stackGap)
		}
		col.Children(func() {
			chatClip := ui.Row(c.Key("single-stacked-chat")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch)
			if stacked && maxProgress > 0 {
				chatClip.Clip().IgnoreInput(true)
			}
			chatClip.Children(func() {
				chatInner := ui.Row(c.Key("single-stacked-chat-inner")).FillWidth().AlignItems(ui.Stretch)
				if stacked && maxProgress > 0 && baseChatH > 0 {
					chatInner.Height(baseChatH).Shrink(0)
					scrim := p.Shell.Alpha(min(float32(1), maxProgress))
					chatInner.DrawOver(func(painter *ui.Painter, r ui.Rect) {
						painter.Fill(r, scrim, 0)
					})
				} else {
					chatInner.Grow(1).MinHeight(0)
				}
				prevStageH := a.ChatSplit.StageH
				a.ChatSplit.StageH = chatStageH
				chatInner.Children(chatContent)
				a.ChatSplit.StageH = prevStageH
			})
			if showPanel {
				bodyH := max(float32(0), kit.SplitShellWidth(targetH, 1)-1)
				borderAlpha := max(float32(0), 1-maxProgress)
				shell := ui.Column(c.Key("panel-shell")).Height(shownH).Shrink(0).FillWidth().
					Background(p.Shell).BorderWidth(1, 0, 0, 0).BorderColor(p.LineFloat.Alpha(borderAlpha)).Clip().Bind(&a.Panels.PanelHandle)
				if !a.Panels.PanelOpen {
					shell.IgnoreInput(true)
				}
				a.Panels.PanelRect = shell.Bounds()
				shell.Children(func() {
					// 内部保持目标定高并由外层按 shownH 裁切，避免开合滑行期间开始页居中抖动或终端逐帧触发 SIGWINCH。
					body := ui.Column(c.Key("panel-body")).Height(bodyH).Shrink(0).FillWidth().Background(p.Shell)
					if panelProgress < 0.999 {
						scrim := p.Shell.Alpha(1 - panelProgress)
						body.DrawOver(func(painter *ui.Painter, r ui.Rect) {
							painter.Fill(r, scrim, 0)
						})
					}
					if !a.Panels.PanelOpen {
						body.IgnoreInput(true)
					}
					body.Children(func() {
						ui.Row(c.Key("panel-stacked-header")).Height(kit.MainToolbarHeight).Shrink(0).FillWidth().
							AlignItems(ui.Center).Padding(0, 8, 0, 10).
							BorderWidth(0, 0, 1, 0).BorderColor(p.LineFloat).Children(func() {
							v.buildPanelHeaderControls(c, p, compact, p.Shell, maxProgress > 0)
						})
						v.buildPanelPane(c, p, 0, 0)
					})
				})
			}
		})

		// 纵向拖拽调高热区：严格遵守 MyGo !held 与 PressCanceled 双路径清态。
		if canVertResize {
			st := v.ensureSessionPanelWidthSlot(a.CurrentID)
			m := locales.In(c.Locale())
			chatH := max(float32(0), stageH-panelH-paneStackedGap)
			hit := ui.Box(c.Key("single-panel-vert-resizer")).Absolute().
				Left(0).Right(0).Top(max(float32(0), chatH-2)).Height(paneSplitterHit).
				ZIndex(20).Cursor(ui.CursorResizeRow).Role(ui.RoleSplitter).Label(m.PanelResizeLabel())
			_, dy, held := hit.Dragged()
			switch {
			case hit.PressCanceled():
				st.VertDragActive, st.VertDragDeltaY = false, 0
			case hit.DoubleClicked():
				st.VertDragActive, st.VertDragDeltaY = false, 0
				st.VerticalShare = paneDefaultShare
			case held:
				if !st.VertDragActive {
					st.VertDragActive = true
					st.VertDragStartH = panelH
					st.VertDragDeltaY = 0
				}
				st.VertDragDeltaY += dy
				if math.Abs(float64(st.VertDragDeltaY)) > 1 && stageH > 0 {
					maxH := max(paneStackedPanelMin, stageH-paneStackedChatMin-paneStackedGap)
					nextH := min(maxH, max(paneStackedPanelMin, st.VertDragStartH-st.VertDragDeltaY))
					st.VerticalShare = min(paneMaxShare, max(paneMinShare, nextH/stageH))
				}
			default:
				if st.VertDragActive {
					st.VertDragActive, st.VertDragDeltaY = false, 0
				}
			}
		}
	})
}

// BuildSingleStackedLayout 在单屏窄窗下渲染「对话在上、面板在下」的上下排容器（4px 间距、自带标签行与纵向拖拽调高）。
func BuildSingleStackedLayout(a *state.App, h *Host, c *ui.Context, p theme.Palette, stageH, panelProgress float32, compact bool, chatContent func()) {
	BuildMainStageLayout(a, h, c, p, stageH, panelProgress, 0, true, compact, chatContent)
}
