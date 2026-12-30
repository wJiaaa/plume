// rail_state_test.go 验证侧栏导航域与会话域共享同一滚动指针及重接线状态保活。
package rail

import (
	"testing"

	sidebarsess "plume/internal/app/sidebar/sessions"
)

func TestHostScrollSharingAndViewStatePreserveAcrossRewire(t *testing.T) {
	sessHost := &sidebarsess.Host{}
	railHost := &Host{Deps: Deps{Sessions: sessHost}}

	sharedScroll := railHost.ScrollState()
	if sharedScroll != sessHost.ScrollState() {
		t.Fatalf("rail.Host 与 sessions.Host 必须共享同一 SidebarScrollState：rail=%p sess=%p", sharedScroll, sessHost.ScrollState())
	}
	mainScroll := sharedScroll.Main()

	prevView := railHost.ViewState()
	prevView.orderTrack = []string{"ext", "gallery"}

	sessHost.Deps = sidebarsess.Deps{WatchAnyOverlayOpen: func() bool { return false }}
	cmdKToggled := false
	railHost.Deps = Deps{
		Sessions:   sessHost,
		ToggleCmdK: func() { cmdKToggled = true },
	}

	if railHost.ScrollState() != sharedScroll || sessHost.ScrollState() != sharedScroll {
		t.Fatalf("重接线后两宿主应继续共享原滚动指针：want=%p rail=%p sess=%p", sharedScroll, railHost.ScrollState(), sessHost.ScrollState())
	}
	if railHost.ScrollState().PeekMain() != mainScroll {
		t.Fatalf("重接线后滚动状态实例不应丢失：want=%p got=%p", mainScroll, railHost.ScrollState().PeekMain())
	}
	if railHost.ViewState() != prevView {
		t.Fatalf("重接线后 rail.ViewState 应复用原指针：want=%p got=%p", prevView, railHost.ViewState())
	}
	if got := railHost.ViewState().OrderTrack(); len(got) != 2 || got[0] != "ext" || got[1] != "gallery" {
		t.Fatalf("重接线后 OrderTrack 应保留：got=%v", got)
	}
	railHost.ToggleCmdK()
	if !cmdKToggled {
		t.Fatal("替换 Deps 后新依赖未生效")
	}
}
