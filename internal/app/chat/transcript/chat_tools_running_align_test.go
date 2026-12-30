package transcript_test

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatrun "plume/internal/app/chat/running"
	chattools "plume/internal/app/chat/tools"
	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

// TestReadPendingNoDimAndNoDuplicateInRunningRow 对齐旧版 Electron：
// 1. 参数未闭合前仅 write 预解析路径，read 先显示「正在查看文件」；
// 2. 参数落定但尚未开跑（pending 且 startedAt 为零）时，上方显示文件名「正在查看 agent.go (250–319)」且不被 Disabled 压成 50% 亮度；
// 3. 此时底部运行行说闲话、不复读「正在查看 ...」。
func TestReadPendingNoDimAndNoDuplicateInRunningRow(t *testing.T) {
	unclosedRead := &statetranscript.ToolCallEntry{
		Id:           "r-unclosed",
		Name:         "read",
		PartialInput: `{"path":"internal/agent/agent.go","offset":250`,
		Pending:      true,
	}
	if got := chattools.FormatToolCallLabel(unclosedRead, true, "/tmp/ws"); got != (chattools.ToolCallLabel{Verb: "正在查看文件"}) {
		t.Fatalf("未闭合的 pending read 不应提前露出路径：got=%+v", got)
	}
	unclosedBash := &statetranscript.ToolCallEntry{
		Id:           "b-unclosed",
		Name:         "bash",
		PartialInput: `{"command":"sed -n '1,20p' app.go"`,
		Pending:      true,
	}
	if !chattools.IsUnclassifiedPendingTool(unclosedBash) {
		t.Fatal("未闭合的 pending bash 应保持未归类，避免只读命令短暂跳到 terminal")
	}

	a := &state.App{}
	readInput, _ := json.Marshal(map[string]any{
		"path":   "internal/agent/agent.go",
		"offset": 250,
		"limit":  70,
	})
	pendingRead := &statetranscript.ToolCallEntry{
		Id:           "r-pending",
		Name:         "read",
		Input:        readInput,
		PartialInput: string(readInput),
		Pending:      true,
	}
	msg := &statetranscript.ChatMessage{Id: 1, Done: false, ToolCalls: []*statetranscript.ToolCallEntry{pendingRead}}
	v := &state.SessionView{Messages: []*statetranscript.ChatMessage{msg}, Cancel: func() {}}
	p := theme.Compute(false, s.Hex("#339cff"), 0)

	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			chattranscript.BuildTranscript(a, &chattranscript.Host{}, v)
		})
	}, 720, 220)
	// 等待入场淡入结束并落到扫光安静相位（Phase=0.25，全行稳定在 inkFaint）。
	tt.Advance(400 * time.Millisecond)
	delta := primitive.GlideQuietCycleFrac*toolGlidePeriodMs - math.Mod(float64(c.Now().UnixMilli()), toolGlidePeriodMs)
	if delta <= 0 {
		delta += toolGlidePeriodMs
	}
	tt.Advance(time.Duration(math.Round(delta)) * time.Millisecond)

	const wantLabel = "正在查看 agent.go (250–319)"
	if tt.HasText("internal/agent/agent.go") {
		t.Fatalf("read 摘要应只显示文件名而非相对路径，画面上是 %q", tt.Texts())
	}
	if !tt.HasText("Thinking…") {
		t.Fatalf("pending 未开跑工具不应抢占底部运行行，期望出现闲话 Thinking…，画面上是 %q", tt.Texts())
	}
	headerBtns, runningTexts := 0, 0
	for _, acc := range tt.AccessAll() {
		if acc.Name != wantLabel {
			continue
		}
		if acc.Role == ui.RoleButton {
			headerBtns++
		} else if acc.Role == ui.RoleText {
			runningTexts++
		}
	}
	if headerBtns != 1 || runningTexts != 0 {
		t.Fatalf("pending 阶段应仅在工具组标题出现 %q（headerBtns=%d runningTexts=%d），画面上是 %q",
			wantLabel, headerBtns, runningTexts, tt.Texts())
	}

	rect, ok := tt.Find(wantLabel)
	if !ok {
		t.Fatalf("未找到工具组标题 %q", wantLabel)
	}
	img := tt.Image()
	minLuma := 255
	for y := int(rect.Y); y < int(rect.Y+rect.H); y++ {
		for x := int(rect.X); x < int(rect.X+rect.W); x++ {
			off := img.PixOffset(x, y)
			luma := (int(img.Pix[off]) + int(img.Pix[off+1]) + int(img.Pix[off+2])) / 3
			if luma < minLuma {
				minLuma = luma
			}
		}
	}
	// 浅色主题 inkFaint 约为 142；若被 Disabled 乘以 0.5 透明度会淡到 ~199。
	if minLuma > 165 {
		t.Fatalf("pending 工具组标题被压暗（minLuma=%d，期望接近 inkFaint ~142 而非 50%% 透明 ~199）", minLuma)
	}
	assertCleanReactiveExt(t, tt)
}

