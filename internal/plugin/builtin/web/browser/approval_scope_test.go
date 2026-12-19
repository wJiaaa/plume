// approval_scope_test.go 验证批准共享域：同一域里一位拍档批准过的网站，其他拍档打开时不再问；
// 别的域、没带域的会话照旧各问各的；云元数据地址不共享；老会话补上域以后批准的也共享；在面板上批准的网站也进共享域。
package browser

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestBrowserApprovalScopeSharesSites(t *testing.T) {
	backend := newFakeBrowserBackend()
	var asked atomic.Int32
	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv,
		plugintest.WithCapabilities(allBrowserCapabilities()...),
		plugintest.WithCapabilityHandler(pluginapi.CapBrowser, backend.capabilityHandler(t)),
		plugintest.WithApproveHandler(func(context.Context, pluginsdk.ApproveRequest) (pluginsdk.ApproveResult, error) {
			asked.Add(1)
			return pluginsdk.ApproveResult{Decision: pluginsdk.ApproveDecisionAllowOnce}, nil
		}),
	)
	open := func(sid, scope, url string) {
		t.Helper()
		res, err := h.CallToolContext(context.Background(), pluginapi.ToolCall{
			SessionID: sid, Tool: ToolOpen, PermissionMode: "ask", ApprovalScope: scope, Input: json.RawMessage(`{"url":"` + url + `"}`),
		})
		if err != nil || res.Result.IsError {
			t.Fatalf("%s 打开 %s 应成功：%v %+v", sid, url, err, res.Result)
		}
	}
	const site, metadata = "https://shared.example.com/", "http://169.254.169.254/latest"
	for _, st := range []struct {
		sid, scope, url string
		asked           int32
	}{
		{"a", "plume.bots/bots:g1", site, 1},                        // 群里第一次打开要问
		{"b", "plume.bots/bots:g1", site, 1},                        // 同一个群的另一位不再问
		{"c", "plume.bots/bots:g2", site, 2},                        // 别的群照旧要问
		{"d", "", site, 3},                                          // 没带域的会话要问
		{"e", "", site, 4},                                          // 没带域的会话之间也不共享
		{"a", "plume.bots/bots:g1", metadata, 5},                    // 云元数据地址要问
		{"b", "plume.bots/bots:g1", metadata, 6},                    // 而且不共享
		{"old", "", "https://w.example.com/", 7},                    // 老会话还没带域：照旧要问
		{"old", "plume.bots/bots:g3", "https://z.example.com/", 8},  // 开轮补上域以后批准的网站
		{"peer", "plume.bots/bots:g3", "https://z.example.com/", 8}, // 同群第二位不再问
	} {
		open(st.sid, st.scope, st.url)
		if n := asked.Load(); n != st.asked {
			t.Fatalf("%s（域 %q）打开 %s 后应累计问 %d 次，实际 %d 次", st.sid, st.scope, st.url, st.asked, n)
		}
	}

	// 在面板上批准的网站也进共享域：同群的另一位直接打开，不再问。
	const surfaceID = "panel-scope"
	mountBrowserTestPanel(t, h, surfaceID)
	actArgs, err := json.Marshal(pluginapi.WebSurfaceActionRequest{
		MountSeq: 1, ActionID: "approve_origin", ResourceID: "ap-panel",
		Params: map[string]string{"origin": "https://panel.example.com", "kind": "navigation"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.CallUIRPC(pluginapi.UIRPCRequest{SurfaceID: surfaceID, Method: pluginapi.WebSurfaceRPCAction, SessionID: "a", Args: actArgs}); err != nil {
		t.Fatalf("面板批准：%v", err)
	}
	open("b", "plume.bots/bots:g1", "https://panel.example.com/x")
	if n := asked.Load(); n != 8 {
		t.Fatalf("面板上批准过的网站，同群另一位打开不应再问，实际累计 %d 次", n)
	}
}
