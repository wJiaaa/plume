// usage_toolbar_test.go 提供原生使用统计视图测试共用夹具，并固化顶部工具条筛选、
// 自定义日期校验、防抖搜索、querySeq 防乱序、错误重试、自动刷新、State 浮层管理及卸载清理断言。
package usage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("存在未追踪信号读取 Untracked=%v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("存在视图/绑定内写信号 OwnedWrites=%v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在静态无依赖副作用 StaticEffects=%v", se)
	}
}

func makeRichReport(f Filter) Report {
	if f.Range == "" {
		f.Range = Range7D
	}
	if f.Metric == "" {
		f.Metric = MetricTokens
	}
	if f.GroupBy == "" {
		f.GroupBy = GroupModel
	}
	cells := make([]HeatmapCell, 0, HeatmapWeeks*7)
	for w := 0; w < HeatmapWeeks; w++ {
		for wd := 0; wd < 7; wd++ {
			cell := HeatmapCell{
				Date:    fmt.Sprintf("2026-%02d-%02d", (w%12)+1, (wd%28)+1),
				Week:    w,
				Weekday: wd,
			}
			if w == 52 && wd >= 5 {
				cell.InFuture = true
				cell.Date = "2026-12-31"
				cell.Tokens = 9999
				cell.Requests = 9
			} else if w == 10 && wd == 2 {
				cell.Date = "2026-03-11"
				cell.Tokens = 4200
				cell.Cost = 0.42
				cell.Requests = 6
				cell.Level = 3
			} else if w == 51 && wd == 1 {
				cell.Date = "2026-12-01"
				cell.Tokens = 1500
				cell.Cost = 0.15
				cell.Requests = 2
				cell.Level = 1
			}
			cells = append(cells, cell)
		}
	}

	series := []string{"claude-4", "gpt-5", OtherSeriesKey}
	totals := map[string]float64{"claude-4": 1700, "gpt-5": 800, OtherSeriesKey: 300}
	shares := map[string]float64{"claude-4": 1700.0 / 2800.0, "gpt-5": 800.0 / 2800.0, OtherSeriesKey: 300.0 / 2800.0}
	b0Vals := map[string]float64{"claude-4": 1000, "gpt-5": 500, OtherSeriesKey: 100}
	b1Vals := map[string]float64{"claude-4": 700, "gpt-5": 300, OtherSeriesKey: 200}
	if f.Metric == MetricSpeed {
		totals = map[string]float64{"claude-4": 120, "gpt-5": 85, OtherSeriesKey: 40}
		shares = nil
		b0Vals = map[string]float64{"claude-4": 120, "gpt-5": 85}
		b1Vals = map[string]float64{"claude-4": 110, OtherSeriesKey: 40}
	} else if f.Metric == MetricCost {
		totals = map[string]float64{"claude-4": 0.30, "gpt-5": 0.15, OtherSeriesKey: 0.05}
		shares = map[string]float64{"claude-4": 0.60, "gpt-5": 0.30, OtherSeriesKey: 0.10}
		b0Vals = map[string]float64{"claude-4": 0.18, "gpt-5": 0.09}
		b1Vals = map[string]float64{"claude-4": 0.12, "gpt-5": 0.06, OtherSeriesKey: 0.05}
	}
	if f.GroupBy == GroupProvider {
		series = []string{"anthropic", "openai"}
		totals = map[string]float64{"anthropic": 1800, "openai": 1000}
		shares = map[string]float64{"anthropic": 1800.0 / 2800.0, "openai": 1000.0 / 2800.0}
		b0Vals = map[string]float64{"anthropic": 1100, "openai": 500}
		b1Vals = map[string]float64{"anthropic": 700, "openai": 500}
	}

	return Report{
		Filter:        f,
		RangeValid:    true,
		Providers:     []string{"anthropic", "openai"},
		FilteredCount: 3,
		FilteredRows: []session.SpendRecord{
			{ID: 1, SessionID: "s1", Provider: "anthropic", Model: "claude-4", Input: 1000, Output: 500, Cost: 0.30, Priced: true, Timestamp: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC).UnixMilli()},
			{ID: 2, SessionID: "s2", Provider: "openai", Model: "gpt-5", Input: 600, Output: 400, Cost: 0.20, Priced: true, Timestamp: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC).UnixMilli()},
		},
		KPI: KPIStats{
			TotalTokens:      2800,
			InputTokens:      1600,
			OutputTokens:     900,
			CacheWriteTokens: 300,
			CacheReadTokens:  4000,
			RequestCount:     3,
			AvgTokensPerReq:  933.3,
			AvgCostPerReq:    0.1667,
			TotalCost:        0.50,
			HasUnpriced:      true,
			UnpricedCount:    1,
			CacheHitRate:     4000.0 / 5900.0,
			CacheHitValid:    true,
			OutputSpeedTPS:   112.5,
			AvgFirstTokenMS:  320,
			SpeedSamples:     2,
			FirstTokenCount:  3,
		},
		Stacked: StackedChart{
			Metric:  f.Metric,
			GroupBy: f.GroupBy,
			Series:  series,
			Totals:  totals,
			Shares:  shares,
			Buckets: []StackedBucket{
				{Key: "2026-12-04", Label: "12-04", Values: b0Vals, Total: 1600, Requests: 2},
				{Key: "2026-12-05", Label: "12-05", Values: b1Vals, Total: 1200, Requests: 1},
			},
		},
		TokenParts: TokenBreakdown{
			TotalParts:         2800,
			CacheInputShare:    0.678,
			CacheWriteShare:    0.051,
			UncachedInputShare: 0.271,
			Slices: []PartSlice{
				{Key: "system", Value: 400, Share: 400.0 / 2800.0},
				{Key: "instructions", Value: 200, Share: 200.0 / 2800.0},
				{Key: "skills", Value: 100, Share: 100.0 / 2800.0},
				{Key: "tool_defs", Value: 150, Share: 150.0 / 2800.0},
				{Key: "user", Value: 500, Share: 500.0 / 2800.0},
				{Key: "injected", Value: 50, Share: 50.0 / 2800.0},
				{Key: "assistant", Value: 450, Share: 450.0 / 2800.0},
				{Key: "tool_results", Value: 350, Share: 350.0 / 2800.0},
				{Key: "output_thinking", Value: 200, Share: 200.0 / 2800.0},
				{Key: "output_reply", Value: 400, Share: 400.0 / 2800.0},
			},
		},
		Timing: TimingBreakdown{
			WaitFirstMS:      900,
			ThinkingMS:       1500,
			ReplyMS:          3200,
			ToolMS:           400,
			TotalMS:          6000,
			SessionCount:     3,
			ArchivedSessions: 1,
			TotalTurns:       7,
			TotalTools:       5,
			Slices: []PartSlice{
				{Key: "wait_first", Value: 900, Share: 0.15},
				{Key: "thinking", Value: 1500, Share: 0.25},
				{Key: "reply", Value: 3200, Share: 3200.0 / 6000.0},
				{Key: "tools", Value: 400, Share: 400.0 / 6000.0},
			},
		},
		CacheMiss: CacheMissSummary{
			Threshold:       1024,
			MissCount:       2,
			TotalMissTokens: 3200,
			TotalPrompt:     5900,
			MissRate:        3200.0 / 5900.0,
			TotalMissCost:   0.08,
			ByCause: []CacheMissCauseStat{
				{Cause: session.MissCauseTools, Count: 1, MissTokens: 2000, Share: 0.625, MissCost: 0.05},
				{Cause: session.MissCausePrompt, Count: 1, MissTokens: 1200, Share: 0.375, MissCost: 0.03},
				{Cause: session.MissCauseRewrite, Count: 0},
			},
		},
		Heatmap: Heatmap{
			Weeks: HeatmapWeeks,
			Cells: cells,
			MonthLabels: []HeatmapMonthLabel{
				{Week: 0, Month: 1},
				{Week: 10, Month: 3},
				{Week: 50, Month: 12},
			},
			MaxTokens:  4200,
			ActiveDays: 2,
		},
	}
}

