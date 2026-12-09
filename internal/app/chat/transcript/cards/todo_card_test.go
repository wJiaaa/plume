// todo_card_test.go 无头真渲染验证待办清单浮卡的 Electron 对齐布局、动态标题、合成续跑交互、弹出/位置动画与无跳动悬停切换。
package cards

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func makeTodoSessionView(sid string, items []workflow.TodoItem, running bool, stopReason session.TurnStopReason, failedMsg string) *state.SessionView {
	det, _ := json.Marshal(workflow.TodoDetails{Todos: items})
	assistant := &state.ChatMessage{
		Id:     2,
		Seq:    1,
		Done:   !running,
		Failed: failedMsg,
		ToolCalls: []*state.ToolCallEntry{
			{Id: "tc-todo", Name: "todo_write", Done: true, Details: det},
		},
	}
	view := &state.SessionView{
		Id: sid,
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "请按清单推进", Done: true},
			assistant,
		},
	}
	if running {
		view.Cancel = func() {}
	}
	if stopReason != "" {
		view.LastStop = &session.TurnStop{Reason: stopReason}
	}
	return view
}

func TestTodoCardElectronLayoutHeadlinesAndOrder(t *testing.T) {
	items := []workflow.TodoItem{
		{ID: "1", Content: "梳理工作区未提交改动的归属与完成度", Status: workflow.TodoCompleted},
		{ID: "2", Content: "确认 windows_session_submit.go 新文件的职责边界以及多窗口提交链路", ActiveForm: "正在核对提交链路", Status: workflow.TodoInProgress},
		{ID: "3", Content: "跑 make check-fast 验证当前改动是否全绿", Status: workflow.TodoPending},
	}
	p := theme.Compute(true, s.Hex("#e06c4d"), 0)

	// 1. 运行态：标题优先显示 ActiveForm，动作钮位于计数与折叠箭头之间，浮卡贴 top=12, right=16, width=320。
	a := &state.App{CurrentID: "s-run"}
	var stoppedID string
	host := &Host{
		StopSession: func(id string) { stoppedID = id },
	}
	view := makeTodoSessionView("s-run", items, true, "", "")

	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
				BuildFloatingTodoCard(a, host, view, 960, 640)
			})
		})
	}, 960, 640)
	tt.Frame()
	tt.Frame()

	if !tt.HasText("正在核对提交链路") || !tt.HasText("1/3") {
		t.Fatalf("运行态标题应优先展示 ActiveForm 与进度计数，画面=%q", tt.Texts())
	}
	if tt.HasText("待办清单") {
		t.Fatalf("对齐 Electron 后标题栏不应再硬写死「待办清单」，画面=%q", tt.Texts())
	}

	// 验证浮卡几何位置：top=12, right=16, width=320（960-16-320=624）。
	cardBtn, ok := tt.AccessByRole(ui.RoleButton, "正在核对提交链路 1/3")
	if !ok {
		t.Fatalf("未找到标题栏整行收放按钮，画面=%q", tt.Texts())
	}
	if math.Abs(float64(cardBtn.Bounds.Y-12)) > 2 || math.Abs(float64(cardBtn.Bounds.W-320)) > 2 || math.Abs(float64(cardBtn.Bounds.X-624)) > 2 {
		t.Fatalf("浮卡位置/尺寸应为 x=624 y=12 w=320，实际=%+v", cardBtn.Bounds)
	}
	if math.Abs(float64(cardBtn.Bounds.H-36)) > 2 {
		t.Fatalf("标题栏高度应为 36px，实际=%v", cardBtn.Bounds.H)
	}

	// 验证动作按钮在计数右侧、折叠箭头左侧，且点击动作按钮触发停止而不收起列表。
	countRect, ok := tt.Find("1/3")
	if !ok {
		t.Fatalf("未找到计数 1/3")
	}
	actAcc, ok := tt.AccessByRole(ui.RoleButton, "暂停")
	if !ok {
		t.Fatalf("运行态应显示「暂停」动作按钮，画面=%q", tt.Texts())
	}
	if actAcc.Bounds.X <= countRect.X+countRect.W-1 {
		t.Fatalf("动作按钮应在计数右侧：count=%+v act=%+v", countRect, actAcc.Bounds)
	}
	if actAcc.Bounds.X+actAcc.Bounds.W >= cardBtn.Bounds.X+cardBtn.Bounds.W-16 {
		t.Fatalf("动作按钮应在最右侧折叠箭头左侧留出箭头空间：act=%+v head=%+v", actAcc.Bounds, cardBtn.Bounds)
	}

	// 超长待办条目必须保持单行不折行（高度约 19px，不应被折行拉高到 > 28px）。
	longRowRect, ok := tt.Find(items[1].Content)
	if !ok {
		t.Fatalf("未找到进行中长条目文本，画面=%q", tt.Texts())
	}
	if longRowRect.H > 28 {
		t.Fatalf("超长待办条目应单行滚动不折行（期望高度 ≤ 28px），实际=%+v", longRowRect)
	}

	// 点击头部「暂停」触发 StopSession，但不应误触折叠收起。
	tt.ClickAt(ui.Point{X: actAcc.Bounds.X + actAcc.Bounds.W/2, Y: actAcc.Bounds.Y + actAcc.Bounds.H/2})
	tt.Frame()
	if stoppedID != "s-run" {
		t.Fatalf("点击头部暂停钮应调用 StopSession(s-run)，实际=%q", stoppedID)
	}
	if open, ok := a.AgentRuntime.Workflow.TodoOpen[view.UiKey()]; ok && !open {
		t.Fatalf("点击头部动作钮不应误收起清单")
	}

	// 点击标题栏左侧区域切换收起。
	tt.ClickAt(ui.Point{X: cardBtn.Bounds.X + 40, Y: cardBtn.Bounds.Y + 18})
	tt.Frame()
	if a.AgentRuntime.Workflow.TodoOpen[view.UiKey()] {
		t.Fatalf("点击标题栏应切换清单为收起态")
	}
	assertCleanReactive(t, tt)
}

