// trace_perf_test.go 验证调用轨迹面板在 200 条记录高频刷新下保持 O(N) 单次索引与零响应式退化。
package diagnostics

import (
	"fmt"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/ui/tokens/theme"
)

func TestTracePanelMemoAvoidsQuadraticEntriesScan(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	st := &statediag.TracePanelState{}
	st.EnsureInit()

	entries := make([]corediag.Entry, 0, 200)
	for i := 0; i < 200; i++ {
		src := corediag.SourceToolCall
		if i%2 == 0 {
			src = corediag.SourceRequest
		}
		entries = append(entries, corediag.Entry{
			ID:         fmt.Sprintf("ent-%03d", i),
			Seq:        int64(i + 1),
			Turn:       i/20 + 1,
			TS:         int64(10_000 + i*100),
			StartedAt:  int64(10_000 + i*100),
			FinishedAt: int64(10_050 + i*100),
			DurationMs: 50,
			Source:     src,
			Summary:    fmt.Sprintf("step %d", i),
			Status:     corediag.StatusDone,
		})
	}

	entriesCalls := 0
	host := TraceHost{
		SessionID:  func() string { return "sess-perf" },
		PanelWidth: func() float32 { return 960 },
		Shown:      true,
		Reduced:    true,
		Entries: func() []corediag.Entry {
			entriesCalls++
			return entries
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildTracePanel(st, host)
	}, 960, 680)
	tester.Frame()

	// 重置计数后连续触发 10 轮状态刷新（模拟并发会话流式增量更新）：
	// 旧实现每轮会在 200 行 × 11 getter 中触发 >2000 次全切片拉取与过滤；Memo 索引后每轮仅 1 次。
	entriesCalls = 0
	for round := 0; round < 10; round++ {
		entries[0].Summary = fmt.Sprintf("step-updated-%d", round)
		SyncTraceState(st)
		tester.Frame()
	}
	if entriesCalls > 25 {
		t.Fatalf("200 条轨迹连续 10 轮刷新触发了过多 EntriesFunc 读源（存在 O(N^2) 退化）：calls=%d", entriesCalls)
	}
	if _, ok := tester.Find("200/200"); !ok {
		t.Fatalf("200 条轨迹汇总计数应为 200/200，got=%v", tester.Texts())
	}
	assertNoReactiveIssues(t, tester)
}
