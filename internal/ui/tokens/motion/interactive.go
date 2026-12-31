// interactive.go 提供可点击控件、列表行与表单聚焦态的统一交互微动效规格。
// 本文件仅依赖 mygo/style 与 mygo/ui，供 atoms/primitive 与上层交互组件统一复用。
package motion

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// 轻量交互按压缩放与弹性回弹基准：列表行/标准按钮采用克制微压，图标与动作按钮沿用 0.94 + 280ms 弹性回弹。
const (
	InteractiveRowPressScale    float32 = 0.985
	InteractiveButtonPressScale float32 = 0.97
	PressReleaseSpring                  = 280 * time.Millisecond
	PressReleaseBounce                  = 0.06
)

// InteractivePressSpec 返回带按压微缩放与弹性回弹反馈的交互过渡规格（280ms Bounce 0.06 弹簧，Colors + Pose）。
func InteractivePressSpec() Spec {
	return Spec{
		Transition: ui.Transition{
			Animation: ui.Animation{Spring: ui.SpringOptions{Duration: PressReleaseSpring, Bounce: PressReleaseBounce}},
			Colors:    true,
			Pose:      true,
		},
	}
}
