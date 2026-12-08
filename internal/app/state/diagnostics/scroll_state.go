// scroll_state.go 集中提供 diagnostics 包各状态结构体的 *ui.ScrollState 惰性初始化与安全复位辅助方法。
package diagnostics

import "github.com/egoist/mygo/ui"

func ensureScroll(dst **ui.ScrollState) *ui.ScrollState {
	if *dst == nil {
		*dst = ui.NewScrollState()
	}
	return *dst
}

func resetScroll(dst **ui.ScrollState) {
	ensureScroll(dst).ScrollTo(0, 0)
}

// ScrollState 返回任务输出尾窗的非空滚动状态（首次访问时惰性创建）。
func (c *JobOutputCache) ScrollState() *ui.ScrollState {
	if c == nil {
		return ui.NewScrollState()
	}
	return ensureScroll(&c.Scroll)
}

// ScrollState 返回后台任务面板主列表的非空滚动状态（首次访问时惰性创建）。
func (s *JobsPanelState) ScrollState() *ui.ScrollState {
	if s == nil {
		return ui.NewScrollState()
	}
	return ensureScroll(&s.Scroll)
}

// FullLogScrollState 返回后台任务完整日志抽屉的非空滚动状态（首次访问时惰性创建）。
func (s *JobsPanelState) FullLogScrollState() *ui.ScrollState {
	if s == nil {
		return ui.NewScrollState()
	}
	return ensureScroll(&s.FullLogScroll)
}

// ScrollState 返回项目脚本设置页的非空滚动状态（首次访问时惰性创建）。
func (s *ScriptsSettingsState) ScrollState() *ui.ScrollState {
	if s == nil {
		return ui.NewScrollState()
	}
	return ensureScroll(&s.Scroll)
}

// ListScrollState 返回调用轨迹列表区的非空滚动状态（首次访问时惰性创建）。
func (s *TracePanelState) ListScrollState() *ui.ScrollState {
	if s == nil {
		return ui.NewScrollState()
	}
	return ensureScroll(&s.ListScroll)
}

// DetailScrollState 返回调用轨迹详情抽屉的非空滚动状态（首次访问时惰性创建）。
func (s *TracePanelState) DetailScrollState() *ui.ScrollState {
	if s == nil {
		return ui.NewScrollState()
	}
	return ensureScroll(&s.DetailScroll)
}
