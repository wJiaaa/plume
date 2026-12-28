// model_select.go 实现 <PlumeModelSelect>：把应用自己的模型菜单放进外部 TSX 视图，插件只拿到选中的模型 ID。
package embedded

import (
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ModelSelectOptions 描述一次模型菜单渲染；同一个 Key 在重绘之间沿用打开状态。
type ModelSelectOptions struct {
	Key      string
	Selected string
	// FollowLabel 非空时菜单第一项是「跟随默认」，选中它回传空串；为空时只能选具体模型。
	FollowLabel string
	// Placeholder 在还没选模型时显示在触发按钮上。
	Placeholder string
	Width       float32
	// NoEngines 为真时不列外部智能体引擎。
	NoEngines    bool
	Disabled     func() bool
	OnSelect     func(modelID string)
	OnOpenChange func(open bool)
}

type plumeModelSelectProps struct {
	Key         string  `json:"key,omitempty"`
	Value       string  `json:"value,omitempty"`
	FollowLabel string  `json:"followLabel,omitempty"`
	Placeholder string  `json:"placeholder,omitempty"`
	Width       float64 `json:"width,omitempty"`
	NoEngines   bool    `json:"noEngines,omitempty"`
	Disabled    bool    `json:"disabled,omitempty"`
}

func mountPlumeModelSelect(p tsx.Props, h Hooks) {
	if h.isClosed() || h.NewModelSelect == nil {
		return
	}
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-model")
	}
	valueFn, followFn, placeholderFn := p.StringFunc("value"), p.StringFunc("followLabel"), p.StringFunc("placeholder")
	disabledFn := p.BoolFunc("disabled", false)
	width, noEngines := float32(p.Float("width", 0)), p.Bool("noEngines", false)
	onChange := p.Callback("onChange")
	render := h.NewModelSelect(h.PluginID, h.SurfaceID)
	if render == nil {
		return
	}

	// 菜单展开时登记子浮层，按 Esc 只收菜单，不连带关掉外层弹窗。
	entered := false
	syncOverlay := func(open bool) {
		if open == entered {
			return
		}
		entered = open
		if open {
			h.enterOverlay()
			return
		}
		h.leaveOverlay()
	}
	ui.OnCleanup(func() { syncOverlay(false) })

	box := ui.Row().Key(key).Style(s.Align(s.Center))
	p.ApplyStyle(box)
	box.Children(func() {
		ui.DynamicOn(func() [3]string {
			return [3]string{strings.TrimSpace(valueFn()), strings.TrimSpace(followFn()), strings.TrimSpace(placeholderFn())}
		}, func(cur [3]string) {
			render(ModelSelectOptions{
				Key:          key,
				Selected:     cur[0],
				FollowLabel:  cur[1],
				Placeholder:  cur[2],
				Width:        width,
				NoEngines:    noEngines,
				Disabled:     disabledFn,
				OnOpenChange: syncOverlay,
				OnSelect: func(modelID string) {
					if onChange != nil {
						onChange(modelID)
					}
				},
			})
		})
	})
}