func mountUsageTester(t *testing.T, st *State, host Host, w, h float32) (*ui.Tester, *ui.Signal[bool], *ui.Signal[bool]) {
	t.Helper()
	darkSig := ui.NewSignal(false)
	reducedSig := ui.NewSignal(true)
	tester := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				Reduced:  reducedSig.Get(),
			}
		})
		theme.Bind(res)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildPage(st, host)
		})
	}, w, h)
	tester.SetLocale("zh-Hans")
	return tester, darkSig, reducedSig
}

func TestUsageToolbarFiltersDebounceAutoRefreshAndOutOfOrderGuard(t *testing.T) {
	type pendingCall struct {
		filter Filter
		done   func(Report, error)
	}
	var calls []pendingCall
	shownSig := ui.NewSignal(true)
	pageState := NewState()

	host := Host{
		Shown: shownSig.Get,
		QueryReport: func(filter Filter, done func(Report, error)) {
			calls = append(calls, pendingCall{filter: filter, done: done})
		},
	}

	tester, _, _ := mountUsageTester(t, pageState, host, 960, 1400)
	defer tester.Close()
	m := locales.In("zh-Hans")

	// 1. 首屏查询在途态：显示 1:1 原生统一骨架屏（RoleStatus），隐藏空态与内容面板。
	tester.Frame()
	if len(calls) != 1 || calls[0].filter.Range != Range7D || calls[0].filter.Metric != MetricTokens || calls[0].filter.GroupBy != GroupModel {
		t.Fatalf("首屏默认查询参数异常: calls=%d req=%+v", len(calls), calls)
	}
	if !hasUsageStatusNode(tester) {
		t.Fatalf("首查未返回时应展示原生统一骨架屏（RoleStatus），nodes=%v", tester.AccessAll())
	}
	if tester.HasText(m.UsageEmpty()) || tester.HasText(m.UsageStackedTitle()) {
		t.Fatalf("首查未返回时不得提前展示空态或内容面板，texts=%v", tester.Texts())
	}

	// 2. 首屏报错 → 错误横幅与「重试」按钮；点击重试清空错误并加载面板。
	calls[0].done(Report{}, errors.New("backend scan boom"))
	tester.Frame()
	if !tester.HasText("backend scan boom") || !tester.HasText(m.CommonRetry()) {
		t.Fatalf("查询失败应展示错误横幅与重试按钮，texts=%v", tester.Texts())
	}
	if err := tester.Click(m.CommonRetry()); err != nil {
		t.Fatalf("点击重试按钮失败: %v", err)
	}
	tester.Frame()
	if len(calls) != 2 || tester.HasText("backend scan boom") {
		t.Fatalf("点击重试后应发起第 2 次查询并清空旧错: calls=%d", len(calls))
	}
	calls[1].done(makeRichReport(calls[1].filter), nil)
	tester.Frame()
	if !tester.HasText(m.UsageStackedTitle()) {
		t.Fatalf("重试成功后应渲染完整统计面板，texts=%v", tester.Texts())
	}

	// 3. 切换今天与自定义区间，核验非法日期错误文案。
	if err := tester.Click(m.UsageRangeToday()); err != nil {
		t.Fatalf("点击今天区间失败: %v", err)
	}
	tester.Frame()
	if len(calls) != 3 || calls[2].filter.Range != RangeToday {
		t.Fatalf("切换今天后应发送 range=today，got=%+v", calls[len(calls)-1].filter)
	}
	calls[2].done(makeRichReport(calls[2].filter), nil)
	tester.Frame()

	if err := tester.Click(m.UsageRangeCustom()); err != nil {
		t.Fatalf("点击自定义区间失败: %v", err)
	}
	tester.Frame()
	invalidRep := makeRichReport(calls[3].filter)
	invalidRep.RangeValid = false
	calls[3].done(invalidRep, nil)
	tester.Frame()
	foundDateErr := false
	for _, txt := range tester.Texts() {
		if strings.Contains(txt, "YYYY-MM-DD") {
			foundDateErr = true
			break
		}
	}
	if !foundDateErr {
		t.Fatalf("rangeValid=false 时应展示自定义日期格式错误，texts=%v", tester.Texts())
	}

	if err := tester.Click(m.UsageRange7D()); err != nil {
		t.Fatalf("切回 7 天失败: %v", err)
	}
	tester.Frame()
	calls[4].done(makeRichReport(calls[4].filter), nil)
	tester.Frame()

	// 4. 供应商下拉菜单打开后 State.HasChildOverlay() 为真，ResetOverlays 或选择项后收起。
	if err := tester.Click(m.UsageProviderAll()); err != nil {
		t.Fatalf("打开供应商下拉失败: %v", err)
	}
	tester.Frame()
	if !tester.HasText("anthropic") || !tester.HasText("openai") {
		t.Fatalf("供应商下拉未渲染选项: texts=%v", tester.Texts())
	}
	if !ui.Untrack(pageState.HasChildOverlay) {
		t.Fatal("打开供应商下拉菜单时 State.HasChildOverlay 应返回 true")
	}
	if err := tester.Click("anthropic"); err != nil {
		t.Fatalf("选择供应商 anthropic 失败: %v", err)
	}
	tester.Frame()
	if ui.Untrack(pageState.HasChildOverlay) {
		t.Fatal("选中供应商后 State.HasChildOverlay 应恢复 false")
	}
	if len(calls) != 6 || calls[5].filter.Provider != "anthropic" {
		t.Fatalf("选择供应商后应带 provider=anthropic 查询，got=%+v", calls[len(calls)-1].filter)
	}
	calls[5].done(makeRichReport(calls[5].filter), nil)
	tester.Frame()

	// 5. 搜索框 180ms 防抖与清除按钮即时重查。
	if err := tester.Click(m.UsageSearchPlaceholder()); err != nil {
		t.Fatalf("聚焦搜索框失败: %v", err)
	}
	tester.Type("clau")
	tester.Advance(80 * time.Millisecond)
	if len(calls) != 6 {
		t.Fatalf("80ms 内防抖期不应提前发出搜索查询，got=%d", len(calls))
	}
	tester.Type("de")
	tester.Advance(100 * time.Millisecond)
	if len(calls) != 6 {
		t.Fatalf("第二次键入后应重置 180ms 防抖计时器，got=%d", len(calls))
	}
	tester.Advance(120 * time.Millisecond)
	if len(calls) != 7 || calls[6].filter.Query != "claude" {
		t.Fatalf("防抖到期后应合并发送 1 次 query=claude，calls=%d req=%+v", len(calls), calls[len(calls)-1].filter)
	}
	calls[6].done(makeRichReport(calls[6].filter), nil)
	tester.Frame()

	if err := tester.Click(m.CommonClearSearch()); err != nil {
		t.Fatalf("点击搜索清除按钮失败: %v", err)
	}
	tester.Frame()
	if len(calls) != 8 || calls[7].filter.Query != "" {
		t.Fatalf("点击清除按钮应立即触发空查询，calls=%d query=%q", len(calls), calls[len(calls)-1].filter.Query)
	}
	calls[7].done(makeRichReport(calls[7].filter), nil)
	tester.Frame()

	// 6. querySeq 并发乱序保护。
	if err := tester.Click(m.UsageRefreshNow()); err != nil {
		t.Fatalf("手动刷新失败: %v", err)
	}
	tester.Frame()
	slowIdx := len(calls) - 1
	if err := tester.Click(m.UsageMetricCost()); err != nil {
		t.Fatalf("切换费用指标失败: %v", err)
	}
	tester.Frame()
	fastIdx := len(calls) - 1

	fastRep := makeRichReport(calls[fastIdx].filter)
	fastRep.KPI.TotalTokens = 4321
	calls[fastIdx].done(fastRep, nil)
	tester.Frame()
	if !tester.HasText("4.3K") {
		t.Fatalf("快请求结果 4.3K 未生效，texts=%v", tester.Texts())
	}

	staleRep := makeRichReport(calls[slowIdx].filter)
	staleRep.KPI.TotalTokens = 9999000
	calls[slowIdx].done(staleRep, nil)
	calls[slowIdx].done(Report{}, errors.New("stale error must drop"))
	tester.Frame()
	if !tester.HasText("4.3K") || tester.HasText("10.00M") || tester.HasText("stale error must drop") {
		t.Fatalf("迟到旧响应污染了最新状态，texts=%v", tester.Texts())
	}

	// 7. 自动刷新（5s）：可见时定时重查，隐藏（Shown=false）时立即停表。
	beforeAuto := len(calls)
	if err := tester.Click("5s"); err != nil {
		t.Fatalf("切换 5s 自动刷新失败: %v", err)
	}
	tester.Advance(5 * time.Second)
	if len(calls) != beforeAuto+1 {
		t.Fatalf("开启 5s 自动刷新经过 5s 后应触发 1 次查询，got=%d", len(calls)-beforeAuto)
	}
	calls[len(calls)-1].done(makeRichReport(calls[len(calls)-1].filter), nil)
	tester.Frame()

	shownSig.Set(false)
	tester.Frame()
	afterHide := len(calls)
	tester.Advance(12 * time.Second)
	if len(calls) != afterHide {
		t.Fatalf("视图隐藏后自动刷新必须停表，got 额外查询 %d 次", len(calls)-afterHide)
	}

	assertCleanReactive(t, tester)
}

