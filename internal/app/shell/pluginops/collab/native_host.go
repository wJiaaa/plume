// native_host.go 给外部插件的 TSX 视图提供两样主对话同款的原生控件：模型菜单，以及只认插件自己会话的请求卡。
// 这里不认识具体插件，会话相关的能力都按视图所属插件 ID 校验归属。
package collab

import (
	"cmp"
	"strings"

	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/ui/engines/pluginsurface"
)

// ModelMenu 返回视图 v 里的模型菜单渲染函数；打开状态随调用所在的构建体作用域回收，须在 UI 主线程调用。
func (h *Host) ModelMenu(v pluginsurface.View) func(pluginsurface.ModelMenuSpec) {
	render := h.newPickerRenderer(v)
	return func(spec pluginsurface.ModelMenuSpec) {
		render(pickerReq{
			key: spec.Key, selected: spec.Selected, width: spec.Width, noFollow: spec.FollowDefault == nil,
			noEngines: spec.NoEngines, followDefaultLabel: spec.FollowDefault, placeholder: spec.Placeholder,
			disabled: spec.Disabled, onSelect: spec.OnSelect, onOpenChange: spec.OnOpenChange,
		})
	}
}

// Requests 返回视图 v 里的请求卡渲染函数，只承接 v 所属插件自己的会话：别的插件或主对话的会话即使列进来也略过。
func (h *Host) Requests(v pluginsurface.View) func(pluginsurface.RequestsSpec) {
	owner := strings.TrimSpace(v.PluginID)
	a := h.app
	owns := func(id string) bool {
		_, ok := a.OwnedSession(owner, id)
		return ok
	}
	surface := cmp.Or(strings.TrimSpace(v.SurfaceID), strings.TrimSpace(v.PaneID), strings.TrimSpace(v.WindowID))
	return func(spec pluginsurface.RequestsSpec) {
		if spec.SessionIDs == nil || owner == "" {
			return
		}
		chattranscript.BuildSessionRequests(a, h.transcript, chattranscript.SessionRequestsSpec{
			Key: owner + "-requests|" + surface + "|" + spec.Key,
			SessionIDs: func() []string {
				// 会话归属看侧栏会话信号：会话新建、归档或删掉时重算。
				_ = a.SidebarSignals().WatchSessions()
				var ids []string
				for _, id := range spec.SessionIDs() {
					if id = strings.TrimSpace(id); owns(id) {
						ids = append(ids, id)
					}
				}
				return ids
			},
			Source: spec.Source, Prefer: spec.Prefer, Focus: spec.Focus, Others: spec.Others,
		})
	}
}
