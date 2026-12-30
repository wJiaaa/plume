// sidebar_state_test.go 验证侧栏会话域滚动状态、视图缓存与分组树在 Host 重接线前后保活。
package sessions

import (
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/session"
)

func TestHostScrollAndViewStatePreserveAcrossRewire(t *testing.T) {
	prev := &Host{}
	scroll := prev.ScrollState()
	mainScroll := scroll.Main()
	drawerScroll := scroll.Drawer()

	now := time.Now().UnixMilli()
	a := &state.App{
		Sessions: []session.Summary{
			{ID: "s1", Title: "会话一", MessageCount: 1, UpdatedAt: now},
		},
		SessionList: NewSessionListState(),
	}
	g1 := SidebarGroups(a, prev)
	prev.ViewState().setGroupShownCount("g1", 15)

	next := &Host{}
	next.PreserveRuntimeStateFrom(prev)

	if next.ScrollState() != scroll {
		t.Fatalf("重接线后 ScrollState 应复用原指针：want=%p got=%p", scroll, next.ScrollState())
	}
	if next.ScrollState().PeekMain() != mainScroll || next.ScrollState().PeekDrawer() != drawerScroll {
		t.Fatalf("重接线后滚动状态实例不应丢失：main=%p/%p drawer=%p/%p",
			mainScroll, next.ScrollState().PeekMain(), drawerScroll, next.ScrollState().PeekDrawer())
	}
	if next.ViewState() != prev.ViewState() {
		t.Fatalf("重接线后 ViewState 应复用原指针：want=%p got=%p", prev.ViewState(), next.ViewState())
	}
	if got := next.ViewState().groupShownCount("g1", 5); got != 15 {
		t.Fatalf("重接线后分组分页计数不应丢失：want=15 got=%d", got)
	}
	if g2 := SidebarGroups(a, next); g2 != g1 {
		t.Fatalf("重接线后分组树缓存应原位命中：want=%p got=%p", g1, g2)
	}
}
