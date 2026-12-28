// text_repetition_collab_live_test.go 在真实无头壳与真实内置插件下验证子智能体复读回报续跑以及拍档群聊成员复读停下不等待。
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
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return mdl }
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

type botsLoopModel struct {
	mu      sync.Mutex
	calls   int
	sentSeg int
	phrases []string
}

func (m *botsLoopModel) Stream(_ context.Context, _ []llm.Message, onText func(string)) (llm.Message, error) {
	if onText != nil {
		onText("群成员复读")
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "群成员复读"}},
		StopReason: llm.StopDone,
	}, nil
}

func (m *botsLoopModel) StreamWithOptions(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	if len(opts.Tools) == 0 && len(history) == 1 && strings.Contains(history[0].Text(), "标题") {
		return m.Stream(ctx, history, cb.OnText)
	}
	m.mu.Lock()
	m.calls++
	m.mu.Unlock()

	const prefix = "我先看一下代码。发现三处问题。\n"
	var out strings.Builder
	out.WriteString(prefix)
	if cb.OnText != nil {
		cb.OnText(prefix)
	}
	rng := rand.New(rand.NewSource(17))
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	sent := 0
	for sent < 2000 {
		select {
		case <-ctx.Done():
			m.mu.Lock()
			m.sentSeg = sent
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
	m.sentSeg = sent
	m.mu.Unlock()
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: out.String()}},
		StopReason: llm.StopDone,
	}, nil
}

func TestBotsGroupMemberTextRepeatStallEndsWithoutWaitingLive(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.SetReduceMotion("on")
	call, modelID := openBotsShell(t, h)

	newBot := func(name, avatar string) string {
		var res struct {
			Bot struct {
				ID string `json:"id"`
			} `json:"bot"`
		}
		call("bots.create", map[string]any{"name": name, "avatar": avatar, "model": modelID, "memoryOff": true}, &res)
		if res.Bot.ID == "" {
			t.Fatalf("创建拍档 %s 失败", name)
		}
		return res.Bot.ID
	}
	fox := newBot("小狐", "fox")
	cat := newBot("小猫", "cat")

	var created struct {
		Group struct {
			ID string `json:"id"`
		} `json:"group"`
	}
	call("bots.groups.create", map[string]any{"name": "复读联调群", "members": []string{fox, cat}, "owner": fox}, &created)
	gid := created.Group.ID
	if gid == "" {
		t.Fatal("创建拍档群失败")
	}

	mdl := &botsLoopModel{
		phrases: []string{
			"好。", "执行。", "写。", "调用。",
			"现在。", "并行。", "三个。", "开始写三个文件改动。",
		},
	}
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return mdl }

	call("bots.group.send", map[string]any{"id": gid, "text": "@小猫 请排查导出问题"}, nil)

	type groupMsg struct {
		Author string `json:"author"`
		Status string `json:"status"`
		Reason string `json:"reason"`
		Error  string `json:"error"`
		Text   string `json:"text"`
	}
	type groupState struct {
		Active bool `json:"active"`
	}

	var finalCatMsg groupMsg
	var finalActive bool
	h.applyUntil("群成员复读以 stalled 结束且群聊不再等待", func() bool {
		h.tester.Frame()
		var msgs struct {
			Messages []groupMsg `json:"messages"`
		}
		call("bots.group.messages", map[string]any{"id": gid}, &msgs)
		found := false
		for _, m := range msgs.Messages {
			if m.Author == cat && m.Status != "" {
				finalCatMsg = m
				found = true
			}
		}
		if !found {
			return false
		}
		var st groupState
		call("bots.group.state", map[string]any{"id": gid}, &st)
		finalActive = st.Active
		return !st.Active
	})

	if finalCatMsg.Status != "failed" || finalCatMsg.Reason != "stalled" {
		t.Fatalf("群成员应以 failed/stalled 收尾，got=%+v", finalCatMsg)
	}
	if finalActive {
		t.Fatal("群成员复读停下后群聊应不再等待（active=false）")
	}
	if !strings.HasPrefix(finalCatMsg.Text, "我先看一下代码。发现三处问题。\n") {
		t.Fatalf("群成员截短后的正文应保留正常短前缀，got=%q", finalCatMsg.Text)
	}
	if len(finalCatMsg.Text) > 200 {
		t.Fatalf("群成员存盘文本不应包含成片复读，len=%d text=%q", len(finalCatMsg.Text), finalCatMsg.Text)
	}

	mdl.mu.Lock()
	gotCalls, gotSegs := mdl.calls, mdl.sentSeg
	mdl.mu.Unlock()
	if gotCalls != 1 || gotSegs == 0 || gotSegs > 600 {
		t.Fatalf("群成员应只请求 1 次且在 600 段内截停，calls=%d segs=%d", gotCalls, gotSegs)
	}

	t.Logf("BOTS_LIVE_METRICS member_status=%s member_reason=%s group_active=%v sent_segs=%d kept_text=%q",
		finalCatMsg.Status, finalCatMsg.Reason, finalActive, gotSegs, finalCatMsg.Text)
}

func TestLastSessionFailureMessagePrefersCurrentTurnStopOverOlderFailedMessage(t *testing.T) {
	h := newHarness(t)
	h.tester.SetLocale("zh-Hans")

	const sid = "s-old-failed-then-stalled"
	v := &state.SessionView{
		Id: sid,
		Messages: []*state.ChatMessage{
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
