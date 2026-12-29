package transcript

import (
	"fmt"
	"testing"
	"time"

	chatrun "plume/internal/app/chat/running"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/llm"
)

func TestSplitEngineStepRendersToolsAboveProseHidesRunningRowAndShowsDelivery(t *testing.T) {
	now := time.Now()
	user := &statetranscript.ChatMessage{Id: 1, Seq: 0, Mine: true, Text: "总结一下链路", Done: true, CreatedAt: now}
	toolCalls := make([]*statetranscript.ToolCallEntry, 0, 10)
	for i := 1; i <= 10; i++ {
		toolCalls = append(toolCalls, &statetranscript.ToolCallEntry{
			Id:         fmt.Sprintf("call-%d", i),
			Name:       "inspect_code",
			Done:       true,
			StartedAt:  now,
			FinishedAt: now.Add(time.Second),
		})
	}
	toolStep := &statetranscript.ChatMessage{
		Id:        2,
		Seq:       1,
		Done:      true,
		StartedAt: now,
		ToolCalls: toolCalls,
	}
	replyStep := &statetranscript.ChatMessage{
		Id:        3,
		Seq:       3,
		Text:      "1. 发送和调度。\n2. 执行回合。\n3. 刷新界面和恢复历史。",
		Done:      false,
		StartedAt: now.Add(2 * time.Second),
	}

	// 流式输出最终多行正文期间：工具组在正文上方，且底部运行行应隐藏。
	liveItems := BuildTranscriptItems([]*statetranscript.ChatMessage{user, toolStep, replyStep}, true, true)
	toolIdx, replyIdx := -1, -1
	for i, it := range liveItems {
		if it.Kind == statetranscript.ItemToolGroup && toolIdx < 0 {
			toolIdx = i
		}
		if it.Kind == statetranscript.ItemReply && replyIdx < 0 {
			replyIdx = i
		}
	}
	if toolIdx < 0 || replyIdx < 0 || toolIdx >= replyIdx {
		t.Fatalf("流式期间工具组必须排在正文之前: toolIdx=%d replyIdx=%d", toolIdx, replyIdx)
	}
	if !chatrun.RunningRowShouldHide([]*statetranscript.ChatMessage{toolStep, replyStep}, replyStep) {
		t.Fatal("拆分后的多行最终正文步在流式阶段应隐藏底部运行状态行")
	}

	// 轮末结算并携带回合级 FileChanges：工具组在前，正文其后，文件交付卡在正文之下、统一操作页脚之前。
	replyStep.Done = true
	replyStep.FinishedAt = now.Add(5 * time.Second)
	replyStep.FileChanges = &llm.FileChangeRef{IDs: []string{"chg-1"}, Paths: []string{"app.go"}}
	view := &state.SessionView{
		Id:       "sess-engine-layout",
		Messages: []*statetranscript.ChatMessage{user, toolStep, replyStep},
	}
	doneItems := BuildTranscriptItemsForView(view, false, true)
	toolIdx, replyIdx = -1, -1
	deliveryIdx, footerIdx := -1, -1
	for i, it := range doneItems {
		switch it.Kind {
		case statetranscript.ItemToolGroup:
			if toolIdx < 0 {
				toolIdx = i
			}
		case statetranscript.ItemReply:
			if replyIdx < 0 {
				replyIdx = i
			}
		case statetranscript.ItemDelivery:
			deliveryIdx = i
		case statetranscript.ItemFooter:
			footerIdx = i
		}
	}
	if toolIdx < 0 || replyIdx < 0 || deliveryIdx < 0 || footerIdx < 0 ||
		!(toolIdx < replyIdx && replyIdx < deliveryIdx && deliveryIdx < footerIdx) {
		t.Fatalf("轮末排版顺序应为 ToolGroup < Reply < Delivery < Footer: toolIdx=%d replyIdx=%d deliveryIdx=%d footerIdx=%d", toolIdx, replyIdx, deliveryIdx, footerIdx)
	}
}
