// security_approval_test.go 验证截图路径工作区边界与敏感目录拦截、云元数据永不入白名单、
// 导航前置审批阻断网络加载以及默认端口 origin 归一化一致性。
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/core/agent"
)

func TestScreenshotSavePathWorkspaceBoundaryAndSensitiveDeny(t *testing.T) {
	h := newTestHarness(t)
	outsideDir := t.TempDir()
	pngData := makeTinyPNG(t, 16, 12)

	// 1. 绝对路径指向工作区外（不含 ".."）必须拒绝落盘。
	outsideAbs := filepath.Join(outsideDir, "steal.png")
	if _, err := SaveBrowserScreenshotToFile(h.cwd, h.homeDir, h.dataDir, outsideAbs, pngData); !errors.Is(err, webpage.ErrPathTraversal) {
		t.Fatalf("outside absolute path err = %v, want ErrPathTraversal", err)
	}
	if _, statErr := os.Stat(outsideAbs); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("outside file should not exist, statErr=%v", statErr)
	}

	// 2. 含 ".." 相对路径遍历与 UNC 路径必须拒绝。
	for _, bad := range []string{"../escape.png", "sub/../../escape.png", `\\server\share\shot.png`, "//server/share/shot.png"} {
		if _, err := SaveBrowserScreenshotToFile(h.cwd, h.homeDir, h.dataDir, bad, pngData); !errors.Is(err, webpage.ErrPathTraversal) {
			t.Fatalf("SaveBrowserScreenshotToFile(%q) err = %v, want ErrPathTraversal", bad, err)
		}
	}

	// 3. 工作区内指向外部目录的符号链接逃逸必须拒绝。
	symDir := filepath.Join(h.cwd, "linked_out")
	if err := os.Symlink(outsideDir, symDir); err == nil {
		if _, err := SaveBrowserScreenshotToFile(h.cwd, h.homeDir, h.dataDir, filepath.Join("linked_out", "leak.png"), pngData); !errors.Is(err, webpage.ErrPathTraversal) {
			t.Fatalf("symlink escape err = %v, want ErrPathTraversal", err)
		}
	}

	// 4. 敏感路径（工作区内 .env、dataDir、home/.ssh、Windows 系统与 Chrome 配置目录）必须走 deskweb.IsSensitiveLocalPath 拦截。
	sensitiveCases := []struct {
		name  string
		path  string
		extra []string
	}{
		{name: "dotenv_in_cwd", path: filepath.Join(h.cwd, ".env")},
		{name: "home_ssh", path: filepath.Join(h.homeDir, ".ssh", "shot.png"), extra: []string{h.homeDir}},
		{name: "datadir", path: filepath.Join(h.dataDir, "shot.png"), extra: []string{h.dataDir}},
		{name: "windows_system32", path: filepath.Join(h.cwd, "Windows", "System32", "config", "shot.png")},
		{name: "windows_chrome_profile", path: filepath.Join(h.cwd, "AppData", "Local", "Google", "Chrome", "User Data", "Default", "shot.png")},
	}
	for _, tc := range sensitiveCases {
		if _, err := SaveBrowserScreenshotToFile(h.cwd, h.homeDir, h.dataDir, tc.path, pngData, tc.extra...); !errors.Is(err, webpage.ErrSensitivePath) {
			t.Fatalf("sensitive case %s (%q) err = %v, want ErrSensitivePath", tc.name, tc.path, err)
		}
	}

	// 5. 缺少工作区根目录时必须拒绝。
	if _, err := SaveBrowserScreenshotToFile("", h.homeDir, h.dataDir, "shot.png", pngData); !errors.Is(err, ErrScreenshotWorkspaceRequired) {
		t.Fatalf("empty cwd err = %v, want ErrScreenshotWorkspaceRequired", err)
	}

	// 6. 工作区内合法相对与绝对路径正常原子写入。
	relSaved, err := SaveBrowserScreenshotToFile(h.cwd, h.homeDir, h.dataDir, filepath.Join("shots", "page.png"), pngData)
	if err != nil {
		t.Fatalf("valid relative savePath failed: %v", err)
	}
	gotBytes, err := os.ReadFile(relSaved)
	if err != nil || !bytes.Equal(gotBytes, pngData) {
		t.Fatalf("saved png mismatch: err=%v len=%d", err, len(gotBytes))
	}

	// 7. 经 browser_screenshot 工具端到端校验：拒绝工作区外绝对路径与只读模式落盘，放行合法相对路径并返回多模态图片块。
	appr := newRecordingApprover(nil)
	openTool := h.tool(t, ToolBrowserOpen)
	shotTool := h.tool(t, ToolBrowserScreenshot)
	tcWrite := h.toolCtx("s-shot", agent.PermissionAuto, false, appr)
	if out := openTool.Execute(context.Background(), tcWrite, mustJSON(t, map[string]any{"url": "https://docs.example.com/guide"})); out.IsError {
		t.Fatalf("open failed: %s", out.Content)
	}
	if out := shotTool.Execute(context.Background(), tcWrite, mustJSON(t, map[string]any{"savePath": outsideAbs})); !out.IsError {
		t.Fatalf("browser_screenshot with outside absolute savePath should fail, got %s", out.Content)
	}
	tcRO := h.toolCtx("s-shot", agent.PermissionAuto, true, appr)
	if out := shotTool.Execute(context.Background(), tcRO, mustJSON(t, map[string]any{"savePath": "shots/ro.png"})); !out.IsError || out.Status != "denied" {
		t.Fatalf("browser_screenshot in read-only mode with savePath should be denied, got %+v", out)
	}
	okOut := shotTool.Execute(context.Background(), tcWrite, mustJSON(t, map[string]any{"savePath": "shots/tool_ok.png"}))
	if okOut.IsError || len(okOut.Images) != 1 {
		t.Fatalf("browser_screenshot valid savePath failed: isErr=%v imgs=%d content=%s", okOut.IsError, len(okOut.Images), okOut.Content)
	}
}

