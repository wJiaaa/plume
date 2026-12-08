// sticky_stack.go 提供与业务解耦的两级透明吸顶纯几何推挤计算引擎与 GPU ClipMask 缓存防抖绑定器。
package layout

import (
	"github.com/egoist/mygo/ui"
)

// StickyBand 描述滚动列表内单个参与两级透明吸顶的分组（L1 大分区或 L2 子分组）在当前帧的几何快照。
type StickyBand struct {
	ID         string  // 唯一标识（如 L1: "pinned"/"projects"/"recent"，L2: projectID）
	ParentID   string  // L2 所属的 L1 ID；L1 自身留空
	Open       bool    // 当前逻辑展开态；点击收起瞬间立即为 false，杜绝折叠动画期间吸顶槽残留或挖错下方分区
	HeadY      float32 // 列表流内原标题槽的窗口顶边 Y
	HeadH      float32 // 列表流内原标题槽高度（通常 L1=28, L2=32）
	WrapBottom float32 // 整个分组容器的窗口底边 Y（不含与下一组间隔外边距）
	Height     float32 // 在顶层吸顶槽中呈现的固定高度
	HasNextL2  bool    // 仅对 L2 有效：同 L1 下后续是否仍有其他兄弟 L2（决定在 L1 下沿单独推走还是随 L1 整体推走）
}

// StickyLayout 描述当前帧两级透明吸顶槽与底层 ScrollView Alpha 遮罩的精确布局结果。
type StickyLayout struct {
	L1ID         string  // 当前吸顶的一级大分区 ID（空表示无吸顶）
	L2ID         string  // 当前吸顶的二级子分组 ID（仅在 L1 激活时可能非空）
	L1Height     float32 // 当前一级吸顶高度
	L2Height     float32 // 当前二级吸顶高度
	GroupPushY   float32 // <= 0：整体（L1 或 L1+L2）向上推离滚动区顶边（y=0）的位移
	L2PushY      float32 // <= 0：L1 静止时，L2 向上推入 L1 下沿（y=L1Height）的位移
	TopClear     float32 // 底层 ScrollView 顶部完全透明挖空高度（严格覆盖当前可见吸顶总高，防透字叠印）
	TopFade      float32 // 底层 ScrollView 紧接挖空之下的柔和 Alpha 羽化高度
	BotFade      float32 // 底层 ScrollView 底缘柔和 Alpha 羽化高度
	OuterTopFade float32 // 顶层外槽顶部渐进 Alpha 羽化高度（GroupPushY < 0 时消除顶边硬切刀口）
	L2TopFade    float32 // 二级槽顶部渐进 Alpha 羽化高度（L2PushY < 0 时在 L1 下沿柔和消融，无硬切且不压 L1）
}

// StickyMaskKey 记录单梯度 GPU Alpha 遮罩的量化状态键，仅在键变更时重设 Element.Mask 以保持 ClipMask 缓存命中。
type StickyMaskKey struct {
	Applied   bool
	HeightQ   int
	TopClearQ int
	TopFadeQ  int
	BotFadeQ  int
}

const (
	stickyBaseTopFade  float32 = 14
	stickySteadyFade   float32 = 16
	stickyPushingFade  float32 = 8
	stickyBottomFade   float32 = 22
	stickyOuterFadeMax float32 = 14
	stickyL2FadeMax    float32 = 12
)

func quantizeFadeUp2(v float32) float32 {
	if v <= 0.5 {
		return 0
	}
	q := (int(v+1.99) + 1) &^ 1
	return float32(q)
}

func quantizeClearUp2(v float32) float32 {
	if v <= 0.5 {
		return 0
	}
	return float32((int(v+1.99) + 1) &^ 1)
}

