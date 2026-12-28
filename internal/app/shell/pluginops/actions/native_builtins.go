// native_builtins.go 定义直连本体、不走外部插件协议但接入统一插件目录与启停开关的极薄原生内置模块契约。
package actions

import (
	"cmp"
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
)

// NativeBuiltinSpec 声明单个直连本体的原生内置模块元信息与启停钩子。
// 该结构体仅负责向「设置 › 插件 › 内置」统一投影目录条目与转发开关，不承载任何运行期 RPC 或通用 Contributor 框架。
type NativeBuiltinSpec struct {
	ID          string
	Name        func(locales.Messages) string
	Description func(locales.Messages) string
	Version     string
	Category    stateplugins.PluginCategory
	Icon        *ui.SVG
	CanDisable  bool
	HasSettings bool
	IsEnabled   func() bool
	SetEnabled  func(enabled bool) error
}

func (h *Host) findNativeBuiltin(pluginID string) (NativeBuiltinSpec, bool) {
	if h == nil {
		return NativeBuiltinSpec{}, false
	}
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return NativeBuiltinSpec{}, false
	}
	for _, spec := range h.deps.NativeBuiltins {
		if spec.ID == id {
			return spec, true
		}
	}
	return NativeBuiltinSpec{}, false
}

// HasNativeBuiltinSettings 报告 pluginID 是否属于自带原生设置主体的本体内置模块。
func (h *Host) HasNativeBuiltinSettings(pluginID string) bool {
	spec, ok := h.findNativeBuiltin(pluginID)
	return ok && spec.HasSettings
}

func (spec NativeBuiltinSpec) enabled() bool {
	if spec.IsEnabled == nil {
		return true
	}
	return spec.IsEnabled()
}

func (spec NativeBuiltinSpec) overview(m locales.Messages) stateplugins.PluginOverview {
	on := spec.enabled()
	status := stateplugins.StatusDisabled
	phase := "stopped"
	if on {
		status = stateplugins.StatusEnabled
		phase = "ready"
	}
	name := ""
	if spec.Name != nil {
		name = strings.TrimSpace(spec.Name(m))
	}
	desc := ""
	if spec.Description != nil {
		desc = strings.TrimSpace(spec.Description(m))
	}
	cat := spec.Category
	if cat == "" {
		cat = stateplugins.CategoryExtension
	}
	return stateplugins.PluginOverview{
		ID:             spec.ID,
		Name:           cmp.Or(name, spec.ID),
		Desc:           desc,
		Version:        cmp.Or(strings.TrimSpace(spec.Version), "1.0.0"),
		Source:         stateplugins.SourceBuiltin,
		Origin:         "builtin",
		Runtime:        "native",
		Category:       cat,
		Icon:           spec.Icon,
		Status:         status,
		DesiredEnabled: on,
		Phase:          phase,
		CanDisable:     spec.CanDisable,
		HasSettings:    spec.HasSettings,
	}
}

func (h *Host) setNativeBuiltinEnabled(spec NativeBuiltinSpec, enabled bool) error {
	if !spec.CanDisable && !enabled {
		return errors.New("builtin module cannot be disabled")
	}
	if spec.SetEnabled != nil {
		return spec.SetEnabled(enabled)
	}
	return nil
}