// TestRunningRowContinuityAcrossStepsAndToolHold 对齐旧版 Electron：
// 工具开跑后运行行切换为工具句；工具完成并立即 OnStepStart 切步后，运行行不卸载重挂：
// 650ms 内保持工具句不闪回，2s TOOL_HOLD_MS 内保持 listening 情绪与 tok/s 不闪收，超过 2s 且未出新字时才收起 tok/s。
func TestRunningRowContinuityAcrossStepsAndToolHold(t *testing.T) {
	a := &state.App{}
	m1 := &statetranscript.ChatMessage{Id: 10, Done: false}
	v := &state.SessionView{Messages: []*statetranscript.ChatMessage{m1}, Cancel: func() {}}
	p := theme.Compute(false, s.Hex("#339cff"), 0)

	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			chattranscript.BuildTranscript(a, &chattranscript.Host{}, v)
		})
	}, 720, 220)

	// 先持续思考 1.6s 攒稳实时速率，让 tok/s 出现。
	for range 4 {
		m1.Thinking += "分析代码结构与状态机迁移条件，准备读取目标文件。"
		m1.SyncStream(true)
		a.ViewSignal(v.Id, v).BumpMessages()
		tt.Frame()
		tt.Advance(450 * time.Millisecond)
	}
	if !tt.HasText("tok/s") {
		t.Fatalf("思考攒稳后应显示 tok/s，画面上是 %q", tt.Texts())
	}

	// 工具真正开跑：运行行切换为「正在查看 agent.go (250–319)」。
	readInput, _ := json.Marshal(map[string]any{
		"path":   "internal/agent/agent.go",
		"offset": 250,
		"limit":  70,
	})
	tc := &statetranscript.ToolCallEntry{
		Id:        "r-run",
		Name:      "read",
		Input:     readInput,
		Pending:   false,
		StartedAt: c.Now(),
	}
	m1.ToolCalls = []*statetranscript.ToolCallEntry{tc}
	m1.SyncStream(true)
	a.ViewSignal(v.Id, v).BumpMessages()
	tt.Frame()

	const runningLabel = "正在查看 agent.go (250–319)"
	headerBtns, runningTexts := 0, 0
	for _, acc := range tt.AccessAll() {
		if acc.Name != runningLabel {
			continue
		}
		if acc.Role == ui.RoleButton {
			headerBtns++
		} else if acc.Role == ui.RoleText {
			runningTexts++
		}
	}
	if headerBtns != 1 || runningTexts != 1 {
		t.Fatalf("工具真正开跑后标题与运行行应各显示一处 %q（headerBtns=%d runningTexts=%d），画面上是 %q",
			runningLabel, headerBtns, runningTexts, tt.Texts())
	}

	// 工具完成并立即 OnStepStart 切到下一步 m2（新 m.id），验证跨步不重置 650ms 保持与 tok/s。
	tc.Done = true
	tc.FinishedAt = c.Now()
	m1.Done = true
	m1.SyncStream(true)
	m2 := &statetranscript.ChatMessage{Id: 11, Done: false}
	v.Messages = append(v.Messages, m2)
	a.ViewSignal(v.Id, v).BumpMessages()
	tt.Frame()
	tt.Advance(200 * time.Millisecond)

	if !tt.HasText("查看 agent.go (250–319)") {
		t.Fatalf("工具完成后标题应切为完成态，画面上是 %q", tt.Texts())
	}
	if !tt.HasText(runningLabel) {
		t.Fatalf("切步后 650ms 内运行行应继续保持 %q 不闪回，画面上是 %q", runningLabel, tt.Texts())
	}
	if !tt.HasText("tok/s") {
		t.Fatalf("切步后 2s TOOL_HOLD_MS 内应保持 tok/s 不闪收，画面上是 %q", tt.Texts())
	}

	// 推进到完成满 800ms（> 650ms 保持，< 2s TOOL_HOLD_MS）：切回 listening 词池，tok/s 仍托住。
	tt.Advance(600 * time.Millisecond)
	tt.Advance(150 * time.Millisecond) // 等旧句 120ms 淡出完成
	if tt.HasText(runningLabel) {
		t.Fatalf("超过 650ms 保持后运行行应结束工具句，画面上是 %q", tt.Texts())
	}
	listeningWords := chatrun.MoodPhrases["listening"]
	foundListening := false
	for _, s := range tt.Texts() {
		if trimmed, ok := strings.CutSuffix(s, "…"); ok && slices.Contains(listeningWords, trimmed) {
			foundListening = true
			break
		}
	}
	if !foundListening {
		t.Fatalf("2s TOOL_HOLD_MS 内应延续 listening 情绪闲话，画面上是 %q", tt.Texts())
	}
	if !tt.HasText("tok/s") {
		t.Fatalf("2s TOOL_HOLD_MS 内 tok/s 仍应保持打开，画面上是 %q", tt.Texts())
	}

	// 超过 2s 且新步仍未开口：脱离 tool 阶段，tok/s 在 300ms 内收起。
	tt.Advance(1300 * time.Millisecond)
	tt.Advance(350 * time.Millisecond)
	if tt.HasText("tok/s") {
		t.Fatalf("超过 2s TOOL_HOLD_MS 且未开口时 tok/s 应收起，画面上是 %q", tt.Texts())
	}
	assertCleanReactiveExt(t, tt)
}

