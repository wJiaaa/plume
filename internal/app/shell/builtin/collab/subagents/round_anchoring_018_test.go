// round_anchoring_018_test.go 先红后绿回归验证 Bug #018 第 1 & 2 点：
//  1. 灵动岛展开列表选中行彻底移除左侧蓝色激活竖条（0 selbar 节点 + 选中行左侧边缘 0 Accent 竖条像素）；
//  2. 多轮对话子智能体状态胶囊严格按对话回合 RoundIdx 归属锚定，第 1 轮历史胶囊永久留在第 1 轮下方，
//     第 2 轮无子智能体零胶囊，第 3 轮 Thinking 零旧胶囊干扰，第 3 轮派发新任务后按回合独立计时绝不跨轮叠加成数小时。
package subagents

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/tokens/theme"
)

func TestIssue018StatusIslandSelectedRowHasNoBlueLeftSelbar(t *testing.T) {
	h := newUITestHarness(t)
	sid := "sess-018-selbar"
	now := time.Now().UnixMilli()
	_ = h.plugin.Registry().Store().SaveTask(domain.TaskRecord{
		ID: "t-sel-1", ParentID: sid, SessionID: "child-1", ToolCallID: "tc-1",
		Agent: "explore", Description: "审查左侧选中样式", State: domain.TaskDone,
		CreatedAt: now - 5000, StartedAt: now - 5000, FinishedAt: now - 1000, UpdatedAt: now,
	})
	_ = h.plugin.Registry().Store().SaveTask(domain.TaskRecord{
		ID: "t-sel-2", ParentID: sid, SessionID: "child-2", ToolCallID: "tc-2",
		Agent: "verify", Description: "核验列表对齐", State: domain.TaskDone,
		CreatedAt: now - 4000, StartedAt: now - 4000, FinishedAt: now - 1000, UpdatedAt: now,
	})
	h.app.Panels.PanelOpen = true
	h.plugin.selectedTask[sid] = "t-sel-1"
	h.plugin.ui.setIslandOpen("subagents-status-island-primary-"+sid, true)

	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, s.RGB(37, 99, 235), 0.5)
		p.Reduced = true
		tt := ui.NewTester(func() {
			theme.With(p, func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16)).Children(func() {
					h.plugin.BuildTranscriptStatus(locales.In("zh-Hans"), stateplugins.TranscriptStatusReq{
						PaneID: "primary", SessionID: sid, CWD: h.wsDir, Width: 560,
					})
				})
			})
		}, 620, 400)
		tt.SetScale(2)
		tt.Frame()
		tt.Frame()

		// 核验选中行左边缘无 p.Accent 蓝色激活竖条像素（#008 极简列表行仅呈现纯任务名，无 @role 前缀）。
		rowBtn, ok := tt.AccessByRole(ui.RoleButton, "审查左侧选中样式")
		if !ok {
			t.Fatalf("[dark=%v] 未找到展开态选中子智能体行，texts=%q", dark, tt.Texts())
		}
		img := tt.Image()
		b := img.Bounds()
		// 扫描选中行左侧 0..8px（2x 下 0..16 像素）区域，确保无高饱和蓝色竖条（B-R > 60）。
		blueCols := 0
		x0 := max(b.Min.X, int((rowBtn.Bounds.X-8)*2))
		x1 := min(b.Max.X, int((rowBtn.Bounds.X+4)*2))
		y0 := max(b.Min.Y, int((rowBtn.Bounds.Y+6)*2))
		y1 := min(b.Max.Y, int((rowBtn.Bounds.Y+rowBtn.Bounds.H-6)*2))
		for x := x0; x < x1; x++ {
			blueInCol := 0
			for y := y0; y < y1; y++ {
				off := img.PixOffset(x, y)
				r, g, bl := int(img.Pix[off]), int(img.Pix[off+1]), int(img.Pix[off+2])
				if bl-r > 60 && bl > g+20 {
					blueInCol++
				}
			}
			if blueInCol >= 12 {
				blueCols++
			}
		}
		if blueCols > 0 {
			t.Fatalf("[dark=%v] 选中行左侧检测到 %d 列蓝色激活竖条像素，必须彻底移除 selbar", dark, blueCols)
		}
		assertCleanReactive(t, tt)
	}
}

