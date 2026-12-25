// tool_batch_ask.go 将同一步连续发出的多个 ask_user 工具调用按 <= MaxAskUserQuestions 严格保序分块合批，
// 保持每个调用完整的 BeforeTool/AfterTool 钩子与按序结算语义，并在合批后消歧 QuestionID、保留 Action/ChildTitle 及完整传播四态 Outcome。
package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
)

type askBatchSlotResult struct {
	resp workflow.HumanResponse
	err  error
}

type askBatchSlotReq struct {
	req    workflow.HumanRequest
	input  workflow.AskUserInput
	respCh chan askBatchSlotResult
}

type askQuestionMapping struct {
	mergedID string
	origID   string
}

type askSlotMapping struct {
	questions []askQuestionMapping
}

// runCoalescedAskUserBatch 通过按序闸门将相邻 ask_user 推进到 AskHuman 挂起点，
// 严格按总题数 <= workflow.MaxAskUserQuestions 且不冲突 AskAction 分块发出（严禁溢出槽位抢先于前序暂停槽位弹卡），
// 再按原槽位与原 QuestionID 精准切分回填并等待每个槽位后置钩子结束。
func runCoalescedAskUserBatch(
	ctx context.Context,
	baseTC *agent.ToolContext,
	count int,
	runSlot func(relIdx int, slotTC *agent.ToolContext),
) {
	origRequester := baseTC.HumanRequester
	enters := make([]chan struct{}, count)
	readies := make([]chan struct{}, count)
	finished := make([]chan struct{}, count)
	slots := make([]*askBatchSlotReq, count)
	var wg sync.WaitGroup

	for i := range count {
		enters[i] = make(chan struct{})
		readies[i] = make(chan struct{})
		finished[i] = make(chan struct{})
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(finished[idx])
			<-enters[idx]
			var readyOnce sync.Once
			markReady := func() { readyOnce.Do(func() { close(readies[idx]) }) }
			defer markReady()

			slotTC := *baseTC
			submitted := false
			slotTC.HumanRequester = func(reqCtx context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
				if submitted || req.Kind != workflow.HumanKindQuestion || len(req.Payload) == 0 {
					return origRequester(reqCtx, req)
				}
				var in workflow.AskUserInput
				if err := json.Unmarshal(req.Payload, &in); err != nil || len(in.Questions) == 0 {
					return origRequester(reqCtx, req)
				}
				submitted = true
				slot := &askBatchSlotReq{
					req:    req,
					input:  in,
					respCh: make(chan askBatchSlotResult, 1),
				}
				slots[idx] = slot
				// 因为闸门保证了任意时刻仅有一个槽位推进至此处，所以先挂起再由主协程统一按序分块发出，绝不乱序弹卡。
				markReady()
				select {
				case res := <-slot.respCh:
					return res.resp, res.err
				case <-reqCtx.Done():
					return workflow.HumanResponse{}, reqCtx.Err()
				}
			}
			runSlot(idx, &slotTC)
		}()
	}

	var pending []int
	pendingQs := 0
	var pendingAction *workflow.AskAction

	flush := func() {
		if len(pending) == 0 {
			return
		}
		if len(pending) == 1 {
			idx := pending[0]
			resp, err := origRequester(ctx, slots[idx].req)
			slots[idx].respCh <- askBatchSlotResult{resp: resp, err: err}
			<-finished[idx]
		} else {
			mergedReq, mappings := buildMergedAskHumanRequest(slots, pending)
			resp, err := origRequester(ctx, mergedReq)
			deliverMergedAskResponses(slots, pending, mappings, resp, err, finished)
		}
		pending = nil
		pendingQs = 0
		pendingAction = nil
	}

	for i := range count {
		if pendingQs >= workflow.MaxAskUserQuestions {
			flush()
		}
		close(enters[i])
		<-readies[i]
		slot := slots[i]
		if slot == nil {
			// 参数校验失败或被 BeforeTool 拦截而未进入 AskHuman：等待本槽收尾再继续后续槽位。
			<-finished[i]
			continue
		}
		if len(pending) > 0 && (pendingQs+len(slot.input.Questions) > workflow.MaxAskUserQuestions || actionsConflict(pendingAction, slot.input.Action)) {
			flush()
		}
		pending = append(pending, i)
		pendingQs += len(slot.input.Questions)
		if pendingAction == nil && slot.input.Action != nil {
			cp := *slot.input.Action
			pendingAction = &cp
		}
	}
	flush()
	wg.Wait()
}

func actionsConflict(a, b *workflow.AskAction) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.TrimSpace(a.URL) != strings.TrimSpace(b.URL) || strings.TrimSpace(a.Label) != strings.TrimSpace(b.Label)
}

