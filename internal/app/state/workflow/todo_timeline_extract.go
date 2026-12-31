// todo_timeline_extract.go 提供共享且零外部状态循环依赖的带消息签名缓存待办时间线推导引擎，
// 供对话流待办卡片与右侧计划面板共同消费，核心入口为 ExtractTodoTimelineCached 与 BuildTodoTimelineSnap。
package workflow

import (
	"fmt"
	"strings"
	"time"

	"plume/internal/core/agent/workflow"
)

// ExtractTodoTimelineCached 带全量并发签名缓存推导待办时间线快照；命中缓存时零重复解析，未命中时原地更新缓存。
func ExtractTodoTimelineCached(cache map[string]TodoCacheEntry, src TodoTimelineSource) TodoTimelineSnap {
	if src == nil {
		return TodoTimelineSnap{}
	}
	sig := ComputeTodoTimelineSignature(src)
	key := src.CacheKey()
	if cache != nil && key != "" {
		if cached, ok := cache[key]; ok && cached.Signature == sig && cached.Timeline.Signature == sig {
			return cached.Timeline
		}
	}
	snap := BuildTodoTimelineSnap(src, sig)
	if cache != nil && key != "" {
		cache[key] = TodoCacheEntry{
			Signature: sig,
			Items:     snap.Items,
			Timeline:  snap,
		}
	}
	return snap
}

type todoCycleScan struct {
	initialIDs        map[string]bool
	latestItems       []workflow.TodoItem
	approvedPlanTitle string
	todoGoal          string
	lastModelID       string
	sawNewUserTurn    bool
	cycleReset        bool
	addedByAgent      map[string]bool
	donePos           map[string]TodoToolPos
	durEvents         []TodoDurationEvent
	tracker           *StepSpanTracker
	planCycleMsgIdx   int
}

func newTodoCycleScan() *todoCycleScan {
	return &todoCycleScan{
		addedByAgent:    map[string]bool{},
		donePos:         map[string]TodoToolPos{},
		tracker:         NewStepSpanTracker(),
		planCycleMsgIdx: -1,
	}
}

func (sc *todoCycleScan) resetCycle(mi int) {
	sc.initialIDs = nil
	sc.addedByAgent = map[string]bool{}
	sc.donePos = map[string]TodoToolPos{}
	sc.tracker = NewStepSpanTracker()
	sc.approvedPlanTitle = ""
	sc.todoGoal = ""
	sc.planCycleMsgIdx = mi
	sc.cycleReset = true
}

func (sc *todoCycleScan) scanSource(src TodoTimelineSource) {
	msgCount := src.MessageCount()
	for mi := 0; mi < msgCount; mi++ {
		m := src.MessageAt(mi)
		if !m.Valid {
			continue
		}
		if m.Mine {
			if !m.Steered && !m.HasDelivery && !m.HasPeer && len(sc.latestItems) > 0 {
				sc.sawNewUserTurn = true
			}
			continue
		}
		if m.ModelID != "" {
			sc.lastModelID = m.ModelID
		}
		callCount := src.ToolCallCount(mi)
		for ci := 0; ci < callCount; ci++ {
			sc.feedDoneToolCall(mi, ci, m, src.ToolCallAt(mi, ci))
		}
	}
}

func (sc *todoCycleScan) feedDoneToolCall(mi, ci int, m TodoMessageSnapshot, tc TodoToolCallSnapshot) {
	if !tc.Valid || tc.IsError || !tc.Done {
		return
	}
	if tc.Name == "submit_plan" {
		sc.durEvents = append(sc.durEvents, TodoDurationEvent{
			IsSubmitPlan: true,
			Timestamp:    todoSnapshotEventTime(tc, m),
			NewUserTurn:  sc.sawNewUserTurn,
		})
		if sc.sawNewUserTurn || len(sc.latestItems) > 0 {
			sc.resetCycle(mi)
			sc.latestItems = nil
		}
		if title := DecodeApprovedPlanTitle(tc.Details); title != "" {
			sc.approvedPlanTitle = title
		}
		sc.sawNewUserTurn = false
		return
	}
	if tc.Name != "todo_write" {
		return
	}
	det, ok := DecodeTodoDetails(tc.Details, tc.Input)
	if !ok || det.Todos == nil {
		return
	}
	items := det.Todos
	sc.durEvents = append(sc.durEvents, TodoDurationEvent{
		Timestamp:   todoSnapshotEventTime(tc, m),
		Goal:        det.Goal,
		Items:       items,
		NewUserTurn: sc.sawNewUserTurn,
	})
	if ShouldResetTodoCycle(sc.latestItems, items, sc.todoGoal, det.Goal, sc.sawNewUserTurn) {
		sc.resetCycle(mi)
	}
	sc.sawNewUserTurn = false
	if g := strings.TrimSpace(det.Goal); g != "" {
		sc.todoGoal = g
	}
	if sc.planCycleMsgIdx < 0 {
		sc.planCycleMsgIdx = mi
	}
	if sc.initialIDs == nil && len(items) > 0 {
		sc.initialIDs = make(map[string]bool, len(items))
		for _, it := range items {
			sc.initialIDs[it.ID] = true
		}
	}
	roundActive := ""
	for _, it := range items {
		if sc.initialIDs != nil && !sc.initialIDs[it.ID] {
			sc.addedByAgent[it.ID] = true
		}
		if it.Status == workflow.TodoInProgress {
			roundActive = it.ID
		} else if it.Status == workflow.TodoCompleted {
			if _, seen := sc.donePos[it.ID]; !seen {
				sc.donePos[it.ID] = TodoToolPos{Msg: mi, Call: ci}
			}
		}
	}
	sc.tracker.Advance(roundActive, TodoToolPos{Msg: mi, Call: ci})
	sc.latestItems = items
}

