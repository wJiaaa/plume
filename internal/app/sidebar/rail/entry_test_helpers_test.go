// entry_test_helpers_test.go 为 rail 包内单测提供静态几何参数下的侧栏与顶栏渲染辅助函数。
package rail

import "plume/internal/app/state"

func renderSidebar(a *state.App, h *Host, sidebarW, openProgress, topSpacerH float32) {
	BuildSidebarLive(a, h, SidebarLiveLayout{
		SidebarW:     func() float32 { return sidebarW },
		OpenProgress: func() float32 { return openProgress },
		TopSpacerH:   func() float32 { return topSpacerH },
	})
}

func renderTopToolbarForPage(a *state.App, h *Host, left, topBarH float32, showSidebarToggle bool, pageToolbar func()) {
	BuildTopToolbarForPageLive(a, h, func() float32 { return left }, func() float32 { return topBarH }, showSidebarToggle, pageToolbar)
}