func buildMergedAskHumanRequest(slots []*askBatchSlotReq, active []int) (workflow.HumanRequest, []askSlotMapping) {
	var mergedQs []workflow.AskQuestion
	mappings := make([]askSlotMapping, len(active))
	var mergedAction *workflow.AskAction
	var childTitle string

	for slotPos, idx := range active {
		in := slots[idx].input
		if mergedAction == nil && in.Action != nil {
			cp := *in.Action
			mergedAction = &cp
		}
		if childTitle == "" && strings.TrimSpace(in.ChildTitle) != "" {
			childTitle = in.ChildTitle
		}
		qs := in.Questions
		qMaps := make([]askQuestionMapping, len(qs))
		for qPos, q := range qs {
			origID := strings.TrimSpace(q.ID)
			if origID == "" {
				origID = fmt.Sprintf("q%d", qPos+1)
			}
			// 用槽位前缀彻底消歧同名 QuestionID（例如两通 ask_user 均使用 q1），回填时再还原为各自 origID。
			mergedID := fmt.Sprintf("s%d_%s", slotPos+1, origID)
			q.ID = mergedID
			mergedQs = append(mergedQs, q)
			qMaps[qPos] = askQuestionMapping{mergedID: mergedID, origID: origID}
		}
		mappings[slotPos] = askSlotMapping{questions: qMaps}
	}

	payload, _ := json.Marshal(workflow.AskUserInput{
		Questions:  mergedQs,
		Action:     mergedAction,
		ChildTitle: childTitle,
	})
	mergedReq := slots[active[0]].req
	mergedReq.Title = mergedQs[0].Question
	mergedReq.Payload = payload
	return mergedReq, mappings
}

func deliverMergedAskResponses(
	slots []*askBatchSlotReq,
	active []int,
	mappings []askSlotMapping,
	resp workflow.HumanResponse,
	err error,
	finished []chan struct{},
) {
	if err != nil {
		for _, idx := range active {
			slots[idx].respCh <- askBatchSlotResult{err: err}
			<-finished[idx]
		}
		return
	}
	var batchReply workflow.AskUserReply
	if len(resp.Payload) > 0 {
		_ = json.Unmarshal(resp.Payload, &batchReply)
	}
	outcome := batchReply.Outcome
	if outcome == "" {
		switch {
		case resp.Expired:
			outcome = workflow.AskOutcomeExpired
		case resp.Declined:
			outcome = workflow.AskOutcomeDismissed
		default:
			outcome = workflow.AskOutcomeAnswered
		}
	}

	byMergedID := make(map[string]workflow.AskAnswer, len(batchReply.Answers))
	for _, ans := range batchReply.Answers {
		if id := strings.TrimSpace(ans.QuestionID); id != "" {
			byMergedID[id] = ans
		}
	}
	flatOffset := 0

	for slotPos, idx := range active {
		slotResp := workflow.HumanResponse{
			AnsweredBy: resp.AnsweredBy,
			Declined:   outcome == workflow.AskOutcomeDismissed,
			Expired:    outcome == workflow.AskOutcomeExpired,
		}
		switch outcome {
		case workflow.AskOutcomeRepliedInChat:
			slotResp.Payload, _ = json.Marshal(workflow.AskUserReply{
				Outcome:     workflow.AskOutcomeRepliedInChat,
				ChatMessage: batchReply.ChatMessage,
			})
		case workflow.AskOutcomeDismissed:
			slotResp.Payload, _ = json.Marshal(workflow.AskUserReply{
				Outcome: workflow.AskOutcomeDismissed,
			})
		case workflow.AskOutcomeExpired:
			slotResp.Payload, _ = json.Marshal(workflow.AskUserReply{
				Outcome: workflow.AskOutcomeExpired,
			})
		default:
			qMaps := mappings[slotPos].questions
			slotAnswers := make([]workflow.AskAnswer, 0, len(qMaps))
			for j, qm := range qMaps {
				var ans workflow.AskAnswer
				if matched, ok := byMergedID[qm.mergedID]; ok {
					ans = matched
				} else if flatOffset+j < len(batchReply.Answers) {
					ans = batchReply.Answers[flatOffset+j]
				}
				ans.QuestionID = qm.origID
				slotAnswers = append(slotAnswers, ans)
			}
			flatOffset += len(qMaps)
			slotResp.Payload, _ = json.Marshal(workflow.AskUserReply{
				Outcome: workflow.AskOutcomeAnswered,
				Answers: slotAnswers,
			})
		}
		slots[idx].respCh <- askBatchSlotResult{resp: slotResp}
		<-finished[idx]
	}
}