// BuildTodoTimelineSnap 从消息流只读视图推导完整的待办时间线快照（含步骤耗时、子活动、摘要、产出文件与失败信息）。
func BuildTodoTimelineSnap(src TodoTimelineSource, sig string) TodoTimelineSnap {
	snap := TodoTimelineSnap{Signature: sig}
	if src == nil {
		return snap
	}
	sc := newTodoCycleScan()
	sc.scanSource(src)
	snap.Items = sc.latestItems
	snap.CycleReset = sc.cycleReset
	if len(sc.latestItems) == 0 {
		return snap
	}
	title := sc.approvedPlanTitle
	if title == "" {
		title = sc.todoGoal
	}
	snap.FullGoal = resolveTodoFullGoalFromSource(src, title, sc.planCycleMsgIdx)
	snap.PlanTitle = TrimTodoLine(snap.FullGoal, todoMaxGoalRunes)
	snap.ModelID, snap.ModelName = resolveTodoModelFromSource(src, sc.lastModelID)
	stepDurs := ComputeTodoStepDurations(sc.durEvents)
	snap.StepMeta, snap.TotalDoneSec = buildTodoStepMetaMap(src, sc, stepDurs)
	return snap
}

func buildTodoStepMetaMap(src TodoTimelineSource, sc *todoCycleScan, stepDurs map[string]int) (map[string]TodoStepMeta, int) {
	stepMeta := make(map[string]TodoStepMeta, len(sc.latestItems))
	prevFallbackPos := TodoToolPos{Msg: max(0, sc.planCycleMsgIdx), Call: -1}
	totalDoneSec := 0
	for _, it := range sc.latestItems {
		meta := TodoStepMeta{
			AddedByAgent: sc.addedByAgent[it.ID],
			Note:         strings.TrimSpace(it.Note),
			Error:        strings.TrimSpace(it.Error),
			DurationSec:  it.DurationSec,
		}
		if meta.DurationSec <= 0 {
			meta.DurationSec = stepDurs[it.ID]
		}
		if it.Status == workflow.TodoCompleted && meta.DurationSec > 0 {
			totalDoneSec += meta.DurationSec
		}
		spans := sc.tracker.Spans[it.ID]
		if len(spans) == 0 && it.Status == workflow.TodoCompleted {
			if endPos, ok := sc.donePos[it.ID]; ok {
				spans = []TodoToolSpan{{Start: prevFallbackPos, End: endPos}}
				prevFallbackPos = endPos
			}
		} else if endPos, ok := sc.donePos[it.ID]; ok {
			prevFallbackPos = endPos
		}
		traceSubs, traceFiles, traceSummary, traceErr := collectStepSpansTraceFromSource(src, spans)
		meta.Files = traceFiles
		meta.Summary = traceSummary
		meta.Substeps = resolveStepSubsteps(it, traceSubs)
		if it.Status == workflow.TodoInProgress && meta.Error == "" {
			meta.Error = resolveTodoFailureSummaryFromSource(src, traceErr)
		}
		stepMeta[it.ID] = meta
	}
	return stepMeta, totalDoneSec
}