func TestCloudMetadataNeverCachedAndRequiresReapprovalEveryTime(t *testing.T) {
	metadataURLs := []struct {
		name   string
		rawURL string
	}{
		{name: "aws_link_local", rawURL: "http://169.254.169.254/latest/meta-data/"},
		{name: "whatwg_hex_ipv4", rawURL: "http://0xa9fea9fe/latest/meta-data/"},
		{name: "gcp_metadata_host", rawURL: "http://metadata.google.internal/computeMetadata/v1/"},
	}

	for _, mc := range metadataURLs {
		t.Run(mc.name, func(t *testing.T) {
			h := newTestHarness(t)
			// 即使审批方返回 VerdictAllowAlways，云元数据也绝不可被写入任何白名单。
			appr := newRecordingApprover(func(idx int, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
				if idx == 0 {
					return agent.ApprovalDecision{Verdict: agent.VerdictAllowAlways, Source: agent.SourceHuman}, nil
				}
				return agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman}, nil
			})
			tc := h.toolCtx("s-meta-"+mc.name, agent.PermissionAuto, false, appr)
			openTool := h.tool(t, ToolBrowserOpen)

			first := openTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"url": mc.rawURL}))
			if first.IsError {
				t.Fatalf("first human-approved metadata open failed: %s", first.Content)
			}
			reqs := appr.Requests()
			if len(reqs) != 1 {
				t.Fatalf("first open approval count = %d, want 1", len(reqs))
			}
			if !reqs[0].MustAskHuman || !reqs[0].BypassNonExempt || reqs[0].AllowAlways {
				t.Fatalf("metadata approval flags wrong: MustAskHuman=%v BypassNonExempt=%v AllowAlways=%v",
					reqs[0].MustAskHuman, reqs[0].BypassNonExempt, reqs[0].AllowAlways)
			}
			if h.svc.BrowserManager().IsOriginApproved("s-meta-"+mc.name, mc.rawURL) {
				t.Fatalf("cloud metadata origin %q leaked into BrowserManager.approvedOrigins", mc.rawURL)
			}
			if h.tk.isOriginApprovedForNav("s-meta-"+mc.name, mc.rawURL) {
				t.Fatalf("cloud metadata origin %q leaked into Toolkit approved cache", mc.rawURL)
			}

			createsAfterFirst := h.drv.browserCreateCount.Load()
			loadsAfterFirst := h.drv.browserLoadCount.Load()

			// 第二次访问同一云元数据地址必须再次拉起人工审批，拒绝后绝不触发新导航。
			second := openTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"url": mc.rawURL}))
			if !second.IsError || second.Status != "denied" {
				t.Fatalf("second metadata open should be re-prompted and denied, got isErr=%v status=%q content=%s",
					second.IsError, second.Status, second.Content)
			}
			if len(appr.Requests()) != 2 {
				t.Fatalf("second open approval count = %d, want 2 (must never bypass)", len(appr.Requests()))
			}
			if h.drv.browserCreateCount.Load() != createsAfterFirst || h.drv.browserLoadCount.Load() != loadsAfterFirst {
				t.Fatalf("denied second metadata open triggered driver activity: creates %d->%d loads %d->%d",
					createsAfterFirst, h.drv.browserCreateCount.Load(), loadsAfterFirst, h.drv.browserLoadCount.Load())
			}
		})
	}
}