func TestUsageUnmountCancelsTimersAndDropsLateCallbacks(t *testing.T) {
	mountedSig := ui.NewSignal(true)
	pageState := NewState()
	var pendingDone func(Report, error)
	var queryCount int

	host := Host{
		QueryReport: func(filter Filter, done func(Report, error)) {
			queryCount++
			if queryCount == 1 {
				done(makeRichReport(filter), nil)
				return
			}
			pendingDone = done
		},
	}

	darkSig := ui.NewSignal(false)
	reducedSig := ui.NewSignal(true)
	tester := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				Reduced:  reducedSig.Get(),
			}
		})
		theme.Bind(res)
		ui.Show(mountedSig.Get, func() {
			BuildPage(pageState, host)
		})
	}, 960, 1200)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	if err := tester.Click("5s"); err != nil {
		t.Fatalf("开启 5s 自动刷新失败: %v", err)
	}
	m := locales.In("zh-Hans")
	if err := tester.Click(m.UsageRefreshNow()); err != nil {
		t.Fatalf("触发在途刷新失败: %v", err)
	}
	tester.Frame()
	beforeUnmount := queryCount

	// 卸载视图后：清理 State.active、取消自动刷新定时器、安全丢弃迟到回调。
	mountedSig.Set(false)
	tester.Frame()
	if ui.Untrack(pageState.HasChildOverlay) {
		t.Fatal("卸载后 State.HasChildOverlay 应为 false")
	}
	tester.Advance(10 * time.Second)
	if queryCount != beforeUnmount {
		t.Fatalf("卸载后自动刷新定时器不得继续触发，got=%d want=%d", queryCount, beforeUnmount)
	}
	if pendingDone != nil {
		pendingDone(makeRichReport(Filter{FilterCriteria: FilterCriteria{Range: Range7D}}), nil)
	}
	tester.Frame()
	assertCleanReactive(t, tester)
}