func resolveStepSubsteps(it workflow.TodoItem, traceSubs []TodoSubstepMeta) []TodoSubstepMeta {
	if len(it.Substeps) == 0 {
		return traceSubs
	}
	out := make([]TodoSubstepMeta, 0, len(it.Substeps))
	for idx, raw := range it.Substeps {
		if txt := strings.TrimSpace(raw); txt != "" {
			out = append(out, TodoSubstepMeta{
				ID:      fmt.Sprintf("lit-%s-%d", it.ID, idx),
				Kind:    InferSubstepKindFromText(txt),
				Literal: txt,
				State:   TodoSubstepDone,
			})
		}
	}
	return out
}

type spanTraceAcc struct {
	all        []TodoSubstepMeta
	seenFiles  map[string]struct{}
	fileList   []string
	proseParts []string
	lastErr    string
}

func (a *spanTraceAcc) addFile(fp string) {
	fp = strings.TrimSpace(fp)
	if fp == "" {
		return
	}
	if _, dup := a.seenFiles[fp]; dup {
		return
	}
	a.seenFiles[fp] = struct{}{}
	a.fileList = append(a.fileList, fp)
}

func (a *spanTraceAcc) recordToolCall(mi, ci int, tc TodoToolCallSnapshot) {
	if isBareStreamingToolCallSnapshot(tc) {
		return
	}
	if sub, ok := buildSubstepFromToolSnapshot(tc, fmt.Sprintf("m%d-c%d", mi, ci)); ok {
		emptyRunning := !tc.Done && sub.Kind != "agent" && sub.FilePath == "" && sub.Target == "" &&
			strings.TrimSpace(tc.Summary) == "" && len(tc.Input) == 0
		if !emptyRunning {
			a.all = append(a.all, sub)
			if sub.FilePath != "" && (sub.Kind == "create" || sub.Kind == "edit") {
				a.addFile(sub.FilePath)
			}
		}
	}
	if tc.DiffPath != "" {
		a.addFile(tc.DiffPath)
	}
	if tc.RealFailure {
		if errTxt := TodoFirstNonEmptyLine(tc.Result); errTxt != "" {
			a.lastErr = TrimTodoLine(errTxt, todoMaxErrRunes)
		} else if sum := strings.TrimSpace(tc.Summary); sum != "" {
			a.lastErr = TrimTodoLine(sum, todoMaxErrRunes)
		}
	}
}

func collectStepSpansTraceFromSource(src TodoTimelineSource, spans []TodoToolSpan) ([]TodoSubstepMeta, []string, string, string) {
	if src == nil || len(spans) == 0 {
		return nil, nil, "", ""
	}
	msgCount := src.MessageCount()
	acc := spanTraceAcc{seenFiles: map[string]struct{}{}}
	for _, sp := range spans {
		if sp.Start.Msg < 0 || sp.Start.Msg >= msgCount {
			continue
		}
		endMsg := msgCount - 1
		if sp.End.Msg >= 0 && sp.End.Msg < msgCount {
			endMsg = sp.End.Msg
		}
		for mi := sp.Start.Msg; mi <= endMsg; mi++ {
			m := src.MessageAt(mi)
			if !m.Valid || m.Mine {
				continue
			}
			ciStart, ciEnd := 0, src.ToolCallCount(mi)
			if mi == sp.Start.Msg {
				ciStart = sp.Start.Call + 1
			}
			if sp.End.Msg >= 0 && mi == sp.End.Msg && sp.End.Call < ciEnd {
				ciEnd = sp.End.Call
			}
			if collectSpanMessageTools(src, mi, ciStart, ciEnd, sp.End.Msg < 0, &acc) {
				break
			}
			if txt := strings.TrimSpace(src.MessageSpokenText(mi)); txt != "" {
				acc.proseParts = append(acc.proseParts, txt)
			}
		}
	}
	if len(acc.all) > todoSafetyMaxSubsteps {
		acc.all = acc.all[len(acc.all)-todoSafetyMaxSubsteps:]
	}
	return acc.all, acc.fileList, compactTodoStepSummary(acc.proseParts), acc.lastErr
}

func collectSpanMessageTools(src TodoTimelineSource, mi, ciStart, ciEnd int, openSpan bool, acc *spanTraceAcc) bool {
	for ci := ciStart; ci < ciEnd; ci++ {
		tc := src.ToolCallAt(mi, ci)
		if !tc.Valid || tc.Name == "ask_user" || tc.Name == "submit_plan" {
			continue
		}
		if tc.Name == "todo_write" {
			// 开放区间遇到尚未完成的 todo_write 时，暂不把其后并发工具归入上一活跃步，避免跨步误归属。
			if openSpan && !tc.Done && !tc.IsError {
				return true
			}
			continue
		}
		acc.recordToolCall(mi, ci, tc)
	}
	return false
}