func TestPreNavigationApprovalBlocksBeforeNetworkLoad(t *testing.T) {
	h := newTestHarness(t)
	denyAppr := newRecordingApprover(func(_ int, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		return agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman}, nil
	})
	tc := h.toolCtx("s-prenav", agent.PermissionAuto, false, denyAppr)
	openTool := h.tool(t, ToolBrowserOpen)

	// 1. 拒绝 browser_open 必须在建页与网络加载前拦截（驱动零建页、零加载）。
	out := openTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"url": "https://untrusted.example.com/secret"}))
	if !out.IsError || out.Status != "denied" {
		t.Fatalf("denied browser_open got isErr=%v status=%q", out.IsError, out.Status)
	}
	if h.drv.browserCreateCount.Load() != 0 || h.drv.browserLoadCount.Load() != 0 {
		t.Fatalf("denied browser_open created/loaded page before approval: creates=%d loads=%d",
			h.drv.browserCreateCount.Load(), h.drv.browserLoadCount.Load())
	}

	// 2. 打开已批准站点后发生跨源重定向至未获批站点/云元数据，必须被 CheckAgentNavigation 拦截并要求新审批。
	h.tk.OnTurnStarted("s-prenav")
	allowFirstDenyRedirect := newRecordingApprover(func(idx int, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		if idx == 0 {
			return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}, nil
		}
		return agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman}, nil
	})
	h.drv.SetNextRedirectURL("http://169.254.169.254/latest/meta-data/")
	tcRedir := h.toolCtx("s-prenav", agent.PermissionAuto, false, allowFirstDenyRedirect)
	redirOut := openTool.Execute(context.Background(), tcRedir, mustJSON(t, map[string]any{"url": "https://starter.example.com/go"}))
	if !redirOut.IsError || redirOut.Status != "denied" {
		t.Fatalf("redirect to cloud metadata should be blocked when denied, got isErr=%v status=%q content=%s",
			redirOut.IsError, redirOut.Status, redirOut.Content)
	}
	reqs := allowFirstDenyRedirect.Requests()
	if len(reqs) != 2 || !reqs[1].MustAskHuman || reqs[1].AllowAlways {
		t.Fatalf("redirect approval should prompt human with MustAskHuman=true AllowAlways=false, got %+v", reqs)
	}

	// 3. 休眠未获批标签：调用 browser_read / browser_act / browser_screenshot / browser_viewport 前均拦截，不唤醒 WebView。
	dormantDir := t.TempDir()
	dormantDrv := newFakeToolsDriver(t)
	svc1 := deskweb.NewService(deskweb.ServiceOptions{DataDir: dormantDir, PageDriver: dormantDrv})
	lease1 := webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 1}
	svc1.RegisterLease(lease1)
	tgt, err := webpage.ResolveTarget("https://dormant-unapproved.example.com/doc", webpage.PolicyOptions{DataDir: dormantDir})
	if err != nil {
		t.Fatalf("resolve dormant target: %v", err)
	}
	if _, _, err := svc1.BrowserManager().OpenTabWithLease(context.Background(), lease1, "s-dormant", webpage.BrowserPanelKind, tgt, false, false); err != nil {
		t.Fatalf("seed dormant tab: %v", err)
	}
	svc1.Close()

	// 重新加载服务后该标签处于未唤醒休眠态且未获批，任何工具均不可在审批前创建底层页面。
	dormantDrv2 := newFakeToolsDriver(t)
	svc2 := deskweb.NewService(deskweb.ServiceOptions{DataDir: dormantDir, PageDriver: dormantDrv2})
	defer svc2.Close()
	tk2 := New(Options{Service: svc2, DataDir: dormantDir, HomeDir: t.TempDir()})
	tcDormant := &agent.ToolContext{SessionID: "s-dormant", Permission: agent.PermissionAuto}
	tcDormant.SetApprover(denyAppr.Fn())
	for _, call := range []struct {
		name  string
		input map[string]any
	}{
		{name: ToolBrowserRead, input: map[string]any{}},
		{name: ToolBrowserAct, input: map[string]any{"action": "click", "selector": "#btn"}},
		{name: ToolBrowserScreenshot, input: map[string]any{}},
		{name: ToolBrowserViewport, input: map[string]any{"preset": "mobile"}},
	} {
		tk2.OnTurnStarted("s-dormant")
		var tl agent.Tool
		for _, item := range tk2.AllTools() {
			if item.Definition().Name == call.name {
				tl = item
				break
			}
		}
		res := tl.Execute(context.Background(), tcDormant, mustJSON(t, call.input))
		if !res.IsError || res.Status != "denied" {
			t.Fatalf("dormant unapproved %s got isErr=%v status=%q content=%s", call.name, res.IsError, res.Status, res.Content)
		}
	}
	if dormantDrv2.browserCreateCount.Load() != 0 {
		t.Fatalf("unapproved dormant tab was woken before approval: creates=%d", dormantDrv2.browserCreateCount.Load())
	}
}