func TestUsageDirectLoadDataPipelineZeroProtocol(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 5, 15, 0, 0, 0, loc)
	todayTs := time.Date(2026, 12, 5, 10, 0, 0, 0, loc).UnixMilli()

	host := Host{
		Now:      func() time.Time { return now },
		Location: loc,
		LoadData: func(_ context.Context, _ int64) ([]session.SpendRecord, []session.Summary, error) {
			return []session.SpendRecord{
					{
						ID: 1, SessionID: "s1", Timestamp: todayTs,
						Provider: "anthropic", Model: "claude-4",
						Input: 1200, Output: 800, Cost: 0.25, Priced: true,
					},
				}, []session.Summary{
					{ID: "s1", UpdatedAt: todayTs, Archived: false},
				}, nil
		},
	}

	tester, _, _ := mountUsageTester(t, NewState(), host, 960, 1400)
	defer tester.Close()
	tester.Frame()
	tester.Frame()

	for _, want := range []string{"2.0K", "$0.25", "claude-4"} {
		if !tester.HasText(want) {
			t.Fatalf("直连 LoadData 聚合链路缺少预期指标 %q，texts=%v", want, tester.Texts())
		}
	}
	assertCleanReactive(t, tester)
}

func TestUsageFilterSwitchesReuseCachedLedger(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 5, 15, 0, 0, 0, loc)
	todayTs := time.Date(2026, 12, 5, 10, 0, 0, 0, loc).UnixMilli()
	oldTs := time.Date(2026, 11, 15, 10, 0, 0, 0, loc).UnixMilli()

	loadCalls := 0
	host := Host{
		Now:      func() time.Time { return now },
		Location: loc,
		LoadData: func(_ context.Context, _ int64) ([]session.SpendRecord, []session.Summary, error) {
			loadCalls++
			return []session.SpendRecord{
					{ID: 1, SessionID: "s1", Timestamp: todayTs, Provider: "anthropic", Model: "claude-4", Input: 1000, Output: 500, Cost: 0.15, Priced: true},
					{ID: 2, SessionID: "s2", Timestamp: oldTs, Provider: "openai", Model: "gpt-5", Input: 3000, Output: 1000, Cost: 0.50, Priced: true},
				}, []session.Summary{
					{ID: "s1", UpdatedAt: todayTs},
					{ID: "s2", UpdatedAt: oldTs},
				}, nil
		},
	}

	tester, _, _ := mountUsageTester(t, NewState(), host, 960, 1400)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()
	if loadCalls != 1 {
		t.Fatalf("首屏应仅加载一次账本，got=%d", loadCalls)
	}

	m := locales.In("zh-Hans")
	for _, label := range []string{m.UsageRange30D(), m.UsageMetricCost(), m.UsageGroupProvider()} {
		if err := tester.Click(label); err != nil {
			t.Fatalf("点击 %q 失败：%v", label, err)
		}
		tester.Frame()
	}
	if loadCalls != 1 {
		t.Fatalf("切换区间/指标/分组应直接命中内存原始账本缓存零 DB 重扫，got loadCalls=%d", loadCalls)
	}
	if !tester.HasText("$0.65") {
		t.Fatalf("切到 30 天后应立即合并显示 2 条记录总费用 $0.65，texts=%v", tester.Texts())
	}

	if err := tester.Click(m.UsageRefreshNow()); err != nil {
		t.Fatalf("点击刷新失败：%v", err)
	}
	tester.Frame()
	if loadCalls != 2 {
		t.Fatalf("手动点击刷新必须重新加载底层账本，got loadCalls=%d", loadCalls)
	}
	assertCleanReactive(t, tester)
}

