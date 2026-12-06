// collapse_alignment_test.go 回归校验对齐后的非虚拟化折叠容器（待办卡、文件交付卡更多文件、上下文记忆文件）的平滑展开收起、输入阻断与 ReduceMotion 行为。
package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func TestTodoCardSmoothCollapseExpandAndReduceMotion(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	sess, err := h.app.RT.Store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	h.app.Sessions = []session.Summary{sess}

	todoDet, _ := json.Marshal(workflow.TodoDetails{
		Todos: []workflow.TodoItem{
			{ID: "1", Content: "完成设计文档", Status: workflow.TodoCompleted},
			{ID: "2", Content: "实现核心逻辑", Status: workflow.TodoInProgress},
		},
	})
	h.app.Views[sess.ID] = &state.SessionView{
		Id: sess.ID,
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "帮我规划任务", Done: true},
			{
				Id: 2, Seq: 1, Text: "已生成待办。", Done: true,
				ToolCalls: []*state.ToolCallEntry{
					{Id: "tc-todo", Name: "todo_write", Done: true, Details: todoDet},
				},
			},
		},
	}
	h.app.CurrentID = sess.ID
	h.settle()

	if !h.tester.HasText("完成设计文档") || !h.tester.HasText("停在 · 实现核心逻辑") {
		t.Fatalf("待办卡默认应展开并显示动态标题与列表条目，画面=%q", h.tester.Texts())
	}

	const todoHeadLabel = "停在 · 实现核心逻辑 1/2"
	// 正常动效下点击收起：55ms 途中内容仍在，320ms 落定后彻底卸载（标题仍保留当前停在步骤）。
	if err := h.tester.Click(todoHeadLabel); err != nil {
		t.Fatalf("点击待办卡标题收起失败: %v", err)
	}
	h.tester.Advance(55 * time.Millisecond)
	h.tester.Frame()
	if !h.tester.HasText("完成设计文档") {
		t.Fatal("待办卡收起 55ms 途中列表内容不应瞬间卸载")
	}
	h.tester.Advance(300 * time.Millisecond)
	h.tester.Frame()
	if h.tester.HasText("完成设计文档") {
		t.Fatal("待办卡收起 355ms 后列表内容应彻底卸载")
	}

	// ReduceMotion=on 时单帧展开与收起。
	h.app.Prefs.ReduceMotion = "on"
	h.tester.Frame()
	if err := h.tester.Click(todoHeadLabel); err != nil {
		t.Fatalf("ReduceMotion=on 展开待办卡失败: %v", err)
	}
	if !h.tester.HasText("完成设计文档") {
		t.Fatal("ReduceMotion=on 时展开待办卡应单帧到位")
	}
	if err := h.tester.Click(todoHeadLabel); err != nil {
		t.Fatalf("ReduceMotion=on 收起待办卡失败: %v", err)
	}
	if h.tester.HasText("完成设计文档") {
		t.Fatal("ReduceMotion=on 时收起待办卡应单帧卸载")
	}
}

