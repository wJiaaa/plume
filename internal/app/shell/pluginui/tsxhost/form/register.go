// register.go 定义 form 组件子包的宿主最小回调契约并统一向 tsx.App 注册原生表单、富文本输入框与行内确认标签。
package form

import (
	"fmt"
	"sync/atomic"

	tsx "github.com/egoist/mygo-tsx"
	"github.com/egoist/mygo/ui"
)

var keySeq atomic.Uint64

// Hooks 封装表单控件、模型选择器与富文本输入框回调宿主所需的最小窄钩子集合。
type Hooks struct {
	PluginID         string
	SurfaceID        string
	IsClosed         func() bool
	MarkTrustedInput func()
	EnterOverlay     func()
	LeaveOverlay     func()
	SurfaceVisible   func() bool
	Locale           func() string
	ReducedMotion    func() bool
	ModelCatalog     func() ModelCatalogSnapshot
	ResolveImageRef  func(pluginID, imageRef string, maxSide int) (*ui.Bitmap, bool)
	ImageReadyRev    func() uint64
	composerSlots    *composerSlotRouter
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

func nextKey(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, keySeq.Add(1))
}

// Register 向指定 tsx.App 注册表单、模型选择器、富文本输入框与行内确认 Plume* 组件。
func Register(app *tsx.App, h Hooks) {
	if h.composerSlots == nil {
		h.composerSlots = &composerSlotRouter{}
	}
	tsx.TypedComponent[plumeSliderProps](app, "PlumeSlider", func(p tsx.Props) { mountPlumeSlider(p, h) })
	tsx.TypedComponent[plumeTextFieldProps](app, "PlumeTextField", func(p tsx.Props) { mountPlumeTextField(p, h) })
	tsx.TypedComponent[plumeSelectProps](app, "PlumeSelect", func(p tsx.Props) { mountPlumeSelect(p, h) })
	tsx.TypedComponent[plumeNumberFieldProps](app, "PlumeNumberField", func(p tsx.Props) { mountPlumeNumberField(p, h) })
	tsx.TypedComponent[plumeModelSelectProps](app, "PlumeModelSelect", func(p tsx.Props) { mountPlumeModelSelect(p, h) })
	tsx.TypedComponent[plumeComposerProps](app, "PlumeComposer", func(p tsx.Props) { mountPlumeComposer(p, h) })
	tsx.TypedComponent[plumeComposerSlotProps](app, "PlumeComposerSlot", func(p tsx.Props) { mountPlumeComposerSlot(p, h) })
	tsx.TypedComponent[plumeComposerToolButtonProps](app, "PlumeComposerToolButton", func(p tsx.Props) { mountPlumeComposerToolButton(p, h) })
	tsx.TypedComponent[plumeInlineConfirmProps](app, "PlumeInlineConfirm", func(p tsx.Props) { mountPlumeInlineConfirm(p, h) })
}
