// rail_state_test.go 验证侧栏导航域与会话域共享同一滚动指针及重接线状态保活。
package rail

import (
	"testing"

	sidebarsess "plume/internal/app/sidebar/sessions"
)

func TestHostScrollSharingAndViewStatePreserveAcrossRewire(t *testing.T) {
	prevSess := &sidebarsess.Host{}
	prevRail := &Host{Sessions: prevSess}

	sharedScroll := prevRail.ScrollState()
	if sharedScroll != prevSess.ScrollState() {
		t.Fatalf("rail.Host 与 sessions.Host 必须共享同一 SidebarScrollState：rail=%p sess=%p", sharedScroll, prevSess.ScrollState())
	}
	mainScroll := sharedScroll.Main()

	prevView := prevRail.ViewState()
	prevView.orderTrack = []string{"ext", "gallery"}

	nextSess := &sidebarsess.Host{}
	nextSess.PreserveRuntimeStateFrom(prevSess)
	nextRail := &Host{Sessions: nextSess}
	nextRail.PreserveRuntimeStateFrom(prevRail)

	if nextRail.ScrollState() != sharedScroll || nextSess.ScrollState() != sharedScroll {
		t.Fatalf("重接线后两宿主应继续共享原滚动指针：want=%p rail=%p sess=%p", sharedScroll, nextRail.ScrollState(), nextSess.ScrollState())
	}
	if nextRail.ScrollState().PeekMain() != mainScroll {
		t.Fatalf("重接线后滚动状态实例不应丢失：want=%p got=%p", mainScroll, nextRail.ScrollState().PeekMain())
	}
	if nextRail.ViewState() != prevView {
		t.Fatalf("重接线后 rail.ViewState 应复用原指针：want=%p got=%p", prevView, nextRail.ViewState())
	}
	if got := nextRail.ViewState().OrderTrack(); len(got) != 2 || got[0] != "ext" || got[1] != "gallery" {
		t.Fatalf("重接线后 OrderTrack 应保留：got=%v", got)
	}
}