// TestRunningParallelOrderAndReadLimitOnly 验证多工具并行固定种类顺序、startedAt 过滤与 read 仅传 limit。
func TestRunningParallelOrderAndReadLimitOnly(t *testing.T) {
	limitOnly, _ := json.Marshal(map[string]any{
		"path":  "internal/agent/agent.go",
		"limit": 50,
	})
	gotLimit := chattools.FormatToolCallLabel(&statetranscript.ToolCallEntry{Name: "read", Input: limitOnly, Done: true}, false, "/tmp/ws")
	wantLimit := chattools.ToolCallLabel{Verb: "查看", Subject: "agent.go", Note: "(1–50)"}
	if gotLimit != wantLimit {
		t.Fatalf("read 仅传 limit 时应显示 (1–50)：got=%+v want=%+v", gotLimit, wantLimit)
	}

	t0 := time.Now()
	sameReadInput, _ := json.Marshal(map[string]any{"path": "internal/agent/agent.go"})
	b1 := &statetranscript.ToolCallEntry{Id: "b1", Name: "bash", StartedAt: t0}
	r1 := &statetranscript.ToolCallEntry{Id: "r1", Name: "read", Input: sameReadInput, StartedAt: t0.Add(10 * time.Millisecond)}
	r2 := &statetranscript.ToolCallEntry{Id: "r2", Name: "read", Input: sameReadInput, StartedAt: t0.Add(20 * time.Millisecond)}
	rPending := &statetranscript.ToolCallEntry{Id: "r3", Name: "read", Input: sameReadInput, Pending: true}

	running := chatrun.TurnRunningCalls([]*statetranscript.ChatMessage{{ToolCalls: []*statetranscript.ToolCallEntry{r2, rPending, b1, r1}}})
	if len(running) != 3 || running[0].Id != "b1" || running[1].Id != "r1" || running[2].Id != "r2" {
		t.Fatalf("turnRunningCalls 应忽略 pending 并按 startedAt 排序：got=%v", running)
	}
	const wantParallel = "正在查看 2 个文件，运行 1 个命令"
	if got := chattools.DescribeRunningCalls([]*statetranscript.ToolCallEntry{b1, r1, r2}, "/tmp/ws"); got != wantParallel {
		t.Fatalf("并行运行短语应按固定种类顺序按次计数：got=%q want=%q", got, wantParallel)
	}
	if got := chattools.DescribeRunningCalls([]*statetranscript.ToolCallEntry{r1, r2, b1}, "/tmp/ws"); got != wantParallel {
		t.Fatalf("调换顺序后并行运行短语顺序不应变化：got=%q want=%q", got, wantParallel)
	}
}