func TestTodoCardCarryOnPromptsAndZeroJumpHoverOffer(t *testing.T) {
	p := theme.Compute(true, s.Hex("#e06c4d"), 0)
	baseItems := []workflow.TodoItem{
		{ID: "1", Content: "拉取依赖", Status: workflow.TodoCompleted},
		{ID: "2", Content: "执行迁移脚本", ActiveForm: "正在执行迁移", Status: workflow.TodoInProgress},
	}

	// 1. 人为暂停（aborted）-> 「已暂停 · …」，行内点击发送暂停续跑话术，悬停 1s 零跳动。
	aPaused := &state.App{CurrentID: "s-pause"}
	var gotSID, gotPrompt string
	hostPaused := &Host{
		CarryOnSession: func(id, prompt string) { gotSID, gotPrompt = id, prompt },
	}
	vPaused := makeTodoSessionView("s-pause", baseItems, false, session.StopReasonAborted, "")
	ttPaused := ui.NewTester(func() {
		theme.With(p, func() {
			BuildInlineTodoCard(aPaused, hostPaused, vPaused, 640)
		})
	}, 640, 360)
	ttPaused.Frame()
	ttPaused.Frame()

	if !ttPaused.HasText("已暂停 · 执行迁移脚本") {
		t.Fatalf("暂停态应显示「已暂停 · 执行迁移脚本」（不用 ActiveForm），画面=%q", ttPaused.Texts())
	}

	txtBefore, ok := ttPaused.Find("执行迁移脚本")
	if !ok {
		t.Fatalf("未找到进行中条目文本")
	}
	ttPaused.MoveTo(ui.Point{X: txtBefore.X + 12, Y: txtBefore.Y + txtBefore.H/2})
	ttPaused.Frame()
	ttPaused.Advance(1100 * time.Millisecond)
	ttPaused.Frame()
	txtAfter, ok := ttPaused.Find("执行迁移脚本")
	if !ok {
		t.Fatalf("悬停后未找到进行中条目文本")
	}
	if math.Abs(float64(txtBefore.X-txtAfter.X)) > 0.5 || math.Abs(float64(txtBefore.Y-txtAfter.Y)) > 0.5 {
		t.Fatalf("悬停 1s 切换动作图标时文本位置应零跳动：before=%+v after=%+v", txtBefore, txtAfter)
	}
	ttPaused.ClickAt(ui.Point{X: txtAfter.X - 14, Y: txtAfter.Y + txtAfter.H/2})
	ttPaused.Frame()
	if gotSID != "s-pause" || gotPrompt != todoCarryOnPausedPrompt {
		t.Fatalf("暂停态点击继续应发 %q，实际 sid=%q prompt=%q", todoCarryOnPausedPrompt, gotSID, gotPrompt)
	}
	assertCleanReactive(t, ttPaused)

	// 2. 失败态 -> 「停在 · …」且点击「重试这一步」直接发送合成重试指令（不弹删除确认框）。
	aFail := &state.App{CurrentID: "s-fail"}
	gotSID, gotPrompt = "", ""
	hostFail := &Host{
		CarryOnSession: func(id, prompt string) { gotSID, gotPrompt = id, prompt },
	}
	vFail := makeTodoSessionView("s-fail", baseItems, false, session.StopReasonError, "network error")
	ttFail := ui.NewTester(func() {
		theme.With(p, func() {
			BuildInlineTodoCard(aFail, hostFail, vFail, 640)
		})
	}, 640, 360)
	ttFail.Frame()
	if !ttFail.HasText("停在 · 执行迁移脚本") {
		t.Fatalf("失败态标题应为「停在 · 执行迁移脚本」，画面=%q", ttFail.Texts())
	}
	retryAcc, ok := ttFail.AccessByRole(ui.RoleButton, "重试这一步")
	if !ok {
		t.Fatalf("失败态应显示「重试这一步」按钮，画面=%q", ttFail.Texts())
	}
	ttFail.ClickAt(ui.Point{X: retryAcc.Bounds.X + retryAcc.Bounds.W/2, Y: retryAcc.Bounds.Y + retryAcc.Bounds.H/2})
	ttFail.Frame()
	if gotSID != "s-fail" || gotPrompt != todoRetryStepPrompt {
		t.Fatalf("失败态点击重试这一步应发 %q，实际 sid=%q prompt=%q", todoRetryStepPrompt, gotSID, gotPrompt)
	}
	assertCleanReactive(t, ttFail)

	// 3. 干净收尾但留有未勾完项 -> 点击「继续」发 todoCarryOnFinishPrompt；中断态发 todoCarryOnStoppedPrompt。
	if got := resolveTodoCarryOnPrompt(todoStepState{Idle: true}, 1); got != todoCarryOnFinishPrompt {
		t.Fatalf("干净收尾未完成项应返回 %q，实际=%q", todoCarryOnFinishPrompt, got)
	}
	if got := resolveTodoCarryOnPrompt(todoStepState{Idle: true, StopReason: session.StopReasonInterrupted}, 1); got != todoCarryOnStoppedPrompt {
		t.Fatalf("中断态应返回 %q，实际=%q", todoCarryOnStoppedPrompt, got)
	}

	// 4. 仅有 pending 项（无 in_progress）-> 「待开始」，且隐藏头部动作按钮。
	notStartedItems := []workflow.TodoItem{
		{ID: "1", Content: "第一步", Status: workflow.TodoPending},
		{ID: "2", Content: "第二步", Status: workflow.TodoPending},
	}
	aNotStart := &state.App{CurrentID: "s-ns"}
	vNotStart := makeTodoSessionView("s-ns", notStartedItems, false, "", "")
	ttNS := ui.NewTester(func() {
		theme.With(p, func() {
			BuildInlineTodoCard(aNotStart, nil, vNotStart, 640)
		})
	}, 640, 360)
	ttNS.Frame()
	if !ttNS.HasText("待开始") || !ttNS.HasText("0/2") {
		t.Fatalf("无进行中项时标题应为「待开始」且显示 0/2，画面=%q", ttNS.Texts())
	}
	if _, ok := ttNS.AccessByRole(ui.RoleButton, "继续"); ok {
		t.Fatalf("无进行中项时不应显示头部「继续」按钮")
	}
	assertCleanReactive(t, ttNS)

	// 5. ValidateTodos 应保留并裁剪可选 ActiveForm。
	clean, _, err := workflow.ValidateTodos([]workflow.TodoItem{
		{ID: "1", Content: "  修边界  ", Status: workflow.TodoInProgress, ActiveForm: "  正在修边界  "},
	})
	if err != nil || len(clean) != 1 || clean[0].ActiveForm != "正在修边界" {
		t.Fatalf("ValidateTodos 应保留并 trim ActiveForm，got=%+v err=%v", clean, err)
	}
}

