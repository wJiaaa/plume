package shell

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	domainpr "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/host/capgate"
)

func TestPullRequestsCustomSidebarFullShellE2E(t *testing.T) {
	h := newSplitE2EHarness(t)
	pluginRT := attachContractPluginsForCollabE2E(t, h)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.SidebarOpen = true

	prPageID := "ext:" + domainpr.PluginID + ":" + domainpr.RailPageID
	h.app.Prefs.SetSidebarTopNav([]string{"home", "extensions", prPageID})
	h.notifyAll()
	h.tester.Resize(1280, 760)
	h.tester.SetLocale("zh-Hans")

	tNow := time.Now().UTC().Format(time.RFC3339)
	tPrev := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)

	// 经宿主 CapNetFetch 注入受控 Mock GitHub API，不访问真实外网。
	pluginRT.CapRouter().RegisterExtra(pluginapi.CapNetFetch, func(
		_ context.Context, capReq capgate.Request,
	) (json.RawMessage, error) {
		var req struct {
			Method  string            `json:"method"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		}
		if err := json.Unmarshal(capReq.Payload, &req); err != nil {
			return nil, err
		}
		reply := func(status int, body string) (json.RawMessage, error) {
			return json.Marshal(map[string]any{
				"status":  status,
				"headers": map[string]string{"Content-Type": "application/json"},
				"body":    body,
			})
		}
		parsed, err := url.Parse(req.URL)
		if err != nil {
			return reply(400, `{"message":"bad url"}`)
		}
		switch {
		case parsed.Path == "/user":
			return reply(200, `{"login":"reviewer","name":"Reviewer"}`)
		case parsed.Path == "/search/issues":
			q := parsed.Query().Get("q")
			switch {
			case strings.Contains(q, "review-requested:@me"):
				return reply(200, `{"items":[{"number":101,"title":"Fix sidebar alignment","state":"open","html_url":"https://github.com/acme/core/pull/101","repository_url":"https://api.github.com/repos/acme/core","updated_at":"`+tNow+`","user":{"login":"alice"}}]}`)
			case strings.Contains(q, "author:@me") && !strings.Contains(q, "-author:@me"):
				return reply(200, `{"items":[{"number":102,"title":"Add PR sidebar","state":"open","html_url":"https://github.com/acme/ui/pull/102","repository_url":"https://api.github.com/repos/acme/ui","updated_at":"`+tPrev+`","user":{"login":"reviewer"}}]}`)
			default:
				return reply(200, `{"items":[]}`)
			}
		case parsed.Path == "/repos/acme/core/pulls/101":
			if strings.Contains(req.Headers["Accept"], ".diff") {
				return reply(200, "diff --git a/sidebar.go b/sidebar.go\n--- a/sidebar.go\n+++ b/sidebar.go\n@@ -1,1 +1,1 @@\n-old\n+new\n")
			}
			return reply(200, `{"number":101,"title":"Fix sidebar alignment","body":"Alignment fix details.","state":"open","html_url":"https://github.com/acme/core/pull/101","updated_at":"`+tNow+`","additions":1,"deletions":1,"changed_files":1,"user":{"login":"alice"},"head":{"ref":"fix/sidebar","sha":"sha101"},"base":{"ref":"main"}}`)
		case parsed.Path == "/repos/acme/ui/pulls/102":
			if strings.Contains(req.Headers["Accept"], ".diff") {
				return reply(200, "diff --git a/pr_bar.go b/pr_bar.go\n--- a/pr_bar.go\n+++ b/pr_bar.go\n@@ -1,1 +1,1 @@\n-before\n+after\n")
			}
			return reply(200, `{"number":102,"title":"Add PR sidebar","body":"PR sidebar details.","state":"open","html_url":"https://github.com/acme/ui/pull/102","updated_at":"`+tPrev+`","additions":1,"deletions":1,"changed_files":1,"user":{"login":"reviewer"},"head":{"ref":"feat/pr-sidebar","sha":"sha102"},"base":{"ref":"main"}}`)
		case strings.HasSuffix(parsed.Path, "/check-runs"):
			return reply(200, `{"check_runs":[{"name":"ci","status":"completed","conclusion":"success"}]}`)
		case strings.HasSuffix(parsed.Path, "/comments"), strings.HasSuffix(parsed.Path, "/files"):
			return reply(200, `[]`)
		default:
			return reply(404, `{"message":"not found"}`)
		}
	})

	now := time.Now().UnixMilli()
	s1 := seedTestSession(t, h, "日常聊天记录", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "你好"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "收到"}}, StopReason: llm.StopDone, Timestamp: now - 1000},
	})
	h.app.sessions.OpenSession(s1.ID)
	h.applyUntil("加载测试会话", func() bool {
		v := h.app.Views[s1.ID]
		return v != nil && !v.Loading
	})
	h.settle()

	m := locales.In("zh-Hans")
	if _, okNewChat := h.tester.Find(m.MenuNewChat()); !okNewChat {
		t.Fatalf("默认主页应渲染「新对话」胶囊，texts=%v", h.tester.Texts())
	}

	// 1. 点击顶部横向导航胶囊「拉取请求」切入纯契约 diff_workspace 独立页（未配置账号态）。
	if err := h.tester.Click("拉取请求"); err != nil {
		t.Fatalf("点击顶部导航「拉取请求」失败: %v", err)
	}
	h.applyUntil("切入拉取请求独立页并呈现空态提示", func() bool {
		h.tester.Frame()
		return h.app.MainWindow().ActivePluginRailPage == prPageID &&
			h.tester.HasText("尚未连接代码托管账号")
	})
	if !h.tester.HasText(m.SettingsTitle()) {
		t.Fatalf("切入拉取请求页应保留底部「设置」栏，texts=%v", h.tester.Texts())
	}

	// 2. 通过 pr.accounts.save RPC 保存 Mock 托管账号，点击工作台刷新按钮拉取 PR 列表并切换两条 PR 详情。
	saveArgs, err := json.Marshal(map[string]any{
		"platform": "github",
		"baseUrl":  "https://github.com",
		"label":    "公司 GitHub",
		"token":    "ghp_e2eMockToken1234567890",
	})
	if err != nil {
		t.Fatalf("序列化保存托管账号参数失败: %v", err)
	}
	var prGen string
	var prSeq uint64
	h.applyUntil("等待 PR 独立页完成原生挂载并取得代际与序号", func() bool {
		h.tester.Frame()
		pid, gen, seq, _, ok := h.app.pluginUIMgr.ActiveSurfaceIdentity(prPageID)
		if !ok || pid != domainpr.PluginID || gen == "" || seq == 0 {
			return false
		}
		prGen, prSeq = gen, seq
		return true
	})
	saveCtx, saveCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer saveCancel()
	if _, err := pluginRT.InvokeUIRPC(saveCtx, domainpr.PluginID, prGen, prSeq, pluginapi.UIRPCRequest{
		SurfaceID: prPageID,
		Method:    "pr.accounts.save",
		Args:      saveArgs,
	}); err != nil {
		t.Fatalf("调用 pr.accounts.save 保存 mock 托管账号失败: %v", err)
	}
	// 保存托管账号后 pr.accounts.changed 自动驱动 PR 侧栏与列表刷新，等待条目出现。
	h.applyUntil("加载 PR 列表项", func() bool {
		h.tester.Frame()
		return h.tester.HasText("Fix sidebar alignment") && h.tester.HasText("Add PR sidebar")
	})

	// 点击第一条 PR，主舞台加载其详情正文。
	if err := h.tester.Click("Fix sidebar alignment"); err != nil {
		t.Fatalf("点击第一条 PR 失败: %v", err)
	}
	h.applyUntil("加载第一条 PR 详情", func() bool {
		h.tester.Frame()
		return h.tester.HasText("Alignment fix details.")
	})

	// 点击第二条 PR，主舞台切换到对应详情。
	if err := h.tester.Click("Add PR sidebar"); err != nil {
		t.Fatalf("点击第二条 PR 失败: %v", err)
	}
	h.applyUntil("加载第二条 PR 详情", func() bool {
		h.tester.Frame()
		return h.tester.HasText("PR sidebar details.")
	})

	// 3. 点击顶部「主页」返回默认会话侧栏与主聊天区。
	if err := h.tester.Click("主页"); err != nil {
		t.Fatalf("点击「主页」返回失败: %v", err)
	}
	h.settle()
	if h.app.MainWindow().ActivePluginRailPage != "" || !h.tester.HasText(m.MenuNewChat()) || !h.tester.HasText("日常聊天记录") {
		t.Fatalf("切回主页后应完整恢复默认会话侧栏，page=%q texts=%v", h.app.MainWindow().ActivePluginRailPage, h.tester.Texts())
	}
}