// TestRunningRowKeepsVisibleOnMidTurnCommentary 验证 leadsTheTurn 与 looksLikeAnswer：
// 首次调工具前开口立即隐藏运行行；工具间穿插短旁白保持运行行可见；换行或超 150 字结论隐藏运行行。
func TestRunningRowKeepsVisibleOnMidTurnCommentary(t *testing.T) {
	firstStep := &statetranscript.ChatMessage{Id: 1, Text: "先给你一个简短说明"}
	if !chatrun.RunningRowShouldHide([]*statetranscript.ChatMessage{firstStep}, firstStep) {
		t.Fatal("本轮首次调工具前开口应隐藏运行行（leadsTheTurn）")
	}

	step1 := &statetranscript.ChatMessage{Id: 1, Done: true, ToolCalls: []*statetranscript.ToolCallEntry{{Id: "r1", Name: "read", Done: true}}}
	step2Short := &statetranscript.ChatMessage{Id: 2, Text: "我再看一下 agent.go 的调用链路"}
	if chatrun.RunningRowShouldHide([]*statetranscript.ChatMessage{step1, step2Short}, step2Short) {
		t.Fatal("工具间短单行旁白不应隐藏运行行")
	}

	step2Multi := &statetranscript.ChatMessage{Id: 2, Text: "总结如下：\n第一点"}
	if !chatrun.RunningRowShouldHide([]*statetranscript.ChatMessage{step1, step2Multi}, step2Multi) {
		t.Fatal("含换行的正文应判定为结论并隐藏运行行（looksLikeAnswer）")
	}

	step2Long := &statetranscript.ChatMessage{Id: 2, Text: strings.Repeat("长", 151)}
	if !chatrun.RunningRowShouldHide([]*statetranscript.ChatMessage{step1, step2Long}, step2Long) {
		t.Fatal("超过 150 字的正文应判定为结论并隐藏运行行（looksLikeAnswer）")
	}
}

