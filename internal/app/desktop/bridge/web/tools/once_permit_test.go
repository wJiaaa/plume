// once_permit_test.go 验证浏览器面板上的「允许一次」：放行紧接着的那一次，只此一次，有时效，只对同一会话、同一站点、同一发起方有效。
package tools

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/core/agent"
)

const onceSite = "https://once.example.com"

// allowOnceInPanel 模拟用户在浏览器面板里对这个站点或文件点「允许一次」。
func (h *testHarness) allowOnceInPanel(t *testing.T, sid, origin string) {
	t.Helper()
	for _, ap := range h.tk.PendingApprovals(sid) {
		if ap.Origin == origin {
			h.tk.ResolvePanelApproval(sid, ap.ApprovalID, true, false)
			return
		}
	}
	t.Fatalf("面板里没有等待批准的 %s：%+v", origin, h.tk.PendingApprovals(sid))
}

func (h *testHarness) pluginOpen(t *testing.T, call PluginCall, rawURL string) error {
	t.Helper()
	_, err := h.tk.OpenForPlugin(t.Context(), call, PluginOpen{URL: rawURL, NewTab: true})
	return err
}

func TestPanelAllowOnceLetsPluginRetryExactlyOnce(t *testing.T) {
	h := newTestHarness(t)
	call := PluginCall{SessionID: "s-once", Lease: webpage.Lease{PluginID: "com.demo.web", InstanceGen: 1}}
	if err := h.pluginOpen(t, call, onceSite+"/a"); !errors.Is(err, ErrBrowserDenied) {
		t.Fatalf("没有批准的站点应先拒绝：%v", err)
	}
	h.allowOnceInPanel(t, "s-once", onceSite)

	// 别的站点、别的会话、别的插件都用不了这次批准，也不会把它用掉。
	other, stranger := call, call
	other.SessionID, stranger.Lease.PluginID = "s-other", "com.demo.stranger"
	for name, try := range map[string]func() error{
		"别的站点": func() error { return h.pluginOpen(t, call, "https://elsewhere.example.com/") },
		"别的会话": func() error { return h.pluginOpen(t, other, onceSite+"/a") },
		"别的插件": func() error { return h.pluginOpen(t, stranger, onceSite+"/a") },
	} {
		if err := try(); !errors.Is(err, ErrBrowserDenied) {
			t.Fatalf("%s 不应沾光：%v", name, err)
		}
	}

	if err := h.pluginOpen(t, call, onceSite+"/a"); err != nil {
		t.Fatalf("点过「允许一次」后重试应放行：%v", err)
	}
	if err := h.pluginOpen(t, call, onceSite+"/a"); !errors.Is(err, ErrBrowserDenied) {
		t.Fatalf("只放行一次，第二次仍要批准：%v", err)
	}
	if h.svc.BrowserManager().IsOriginApproved("s-once", onceSite) {
		t.Fatal("「允许一次」不能把站点记成已批准")
	}
}

func TestPanelAllowOnceExpiresAndDoesNotStack(t *testing.T) {
	h := newTestHarness(t)
	call := PluginCall{SessionID: "s-ttl", Lease: webpage.Lease{PluginID: "com.demo.web", InstanceGen: 1}}
	blocked := func() {
		t.Helper()
		if err := h.pluginOpen(t, call, onceSite+"/a"); !errors.Is(err, ErrBrowserDenied) {
			t.Fatalf("这时应拒绝：%v", err)
		}
	}
	blocked()
	h.allowOnceInPanel(t, "s-ttl", onceSite)
	h.tk.mutate(func(next *toolkitState) bool {
		for i := range next.sessions["s-ttl"].oncePermits {
			next.sessions["s-ttl"].oncePermits[i].expiresAt = time.Now().Add(-time.Second)
		}
		return true
	})
	blocked()

	// 云元数据地址每次都要当场确认，面板上的批准不能留到以后用。
	const metadata = "http://169.254.169.254"
	id := h.tk.recordPendingApproval("s-ttl", "navigation", "Approval required", "metadata", metadata, "browser:site:"+metadata, false)
	h.tk.ResolvePanelApproval("s-ttl", id, true, false)
	if err := h.pluginOpen(t, call, metadata+"/latest"); !errors.Is(err, ErrBrowserDenied) {
		t.Fatalf("云元数据地址不能凭面板批准放行：%v", err)
	}
}

