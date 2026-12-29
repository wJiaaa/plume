// turn_anchor.go 实现发送消息后的活跃回合单行最小高计算、平滑推顶滑行、上滚裁切回收与锚定容器行渲染。
package viewport

import (
	"math"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/ui/atoms/layout"
)

const (
	// TopPadding 为对话流列表顶部基准内边距。
	TopPadding = layout.TurnAnchorTopPadding
	// TurnAnchorGlideDuration 为新回合发送后视口平滑推顶的时长。
	TurnAnchorGlideDuration = layout.TurnAnchorGlideDuration
	// TurnAnchorRetargetDelta 为滑行期底边距变化触发重算终点的最小像素阈值。
	TurnAnchorRetargetDelta = layout.TurnAnchorRetargetDelta
)

// TurnAnchorInputs 汇总计算活跃回合最小高所需的视口净高、实测行高与流式活跃状态。
type TurnAnchorInputs struct {
	ViewH            float32
	BottomInset      float32
	AnchoredRowH     float32
	AnchoredContentH float32
	Live             bool
}

// TurnAnchorSnapResult 描述快照帧内活跃回合容器行的位置索引与目标最小高度。
type TurnAnchorSnapResult struct {
	AnchorIdx int
	MinHeight float32
}

// ComputeTurnAnchorTargetSpace 委托 layout.ComputeTurnAnchorTargetSpace 计算本回合最小目标净高。
func ComputeTurnAnchorTargetSpace(viewH, bottomInset float32) float32 {
	return layout.ComputeTurnAnchorTargetSpace(viewH, bottomInset)
}

// FindTurnAnchorRowIndex 在对话流条目中逆向查找锚定消息对应的用户气泡行下标。
func FindTurnAnchorRowIndex(items []statetranscript.TranscriptItem, msgID int) int {
	if msgID <= 0 {
		return -1
	}
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == statetranscript.ItemUser && items[i].Msg != nil && items[i].Msg.Id == msgID {
			return i
		}
	}
	return -1
}

func reconcileFrozenTurnAnchor(
	vp *statetranscript.TranscriptViewport,
	scrollSt *ui.ScrollState,
	anchorIdx int,
	in TurnAnchorInputs,
) TurnAnchorSnapResult {
	curY := kit.ScrollY(scrollSt)
	curMax := kit.ScrollMaxY(scrollSt)
	if curMax > 0.5 {
		rowH := in.AnchoredRowH
		if rowH <= 0.5 {
			rowH = vp.TurnAnchor.MinHeight
		}
		visibleH := max(0, rowH-max(0, curMax-curY))
		vp.TurnAnchor.MinHeight = min(vp.TurnAnchor.MinHeight, visibleH)
	}
	if vp.TurnAnchor.MinHeight <= 0.5 || (in.AnchoredContentH > 0.5 && vp.TurnAnchor.MinHeight <= in.AnchoredContentH+0.5) {
		vp.TurnAnchor.MinHeight = 0
		if !in.Live {
			vp.ClearTurnAnchor()
			return TurnAnchorSnapResult{AnchorIdx: -1}
		}
	}
	return TurnAnchorSnapResult{AnchorIdx: anchorIdx, MinHeight: vp.TurnAnchor.MinHeight}
}

