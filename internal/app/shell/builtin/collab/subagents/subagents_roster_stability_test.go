// subagents_roster_stability_test.go 验证 UI-02：4 个并发运行中子 Agent 展开名单浮层后高频 revSig 刷新零重建、零闪白、零跳动且 348px 窄宽不截断调用数。
package subagents

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/tokens/theme"
)

func TestUI02RosterPopoversStayStableUnderHighFreqUpdatesAndNoTruncate(t *testing.T) {
	h := newUITestHarness(t)
	st := h.plugin.Registry().Store()
	now := time.Now().Add(-3*time.Minute - 41*time.Second).UnixMilli()
	for i := 1; i <= 4; i++ {
		tid := fmt.Sprintf("task-live-%d", i)
		sid := fmt.Sprintf("child-live-%d", i)
		_ = st.SaveTask(domain.TaskRecord{
			ID: tid, ParentID: "parent-1", SessionID: sid, Agent: "general",
			Description: fmt.Sprintf("并发行研分析章节 %d（含详细数据校验与汇总）", i),
			State:       domain.TaskRunning, CreatedAt: now, StartedAt: now,
		})
		// 为每个子会话注入 37 次工具调用，验证 348px 浮层内「37 次调用」完整可见
		calls := make([]*state.ToolCallEntry, 37)
		for k := range calls {
			calls[k] = &state.ToolCallEntry{Id: fmt.Sprintf("tc-%d-%d", i, k), Name: "read_file", Done: true}
		}
		h.app.Views[sid] = &state.SessionView{
			Id:       sid,
			Messages: []*state.ChatMessage{{Id: i * 10, Mine: false, ToolCalls: calls}},
		}
	}

	pal := theme.Compute(false, s.Color{}, 0)
	pal.Reduced = true
	m := locales.In("zh-Hans")
	barKey := "subagents-agents-bar-primary-parent-1"

	// 1. 验证主输入框上方 AgentsBar 名单浮层在 20 次高频 revSig 刷新下零重建、零跳动
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.End), s.Padding(20)).Children(func() {
			h.plugin.BuildComposerAbove(pal, m, stateplugins.ComposerAboveReq{
				PaneID: "primary", SessionID: "parent-1", CWD: h.wsDir,
			})
		})
	}, 720, 560)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	anchorBefore := *h.plugin.ui.barAnchors[barKey]
	if !anchorBefore.Valid() {
		t.Fatalf("AgentsBar 锚点句柄应有效")
	}

	// 点击展开「4 个运行中」浮层
	h.plugin.ui.setBarMenuOpen(barKey, true)
	tt.Frame()
	tt.Frame()

	firstRowRect, ok := tt.Find("并发行研分析章节 1（含详细数据校验与汇总）")
	if !ok {
		t.Fatalf("展开名单浮层后应展示第 1 条任务，texts=%q", tt.Texts())
	}
	if !tt.HasText("37 次调用") {
		t.Fatalf("348px 名单浮层内应完整展示右侧调用数「37 次调用」且不被截断，texts=%q", tt.Texts())
	}

	// 连续触发 20 次高频 revSig 更新（模拟后台 4 个子 Agent 每秒多次工具/流式事件）
	for i := 0; i < 20; i++ {
		h.plugin.bumpUI()
		tt.Frame()
		if !h.plugin.ui.barMenuOpen[barKey] {
			t.Fatalf("第 %d 次 revSig 刷新后浮层不应意外关闭", i)
		}
		if curAnchor := *h.plugin.ui.barAnchors[barKey]; curAnchor != anchorBefore {
			t.Fatalf("第 %d 次 revSig 刷新不应销毁重建 AgentsBar 锚点外框", i)
		}
		curRect, ok := tt.Find("并发行研分析章节 1（含详细数据校验与汇总）")
		if !ok {
			t.Fatalf("第 %d 次 revSig 刷新后浮层内容消失（闪白空壳）", i)
		}
		if curRect.X != firstRowRect.X || curRect.Y != firstRowRect.Y {
			t.Fatalf("第 %d 次 revSig 刷新后浮层行位置发生抖动：before=%+v after=%+v", i, firstRowRect, curRect)
		}
	}
	assertCleanReactive(t, tt)

	// 2. 验证右侧子 Agent 面板顶部下拉名单在 20 次高频 revSig 刷新下同样零重建、零跳动
	hdrKey := "subagents-hdr-7-parent-1"
	ttPanel := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			h.plugin.BuildPanelBody(pal, m, stateplugins.PanelBodyReq{
				TabID: 7, Kind: domain.PanelKind, SessionID: "parent-1", CWD: h.wsDir, PanelW: 360, PanelH: 600, Shown: true,
			})
		})
	}, 360, 600)
	ttPanel.SetLocale("zh-Hans")
	ttPanel.Frame()
	ttPanel.Frame()

	hdrAnchorBefore := *h.plugin.ui.headerAnchors[hdrKey]
	if !hdrAnchorBefore.Valid() {
		t.Fatalf("右侧子 Agent 面板头部锚点句柄应有效")
	}
	h.plugin.ui.setHeaderMenuOpen(hdrKey, true)
	ttPanel.Frame()
	ttPanel.Frame()

	pRowRect, ok := ttPanel.Find("并发行研分析章节 2（含详细数据校验与汇总）")
	if !ok {
		t.Fatalf("右侧子 Agent 面板展开下拉名单后应展示第 2 条任务，texts=%q", ttPanel.Texts())
	}
	for i := 0; i < 20; i++ {
		h.plugin.bumpUI()
		ttPanel.Frame()
		if curAnchor := *h.plugin.ui.headerAnchors[hdrKey]; curAnchor != hdrAnchorBefore {
			t.Fatalf("右侧面板第 %d 次 revSig 刷新不应重建头部锚点外框", i)
		}
		curRect, ok := ttPanel.Find("并发行研分析章节 2（含详细数据校验与汇总）")
		if !ok || curRect.X != pRowRect.X || curRect.Y != pRowRect.Y {
			t.Fatalf("右侧面板第 %d 次 revSig 刷新后浮层发生闪白或抖动：ok=%v before=%+v after=%+v", i, ok, pRowRect, curRect)
		}
	}
	assertCleanReactive(t, ttPanel)
}