func TestUsageFilterSwitchDuringInFlightReloadKeepsFreshLedger(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 5, 15, 0, 0, 0, loc)
	todayTs := time.Date(2026, 12, 5, 10, 0, 0, 0, loc).UnixMilli()
	oldTs := time.Date(2026, 11, 15, 10, 0, 0, 0, loc).UnixMilli()

	loadCalls := 0
	var pending []func()
	host := Host{
		Now:      func() time.Time { return now },
		Location: loc,
		LoadData: func(_ context.Context, _ int64) ([]session.SpendRecord, []session.Summary, error) {
			loadCalls++
			if loadCalls == 1 {
				return []session.SpendRecord{
					{ID: 1, SessionID: "s1", Timestamp: todayTs, Provider: "anthropic", Model: "claude-4", Input: 1000, Output: 500, Cost: 0.15, Priced: true},
				}, []session.Summary{{ID: "s1", UpdatedAt: todayTs}}, nil
			}
			return []session.SpendRecord{
				{ID: 1, SessionID: "s1", Timestamp: todayTs, Provider: "anthropic", Model: "claude-4", Input: 1000, Output: 500, Cost: 0.15, Priced: true},
				{ID: 2, SessionID: "s2", Timestamp: oldTs, Provider: "openai", Model: "gpt-5", Input: 3000, Output: 1000, Cost: 0.85, Priced: true},
			}, []session.Summary{{ID: "s1", UpdatedAt: todayTs}, {ID: "s2", UpdatedAt: oldTs}}, nil
		},
		RunAsync: func(work func() error, done func(error)) {
			pending = append(pending, func() { done(work()) })
		},
	}

	tester, _, _ := mountUsageTester(t, NewState(), host, 960, 1400)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()
	if len(pending) != 1 {
		t.Fatalf("首屏应排队 1 次异步加载，got=%d", len(pending))
	}
	pending[0]()
	pending = pending[:0]
	tester.Frame()

	m := locales.In("zh-Hans")
	// 发起手动刷新（在途尚未返回）期间用户切换筛选至 30 天 + 费用，随后异步刷新返回新鲜账本不应被丢弃。
	if err := tester.Click(m.UsageRefreshNow()); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if len(pending) != 1 {
		t.Fatalf("手动刷新应排队 1 次异步加载，got=%d", len(pending))
	}
	for _, label := range []string{m.UsageRange30D(), m.UsageMetricCost()} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
	}
	for len(pending) > 0 {
		next := pending[0]
		pending = pending[1:]
		next()
	}
	tester.Frame()
	if !tester.HasText("$1.00") {
		t.Fatalf("在途刷新完成后的新鲜账本应按当前 30 天筛选展示 $1.00，texts=%v", tester.Texts())
	}
	assertCleanReactive(t, tester)
}

