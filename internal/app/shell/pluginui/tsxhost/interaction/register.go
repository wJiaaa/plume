// register.go 定义 interaction 组件子包的宿主窄回调契约并统一向 tsx.App 注册浮层与交互标签。
package interaction

import (
	"fmt"
	"sync/atomic"

	tsx "github.com/egoist/mygo-tsx"

	"plume/internal/infra/locales"
)

var keySeq atomic.Uint64

// Hooks 封装弹窗、锚点浮层、右键菜单、快捷键容器与分栏拖拽组件回调宿主所需的最小窄钩子集合。
type Hooks struct {
	IsClosed         func() bool
	SurfaceVisible   func() bool
	MarkTrustedInput func()
	EnterOverlay     func()
	LeaveOverlay     func()
	EnterModal       func()
	LeaveModal       func()
	Locale           func() string
	popoverSlots     *popoverSlotRouter
}

func (h Hooks) isClosed() bool {
	return h.IsClosed != nil && h.IsClosed()
}

func (h Hooks) markTrustedInput() {
	if h.MarkTrustedInput != nil {
		h.MarkTrustedInput()
	}
}

func (h Hooks) enterOverlay() {
	if h.EnterOverlay != nil {
		h.EnterOverlay()
	}
}

func (h Hooks) leaveOverlay() {
	if h.LeaveOverlay != nil {
		h.LeaveOverlay()
	}
}

func (h Hooks) enterModal() {
	if h.EnterModal != nil {
		h.EnterModal()
	}
}

func (h Hooks) leaveModal() {
	if h.LeaveModal != nil {
		h.LeaveModal()
	}
}

func (h Hooks) messages() locales.Messages {
	if h.Locale != nil {
		return locales.In(h.Locale())
	}
	return locales.In(locales.ActiveLocale())
}

func nextKey(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, keySeq.Add(1))
}

// Register 向指定 tsx.App 注册 PlumeDialog、PlumeConfirmDialog、PlumePopover、PlumePopoverSlot、PlumeContextMenu、PlumeKeyScope 与 PlumeResizer。
func Register(app *tsx.App, h Hooks) {
	if h.popoverSlots == nil {
		h.popoverSlots = &popoverSlotRouter{}
	}
	tsx.TypedComponent[plumeDialogProps](app, "PlumeDialog", func(p tsx.Props) { mountPlumeDialog(p, h) })
	tsx.TypedComponent[plumeConfirmDialogProps](app, "PlumeConfirmDialog", func(p tsx.Props) { mountPlumeConfirmDialog(p, h) })
	tsx.TypedComponent[plumePopoverProps](app, "PlumePopover", func(p tsx.Props) { mountPlumePopover(p, h) })
	tsx.TypedComponent[plumePopoverSlotProps](app, "PlumePopoverSlot", func(p tsx.Props) { mountPlumePopoverSlot(p, h) })
	tsx.TypedComponent[plumeContextMenuProps](app, "PlumeContextMenu", func(p tsx.Props) { mountPlumeContextMenu(p, h) })
	tsx.TypedComponent[plumeKeyScopeProps](app, "PlumeKeyScope", func(p tsx.Props) { mountPlumeKeyScope(p, h) })
	tsx.TypedComponent[plumeResizerProps](app, "PlumeResizer", func(p tsx.Props) { mountPlumeResizer(p, h) })
}