// TestRunningIndicatorStaysBelowSkillToolAndPreservesTailSplice 验证运行状态指示器按时间顺序固定在工具胶囊下方，
// 技能工具显示技能名，且末尾流式卡片仍能插在运行行之前。
func TestRunningIndicatorStaysBelowSkillToolAndPreservesTailSplice(t *testing.T) {
	skillIn, _ := json.Marshal(map[string]any{"name": "poteto-mode"})
	now := time.Now()
	step1 := &statetranscript.ChatMessage{
		Id:        20,
		Seq:       1,
		Done:      true,
		StartedAt: now.Add(-10 * time.Second),
		ToolCalls: []*statetranscript.ToolCallEntry{{
			Id:         "tc-skill-1",
			Name:       "skill",
			Input:      skillIn,
			Done:       true,
			StartedAt:  now.Add(-9 * time.Second),
			FinishedAt: now.Add(-8 * time.Second),
		}},
	}
	step2 := &statetranscript.ChatMessage{
		Id:        21,
		Seq:       2,
		Done:      false,
		StartedAt: now.Add(-4 * time.Second),
		Thinking:  "正在读取技能要求并核对代码路径，准备继续执行下一步排查。",
	}
	v := &state.SessionView{
		Id: "sess-skill-order",
		Messages: []*statetranscript.ChatMessage{
			{Id: 19, Seq: 0, Mine: true, Text: "查一下指示器位置", Done: true},
			step1,
			step2,
		},
		Cancel: func() {},
	}
	// 默认关闭 ShowThinking：本轮无顶层 ItemThinking 与 ItemReply，运行行仍必须排在工具胶囊下方。
	a := &state.App{CurrentID: v.Id, Views: map[string]*state.SessionView{v.Id: v}}
	p := theme.Compute(true, s.Hex("#339cff"), 0)
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			chattranscript.BuildTranscript(a, &chattranscript.Host{}, v)
		})
	}, 760, 260)
	tt.SetLocale("zh-Hans")
	for range 5 {
		step2.Thinking += "继续分析渲染链路和状态机。"
		step2.SyncStream(true)
		a.ViewSignal(v.Id, v).BumpMessages()
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
	}

	const wantSkill = "加载技能 poteto-mode"
	pillRect, okPill := tt.Find(wantSkill)
	if !okPill {
		t.Fatalf("skill 工具胶囊应展示技能名 %q，画面上是 %q", wantSkill, tt.Texts())
	}
	var rateRect ui.Rect
	okRate := false
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleText && strings.Contains(acc.Name, "tok/s") {
			rateRect = acc.Bounds
			okRate = true
			break
		}
	}
	if !okRate {
		t.Fatalf("运行状态指示器应显示实时速率 tok/s，画面上是 %q", tt.Texts())
	}
	if pillRect.Y >= rateRect.Y {
		t.Fatalf("已执行的工具胶囊应位于底部运行状态指示器上方：pill=%+v rate=%+v", pillRect, rateRect)
	}

	// 验证条目列表中末尾仍是带尾槽的工具组或 ItemTail，确保后续插卡能落在运行行之前。
	items := chattranscript.BuildTranscriptItems(v.Messages, true, false)
	if len(items) == 0 {
		t.Fatal("期望非空转录条目列表")
	}
	for i := 0; i < len(items)-1; i++ {
		if items[i].Kind == statetranscript.ItemTail || items[i].HasTail {
			t.Fatalf("运行状态槽不应提前插在中间位置（idx=%d/%d）：items=%+v", i, len(items), items)
		}
	}
	last := items[len(items)-1]
	if last.Kind != statetranscript.ItemTail && !last.HasTail {
		t.Fatalf("运行状态槽应位于转录最末尾：last=%+v", last)
	}
}

