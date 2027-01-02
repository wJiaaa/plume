// composer_static_slot.go 按已启用插件清单与持久化缓存渲染输入框静态圆形图标按钮（零启动拉起，点击后按需唤醒插件）。
package nativeslots

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// StaticComposerButton 描述未运行插件在输入框底部展示的静态/缓存圆形图标按钮数据。
type StaticComposerButton struct {
	Key        string
	PluginID   string
	SlotID     string
	Generation string
	Icon       string
	Tooltip    string
}

// BuildStaticComposerButtons 响应式渲染休眠插件的输入框静态圆形图标按钮，外观对齐 pluginsurface 纯图标按钮；
// 返回首次挂载时是否存在至少一个可见静态按钮。
func BuildStaticComposerButtons(
	collect func() []StaticComposerButton,
	onClick func(StaticComposerButton),
) bool {
	if collect == nil {
		return false
	}
	itemsMemo := ui.NewMemoFunc(collect, slices.Equal)
	keysMemo := ui.NewMemoFunc(func() []string {
		items := itemsMemo.Get()
		if len(items) == 0 {
			return nil
		}
		keys := make([]string, len(items))
		for i, it := range items {
			keys[i] = it.Key
		}
		return keys
	}, slices.Equal)

	has := len(ui.Untrack(itemsMemo.Get)) > 0
	ui.Show(func() bool { return len(keysMemo.Get()) > 0 }, func() {
		ui.For(keysMemo, func(k string) string { return k }, func(k string) {
			findItem := func() StaticComposerButton {
				for _, it := range itemsMemo.Get() {
					if it.Key == k {
						return it
					}
				}
				return StaticComposerButton{}
			}
			tipFn := func() string { return findItem().Tooltip }
			iconMemo := ui.NewMemo(func() string {
				return strings.ToLower(strings.TrimSpace(findItem().Icon))
			})
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:          "psurf-static-composer-" + k,
				Label:        tipFn,
				Tooltip:      tipFn,
				Tone:         primitive.ToneSubtle,
				CustomRadius: 14,
				Width:        28,
				Height:       28,
				ShrinkZero:   true,
				Align:        s.Center,
				Justify:      s.Center,
				OnClick: func() {
					if onClick == nil {
						return
					}
					if it := ui.Untrack(findItem); it.PluginID != "" {
						onClick(it)
					}
				},
				Children: func(primitive.InteractiveState) {
					ui.DynamicOn(iconMemo.Get, func(name string) {
						if ic := icons.ByName(name); ic != nil {
							action.AnimatedIconGroup("psurf-static-composer-anim-"+k+"-"+name, ic, 15, s.Color{})
						}
					})
				},
			})
		})
	})
	return has
}

// BuildStaticReplyActionButtons 响应式渲染休眠插件的消息回复底栏静态图标按钮（对齐原生 30×30、15px 图标与 Lucide Animated 微动效），
// 点击后按需唤醒插件并透传目标消息标识，零空闲启动开销。
func BuildStaticReplyActionButtons(
	targetKey string,
	collect func() []StaticComposerButton,
	onClick func(StaticComposerButton),
) bool {
	if collect == nil {
		return false
	}
	itemsMemo := ui.NewMemoFunc(collect, slices.Equal)
	keysMemo := ui.NewMemoFunc(func() []string {
		items := itemsMemo.Get()
		if len(items) == 0 {
			return nil
		}
		keys := make([]string, len(items))
		for i, it := range items {
			keys[i] = it.Key
		}
		return keys
	}, slices.Equal)

	has := len(ui.Untrack(itemsMemo.Get)) > 0
	ui.Show(func() bool { return len(keysMemo.Get()) > 0 }, func() {
		ui.For(keysMemo, func(k string) string { return k }, func(k string) {
			findItem := func() StaticComposerButton {
				for _, it := range itemsMemo.Get() {
					if it.Key == k {
						return it
					}
				}
				return StaticComposerButton{}
			}
			tipFn := func() string { return findItem().Tooltip }
			iconMemo := ui.NewMemo(func() string {
				return strings.ToLower(strings.TrimSpace(findItem().Icon))
			})
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:        "psurf-static-reply-" + targetKey + "-" + k,
				Label:      tipFn,
				Tooltip:    tipFn,
				Tone:       primitive.ToneSubtle,
				Radius:     primitive.RadiusBtn,
				PressScale: theme.PressScaleDown,
				Width:      30,
				Height:     30,
				ShrinkZero: true,
				Align:      s.Center,
				Justify:    s.Center,
				OnClick: func() {
					if onClick == nil {
						return
					}
					if it := ui.Untrack(findItem); it.PluginID != "" {
						onClick(it)
					}
				},
				Children: func(primitive.InteractiveState) {
					ui.DynamicOn(iconMemo.Get, func(name string) {
						if ic := icons.ByName(name); ic != nil {
							action.AnimatedIconGroup("psurf-static-reply-anim-"+targetKey+"-"+k+"-"+name, ic, 15, s.Color{})
						}
					})
				},
			})
		})
	})
	return has
}