func TestUsageCustomDateCalendarLocaleHotSwitch(t *testing.T) {
	fixedNow := time.Date(2026, 6, 15, 10, 0, 0, 0, time.Local)
	host := Host{
		Now: func() time.Time { return fixedNow },
		QueryReport: func(filter Filter, done func(Report, error)) {
			done(makeRichReport(filter), nil)
		},
	}

	mounts := 0
	pageState := NewState()
	darkSig := ui.NewSignal(false)
	reducedSig := ui.NewSignal(true)
	tester := ui.NewTesterWith(func() {
		mounts++
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				Reduced:  reducedSig.Get(),
			}
		})
		theme.Bind(res)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildPage(pageState, host)
		})
	}, 960, 1200, ui.TesterOptions{Now: fixedNow})
	defer tester.Close()

	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	mZH := locales.In("zh-Hans")
	if err := tester.Click(mZH.UsageRangeCustom()); err != nil {
		t.Fatalf("切到自定义日期失败: %v", err)
	}
	tester.Frame()
	if err := tester.Click("打开日历：Start (YYYY-MM-DD)"); err != nil {
		t.Fatalf("点击中文日历按钮失败: %v", err)
	}
	tester.Frame()
	tester.Frame()

	for _, want := range []string{"2026年6月", "周日", "周一", "今天", "清空"} {
		if !tester.HasText(want) {
			t.Fatalf("zh-Hans 日历弹层缺少 %q，texts=%v", want, tester.Texts())
		}
	}

	// 热切英文：零重建并即时刷新年月、星期、按钮与月份网格年份标题（无“年”后缀）。
	tester.SetLocale("en")
	tester.Frame()
	if mounts != 1 {
		t.Fatalf("日历弹层切语言不得重建使用统计页：mounts=%d", mounts)
	}
	for _, want := range []string{"Jun 2026", "Sun", "Mon", "Today", "Clear"} {
		if !tester.HasText(want) {
			t.Fatalf("en 日历弹层缺少 %q，texts=%v", want, tester.Texts())
		}
	}
	hasENTrigger := false
	for _, n := range tester.AccessAll() {
		if n.Name == "Open calendar: Start (YYYY-MM-DD)" {
			hasENTrigger = true
			break
		}
	}
	if !hasENTrigger {
		t.Fatalf("en 日历触发按钮无障碍名称未切换，nodes=%v", tester.AccessAll())
	}

	if err := tester.Click("Jun 2026"); err != nil {
		t.Fatalf("点击 Jun 2026 展开月份网格失败: %v", err)
	}
	tester.Frame()
	if !tester.HasText("2026") || tester.HasText("2026年") || !tester.HasText("Jan") || !tester.HasText("Dec") {
		t.Fatalf("en 月份网格年份或月份简称异常，texts=%v", tester.Texts())
	}

	tester.SetLocale("zh-Hans")
	tester.Frame()
	if mounts != 1 || !tester.HasText("2026年") || !tester.HasText("1月") || !tester.HasText("12月") {
		t.Fatalf("切回 zh-Hans 后月份网格未即时恢复中文：mounts=%d texts=%v", mounts, tester.Texts())
	}
	assertCleanReactive(t, tester)
}