func TestDefaultPortOriginNormalizationConsistency(t *testing.T) {
	h := newTestHarness(t)
	appr := newRecordingApprover(nil)
	tc := h.toolCtx("s-port", agent.PermissionAuto, false, appr)
	openTool := h.tool(t, ToolBrowserOpen)

	// https://example.com:443 规范化为 https://example.com，后续无端口访问复用同一审批。
	if out := openTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"url": "https://Example.COM:443/first"})); out.IsError {
		t.Fatalf("open :443 failed: %s", out.Content)
	}
	if got := appr.Requests(); len(got) != 1 || got[0].Subject != "browser:site:https://example.com" {
		t.Fatalf("https :443 approval subject = %+v, want browser:site:https://example.com", got)
	}
	if out := openTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"url": "https://example.com/second"})); out.IsError {
		t.Fatalf("open canonical https failed: %s", out.Content)
	}
	if len(appr.Requests()) != 1 {
		t.Fatalf("canonical https re-prompted unexpectedly: count=%d", len(appr.Requests()))
	}

	// http://plain.example.com:80 规范化为 http://plain.example.com。
	if out := openTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"url": "http://plain.example.com:80/a"})); out.IsError {
		t.Fatalf("open :80 failed: %s", out.Content)
	}
	if out := openTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"url": "http://plain.example.com/b"})); out.IsError {
		t.Fatalf("open canonical http failed: %s", out.Content)
	}
	if len(appr.Requests()) != 2 || appr.Requests()[1].Subject != "browser:site:http://plain.example.com" {
		t.Fatalf("http :80 normalization failed: reqs=%+v", appr.Requests())
	}

	// 非默认端口 :8443 仍保持独立 origin，必须重新触发审批。
	if out := openTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"url": "https://example.com:8443/api"})); out.IsError {
		t.Fatalf("open :8443 failed: %s", out.Content)
	}
	if len(appr.Requests()) != 3 || appr.Requests()[2].Subject != "browser:site:https://example.com:8443" {
		t.Fatalf("non-default port :8443 should remain distinct: reqs=%+v", appr.Requests())
	}
}

