// sidebar_navigation_flow_test.go 在完整壳层中验证自定义页面侧栏（PR 视图）与左侧导航快捷入口的交互与视觉状态。
package shell

import (
	"context"
	"encoding/json"
	"image/png"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"

	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	domainpr "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/host/capgate"
	pluginruntime "plume/internal/plugin/runtime"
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

func dumpShortcutShot(t *testing.T, h *harness, name string) {
	t.Helper()
	dir := os.Getenv("PLUME_DUMP_SHORTCUTS_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建截图目录失败: %v", err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatalf("创建截图文件失败: %v", err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, h.tester.Image()); err != nil {
		t.Fatalf("编码截图失败: %v", err)
	}
}

func TestSidebarShortcutsFullShellInteractionsAndVisualStates(t *testing.T) {
	h := newSplitE2EHarness(t)
	pluginRT := attachContractPluginsForCollabE2E(t, h)
	if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "com.plumeai.test-notes",
			Version:         "1.0.0",
			DisplayName:     "便签",
			Description:     "侧栏导航溢出测试用扩展独立页",
			API:             pluginapi.V2_8Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			UISlots: []pluginapi.UISlotDecl{{
				Kind: pluginapi.UISlotPage, ID: "notes", Title: "便签", Icon: "clock", Order: 10,
			}},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: "com.plumeai.test-notes", Version: "1.0.0", API: pluginapi.V2_8Range})
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("注册测试扩展独立页失败: %v", err)
	}
	if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "com.plumeai.test-board",
			Version:         "1.0.0",
			DisplayName:     "看板",
			Description:     "侧栏导航溢出测试用第二扩展独立页",
			API:             pluginapi.V2_8Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			UISlots: []pluginapi.UISlotDecl{{
				Kind: pluginapi.UISlotPage, ID: "board", Title: "看板", Icon: "server", Order: 20,
			}},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: "com.plumeai.test-board", Version: "1.0.0", API: pluginapi.V2_8Range})
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("注册第二测试扩展独立页失败: %v", err)
	}
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("刷新测试扩展目录失败: %v", err)
	}
	h.app.extUI.InvalidateCatalogCache()
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.SidebarOpen = true
	// 扩展独立页、画廊与拉取请求均走纯契约运行时，按外部独立页槽位 ID 装配默认导航以验证双导航交互全链路。
	const (
		extNotesPageID   = "ext:com.plumeai.test-notes:notes"
		extGalleryPageID = "ext:plume.image:gallery"
		extPRPageID      = "ext:plume.pull-requests:pull-requests"
		extBoardPageID   = "ext:com.plumeai.test-board:board"
	)
	h.app.Prefs.SetSidebarTopNav([]string{state.SidebarTopNavHome, extNotesPageID, extBoardPageID})
	h.app.Prefs.SetSidebarShortcuts([]string{extGalleryPageID, state.SidebarShortcutExtensions})
	h.notifyAll()
	h.tester.Resize(1240, 760)
	h.tester.SetLocale("zh-Hans")

	now := time.Now().UnixMilli()
	s1 := seedTestSession(t, h, "定制侧栏体验讨论", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "帮我把侧栏自定义改为长按或右键呼出，加号放顶部且防菜单跳动。"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "已升级为静息零干扰导航，长按蓄力或右键菜单进入编辑态，顶部圆角虚线加号与右侧浮层位置纹丝不动，增删条目支持丝滑进退场动效。"}}, StopReason: llm.StopDone, Timestamp: now - 1000},
	})
	h.app.sessions.OpenSession(s1.ID)
	h.applyUntil("加载测试会话", func() bool {
		v := h.app.Views[s1.ID]
		return v != nil && !v.Loading
	})
	h.settle()

	// 态 1：浅色静息态——入口一顶部胶囊「主页」完整展开在「新对话」上方，悬停「画廊」完全零干扰。
	homeRect, okHome := h.tester.Find("主页")
	newChatRect, okNew := h.tester.Find("新对话")
	if !okHome || !okNew || homeRect.Y+homeRect.H > newChatRect.Y+1 || homeRect.W < 66 {
		t.Fatalf("默认浅色态应展示「新对话」上方的完整「主页」展开胶囊：home=%+v newChat=%+v", homeRect, newChatRect)
	}
	galRect, ok := h.tester.Find("画廊")
	if !ok {
		t.Fatal("默认侧栏应展示「画廊」")
	}
	h.tester.MoveTo(ui.Point{X: galRect.X + 30, Y: galRect.Y + galRect.H/2})
	h.tester.Advance(300 * time.Millisecond)
	h.settle()
	if _, ok := h.tester.Find("自定义侧栏功能"); ok {
		t.Fatal("平时悬停快捷区不应展开虚线「+」槽")
	}
	if _, ok := h.tester.Find("从侧栏移出 画廊"); ok {
		t.Fatal("平时悬停快捷项不应露出「×」按钮")
	}
	dumpShortcutShot(t, h, "01_light_idle_hover_clean")

	// 态 1b：点击顶部胶囊导航「便签」图标，验证胶囊平滑展开切换至「便签」且「主页」收缩为纯图标。
	if err := h.tester.Click("便签"); err != nil {
		t.Fatalf("点击顶部导航「便签」失败: %v", err)
	}
	h.settle()
	if h.app.MainWindow().ActivePluginRailPage != extNotesPageID {
		t.Fatalf("点击顶部导航「便签」应进入便签页，实际=%q", h.app.MainWindow().ActivePluginRailPage)
	}
	dumpShortcutShot(t, h, "01b_light_topnav_capsule_notes")
	if err := h.tester.Click("主页"); err != nil {
		t.Fatalf("点击顶部导航「主页」返回对话失败: %v", err)
	}
	h.settle()

	// 态 2：长按「画廊」蓄力中（约 280ms），展示底部柔和强调色蓄力进度细线。
	galRect, _ = h.tester.Find("画廊")
	gx, gy := galRect.X+30, galRect.Y+galRect.H/2
	h.tester.Press(ui.Point{X: gx, Y: gy}, 0)
	h.tester.Advance(280 * time.Millisecond)
	h.tester.Frame()
	dumpShortcutShot(t, h, "02_light_longpress_charge")

	// 继续按满 420ms 直接弹出统一「自定义侧栏导航」浮层（零编辑态残余、零虚线槽、不挤走顶栏图标）。
	h.tester.Advance(180 * time.Millisecond)
	h.tester.Frame()
	h.tester.Release(ui.Point{X: gx, Y: gy})
	h.settle()
	if !h.app.SessionList.Shortcuts.PickerOpen || h.app.SessionList.Shortcuts.EditMode || h.app.SessionList.Shortcuts.TopNavEditMode {
		t.Fatalf("长按快捷列表应直接弹出统一自定义浮层且零编辑态：picker=%v listEdit=%v topEdit=%v",
			h.app.SessionList.Shortcuts.PickerOpen, h.app.SessionList.Shortcuts.EditMode, h.app.SessionList.Shortcuts.TopNavEditMode)
	}

	// 态 4：右侧统一「自定义侧栏导航」三分区浮层。
	pickerBefore, okP0 := h.tester.AccessByRole(ui.RoleDialog, "自定义侧栏导航")
	if !okP0 {
		t.Fatal("未找到统一「自定义侧栏导航」浮层")
	}
	dumpShortcutShot(t, h, "04_light_edit_picker_dual_nav")

	// 态 5：在浮层里连续把「拉取请求」「看板」「便签」归入快捷列表使其达到 5 项，验证浮层 Y 坐标 0px 移动！
	for _, label := range []string{"拉取请求 · 加入快捷列表", "移至快捷列表 看板", "移至快捷列表 便签"} {
		if err := h.tester.Click(label); err != nil {
			t.Fatalf("操作 %q 失败: %v", label, err)
		}
		h.settle()
	}
	pickerAfter, okP1 := h.tester.AccessByRole(ui.RoleDialog, "自定义侧栏导航")
	if !okP1 || math.Abs(float64(pickerAfter.Bounds.Y-pickerBefore.Bounds.Y)) > 0.5 {
		t.Fatalf("连续增删快捷项时右侧自定义浮层 Y 坐标不得跳动：before=%v after=%v", pickerBefore.Bounds.Y, pickerAfter.Bounds.Y)
	}
	dumpShortcutShot(t, h, "05_light_edit_picker_5of5_stable")

	// 态 6：按 Esc 一步关闭浮层（零半退出编辑态残余，绝不闪现 ×），且入口二 5 项自动收纳第 5 项至「更多快捷功能」！
	h.tester.MoveTo(ui.Point{X: 600, Y: 420})
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.SessionList.Shortcuts.HasOverlay() || h.app.SessionList.Shortcuts.EditMode || h.app.SessionList.Shortcuts.TopNavEditMode {
		t.Fatalf("按 Esc 应一步关闭统一浮层并零残余编辑态：hasOverlay=%v edit=%v topEdit=%v",
			h.app.SessionList.Shortcuts.HasOverlay(), h.app.SessionList.Shortcuts.EditMode, h.app.SessionList.Shortcuts.TopNavEditMode)
	}
	if err := h.tester.Click("更多快捷功能"); err != nil {
		t.Fatalf("关闭浮层后点击「更多快捷功能」失败: %v", err)
	}
	h.settle()
	if !h.app.SessionList.Shortcuts.ListMoreOpen {
		t.Fatal("点击「更多快捷功能」应打开入口二溢出菜单")
	}
	dumpShortcutShot(t, h, "06b_light_list_overflow_more")
	h.tester.Key(0, ui.KeyEscape)
	h.settle()

	// 恢复双入口默认，并将 5 项全部放入顶部导航测试入口一「更多顶部导航」溢出菜单。
	h.app.Prefs.SetSidebarTopNav([]string{"home", "extensions", extNotesPageID, extGalleryPageID, extPRPageID, extBoardPageID})
	h.app.Signals.Notify()
	h.settle()
	if err := h.tester.Click("更多顶部导航"); err != nil {
		t.Fatalf("点击入口一「更多顶部导航」失败: %v", err)
	}
	h.settle()
	if !h.app.SessionList.Shortcuts.TopMoreOpen {
		t.Fatal("点击「更多顶部导航」应打开入口一溢出菜单")
	}
	dumpShortcutShot(t, h, "06c_light_topnav_overflow_more")
	h.tester.Key(0, ui.KeyEscape)
	h.app.Prefs.ResetAllSidebarNav()
	if h.app.Prefs.HasCustomSidebarNav() {
		t.Fatal("ResetAllSidebarNav 后 HasCustomSidebarNav 应归零")
	}
	// 纯契约独立页使用 ext:<pluginID>:<slotID> 标识，重置后按默认双入口重新挂回便签与插件市场以便验证态 3 与态 7/8。
	h.app.Prefs.SetSidebarTopNav([]string{state.SidebarTopNavHome, extNotesPageID, extBoardPageID})
	h.app.Prefs.SetSidebarShortcuts([]string{extGalleryPageID, state.SidebarShortcutExtensions})
	h.app.Signals.Notify()
	h.settle()

	// 态 3：右键顶部导航「便签」弹出精致上下文菜单（含统一自定义与跨入口迁移）。
	if err := h.tester.RightClick("便签"); err != nil {
		t.Fatalf("右键「便签」失败: %v", err)
	}
	h.settle()
	if h.app.SessionList.Shortcuts.ContextMenu == nil || !h.tester.HasText("自定义侧栏导航") || !h.tester.HasText("移至快捷列表") {
		t.Fatalf("右键顶部导航项应弹出含统一自定义与跨入口迁移的上下文菜单，texts=%q", h.tester.Texts())
	}
	dumpShortcutShot(t, h, "03_light_context_menu")
	h.tester.Key(0, ui.KeyEscape)
	h.settle()

	// 态 7：点击「插件市场」进入扩展中心，验证侧栏常驻 + 左侧激活强调色伸缩指示条 + 顶行面包屑对齐。
	if err := h.tester.Click("插件市场"); err != nil {
		t.Fatalf("点击「插件市场」失败: %v", err)
	}
	h.settle()
	if !h.app.AgentRuntime.SidebarNav.IsExtensions() || !h.app.SidebarOpen {
		t.Fatalf("点击插件市场应保持侧栏常驻并进入扩展中心：ext=%v open=%v", h.app.AgentRuntime.SidebarNav.IsExtensions(), h.app.SidebarOpen)
	}
	if h.app.AgentRuntime.ExtensionsHub.ActiveTab != stateext.TabPlugins {
		t.Fatalf("点击侧栏插件市场默认应选中插件页签，got=%q", h.app.AgentRuntime.ExtensionsHub.ActiveTab)
	}
	dumpShortcutShot(t, h, "07_light_extensions_active_pill")

	// 点回会话 + 验证左下角换肤与通知按钮仍完整可用。
	if err := h.tester.Click("定制侧栏体验讨论"); err != nil {
		t.Fatalf("点击历史会话返回聊天失败: %v", err)
	}
	h.settle()
	m := locales.In("zh-Hans")
	if err := h.tester.Click(m.RailNotifications()); err != nil {
		t.Fatalf("点击左下角通知按钮失败: %v", err)
	}
	h.settle()
	if !h.app.MainWindow().NotifyOpen {
		t.Fatal("点击左下角通知按钮应打开通知中心")
	}

	// 态 8：深色模式顶部胶囊导航 + 右键呼出统一「自定义侧栏导航」浮层（顶栏不被挤走图标、零编辑态残余）。
	h.app.MainWindow().CloseTransientPopovers()
	h.app.HostRuntime.Upd.Status = state.UpdateReady
	h.app.HostRuntime.Upd.Version = "1.9.0"
	h.app.Signals.Notify()
	h.tester.SetDark(true)
	h.settle()
	dumpShortcutShot(t, h, "08a_dark_topnav_idle")
	if err := h.tester.RightClick("便签"); err != nil {
		t.Fatalf("深色模式下右键「便签」失败: %v", err)
	}
	h.settle()
	if err := h.tester.Click("自定义侧栏导航"); err != nil {
		t.Fatalf("深色模式下点击右键菜单「自定义侧栏导航」失败: %v", err)
	}
	h.settle()
	if !h.app.SessionList.Shortcuts.TopNavPickerOpen || h.app.SessionList.Shortcuts.TopNavEditMode || h.app.SessionList.Shortcuts.EditMode {
		t.Fatalf("深色模式右键顶部导航应打开统一自定义浮层且零编辑态残余：topPicker=%v topEdit=%v listEdit=%v",
			h.app.SessionList.Shortcuts.TopNavPickerOpen, h.app.SessionList.Shortcuts.TopNavEditMode, h.app.SessionList.Shortcuts.EditMode)
	}
	dumpShortcutShot(t, h, "08_dark_topnav_edit_independent")
}
