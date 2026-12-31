package usage

import (
	"context"
	"slices"
	"testing"
	"time"

	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// queuedRunner 把后台任务攒着，由测试决定何时执行。
type queuedRunner struct{ tasks []func() }

func (q *queuedRunner) run(work func() error, done func(error)) {
	q.tasks = append(q.tasks, func() { done(work()) })
}

func (q *queuedRunner) drain() {
	for len(q.tasks) > 0 {
		next := q.tasks[0]
		q.tasks = q.tasks[1:]
		next()
	}
}

func TestUsageReadsRecentLedgerUntilAllIsChosen(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 5, 15, 0, 0, 0, loc)
	ledger := []session.SpendRecord{
		{ID: 1, SessionID: "s1", Timestamp: now.AddDate(-2, 0, 0).UnixMilli(), Provider: "openai", Model: "gpt-5", Input: 10, Output: 10, Cost: 4, Priced: true},
		{ID: 2, SessionID: "s2", Timestamp: now.Add(-time.Hour).UnixMilli(), Provider: "anthropic", Model: "claude-4", Input: 10, Output: 10, Cost: 1, Priced: true},
	}
	var from []int64
	host := Host{
		Now: func() time.Time { return now }, Location: loc,
		LoadData: func(_ context.Context, fromMs int64) ([]session.SpendRecord, []session.Summary, error) {
			from = append(from, fromMs)
			return slices.DeleteFunc(slices.Clone(ledger), func(r session.SpendRecord) bool { return r.Timestamp < fromMs }), nil, nil
		},
	}
	tester, _, _ := mountUsageTester(t, NewState(), host, 960, 1400)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()
	// 热力图要画满 53 周，默认读的这一段不能比它短。
	heatStart := now.AddDate(0, 0, -HeatmapWeeks*7).UnixMilli()
	if len(from) != 1 || from[0] <= 0 || from[0] > heatStart || !tester.HasText("$1.00") {
		t.Fatalf("默认应只读近一年的账本，from=%v texts=%v", from, tester.Texts())
	}

	m := locales.In("zh-Hans")
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
	}
	click(m.UsageRangeAll())
	if len(from) != 2 || from[1] != 0 || !tester.HasText("$5.00") {
		t.Fatalf("选「全部」应从头读并算上两年前的记录，from=%v texts=%v", from, tester.Texts())
	}
	click(m.UsageRange7D())
	click(m.UsageRangeAll())
	if len(from) != 2 || !tester.HasText("$5.00") {
		t.Fatalf("已经读全了就不该再读，from=%v", from)
	}
}

func TestUsageFilterSwitchAggregatesInBackground(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 5, 15, 0, 0, 0, loc)
	runner := &queuedRunner{}
	page := NewState()
	host := Host{
		Now: func() time.Time { return now }, Location: loc, RunAsync: runner.run,
		LoadData: func(context.Context, int64) ([]session.SpendRecord, []session.Summary, error) {
			return []session.SpendRecord{
				{ID: 1, SessionID: "s1", Timestamp: now.Add(-time.Hour).UnixMilli(), Provider: "anthropic", Model: "claude-4", Input: 10, Output: 10, Cost: 1, Priced: true},
				{ID: 2, SessionID: "s2", Timestamp: now.AddDate(0, 0, -20).UnixMilli(), Provider: "openai", Model: "gpt-5", Input: 10, Output: 10, Cost: 4, Priced: true},
			}, nil, nil
		},
	}
	tester, _, _ := mountUsageTester(t, page, host, 960, 1400)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()
	runner.drain()
	tester.Frame()

	m := locales.In("zh-Hans")
	for _, label := range []string{m.UsageRange30D(), m.UsageRangeToday()} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
	}
	if len(runner.tasks) != 2 || page.active.report.Filter.Range != Range7D {
		t.Fatalf("切筛选应排到后台算，排队=%d 当前=%q", len(runner.tasks), page.active.report.Filter.Range)
	}
	// 两次重算倒着完成时，以最后选的为准。
	older, latest := runner.tasks[0], runner.tasks[1]
	runner.tasks = nil
	latest()
	older()
	tester.Frame()
	if got := page.active.report.Filter.Range; got != RangeToday || !tester.HasText("$1.00") {
		t.Fatalf("先发的旧结果不该盖掉后选的，当前=%q texts=%v", got, tester.Texts())
	}
	assertCleanReactive(t, tester)
}
