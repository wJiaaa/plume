// text_repetition_collab_live_test.go 在真实无头壳与真实内置插件下验证子智能体复读时停下、回报主对话并续跑。
package shell

import (
	"context"
	"encoding/json"
	"math/rand"
	"strings"
	"sync"
	"testing"
	"time"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

type collabLoopScriptModel struct {
	mu               sync.Mutex
	parentCalls      int
	childCalls       int
	childSentSegs    int
	parentFollowText string
	phrases          []string
	childPromptKey   string
	parentFinalReply string
}

func (m *collabLoopScriptModel) Stream(_ context.Context, _ []llm.Message, onText func(string)) (llm.Message, error) {
	const title = "子智能体复读联调"
	if onText != nil {
		onText(title)
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: title}},
		StopReason: llm.StopDone,
	}, nil
}

func (m *collabLoopScriptModel) StreamWithOptions(
	ctx context.Context,
	history []llm.Message,
	opts llm.StreamOptions,
	cb llm.StreamCallbacks,
) (llm.Message, error) {
	// 自动起标题会经 RichTitleModel.StreamWithOptions 发起无工具请求，避免误算作子智能体调用。
	if len(opts.Tools) == 0 && len(history) == 1 && strings.Contains(history[0].Text(), "标题") {
		return m.Stream(ctx, history, cb.OnText)
	}

	// 按是否携带 task 工具与历史中的子任务提示区分主对话与子会话。
	taskToolName := ""
	for _, td := range opts.Tools {
		if td.Name == "task" || td.Name == "plume.subagents/task" || (strings.Contains(td.Name, "subagents") && strings.HasSuffix(td.Name, "task")) {
			taskToolName = td.Name
			break
		}
	}

	isChild := taskToolName == ""
	if isChild {
		m.mu.Lock()
		m.childCalls++
		m.mu.Unlock()
		return m.streamChildRepeat(ctx, cb)
	}

	var receivedReport string
	for _, msg := range history {
		if msg.Role != llm.RoleUser {
			continue
		}
		txt := msg.Text()
		if strings.Contains(txt, "<subagent_result") {
			receivedReport = txt
		}
	}

	m.mu.Lock()
	m.parentCalls++
	callNo := m.parentCalls
	if receivedReport != "" {
		m.parentFollowText = receivedReport
	}
	m.mu.Unlock()

	if receivedReport != "" {
		if cb.OnText != nil {
			cb.OnText(m.parentFinalReply)
		}
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: m.parentFinalReply}},
			StopReason: llm.StopDone,
		}, nil
	}

	if callNo == 1 {
		args, _ := json.Marshal(map[string]any{
			"agent":       "explore",
			"description": "排查复读故障",
			"prompt":      m.childPromptKey,
		})
		call := llm.Content{
			Type:  "tool_use",
			ID:    "call-subagent-repeat-1",
			Name:  taskToolName,
			Input: args,
		}
		if cb.OnToolUse != nil {
			cb.OnToolUse(call)
		}
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{call},
			StopReason: llm.StopToolUse,
		}, nil
	}

	const waitingText = "已派发子智能体处理，等待结果回报。"
	if cb.OnText != nil {
		cb.OnText(waitingText)
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: waitingText}},
		StopReason: llm.StopDone,
	}, nil
}

func (m *collabLoopScriptModel) streamChildRepeat(ctx context.Context, cb llm.StreamCallbacks) (llm.Message, error) {
	const childPrefix = "我先看一下代码。发现三处问题。\n"
	var out strings.Builder
	out.WriteString(childPrefix)
	if cb.OnText != nil {
		cb.OnText(childPrefix)
	}
	rng := rand.New(rand.NewSource(7))
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	sent := 0
	for sent < 2000 {
		select {
		case <-ctx.Done():
			m.mu.Lock()
			m.childSentSegs = sent
			m.mu.Unlock()
			return llm.Message{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: out.String()}},
				StopReason: llm.StopAborted,
			}, ctx.Err()
		case <-ticker.C:
			chunk := m.phrases[rng.Intn(len(m.phrases))] + "\n"
			out.WriteString(chunk)
			if cb.OnText != nil {
				cb.OnText(chunk)
			}
			sent++
		}
	}
	m.mu.Lock()
	m.childSentSegs = sent
	m.mu.Unlock()
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: out.String()}},
		StopReason: llm.StopDone,
	}, nil
}

