// types_test.go 验证原生协作纯值数据快照的转换、深拷贝、状态判定、投递解析与值相等比较。
package collabdata

import (
	"encoding/json"
	"testing"
	"time"

	"plume/internal/core/agent/delivery"
)

func TestTaskSnapshotRecordRoundtripLiveMetaAndPredicates(t *testing.T) {
	reported := false
	rec := delivery.TaskRecord{
		ID:              "sa-1",
		ParentSessionID: "sess-p",
		ChildSessionID:  "sess-c",
		Origin:          delivery.TaskOriginLocal,
		Agent:           "reviewer",
		Description:     "Review diff",
		State:           delivery.TaskRunning,
		Reported:        &reported,
		Yielded:         json.RawMessage(`{"passed":true}`),
		YieldWarnings:   []string{"warn-a"},
		ActivityLog:     []string{"step-1"},
	}

	snap := TaskSnapshotFromRecord(rec)
	if !snap.CanStop() || snap.IsReadOnly() || snap.IsProviderNative() || snap.IsReported() {
		t.Fatalf("本地运行中任务快照判定异常：%+v", snap)
	}

	// 修改原记录切片不应污染快照（深拷贝隔离）。
	rec.ActivityLog[0] = "mutated"
	if snap.ActivityLog[0] != "step-1" {
		t.Fatal("TaskSnapshotFromRecord 未深拷贝切片")
	}

	cloned := snap.Clone()
	if !snap.Equal(cloned) {
		t.Fatal("Clone 副本应与原快照 Equal=true")
	}
	cloned.ApplyLiveMeta(ChildLiveMeta{
		WaitingApproval: true,
		Reconnecting:    true,
		Writing:         true,
		CurrentActivity: "Running tests",
	})
	if snap.Equal(cloned) {
		t.Fatal("叠加实时态后 Equal 应返回 false")
	}
	if !cloned.WaitingApproval || cloned.CurrentActivity != "Running tests" {
		t.Fatalf("ApplyLiveMeta 字段未生效：%+v", cloned)
	}

	failed := cloned
	failed.State = delivery.TaskFailed
	failed.Resumable = true
	if !failed.IsIncomplete() || !failed.ShowWayBack() || !failed.HasReportOutput() {
		t.Fatalf("失败可续跑任务判定异常：%+v", failed)
	}

	done := failed
	done.State = delivery.TaskDone
	done.StopReason = delivery.TaskStopDone
	if done.IsIncomplete() || done.ShowWayBack() {
		t.Fatalf("正常完成任务不应触发未完成或续跑按钮：%+v", done)
	}
}

func TestSideChatDispatchPeersAndPanelSnapshotEquality(t *testing.T) {
	if NormalizeDispatchStatus("completed") != DispatchDone ||
		NormalizeDispatchStatus("canceled") != DispatchStopped ||
		NormalizeDispatchStatus("unknown") != DispatchPending {
		t.Fatal("NormalizeDispatchStatus 归一化不符预期")
	}

	peers := EligiblePeers("side-1", []SideChatPeerOption{
		{SessionID: "s1", Title: "Main Peer"},
		{SessionID: "s1", Title: "Duplicate"},
		{SessionID: "s2", Title: "Archived", Archived: true},
		{SessionID: "s3", Title: "Child", IsChild: true},
		{SessionID: "s4", Title: "Other CallIn", CallIn: "side-2"},
		{SessionID: "s5", Title: "", CallIn: "side-1"},
	})
	if len(peers) != 2 || peers[0].SessionID != "s1" || peers[1].SessionID != "s5" || peers[1].Title != "s5" {
		t.Fatalf("EligiblePeers 过滤或去重异常：%+v", peers)
	}

	panelA := SideChatPanelSnapshot{
		ParentSessionID: "p1",
		ChildSessionID:  "side-1",
		Dispatches:      []SideChatDispatchItem{{TaskID: "d1", Status: DispatchQueued}},
		PendingQuotes:   []SideChatQuote{{QuoteID: "q1", Text: "snippet", FromRole: "assistant"}},
	}
	panelB := panelA
	panelB.Dispatches = []SideChatDispatchItem{{TaskID: "d1", Status: DispatchRunning}}
	if !panelA.Equal(panelA) || panelA.Equal(panelB) {
		t.Fatal("SideChatPanelSnapshot.Equal 判定异常")
	}
}

