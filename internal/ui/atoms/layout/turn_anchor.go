// turn_anchor.go 定义主对话与群聊共用的发送回合锚定几何常量、滑行节奏与目标净高计算函数。
package layout

import "time"

const (
	// TurnAnchorTopPadding 是对话流滚动区的顶部内边距（px）。
	TurnAnchorTopPadding float32 = 20
	// TurnAnchorTopContextRatio 是发新消息滑到位后上方保留上一轮上下文的默认比例（约 20%）。
	TurnAnchorTopContextRatio float32 = 0.20
	// TurnAnchorMinTopContext 与 TurnAnchorMaxTopContext 限制顶部上下文保留高度（px）。
	TurnAnchorMinTopContext float32 = 48
	TurnAnchorMaxTopContext float32 = 180
	// TurnAnchorMaxTopRatio 防止矮屏下顶部上下文占比过大挤压回复空间。
	TurnAnchorMaxTopRatio float32 = 0.35
	// TurnAnchorMinTargetSpace 是启用回合锚定最小高所需的最小可用高度（px）。
	TurnAnchorMinTargetSpace float32 = 120
	// TurnAnchorGlideDuration 是发送/编辑重发后视口平滑滑到位的时长（220ms）。
	TurnAnchorGlideDuration = 220 * time.Millisecond
	// TurnAnchorRetargetDelta 是滑行中途视口高度变化超过该阈值（px）时重设终点的死区。
	TurnAnchorRetargetDelta float32 = 8
	// TurnAnchorBubbleLead 在滑行进入最后 85ms 缓停尾段时放行气泡弹出。
	TurnAnchorBubbleLead = 85 * time.Millisecond
	// TurnAnchorBubbleMaxWait 是等待滑行期间隐藏新气泡的兜底上限。
	TurnAnchorBubbleMaxWait = TurnAnchorGlideDuration - TurnAnchorBubbleLead
	// TurnAnchorFarAwayMultiplier 规定离底超过多少屏时直接到位而不播滑行。
	TurnAnchorFarAwayMultiplier float32 = 1.5
)

// ComputeTurnAnchorTargetSpace 根据列表视口高度与底栏预留计算本回合最小目标净高：
// 顶部保留约 20%（受最小/最大像素与矮屏占比保护）展示上一轮上下文，其余区域留给新回合向下生长。
func ComputeTurnAnchorTargetSpace(viewH, bottomInset float32) float32 {
	usableH := viewH - TurnAnchorTopPadding - bottomInset
	if usableH <= TurnAnchorMinTargetSpace {
		return 0
	}
	topContext := min(TurnAnchorMaxTopContext, max(TurnAnchorMinTopContext, usableH*TurnAnchorTopContextRatio))
	if maxTop := usableH * TurnAnchorMaxTopRatio; topContext > maxTop {
		topContext = maxTop
	}
	return max(0, usableH-topContext)
}
