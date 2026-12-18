package pluginui

import (
	"encoding/json"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

// 外部插件独立页声明了 page_composer 时，打开页面就唤醒插件推送输入框文档，文档到达后在网页下方画出输入框，发送动作回到插件。
func TestRailPageMountsDeclaredPageComposer(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)
	var sent []uischema.ActionEvent
	surfaces := pluginsurface.NewState(func(_, _, _, _ string, ev uischema.ActionEvent) error {
		sent = append(sent, ev)
		return nil
	})
	const pid = "com.demo.agents"
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:  mgr,
		Surfaces: surfaces,
		CatalogFn: func() []ExternalSlotEntry {
			return []ExternalSlotEntry{
				{PluginID: pid, DisplayName: "Agents", Generation: "g1", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: "home", Title: "Agents", Entry: "ui/index.html"}},
				{PluginID: pid, DisplayName: "Agents", Generation: "g1", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPageComposer, ID: "composer", PageID: "home"}},
			}
		},
	})
	pal := theme.Compute(false, s.Color{}, 0.5)
	pal.Reduced = true
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(pal))
		adapter.BuildRailPage(locales.Messages{}, externalSlotKey(pid, "home"), 800, 600)
	}, 800, 600)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	deadline := time.After(2 * time.Second)
	for found := false; !found; {
		select {
		case req := <-rt.mountCh:
			found = req.Kind == pluginapi.UISlotPageComposer
			if found && (req.SlotID != "composer" || req.SurfaceID != "ext:com.demo.agents:composer") {
				t.Fatalf("page_composer 挂载请求不符: %+v", req)
			}
		case <-deadline:
			t.Fatal("打开独立页后应唤醒插件挂载 page_composer")
		}
	}

	surfaces.SetSurfaces([]pluginsurface.Surface{{
		Owner: pid, Generation: "g1", SurfaceID: "ext:com.demo.agents:composer", SlotID: "composer", Revision: 1,
		Document: uischema.Document{SchemaVersion: uischema.SchemaVersion, ID: "composer", Slot: uischema.SlotPageComposer,
			Composer: &uischema.ComposerSpec{SubmitAction: "send"}},
	}})
	for range 3 {
		tt.Frame()
	}
	if err := tt.Focus("输入消息"); err != nil {
		t.Fatalf("文档到达后应在页面下方画出输入框（默认占位文案）: %v", err)
	}
	tt.Type("你好")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 1 || sent[0].ActionID != "send" || string(sent[0].Values["text"]) != `"你好"` {
		t.Fatalf("发送应派发 send 动作并带上文字: %+v", sent)
	}
	if _, ok := sent[0].Values["mentions"]; ok {
		t.Fatalf("没声明候选时不应带 mentions: %s", sent[0].Values)
	}
	if raw, _ := json.Marshal(sent[0].Values); len(sent[0].Values) != 1 {
		t.Fatalf("没声明模型时只带文字: %s", raw)
	}
}