func TestSubagentPanelSelectedTaskAndDeliveryParsing(t *testing.T) {
	snap := SubagentPanelSnapshot{
		ParentSessionID: "p1",
		Tasks: []TaskSnapshot{
			{TaskRecord: delivery.TaskRecord{ID: "t1", State: delivery.TaskDone}},
			{TaskRecord: delivery.TaskRecord{ID: "t2", State: delivery.TaskRunning}},
			{TaskRecord: delivery.TaskRecord{ID: "t3", State: delivery.TaskDone}},
		},
	}
	if sel, ok := snap.SelectedTask(); !ok || sel.ID != "t2" {
		t.Fatalf("未显式指定时应优先选中最新活跃任务 t2，got=%+v ok=%v", sel, ok)
	}
	snap.SelectedTaskID = "t1"
	if sel, ok := snap.SelectedTask(); !ok || sel.ID != "t1" {
		t.Fatalf("显式指定 SelectedTaskID 时应精准命中 t1，got=%+v ok=%v", sel, ok)
	}

	xmlBody := `<subagent_result id="sa-9" agent="@Auditor" status="done">
Description: Security check
StopReason: done
All clear
</subagent_result>`
	entries := ParseDeliveryEntries(nil, xmlBody, "fallback", "child-9", "done")
	if len(entries) != 1 || entries[0].TaskID != "sa-9" || entries[0].Agent != "auditor" || entries[0].Description != "Security check" {
		t.Fatalf("XML 投递条目解析失败：%+v", entries)
	}

	jsonDetails := json.RawMessage(`{"reports":[{"taskId":"sa-10","agent":"coder","description":"Fix build","status":"done"}]}`)
	jsonEntries := ParseDeliveryEntries(jsonDetails, xmlBody, "", "", "")
	if len(jsonEntries) != 1 || jsonEntries[0].TaskID != "sa-10" {
		t.Fatalf("JSON 批量 reports 应优先于 XML 回退：%+v", jsonEntries)
	}
	row := DeliveryRowSnapshot{DeliveryKind: "subagent", Entries: jsonEntries}
	// 另开会话的汇报也带 reports 条目，不能因此被当成子智能体结果来画。
	linked := DeliveryRowSnapshot{
		DeliveryKind: "spawned_report",
		Entries:      ParseDeliveryEntries(json.RawMessage(`{"reports":[{"sessionId":"s2","title":"另开的会话","status":"done"}]}`), "", "", "", ""),
	}
	if len(linked.Entries) != 1 || linked.IsSubagentDelivery() {
		t.Fatalf("spawned_report must not be claimed by subagent cards: %+v", linked)
	}
	if !row.IsSubagentDelivery() || !row.Equal(row) {
		t.Fatal("DeliveryRowSnapshot 判定或相等校验异常")
	}
}

func TestOfferAndSpawnProposalLifecycleAndExpiry(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	wtFalse := false
	wtTrue := true
	offer := OfferView{
		OfferID:           "off-1",
		SessionID:         "s1",
		WorktreeSupported: &wtFalse,
		ExpiresAt:         now.Add(-time.Second).UnixMilli(),
		Status:            ProposalPending,
	}
	if offer.ID() != "off-1" || !offer.IsPending() || !offer.IsExpired(now) || offer.WorktreeAllowed() {
		t.Fatalf("OfferView 状态判定异常：%+v", offer)
	}
	if (OfferView{}).WorktreeAllowed() {
		t.Fatal("OfferView 在 WorktreeSupported 为 nil 时必须视为不允许")
	}
	if !(OfferView{WorktreeSupported: &wtTrue}).WorktreeAllowed() {
		t.Fatal("OfferView 在 WorktreeSupported 为 &true 时应允许工作树")
	}

	// 继承态优先级高于 started。
	inherited := SpawnProposalView{
		OriginSessionID:  "origin-s",
		StartedSessionID: "child-s",
		Status:           ProposalStarted,
	}
	if got := inherited.EffectiveStatus("forked-s", now); got != ProposalInherited {
		t.Fatalf("跨会话继承提案必须判定为 inherited，got=%q", got)
	}

	// 超过 7 天 TTL 的待定提案判定为 expired；未知态 nil 必须视为不允许工作树。
	oldProposal := SpawnProposalView{
		OriginSessionID: "s1",
		CreatedAt:       now.Add(-ProposalTTL - time.Minute).UnixMilli(),
		Status:          ProposalPending,
	}
	if got := oldProposal.EffectiveStatus("s1", now); got != ProposalExpired {
		t.Fatalf("超过 7 天 TTL 应判定为 expired，got=%q", got)
	}
	if oldProposal.WorktreeAllowed() || !oldProposal.Equal(oldProposal) {
		t.Fatal("SpawnProposalView 未知态 nil 应不允许工作树且自等")
	}
	if (SpawnProposalView{WorktreeSupported: &wtFalse}).WorktreeAllowed() {
		t.Fatal("SpawnProposalView 在 WorktreeSupported 为 &false 时应不允许工作树")
	}
	if !(SpawnProposalView{WorktreeSupported: &wtTrue}).WorktreeAllowed() {
		t.Fatal("SpawnProposalView 在 WorktreeSupported 为 &true 时应允许工作树")
	}
}