// TestToolGroupIdentityStableWhenLeadingPendingBashClassifies 验证并行调用中未分类 pending bash 排在非 bash 工具前时：
// 1. bash 参数落定前后，ItemToolGroup 的 Key 与 GroupKey 保持完全一致，不卸载重挂、不重播入场动画；
// 2. 工具胶囊不闪消、底部运行行 Y 坐标不向上回弹；
// 3. 若未分类 pending bash 后紧跟不可合并工具（ask_user），不可合并工具不得窃取 bash 的组键。
func TestToolGroupIdentityStableWhenLeadingPendingBashClassifies(t *testing.T) {
	bashCall := &statetranscript.ToolCallEntry{Id: "call-bash-0", Name: "bash", Pending: true}
	ls1 := &statetranscript.ToolCallEntry{Id: "call-ls-1", Name: "ls", Pending: true}
	ls2 := &statetranscript.ToolCallEntry{Id: "call-ls-2", Name: "ls", Pending: true}
	prevUser := &statetranscript.ChatMessage{Id: 98, Seq: 0, Mine: true, Text: "么事", Done: true}
	prevReply := &statetranscript.ChatMessage{Id: 99, Seq: 1, Mine: false, Text: "好，有事再叫我。", Done: true}
	userMsg := &statetranscript.ChatMessage{Id: 100, Seq: 2, Mine: true, Text: "看下当前项目", Done: true}
	reply := &statetranscript.ChatMessage{
		Id:        101,
		Seq:       3,
		Done:      false,
		Thinking:  "先检查工作区状态与目录结构。",
		ToolCalls: []*statetranscript.ToolCallEntry{bashCall, ls1, ls2},
	}
	v := &state.SessionView{
		Id:       "sess-pending-bash-stable",
		Messages: []*statetranscript.ChatMessage{prevUser, prevReply, userMsg, reply},
		Cancel:   func() {},
	}
	v.AnchorSentMessage(userMsg.Id)
	a := &state.App{CurrentID: v.Id, Views: map[string]*state.SessionView{v.Id: v}}
	p := theme.Compute(true, s.Hex("#339cff"), 0)

	findGroupItem := func(msgs []*statetranscript.ChatMessage) (statetranscript.TranscriptItem, bool) {
		for _, it := range chattranscript.BuildTranscriptItems(msgs, true, false) {
			if it.Kind == statetranscript.ItemToolGroup {
				return it, true
			}
		}
		return statetranscript.TranscriptItem{}, false
	}
	beforeItem, ok := findGroupItem(v.Messages)
	if !ok {
		t.Fatal("未分类 pending bash 后存在 ls 时应先产出 ItemToolGroup")
	}

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			chattranscript.BuildTranscript(a, &chattranscript.Host{}, v)
		})
	}, 760, 320)
	tt.SetLocale("zh-Hans")
	// 推进至工具胶囊首次 RevealEntrance 完全落定。
	for range 30 {
		tt.Advance(20 * time.Millisecond)
	}

	findRunningRowY := func() (float32, bool) {
		for _, acc := range tt.AccessAll() {
			if acc.Role == ui.RoleText && strings.Contains(acc.Name, "tokens") {
				return acc.Bounds.Y, true
			}
		}
		return 0, false
	}
	findToolPill := func() (ui.Rect, bool) {
		for _, acc := range tt.AccessAll() {
			if acc.Role == ui.RoleButton && (strings.Contains(acc.Name, "浏览") || strings.Contains(acc.Name, "命令")) {
				return acc.Bounds, true
			}
		}
		return ui.Rect{}, false
	}

	pillBefore, okPill := findToolPill()
	if !okPill || pillBefore.H < 20 {
		t.Fatalf("落定前应完整展示工具胶囊：ok=%v rect=%+v texts=%q", okPill, pillBefore, tt.Texts())
	}
	runYBefore, okRun := findRunningRowY()
	if !okRun {
		t.Fatalf("落定前应展示运行行 tokens 读数：texts=%q", tt.Texts())
	}

	// 模拟流式结束 OnToolUse 写入完整 Input：bash 脱离 IsUnclassifiedPendingTool。
	bashIn, _ := json.Marshal(map[string]any{"command": "git status --short"})
	lsIn, _ := json.Marshal(map[string]any{"path": "."})
	bashCall.SetFinalInput(bashIn)
	ls1.SetFinalInput(lsIn)
	ls2.SetFinalInput(lsIn)
	afterItem, ok := findGroupItem(v.Messages)
	if !ok {
		t.Fatal("bash 分类落定后应仍产出 ItemToolGroup")
	}
	if beforeItem.Key != afterItem.Key || beforeItem.GroupKey != afterItem.GroupKey {
		t.Fatalf("bash 分类落定前后 ItemToolGroup 键发生突变：before=(%q,%q) after=(%q,%q)",
			beforeItem.Key, beforeItem.GroupKey, afterItem.Key, afterItem.GroupKey)
	}

	a.ViewSignal(v.Id, v).BumpMessages()
	tt.Frame()
	for step := range 15 {
		pillNow, hasPill := findToolPill()
		if !hasPill || pillNow.H < 20 {
			t.Fatalf("第 %d 帧工具胶囊闪消或回缩：hasPill=%v rect=%+v texts=%q", step, hasPill, pillNow, tt.Texts())
		}
		runYNow, hasRun := findRunningRowY()
		if !hasRun {
			t.Fatalf("第 %d 帧运行行丢失：texts=%q", step, tt.Texts())
		}
		if math.Abs(float64(runYNow-runYBefore)) > 1.0 {
			t.Fatalf("第 %d 帧底部运行行发生纵向跳动：beforeY=%.2f nowY=%.2f", step, runYBefore, runYNow)
		}
		tt.Advance(16 * time.Millisecond)
	}

	// 同类路径：组首工具经 ReconcileID 改写业务 Id 后，ItemToolGroup 键保持不变且胶囊/运行行零跳动。
	bashCall.ReconcileID("host-bash-99")
	reconciledItem, ok := findGroupItem(v.Messages)
	if !ok || reconciledItem.Key != beforeItem.Key || reconciledItem.GroupKey != beforeItem.GroupKey {
		t.Fatalf("ReconcileID 后 ItemToolGroup 键发生变化：before=(%q,%q) after=(%q,%q)",
			beforeItem.Key, beforeItem.GroupKey, reconciledItem.Key, reconciledItem.GroupKey)
	}
	a.ViewSignal(v.Id, v).BumpMessages()
	tt.Frame()
	for step := range 8 {
		pillNow, hasPill := findToolPill()
		if !hasPill || pillNow.H < 20 {
			t.Fatalf("ReconcileID 后第 %d 帧工具胶囊闪消：hasPill=%v rect=%+v", step, hasPill, pillNow)
		}
		runYNow, hasRun := findRunningRowY()
		if !hasRun || math.Abs(float64(runYNow-runYBefore)) > 1.0 {
			t.Fatalf("ReconcileID 后第 %d 帧运行行发生跳动：hasRun=%v beforeY=%.2f nowY=%.2f", step, hasRun, runYBefore, runYNow)
		}
		tt.Advance(16 * time.Millisecond)
	}
	assertCleanReactiveExt(t, tt)

	// 边界：未分类 pending bash 后紧跟不可合并工具 ask_user 与 ls 时，ask_user 与 ls 均不窃取 bash 的组键。
	uBash := &statetranscript.ToolCallEntry{Id: "b-0", Name: "bash", Pending: true}
	ask := &statetranscript.ToolCallEntry{Id: "a-1", Name: "ask_user", Done: true}
	afterLS := &statetranscript.ToolCallEntry{Id: "l-2", Name: "ls", Done: true}
	mixMsg := &statetranscript.ChatMessage{Id: 200, ToolCalls: []*statetranscript.ToolCallEntry{uBash, ask, afterLS}}
	collectGroupKeys := func() []string {
		var keys []string
		for _, it := range chattranscript.BuildTranscriptItems([]*statetranscript.ChatMessage{mixMsg}, true, false) {
			if it.Kind == statetranscript.ItemToolGroup {
				keys = append(keys, it.GroupKey)
			}
		}
		return keys
	}
	keysBefore := collectGroupKeys()
	uBash.SetFinalInput(bashIn)
	keysAfter := collectGroupKeys()
	if len(keysBefore) != 2 || len(keysAfter) != 3 {
		t.Fatalf("不可合并工具切分组数异常：before=%v after=%v", keysBefore, keysAfter)
	}
	if keysAfter[1] != keysBefore[0] || keysAfter[2] != keysBefore[1] {
		t.Fatalf("未分类 bash 后方的 ask_user/ls 组键在 bash 落定后发生变化：before=%v after=%v", keysBefore, keysAfter)
	}
}
