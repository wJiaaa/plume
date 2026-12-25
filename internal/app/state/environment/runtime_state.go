// runtime_state.go 维护注册制环境卡片新增分节的运行态脚本信息 RunningScriptInfo 与子菜单/防抖瞬态 RuntimeState。
package environment

import "github.com/egoist/mygo/ui"

// RunningScriptInfo 描述环境卡片中某个正在运行的项目脚本及其已发现端口（用于 scripts 三态入口）。
type RunningScriptInfo struct {
	ScriptID string
	Name     string
	JobID    string
	Port     int
	URL      string
}

// RuntimeState 维护注册制新增分节的瞬态 UI 元素引用与防抖态（如脚本/插件下拉菜单锚点与停止/取消中标识）。
type RuntimeState struct {
	ScriptsMenuOpen bool
	ScriptsAnchor   ui.Element
	PluginsMenuOpen bool
	PluginsAnchor   ui.Element
	BusyJobID       string
	BusyWakeupID    string
	BusyScriptID    string

	rev            *ui.Signal[uint64]
	pluginsMenuSig *ui.Signal[bool]
}

// PluginsMenuSignal 返回与 PluginsMenuOpen 双向同步的插件子菜单展开信号（惰性初始化），供 MenuBase 直接绑定。
func (r *RuntimeState) PluginsMenuSignal() *ui.Signal[bool] {
	if r == nil {
		return nil
	}
	if r.pluginsMenuSig == nil {
		r.pluginsMenuSig = ui.NewSignal(r.PluginsMenuOpen)
	}
	return r.pluginsMenuSig
}

// RevSignal 返回内部瞬态修订号信号（惰性初始化），供 1.0 Retained 视图响应脚本菜单开关变化。
func (r *RuntimeState) RevSignal() *ui.Signal[uint64] {
	if r == nil {
		return nil
	}
	if r.rev == nil {
		r.rev = ui.NewSignal(uint64(0))
	}
	return r.rev
}

// Version 读取并订阅注册制新增分节的瞬态状态修订号。
func (r *RuntimeState) Version() uint64 {
	if r == nil {
		return 0
	}
	return r.RevSignal().Get()
}

// Touch 通知订阅了 RuntimeState 的 1.0 响应式视图更新，并同步外部写入的菜单展开信号。
func (r *RuntimeState) Touch() {
	if r != nil {
		if r.pluginsMenuSig != nil && r.pluginsMenuSig.Peek() != r.PluginsMenuOpen {
			r.pluginsMenuSig.Set(r.PluginsMenuOpen)
		}
		sig := r.RevSignal()
		sig.Set(sig.Peek() + 1)
	}
}

// HasOpenMenu 报告注册制环境卡片是否有任意扩展子菜单（脚本或插件）处于打开态。
func (r *RuntimeState) HasOpenMenu() bool {
	return r != nil && (r.ScriptsMenuOpen || r.PluginsMenuOpen)
}

// CloseMenus 关闭新增分节打开的全部下拉菜单。
func (r *RuntimeState) CloseMenus() {
	if r == nil {
		return
	}
	changed := r.ScriptsMenuOpen || r.PluginsMenuOpen
	r.ScriptsMenuOpen = false
	r.PluginsMenuOpen = false
	if r.pluginsMenuSig != nil && r.pluginsMenuSig.Peek() {
		r.pluginsMenuSig.Set(false)
	}
	if changed && r.rev != nil {
		r.Touch()
	}
}

// CopyStateFrom 原地拷贝 src 的全部非信号字段并同步既有信号值，严禁整结构体值覆写切断内部信号指针。
func (r *RuntimeState) CopyStateFrom(src *RuntimeState) {
	if r == nil || src == nil || r == src {
		return
	}
	r.ScriptsMenuOpen = src.ScriptsMenuOpen
	r.ScriptsAnchor = src.ScriptsAnchor
	r.PluginsMenuOpen = src.PluginsMenuOpen
	if src.pluginsMenuSig != nil {
		r.PluginsMenuOpen = src.pluginsMenuSig.Peek()
	}
	r.PluginsAnchor = src.PluginsAnchor
	r.BusyJobID = src.BusyJobID
	r.BusyWakeupID = src.BusyWakeupID
	r.BusyScriptID = src.BusyScriptID

	// 保持 r.pluginsMenuSig 与 r.rev 指针稳定，避免既有已挂载订阅者脱钩。
	if r.pluginsMenuSig != nil && r.pluginsMenuSig.Peek() != r.PluginsMenuOpen {
		r.pluginsMenuSig.Set(r.PluginsMenuOpen)
	}
	if r.rev != nil {
		r.Touch()
	}
}
