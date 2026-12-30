// owned_session_link_test.go 验证 HandlesOwnedSessionLinks 通用独立会话深链索引、
// 外部 TSX 页面挂载前 InitialContext.focusSessionId 透传与已挂载态 host.focus_session 实时事件分发。
package pluginui

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

func TestOwnedSessionLinkPageLookupAndGenericFocusDelivery(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)
	// 用闸门把后台 MountUI 稳定停在在途态，复现「页面已显示、插件子进程仍在启动」的窗口。
	mountGate := make(chan struct{})
	releaseMount := sync.OnceFunc(func() { close(mountGate) })
	defer releaseMount()
	rt.mountFn = func(ctx context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		select {
		case <-mountGate:
			return nil, "inst-hub", nil
		case <-ctx.Done():
			return nil, "", ctx.Err()
		}
	}

	const (
		tsxPluginID   = "com.acme.agent-hub"
		tsxSlotID     = "hub-page"
		htmlPluginID  = "com.acme.html-hub"
		htmlSlotID    = "html-page"
		plainPluginID = "com.acme.plain"
	)

	hubSrc := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeHost, onEvent } from "mygo/go"
export default function HubPage() {
  const initCtx = (PlumeHost.context() || PlumeHost.info().context || {}) as any
  const [initFocus] = createSignal(String(initCtx?.focusSessionId || ""))
  const [liveFocus, setLiveFocus] = createSignal("")
  onEvent("host.focus_session", (p: any) => {
    setLiveFocus(String(p?.focusSessionId || ""))
  })
  return (
    <Column>
      <Text>{() => "init:" + initFocus()}</Text>
      <Text>{() => "live:" + liveFocus()}</Text>
    </Column>
  )
}
`
	stageTSXSourceFixture(t, rt, tsxPluginID, "g1", "Hub.tsx", hubSrc)

	catalog := []ExternalSlotEntry{
		{
			PluginID: tsxPluginID, Origin: "marketplace", DisplayName: "Agent Hub", Generation: "g1",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotPage, ID: tsxSlotID, Title: "Hub",
				Presentation: pluginapi.PresentationTSX, Entry: "ui/Hub.tsx",
				HandlesOwnedSessionLinks: true,
			},
		},
		{
			PluginID: htmlPluginID, Origin: "marketplace", DisplayName: "HTML Hub", Generation: "g1",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotPage, ID: htmlSlotID, Title: "HTML Hub",
				Presentation: pluginapi.PresentationHTML, Entry: "ui/index.html",
				HandlesOwnedSessionLinks: true,
			},
		},
		{
			PluginID: plainPluginID, Origin: "marketplace", DisplayName: "Plain", Generation: "g1",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: "plain-page", Title: "Plain", Entry: "ui/index.html"},
		},
	}

	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		CatalogFn: func() []ExternalSlotEntry { return catalog },
	})
	defer adapter.CloseTSXHost()

	// 1. 通用目录查找：仅声明 handlesOwnedSessionLinks 的插件返回目标页，未声明者返回 false。
	tsxPageID, ok := adapter.OwnedSessionLinkPage(tsxPluginID)
	if !ok || tsxPageID != "ext:com.acme.agent-hub:hub-page" || !adapter.HandlesOwnedSessionLinks(tsxPluginID) {
		t.Fatalf("OwnedSessionLinkPage(tsx) = (%q, %v)", tsxPageID, ok)
	}
	htmlPageID, ok := adapter.OwnedSessionLinkPage(htmlPluginID)
	if !ok || htmlPageID != "ext:com.acme.html-hub:html-page" || !adapter.HandlesOwnedSessionLinks(htmlPluginID) {
		t.Fatalf("OwnedSessionLinkPage(html) = (%q, %v)", htmlPageID, ok)
	}
	if _, ok := adapter.OwnedSessionLinkPage(plainPluginID); ok || adapter.HandlesOwnedSessionLinks(plainPluginID) {
		t.Fatal("plain page without handlesOwnedSessionLinks must not claim owned session links")
	}

	// 2. 页面未挂载前发起聚焦，首次 BuildRailPage 消费 focusSessionId 并通过 InitialContext 透传。
	if !adapter.FocusRailPageSession(tsxPageID, "sess-cold-1") {
		t.Fatal("FocusRailPageSession before mount should queue pending focus")
	}

	tt := ui.NewTester(func() {
		p := theme.Compute(false, theme.AccentBlue, 0.5)
		p.Reduced = true
		theme.Bind(
			theme.StaticReader(p),
			theme.AttachPointerCursor(ui.NewSignal(true)),
			markdownstyle.Attach(markdownstyle.StaticReader(markdownstyle.DefaultProfile())),
		)
		adapter.BuildRailPage(tsxPageID, 640, 480)
	}, 640, 480)
	defer tt.Close()

	waitText := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			tt.Advance(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; texts=%q", want, tt.Texts())
	}

	waitText("init:sess-cold-1")

	// 3. 页面已显示但后台 MountUI 仍在途时聚焦：必须立即投递，不得滞留到不会再读取的初始上下文。
	if !adapter.FocusRailPageSession(tsxPageID, "sess-live-2") {
		t.Fatal("FocusRailPageSession while mounting should dispatch live event")
	}
	waitText("live:sess-live-2")
	if got := adapter.consumePendingPageFocus(tsxPageID); got != "" {
		t.Fatalf("delivered focus must not stay pending, got %q", got)
	}

	// 4. 后台挂载提交后再次聚焦：继续实时投递。
	releaseMount()
	waitCtx, cancelWait := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelWait()
	if _, _, err := mgr.WaitSurfaceIdentity(waitCtx, tsxPluginID, tsxPageID); err != nil {
		t.Fatalf("mount should commit after release: %v", err)
	}
	if !adapter.FocusRailPageSession(tsxPageID, "sess-live-3") {
		t.Fatal("FocusRailPageSession while mounted should dispatch live event")
	}
	waitText("live:sess-live-3")

	// 5. 外置 HTML 插件未挂载时排队聚焦，CleanupPlugin 后必须清空待聚焦状态且不残留泄漏。
	if !adapter.FocusRailPageSession(htmlPageID, "sess-ext-3") {
		t.Fatal("FocusRailPageSession(html) failed")
	}
	adapter.CleanupPlugin(htmlPluginID, htmlhost.UnmountAllMountSeq)
	if got := adapter.consumePendingPageFocus(htmlPageID); got != "" {
		t.Fatalf("CleanupPlugin must clear pending page focus, got %q", got)
	}
}