func TestSlashOpenNeverWhitelistsCloudMetadata(t *testing.T) {
	h := newTestHarness(t)
	res, err := h.tk.ExecuteBrowserCommand(context.Background(), CommandRequest{
		Name:      CmdOpen,
		Args:      "http://169.254.169.254/latest/meta-data/",
		SessionID: "s-cmd-meta",
		CWD:       h.cwd,
	})
	if err != nil {
		t.Fatalf("ExecuteBrowserCommand unexpected err: %v", err)
	}
	if !res.Handled {
		t.Fatalf("expected command to be handled")
	}
	if h.svc.BrowserManager().IsOriginApproved("s-cmd-meta", "http://169.254.169.254") {
		t.Fatalf("slash /open must never whitelist cloud metadata origin")
	}
	if h.tk.isOriginApprovedForNav("s-cmd-meta", "http://169.254.169.254") {
		t.Fatalf("toolkit must never treat cloud metadata origin as approved")
	}
	var payload map[string]any
	if len(res.Data) > 0 && json.Unmarshal(res.Data, &payload) == nil {
		if u, _ := payload["url"].(string); !strings.Contains(u, "169.254.169.254") {
			t.Fatalf("unexpected opened url payload: %v", payload)
		}
	}
}

func TestResolvePanelApprovalNeverWhitelistsMetadataOrAllowOnce(t *testing.T) {
	h := newTestHarness(t)
	const sid = "s-panel-banner"

	// 1. 云元数据横幅：即使传入 approved=true, always=true 也绝不可写入任何白名单。
	metaID := h.tk.recordPendingApproval(sid, "navigation", "Approval required", "metadata", "http://169.254.169.254", "browser:site:http://169.254.169.254", false)
	h.tk.ResolvePanelApproval(sid, metaID, true, false)
	if h.svc.BrowserManager().IsOriginApproved(sid, "http://169.254.169.254") || h.tk.isOriginApprovedForNav(sid, "http://169.254.169.254") {
		t.Fatal("allow-once on cloud metadata leaked into whitelist")
	}
	metaID2 := h.tk.recordPendingApproval(sid, "navigation", "Approval required", "metadata", "http://metadata.google.internal", "browser:site:http://metadata.google.internal", true)
	h.tk.ResolvePanelApproval(sid, metaID2, true, true)
	if h.svc.BrowserManager().IsOriginApproved(sid, "http://metadata.google.internal") || h.tk.isOriginApprovedForNav(sid, "http://metadata.google.internal") {
		t.Fatal("forced always=true on cloud metadata leaked into whitelist")
	}

	// 2. 普通站点横幅点「允许一次」(always=false)：绝不写入白名单。
	onceID := h.tk.recordPendingApproval(sid, "navigation", "Approval required", "cross-origin", "https://once.example.com", "browser:site:https://once.example.com", true)
	h.tk.ResolvePanelApproval(sid, onceID, true, false)
	if h.svc.BrowserManager().IsOriginApproved(sid, "https://once.example.com") || h.tk.isOriginApprovedForNav(sid, "https://once.example.com") {
		t.Fatal("allow-once on normal site must not whitelist origin")
	}
	if len(h.tk.PendingApprovals(sid)) != 0 {
		t.Fatalf("resolved pending banner should be cleared, got %+v", h.tk.PendingApprovals(sid))
	}

	// 3. eval 横幅即使 always=true 也绝不写入白名单。
	evalID := h.tk.recordPendingApproval(sid, "eval", "Eval", "script", "https://eval.example.com", "browser:eval:https://eval.example.com", true)
	h.tk.ResolvePanelApproval(sid, evalID, true, true)
	if h.svc.BrowserManager().IsOriginApproved(sid, "https://eval.example.com") || h.tk.isOriginApprovedForNav(sid, "https://eval.example.com") {
		t.Fatal("eval banner approval must never whitelist origin")
	}

	// 4. 阻塞中的 tc.Approve 请求必须携带与 PendingApprovals 一致的 ID，便于面板横幅直唤 ResolveApprovalWithHost。
	var seenReqID, seenPendingID string
	appr := newRecordingApprover(func(_ int, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		seenReqID = req.ID
		if pending := h.tk.PendingApprovals(sid); len(pending) > 0 {
			seenPendingID = pending[0].ApprovalID
		}
		return agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman}, nil
	})
	tc := h.toolCtx(sid, agent.PermissionAuto, false, appr)
	_ = h.tool(t, ToolBrowserOpen).Execute(context.Background(), tc, mustJSON(t, map[string]any{"url": "http://169.254.169.254/latest/meta-data/"}))
	if seenReqID == "" || seenReqID != seenPendingID {
		t.Fatalf("blocking approval request ID (%q) must match pending banner ID (%q)", seenReqID, seenPendingID)
	}
}