func TestPanelAllowOnceOpensLocalFileOnce(t *testing.T) {
	h := newTestHarness(t)
	page := filepath.Join(h.cwd, "report.html")
	if err := os.WriteFile(page, []byte("<p>hi</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	call := PluginCall{SessionID: "s-file", CWD: h.cwd, DataDir: h.dataDir, Lease: webpage.Lease{PluginID: "com.demo.web", InstanceGen: 1}}
	if err := h.pluginOpen(t, call, page); !errors.Is(err, ErrBrowserDenied) {
		t.Fatalf("没有批准的本地文件应先拒绝：%v", err)
	}
	pending := h.tk.PendingApprovals("s-file")
	if len(pending) != 1 || pending[0].Kind != "local_file" {
		t.Fatalf("本地文件应留在面板里等批准：%+v", pending)
	}
	h.tk.ResolvePanelApproval("s-file", pending[0].ApprovalID, true, false)
	if err := h.pluginOpen(t, call, page); err != nil {
		t.Fatalf("点过「允许一次」后应能打开：%v", err)
	}
	if err := h.pluginOpen(t, call, page); !errors.Is(err, ErrBrowserDenied) {
		t.Fatalf("第二次仍要批准：%v", err)
	}
}

func TestPanelAllowOnceLetsModelRetryExactlyOnce(t *testing.T) {
	h := newTestHarness(t)
	const sid = "s-model"
	// 用户自己打开的页面，模型没有得到过批准。
	target, err := webpage.ResolveTarget(onceSite+"/mine", webpage.PolicyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.svc.BrowserManager().OpenTab(t.Context(), sid, target, true, false); err != nil {
		t.Fatal(err)
	}
	cards := newRecordingApprover(nil)
	tc := h.toolCtx(sid, agent.PermissionAuto, false, cards)
	run := func(name string, input map[string]any) agent.ToolOutput {
		return h.tool(t, name).Execute(t.Context(), tc, mustJSON(t, input))
	}

	for name, input := range map[string]map[string]any{
		ToolBrowserRead:       {},
		ToolBrowserAct:        {"action": "click", "selector": "#go"},
		ToolBrowserScreenshot: {},
	} {
		if out := run(name, input); !out.IsError || out.Status != "denied" {
			t.Fatalf("%s 没有批准时应拦下：%+v", name, out)
		}
		h.allowOnceInPanel(t, sid, onceSite)
		if out := run(name, input); out.IsError {
			t.Fatalf("%s 点过「允许一次」后，同一条回复里重试也应放行：%+v", name, out)
		}
		if out := run(name, input); !out.IsError || out.Status != "denied" {
			t.Fatalf("%s 只放行一次：%+v", name, out)
		}
		h.tk.OnTurnFinished(sid)
	}
	if asked := cards.Requests(); len(asked) != 0 {
		t.Fatalf("凭面板上的批准放行时不必再弹卡：%+v", asked)
	}
}

func TestPanelAllowOnceOnWaitingCardLeavesNothingBehind(t *testing.T) {
	h := newTestHarness(t)
	const sid = "s-card"
	// 有审批卡在等时，面板和卡片是同一次批准：点了就放行正在等的这次，不能另外再攒一次。
	cards := newRecordingApprover(func(int, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		for _, ap := range h.tk.PendingApprovals(sid) {
			h.tk.ResolvePanelApproval(sid, ap.ApprovalID, true, false)
		}
		return agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman}, nil
	})
	tc := h.toolCtx(sid, agent.PermissionAuto, false, cards)
	open := mustJSON(t, map[string]any{"url": onceSite + "/a"})
	for range 2 {
		if out := h.tool(t, ToolBrowserOpen).Execute(t.Context(), tc, open); !out.IsError {
			t.Fatalf("卡片被拒时应拦下：%+v", out)
		}
		h.tk.OnTurnFinished(sid)
	}
	if asked := cards.Requests(); len(asked) != 2 {
		t.Fatalf("每次都应弹卡，不能有遗留的批准：%d", len(asked))
	}
}
