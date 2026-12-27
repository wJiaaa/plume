// provider_jobs_test.go 独立验证任务投影的目标会话、停止状态、历史上限与空错误展示。
package registry

import (
	"reflect"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestJobsProjectionKeepsTargetActionsAndHistoryLimit(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	finished := now.Add(-time.Minute)
	var opened, stopped []string
	ctx := JobsContext{
		Messages: locales.In("en"), SessionID: "session-target", ShowHistory: true,
		Items: []bgjobs.JobSnapshot{
			{ID: "running", Command: "service", Description: "Active service", Status: bgjobs.StatusRunning},
			{ID: "stopping", Command: "monitor", Description: "Stopping monitor", Kind: bgjobs.KindMonitor, Status: bgjobs.StatusStopping},
			{ID: "history-1", Command: "History one", FinishedAt: &finished},
			{ID: "history-2", Command: "History two", FinishedAt: &finished},
			{ID: "history-3", Command: "History three", FinishedAt: &finished},
			{ID: "history-4", Command: "History four", FinishedAt: &finished},
		},
		OnOpen: func(sid, jid string) { opened = append(opened, sid+"/"+jid) },
		OnStop: func(sid, jid string) { stopped = append(stopped, sid+"/"+jid) },
	}
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	var count int
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(360)).Children(func() {
			snap := buildJobsSection(ctx)
			count = snap.ItemCount
			snap.Render()
		})
	}, 400, 400)
	defer tt.Close()
	tt.SetLocale("en")
	defer tt.SetLocale("")
	tt.Frame()
	if count != 6 || tt.HasText("History four") || !tt.HasText("History three") {
		t.Fatalf("历史计数保留全部任务，预览仅三项，count=%d texts=%v", count, tt.Texts())
	}
	if err := tt.Click("Active service"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Hover("Active service"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(locales.EnvRegStopAction()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Stopping monitor"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(locales.EnvRegStopAction()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(locales.EnvRegViewAllAction()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(opened, []string{"session-target/running", "session-target/stopping", "session-target/"}) ||
		!reflect.DeepEqual(stopped, []string{"session-target/running"}) {
		t.Fatalf("任务动作须保持目标会话，停止中不可重复停止，opened=%v stopped=%v", opened, stopped)
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 || len(tt.OwnedWrites()) != 0 {
		t.Fatalf("任务投影响应式检查异常，untracked=%v static=%v writes=%v", tt.Untracked(), tt.StaticEffects(), tt.OwnedWrites())
	}
}

func TestJobsProjectionEmptyErrorAndAdvertisedEndpoint(t *testing.T) {
	m := locales.In("en")
	empty := buildJobsSection(JobsContext{Messages: m})
	failed := buildJobsSection(JobsContext{Messages: m, Error: "endpoint discovery failed"})
	if empty.HasContent || empty.Render != nil || !failed.HasContent || failed.ItemCount != 0 {
		t.Fatalf("空任务保持空态，错误须显示，empty=%+v failed=%+v", empty, failed)
	}
	job := bgjobs.JobSnapshot{
		ID: "service", Command: "service",
		Advertised: []bgjobs.AdvertisedURL{{Host: "example.com", Port: 5173, URL: "https://example.com:5173/"}},
	}
	endpoint, ok := firstJobEndpoint(job, nil)
	if !ok || endpoint.Port != 5173 || endpoint.URL != job.Advertised[0].URL {
		t.Fatalf("无探测结果时应保留任务声明的端点，got=%+v", endpoint)
	}
	endpoint, ok = firstJobEndpoint(job, map[string][]bgjobs.ServiceEndpoint{
		"service": {{Port: 8080, URL: "https://example.com:8080/"}},
	})
	if !ok || endpoint.Port != 8080 {
		t.Fatalf("最新探测端点应优先，got=%+v", endpoint)
	}
}
