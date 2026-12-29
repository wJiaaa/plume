// panel_preview_block.go 在预览标签页承载对话中的智能界面内容：由对话提供渲染函数，面板只负责标签、滚动与留白。
package preview

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

// blockContent 是预览标签页中的一块对话内容；Build 与对话共用同一份状态，因此两处操作互相同步。
type blockContent struct {
	Title string
	Build func()
}

// OpenBlockPreview 在侧栏打开或复用一块对话内容；同一块内容只占一个标签，且不写入磁盘、不跨重启恢复。
func OpenBlockPreview(a *state.App, h *Host, sessionID, blockID, title string, build func()) {
	if a == nil || build == nil || strings.TrimSpace(blockID) == "" {
		return
	}
	newView(a, h).openBlockPreview(sessionID, blockID, title, build)
}

func (a *view) openBlockPreview(sessionID, blockID, title string, build func()) {
	if a.host.EnsureMemoryDocTab == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = a.app.PanelSessionID()
	}
	ref, active := a.host.EnsureMemoryDocTab(sid, blockID)
	if !ref.Valid() {
		return
	}
	if active {
		a.closePanelAddMenu()
	}
	st := a.host.ensureTabState(ref)
	if st == nil {
		return
	}
	a.showBlock(st, ref, sid, blockContent{Title: strings.TrimSpace(title), Build: build})
	st.Visible = active
	if !active {
		return
	}
	cur := a.app.LayoutSignals().StageNav.Peek()
	a.app.SyncStageNavPanelSummary(sid, true, cur.PanelMax)
	a.app.BumpPanelGeom()
	a.app.PanelSignals().BumpPreview()
	a.app.PanelSignals().BumpTabMeta()
	a.app.PanelSignals().BumpFrame()
}

func (a *view) showBlock(st *TabState, ref statewf.PanelTabRef, sid string, content blockContent) {
	if st.Owner = ref.Owner.Normalized(); st.Owner.SessionID == "" {
		st.Owner.SessionID = sid
	}
	st.Block = &content
	st.RelPath = content.Title
	st.Mode, st.Loading, st.ErrText = ModeBlock, false, ""
	st.ContentGen++
}

func (a *view) buildBlockPane(tabID int, st *TabState) {
	ui.Column().Key(fmt.Sprintf("preview-block-%d", tabID)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.DynamicOn(func() int {
			_ = a.app.PanelSignals().WatchPreview()
			return st.ContentGen
		}, func(gen int) {
			if st.Block == nil {
				return
			}
			layout.NativeScroll(fmt.Sprintf("preview-block-scroll-%d-%d", tabID, gen), kit.EnsureScroll(&st.ScrollState), layout.NativeScrollOptions{}, func() {
				ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(theme.Space20), s.Align(s.Center)).Children(st.Block.Build)
			})
		})
	})
}