func TestIssue018AgentStatusRoundAnchoringAndIndependentElapsed(t *testing.T) {
	h := newUITestHarness(t)
	sid := "sess-018-rounds"

	// 构造 3 轮对话：第 1 轮（4 小时前，完成 8 个子智能体，历时 4m31s）、第 2 轮（1 小时前，无子智能体）、第 3 轮（现在，正在 Thinking）。
	tRound0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	tRound1 := tRound0.Add(3 * time.Hour)
	tRound2 := tRound0.Add(4 * time.Hour)

	r0Calls := make([]*state.ToolCallEntry, 0, 8)
	for i := 1; i <= 8; i++ {
		callID := fmt.Sprintf("tc-r0-%d", i)
		r0Calls = append(r0Calls, &state.ToolCallEntry{Id: callID, Name: "task", Done: true, StartedAt: tRound0.Add(time.Duration(i) * time.Second)})
		_ = h.plugin.Registry().Store().SaveTask(domain.TaskRecord{
			ID: fmt.Sprintf("t-r0-%d", i), ParentID: sid, SessionID: fmt.Sprintf("c-r0-%d", i), ToolCallID: callID,
			Agent: "explore", Description: fmt.Sprintf("第 1 轮调研任务 %d", i), State: domain.TaskDone,
			CreatedAt:  tRound0.Add(time.Second).UnixMilli(),
			StartedAt:  tRound0.Add(time.Second).UnixMilli(),
			FinishedAt: tRound0.Add(4*time.Minute + 32*time.Second).UnixMilli(),
			UpdatedAt:  tRound0.Add(4*time.Minute + 32*time.Second).UnixMilli(),
		})
	}

	msgs := []*state.ChatMessage{
		{Id: 1, Seq: 0, Mine: true, Text: "第 1 轮：并行调研 8 个模块", Done: true, CreatedAt: tRound0},
		{Id: 2, Seq: 1, Mine: false, Text: "第 1 轮调研已全部汇总完成。", Done: true, CreatedAt: tRound0.Add(5 * time.Minute), ToolCalls: r0Calls},
		{Id: 3, Seq: 2, Mine: true, Text: "第 2 轮：简单问一个概念问题", Done: true, CreatedAt: tRound1},
		{Id: 4, Seq: 3, Mine: false, Text: "这是第 2 轮的纯文字回答。", Done: true, CreatedAt: tRound1.Add(30 * time.Second)},
		{Id: 5, Seq: 4, Mine: true, Text: "第 3 轮：开始新任务", Done: true, CreatedAt: tRound2},
	}

	refs := cards.CollectTranscriptRoundRefs(msgs)
	if len(refs) != 3 {
		t.Fatalf("应提取 3 个对话回合，实际=%d", len(refs))
	}
	groups := h.plugin.TranscriptStatusGroups(sid, false, refs)
	if len(groups) != 1 || groups[0].RoundIdx != 0 || len(groups[0].TaskIDs) != 8 {
		t.Fatalf("第 3 轮未派发子智能体时仅应存在第 1 轮分组（RoundIdx=0, 8 tasks），实际=%+v", groups)
	}

	// 验证挂载落位：第 1 轮胶囊严格位于第 1 轮回复之下、第 2 轮提问之上；第 2/3 轮均无旧胶囊。
	baseItems := []state.TranscriptItem{
		{Kind: state.ItemUser, Key: "u0", RoundIdx: 0},
		{Kind: state.ItemReply, Key: "a0", RoundIdx: 0},
		{Kind: state.ItemUser, Key: "u1", RoundIdx: 1},
		{Kind: state.ItemReply, Key: "a1", RoundIdx: 1},
		{Kind: state.ItemUser, Key: "u2", RoundIdx: 2},
		{Kind: state.ItemTail, Key: "tail", RoundIdx: -1},
	}
	spliced, taskMap := cards.SpliceAgentStatusGroups(baseItems, sid, 0, 3, false, groups)
	statusPos := -1
	u1Pos := -1
	for i, it := range spliced {
		if it.Kind == state.ItemAgentStatus {
			if statusPos >= 0 {
				t.Fatalf("此时仅应有 1 个状态胶囊，却出现多个：%v", spliced)
			}
			statusPos = i
		}
		if it.Key == "u1" {
			u1Pos = i
		}
	}
	if statusPos != 2 || u1Pos != 3 {
		t.Fatalf("第 1 轮胶囊必须钉在第 1 轮回复下方、第 2 轮提问上方（期望 statusPos=2, u1Pos=3），实际 statusPos=%d u1Pos=%d", statusPos, u1Pos)
	}
	if len(taskMap[spliced[statusPos].Key]) != 8 {
		t.Fatalf("第 1 轮任务子集应为 8 条，实际=%d", len(taskMap[spliced[statusPos].Key]))
	}

	// 第 3 轮真正派发 2 个新子智能体（仅运行 15s）：断言第 1 轮保持 4m 31s，第 3 轮独立生成 r2 分组且耗时为 15s（绝不混算成 4h！）。
	msgs = append(msgs, &state.ChatMessage{
		Id: 6, Seq: 5, Mine: false, Text: "正在执行第 3 轮并行分析…", Done: false, CreatedAt: tRound2.Add(2 * time.Second),
		ToolCalls: []*state.ToolCallEntry{
			{Id: "tc-r2-1", Name: "task", Done: false, StartedAt: tRound2.Add(2 * time.Second)},
			{Id: "tc-r2-2", Name: "task", Done: false, StartedAt: tRound2.Add(3 * time.Second)},
		},
	})
	_ = h.plugin.Registry().Store().SaveTask(domain.TaskRecord{
		ID: "t-r2-1", ParentID: sid, SessionID: "c-r2-1", ToolCallID: "tc-r2-1",
		Agent: "coder", Description: "第 3 轮实现子模块 A", State: domain.TaskRunning,
		CreatedAt: tRound2.Add(2 * time.Second).UnixMilli(), StartedAt: tRound2.Add(2 * time.Second).UnixMilli(), UpdatedAt: tRound2.Add(17 * time.Second).UnixMilli(),
	})
	_ = h.plugin.Registry().Store().SaveTask(domain.TaskRecord{
		ID: "t-r2-2", ParentID: sid, SessionID: "c-r2-2", ToolCallID: "tc-r2-2",
		Agent: "verify", Description: "第 3 轮跑并发单测", State: domain.TaskRunning,
		CreatedAt: tRound2.Add(3 * time.Second).UnixMilli(), StartedAt: tRound2.Add(3 * time.Second).UnixMilli(), UpdatedAt: tRound2.Add(17 * time.Second).UnixMilli(),
	})

	refs2 := cards.CollectTranscriptRoundRefs(msgs)
	groups2 := h.plugin.TranscriptStatusGroups(sid, false, refs2)
	if len(groups2) != 2 || groups2[0].RoundIdx != 0 || groups2[1].RoundIdx != 2 {
		t.Fatalf("第 3 轮派发后应产生 RoundIdx=0 与 RoundIdx=2 两个独立分组（第 2 轮无胶囊），实际=%+v", groups2)
	}

	nowR2 := tRound2.Add(17 * time.Second)
	m := locales.In("zh-Hans")
	msg := bundleFor(m)
	r0Tasks := h.plugin.Registry().Store().ListTasks(sid)
	var r0Sub, r2Sub []domain.TaskRecord
	r0Set := map[string]bool{}
	for _, id := range groups2[0].TaskIDs {
		r0Set[id] = true
	}
	for _, tk := range r0Tasks {
		if r0Set[tk.ID] {
			r0Sub = append(r0Sub, tk)
		} else {
			r2Sub = append(r2Sub, tk)
		}
	}
	snap0 := h.plugin.buildStatusIslandSnapshot(m, msg, stateplugins.TranscriptStatusReq{SessionID: sid, CWD: h.wsDir, RoundIdx: 0, GroupKey: "r0"}, r0Sub, nowR2)
	snap2 := h.plugin.buildStatusIslandSnapshot(m, msg, stateplugins.TranscriptStatusReq{SessionID: sid, CWD: h.wsDir, RoundIdx: 2, GroupKey: "r2"}, r2Sub, nowR2)
	if snap0.Elapsed != "4m 31s" {
		t.Fatalf("第 1 轮历史胶囊耗时应保持 4m 31s，实际=%q", snap0.Elapsed)
	}
	if snap2.Elapsed != "15s" {
		t.Fatalf("第 3 轮新胶囊耗时应从本轮独立计时为 15s（绝不跨轮混算成 4h！），实际=%q", snap2.Elapsed)
	}
}

