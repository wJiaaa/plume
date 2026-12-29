// register.go 定义 basic 组件子包的宿主最小回调契约并统一向 tsx.App 注册基础展示与动作标签。
package basic

import (
	"fmt"
	"sync/atomic"

	tsx "github.com/egoist/mygo-tsx"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
)

var keySeq atomic.Uint64

// MarkdownOptions 描述 <PlumeMarkdown> 委托宿主渲染安全文件链接、session:// 链接、流式节奏与图片预览的参数。
type MarkdownOptions struct {
	Key       string
	SessionID string
	Source    func() string
	Bubble    bool
	Streaming func() bool
	OnLink    func(dest string)
}

// Hooks 封装基础 TSX 组件回调宿主所需的最小窄钩子集合。
type Hooks struct {
	MarkTrustedInput  func()
	Locale            func() string
	ReducedMotion     func() bool
	CopyText          func(text string)
	OpenLink          func(dest string)
	OpenImage         func(url, alt string)
	BuildMarkdown     func(opts MarkdownOptions) bool
	BuildBackToBottom func(key string, scroll *ui.ScrollState, unread func() bool, onReturn func()) bool
	sectionSlots      *sectionSlotRouter
}

func (h Hooks) markTrustedInput() {
	if h.MarkTrustedInput != nil {
		h.MarkTrustedInput()
	}
}

func (h Hooks) messages() locales.Messages {
	if h.Locale != nil {
		return locales.In(h.Locale())
	}
	return locales.In(locales.ActiveLocale())
}

func (h Hooks) reducedMotion() bool {
	return h.ReducedMotion != nil && h.ReducedMotion()
}

func nextKey(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, keySeq.Add(1))
}

// Register 向指定 tsx.App 注册基础动作、展示、原语、设置分组、滚动容器与虚拟列表 Plume* 组件。
func Register(app *tsx.App, h Hooks) {
	if h.sectionSlots == nil {
		h.sectionSlots = &sectionSlotRouter{}
	}
	tsx.TypedComponent[plumeButtonProps](app, "PlumeButton", func(p tsx.Props) { mountPlumeButton(p, h) })
	tsx.TypedComponent[plumeIconButtonProps](app, "PlumeIconButton", func(p tsx.Props) { mountPlumeIconButton(p, h) })
	tsx.TypedComponent[plumeChipProps](app, "PlumeChip", func(p tsx.Props) { mountPlumeChip(p, h) })
	tsx.TypedComponent[plumeCopyButtonProps](app, "PlumeCopyButton", func(p tsx.Props) { mountPlumeCopyButton(p, h) })
	tsx.TypedComponent[plumeActionRowProps](app, "PlumeActionRow", func(p tsx.Props) { mountPlumeActionRow(p, h) })
	tsx.TypedComponent[plumeGrowingReplyProps](app, "PlumeGrowingReply", func(p tsx.Props) { mountPlumeGrowingReply(p, h) })
	tsx.TypedComponent[plumeBadgeProps](app, "PlumeBadge", mountPlumeBadge)
	tsx.TypedComponent[plumeCardProps](app, "PlumeCard", mountPlumeCard)
	tsx.TypedComponent[plumeCalloutProps](app, "PlumeCallout", mountPlumeCallout)
	tsx.TypedComponent[plumeSwitchProps](app, "PlumeSwitch", func(p tsx.Props) { mountPlumeSwitch(p, h) })
	tsx.TypedComponent[plumeButtonGroupProps](app, "PlumeButtonGroup", func(p tsx.Props) { mountPlumeButtonGroup(p, h) })
	tsx.TypedComponent[plumeSegmentedProps](app, "PlumeSegmented", func(p tsx.Props) { mountPlumeSegmented(p, h) })
	tsx.TypedComponent[plumeSegmentedBarProps](app, "PlumeSegmentedBar", mountPlumeSegmentedBar)
	tsx.TypedComponent[plumeMarkdownProps](app, "PlumeMarkdown", func(p tsx.Props) { mountPlumeMarkdown(p, h) })
	tsx.TypedComponent[plumeIconProps](app, "PlumeIcon", mountPlumeIcon)
	tsx.TypedComponent[plumeEmptyStateProps](app, "PlumeEmptyState", func(p tsx.Props) { mountPlumeEmptyState(p, h) })
	tsx.TypedComponent[plumeScrollViewProps](app, "PlumeScrollView", mountPlumeScrollView)
	tsx.TypedComponent[plumeVirtualListProps](app, "PlumeVirtualList", func(p tsx.Props) { mountPlumeVirtualList(p, h) })
	tsx.TypedComponent[plumeSectionHeaderProps](app, "PlumeSectionHeader", mountPlumeSectionHeader)
	tsx.TypedComponent[plumeSectionBlockProps](app, "PlumeSectionBlock", func(p tsx.Props) { mountPlumeSectionBlock(p, h) })
	tsx.TypedComponent[plumeSectionSlotProps](app, "PlumeSectionSlot", func(p tsx.Props) { mountPlumeSectionSlot(p, h) })
	tsx.TypedComponent[plumeSettingRowProps](app, "PlumeSettingRow", mountPlumeSettingRow)
	tsx.TypedComponent[plumeCollapseProps](app, "PlumeCollapse", mountPlumeCollapse)
	tsx.TypedComponent[plumeSkeletonProps](app, "PlumeSkeleton", mountPlumeSkeleton)
	tsx.TypedComponent[plumeGradientProps](app, "PlumeGradient", mountPlumeGradient)
}
