// ssh_ui_test.go 使用 ui.NewTester 对 plume.ssh 三栏运维台、审批卡改命令、离页角标/通知、工具会话隔离与脱敏上送进行回归验证。
package ssh

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
	"plume/internal/ui/tokens/theme"
)

func TestSSHRailPageApprovalNotificationIsolationAndRedaction(t *testing.T) {
	app := &state.App{
		DataDir: t.TempDir(),
		Views:   map[string]*state.SessionView{},
	}
	app.Overlays.ActivePluginRailPage = domain.RailPageID
	plug := New(app, nil)
	if err := plug.Activate(nil); err != nil {
		t.Fatalf("Activate 失败: %v", err)
	}
	defer func() { _ = plug.Deactivate(context.Background()) }()

	// 1. 加密主机库写入一台测试主机，验证三栏渲染不回显密码。
	host, err := plug.Store().Upsert(domain.HostInput{
		Name: "prod-api-01", Group: "生产", Address: "10.20.0.5", Port: 22, User: "ops", Password: "ultra-secret-ssh-pass",
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = plug.Store().TrustHostKey("10.20.0.5:22", "ssh-ed25519", "SHA256:testfp123456")

	// 2. 验证独立运维助手会话不进入主侧栏列表，且 AllowToolForSession 严格仅对该会话放行 ssh_*。
	assistSID := plug.EnsureAssistantSession()
	if assistSID == "" {
		t.Fatal("EnsureAssistantSession 未返回会话 ID")
	}
	var assistSumFound bool
	for _, s := range app.Sessions {
		if s.ID == assistSID {
			assistSumFound = true
			if !sessions.IsHiddenSubsession(s) {
				t.Fatalf("SSH 运维助手会话不得进入主侧栏列表: %+v", s)
			}
		}
	}
	if !assistSumFound {
		t.Fatal("运维助手会话应注册在内存 Sessions 列表供 childchat 读取")
	}
	if !plug.AllowToolForSession(assistSID, domain.ToolNameRun) || !plug.AllowToolForSession(assistSID, domain.ToolNameSessions) {
		t.Fatal("运维助手会话应放行 ssh_sessions 与 ssh_run")
	}
	if plug.AllowToolForSession("normal-main-session", domain.ToolNameRun) || plug.AllowToolForSession("normal-main-session", domain.ToolNameSessions) {
		t.Fatal("普通主会话必须禁止使用 ssh_sessions 与 ssh_run")
	}
	if !plug.AllowToolForSession("normal-main-session", "read") {
		t.Fatal("不应拦截非 SSH 工具")
	}

	// 3. 模拟一条待批 ssh_run，验证：
	// - 活动栏红点 BadgeCount == 1
	// - 离页时 NotificationItems 为 Unread=true
	// - 回到 SSH 页在右栏输入框上方渲染强制审批卡并支持修改命令后批准
	decCh := make(chan domain.ApprovalDecision, 1)
	go func() {
		dec, _ := plug.Gate().Request(context.Background(), domain.ApprovalRequest{
			ID:              "apr-ui-1",
			SessionID:       assistSID,
			TargetSessionID: "ssh-live-1",
			HostID:          host.ID,
			HostName:        host.Name,
			User:            host.User,
			Addr:            "10.20.0.5:22",
			Fingerprint:     "SHA256:testfp123456",
			Command:         "systemctl restart nginx",
		})
		decCh <- dec
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && plug.Gate().PendingCount() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if plug.Gate().PendingCount() != 1 {
		t.Fatal("等待审批单入队超时")
	}

	app.Overlays.ActivePluginRailPage = "" // 模拟离开 SSH 页
	pages := plug.RailPages(locales.In("zh-Hans"))
	if len(pages) != 1 || pages[0].BadgeCount != 1 {
		t.Fatalf("待批 ssh_run 应显示活动栏红点角标 1，got=%+v", pages)
	}
	notifs := plug.NotificationItems(theme.Compute(false, theme.AccentBlue, 0.6), locales.In("zh-Hans"))
	if len(notifs) != 1 || !notifs[0].Unread {
		t.Fatalf("离页等批应在通知菜单产出未读项，got=%+v", notifs)
	}

	// 回到 SSH 页进行三栏无头渲染（浅色 + 深色过渡）。
	app.Overlays.ActivePluginRailPage = domain.RailPageID
	for _, mix := range []float32{0, 1} {
		pal := theme.Compute(mix > 0.5, theme.AccentBlue, 0.6)
		pal.DarkMix = mix
		pal.Reduced = true
		tester := ui.NewTester(func(c *ui.Context) {
			plug.BuildRailPage(c, pal, locales.In("zh-Hans"), domain.RailPageID, 1280, 760)
		}, 1280, 760)
		tester.SetLocale("zh-Hans")
		tester.Frame()
		tester.Frame()
		if !tester.HasText("prod-api-01") || !tester.HasText("远程命令强制审批") {
			t.Fatalf("三栏页缺少主机或强制审批卡文案: %v", tester.Texts())
		}
		if tester.HasText("ultra-secret-ssh-pass") {
			t.Fatal("界面渲染绝不允许回显主机明文密码")
		}
	}

	// 修改审批卡草稿命令并点击批准。
	plug.approvalDrafts["apr-ui-1"] = "systemctl status nginx"
	pal := theme.Compute(false, theme.AccentBlue, 0.6)
	pal.Reduced = true
	tester := ui.NewTester(func(c *ui.Context) {
		plug.BuildRailPage(c, pal, locales.In("zh-Hans"), domain.RailPageID, 1280, 760)
	}, 1280, 760)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	if err := tester.Click("批准执行"); err != nil {
		t.Fatalf("点击审批卡「批准执行」失败: %v", err)
	}
	tester.Frame()
	select {
	case dec := <-decCh:
		if !dec.Approved || dec.EditedCommand != "systemctl status nginx" {
			t.Fatalf("审批回执应携带修改后的命令，got=%+v", dec)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待审批回执超时")
	}

	// 4. 验证「问 AI」经 redact.Text 严格脱敏。
	sanitized := plug.AskAIFromActiveTerminal(nil, "ERROR Authorization: Bearer sk-ant-1234567890abcdef1234567890 password=mysecretpass")
	if strings.Contains(sanitized, "sk-ant-1234567890") || strings.Contains(sanitized, "mysecretpass") {
		t.Fatalf("AskAIFromActiveTerminal 未完成敏感凭据脱敏: %q", sanitized)
	}

	// 5. 验证导入预览弹窗（含公式行禁用勾选）与批量命令二次核验弹窗渲染，以及离页保活连接不断线。
	plug.tabs = append(plug.tabs, &sshTab{SessionID: "ssh-keep-1", HostID: host.ID, Name: host.Name, User: host.User, Addr: "10.20.0.5:22"})
	plug.activeTabID = "ssh-keep-1"
	app.Overlays.ActivePluginRailPage = "" // 离开 SSH 页
	plug.syncMetricsActive()
	if plug.ActiveTabCount() != 1 {
		t.Fatalf("离开 SSH 页后必须保持底层会话不断线，got=%d", plug.ActiveTabCount())
	}
	app.Overlays.ActivePluginRailPage = domain.RailPageID

	plug.SetTestImportPreview(domain.ImportPreview{
		FormulaCount: 1,
		Rows: []domain.ImportRow{
			{RowNum: 2, Name: "bad-formula", Address: "10.0.0.8", Port: 22, User: "ops", HasFormula: true, Selectable: false, Reason: "含公式单元格，已禁用勾选"},
		},
	})
	testerImp := ui.NewTester(func(c *ui.Context) {
		plug.BuildRailPage(c, pal, locales.In("zh-Hans"), domain.RailPageID, 1280, 760)
	}, 1280, 760)
	testerImp.SetLocale("zh-Hans")
	testerImp.Frame()
	if !testerImp.HasText("含公式单元格行已强制禁用勾选") {
		t.Fatalf("导入预览弹窗应渲染公式禁用警告，got=%v", testerImp.Texts())
	}
	plug.importModal = nil

	// 批量执行二次确认弹窗渲染验证。
	plug.openBatchModal()
	plug.batchModal.SelectedHostIDs[host.ID] = true
	plug.batchModal.Command = "uptime"
	snap, serr := domain.PrepareBatchSnapshot(plug.Store(), plug.Pool(), []string{host.ID}, "uptime")
	if serr != nil {
		t.Fatalf("PrepareBatchSnapshot 失败: %v", serr)
	}
	plug.batchModal.Snapshot = &snap
	testerBatch := ui.NewTester(func(c *ui.Context) {
		plug.BuildRailPage(c, pal, locales.In("zh-Hans"), domain.RailPageID, 1280, 760)
	}, 1280, 760)
	testerBatch.SetLocale("zh-Hans")
	testerBatch.Frame()
	if !testerBatch.HasText("SHA256:testfp123456") || !testerBatch.HasText("$ uptime") {
		t.Fatalf("批量二次确认弹窗应展示主机指纹与完整命令，got=%v", testerBatch.Texts())
	}
}