func TestTodoCardFloatingPopupAndEnvSlideAnimation(t *testing.T) {
	p := theme.Compute(true, s.Hex("#e06c4d"), 0)
	a := &state.App{CurrentID: "s-anim"}
	view := &state.SessionView{
		Id: "s-anim",
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "开始", Done: true},
			{Id: 2, Seq: 1, Done: false},
		},
	}

	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
				BuildFloatingTodoCard(a, nil, view, 960, 640)
			})
		})
	}, 960, 640)

	// 先在无待办状态下渲染一帧，建立同会话空态基线。
	tt.Frame()
	if tt.HasText("0/2") {
		t.Fatalf("无待办时不应渲染卡片")
	}

	// 同会话首次写入待办：应触发 150ms 弹出动画并落位在右上角 (x=624, y=12, w=320)。
	det, _ := json.Marshal(workflow.TodoDetails{
		Todos: []workflow.TodoItem{
			{ID: "1", Content: "写代码", Status: workflow.TodoInProgress},
			{ID: "2", Content: "跑单测", Status: workflow.TodoPending},
		},
	})
	view.Messages[1].ToolCalls = []*state.ToolCallEntry{{Id: "tc-1", Name: "todo_write", Done: true, Details: det}}
	a.Signals.Notify(kit.DomainChat)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	head0, ok := tt.AccessByRole(ui.RoleButton, "停在 · 写代码 0/2")
	if !ok {
		t.Fatalf("首次弹出后应显示待办浮卡，画面=%q", tt.Texts())
	}
	if math.Abs(float64(head0.Bounds.Y-12)) > 2 || math.Abs(float64(head0.Bounds.W-320)) > 2 {
		t.Fatalf("无悬浮环境卡时浮卡应在 y=12 w=320，实际=%+v", head0.Bounds)
	}

	// 展开悬浮环境卡（高 200px）：待办浮卡应从 y=12 平滑过渡到 y=12+200+12=224, w=280。
	// MyGo 1.0 中 Notify 同步触发动画且 Advance(d) 末尾自带一帧（+16ms），推进 40ms 即采样 ~56ms 处的过渡中段。
	a.Overlays.EnvCard.OverlayVisible = true
	a.Overlays.EnvCard.LastCardHeight = 200
	a.Signals.Notify(kit.DomainOverlays)
	tt.Advance(40 * time.Millisecond)
	mid, ok := tt.AccessByRole(ui.RoleButton, "停在 · 写代码 0/2")
	if !ok {
		t.Fatalf("过渡中途应保持渲染")
	}
	if mid.Bounds.Y <= 14 || mid.Bounds.Y >= 222 {
		t.Fatalf("过渡中途应处于平滑让位态 (14 < y < 222)，实际 y=%v", mid.Bounds.Y)
	}
	tt.Advance(150 * time.Millisecond)
	settled, ok := tt.AccessByRole(ui.RoleButton, "停在 · 写代码 0/2")
	if !ok {
		t.Fatalf("过渡结束后应保持渲染")
	}
	if math.Abs(float64(settled.Bounds.Y-224)) > 2 || math.Abs(float64(settled.Bounds.W-280)) > 2 {
		t.Fatalf("环境卡展开收敛后浮卡应在 y=224 w=280，实际=%+v", settled.Bounds)
	}
	assertCleanReactive(t, tt)
}