// ReconcileTurnAnchorSnap 决定是否将活跃回合封装为单一 ItemAnchoredTurn 行及其最小高度：
//   - 内容未超 targetSpace 时行高恒为 targetSpace，流式更新、工具组入场与尾槽消失对列表几何零扰动；
//   - 内容超过 targetSpace 后外层高度自动随内容增长并由原生 FollowEnd 无缝跟底，流式结束即拆回普通行；
//   - 用户手动上滚后冻结并随滚离平滑收窄最小高，避免回底残余空白。
func ReconcileTurnAnchorSnap(
	vp *statetranscript.TranscriptViewport,
	scrollSt *ui.ScrollState,
	items []statetranscript.TranscriptItem,
	hasLater, holding bool,
	in TurnAnchorInputs,
) TurnAnchorSnapResult {
	none := TurnAnchorSnapResult{AnchorIdx: -1}
	if vp == nil || vp.TurnAnchor.MsgID <= 0 {
		return none
	}
	if hasLater {
		vp.ClearTurnAnchor()
		return none
	}
	anchorIdx := FindTurnAnchorRowIndex(items, vp.TurnAnchor.MsgID)
	// 未找到或处于首轮（上方无历史内容）时无需最小高封装，避免首轮撑出假滚动条。
	if anchorIdx <= 0 {
		vp.TurnAnchor.MinHeight = 0
		if !vp.TurnAnchor.PendingScroll && !vp.TurnAnchor.Gliding {
			vp.ClearTurnAnchor()
		}
		return none
	}
	if in.ViewH <= 0.5 {
		if vp.TurnAnchor.MinHeight > 0.5 {
			return TurnAnchorSnapResult{AnchorIdx: anchorIdx, MinHeight: vp.TurnAnchor.MinHeight}
		}
		return none
	}
	targetSpace := ComputeTurnAnchorTargetSpace(in.ViewH, in.BottomInset)
	if targetSpace <= 0.5 {
		vp.ClearTurnAnchor()
		return none
	}
	if vp.TurnAnchor.Frozen {
		return reconcileFrozenTurnAnchor(vp, scrollSt, anchorIdx, in)
	}
	if holding {
		return TurnAnchorSnapResult{AnchorIdx: anchorIdx, MinHeight: vp.TurnAnchor.MinHeight}
	}
	if !vp.TurnAnchor.PendingScroll && !vp.TurnAnchor.Gliding && in.AnchoredContentH >= targetSpace-0.5 {
		vp.TurnAnchor.MinHeight = 0
		if !in.Live {
			vp.ClearTurnAnchor()
			return none
		}
		return TurnAnchorSnapResult{AnchorIdx: anchorIdx, MinHeight: 0}
	}
	vp.TurnAnchor.MinHeight = targetSpace
	return TurnAnchorSnapResult{AnchorIdx: anchorIdx, MinHeight: targetSpace}
}

// StartTurnAnchorGlide 启动新回合发送后的 220ms 平滑上推滑行，并在短会话未溢出时安全结束滑行态。
func StartTurnAnchorGlide(
	c *ui.Context,
	vp *statetranscript.TranscriptViewport,
	listEl *ui.ListElement[statetranscript.TranscriptItem, string],
	scrollSt *ui.ScrollState,
	now time.Time,
	tracker *TurnAnchorTracker,
) {
	listEl.HoldPlace()
	vp.TurnAnchor.Gliding = true
	vp.TurnAnchor.GlideEndAt = now.Add(TurnAnchorGlideDuration)
	if tracker != nil {
		tracker.glideGoal = -1
	}
	scrollSt.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: TurnAnchorGlideDuration,
		Ease:     anim.EasePlumeOut,
	})
	if c != nil {
		c.After(32*time.Millisecond, func() {
			if vp.ListEl != listEl || !vp.TurnAnchor.Gliding || scrollSt == nil {
				return
			}
			// 短会话叠加最小高后仍未溢出（MaxY==0）时不会触发滚动监视器，首帧测量后再结束滑行。
			if !ui.Untrack(scrollSt.Scrolling) && ui.Untrack(scrollSt.MaxY) <= 0.5 {
				vp.TurnAnchor.Gliding = false
				listEl.ScrollToEnd()
			}
		})
	}
}

// SnapTurnAnchorToEnd 在减弱动效、历史分窗或远距离发送时瞬切到列表末行，并在下一拍复核对齐。
func SnapTurnAnchorToEnd(
	c *ui.Context,
	vp *statetranscript.TranscriptViewport,
	listEl *ui.ListElement[statetranscript.TranscriptItem, string],
	scrollSt *ui.ScrollState,
	itemCount int,
	startGen uint64,
	readReleaseGen func() uint64,
) {
	if itemCount > 0 {
		listEl.ScrollTo(itemCount-1, s.End)
	} else {
		listEl.ScrollToEnd()
	}
	if c == nil {
		return
	}
	c.Post(func() {
		if readReleaseGen != nil && readReleaseGen() != startGen {
			return
		}
		if vp.ListEl != listEl || vp.PendingJumpMsgID != 0 || vp.PendingAnchorKey != "" || vp.Returning || !vp.HoldUntil.IsZero() {
			return
		}
		if scrollSt != nil && ui.Untrack(scrollSt.Scrolling) {
			return
		}
		listEl.ScrollToEnd()
	})
}

// TurnAnchorSnapEffectsSpec 描述消费回合锚定待滚副作用所需的上下文、列表状态与滑行追踪器。
type TurnAnchorSnapEffectsSpec struct {
	Context           *ui.Context
	Viewport          *statetranscript.TranscriptViewport
	ListEl            *ui.ListElement[statetranscript.TranscriptItem, string]
	ScrollState       *ui.ScrollState
	TurnAnchorIdx     int
	ListItemCount     int
	FollowReleasedSig *ui.Signal[bool]
	ResizeAnchor      *layout.ResizeScrollAnchor
	Reduced           func() bool
	ReadReleaseGen    func() uint64
	Tracker           *TurnAnchorTracker
}

