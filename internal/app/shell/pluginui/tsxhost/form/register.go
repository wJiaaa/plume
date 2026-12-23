// register.go 定义 form 组件子包的宿主最小回调契约并统一向 tsx.App 注册表单控件标签。
package form

import (
	"fmt"
	"sync/atomic"

	tsx "github.com/egoist/mygo-tsx"
)

var keySeq atomic.Uint64

// Hooks 封装表单 TSX 组件回调宿主所需的最小窄钩子集合。
type Hooks struct {
	MarkTrustedInput func()
	EnterOverlay     func()
	LeaveOverlay     func()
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

// Register 向指定 tsx.App 注册滑块、输入框、下拉选择与数值步进器等表单 Plume* 组件。
func Register(app *tsx.App, h Hooks) {
	tsx.TypedComponent[plumeSliderProps](app, "PlumeSlider", func(p tsx.Props) { mountPlumeSlider(p, h) })
	tsx.TypedComponent[plumeTextFieldProps](app, "PlumeTextField", func(p tsx.Props) { mountPlumeTextField(p, h) })
	tsx.TypedComponent[plumeSelectProps](app, "PlumeSelect", func(p tsx.Props) { mountPlumeSelect(p, h) })
	tsx.TypedComponent[plumeNumberFieldProps](app, "PlumeNumberField", func(p tsx.Props) { mountPlumeNumberField(p, h) })
}
