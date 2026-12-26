// docked_plan_layout_test.go 验证多回合对话布局顺序、子智能体单行摘要、右上角概览浮卡与停靠计划卡宽窄屏自适应切换：
//  1. 历史与最新回合严格按「正文/工具 → 子智能体胶囊 → 操作栏」排序，单栏宽度与输入框严丝合缝对齐；
//  2. 跨新用户回合重置计划 Goal、不误标「由 Agent 新增」、隐藏冗余未完成提示行；
//  3. 宽屏下概览浮卡与执行态 Task Plan 停靠在右侧独立栏（支持折叠与插件子菜单 Esc 分层关闭）；
//  4. 窄屏或展开右侧详情面板时，Task Plan 无缝回落至输入框正上方停靠区且零压盖、零双卡重影。
package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func dumpLayoutRetinaPNG(t *testing.T, h *harness, dir, name string) {
	t.Helper()
	if strings.TrimSpace(dir) == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	h.tester.SetScale(2)
	h.tester.Frame()
	var buf bytes.Buffer
	if err := png.Encode(&buf, h.tester.Image()); err != nil {
		t.Fatalf("encode png %s: %v", name, err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write png %s: %v", name, err)
	}
	h.tester.SetScale(1)
	h.tester.Frame()
}

func seedMultiRoundPlanSession(t *testing.T, h *harness) (*session.Summary, *state.SessionView, *delivery.TaskLedger) {
	t.Helper()
	_ = attachContractPluginsForCollabE2E(t, h)
	sess, err := h.app.RT.Data.Store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	sess.Title = "多回合布局与停靠计划核验"
	h.app.ReplaceSessionList([]session.Summary{sess})

	ledger := h.app.RT.Collab.Tasks()
	if ledger == nil {
		t.Fatal("未初始化宿主 TaskLedger")
	}

	now := time.Now()
	r1Tasks := []struct {
		id, agent, title string
	}{
		{"r1-sa-1", "explore", "Vue 3 组件库路由与状态管理重构方案深度审计"},
		{"r1-sa-2", "review", "Vite 构建产物分包体积与 Tree-Shaking 分析"},
		{"r1-sa-3", "general", "TypeScript 严格类型边界与泛型推导排查"},
		{"r1-sa-4", "explore", "移动端暗黑主题对比度与可读性体检"},
		{"r1-sa-5", "review", "国际化多语言文案键一致性核验"},
		{"r1-sa-6", "general", "虚拟长列表滚动帧率与内存驻留压测"},
		{"r1-sa-7", "explore", "前端安全策略与外部链接白名单校验"},
	}
	r1ToolCalls := make([]*state.ToolCallEntry, 0, len(r1Tasks))
	for i, tc := range r1Tasks {
		callID := "call-" + tc.id
		childSess := "child-" + tc.id
		inRaw, _ := json.Marshal(map[string]any{"agent": tc.agent, "description": tc.title})
		r1ToolCalls = append(r1ToolCalls, &state.ToolCallEntry{
			Id: callID, Name: "task", Input: inRaw, Summary: tc.title, Done: true, Status: "done",
		})
		_ = ledger.UpsertMemory(delivery.TaskRecord{
			ID: tc.id, ParentSessionID: sess.ID, ChildSessionID: childSess, ToolCallID: callID,
			Agent: tc.agent, Description: tc.title, State: delivery.TaskDone,
			CreatedAt: now.Add(-4 * time.Minute).UnixMilli(), StartedAt: now.Add(-4 * time.Minute).UnixMilli(),
			FinishedAt: now.Add(-3*time.Minute + time.Duration(i)*time.Second).UnixMilli(),
		})
		attachTestSessionView(&h.app.App, childSess, &state.SessionView{Id: childSess})
	}

	// 第 2 回合 2 只子智能体（用于检验第 2 轮胶囊位于第 2 轮正文之下、第 2 轮操作栏之上）。
	r2Call1, r2Call2 := "call-r2-sa-1", "call-r2-sa-2"
	inR2A, _ := json.Marshal(map[string]any{"agent": "review", "description": "复核极简宽屏单栏 760px 布局对齐精度"})
	inR2B, _ := json.Marshal(map[string]any{"agent": "general", "description": "复核底部停靠计划卡默认收起与零压盖留白"})
	_ = ledger.UpsertMemory(delivery.TaskRecord{
		ID: "r2-sa-1", ParentSessionID: sess.ID, ChildSessionID: "child-r2-sa-1", ToolCallID: r2Call1,
		Agent: "review", Description: "复核极简宽屏单栏 760px 布局对齐精度", State: delivery.TaskDone,
		CreatedAt: now.Add(-30 * time.Second).UnixMilli(), StartedAt: now.Add(-30 * time.Second).UnixMilli(), FinishedAt: now.Add(-12 * time.Second).UnixMilli(),
	})
	_ = ledger.UpsertMemory(delivery.TaskRecord{
		ID: "r2-sa-2", ParentSessionID: sess.ID, ChildSessionID: "child-r2-sa-2", ToolCallID: r2Call2,
		Agent: "general", Description: "复核底部停靠计划卡默认收起与零压盖留白", State: delivery.TaskDone,
		CreatedAt: now.Add(-28 * time.Second).UnixMilli(), StartedAt: now.Add(-28 * time.Second).UnixMilli(), FinishedAt: now.Add(-10 * time.Second).UnixMilli(),
	})
	attachTestSessionView(&h.app.App, "child-r2-sa-1", &state.SessionView{Id: "child-r2-sa-1"})
	attachTestSessionView(&h.app.App, "child-r2-sa-2", &state.SessionView{Id: "child-r2-sa-2"})

	// 第 1 轮旧计划（跨回合前），随后在第 2 轮创建完全不同的新计划（检验 Goal 重置与 0 误标「由 Agent 新增」）。
	r1TodoRaw, _ := json.Marshal(workflow.TodoDetails{
		Goal: "第一轮旧计划：初始化工程脚手架",
		Todos: []workflow.TodoItem{
			{ID: "r1-s1", Content: "初始化基础目录结构", Status: workflow.TodoCompleted, DurationSec: 8},
			{ID: "r1-s2", Content: "生成首轮巡检报告", Status: workflow.TodoCompleted, DurationSec: 9},
		},
	})
	r2TodoRaw, _ := json.Marshal(workflow.TodoDetails{
		Goal: "第二轮：极简排版收紧与性能压测",
		Todos: []workflow.TodoItem{
			{ID: "r2-s1", Content: "收紧宽屏对话与输入区最大宽度", Status: workflow.TodoCompleted, DurationSec: 5},
			{ID: "r2-s2", Content: "验证多回合子智能体胶囊与操作栏顺序", Status: workflow.TodoInProgress},
			{ID: "r2-s3", Content: "导出双主题 2x 整屏视觉验收截图", Status: workflow.TodoPending},
		},
	})

	view := &state.SessionView{
		Id: sess.ID,
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Done: true, Text: "第一轮：请并发派出 7 只子智能体全面审计前端工程。"},
			{
				Id: 2, Seq: 1, Done: true, ModelID: "claude-sonnet",
				Text:      "正在并发派发 7 只子智能体分别检查路由、分包、类型、暗色对比度、国际化、虚拟列表与安全策略。",
				ToolCalls: append(r1ToolCalls, &state.ToolCallEntry{Id: "tc-todo-r1", Name: "todo_write", Done: true, Status: "done", Details: r1TodoRaw}),
			},
			{
				Id: 3, Seq: 2, Done: true, ModelID: "claude-sonnet",
				Text: "ROUND1-REPLY-ANCHOR 全部 7 只子智能体已完成前端工程体检并整理出首轮基线结论。",
			},
			{Id: 4, Seq: 3, Mine: true, Done: true, Text: "第二轮：开始按极简规范收紧单栏宽度并复核计划卡落位。"},
			{
				Id: 5, Seq: 4, Done: true, ModelID: "claude-sonnet",
				Text: "已派发 2 只子智能体复核单栏收紧与底部停靠留白，并更新第 2 轮执行计划。",
				ToolCalls: []*state.ToolCallEntry{
					{Id: r2Call1, Name: "task", Input: inR2A, Summary: "复核极简宽屏单栏 760px 布局对齐精度", Done: true, Status: "done"},
					{Id: r2Call2, Name: "task", Input: inR2B, Summary: "复核底部停靠计划卡默认收起与零压盖留白", Done: true, Status: "done"},
					{Id: "tc-todo-r2", Name: "todo_write", Done: true, Status: "done", Details: r2TodoRaw},
				},
			},
			{
				Id: 6, Seq: 5, Done: true, ModelID: "claude-sonnet",
				Text: "ROUND2-REPLY-ANCHOR 已完成宽屏单栏收紧与多回合顺序校准，正在推进第 2 轮复核计划。",
			},
		},
	}
	attachTestSessionView(&h.app.App, sess.ID, view)
	h.app.CommitActiveSession(sess.ID)
	h.app.SyncStageNav()
	h.setPanelOpen(false)
	h.app.AgentRuntime.Workflow.EnsureInit()
	// 模拟真实多轮过程：第 1 轮先同步了旧计划，第 2 轮再同步新计划（旧实现会残留旧 Goal 并把新步骤全标 AddedByAgent）。
	h.app.AgentRuntime.Workflow.Plans.SyncFromToolDone(sess.ID, "第一轮旧计划：初始化工程脚手架", "todo_write", r1TodoRaw, nil)
	h.app.AgentRuntime.Workflow.Plans.SyncFromToolDone(sess.ID, "第二轮：极简排版收紧与性能压测", "todo_write", r2TodoRaw, nil)
	notifyTestChatSignals(&h.app.App)
	h.app.Signals.Notify()
	h.settle()
	return &sess, view, ledger
}