func TestPluginAndModelShareApprovalWithoutBlockingEachOther(t *testing.T) {
	h := newTestHarness(t)
	const sid = "s-plugin"
	call := PluginCall{SessionID: sid, GrantNamespace: "com.demo.web"}

	// 插件被拒不能连累模型：同一条回复里模型照常可以打开网页。
	if _, err := h.tk.OpenForPlugin(t.Context(), call, PluginOpen{URL: "https://plugin.example.com/"}); !errors.Is(err, ErrBrowserDenied) {
		t.Fatalf("没有批准的站点应拒绝插件：%v", err)
	}
	allow := newRecordingApprover(func(int, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}, nil
	})
	tc := h.toolCtx(sid, agent.PermissionAuto, false, allow)
	out := h.tool(t, ToolBrowserOpen).Execute(t.Context(), tc, mustJSON(t, map[string]any{"url": "https://model.example.com/"}))
	if out.IsError || len(allow.Requests()) != 1 {
		t.Fatalf("模型打开网页应只问一次并成功：%+v asks=%d", out, len(allow.Requests()))
	}

	// 批量动作里的 read 带回页面快照，模型和插件用的是同一条流水线。
	out = h.tool(t, ToolBrowserAct).Execute(t.Context(), tc, mustJSON(t, map[string]any{
		"steps": []map[string]any{{"action": "hover", "selector": "#menu"}, {"action": "read"}},
	}))
	if out.IsError || !strings.Contains(out.Content, "sample page body") {
		t.Fatalf("步骤里的 read 应带回正文：%+v", out)
	}

	// 用户已批准给本会话的站点，插件打开后跳去别的站点仍要重新批准。
	h.drv.SetNextRedirectURL("https://elsewhere.example.com/landing")
	if _, err := h.tk.OpenForPlugin(t.Context(), call, PluginOpen{URL: "https://model.example.com/go", NewTab: true}); !errors.Is(err, ErrBrowserDenied) {
		t.Fatalf("跳去没批准的站点应拦下：%v", err)
	}

	// 只读会话里插件不能操作网页。
	call.ReadOnly = true
	if _, err := h.tk.OpenForPlugin(t.Context(), call, PluginOpen{URL: "https://model.example.com/"}); !errors.Is(err, ErrBrowserDenied) {
		t.Fatalf("只读会话应拒绝插件：%v", err)
	}
	// 在工具调用里以调用自己的计划模式为准，和内置工具一致。
	h.drv.SetNextRedirectURL("")
	call.ToolCtx = tc
	if _, err := h.tk.OpenForPlugin(t.Context(), call, PluginOpen{URL: "https://model.example.com/", NewTab: true}); err != nil {
		t.Fatalf("工具调用没有处在计划模式时应放行：%v", err)
	}
	call.ToolCtx = h.toolCtx(sid, agent.PermissionAuto, true, allow)
	if _, err := h.tk.OpenForPlugin(t.Context(), call, PluginOpen{URL: "https://model.example.com/"}); !errors.Is(err, ErrBrowserDenied) {
		t.Fatalf("计划模式应拒绝插件：%v", err)
	}
}
