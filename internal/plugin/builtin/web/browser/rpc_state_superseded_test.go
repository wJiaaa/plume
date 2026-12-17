// rpc_state_superseded_test.go 回归验证面板 state 请求乱序到达时，切页前发出的旧请求
// 不得把插件缓存活跃页与面板标题改回切页前的标签，并覆盖过期偏好判定的 Agent 锁定边界。
package browser

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestStaleWebSurfaceStateDoesNotRevertActiveTabOrPanelTitle(t *testing.T) {
	const sid = "sess-r"
	backend := newFakeBrowserBackend()
	backend.tabsBySession[sid] = []pluginapi.BrowserTabView{
		{ID: "tab-1", SessionID: sid, URL: "https://example.com/one", Title: "One"},
		{ID: "tab-2", SessionID: sid, URL: "https://example.com/two", Title: "Two", ActiveForUser: true},
	}
	backend.activeBySession[sid] = "tab-2"
	// setActive 模拟宿主侧直接切页（传空串表示宿主暂无活跃页），不经插件 RPC。
	setActive := func(id string) {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		backend.activeBySession[sid] = id
		tabs := backend.tabsBySession[sid]
		for i := range tabs {
			tabs[i].ActiveForUser = tabs[i].ID == id
		}
	}

	titles := make(chan string, 16)
	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv,
		plugintest.WithSessionID(sid),
		plugintest.WithCapabilities(allBrowserCapabilities()...),
		plugintest.WithCapabilityHandler(pluginapi.CapBrowser, backend.capabilityHandler(t)),
		plugintest.WithHostActionHandler(func(_ context.Context, act uischema.HostAction) (json.RawMessage, error) {
			if act.Kind == uischema.HostActionSetTitle && act.Target == PanelSlotID {
				title, _ := act.Payload["title"].(string)
				titles <- title
			}
			return json.RawMessage(`{"ok":true}`), nil
		}),
	)
	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: PanelSlotID, SlotID: PanelSlotID, Kind: pluginapi.UISlotPanel, SessionID: sid, MountSeq: 1,
	}); err != nil {
		t.Fatalf("MountUI panel failed: %v", err)
	}
	state := func(resourceID string) pluginapi.WebSurfaceStateResponse {
		t.Helper()
		args, err := json.Marshal(pluginapi.WebSurfaceStateRequest{ResourceID: resourceID, MountSeq: 1})
		if err != nil {
			t.Fatal(err)
		}
		resp, err := h.CallUIRPC(pluginapi.UIRPCRequest{
			SurfaceID: PanelSlotID, Method: pluginapi.WebSurfaceRPCState, SessionID: sid, Args: args,
		})
		if err != nil {
			t.Fatalf("web_surface.state(%q) failed: %v", resourceID, err)
		}
		var out pluginapi.WebSurfaceStateResponse
		if err := json.Unmarshal(resp.Result, &out); err != nil {
			t.Fatalf("decode state: %v", err)
		}
		return out
	}
	// nextTitle 按到达顺序取下一次面板标题回写；回写经插件标题协程异步派发，用有界等待接收。
	nextTitle := func() string {
		t.Helper()
		select {
		case got := <-titles:
			return got
		case <-time.After(5 * time.Second):
			t.Fatal("等不到面板标题回写")
			return ""
		}
	}
	skipToTitle := func(want string) {
		t.Helper()
		for nextTitle() != want {
			continue
		}
	}

	// 1. 切页前：面板以 tab-2 为偏好拉取快照，标题同步为 Two。
	state("tab-2")
	skipToTitle("Two")

	// 2. 宿主侧切到 tab-1，切页后发出的新请求把标题同步为 One。
	setActive("tab-1")
	state("tab-1")
	skipToTitle("One")

	// 3. 切页前发出、切页后才到达的旧请求照常按偏好返回快照（宿主按请求世代丢弃旧响应）。
	if got := state("tab-2").ActiveID; got != "tab-2" {
		t.Fatalf("过期请求仍应按偏好返回快照：ActiveID=%q want tab-2", got)
	}

	// 4. 宿主暂无活跃页时回落到插件缓存活跃页：缓存须仍是切页后的 tab-1，不得被旧请求改回 tab-2。
	setActive("")
	if got := state("").ActiveID; got != "tab-1" {
		t.Fatalf("过期请求不得改写缓存活跃页：ActiveID=%q want tab-1", got)
	}

	// 5. 恢复 tab-1 并改名后再次拉取：One 之后的下一次标题回写只能是新标题，不得夹带旧请求回写的 Two。
	setActive("tab-1")
	backend.mu.Lock()
	backend.tabsBySession[sid][0].Title = "One v2"
	backend.mu.Unlock()
	state("tab-1")
	if got := nextTitle(); got != "One v2" {
		t.Fatalf("过期请求不得把面板标题改回切页前的标签：下一次标题回写=%q want %q", got, "One v2")
	}
}

func TestStatePreferenceSupersededKeepsAgentFollowedTab(t *testing.T) {
	tabs := []pluginapi.BrowserTabView{{ID: "tab-1"}, {ID: "tab-2"}, {ID: "tab-3"}}
	active := &pluginapi.BrowserTabView{ID: "tab-1"}
	cases := []struct {
		name      string
		preferred string
		resp      pluginapi.WebBrowserTabsResponse
		want      bool
	}{
		{"无偏好", "", pluginapi.WebBrowserTabsResponse{Tabs: tabs, ActiveTab: active}, false},
		{"偏好即用户活跃页", "tab-1", pluginapi.WebBrowserTabsResponse{Tabs: tabs, ActiveTab: active}, false},
		{"偏好为 Agent 锁定跟随页", "tab-2", pluginapi.WebBrowserTabsResponse{
			Tabs: tabs, ActiveTab: active, AgentLock: &pluginapi.BrowserAgentLockView{Locked: true, TabID: "tab-2"},
		}, false},
		{"锁已释放的旧跟随页", "tab-2", pluginapi.WebBrowserTabsResponse{
			Tabs: tabs, ActiveTab: active, AgentLock: &pluginapi.BrowserAgentLockView{TabID: "tab-2"},
		}, true},
		{"偏好已被切走", "tab-3", pluginapi.WebBrowserTabsResponse{Tabs: tabs, ActiveTab: active}, true},
		{"偏好标签已关闭", "tab-9", pluginapi.WebBrowserTabsResponse{Tabs: tabs, ActiveTab: active}, false},
		{"宿主未给出活跃页", "tab-3", pluginapi.WebBrowserTabsResponse{Tabs: tabs}, false},
	}
	for _, tc := range cases {
		if got := statePreferenceSuperseded(tc.preferred, tc.resp); got != tc.want {
			t.Errorf("%s: statePreferenceSuperseded(%q) = %v, want %v", tc.name, tc.preferred, got, tc.want)
		}
	}
}