func TestDeliveryCardExpandFooterSmoothCollapseAndInertOnClose(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	cwd := t.TempDir()

	sess, err := h.app.RT.Store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	sess.CWD = cwd
	sess.Title = "多文件交付测试"
	h.app.Sessions = []session.Summary{sess}

	mgr := h.app.AgentRuntime.Workflow.FileChanges
	toolCalls := make([]*state.ToolCallEntry, 0, 5)
	for i := 1; i <= 5; i++ {
		relPath := fmt.Sprintf("pkg/file%d.go", i)
		absPath := filepath.Join(cwd, relPath)
		if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(absPath, []byte("package pkg\n"), 0o644); err != nil {
			t.Fatalf("write before: %v", err)
		}
		rel, beforePtr, beforeStat, warn, err := mgr.CaptureBeforeToolWrite(absPath, "")
		if err != nil {
			t.Fatalf("capture before: %v", err)
		}
		after := fmt.Sprintf("package pkg\n// change %d\n", i)
		if err := os.WriteFile(absPath, []byte(after), 0o644); err != nil {
			rel()
			t.Fatalf("write after: %v", err)
		}
		ref := mgr.RecordAfterToolWrite(sess.ID, cwd, absPath, beforePtr, beforeStat, after, warn)
		rel()
		toolCalls = append(toolCalls, &state.ToolCallEntry{
			Id: fmt.Sprintf("call-%d", i), Name: "write", Done: true, Changes: ref,
		})
	}

	view := &state.SessionView{
		Id: sess.ID,
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "修改五个文件", Done: true},
			{Id: 2, Seq: 1, Done: true, ToolCalls: toolCalls},
			{Id: 3, Seq: 2, Text: "已修改 5 个文件。", Done: true},
		},
	}
	h.app.Views[sess.ID] = view
	h.app.CurrentID = sess.ID
	h.settle()
	h.applyUntil("等待 5 文件交付卡异步摘要加载", func() bool {
		if h.app.AgentRuntime.Workflow.Delivery == nil {
			return false
		}
		for _, e := range h.app.AgentRuntime.Workflow.Delivery.Entries {
			if e != nil && len(e.Summary.Files) == 5 && e.PendingSig == "" {
				return true
			}
		}
		return false
	})
	h.settle()

	m := locales.In("zh")
	expandText := m.DeliveryShowMoreFiles(2)
	collapseText := m.DeliveryCollapseFiles()
	footClosed, ok := h.tester.Find(expandText)
	if !ok {
		t.Fatalf("找不到交付卡底部展开按钮 %q，画面=%q", expandText, h.tester.Texts())
	}
	if h.tester.HasText("file5.go") {
		t.Fatal("折叠态不应显示第 5 个文件")
	}

	// 展开：55ms 时底部按钮处于平滑下移中段，355ms 后落定且露出第 5 个文件。
	if err := h.tester.Click(expandText); err != nil {
		t.Fatalf("点击展开更多文件失败: %v", err)
	}
	h.tester.Advance(55 * time.Millisecond)
	h.tester.Frame()
	footMid, ok := h.tester.Find(collapseText)
	if !ok {
		t.Fatalf("展开中找不到底部按钮 %q", collapseText)
	}
	h.tester.Advance(300 * time.Millisecond)
	h.tester.Frame()
	footOpen, ok := h.tester.Find(collapseText)
	if !ok {
		t.Fatalf("展开落定找不到底部按钮 %q", collapseText)
	}
	if !(footMid.Y > footClosed.Y+2 && footMid.Y < footOpen.Y-2) {
		t.Fatalf("展开 55ms 时底部按钮应平滑下移：closed=%.1f mid=%.1f open=%.1f", footClosed.Y, footMid.Y, footOpen.Y)
	}
	if !h.tester.HasText("file5.go") {
		t.Fatal("展开落定后应显示 file5.go")
	}

	// 收起：55ms 时 file5.go 仍在平滑收缩中，且点击不触发打开审核面板（IgnoreInput 生效）。
	if err := h.tester.Click(collapseText); err != nil {
		t.Fatalf("点击收起更多文件失败: %v", err)
	}
	h.tester.Advance(55 * time.Millisecond)
	h.tester.Frame()
	if !h.tester.HasText("file5.go") {
		t.Fatal("收起 55ms 途中多余文件不应瞬间消失")
	}
	_ = h.tester.Click("file5.go")
	h.tester.Frame()
	if h.app.Panels.PanelOpen {
		t.Fatal("收起动画途中多余文件行不应接收点击并打开审核面板")
	}
	h.tester.Advance(300 * time.Millisecond)
	h.tester.Frame()
	if h.tester.HasText("file5.go") {
		t.Fatal("收起 355ms 后多余文件应彻底卸载")
	}
	footFinal, _ := h.tester.Find(expandText)
	if math.Abs(float64(footFinal.Y-footClosed.Y)) > 1 {
		t.Fatalf("收起落定后底部按钮应回到初始纵坐标：got=%.1f want=%.1f", footFinal.Y, footClosed.Y)
	}
}