// ApplyTurnAnchorSnapEffects 在新回合快照落地首帧执行推顶滑行或瞬切回底。
func ApplyTurnAnchorSnapEffects(spec TurnAnchorSnapEffectsSpec) {
	vp := spec.Viewport
	listEl := spec.ListEl
	if vp == nil || listEl == nil || !vp.TurnAnchor.PendingScroll {
		return
	}
	vp.TurnAnchor.PendingScroll = false
	spec.ResizeAnchor.ClearLock()
	spec.FollowReleasedSig.Set(false)

	startGen := uint64(0)
	if spec.ReadReleaseGen != nil {
		startGen = spec.ReadReleaseGen()
	}
	reduced := spec.Reduced != nil && ui.Untrack(spec.Reduced)
	oldMaxY := ui.Untrack(spec.ScrollState.MaxY)
	oldDist := oldMaxY - ui.Untrack(spec.ScrollState.Y)
	viewH := listEl.Bounds().H
	farAway := viewH > 0 && oldDist > viewH*layout.TurnAnchorFarAwayMultiplier
	instant := reduced || vp.TurnAnchor.FromHistoryWindow || farAway
	vp.TurnAnchor.FromHistoryWindow = false
	if spec.Tracker != nil {
		// 发送前整段对话已在视口上方（未发生溢出滚动）时，新气泡本来就出现在中上方，直接原位弹出无需延迟隐藏。
		spec.Tracker.skipBubbleDelayMsgID = 0
		if oldMaxY <= 0.5 {
			spec.Tracker.skipBubbleDelayMsgID = vp.TurnAnchor.MsgID
		}
	}

	if spec.TurnAnchorIdx < 0 {
		vp.TurnAnchor.Gliding = false
		vp.ClearTurnAnchor()
		if instant || ui.Untrack(listEl.AtEnd) || oldDist <= 1 {
			SnapTurnAnchorToEnd(spec.Context, vp, listEl, spec.ScrollState, spec.ListItemCount, startGen, spec.ReadReleaseGen)
			return
		}
		StartTurnAnchorGlide(spec.Context, vp, listEl, spec.ScrollState, spec.Context.Now(), spec.Tracker)
		return
	}
	if instant {
		vp.TurnAnchor.Gliding = false
		SnapTurnAnchorToEnd(spec.Context, vp, listEl, spec.ScrollState, spec.ListItemCount, startGen, spec.ReadReleaseGen)
		return
	}
	// 正常平滑发送：视口先以 220ms EasePlumeOut 平推到目标净高底端，滚到位后再由气泡按原生微弹原位浮现。
	StartTurnAnchorGlide(spec.Context, vp, listEl, spec.ScrollState, spec.Context.Now(), spec.Tracker)
}

// SyncTurnAnchorGlide 在滑行期间根据底边距变化无缝重定终点，并在抵达底端时收敛退出滑行态。
func SyncTurnAnchorGlide(
	vp *statetranscript.TranscriptViewport,
	listEl *ui.ListElement[statetranscript.TranscriptItem, string],
	scrollSt *ui.ScrollState,
	listItemCount int,
	now time.Time,
	tracker *TurnAnchorTracker,
) bool {
	if vp == nil || !vp.TurnAnchor.Gliding || scrollSt == nil || listEl == nil {
		return false
	}
	if !scrollSt.Scrolling() {
		atEnd := ui.Untrack(listEl.AtEnd)
		dist := scrollSt.MaxY() - scrollSt.Y()
		if !now.Before(vp.TurnAnchor.GlideEndAt) || atEnd || dist <= 1 {
			vp.TurnAnchor.Gliding = false
			if !vp.TurnAnchor.Frozen {
				if dist > 1 && listItemCount > 0 {
					listEl.ScrollTo(listItemCount-1, s.End)
				} else if !atEnd {
					listEl.ScrollToEnd()
				}
			}
			return true
		}
		return false
	}
	// 输入区从多行收起引起底边距微变时，在原截止时间内无缝微调滑行终点。
	if tracker == nil {
		return false
	}
	maxY := scrollSt.MaxY()
	if tracker.glideGoal < 0 {
		tracker.glideGoal = maxY
		return false
	}
	if math.Abs(float64(maxY-tracker.glideGoal)) > float64(TurnAnchorRetargetDelta) {
		if rem := vp.TurnAnchor.GlideEndAt.Sub(now); rem > 16*time.Millisecond {
			tracker.glideGoal = maxY
			scrollSt.ScrollTo(0, math.MaxFloat32, ui.Animation{
				Duration: rem,
				Ease:     anim.EasePlumeOut,
			})
		}
	}
	return false
}