func TestTodoCardTranscriptPositionModeSwitch(t *testing.T) {
	p := theme.Compute(true, s.Hex("#e06c4d"), 0)
	items := []workflow.TodoItem{
		{ID: "1", Content: "完成调研", Status: workflow.TodoCompleted},
		{ID: "2", Content: "嵌入消息流末尾", Status: workflow.TodoInProgress},
	}
	view := makeTodoSessionView("s-pos", items, false, "", "")

	// 1. 设为会话末尾模式：右上角浮卡、停靠栏、输入框上方全部不渲染，仅 BuildTranscriptTodoCard 渲染。
	a := &state.App{CurrentID: "s-pos"}
	a.Prefs.TodoPosition = "transcript"
	ttCornerSkipped := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				BuildFloatingTodoCard(a, nil, view, 960, 640)
				BuildDockedTodoCard(a, nil, view, 640)
				BuildInlineTodoCard(a, nil, view, 600)
			})
		})
	}, 960, 640)
	ttCornerSkipped.Frame()
	if ttCornerSkipped.HasText("1/2") || ttCornerSkipped.HasText("嵌入消息流末尾") {
		t.Fatalf("会话末尾模式下右上角/并排栏/输入框上方均不应渲染待办卡片，画面=%q", ttCornerSkipped.Texts())
	}
	assertCleanReactive(t, ttCornerSkipped)

	ttTranscript := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
				BuildTranscriptTodoCard(a, nil, view)
			})
		})
	}, 720, 420)
	ttTranscript.Frame()
	if !ttTranscript.HasText("停在 · 嵌入消息流末尾") || !ttTranscript.HasText("1/2") {
		t.Fatalf("会话末尾模式下 BuildTranscriptTodoCard 应渲染完整待办卡片，画面=%q", ttTranscript.Texts())
	}

	// 2. 切回默认右上角模式：BuildTranscriptTodoCard 不再渲染。
	a.Prefs.TodoPosition = "corner"
	a.Signals.Notify(kit.DomainSettings)
	ttTranscript.Frame()
	if ttTranscript.HasText("1/2") {
		t.Fatalf("切回右上角模式后 BuildTranscriptTodoCard 不应再渲染，画面=%q", ttTranscript.Texts())
	}
	assertCleanReactive(t, ttTranscript)
}
