// collapse_alignment_test.go 回归校验对齐后的非虚拟化折叠容器（待办卡、文件交付卡更多文件、上下文记忆文件、Magpie 插件目录）的平滑展开收起、输入阻断与 ReduceMotion 行为。
package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func TestTodoCardSmoothCollapseExpandAndReduceMotion(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	sess, err := h.app.Store.Create(context.Background())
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

	if !h.tester.HasText("实现核心逻辑") {
		t.Fatalf("待办卡默认应展开并显示条目，画面=%q", h.tester.Texts())
	}

	// 正常动效下点击收起：55ms 途中内容仍在，320ms 落定后彻底卸载。
	if err := h.tester.Click("待办清单 1/2"); err != nil {
		t.Fatalf("点击待办卡标题收起失败: %v", err)
	}
	h.tester.Advance(55 * time.Millisecond)
	h.tester.Frame()
	if !h.tester.HasText("实现核心逻辑") {
		t.Fatal("待办卡收起 55ms 途中列表内容不应瞬间卸载")
	}
	h.tester.Advance(300 * time.Millisecond)
	h.tester.Frame()
	if h.tester.HasText("实现核心逻辑") {
		t.Fatal("待办卡收起 355ms 后列表内容应彻底卸载")
	}

	// ReduceMotion=on 时单帧展开与收起。
	h.app.Prefs.ReduceMotion = "on"
	h.tester.Frame()
	if err := h.tester.Click("待办清单 1/2"); err != nil {
		t.Fatalf("ReduceMotion=on 展开待办卡失败: %v", err)
	}
	if !h.tester.HasText("实现核心逻辑") {
		t.Fatal("ReduceMotion=on 时展开待办卡应单帧到位")
	}
	if err := h.tester.Click("待办清单 1/2"); err != nil {
		t.Fatalf("ReduceMotion=on 收起待办卡失败: %v", err)
	}
	if h.tester.HasText("实现核心逻辑") {
		t.Fatal("ReduceMotion=on 时收起待办卡应单帧卸载")
	}
}

