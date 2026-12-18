package dialog_test

import (
	"os"
	"path/filepath"
	"testing"

	setdialog "plume/internal/app/settings/dialog"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
)

// clickInSettingsPage 把设置页滚到 label 能点到的位置再点，免得分组顺序一调整就得改滚动距离。
func clickInSettingsPage(t *testing.T, h *settingsHarness, label string) {
	t.Helper()
	for y := float32(0); y <= 3000; y += 120 {
		kit.EnsureScroll(&h.app.Settings.SettingsScroll).ScrollTo(0, y)
		h.settle()
		if err := h.tester.Click(label); err == nil {
			h.settle()
			return
		}
	}
	t.Fatalf("设置页滚到底也点不到 %q", label)
}

// 「以后不再问」：常规页只放摘要；管理弹窗按网站、文件、命令、其他分组显示人话标题，可搜索，
// 「全部撤销」先确认再清空；弹窗开着时 Escape 只关弹窗，不连设置一起关。
func TestAlwaysAllowManageDialog(t *testing.T) {
	h := newSettingsHarness(t)
	h.app.Settings.SettingsOpen = true
	h.app.Settings.SettingsSection = state.SecGeneral
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("取不到家目录")
	}
	for _, g := range []agent.AlwaysAllowGrant{
		{Subject: "browser:site:https://github.com", Plugin: "web.browser"},
		{Subject: "browser:site:http://localhost:3000", Plugin: "web.browser"},
		{Subject: "read:" + filepath.Join(home, "Downloads")},
		{Subject: "write:/tmp/plume-demo/main.go", Plugin: "plume.tools"},
		{Subject: "bash:git status   --short"},
		{Subject: "browser:eval:example.com", Plugin: "web.browser"},
		{Subject: "mcp__github__create_issue", Plugin: "plume.mcp"},
		{Subject: "custom:thing", Plugin: "someone.else"},
	} {
		if err := h.app.RT.Data.AlwaysAllow.Grant(g); err != nil {
			t.Fatal(err)
		}
	}
	h.app.SyncSettingsSignals()
	h.settle()

	if !h.tester.HasText("已记住 8 项授权，遇到这些操作不会再弹出审批。") {
		t.Fatal("常规页摘要应写明已记住的条数")
	}
	if h.tester.HasText("git status --short") || h.tester.HasText("custom:thing") {
		t.Fatal("常规页不应再平铺授权明细")
	}

	clickInSettingsPage(t, h, "管理")
	for _, want := range []string{
		"网站", "文件", "命令", "其他",
		"访问 github.com", "访问 localhost:3000", "http://localhost:3000", " · web.browser",
		"读取 Downloads", "~/Downloads", " · Plume",
		"写入 main.go", "/tmp/plume-demo/main.go", " · 内置工具",
		"git status --short",
		"在 example.com 运行网页脚本", "调用 github 的 create_issue", "MCP 服务",
		"custom:thing", "someone.else",
	} {
		if !h.tester.HasText(want) {
			t.Fatalf("授权管理弹窗缺少 %q", want)
		}
	}
	if h.tester.HasText("browser:site:https://github.com") || h.tester.HasText("mcp__github__create_issue") {
		t.Fatal("认得出的授权不应再显示原始主题")
	}
	if !setdialog.HasSettingsChildOverlay(&h.app.App, &h.app.dialogHost) {
		t.Fatal("授权管理弹窗打开时，设置应把 Escape 与外侧点击让给它")
	}

	// 满 6 条出现搜索框：按文件名过滤，只剩匹配的那一条。
	if err := h.tester.Focus("搜索网站、文件或命令"); err != nil {
		t.Fatalf("应出现搜索框：%v", err)
	}
	h.tester.Type("main.go")
	h.settle()
	if !h.tester.HasText("写入 main.go") || h.tester.HasText("访问 github.com") || h.tester.HasText("git status --short") {
		t.Fatal("搜索 main.go 后只应留下匹配的授权")
	}
	h.tester.Type("zzz")
	h.settle()
	if !h.tester.HasText("没有匹配的授权") {
		t.Fatal("搜不到时应提示没有匹配的授权")
	}

	// 「全部撤销」先弹确认，取消不动名单，确认后清空并关掉弹窗。
	if err := h.tester.Click("全部撤销"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tester.HasText("撤销全部 8 项授权？") {
		t.Fatal("全部撤销前应先确认，并写明条数")
	}
	if err := h.tester.Click("取消"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if n := len(h.app.RT.Data.AlwaysAllow.List()); n != 8 {
		t.Fatalf("取消确认不应撤销授权，剩余 %d 条", n)
	}
	if err := h.tester.Click("全部撤销"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if err := h.tester.Click("全部撤销"); err != nil {
		t.Fatalf("点确认框里的全部撤销失败：%v", err)
	}
	h.settle()
	if n := len(h.app.RT.Data.AlwaysAllow.List()); n != 0 {
		t.Fatalf("确认后应全部撤销，剩余 %d 条", n)
	}
	if h.tester.HasText("撤销全部 8 项授权？") || h.tester.HasText("在 example.com 运行网页脚本") {
		t.Fatal("全部撤销后确认框与管理弹窗都应关闭")
	}
	if setdialog.HasSettingsChildOverlay(&h.app.App, &h.app.dialogHost) {
		t.Fatal("弹窗关闭后不应再拦截设置的 Escape")
	}
	if !h.app.Settings.SettingsOpen {
		t.Fatal("撤销授权不应关闭设置")
	}
	if !h.tester.HasText("还没有记录。在审批卡上点击「以后不再问」后，批准会列在这里，可随时撤销。") {
		t.Fatal("清空后摘要应回到空状态说明")
	}
	assertCleanDialogTestSignals(t, h.tester)
}

// 切走常规页再回来，上次没关的管理弹窗不应自己冒出来。
func TestAlwaysAllowDialogClosesWhenLeavingGeneral(t *testing.T) {
	h := newSettingsHarness(t)
	h.app.Settings.SettingsOpen = true
	h.app.Settings.SettingsSection = state.SecGeneral
	if err := h.app.RT.Data.AlwaysAllow.Grant(agent.AlwaysAllowGrant{Subject: "bash:make check"}); err != nil {
		t.Fatal(err)
	}
	h.app.SyncSettingsSignals()
	h.settle()
	clickInSettingsPage(t, h, "管理")
	if !h.tester.HasText("make check") {
		t.Fatal("管理弹窗应列出命令授权")
	}

	h.app.Settings.SettingsSection = state.SecPersonalization
	h.app.SyncSettingsSignals()
	h.settle()
	h.app.Settings.SettingsSection = state.SecGeneral
	h.app.SyncSettingsSignals()
	h.settle()
	if h.tester.HasText("make check") {
		t.Fatal("回到常规页时管理弹窗不应自动重开")
	}
	if !h.tester.HasText("已记住 1 项授权，遇到这些操作不会再弹出审批。") {
		t.Fatal("常规页应仍显示「以后不再问」摘要行")
	}
}