func TestContextPopoverHoverSpotlightCrossHighlight(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	s, err := h.store.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	view := &state.SessionView{
		Id:            s.ID,
		GroupExpanded: map[string]bool{},
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "分析上下文", Done: true, CreatedAt: now},
			{
				Id: 2, Seq: 1, Mine: false, Text: "完成。", Done: true,
				CreatedAt: now, FinishedAt: now,
				Usage: &llm.Usage{Input: 3100, Output: 0, CacheRead: 481700, Total: 484800},
			},
		},
		ContextEstimate: &session.ContextEstimate{
			Messages:     449300,
			Tools:        13500,
			Conventions:  9000,
			Skills:       3700,
			SystemPrompt: 3600,
		},
	}
	h.app.Views[s.ID] = view
	h.app.CurrentID = s.ID
	h.app.Models = []state.ComposerModel{
		{Id: "magpie/big", ProviderID: "magpie", ModelID: "big", Name: "Big", ContextTokens: 512_000},
	}
	h.app.ModelIdx = 0
	h.settle()
	h.app.Overlays.ContextMenuOpen = true
	for range 25 {
		h.tester.Advance(20 * time.Millisecond)
		h.tester.Frame()
	}
	h.settle()

	m := locales.In("zh")
	msgRect, ok1 := h.tester.Find(m.ContextSegMessages())
	rulesRect, ok2 := h.tester.Find(m.ContextSegMemoryFiles())
	cacheRect, ok3 := h.tester.Find(m.ContextCacheReuse())
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("找不到图例行：ok=%v/%v/%v，画面=%q", ok1, ok2, ok3, h.tester.Texts())
	}
	if h.tester.HasText(m.ContextMemoryFileCount(1)) {
		t.Fatalf("上下文弹层不应再显示多余的记忆文件折叠子行，画面=%q", h.tester.Texts())
	}

	avgRectDiff := func(a, b []uint8) float64 {
		if len(a) == 0 || len(a) != len(b) {
			return 0
		}
		var sum float64
		for i := range a {
			d := int(a[i]) - int(b[i])
			if d < 0 {
				d = -d
			}
			sum += float64(d)
		}
		return sum / float64(len(a))
	}
	sampleRegion := func(x, y, w, hh int) []uint8 {
		img := h.tester.Image()
		var out []uint8
		for yy := y; yy < y+hh; yy++ {
			for xx := x; xx < x+w; xx++ {
				px := img.RGBAAt(xx, yy)
				out = append(out, px.R, px.G, px.B)
			}
		}
		return out
	}

	// 1. 记录静息态像素，再悬停「规则」行并等待平滑过渡收敛：同区「对话消息」应明显变暗，下方缓存区保持不变。
	restMsgPx := sampleRegion(int(msgRect.X), int(msgRect.Y), int(msgRect.W), int(msgRect.H))
	restCachePx := sampleRegion(int(cacheRect.X), int(cacheRect.Y), int(cacheRect.W), int(cacheRect.H))

	h.tester.Move(rulesRect.X+rulesRect.W/2, rulesRect.Y+rulesRect.H/2)
	h.tester.Advance(240 * time.Millisecond)
	h.settle()

	hoverMsgPx := sampleRegion(int(msgRect.X), int(msgRect.Y), int(msgRect.W), int(msgRect.H))
	hoverCachePx := sampleRegion(int(cacheRect.X), int(cacheRect.Y), int(cacheRect.W), int(cacheRect.H))

	if diff := avgRectDiff(restMsgPx, hoverMsgPx); diff < 8 {
		t.Fatalf("悬停「规则」时同区非聚焦行「对话消息」应明显压暗（像素差=%.2f）", diff)
	}
	if diff := avgRectDiff(restCachePx, hoverCachePx); diff > 1.5 {
		t.Fatalf("悬停上方分段行时下方缓存复用区焦点应独立不受压暗（像素差=%.2f）", diff)
	}

	// 2. 移出浮层后应恢复静息态像素。
	h.tester.Move(2, 2)
	h.tester.Advance(240 * time.Millisecond)
	h.settle()
	resetMsgPx := sampleRegion(int(msgRect.X), int(msgRect.Y), int(msgRect.W), int(msgRect.H))
	if diff := avgRectDiff(restMsgPx, resetMsgPx); diff > 1.5 {
		t.Fatalf("移出悬停后「对话消息」应恢复静息态亮度（像素差=%.2f）", diff)
	}
}
