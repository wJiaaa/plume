package browser

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	domain "plume/internal/plugin/builtin/web/browser"
)

// TestT1EnsureBrowserPopoutNotifiesPanelDomain 验证浏览器独立弹出窗已存在时，
// ensurePanelOpen 更新 pw.Tab.Title 后必须补发 kit.DomainPanel，确保弹出窗标题栏响应式刷新。
func TestT1EnsureBrowserPopoutNotifiesPanelDomain(t *testing.T) {
	a, p, _ := newTestAppAndPlugin(t)
	if err := p.OpenURLInPanel("sess-ui-1", "https://example.com/guide", true); err != nil {
		t.Fatalf("OpenURLInPanel failed: %v", err)
	}
	tabs := p.mgr.ListTabs("sess-ui-1")
	if len(tabs) == 0 {
		t.Fatal("expected at least one browser tab")
	}
	wantTitle := tabs[0].Title
	if wantTitle == "" {
		wantTitle = "https://example.com/guide"
	}

	pw := &state.PanelPopoutWindow{
		Id:             7,
		OwnerSessionID: "sess-ui-1",
		Tab: &state.PanelTab{
			Id:    7,
			Kind:  state.PanelTabKind(domain.PanelKind),
			Title: "Stale Popout Title",
		},
	}
	a.Panels.PanelWindows = []*state.PanelPopoutWindow{pw}

	panelWatches := 0
	tt := ui.NewTester(func() {
		ui.Text(func() string {
			a.Signals.Watch(kit.DomainPanel)
			panelWatches++
			return pw.Tab.Title
		})
	}, 320, 80)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("Stale Popout Title") {
		t.Fatalf("初始弹出窗标题未渲染：texts=%v", tt.Texts())
	}
	beforeWatches := panelWatches

	p.ensurePanelOpen("sess-ui-1")
	tt.Frame()

	if pw.Tab.Title == "Stale Popout Title" {
		t.Fatalf("pw.Tab.Title 应更新为新标签标题，仍为旧值")
	}
	if panelWatches <= beforeWatches {
		t.Fatalf("ensurePanelOpen 更新 pw.Tab.Title 后应发出 kit.DomainPanel 通知：watches %d -> %d", beforeWatches, panelWatches)
	}
	if !tt.HasText(pw.Tab.Title) {
		t.Fatalf("订阅 kit.DomainPanel 的标题视图未原位刷新为 %q，texts=%v", pw.Tab.Title, tt.Texts())
	}
}