func TestIssue018MultiRoundAutoOpenRespectsManualCloseAndEmptyFilterReturnsNil(t *testing.T) {
	h := newUITestHarness(t)
	sid := "sess-018-multi-round-manual-close"
	h.app.CurrentID = sid
	now := time.Now().UnixMilli()
	_ = h.plugin.Registry().Store().SaveTask(domain.TaskRecord{
		ID: "t-done-r0", ParentID: sid, SessionID: "c-r0", Agent: "explore",
		Description: "历史已完成任务", State: domain.TaskDone,
		CreatedAt: now - 60000, StartedAt: now - 60000, FinishedAt: now - 30000, UpdatedAt: now - 30000,
	})
	_ = h.plugin.Registry().Store().SaveTask(domain.TaskRecord{
		ID: "t-run-r1", ParentID: sid, SessionID: "c-r1", Agent: "coder",
		Description: "本轮运行中任务", State: domain.TaskRunning,
		CreatedAt: now - 2000, StartedAt: now - 2000, UpdatedAt: now,
	})
	// 模拟用户已手动关闭右侧面板。
	h.plugin.ui.observedParent[sid] = true
	h.plugin.ui.lastActiveCount[sid] = 1
	h.plugin.manualClosed[sid] = true
	h.app.Panels.PanelOpen = false

	p := theme.Compute(false, s.RGB(37, 99, 235), 0.5)
	p.Reduced = true
	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				h.plugin.BuildTranscriptStatus(locales.In("zh-Hans"), stateplugins.TranscriptStatusReq{
					PaneID: "primary", SessionID: sid, CWD: h.wsDir, Width: 560,
					RoundIdx: 0, GroupKey: "r0", ReadTaskIDs: func() []string { return []string{"t-done-r0"} },
				})
				h.plugin.BuildTranscriptStatus(locales.In("zh-Hans"), stateplugins.TranscriptStatusReq{
					PaneID: "primary", SessionID: sid, CWD: h.wsDir, Width: 560,
					RoundIdx: 1, GroupKey: "r1", ReadTaskIDs: func() []string { return []string{"t-run-r1"} },
				})
				// 回合胶囊 ReadTaskIDs 为空时不得退化返回全会话任务。
				h.plugin.BuildTranscriptStatus(locales.In("zh-Hans"), stateplugins.TranscriptStatusReq{
					PaneID: "primary", SessionID: sid, CWD: h.wsDir, Width: 560,
					RoundIdx: 2, GroupKey: "r2", ReadTaskIDs: func() []string { return nil },
				})
			})
		})
	}, 620, 400)
	tt.Frame()
	h.plugin.bumpUI(kit.DomainPlugins)
	tt.Frame()

	if h.app.Panels.PanelOpen || !h.plugin.manualClosed[sid] {
		t.Fatalf("存在历史完成回合 r0 时刷新不得清空 manualClosed 或抢弹重开面板: open=%v manualClosed=%v", h.app.Panels.PanelOpen, h.plugin.manualClosed[sid])
	}
	assertCleanReactive(t, tt)
}
