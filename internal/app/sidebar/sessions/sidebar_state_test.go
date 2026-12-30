// sidebar_state_test.go 验证侧栏会话域滚动状态、视图缓存与分组树在 Host 重接线前后保活。
package sessions

import (
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/session"
)

func TestHostScrollAndViewStatePreserveAcrossRewire(t *testing.T) {
	host := &Host{}
	scroll := host.ScrollState()
	mainScroll := scroll.Main()
	drawerScroll := scroll.Drawer()
	prevView := host.ViewState()
	timeTickSig := host.TimeTickSignal()

	now := time.Now().UnixMilli()
	a := &state.App{
		Sessions: []session.Summary{
			{ID: "s1", Title: "会话一", MessageCount: 1, UpdatedAt: now},
		},
		SessionList: NewSessionListState(),
	}
	g1 := SidebarGroups(a, host)
	host.ViewState().setGroupShownCount("g1", 15)

	reloaded := false
	host.Deps = Deps{ReloadSessions: func() { reloaded = true }}

	if host.ScrollState() != scroll {
		t.Fatalf("重接线后 ScrollState 应复用原指针：want=%p got=%p", scroll, host.ScrollState())
	}
	if host.ScrollState().PeekMain() != mainScroll || host.ScrollState().PeekDrawer() != drawerScroll {
		t.Fatalf("重接线后滚动状态实例不应丢失：main=%p/%p drawer=%p/%p",
			mainScroll, host.ScrollState().PeekMain(), drawerScroll, host.ScrollState().PeekDrawer())
	}
	if host.ViewState() != prevView {
		t.Fatalf("重接线后 ViewState 应复用原指针：want=%p got=%p", prevView, host.ViewState())
	}
	if host.TimeTickSignal() != timeTickSig {
		t.Fatalf("重接线后 TimeTickSignal 应复用原指针：want=%p got=%p", timeTickSig, host.TimeTickSignal())
	}
	if got := host.ViewState().groupShownCount("g1", 5); got != 15 {
		t.Fatalf("重接线后分组分页计数不应丢失：want=15 got=%d", got)
	}
	if g2 := SidebarGroups(a, host); g2 != g1 {
		t.Fatalf("重接线后分组树缓存应原位命中：want=%p got=%p", g1, g2)
	}
	host.ReloadSessions()
	if !reloaded {
		t.Fatal("替换 Deps 后新依赖未生效")
	}
}
