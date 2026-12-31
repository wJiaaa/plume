// inline_blocks.go 登记消息流里能点、能拖的内容块和一屏能看到的高度，供小狐狸让位、网页内容按一屏缩放。
package transcript

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

type inlineBlock struct{ rect func() ui.Rect }

// TrackInlineBlock 登记一块可操作的内容，rect 返回它此刻的窗口坐标；返回的函数用于卸载时注销，可重复调用。
func (vp *TranscriptViewport) TrackInlineBlock(rect func() ui.Rect) (untrack func()) {
	if vp == nil || rect == nil {
		return func() {}
	}
	b := &inlineBlock{rect: rect}
	vp.inlineBlocks = append(vp.inlineBlocks, b)
	return func() {
		vp.inlineBlocks = slices.DeleteFunc(slices.Clone(vp.inlineBlocks), func(cur *inlineBlock) bool { return cur == b })
	}
}

// InlineBlockUnder 报告 area 底下此刻有没有可操作的内容。
func (vp *TranscriptViewport) InlineBlockUnder(area ui.Rect) bool {
	return vp != nil && slices.ContainsFunc(vp.inlineBlocks, func(b *inlineBlock) bool {
		r := b.rect()
		return r.W > 0 && r.H > 0 && r.X < area.X+area.W && area.X < r.X+r.W && r.Y < area.Y+area.H && area.Y < r.Y+r.H
	})
}

// SetVisibleHeight 在排版后更新一屏能看到的消息高度（已扣掉输入框占的部分）。
func (vp *TranscriptViewport) SetVisibleHeight(h float32) {
	if vp != nil {
		kit.SetLazySignal(&vp.visibleHeight, &vp.visibleHeightSig, h)
	}
}

// WatchVisibleHeight 响应式读取一屏能看到的消息高度；还没量到时为 0。
func (vp *TranscriptViewport) WatchVisibleHeight() float32 {
	if vp == nil {
		return 0
	}
	return kit.WatchLazySignal(&vp.visibleHeightSig, vp.visibleHeight)
}