func buildSubstepFromToolSnapshot(tc TodoToolCallSnapshot, fallbackID string) (TodoSubstepMeta, bool) {
	if !tc.Valid {
		return TodoSubstepMeta{}, false
	}
	id := strings.TrimSpace(tc.ID)
	if id == "" {
		id = fallbackID
	}
	durSec := 0
	if tc.DurationMs > 0 {
		durSec = RoundTodoDurationSec(time.Duration(tc.DurationMs) * time.Millisecond)
	} else if !tc.StartedAt.IsZero() && !tc.FinishedAt.IsZero() && tc.FinishedAt.After(tc.StartedAt) {
		durSec = RoundTodoDurationSec(tc.FinishedAt.Sub(tc.StartedAt))
	}
	return BuildSubstepFromToolInput(TodoToolInputSnapshot{
		ID:           id,
		Name:         tc.Name,
		Summary:      tc.Summary,
		Description:  tc.ParsedDesc,
		Path:         tc.ParsedPath,
		StreamedPath: tc.StreamedPath,
		Command:      tc.ParsedCommand,
		BashSummary:  tc.ParsedBashSum,
		Pattern:      tc.ParsedPattern,
		Query:        tc.ParsedQuery,
		URL:          tc.ParsedURL,
		Input:        tc.ParsedEffective,
		PartialInput: tc.PartialInput,
		Done:         tc.Done,
		Failed:       tc.RealFailure,
		DurationSec:  durSec,
	})
}

func compactTodoStepSummary(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	// 优先保留该步最后两段有效 AI 交付正文，总长度上限 420 字符，避免长篇大论撑爆详情区。
	start := max(0, len(parts)-2)
	var kept []string
	for _, p := range parts[start:] {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			kept = append(kept, trimmed)
		}
	}
	joined := strings.Join(kept, "\n\n")
	runes := []rune(joined)
	if len(runes) > todoMaxSummaryRunes {
		return strings.TrimSpace(string(runes[:todoMaxSummaryRunes])) + "…"
	}
	return joined
}

func isBareStreamingToolCallSnapshot(tc TodoToolCallSnapshot) bool {
	return !tc.Done && tc.Pending && len(tc.Input) == 0 &&
		strings.TrimSpace(tc.PartialInput) == "" &&
		strings.TrimSpace(tc.StreamedPath) == "" &&
		strings.TrimSpace(tc.Summary) == ""
}

func todoSnapshotEventTime(tc TodoToolCallSnapshot, m TodoMessageSnapshot) time.Time {
	if tc.Valid {
		if ts := FirstNonZeroTime(tc.FinishedAt, tc.StartedAt); !ts.IsZero() {
			return ts
		}
	}
	if m.Valid {
		return FirstNonZeroTime(m.FinishedAt, m.StartedAt, m.CreatedAt)
	}
	return time.Time{}
}

func resolveTodoFullGoalFromSource(src TodoTimelineSource, approvedTitle string, firstTodoMsgIdx int) string {
	if t := strings.TrimSpace(approvedTitle); t != "" {
		return t
	}
	limit := src.MessageCount()
	if firstTodoMsgIdx >= 0 && firstTodoMsgIdx < limit {
		limit = firstTodoMsgIdx
	}
	for i := limit - 1; i >= 0; i-- {
		m := src.MessageAt(i)
		if m.Valid && m.Mine && !m.Steered {
			if txt := TodoFirstNonEmptyLine(m.Text); txt != "" {
				return strings.TrimSpace(txt)
			}
		}
	}
	return strings.TrimSpace(src.SessionTitle())
}

func resolveTodoModelFromSource(src TodoTimelineSource, msgModelID string) (string, string) {
	modelID := strings.TrimSpace(msgModelID)
	if modelID != "" {
		return modelID, strings.TrimSpace(src.ResolveModelName(modelID))
	}
	id, name := src.FallbackModel()
	return strings.TrimSpace(id), strings.TrimSpace(name)
}

func resolveTodoFailureSummaryFromSource(src TodoTimelineSource, toolErr string) string {
	for i := src.MessageCount() - 1; i >= 0; i-- {
		m := src.MessageAt(i)
		if m.Valid && !m.Mine {
			if m.Failed != "" && !m.Stopped {
				return TrimTodoLine(TodoFirstNonEmptyLine(m.Failed), todoMaxErrRunes)
			}
			break
		}
	}
	return toolErr
}
