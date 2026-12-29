// tasks_sources_test.go 无头测试「后台任务」汇总多个会话：卡片标来源，顶部按全部、成员、项目筛，运行中的不受状态筛选影响。
package diagnostics

import (
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/interaction/diagnostics"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/ui/tokens/theme"
)

func TestTasksPanelAggregatesSessionsWithSourceFilter(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	ended := now.Add(-time.Minute)
	jobs := []bgjobs.JobSnapshot{
		{ID: "j-fox", SessionID: "s-fox", Description: "fox-home-watch", Status: bgjobs.StatusRunning, StartedAt: now.Add(-4 * time.Minute)},
		{ID: "j-fox-plume", SessionID: "s-fox-plume", Description: "fox-plume-dev", Status: bgjobs.StatusRunning, Standing: true, StartedAt: now.Add(-3 * time.Minute)},
		{ID: "j-cat-plume", SessionID: "s-cat-plume", Description: "cat-plume-dev", Status: bgjobs.StatusRunning, StartedAt: now.Add(-2 * time.Minute)},
		{ID: "j-cat-build", SessionID: "s-cat-plume", Description: "cat-plume-build", Status: bgjobs.StatusExited, StartedAt: now.Add(-5 * time.Minute), FinishedAt: &ended},
	}
	labels := map[string]string{"s-fox": "小狐", "s-fox-plume": "小狐 · Plume", "s-cat-plume": "小猫 · Plume"}
	sources := []JobSource{
		{Key: "member:小狐", Title: "小狐", SessionIDs: []string{"s-fox", "s-fox-plume"}},
		{Key: "member:小猫", Title: "小猫", SessionIDs: []string{"s-cat-plume"}},
		{Key: "project:/work/plume", Title: "Plume", Project: true, SessionIDs: []string{"s-fox-plume", "s-cat-plume"}},
	}
	// 单会话面板里留下的「只看已结束」不能把汇总里运行中的任务藏起来。
	st := &statediag.JobsPanelState{Filter: statediag.JobFilterEnded}
	host := TasksHost{
		SessionID:    func() string { return "scope:bots#g1" },
		Reduced:      true,
		Now:          now,
		Jobs:         func() []bgjobs.JobSnapshot { return jobs },
		Sources:      func() []JobSource { return sources },
		SessionLabel: func(sid string) string { return labels[sid] },
	}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildTasksPanel(st, host)
	}, 640, 720)
	tester.Frame()

	shows := func(what string, want ...string) {
		t.Helper()
		tester.Frame()
		visible := map[string]bool{}
		for _, j := range jobs {
			_, visible[j.Description] = tester.Find(j.Description)
		}
		for _, j := range jobs {
			if visible[j.Description] != slices.Contains(want, j.Description) {
				t.Fatalf("%s：应只显示 %v，实际 %v，texts=%v", what, want, visible, tester.Texts())
			}
		}
	}
	shows("汇总全部会话", "fox-home-watch", "fox-plume-dev", "cat-plume-dev", "cat-plume-build")
	for _, label := range []string{"小狐", "小狐 · Plume", "小猫 · Plume"} {
		if _, ok := tester.Find(label); !ok {
			t.Fatalf("任务卡片应标出来源「%s」，texts=%v", label, tester.Texts())
		}
	}

	pick := func(item string) {
		t.Helper()
		chip, ok := tester.AccessByRole(ui.RoleButton, "筛选")
		if !ok {
			t.Fatalf("顶部应有来源筛选按钮，texts=%v", tester.Texts())
		}
		tester.ClickAt(chip.Bounds.Center())
		tester.Frame()
		menuItem, ok := tester.AccessByRole(ui.RoleMenuItem, item)
		if !ok {
			t.Fatalf("来源菜单应列出「%s」，texts=%v", item, tester.Texts())
		}
		tester.ClickAt(menuItem.Bounds.Center())
		tester.Frame()
	}
	pick("小猫")
	if st.Source != "member:小猫" {
		t.Fatalf("选「小猫」后应记下来源：got %q", st.Source)
	}
	shows("按拍档筛", "cat-plume-dev", "cat-plume-build")
	pick("Plume")
	shows("按项目筛", "fox-plume-dev", "cat-plume-dev", "cat-plume-build")
	pick("全部")
	shows("回到全部", "fox-home-watch", "fox-plume-dev", "cat-plume-dev", "cat-plume-build")

	// 选中的来源没了（例如拍档离群）时退回全部，不留一个看不见的筛选。
	pick("小猫")
	sources = sources[:1]
	st.Source = "member:小猫"
	SyncTasksState(st)
	shows("来源只剩一个时不再筛", "fox-home-watch", "fox-plume-dev", "cat-plume-dev", "cat-plume-build")
	if _, ok := tester.AccessByRole(ui.RoleButton, "筛选"); ok {
		t.Fatal("来源不到两个时不应显示来源筛选")
	}
	assertNoReactiveIssues(t, tester)
}