// FreezeTurnAnchorOnUserScroll 在用户手动滚动中断推顶时立刻冻结回合锚定并交还控制权。
func FreezeTurnAnchorOnUserScroll(vp *statetranscript.TranscriptViewport) bool {
	if vp == nil {
		return false
	}
	changed := vp.TurnAnchor.PendingScroll || vp.TurnAnchor.Gliding || (vp.TurnAnchor.MsgID > 0 && !vp.TurnAnchor.Frozen)
	if !changed {
		return false
	}
	vp.TurnAnchor.PendingScroll = false
	vp.TurnAnchor.Gliding = false
	vp.TurnAnchor.Frozen = true
	return true
}

// AnchoredTurnRowSpec 描述锚定回合外层最小高容器行所需的快照读取与子项渲染回调。
type AnchoredTurnRowSpec struct {
	Context          *ui.Context
	Viewport         *statetranscript.TranscriptViewport
	ReadBoundItems   func(boundID int) []statetranscript.TranscriptItem
	ReadMinHeight    func() float32
	AnchoredMsgID    *int
	AnchoredRowH     *float32
	AnchoredContentH *float32
	BumpWindow       func()
	TrackInner       func(ui.Element)
	RenderContentRow func(statetranscript.TranscriptItem)
}

func transcriptItemsEqual(left, right []statetranscript.TranscriptItem) bool {
	return slices.EqualFunc(left, right, statetranscript.TranscriptItem.Equal)
}

// BuildAnchoredTurnRow 将当前锚定回合的全部子项包在单一 MinHeight 容器行内渲染，
// 并仅在用户冻结上滚或内容已超目标净高时通知快照回收最小高，稳态与流式未满屏期间零额外刷新。
func BuildAnchoredTurnRow(spec AnchoredTurnRowSpec) {
	vp := spec.Viewport
	boundID := vp.TurnAnchor.MsgID
	*spec.AnchoredMsgID = boundID
	*spec.AnchoredRowH = 0
	*spec.AnchoredContentH = 0
	ui.OnCleanup(func() {
		if *spec.AnchoredMsgID == boundID {
			*spec.AnchoredMsgID = 0
			*spec.AnchoredRowH = 0
			*spec.AnchoredContentH = 0
		}
	})
	// 仅在快照仍属于本回合 boundID 时透出子项，防止发送下一条消息切换锚定瞬间，
	// 即将被卸载的旧 ItemAnchoredTurn 容器抢先幽灵挂载新气泡并消耗入场动效标记。
	boundItemsMemo := ui.NewMemoFunc(func() []statetranscript.TranscriptItem {
		return spec.ReadBoundItems(boundID)
	}, transcriptItemsEqual)
	outer := ui.Column().Style(
		s.Width(s.Fill),
		s.MinHeight(func() s.Length { return s.Px(spec.ReadMinHeight()) }),
	)
	outerSz := outer.Size()
	ui.Watch(func() float32 { return outerSz.Get().Height }, func(h, _ float32) {
		if *spec.AnchoredMsgID == boundID {
			*spec.AnchoredRowH = h
		}
	})
	outer.Children(func() {
		inner := ui.Column().Style(s.Width(s.Fill))
		if spec.TrackInner != nil {
			spec.TrackInner(inner)
		}
		innerSz := inner.Size()
		firstInner := true
		ui.Watch(func() float32 { return innerSz.Get().Height }, func(h, _ float32) {
			if *spec.AnchoredMsgID == boundID {
				*spec.AnchoredContentH = h
			}
			if firstInner {
				firstInner = false
				return
			}
			if vp.TurnAnchor.MsgID == boundID && (vp.TurnAnchor.Frozen || (vp.TurnAnchor.MinHeight > 0.5 && h >= vp.TurnAnchor.MinHeight-0.5)) {
				spec.Context.Post(spec.BumpWindow)
			}
		})
		inner.Children(func() {
			ui.For(boundItemsMemo.Get, func(sub statetranscript.TranscriptItem) string { return sub.Key }, spec.RenderContentRow)
		})
	})
}