func TestUsageReloadReusesBackgroundAggregateWithIncrementingNow(t *testing.T) {
	loc := time.UTC
	baseNow := time.Date(2026, 12, 5, 12, 0, 0, 0, loc)
	nowCalls := 0
	var pendingDone func(error)

	recs := []session.SpendRecord{
		{
			ID: 1, SessionID: "s-1", Timestamp: baseNow.UnixMilli(),
			Provider: "anthropic", Model: "claude-4",
			Input: 500, Output: 200, Cost: 0.12, Priced: true,
		},
	}
	sessions := []session.Summary{{ID: "s-1", UpdatedAt: baseNow.UnixMilli()}}

	extState := NewState()
	host := Host{
		Location: loc,
		Now: func() time.Time {
			nowCalls++
			return baseNow.Add(time.Duration(nowCalls) * time.Second)
		},
		LoadData: func(_ context.Context, _ int64) ([]session.SpendRecord, []session.Summary, error) {
			return recs, sessions, nil
		},
		RunAsync: func(work func() error, onDone func(error)) {
			err := work()
			pendingDone = func(overrideErr error) {
				if overrideErr != nil {
					onDone(overrideErr)
					return
				}
				onDone(err)
			}
		},
	}

	tester, _, _ := mountUsageTester(t, extState, host, 960, 1200)
	defer tester.Close()
	m := locales.In("zh-Hans")
	tester.Frame()
	tester.Frame()

	if pendingDone == nil {
		t.Fatal("首屏异步查询未进入挂起态")
	}
	// newUsageViewState 调 1 次 Now，reloadReport 调 1 次 Now；后台聚合使用第 2 次时钟。
	wantFirstAggNow := baseNow.Add(time.Duration(nowCalls) * time.Second)
	done1 := pendingDone
	pendingDone = nil
	done1(nil)
	tester.Frame()

	// 同筛选条件下即使 host.Now 继续递增，finishQuery 也必须直接复用后台 rep，不得在主线程二次聚合。
	if !extState.active.report.Filter.Now.Equal(wantFirstAggNow) {
		t.Fatalf("同条件异步回包触发了主线程重复聚合：report.Now=%v want=%v (nowCalls=%d)",
			extState.active.report.Filter.Now, wantFirstAggNow, nowCalls)
	}

	// 在途刷新期间用户切换指标：finishQuery 检测到 FilterCriteria 变化后应按新条件重算新鲜账本。
	if err := tester.Click(m.UsageRefreshNow()); err != nil {
		t.Fatalf("点击手动刷新失败: %v", err)
	}
	tester.Frame()
	if pendingDone == nil {
		t.Fatal("手动刷新未触发新的后台查询")
	}
	bgAggNow := baseNow.Add(time.Duration(nowCalls) * time.Second)
	if err := tester.Click(m.UsageMetricCost()); err != nil {
		t.Fatalf("在途切换费用指标失败: %v", err)
	}
	tester.Frame()

	done2 := pendingDone
	pendingDone = nil
	done2(nil)
	tester.Frame()
	if extState.active.report.Filter.Metric != MetricCost {
		t.Fatalf("在途切换指标后 finishQuery 应按新筛选条件重算，got metric=%q", extState.active.report.Filter.Metric)
	}
	if !extState.active.report.Filter.Now.After(bgAggNow) {
		t.Fatalf("筛选条件变化后应触发最新时钟重算：report.Now=%v bgAggNow=%v", extState.active.report.Filter.Now, bgAggNow)
	}
	assertCleanReactive(t, tester)
}