// ComputeTwoLevelSticky 基于滚动视口顶边、滚动偏移与已注册的一级/二级分组几何快照，
// 纯计算两级透明吸顶归属、推挤位移（GroupPushY/L2PushY）以及底/顶层柔和 Alpha 羽化遮罩参数。
func ComputeTwoLevelSticky(topY, scrollY, maxY float32, l1s, l2s []StickyBand) StickyLayout {
	var out StickyLayout
	if maxY-scrollY > 0.5 {
		out.BotFade = stickyBottomFade
	}
	if scrollY <= 0.5 {
		return out
	}

	// 预先计算每个 L1 下属所有子项的最大有效底边（不含末项外边距），
	// 使末项推离顶边时 L1 同步干净退场，避免末项退出后 L1 因尾部 8px Margin 闪回。
	var activeL1 StickyBand
	hasL1 := false
	for _, b := range l1s {
		if !b.Open || b.HeadH <= 0 || b.Height <= 0 {
			continue
		}
		if b.WrapBottom-(b.HeadY+b.HeadH) <= 2 {
			continue
		}
		effBottom := b.WrapBottom
		hasAnyL2 := false
		var maxL2Bottom float32
		for _, sub := range l2s {
			if sub.ParentID == b.ID && sub.WrapBottom > 0 {
				hasAnyL2 = true
				if sub.WrapBottom > maxL2Bottom {
					maxL2Bottom = sub.WrapBottom
				}
			}
		}
		if hasAnyL2 && maxL2Bottom < effBottom {
			effBottom = maxL2Bottom
		}
		if b.HeadY <= topY+0.5 && effBottom > topY+0.5 {
			activeL1 = b
			activeL1.WrapBottom = effBottom
			hasL1 = true
		}
	}
	if !hasL1 {
		out.TopFade = stickyBaseTopFade
		return out
	}

	out.L1ID = activeL1.ID
	out.L1Height = activeL1.Height

	// 在激活的 L1 下查找当前吸顶的展开态二级子分组（停靠于 y = L1Height）。
	l2Top := topY + activeL1.Height
	var activeL2 StickyBand
	hasL2 := false
	for _, sub := range l2s {
		if sub.ParentID != activeL1.ID || !sub.Open || sub.HeadH <= 0 || sub.Height <= 0 {
			continue
		}
		if sub.WrapBottom-(sub.HeadY+sub.HeadH) <= 2 {
			continue
		}
		// 若同 L1 下后面还有兄弟项目，该 L2 在 L1 下沿（l2Top）推走退场；
		// 若已是末项目，则与 L1 绑定为整体一起推离滚动区顶边（topY）。
		exitLine := topY + 0.5
		if sub.HasNextL2 {
			exitLine = l2Top + 0.5
		}
		if sub.HeadY <= l2Top+0.5 && sub.WrapBottom > exitLine {
			activeL2 = sub
			hasL2 = true
		}
	}

	if hasL2 {
		out.L2ID = activeL2.ID
		out.L2Height = activeL2.Height
		stackH := activeL1.Height + activeL2.Height
		if activeL2.HasNextL2 {
			// 多项目间切换：顶部 L1 稳稳不动，旧项目在 L1 下沿被新项目向上柔和推走。
			if rem := activeL2.WrapBottom - (topY + stackH); rem < 0 {
				out.L2PushY = max(-activeL2.Height, rem)
			}
		} else {
			// 末项目到达分区尾：L1 与末项目作为整体（stackH）一起向上柔和推走，迎接下一大分区。
			if rem := activeL2.WrapBottom - (topY + stackH); rem < 0 {
				out.GroupPushY = max(-stackH, rem)
			}
		}
	} else {
		// 单层 L1 吸顶（置顶 / 聊天 / 或无展开吸顶项目的项目分区）：到区尾柔和上推。
		if rem := activeL1.WrapBottom - (topY + activeL1.Height); rem < 0 {
			out.GroupPushY = max(-activeL1.Height, rem)
		}
	}

	// 计算吸顶区当前真实可见总高度，严格作为底层 ScrollView 的顶部 Alpha=0 挖空高度（绝不提前撤除防叠字）。
	stackH := out.L1Height + out.L2Height
	visH := max(float32(0), stackH+out.GroupPushY+out.L2PushY)
	pushing := out.GroupPushY < -0.5 || out.L2PushY < -0.5
	if pushing {
		out.TopClear = quantizeClearUp2(visH + 1)
		out.TopFade = stickyPushingFade
	} else {
		out.TopClear = stackH
		out.TopFade = stickySteadyFade
	}
	if out.GroupPushY < -0.5 {
		out.OuterTopFade = quantizeFadeUp2(min(stickyOuterFadeMax, -out.GroupPushY))
	}
	if out.L2PushY < -0.5 {
		out.L2TopFade = quantizeFadeUp2(min(stickyL2FadeMax, -out.L2PushY))
	}
	return out
}

// ApplyStickyFadeMask 按量化键防抖更新元素的 GPU 单梯度 Alpha 遮罩，稳态滚动零重设、100% 命中 ClipMask 缓存。
func ApplyStickyFadeMask(el ui.Element, key *StickyMaskKey, viewH, topClearPx, topFadePx, botFadePx float32) {
	if !el.Valid() || key == nil {
		return
	}
	next := StickyMaskKey{
		Applied:   true,
		HeightQ:   int(viewH + 0.5),
		TopClearQ: int(topClearPx + 0.5),
		TopFadeQ:  int(topFadePx + 0.5),
		BotFadeQ:  int(botFadePx + 0.5),
	}
	if next == *key {
		return
	}
	*key = next
	ApplyVerticalFadeMask(el, viewH, topClearPx, topFadePx, botFadePx)
}