func TestLayoutOrderSubagentRowsDockedPlanAndCrossTurnReset(t *testing.T) {
	h := newSplitE2EHarness(t)
	h.app.Prefs.SetWideChat(false)
	h.app.Prefs.SetTheme("light")
	h.tester.Resize(1440, 1080)
	h.settle()

	sess, view, ledger := seedMultiRoundPlanSession(t, h)
	dumpDir := os.Getenv("PLUME_DUMP_008_PNG")

	// 1. 验证 7 只并发子智能体通过纯契约 NativeViewSummaryCard 呈现紧凑摘要单行（标题完整无挤压、无历史杂音）。
	r1RowAcc, ok := h.tester.AccessByRole(ui.RoleButton, "explore · Vue 3 组件库路由与状态管理重构方案深度审计")
	if !ok {
		t.Fatalf("未找到纯契约子智能体摘要单行，texts=%q", h.tester.Texts())
	}
	if r1RowAcc.Bounds.H > 46 {
		t.Fatalf("子智能体摘要头行应保持紧凑单行，不应膨胀为大卡片：bounds=%+v", r1RowAcc.Bounds)
	}
	if r1RowAcc.Bounds.W < 260 {
		t.Fatalf("子智能体长标题宽度过窄（疑似被右侧状态杂音挤压截断）：bounds=%+v", r1RowAcc.Bounds)
	}
	for _, banned := range []string{"已完成 · 运行了", "次调用", "计划还有", "第一轮旧计划：初始化工程脚手架"} {
		if h.tester.HasText(banned) {
			t.Fatalf("主会话画面中不应出现已清除的杂音/重复提示/旧轮计划 %q，texts=%q", banned, h.tester.Texts())
		}
	}

	// 2. 验证第 2 轮计划卡：1440px 宽屏空间充足时停靠于右上角独立右栏，显示新 Goal 且与主对话/输入框 0px 压盖。
	if !h.tester.HasText("第二轮：极简排版收紧与性能压测") {
		t.Fatalf("跨新回合后计划卡必须显示第 2 轮全新 Goal，texts=%q", h.tester.Texts())
	}
	if !h.tester.HasText("验证多回合子智能体胶囊与操作栏顺序") {
		t.Fatalf("执行态计划卡应直呈步骤列表，texts=%q", h.tester.Texts())
	}
	planHeadRect, ok := h.tester.Find("第二轮：极简排版收紧与性能压测")
	if !ok {
		t.Fatalf("未定位到计划卡顶栏，texts=%q", h.tester.Texts())
	}
	composerRect := h.app.ActivePane().Composer.ComposerHandle.Bounds()
	if planHeadRect.X < composerRect.X+composerRect.W-2 {
		t.Fatalf("1440px 宽屏空间充足时计划卡应停靠右上角独立栏且不压盖输入框：planHead=%+v composer=%+v", planHeadRect, composerRect)
	}

	// 3. 验证宽屏 1440px 主对话列舒适最大宽度（760px）与水平对齐。
	if math.Abs(float64(composerRect.W-kit.ContentMaxWidth)) > 2 {
		t.Fatalf("1440px 标准单栏输入框宽度应收紧至 ContentMaxWidth(%.0f)，实际=%+v", kit.ContentMaxWidth, composerRect)
	}

	// 4. 严格校验两回合的垂直几何顺序与零压盖：
	//    第 1 回合：正文 < 第 1 回合胶囊 < 第 1 回合操作栏
	//    第 2 回合：正文 < 第 2 回合胶囊 < 第 2 回合操作栏 < 输入框，且 0px 压盖。
	var statusRects, copyRects []ui.Rect
	r1ReplyRect, ok := h.tester.Find("ROUND1-REPLY-ANCHOR 全部 7 只子智能体已完成前端工程体检并整理出首轮基线结论。")
	if !ok {
		t.Fatalf("未找到第 1 回合正文锚点，texts=%q", h.tester.Texts())
	}
	r2ReplyRect, ok := h.tester.Find("ROUND2-REPLY-ANCHOR 已完成宽屏单栏收紧与多回合顺序校准，正在推进第 2 轮复核计划。")
	if !ok {
		t.Fatalf("未找到第 2 回合正文锚点，texts=%q", h.tester.Texts())
	}
	for _, acc := range h.tester.AccessAll() {
		if acc.Role == ui.RoleRegion && (acc.Name == "子智能体状态" || acc.Name == "Agent status") && acc.Bounds.H > 0 {
			statusRects = append(statusRects, acc.Bounds)
		}
		if acc.Role == ui.RoleButton && acc.Name == "复制" && acc.Bounds.H > 0 &&
			acc.Bounds.Y > r1ReplyRect.Y && math.Abs(float64(acc.Bounds.X-r1ReplyRect.X)) < 40 {
			copyRects = append(copyRects, acc.Bounds)
		}
	}
	if len(statusRects) < 1 || len(copyRects) < 1 {
		t.Fatalf("应存在可见子智能体胶囊与操作栏按钮：status=%d copy=%d texts=%q", len(statusRects), len(copyRects), h.tester.Texts())
	}
	if len(statusRects) < 2 || len(copyRects) < 2 {
		t.Fatalf("1440x1080 视口下两回合均应完整呈现胶囊与操作栏：status=%d copy=%d", len(statusRects), len(copyRects))
	}
	if statusRects[0].Y <= r1ReplyRect.Y {
		t.Fatalf("历史回合子智能体胶囊应位于第 1 回合正文下方：r1Reply=%+v r1Status=%+v", r1ReplyRect, statusRects[0])
	}
	if copyRects[0].Y < statusRects[0].Y+statusRects[0].H-2 {
		t.Fatalf("历史回合操作栏必须位于历史回合胶囊之下：r1Status=%+v r1Copy=%+v", statusRects[0], copyRects[0])
	}
	lastStatus := statusRects[len(statusRects)-1]
	lastCopy := copyRects[len(copyRects)-1]
	if lastStatus.Y <= r2ReplyRect.Y {
		t.Fatalf("最新回合子智能体胶囊应位于正文下方：reply=%+v status=%+v", r2ReplyRect, lastStatus)
	}
	if lastCopy.Y < lastStatus.Y+lastStatus.H-2 {
		t.Fatalf("最新回合操作栏必须位于子智能体胶囊之下（严禁倒置）：status=%+v footerCopy=%+v", lastStatus, lastCopy)
	}
	if lastCopy.Y+lastCopy.H >= composerRect.Y-2 {
		t.Fatalf("最底端操作栏与底部输入框之间必须留白清晰且 0px 压盖：footerCopy=%+v composer=%+v", lastCopy, composerRect)
	}

	// 导出浅/深双主题 2× 默认态整屏截图（默认收起态停靠计划卡 + 7 只正文单行 + 双回合正确顺序 + 0px 压盖）。
	dumpLayoutRetinaPNG(t, h, dumpDir, "light-collapsed.png")
	h.app.Prefs.SetTheme("dark")
	h.app.Signals.Notify()
	h.settle()
	dumpLayoutRetinaPNG(t, h, dumpDir, "dark-collapsed.png")
	h.app.Prefs.SetTheme("light")
	h.app.Signals.Notify()
	h.settle()

	// 5. 第 2 轮无折叠停靠计划卡：验证 0 步误标「由 Agent 新增」，并切入流式运行态核验 0 压盖与 0 空白文案帧。
	if !h.tester.HasText("验证多回合子智能体胶囊与操作栏顺序") {
		t.Fatalf("第 2 轮计划卡应直呈新步骤，texts=%q", h.tester.Texts())
	}
	if h.tester.HasText("由 Agent 新增") {
		t.Fatalf("跨新用户回合创建的第 2 轮新计划绝不得将步骤误标「由 Agent 新增」，texts=%q", h.tester.Texts())
	}

	// 切为运行中态（含 1 只运行中子智能体），验证运行中胶囊底边高于展开态停靠计划卡顶边（0px 压盖）。
	_ = ledger.UpsertMemory(delivery.TaskRecord{
		ID: "r2-sa-2", ParentSessionID: sess.ID, ChildSessionID: "child-r2-sa-2", ToolCallID: "call-r2-sa-2",
		Agent: "general", Description: "复核底部停靠计划卡默认收起与零压盖留白", State: delivery.TaskRunning,
		CreatedAt: time.Now().Add(-20 * time.Second).UnixMilli(), StartedAt: time.Now().Add(-20 * time.Second).UnixMilli(),
	})
	view.Cancel = func() {}
	view.Messages[len(view.Messages)-1].Done = false
	notifyTestChatSignals(&h.app.App)
	h.app.Signals.Notify()
	h.applyUntil("活跃子智能体由 0 → 1 时自动展开右侧子 Agent 面板", func() bool {
		_, ok := h.findPanelTab(state.PanelTabKind(prefs.CanonicalPanelKindSubagents))
		return h.app.panelCtrl.IsPanelOpen() && ok
	})
	h.tester.Advance(160 * time.Millisecond)
	h.tester.Frame()
	expandedPlanHead, ok := h.tester.Find("第二轮：极简排版收紧与性能压测")
	if !ok {
		t.Fatalf("展开并运行态下未定位到停靠计划卡顶栏")
	}
	var liveStatus ui.Rect
	for _, acc := range h.tester.AccessAll() {
		if acc.Role == ui.RoleRegion && (acc.Name == "子智能体状态" || acc.Name == "Agent status") && acc.Bounds.Y > liveStatus.Y {
			liveStatus = acc.Bounds
		}
	}
	if liveStatus.H <= 0 {
		t.Fatalf("运行态下应渲染底部活跃子智能体胶囊")
	}
	liveCompRect := h.app.ActivePane().Composer.ComposerHandle.Bounds()
	// 运行中子智能体由 0 → 1 自动展开右侧子 Agent 面板，对话舞台收窄后计划卡无缝回落至输入框正上方且与活跃胶囊零压盖。
	if !h.app.panelCtrl.IsPanelOpen() {
		t.Fatalf("活跃子智能体由 0 → 1 时应自动展开右侧子 Agent 面板")
	}
	if expandedPlanHead.Y+expandedPlanHead.H > liveCompRect.Y+1 {
		t.Fatalf("右侧面板展开后回落计划卡应位于底部输入框正上方且零压盖：planHead=%+v composer=%+v", expandedPlanHead, liveCompRect)
	}
	if liveStatus.Y+liveStatus.H >= expandedPlanHead.Y-1 {
		t.Fatalf("流式运行态下底部活跃胶囊不得被回落停靠计划卡压盖：liveStatus=%+v expandedPlanHead=%+v", liveStatus, expandedPlanHead)
	}

	dumpLayoutRetinaPNG(t, h, dumpDir, "light-plan-expanded-and-streaming.png")
	h.app.Prefs.SetTheme("dark")
	h.app.Signals.Notify()
	h.tester.Advance(160 * time.Millisecond)
	h.tester.Frame()
	dumpLayoutRetinaPNG(t, h, dumpDir, "dark-plan-expanded-and-streaming.png")

	// 6. 验证关闭右侧面板并缩窄至 920px 时计划卡依然稳居输入框正上方且与底部活跃胶囊零压盖。
	h.setPanelOpen(false)
	h.app.Prefs.SetTheme("light")
	h.tester.Resize(920, 1080)
	h.app.Signals.Notify()
	h.settle()
	narrowPlanHead, ok := h.tester.Find("第二轮：极简排版收紧与性能压测")
	if !ok {
		t.Fatalf("窄屏回落态下未定位到底部停靠计划卡顶栏")
	}
	narrowCompRect := h.app.ActivePane().Composer.ComposerHandle.Bounds()
	if narrowPlanHead.Y+narrowPlanHead.H > narrowCompRect.Y+1 {
		t.Fatalf("窄屏回落计划卡应位于输入框正上方且零压盖：planHead=%+v composer=%+v", narrowPlanHead, narrowCompRect)
	}
	var narrowLiveStatus ui.Rect
	for _, acc := range h.tester.AccessAll() {
		if acc.Role == ui.RoleRegion && (acc.Name == "子智能体状态" || acc.Name == "Agent status") && acc.Bounds.Y > narrowLiveStatus.Y {
			narrowLiveStatus = acc.Bounds
		}
	}
	if narrowLiveStatus.H > 0 && narrowLiveStatus.Y+narrowLiveStatus.H >= narrowPlanHead.Y-1 {
		t.Fatalf("窄屏流式态下底部活跃胶囊不得被底部停靠计划卡压盖：liveStatus=%+v planHead=%+v", narrowLiveStatus, narrowPlanHead)
	}

	// 7. 验证 WideChat=true 宽屏单栏收紧至 ContentWideMaxWidth(960px)，以及点击无边框子智能体单行直达右侧详情面板。
	h.tester.Resize(1680, 1080)
	view.Cancel = nil
	view.Messages[len(view.Messages)-1].Done = true
	h.setPanelOpen(false)
	h.app.Prefs.SetTheme("light")
	h.app.Prefs.SetWideChat(true)
	notifyTestChatSignals(&h.app.App)
	h.app.Signals.Notify()
	h.settle()
	wideCompRect := h.app.ActivePane().Composer.ComposerHandle.Bounds()
	if math.Abs(float64(wideCompRect.W-kit.ContentWideMaxWidth)) > 2 {
		t.Fatalf("WideChat=true 宽屏下输入框宽度应收紧至 ContentWideMaxWidth(%.0f)，实际=%+v", kit.ContentWideMaxWidth, wideCompRect)
	}

	if err := h.tester.Click("review · 复核极简宽屏单栏 760px 布局对齐精度"); err != nil {
		t.Fatalf("点击子智能体原生摘要单行失败：%v（texts=%q）", err, h.tester.Texts())
	}
	h.applyUntil("点击摘要卡「查看子智能体」直达纯契约子智能体右侧面板", func() bool {
		_, ok := h.findPanelTab(state.PanelTabKind(prefs.CanonicalPanelKindSubagents))
		return h.app.panelCtrl.IsPanelOpen() && ok
	})
	_ = fmt.Sprint(sess.ID)
}

