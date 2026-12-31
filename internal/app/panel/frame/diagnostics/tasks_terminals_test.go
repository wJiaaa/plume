// tasks_terminals_test.go 无头测试「后台任务」汇总时的「终端」一组：卡片标来源与运行/空闲状态，
// 前台有进程在跑的排在前面，点击跳转聚焦既有终端标签且绝不二次挂载 live terminal.View，并共用顶部来源筛选。
package diagnostics

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/interaction/diagnostics"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestTasksPanelAggregatesSessionTerminals(t *testing.T) {
	terms := []TerminalItem{
		{TabID: 7, SessionID: "s-fox", Title: "fox-init"},
		{TabID: 9, SessionID: "s-cat-plume", Title: "cat-dev", Running: true},
	}
	labels := map[string]string{"s-fox": "小狐", "s-cat-plume": "小猫 · Plume"}
	sources := []JobSource{
		{Key: "member:小狐", Title: "小狐", SessionIDs: []string{"s-fox"}},
		{Key: "member:小猫", Title: "小猫", SessionIDs: []string{"s-cat-plume"}},
	}
	var focused []struct {
		sid   string
		tabID int
	}
	st := &statediag.JobsPanelState{}
	host := TasksHost{
		SessionID:    func() string { return "scope:bots#g1" },
		Reduced:      true,
		Now:          time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC),
		Sources:      func() []JobSource { return sources },
		SessionLabel: func(sid string) string { return labels[sid] },
		Terminals:    func() []TerminalItem { return terms },
		OnFocusTerminal: func(sid string, tabID int) {
			focused = append(focused, struct {
				sid   string
				tabID int
			}{sid: sid, tabID: tabID})
		},
	}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildTasksPanel(st, host)
	}, 640, 720)
	defer tester.Close()
	tester.Frame()

	has := func(text string) bool {
		_, ok := tester.Find(text)
		return ok
	}
	if has(locales.DiagTaskEmpty()) {
		t.Fatalf("只有终端、没有任务时不该显示空状态，texts=%v", tester.Texts())
	}
	for _, label := range []string{"小狐", "小猫 · Plume", locales.DiagJobRunning(), locales.DiagTerminalIdle()} {
		if !has(label) {
			t.Fatalf("终端卡片应标出「%s」，texts=%v", label, tester.Texts())
		}
	}
	dev, _ := tester.Find("cat-dev")
	initR, _ := tester.Find("fox-init")
	if dev.Y >= initR.Y {
		t.Fatalf("跑着进程的终端应排在空闲的前面：dev=%v init=%v", dev, initR)
	}

	click := func(name string) {
		t.Helper()
		info, ok := tester.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("找不到按钮 %q，texts=%v", name, tester.Texts())
		}
		tester.ClickAt(info.Bounds.Center())
		tester.Frame()
	}
	click("cat-dev")
	click("fox-init")
	if len(focused) != 2 || focused[0].sid != "s-cat-plume" || focused[0].tabID != 9 || focused[1].sid != "s-fox" || focused[1].tabID != 7 {
		t.Fatalf("点击汇总终端卡片应跳转聚焦既有终端标签，got=%+v", focused)
	}

	// 和任务共用顶部的来源筛选：选「小狐」只剩它的终端。
	click("筛选")
	menuItem, ok := tester.AccessByRole(ui.RoleMenuItem, "小狐")
	if !ok {
		t.Fatalf("来源菜单应列出「小狐」，texts=%v", tester.Texts())
	}
	tester.ClickAt(menuItem.Bounds.Center())
	tester.Frame()
	if has("cat-dev") || !has("fox-init") {
		t.Fatalf("按拍档筛后应只剩小狐的终端，texts=%v", tester.Texts())
	}

	// 终端关掉后卡片跟着消失，整组没了时不留空组。
	terms = nil
	SyncTasksState(st)
	tester.Frame()
	if has("fox-init") || has(locales.PanelTerminalTitle()) {
		t.Fatalf("终端都关掉后不该留下终端卡片或空的「终端」组，texts=%v", tester.Texts())
	}
	assertNoReactiveIssues(t, tester)
}