func TestDeliveryCardExpandFooterSmoothCollapseAndInertOnClose(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	cwd := t.TempDir()

	sess, err := h.app.Store.Create(context.Background())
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
			{Id: 2, Seq: 1, Text: "已修改 5 个文件。", Done: true, ToolCalls: toolCalls},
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
	if h.app.PanelOpen {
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

func TestContextPopoverMemoryFilesSmoothCollapse(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	s, err := h.store.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	memA := filepath.Join(dir, "AGENTS.md")
	memB := filepath.Join(dir, "CLAUDE.md")
	if err := os.WriteFile(memA, []byte("# A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(memB, []byte("# B\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	view := &state.SessionView{
		Id:            s.ID,
		GroupExpanded: map[string]bool{},
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "分析上下文", Done: true, CreatedAt: time.Now()},
			{
				Id: 2, Seq: 1, Mine: false, Text: "完成。", Done: true,
				CreatedAt: time.Now(), FinishedAt: time.Now(),
				Usage: &llm.Usage{Input: 4000, Output: 500, Total: 4500},
			},
		},
		ContextEstimate: &session.ContextEstimate{
			SystemPrompt: 900,
			Conventions:  1200,
			Tools:        800,
			Messages:     1100,
			MemoryFiles: []session.MemoryFileToken{
				{Path: memA, Kind: "conventions", Chars: 1000, Tokens: 300},
				{Path: memB, Kind: "conventions", Chars: 800, Tokens: 200},
			},
		},
	}
	h.app.Views[s.ID] = view
	h.app.CurrentID = s.ID
	h.app.ModelIdx = 0
	h.settle()
	h.app.ContextMenuOpen = true
	h.tester.Advance(300 * time.Millisecond)
	h.settle()

	m := locales.In("zh")
	toggleLabel := m.ContextSegMemoryFiles() + " " + m.ContextMemoryFileCount(2)
	spanY := func() float32 {
		tRect, ok1 := h.tester.Find(toggleLabel)
		fRect, ok2 := h.tester.Find(m.ContextSegFree())
		if !ok1 || !ok2 {
			t.Fatalf("找不到记忆文件开关或「剩余」行（ok1=%v ok2=%v），画面=%q", ok1, ok2, h.tester.Texts())
		}
		return fRect.Y - tRect.Y
	}
	// 上下文浮层顶置锚定（底边固定、顶边向上长高），因此量测开关行与下方「剩余」行的间距变化。
	spanBefore := spanY()
	if err := h.tester.Click(toggleLabel); err != nil {
		t.Fatalf("点击展开记忆文件失败: %v", err)
	}
	h.tester.Advance(55 * time.Millisecond)
	h.tester.Frame()
	spanMid := spanY()
	h.tester.Advance(300 * time.Millisecond)
	h.tester.Frame()
	spanOpen := spanY()
	if !(spanMid > spanBefore+2 && spanMid < spanOpen-2) {
		t.Fatalf("展开 55ms 时记忆文件区应处于平滑长高中段：before=%.1f mid=%.1f open=%.1f", spanBefore, spanMid, spanOpen)
	}
	if !h.tester.HasText("AGENTS.md") || !h.tester.HasText("CLAUDE.md") {
		t.Fatalf("展开后应显示两条记忆文件，画面=%q", h.tester.Texts())
	}

	// 收起并校验间距恢复原值。
	if err := h.tester.Click(toggleLabel); err != nil {
		t.Fatalf("点击收起记忆文件失败: %v", err)
	}
	h.tester.Advance(55 * time.Millisecond)
	h.tester.Frame()
	if !h.tester.HasText("AGENTS.md") {
		t.Fatal("收起 55ms 途中记忆文件不应瞬间卸载")
	}
	h.tester.Advance(300 * time.Millisecond)
	h.tester.Frame()
	if h.tester.HasText("AGENTS.md") {
		t.Fatal("收起落定后记忆文件应卸载")
	}
	spanClosed := spanY()
	if math.Abs(float64(spanClosed-spanBefore)) > 1 {
		t.Fatalf("收起落定后间距应回到初始值：got=%.1f want=%.1f", spanClosed, spanBefore)
	}
}

func TestSettingsMagpieSetupDisclosureHoverAndSmoothCollapse(t *testing.T) {
	h := newHarness(t)
	h.tester.SetDark(false)
	h.app.setGateway(testGateway)
	h.app.SettingsOpen = true
	h.app.SettingsSection = secModels
	h.app.SettingsModels.SelectedID = state.MagpieVirtualProviderID
	h.app.SettingsModels.SetupExpanded = false
	h.settle()

	m := locales.In("zh")
	agentDir := magpie.AgentDir(h.app.DataDir)
	dirRect, ok := h.tester.Find(agentDir)
	if !ok {
		t.Fatalf("找不到 Magpie 插件目录折叠行 %q，画面=%q", agentDir, h.tester.Texts())
	}

	// 悬停时不铺整行灰底、箭头平滑变深（对齐请求重试手风琴）。
	bgX := int(dirRect.X + dirRect.W*0.55)
	bgY := int(dirRect.Y - 4)
	bgBefore := h.tester.Image().RGBAAt(bgX, bgY)
	chevRect := image.Rect(int(dirRect.X+dirRect.W)+4, int(dirRect.Y+dirRect.H/2)-10, int(dirRect.X+dirRect.W)+26, int(dirRect.Y+dirRect.H/2)+10)
	chevBefore := regionPix(h.tester.Image(), chevRect)

	h.tester.Move(dirRect.X+dirRect.W*0.5, dirRect.Y+dirRect.H/2)
	h.tester.Advance(220 * time.Millisecond)
	h.tester.Frame()
	bgHover := h.tester.Image().RGBAAt(bgX, bgY)
	chevAfter := regionPix(h.tester.Image(), chevRect)
	if bgHover != bgBefore {
		t.Fatalf("Magpie 目录折叠行悬停不应铺底色：before=%v hover=%v", bgBefore, bgHover)
	}
	if bytes.Equal(chevBefore, chevAfter) {
		t.Fatal("Magpie 目录折叠行悬停时右侧箭头应有可见的变深反馈")
	}

	// 点击平滑展开再收起。
	h.tester.ClickAt(dirRect.X+dirRect.W*0.5, dirRect.Y+dirRect.H/2)
	h.tester.Advance(320 * time.Millisecond)
	h.tester.Frame()
	if !h.tester.HasText(m.SettingsModelsCopyPath()) {
		t.Fatalf("展开后应露出复制路径按钮 %q，画面=%q", m.SettingsModelsCopyPath(), h.tester.Texts())
	}
	h.tester.ClickAt(dirRect.X+dirRect.W*0.5, dirRect.Y+dirRect.H/2)
	h.tester.Advance(55 * time.Millisecond)
	h.tester.Frame()
	if !h.tester.HasText(m.SettingsModelsCopyPath()) {
		t.Fatal("收起 55ms 途中目录内容不应瞬间消失")
	}
	h.tester.Advance(300 * time.Millisecond)
	h.tester.Frame()
	if h.tester.HasText(m.SettingsModelsCopyPath()) {
		t.Fatal("收起落定后目录内容应彻底卸载")
	}
}