func saveOverview015PNG(t *testing.T, dir, name string, img image.Image) {
	t.Helper()
	if dir == "" || img == nil {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建视觉截图目录失败: %v", err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("创建 PNG 失败: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("编码 PNG 失败: %v", err)
	}
}

func TestOverviewCardAndWideTaskPlanFullInteractionAnd2xVisuals(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("PLUME_015_VISUAL_DIR"))
	for _, tc := range []struct {
		name  string
		theme mygo.ThemeSource
		dark  bool
	}{
		{name: "light", theme: mygo.ThemeLight, dark: false},
		{name: "dark", theme: mygo.ThemeDark, dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.tester.Resize(1320, 840)
			if outDir != "" {
				h.tester.SetScale(2)
			}
			h.app.SetSidebarOpen(true)
			h.app.Prefs.SetSidebarWidth(220)
			h.app.Prefs.SetAutoTitle(state.BoolPtr(false))
			h.app.Prefs.SetReduceMotion("on")
			h.app.Prefs.SetPreferredEditor(kit.PreferredEditorReveal)
			appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, tc.theme)
			applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")

			cwd := t.TempDir()
			outlineFile := filepath.Join(cwd, "00-设定与大纲.md")
			ch6File := filepath.Join(cwd, "06-夜市.md")
			uploadFile := filepath.Join(cwd, "创作参考大纲.md")
			skillPath := filepath.Join(cwd, ".agents", "skills", "mygo-maintenance", "SKILL.md")
			_ = os.WriteFile(outlineFile, []byte("# 世界观设定与 20 章总大纲\n\n大雍守灯司背景与核心冲突。\n"), 0o644)
			_ = os.WriteFile(ch6File, []byte("# 第 06 章 夜市\n\n残灯微明，老灯夫低声述说往事。\n"), 0o644)
			_ = os.WriteFile(uploadFile, []byte("# 参考资料\n"), 0o644)
			_ = os.MkdirAll(filepath.Dir(skillPath), 0o755)
			_ = os.WriteFile(skillPath, []byte("# mygo-maintenance\n"), 0o644)

			now := time.Now().UnixMilli()
			todoGoal := "写完 10 万字历史玄幻《大雍守灯录》，20 章，每章约 5000 字（卷一已完成，剩 15 章）"
			todosStep1, _ := json.Marshal(workflow.TodoDetails{
				Goal: todoGoal,
				Todos: []workflow.TodoItem{
					{ID: "s1", Content: "世界观设定与 20 章总大纲", Status: workflow.TodoCompleted, DurationSec: 28},
					{ID: "s2", Content: "第 01 章 万灯熄夜", Status: workflow.TodoCompleted, DurationSec: 36},
					{ID: "s3", Content: "第 02 章 灯后之人", Status: workflow.TodoCompleted, DurationSec: 41},
					{ID: "s4", Content: "第 03 章 井中尸", Status: workflow.TodoCompleted, DurationSec: 33},
					{ID: "s5", Content: "第 04 章 文库旧档", Status: workflow.TodoCompleted, DurationSec: 33},
					{ID: "s6", Content: "第 05 章 燃灯", Status: workflow.TodoCompleted, DurationSec: 49},
					{ID: "s7", Content: "第 06 章 夜市", Status: workflow.TodoInProgress},
					{ID: "s8", Content: "第 07 章 死人灰", Status: workflow.TodoPending},
				},
			})

			seeded := seedTestSession(t, h, "历史玄幻小说创作需求", []llm.Message{
				{
					Role: llm.RoleUser,
					Content: []llm.Content{{
						Type: "text",
						Text: "请使用 $poteto-mode 结合参考资料继续推进《大雍守灯录》前六章与第七章。",
					}},
					Attachments: []llm.FileAttachment{{Name: "创作参考大纲.md", Path: uploadFile}},
					Timestamp:   now - 120000,
				},
				{
					Role: llm.RoleAssistant,
					Content: []llm.Content{
						{Type: "text", Text: "已完成世界观设定与前五章定稿，正在扩写第六章《夜市》老灯夫三处细节并核查词频。"},
						{Type: "tool_use", ID: "tc-read-skill", Name: "read", Input: json.RawMessage(`{"path":` + mustJSONStr(skillPath) + `}`)},
						{Type: "tool_use", ID: "tc-create-00", Name: "write", Input: json.RawMessage(`{"path":` + mustJSONStr(outlineFile) + `}`)},
						{Type: "tool_use", ID: "tc-todo-1", Name: "todo_write", Input: todosStep1},
						{Type: "tool_use", ID: "tc-create-06", Name: "write", Input: json.RawMessage(`{"path":` + mustJSONStr(ch6File) + `}`)},
					},
					StopReason: llm.StopToolUse,
					Timestamp:  now - 60000,
				},
				{
					Role: llm.RoleUser,
					Content: []llm.Content{
						{Type: "tool_result", ToolUseID: "tc-read-skill", Result: "loaded skill"},
						{Type: "tool_result", ToolUseID: "tc-create-00", Result: "wrote 00-设定与大纲.md"},
						{Type: "tool_result", ToolUseID: "tc-todo-1", Result: "ok", Details: todosStep1},
						{Type: "tool_result", ToolUseID: "tc-create-06", Result: "wrote 06-夜市.md"},
					},
					Timestamp: now - 50000,
				},
				{
					Role: llm.RoleAssistant,
					Content: []llm.Content{{
						Type: "text",
						Text: "第六章《夜市》已补写老灯夫三处伏笔并落盘 06-夜市.md，接下来继续润色结尾段落并进入第七章。",
					}},
					StopReason: llm.StopDone,
					Timestamp:  now - 10000,
				},
			})
			h.app.PatchSessionSummary(seeded.ID, func(s *session.Summary) {
				s.CWD = cwd
			})
			h.app.sessions.OpenSession(seeded.ID)
			h.applyUntil("加载概览与计划综合测试会话", func() bool {
				v := h.app.CurrentView()
				return v != nil && !v.Loading && len(v.Messages) >= 3
			})
			h.settle()
			sid := h.app.CurrentID
			// 注入真实的侧边提问子会话、子代理子会话与后台任务快照。
			h.app.ReplaceSessionList(append(h.app.Sessions,
				session.Summary{ID: "side-q-1", Title: "预计完成时间咨询", ParentSessionID: sid, Owner: "plume.side-chat"},
				session.Summary{ID: "sub-a-1", Title: "校对前五章人物称谓一致性", ParentSessionID: sid, Owner: "plume.subagents"},
			))
			if h.app.RT != nil && h.app.RT.Ext != nil && h.app.RT.Ext.BgJobs != nil {
				_, _ = h.app.RT.Ext.BgJobs.Launch(bgjobs.LaunchRequest{
					SessionID:   sid,
					Kind:        bgjobs.KindCommand,
					Command:     "echo 'word count checked'",
					Description: "统计各章节字数与词频",
					CWD:         cwd,
				})
			}

			// 同步统一计划至 Running 态（模拟真实 todo_write 驱动的统一计划场景），并在宽屏下打开环境概览卡。
			if sv := h.app.Views[sid]; sv != nil {
				sv.Cancel = func() {}
				h.app.AgentRuntime.Workflow.Plans.SyncTodos(sid, todoGoal, []workflow.TodoItem{
					{ID: "s1", Content: "世界观设定与 20 章总大纲", Status: workflow.TodoCompleted, DurationSec: 28},
					{ID: "s2", Content: "第 01 章 万灯熄夜", Status: workflow.TodoCompleted, DurationSec: 36},
					{ID: "s3", Content: "第 02 章 灯后之人", Status: workflow.TodoCompleted, DurationSec: 41},
					{ID: "s4", Content: "第 03 章 井中尸", Status: workflow.TodoCompleted, DurationSec: 33},
					{ID: "s5", Content: "第 04 章 文库旧档", Status: workflow.TodoCompleted, DurationSec: 33},
					{ID: "s6", Content: "第 05 章 燃灯", Status: workflow.TodoCompleted, DurationSec: 49},
					{ID: "s7", Content: "第 06 章 夜市", Status: workflow.TodoInProgress},
					{ID: "s8", Content: "第 07 章 死人灰", Status: workflow.TodoPending},
				})
			}

			m := locales.In("zh-Hans")
			if err := h.tester.Click(m.EnvToggleLabel()); err != nil {
				t.Fatalf("[%s] 宽屏打开概览/环境浮卡失败: %v", tc.name, err)
			}
			h.settle()

			// 1. 核验右上角「概览 / 环境」浮卡完整内容（彻底告别孤零零一行），且不再展示「已用技能」分节。
			for _, want := range []string{"概览", "审查", "文件", "终端", "插件", "子代理", "校对前五章人物称谓一致性", "侧边提问", "预计完成时间咨询", "打开", "后台任务", "统计各章节字数与词频", "引用", "创作参考大纲.md"} {
				if !h.tester.HasText(want) {
					t.Fatalf("[%s] 右上角概览浮卡缺少关键内容 %q，画面=%q", tc.name, want, h.tester.Texts())
				}
			}
			if h.tester.HasText("已用技能") {
				t.Fatalf("[%s] 环境卡片不应再展示「已用技能」分节，画面=%q", tc.name, h.tester.Texts())
			}

			// 2. 核验宽屏下 Task Plan 自动停靠在右上角概览卡正下方对齐，且不占底部输入框空间。
			if !h.app.MainWindow().EnvCard.DockedActive || !h.app.MainWindow().EnvCard.RightPlanDocked {
				t.Fatalf("[%s] 宽屏下应同时激活环境卡并排与右上角计划卡停靠: docked=%v planDocked=%v",
					tc.name, h.app.MainWindow().EnvCard.DockedActive, h.app.MainWindow().EnvCard.RightPlanDocked)
			}
			overviewRect, okOv := h.tester.Find("概览")
			planRect, okPl := h.tester.Find("第 06 章 夜市")
			if !okOv || !okPl {
				t.Fatalf("[%s] 未定位概览或右上角计划卡条目: okOv=%v okPl=%v", tc.name, okOv, okPl)
			}
			if planRect.X < overviewRect.X-20 || planRect.Y <= overviewRect.Y+60 {
				t.Fatalf("[%s] 宽屏 Task Plan 应位于右上角概览卡片正下方对齐：overview=%+v plan=%+v", tc.name, overviewRect, planRect)
			}

			if tc.dark {
				saveOverview015PNG(t, outDir, "05_wide_overview_and_plan_expanded_dark_2x.png", h.tester.Image())
			} else {
				saveOverview015PNG(t, outDir, "01_wide_overview_and_plan_expanded_light_2x.png", h.tester.Image())
			}

			// 3. 点击「插件 >」验证零位移弹出子菜单，按 Esc 仅关闭子菜单不误关概览卡。
			if !tc.dark {
				if err := h.tester.Click("插件"); err != nil {
					t.Fatalf("点击概览卡「插件」入口失败: %v", err)
				}
				h.settle()
				if !h.app.MainWindow().EnvRuntime.PluginsMenuOpen || !h.tester.HasText("插件市场") {
					t.Fatalf("点击「插件」后应弹出插件子菜单，open=%v texts=%q", h.app.MainWindow().EnvRuntime.PluginsMenuOpen, h.tester.Texts())
				}
				saveOverview015PNG(t, outDir, "02_wide_overview_plugins_menu_open_light_2x.png", h.tester.Image())

				h.tester.Key(0, ui.KeyEscape)
				h.settle()
				if h.app.MainWindow().EnvRuntime.PluginsMenuOpen {
					t.Fatal("按 Esc 应关闭插件子菜单")
				}
				if !h.app.MainWindow().EnvCard.DockedActive {
					t.Fatal("关闭插件子菜单不得误关宽屏概览卡")
				}
			}

			// 4. 点击 Task Plan 顶栏折叠按钮：平滑收起成紧凑单行摘要条，步骤列表隐藏。
			if err := h.tester.Click("收起计划"); err != nil {
				t.Fatalf("[%s] 点击收起计划失败: %v", tc.name, err)
			}
			// 将指针移出卡片区域避免停留在下方条目上误触静态截图悬停 Tooltip。
			h.tester.MoveTo(ui.Point{X: 12, Y: 12})
			h.settle()
			if h.app.AgentRuntime.Workflow.TodoOpen[sid] {
				t.Fatalf("[%s] 收起计划后 TodoOpen[sid] 应置为 false", tc.name)
			}
			if !tc.dark {
				saveOverview015PNG(t, outDir, "03_wide_plan_collapsed_compact_light_2x.png", h.tester.Image())
			}

			// 5. 点击「详情」打开右侧充实「计划」详情面板：
			//    右侧面板打开后对话区跌破 1000px，Task Plan 自动回落到输入框正上方（且保持折叠态，绝不双卡重影），
			//    右侧面板默认智能聚焦当前进行中步（第 06 章 夜市）并展示完整目标、进度统计、交付摘要、执行记录、相关文件与全部步骤大纲。
			if err := h.tester.Click("详情"); err != nil {
				t.Fatalf("[%s] 点击计划卡「详情」失败: %v", tc.name, err)
			}
			h.tester.MoveTo(ui.Point{X: 12, Y: 12})
			h.settle()
			if !h.app.panelCtrl.IsPanelOpen() {
				t.Fatalf("[%s] 点击「详情」应打开右侧计划详情面板", tc.name)
			}
			if h.app.MainWindow().EnvCard.RightPlanDocked {
				t.Fatalf("[%s] 打开右侧面板后对话区变窄，Task Plan 应自动退回输入框上方停靠区而非停在右栏", tc.name)
			}
			for _, want := range []string{"已完成 6 / 8 步", "执行摘要", "执行记录", "06-夜市.md", "全部步骤", "世界观设定与 20 章总大纲"} {
				if !h.tester.HasText(want) {
					t.Fatalf("[%s] 右侧计划详情面板缺少丰富细节 %q，画面=%q", tc.name, want, h.tester.Texts())
				}
			}
			if tc.dark {
				saveOverview015PNG(t, outDir, "06_detail_panel_open_dark_2x.png", h.tester.Image())
			} else {
				saveOverview015PNG(t, outDir, "04_detail_panel_open_plan_fallback_composer_light_2x.png", h.tester.Image())
			}
		})
	}
}

func mustJSONStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