func TestSubagentTextRepeatStallAndParentContinuesLive(t *testing.T) {
	h := newHarness(t)
	h.tester.SetLocale("zh-Hans")
	h.app.Prefs.SetReduceMotion("on")
	_ = attachContractPluginsForCollabE2E(t, h)

	const parentFinalReply = "已收到子智能体因复读自动停下的结果，现由主对话继续给出结论。"
	mdl := &collabLoopScriptModel{
		phrases: []string{
			"好。", "执行。", "写。", "调用。",
			"现在。", "并行。", "三个。", "开始写三个文件改动。",
		},
		childPromptKey:   "请排查登录页和导出页问题",
		parentFinalReply: parentFinalReply,
	}
	h.app.NewProviderModel = func(pane.ComposerModel) agent.Model { return mdl }
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	chatmodelmenu.ChooseModel(&h.app.App, &h.app.chat.modelmenu, 0)
	h.tester.Frame()

	h.sendByEnter("请派一个子智能体排查登录页和导出页问题")

	// 等待完整闭环：主对话派子智能体 -> 子会话复读停下 -> 主对话收到回报自动续跑并输出最终回答。
	h.applyUntil("主对话收到子智能体复读停下结果并继续完成", func() bool {
		v := h.app.CurrentView()
		if v == nil || v.Cancel != nil || len(v.Queue) > 0 {
			return false
		}
		mdl.mu.Lock()
		calls := mdl.parentCalls
		report := mdl.parentFollowText
		mdl.mu.Unlock()
		return calls >= 3 && report != ""
	})
	h.settle()
	if !h.tester.HasText(parentFinalReply) {
		t.Fatalf("主对话界面应呈现续跑后的最终结论 %q", parentFinalReply)
	}

	parentView := h.app.CurrentView()
	if parentView == nil {
		t.Fatal("主会话视图为空")
	}
	parentID := parentView.Id

	// 从真实 SQLite 中找出子智能体会话并核对其持久化 TurnStop。
	sums, err := h.store.List(context.Background())
	if err != nil {
		t.Fatalf("读取会话列表失败：%v", err)
	}
	var childSum *session.Summary
	for i := range sums {
		if sums[i].ParentID() == parentID && sums[i].Owner == "plume.subagents" {
			childSum = &sums[i]
			break
		}
	}
	if childSum == nil {
		t.Fatalf("未找到父会话 %q 下的子智能体会话，sums=%+v", parentID, sums)
	}
	childStop, err := h.store.TurnStop(context.Background(), childSum.ID)
	if err != nil {
		t.Fatalf("读取子会话停机状态失败：%v", err)
	}
	wantNotice := locales.LoopTextRepeated()
	if childStop == nil || childStop.Reason != session.StopReasonStalled || childStop.Error != wantNotice {
		t.Fatalf("子会话停止原因应为 stalled 且含复读提示，got=%+v", childStop)
	}

	mdl.mu.Lock()
	gotParentCalls := mdl.parentCalls
	gotChildCalls := mdl.childCalls
	gotChildSegs := mdl.childSentSegs
	gotReport := mdl.parentFollowText
	mdl.mu.Unlock()

	if gotChildCalls != 1 || gotChildSegs == 0 || gotChildSegs > 600 {
		t.Fatalf("子智能体应只跑 1 次且在 600 段内截停，calls=%d segs=%d", gotChildCalls, gotChildSegs)
	}
	if !strings.Contains(gotReport, wantNotice) {
		t.Fatalf("主对话收到的子智能体回报应包含复读提示 %q，got=%q", wantNotice, gotReport)
	}
	if !strings.Contains(gotReport, "stalled") {
		t.Fatalf("主对话收到的子智能体回报应包含 stalled 原因，got=%q", gotReport)
	}
	if gotParentCalls != 3 {
		t.Fatalf("主对话应经历派发(1)->派后收尾(2)->收到回报续跑(3)共 3 次请求，got=%d", gotParentCalls)
	}
	if parentView.LastStop != nil {
		t.Fatalf("主对话续跑正常完成后 LastStop 应清空，got=%+v", parentView.LastStop)
	}

	t.Logf("SUBAGENT_LIVE_METRICS child_stop_reason=%s child_stop_error=%q child_sent_segs=%d parent_calls=%d report_len=%d",
		childStop.Reason, childStop.Error, gotChildSegs, gotParentCalls, len(gotReport))
	t.Logf("SUBAGENT_PARENT_REPORT %s", strings.ReplaceAll(gotReport, "\n", "\\n"))
}

func TestLastSessionFailureMessagePrefersCurrentTurnStopOverOlderFailedMessage(t *testing.T) {
	h := newHarness(t)
	h.tester.SetLocale("zh-Hans")

	const sid = "s-old-failed-then-stalled"
	v := &state.SessionView{
		Id: sid,
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Mine: true, Text: "第一轮提问", Done: true},
			{Id: 2, Mine: false, Failed: "旧轮次上游 502 错误", Done: true},
			{Id: 3, Mine: true, Text: "第二轮提问", Done: true},
			{Id: 4, Mine: false, Text: "好。\n执行。\n写。", Done: true},
		},
		LastStop: &session.TurnStop{
			Reason: session.StopReasonStalled,
			Error:  locales.LoopTextRepeated(),
		},
	}
	h.app.AttachSessionView(sid, v)

	if got := h.app.lastSessionFailureMessage(sid); got != locales.LoopTextRepeated() {
		t.Fatalf("本轮复读停下应回报复读提示而非旧轮次错误：got=%q want=%q", got, locales.LoopTextRepeated())
	}

	// 若本轮 LastStop 无错误信息，仍应回退查找带 Failed 的历史消息。
	v.LastStop = nil
	if got := h.app.lastSessionFailureMessage(sid); got != "旧轮次上游 502 错误" {
		t.Fatalf("LastStop 为空时应回退到最近 Failed 消息：got=%q", got)
	}
}
