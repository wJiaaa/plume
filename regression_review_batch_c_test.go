// regression_review_batch_c_test.go 覆盖批次 C 修复的零值时间、英文复数词条、思考档位一致、队列保护与模型重发下标重查。
package main

import (
	"testing"
	"time"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/session"
)

func TestZeroTimestampsSuppressedInTranscriptAndSidebar(t *testing.T) {
	now := time.Date(2026, 12, 3, 15, 0, 0, 0, time.Local)
	if got := formatConversationTimeFor(locales.In("zh-Hans"), time.Time{}, now); got != "" {
		t.Fatalf("零值时间不应格式化为 1年1月1日，实际 %q", got)
	}
	items := buildTranscriptItems([]*chatMessage{
		{id: 1, mine: true, text: "无时间戳提问"},
		{id: 2, mine: false, done: true, text: "无时间戳回复"},
	}, false, false)
	if len(items) == 0 || items[0].showTimeSep {
		t.Fatalf("零值时间戳消息不应显示时间分割线：items=%+v", items)
	}

	h := newHarness(t)
	h.app.sessions = []session.Summary{{ID: "s-zero", Title: "无时间戳会话", UpdatedAt: 0}}
	h.tester.Frame()
}

func TestEnglishSessionCardTurnsStepsIncludesTurnUnit(t *testing.T) {
	en := locales.In("en")
	if got := en.SessionCardTurnsSteps(1, 2); got != "1 turn · 2 steps" {
		t.Fatalf("英文单数轮次格式错误：got=%q", got)
	}
	if got := en.SessionCardTurnsSteps(3, 1); got != "3 turns · 1 step" {
		t.Fatalf("英文复数轮次格式错误：got=%q", got)
	}
}

func TestThinkingOptionIndexMatchesResolveThinkingOption(t *testing.T) {
	options := []thinkingOption{
		{value: llm.ThinkingLow},
		{value: llm.ThinkingHigh},
	}
	idx := thinkingOptionIndex(llm.ThinkingMax, options)
	if options[idx].value != llm.ThinkingHigh {
		t.Fatalf("ThinkingMax 在 [low, high] 上应回落到 high，实际 %q", options[idx].value)
	}
}

func TestSendQueueItemNowGuardsMissingModelAndDoubleClick(t *testing.T) {
	h := newHarness(t)
	h.app.models = nil
	view := &sessionView{
		id: "s-q",
		queue: []session.QueueItem{
			{ID: "q1", Text: "第一条"},
			{ID: "q2", Text: "第二条"},
		},
	}
	h.app.sendQueueItemNow(view, "q1")
	if len(view.queue) != 2 {
		t.Fatalf("无可用模型时 sendQueueItemNow 不应删除队列项，剩余 %d 条", len(view.queue))
	}

	// 已有 pendingSendNow 时再次点击不应覆盖第一条。
	h.app.models = []composerModel{{id: "p/m1", providerID: "p", modelID: "m1"}}
	view.pendingSendNow = &session.QueueItem{ID: "q0", Text: "正在切发的上一条"}
	h.app.sendQueueItemNow(view, "q1")
	if view.pendingSendNow.ID != "q0" || len(view.queue) != 2 {
		t.Fatalf("重复点击 sendQueueItemNow 不应覆盖已有 pendingSendNow：pending=%+v queue=%d", view.pendingSendNow, len(view.queue))
	}
}

func TestConfirmModelSwitchReResolvesByModelID(t *testing.T) {
	h := newHarness(t)
	h.app.models = []composerModel{
		{id: "p/m-new-0", providerID: "p", modelID: "m-new-0"},
		{id: "p/m-target", providerID: "p", modelID: "m-target"},
	}
	h.app.modelIdx = 0
	// 弹窗开启时旧下标为 0，随后列表变化使 p/m-target 移动到下标 1。
	h.app.modelSwitchConfirm = &modelSwitchConfirmState{
		sessionID: "",
		modelIdx:  0,
		modelID:   "p/m-target",
	}
	h.app.confirmModelSwitchAndResend()
	if h.app.modelIdx != 1 {
		t.Fatalf("confirmModelSwitchAndResend 应按 modelID 重新解析下标为 1，实际 %d", h.app.modelIdx)
	}
}
