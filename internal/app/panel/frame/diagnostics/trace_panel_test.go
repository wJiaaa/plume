// trace_panel_test.go 无头测试右侧「调用轨迹」面板：FocusBind 搜索真失焦、14 来源/5 状态筛选、40px 时间线、360–720px 分栏缝键盘调宽与脱敏导出。
package diagnostics

import (
	"encoding/json"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/ui/tokens/theme"
)

func TestTracePanelFilterFocusBindResizeKeyboardAndSafeExport(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	st := &statediag.TracePanelState{}
	st.EnsureInit()

	entries := []corediag.Entry{
		{
			ID:         "e-req",
			Seq:        1,
			Turn:       1,
			TS:         10_000,
			StartedAt:  10_000,
			FinishedAt: 10_400,
			DurationMs: 400,
			Source:     corediag.SourceRequest,
			Summary:    "claude-sonnet-4",
			Status:     corediag.StatusDone,
			RequestID:  "req-1",
			Provider:   "anthropic",
			Model:      "claude-sonnet-4",
			Usage:      &corediag.UsageSnapshot{Input: 200, Output: 80, CostUSD: 0.03},
		},
		{
			ID:         "e-tool",
			Seq:        2,
			Turn:       1,
			TS:         10_500,
			StartedAt:  10_500,
			FinishedAt: 10_900,
			DurationMs: 400,
			Source:     corediag.SourceToolCall,
			Summary:    "bash go test",
			Input:      `{"cmd":"go test ./..."}`,
			Output:     "FAIL TestBroken",
			Status:     corediag.StatusError,
			CallID:     "call-1",
			Hooks: []corediag.HookTraceEntry{
				{
					Hook: "tool.execute",
					Layers: []corediag.HookPass{
						{Plugin: "guard", Order: 10, Outcome: "next", ChangedInput: true},
					},
					Inner: "ran",
				},
			},
		},
	}

	var exportedFmt, exportedName string
	var exportedBody string
	reqReadCount := 0

	host := TraceHost{
		SessionID:    func() string { return "sess-trace" },
		SessionTitle: func() string { return "调试会话" },
		PanelWidth:   func() float32 { return 960 },
		Shown:        true,
		Reduced:      true,
		Entries:      func() []corediag.Entry { return entries },
		Version:      "v1",
		OnReadRequest: func(_, reqID string) (*corediag.RequestPayload, error) {
			reqReadCount++
			return &corediag.RequestPayload{
				RequestID:    reqID,
				SystemPrompt: json.RawMessage(`"SECRET_RAW_SYSTEM_PROMPT"`),
				Tools:        json.RawMessage(`[{"name":"SECRET_TOOL_SCHEMA"}]`),
			}, nil
		},
		OnExport: func(format, filename string, data []byte) error {
			exportedFmt = format
			exportedName = filename
			exportedBody = string(data)
			return nil
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildTracePanel(st, host)
	}, 960, 680)

	// 1. 搜索框经 FocusBind 聚焦后，按 Esc 必须真正清空 FocusField 实现真失焦。
	tester.Frame()
	st.FocusField = "trace-search"
	SyncTraceState(st)
	tester.Frame()
	if !tester.Focused("搜索轨迹…") {
		t.Fatal("设置 FocusField=trace-search 后搜索输入框应获焦")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if st.FocusField != "" || tester.Focused("搜索轨迹…") {
		t.Fatalf("搜索框按 Esc 后应真正失焦：focusField=%q focused=%v", st.FocusField, tester.Focused("搜索轨迹…"))
	}

	// 2. 选中模型请求条：按需读取请求体仅在详情抽屉显示；然后导出 JSON，验证绝不包含按需读取的原始请求体与工具表！
	st.SelectEntry(entries[0])
	SyncTraceState(st)
	tester.Frame()
	if reqReadCount != 1 || !strings.Contains(st.LoadedRequestJSON, "SECRET_RAW_SYSTEM_PROMPT") {
		t.Fatalf("打开请求详情时应按需读取请求体：count=%d json=%q", reqReadCount, st.LoadedRequestJSON)
	}
	if err := tester.Click("导出"); err != nil {
		t.Fatalf("打开导出菜单失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("导出 JSON"); err != nil {
		t.Fatalf("点击导出 JSON 失败：%v", err)
	}
	tester.Frame()
	if exportedFmt != "json" || exportedName != "trajectory.json" {
		t.Fatalf("导出回调参数异常：fmt=%q name=%q", exportedFmt, exportedName)
	}
	if strings.Contains(exportedBody, "SECRET_RAW_SYSTEM_PROMPT") || strings.Contains(exportedBody, "SECRET_TOOL_SCHEMA") {
		t.Fatalf("导出 JSON 严禁包含按需加载的原始请求体与工具表：%s", exportedBody)
	}

	// 3. 360–720px 详情分栏缝键盘左右方向键微调宽度与上下限钳位验证。
	st.SetDetailWidth(380)
	st.FocusField = "trace-resizer"
	SyncTraceState(st)
	tester.Frame()
	tester.Key(0, ui.KeyLeft)
	tester.Frame()
	if st.DetailWidth != 400 {
		t.Fatalf("分栏缝聚焦按左键应加宽 20px 至 400，got=%v", st.DetailWidth)
	}
	tester.Key(0, ui.KeyRight)
	tester.Key(0, ui.KeyRight)
	tester.Key(0, ui.KeyRight)
	tester.Frame()
	if st.DetailWidth != statediag.DetailMinWidth {
		t.Fatalf("连续按右键应钳位至最小宽度 %v，got=%v", statediag.DetailMinWidth, st.DetailWidth)
	}

	// 4. 打开筛选菜单：选中「工具调用」后仅展示 e-tool（1/2），随后按 Esc 关闭筛选浮层。
	if err := tester.Click("筛选"); err != nil {
		t.Fatalf("打开筛选菜单失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("筛选 · 工具调用"); err != nil {
		t.Fatalf("勾选工具调用来源失败：%v", err)
	}
	tester.Frame()
	if _, ok := tester.Find("1/2"); !ok {
		t.Fatalf("勾选工具调用后过滤计数应为 1/2，texts=%v", tester.Texts())
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if st.FilterMenuOpen {
		t.Fatal("按 Esc 应关闭筛选 Popover")
	}

	// 5. 选中带钩子轨迹的工具调用条，确认钩子经过层级正确渲染，并验证详情标签切换与返回关闭。
	st.SelectEntry(entries[1])
	SyncTraceState(st)
	tester.Frame()
	if _, ok := tester.Find("经过的钩子"); !ok {
		t.Fatalf("工具调用详情应渲染经过的钩子节，texts=%v", tester.Texts())
	}
	if err := tester.Click("信息"); err != nil {
		t.Fatalf("切换至详情信息标签失败：%v", err)
	}
	tester.Frame()
	if _, ok := tester.Find("call-1"); !ok {
		t.Fatalf("信息标签应显示调用 ID call-1，texts=%v", tester.Texts())
	}
	if err := tester.Click("原始记录"); err != nil {
		t.Fatalf("切换至原始记录标签失败：%v", err)
	}
	tester.Frame()
	if _, ok := tester.Find("bash go test"); !ok {
		t.Fatalf("原始记录标签应显示脱敏条目 JSON，texts=%v", tester.Texts())
	}
	if err := tester.Click("返回"); err != nil {
		t.Fatalf("点击详情返回按钮失败：%v", err)
	}
	tester.Frame()
	if st.SelectedEntryID != "" {
		t.Fatalf("点击返回后应关闭详情抽屉，got=%q", st.SelectedEntryID)
	}

	// 6. 验证搜索关键词信号过滤与清除搜索。
	st.ClearSources()
	st.Query = "claude-sonnet"
	SyncTraceState(st)
	tester.Frame()
	if _, ok := tester.Find("1/2"); !ok {
		t.Fatalf("搜索关键词 claude-sonnet 后过滤计数应为 1/2，texts=%v", tester.Texts())
	}
	if err := tester.Click("清除搜索"); err != nil {
		t.Fatalf("点击清除搜索按钮失败：%v", err)
	}
	tester.Frame()
	if st.Query != "" {
		t.Fatalf("点击清除搜索后应清空 Query，got=%q", st.Query)
	}
	if _, ok := tester.Find("2/2"); !ok {
		t.Fatalf("清空搜索后过滤计数应恢复 2/2，texts=%v", tester.Texts())
	}
	assertNoReactiveIssues(t, tester)
}

func TestTracePanelMenuBaseKeepOpenKeyboardAndMutualExclusion(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	st := &statediag.TracePanelState{}
	st.EnsureInit()

	entries := []corediag.Entry{
		{
			ID: "e-req", Seq: 1, Turn: 1, TS: 10_000, StartedAt: 10_000, FinishedAt: 10_300, DurationMs: 300,
			Source: corediag.SourceRequest, Summary: "claude-sonnet-4", Status: corediag.StatusDone,
		},
		{
			ID: "e-tool", Seq: 2, Turn: 1, TS: 10_500, StartedAt: 10_500, FinishedAt: 10_800, DurationMs: 300,
			Source: corediag.SourceToolCall, Summary: "bash go test", Status: corediag.StatusError,
		},
	}

	var exportedFmt string
	host := TraceHost{
		SessionID:    func() string { return "sess-menu-base" },
		SessionTitle: func() string { return "菜单验证" },
		PanelWidth:   func() float32 { return 960 },
		Shown:        true,
		Reduced:      true,
		Entries:      func() []corediag.Entry { return entries },
		Version:      "v1",
		OnExport: func(format, _ string, _ []byte) error {
			exportedFmt = format
			return nil
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		theme.With(p, func() {
			BuildTracePanel(st, host)
		})
	}, 960, 680)
	t.Cleanup(tester.Close)
	tester.Frame()

	// 1. 触发按钮保持 RoleButton 契约。
	filterBtn, ok := tester.AccessByRole(ui.RoleButton, "筛选")
	if !ok {
		t.Fatalf("筛选按钮应保持 RoleButton，access=%+v", tester.AccessAll())
	}
	exportBtn, ok := tester.AccessByRole(ui.RoleButton, "导出")
	if !ok {
		t.Fatalf("导出按钮应保持 RoleButton，access=%+v", tester.AccessAll())
	}

	// 2. 筛选菜单 KeepOpen：连续勾选两个来源与状态期间菜单保持展开，Esc 后关闭。
	tester.ClickAt(filterBtn.Bounds.Center())
	tester.Frame()
	if !st.FilterMenuOpen {
		t.Fatal("点击筛选按钮应同步置位 st.FilterMenuOpen")
	}
	if err := tester.Click("筛选 · 模型请求"); err != nil {
		t.Fatalf("勾选模型请求来源失败：%v", err)
	}
	tester.Frame()
	if !st.FilterMenuOpen {
		t.Fatal("筛选菜单项带 KeepOpen，点击模型请求后菜单应保持展开")
	}
	if err := tester.Click("筛选 · 工具调用"); err != nil {
		t.Fatalf("连续勾选工具调用来源失败：%v", err)
	}
	tester.Frame()
	if !st.FilterMenuOpen || len(st.SelectedSources) != 2 {
		t.Fatalf("连续勾选后菜单应保持展开且保留两项来源：open=%v selected=%v", st.FilterMenuOpen, st.SelectedSources)
	}
	// 键盘 End + 3 次 Up 滚动聚焦到底部「状态 · 失败」并按 Enter 勾选，验证长菜单自动滚入可视区且 KeepOpen 对键盘同样生效。
	tester.Key(0, ui.KeyEnd)
	tester.Key(0, ui.KeyUp)
	tester.Key(0, ui.KeyUp)
	tester.Key(0, ui.KeyUp)
	tester.Frame()
	if !tester.Focused("状态 · 失败") {
		t.Fatalf("键盘 End + 3×Up 应将焦点滚至「状态 · 失败」")
	}
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if !st.FilterMenuOpen || st.SelectedStatus != corediag.StatusError {
		t.Fatalf("键盘回车勾选状态后菜单应保持展开并更新 SelectedStatus：open=%v status=%q", st.FilterMenuOpen, st.SelectedStatus)
	}
	if _, ok := tester.Find("1/2"); !ok {
		t.Fatalf("来源+状态组合筛选后计数应为 1/2，texts=%v", tester.Texts())
	}

	// 3. 筛选菜单展开时直接点击导出按钮：关闭筛选、打开导出（互斥）；再点导出关闭不重开。
	tester.ClickAt(exportBtn.Bounds.Center())
	tester.Frame()
	if st.FilterMenuOpen || !st.Export.MenuOpen {
		t.Fatalf("切换至导出菜单时应关闭筛选并打开导出：filter=%v export=%v", st.FilterMenuOpen, st.Export.MenuOpen)
	}
	tester.ClickAt(exportBtn.Bounds.Center())
	tester.Frame()
	if st.Export.MenuOpen {
		t.Fatal("再次点击导出按钮应关闭导出菜单且不瞬间重开")
	}

	// 4. 键盘导航：Down 展开导出菜单聚焦第一项，再 Down 移至第二项（Markdown）并 Enter 触发导出且关闭菜单。
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	if !st.Export.MenuOpen {
		t.Fatal("聚焦导出按钮按 Down 应展开导出菜单")
	}
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if exportedFmt != "md" || st.Export.MenuOpen {
		t.Fatalf("键盘回车应触发 Markdown 导出并关闭菜单：fmt=%q open=%v", exportedFmt, st.Export.MenuOpen)
	}
	assertNoReactiveIssues(t, tester)
}
