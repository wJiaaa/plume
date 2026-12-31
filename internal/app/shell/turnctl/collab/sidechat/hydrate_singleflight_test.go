// hydrate_singleflight_test.go 验证侧聊冷重启 SQLite 水合在并发读下的每键 singleflight 同步与失败后重试恢复。
package sidechat

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"

	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestSideChatHydrationSingleflightConcurrency(t *testing.T) {
	h := newSideChatHarness(t)
	ctx := context.Background()
	parent := h.createParent(t, "Main Concurrent Hydrate")
	side := h.createChild(t, parent.ID, ModuleID, "Side Concurrent Hydrate")

	// 预置历史消息、派单记录、由该侧聊派生的 peer 会话以及 <main-chat-delta> 水位锚点。
	if err := h.store.Append(ctx, parent.ID, llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: "parent turn 0"}},
		Timestamp: 1000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Append(ctx, parent.ID, llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: "parent turn 1"}},
		Timestamp: 2000,
	}); err != nil {
		t.Fatal(err)
	}
	peer, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		Title:     "Hydrated Peer",
		ProjectID: parent.ProjectID,
		CWD:       parent.CWD,
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID:  parent.ID,
			CallIn:     side.ID,
			ToolCallID: "call-sf-peer",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	detRaw, _ := json.Marshal(DispatchDetails{
		SideChatDispatchItem: collabdata.SideChatDispatchItem{
			CallID:          "call-sf-peer",
			TaskID:          "task-sf-peer",
			ParentSessionID: parent.ID,
			ChildSessionID:  side.ID,
			Title:           "Hydrated dispatch",
			Instruction:     "Inspect peer",
			Destination:     "new",
			TargetSessionID: peer.ID,
			Status:          collabdata.DispatchPending,
		},
		Mode: "card",
	})
	if err := h.store.Append(ctx, side.ID, llm.Message{
		Role:      llm.RoleAssistant,
		Content:   []llm.Content{{Type: "tool_use", ID: "call-sf-peer", Name: ToolDispatchTask, Input: json.RawMessage(`{"title":"Hydrated dispatch","instruction":"Inspect peer"}`)}},
		Timestamp: 1500,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Append(ctx, side.ID, llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "tool_result", ToolUseID: "call-sf-peer", Name: ToolDispatchTask, Details: detRaw}},
		Timestamp: 1500,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Append(ctx, side.ID, llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: "<main-chat-delta>[#0 user] parent turn 0</main-chat-delta>"}},
		Timestamp: 1600,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. 首次调用携已取消 ctx 导致水合失败：必须先 Delete waiter 再 close(done)，不毒化后续正常水合。
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	h.mod.ensureChildHydrated(canceledCtx, side.ID, parent.ID)
	if _, exists := h.mod.hydratedSides.Load(side.ID); exists {
		t.Fatal("failed hydration must delete waiter entry so subsequent callers can retry")
	}

	// 2. 多 goroutine 并发同时调用 PanelSnapshot 与 ListDispatchPeers：
	//    所有并发调用方必须等待同一 singleflight SQLite 水合完成，绝不能读到空/半截派单或空 peer 列表。
	start := make(chan struct{})
	const workers = 8
	var wg sync.WaitGroup
	errCh := make(chan string, workers*2)
	for i := range workers {
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			snap := h.mod.PanelSnapshot(ctx, parent.ID, side.ID, false)
			if !slices.ContainsFunc(snap.Dispatches, func(d collabdata.SideChatDispatchItem) bool {
				return d.CallID == "call-sf-peer" && d.TargetSessionID == peer.ID
			}) {
				errCh <- "PanelSnapshot missed hydrated dispatch under concurrency"
			}
		}()
		go func(idx int) {
			defer wg.Done()
			<-start
			peers := h.mod.ListDispatchPeers(ctx, parent.ID, side.ID)
			if !slices.ContainsFunc(peers, func(p collabdata.SideChatPeerOption) bool {
				return p.SessionID == peer.ID
			}) {
				errCh <- "ListDispatchPeers missed hydrated peer under concurrency"
			}
			_ = idx
		}(i)
	}
	close(start)
	wg.Wait()
	close(errCh)
	for msg := range errCh {
		t.Fatal(msg)
	}

	// 3. 并发水位水合（含先失败取消 + 并发正常水合）必须全部观察到一致水位 LastSeq=0。
	parentRecs, err := h.store.Records(ctx, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	h.mod.ensureReadMarkHydrated(canceledCtx, parent.ID, side.ID, parentRecs)
	if _, exists := h.mod.hydratedMarks.Load(side.ID); exists {
		t.Fatal("failed read-mark hydration must delete waiter entry")
	}
	startMarks := make(chan struct{})
	var mwg sync.WaitGroup
	markErrs := make(chan string, workers)
	for range workers {
		mwg.Add(1)
		go func() {
			defer mwg.Done()
			<-startMarks
			h.mod.ensureReadMarkHydrated(ctx, parent.ID, side.ID, parentRecs)
			raw, ok := h.mod.marks.Load(side.ID)
			if !ok {
				markErrs <- "read mark missing after concurrent hydration"
				return
			}
			if mk := raw.(ReadMark); mk.LastSeq != 0 {
				markErrs <- "unexpected hydrated read mark LastSeq"
			}
		}()
	}
	close(startMarks)
	mwg.Wait()
	close(markErrs)
	for msg := range markErrs {
		t.Fatal(msg)
	}
}
