// partners_test.go 验证多个拍档同时用浏览器：每位拍档是独立的成员会话，打开、读取、操作和列标签页都只落在自己的会话上；
// 一位批准过的站点、一位触发的短路都不影响另一位。
package browser

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestBrowserToolsKeepPartnersApart(t *testing.T) {
	backend := newFakeBrowserBackend()
	var asked atomic.Int32
	var actMu sync.Mutex
	acts := map[string]int{}
	forward := backend.capabilityHandler(t)
	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv,
		plugintest.WithCapabilities(allBrowserCapabilities()...),
		plugintest.WithCapabilityHandler(pluginapi.CapBrowser, func(ctx context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			if req.Action == pluginapi.WebBrowserActionAct {
				actMu.Lock()
				acts[req.SessionID]++
				actMu.Unlock()
			}
			return forward(ctx, req)
		}),
		plugintest.WithApproveHandler(func(_ context.Context, _ pluginsdk.ApproveRequest) (pluginsdk.ApproveResult, error) {
			asked.Add(1)
			return pluginsdk.ApproveResult{Decision: pluginsdk.ApproveDecisionAllowOnce}, nil
		}),
	)
	call := func(sid, tool, mode string, readOnly bool, input string) pluginapi.ToolResult {
		t.Helper()
		res, err := h.CallToolContext(context.Background(), pluginapi.ToolCall{
			SessionID: sid, Tool: tool, PermissionMode: mode, ReadOnly: readOnly, Input: json.RawMessage(input),
		})
		if err != nil {
			t.Errorf("%s %s：%v", sid, tool, err)
			return pluginapi.ToolResult{IsError: true}
		}
		return res.Result
	}
	members := []string{"member-a", "member-b", "member-c"}
	page := func(sid string) string { return "https://" + sid + ".example.com/" }

	// 三位拍档同时打开各自的页面，再同时读取和点击。
	var wg sync.WaitGroup
	for _, sid := range members {
		wg.Go(func() {
			for _, step := range []struct{ tool, input string }{
				{ToolOpen, `{"url":"` + page(sid) + `"}`},
				{ToolRead, `{}`},
				{ToolAct, `{"action":"click","selector":"#go"}`},
			} {
				if res := call(sid, step.tool, "bypass", false, step.input); res.IsError {
					t.Errorf("%s 调用 %s 失败：%+v", sid, step.tool, res)
				}
			}
		})
	}
	wg.Wait()
	// bypass 档位也不得在插件内自放行，三位首次打开站点都必须经过宿主审批能力裁决。
	if n := int(asked.Swap(0)); n != len(members) {
		t.Fatalf("bypass 档位应由宿主审批裁决（%d 次），实际 %d 次", len(members), n)
	}
	backend.mu.Lock()
	var actives []string
	for _, sid := range members {
		if tabs := backend.tabsBySession[sid]; len(tabs) != 1 || tabs[0].URL != page(sid) {
			t.Errorf("%s 应只有自己的一个标签页：%+v", sid, tabs)
		}
		actives = append(actives, backend.activeBySession[sid])
	}
	backend.mu.Unlock()
	if slices.Sort(actives); len(slices.Compact(actives)) != len(members) {
		t.Fatalf("三位应各用各的标签页：%v", actives)
	}
	actMu.Lock()
	got := maps.Clone(acts)
	actMu.Unlock()
	for _, sid := range members {
		if got[sid] != 2 {
			t.Fatalf("读取和点击应各带自己的会话发出：%v", got)
		}
	}

	// 列标签页时只看到自己的。
	for _, sid := range members {
		res := call(sid, ToolTabs, "bypass", false, `{"action":"list"}`)
		if !strings.Contains(res.Content, page(sid)) {
			t.Fatalf("%s 列标签页应看到自己的页面：%s", sid, res.Content)
		}
		for _, other := range members {
			if other != sid && strings.Contains(res.Content, page(other)) {
				t.Fatalf("%s 列标签页不应看到 %s 的页面：%s", sid, other, res.Content)
			}
		}
	}

	// 问询模式下站点批准按拍档各自记：同一位再开不再问，换一位要重新问。
	for _, sid := range []string{"member-a", "member-a", "member-b"} {
		if res := call(sid, ToolOpen, "ask", false, `{"url":"https://shared.example.com/"}`); res.IsError {
			t.Fatalf("%s 批准后应能打开：%+v", sid, res)
		}
	}
	if n := asked.Load(); n != 2 {
		t.Fatalf("应问两次（member-a 一次、member-b 一次），实际 %d 次", n)
	}

	// 一位在只读模式下被拦住，另一位照常操作。
	if res := call("member-c", ToolOpen, "bypass", true, `{"url":"https://c2.example.com/"}`); !res.IsError {
		t.Fatalf("只读模式下应拒绝打开：%+v", res)
	}
	if res := call("member-a", ToolRead, "bypass", false, `{}`); res.IsError {
		t.Fatalf("member-c 被拦不应影响 member-a：%+v", res)
	}
}
