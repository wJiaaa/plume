package dialog_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	setdialog "plume/internal/app/settings/dialog"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
)

const longAlwaysAllowCommand = "npm run build -- --mode production && npm run test -- --coverage --runInBand --reporters=default"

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
// 归属：Plume 自带能力（核心与内置工具）统一叫 Plume，插件用插件目录里的显示名，MCP 写出服务器名。
func TestAlwaysAllowManageDialog(t *testing.T) {
	h := newSettingsHarness(t)
	h.app.dialogHost.Plugins = &setdialog.PluginSlotsHost{
		Catalog: func(locales.Messages) []stateplugins.PluginOverview {
			return []stateplugins.PluginOverview{{ID: "plume.browser", Name: "内置浏览器"}}
		},
	}
	h.app.Settings.SettingsOpen = true
	h.app.Settings.SettingsSection = state.SecGeneral
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("取不到家目录")
	}
	for _, g := range []agent.AlwaysAllowGrant{
		{Subject: "browser:site:https://github.com", Plugin: "plume.browser"},
		{Subject: "browser:site:http://localhost:3000", Plugin: "plume.browser"},
		{Subject: "read:" + filepath.Join(home, "Downloads")},
		{Subject: "write:/tmp/plume-demo/src", Plugin: "plume.tools"},
		{Subject: "bash:/tmp/plume-demo:git status   --short"},
		{Subject: "bash:" + longAlwaysAllowCommand},
		{Subject: "browser:eval:https://example.com", Plugin: "plume.browser"},
		{Subject: "mcp__github__create_issue", Plugin: "plume.mcp"},
		{Subject: "mcp__unparsed_9f2c1a7b", Plugin: "plume.mcp"},
		{Subject: "custom:thing", Plugin: "someone.else"},
	} {
		if err := h.app.RT.Data.AlwaysAllow.Grant(g); err != nil {
			t.Fatal(err)
		}
	}
	h.app.SyncSettingsSignals()
	h.settle()

	if !h.tester.HasText("已记住 10 项授权，遇到这些操作不会再弹出审批。") {
		t.Fatal("常规页摘要应写明已记住的条数")
	}
	if h.tester.HasText("git status --short") || h.tester.HasText("custom:thing") {
		t.Fatal("常规页不应再平铺授权明细")
	}

	clickInSettingsPage(t, h, "管理")
	for _, want := range []string{
		"网站", "文件", "命令", "其他",
		"访问 github.com", "访问 localhost:3000", "http://localhost:3000", " · 内置浏览器",
		"读取 Downloads", "~/Downloads", " · Plume",
		"写入目录 src", "/tmp/plume-demo/src",
		"git status --short",
	} {
		if !h.tester.HasText(want) {
			t.Fatalf("授权管理弹窗缺少 %q", want)
		}
	}
	for _, hidden := range []string{"browser:site:https://github.com", "plume.browser", "内置工具", "plume.tools"} {
		if h.tester.HasText(hidden) {
			t.Fatalf("授权管理弹窗不应显示 %q", hidden)
		}
	}

	// 长命令被截断时，悬停能看到完整命令。
	cmdRect, ok := h.tester.Find(longAlwaysAllowCommand)
	if !ok {
		t.Fatalf("应列出长命令授权，texts=%q", h.tester.Texts())
	}
	h.tester.MoveTo(ui.Point{X: cmdRect.X + min(cmdRect.W, 200)/2, Y: cmdRect.Y + cmdRect.H/2})
	for range 8 {
		h.tester.Advance(100 * time.Millisecond)
		h.tester.Frame()
	}
	if tip, ok := h.tester.AccessByRole(ui.RoleTooltip, ""); !ok || tip.Name != longAlwaysAllowCommand {
		t.Fatalf("悬停长命令应提示完整命令，tooltip=%+v ok=%v", tip, ok)
	}
	h.tester.MoveTo(ui.Point{X: 4, Y: 4})
	h.settle()

	// 「其他」组在列表底部：滚到底后标题仍是人话，MCP 写出服务器名，拆不出时写「MCP 服务」。
	for _, row := range []string{"custom:thing", "mcp__unparsed_9f2c1a7b"} {
		if r, ok := h.tester.Find(row); !ok || r.H <= 0 {
			t.Fatalf("「其他」组应列出 %q", row)
		}
	}
	for _, want := range []string{"在 example.com 运行网页脚本", "调用 github 的 create_issue", "MCP · github", "MCP 服务", "someone.else"} {
		if !h.tester.HasText(want) {
			t.Fatalf("「其他」组缺少 %q", want)
		}
	}
	if h.tester.HasText("mcp__github__create_issue") {
		t.Fatal("认得出的 MCP 授权不应再显示原始主题")
	}
	if !setdialog.HasSettingsChildOverlay(&h.app.App, &h.app.dialogHost) {
		t.Fatal("授权管理弹窗打开时，设置应把 Escape 与外侧点击让给它")
	}

	// 满 6 条出现搜索框：按文件名过滤，只剩匹配的那一条。
	if err := h.tester.Focus("搜索网站、文件或命令"); err != nil {
		t.Fatalf("应出现搜索框：%v", err)
	}
	// 弹窗居中，列表变矮时不能跟着收拢：逐帧看搜索框和「完成」都不挪位。
	searchAt, _ := h.tester.Find("搜索网站、文件或命令")
	doneAt, ok := h.tester.Find("完成")
	if !ok || searchAt.H <= 0 {
		t.Fatal("应能找到搜索框与「完成」按钮")
	}
	assertStill := func(step string) {
		t.Helper()
		moved := func(a, b float32) bool { return a-b > 0.5 || b-a > 0.5 }
		for i := range 30 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
			sr, _ := h.tester.Find("搜索网站、文件或命令")
			dr, _ := h.tester.Find("完成")
			if moved(sr.Y, searchAt.Y) || moved(dr.Y, doneAt.Y) {
				t.Fatalf("%s第 %d 帧弹窗挪位：搜索框 y %.1f→%.1f，完成 y %.1f→%.1f", step, i, searchAt.Y, sr.Y, doneAt.Y, dr.Y)
			}
		}
	}
	h.tester.Type("plume-demo/src")
	assertStill("搜索 plume-demo/src ")
	h.settle()
	if !h.tester.HasText("写入目录 src") || h.tester.HasText("访问 github.com") || h.tester.HasText("git status --short") {
		t.Fatal("搜索 plume-demo/src 后只应留下匹配的授权")
	}
	h.tester.Type("zzz")
	assertStill("搜不到时")
	h.settle()
	if !h.tester.HasText("没有匹配的授权") {
		t.Fatal("搜不到时应提示没有匹配的授权")
	}
	if err := h.tester.Click("清空搜索"); err != nil {
		t.Fatal(err)
	}
	assertStill("清空搜索后")
	h.settle()
	// 撤销一条后弹窗也不收拢，下一行补到原位，连着撤不用追着按钮找。
	if err := h.tester.Click("撤销"); err != nil {
		t.Fatal(err)
	}
	assertStill("撤销一条后")
	h.settle()
	if n := len(h.app.RT.Data.AlwaysAllow.List()); n != 9 {
		t.Fatalf("点行内「撤销」应只撤销一条，剩余 %d 条", n)
	}

	// 「全部撤销」先弹确认，取消不动名单，确认后清空并关掉弹窗。
	if err := h.tester.Click("全部撤销"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.tester.HasText("撤销全部 9 项授权？") {
		t.Fatal("全部撤销前应先确认，并写明条数")
	}
	if err := h.tester.Click("取消"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if n := len(h.app.RT.Data.AlwaysAllow.List()); n != 9 {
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
	if h.tester.HasText("撤销全部 9 项授权？") || h.tester.HasText("在 example.com 运行网页脚本") {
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
