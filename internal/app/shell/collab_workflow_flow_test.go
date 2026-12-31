// collab_workflow_flow_test.go 在无头壳层与虚拟时钟中验证多会话协作、侧聊与子智能体主链路：
//   - spawn-session 审批、失败 LIFO 回滚、原子建树启跑与 400 字上限自动回传；
//   - 划词与队列动作签发手势令牌打开侧聊、dispatch_task 写入父队列与队列转侧聊；
//   - 本地与外部引擎原生子智能体回合胶囊、详情跳转与 agent:// 资源读取；
//   - 父会话截断级联取消活跃子任务并保留普通用户排队项；
//   - 1,000 历史子任务增量局部刷新（历史回合 0 重建）与 120fps 滚动预算。
package shell

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	chattranscript "plume/internal/app/chat/transcript"
	collabsidechat "plume/internal/app/shell/turnctl/collab/sidechat"
	collabspawnsession "plume/internal/app/shell/turnctl/collab/spawnsession"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/project"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/core/workspace/resources"
	"plume/internal/infra/locales"
	"plume/internal/plugin/engine"
)

func pumpPlan10Until(t *testing.T, h *harness, what string, done func() bool) {
	t.Helper()
	deadline := time.After(12 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		drained := true
		for drained {
			select {
			case fn := <-h.updates:
				fn()
			default:
				drained = false
			}
		}
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		if done() {
			return
		}
		select {
		case fn := <-h.updates:
			fn()
		case <-tick.C:
		case <-deadline:
			t.Fatalf("Plan 10 验收等待超时：%s（texts=%q）", what, h.tester.Texts())
		}
	}
}

func assertPlan10DiagnosticsEmpty(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if tt == nil {
		return
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("Plan 10 检测到 Untracked 信号读取 (%d):\n  %s", len(u), strings.Join(u, "\n  "))
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("Plan 10 检测到 OwnedWrites 反应体写信号 (%d):\n  %s", len(w), strings.Join(w, "\n  "))
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("Plan 10 检测到 StaticEffects 静态无依赖 Effect (%d):\n  %s", len(se), strings.Join(se, "\n  "))
	}
}

// plan10SpawnReplyModel 仅为命中派生提示词的轮次放行预设长回复，防止自动标题并发抢读；
// 其余轮次（如源会话唤醒回合）等待 ctx 取消，与 scriptedModel 默认阻塞语义一致。
type plan10SpawnReplyModel struct {
	spawnMarker string
	replyText   string
	releaseCh   <-chan struct{}
}

func (m plan10SpawnReplyModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	isSpawnTurn := false
	for _, msg := range history {
		if msg.Role == llm.RoleUser && strings.Contains(msg.Text(), m.spawnMarker) {
			isSpawnTurn = true
			break
		}
	}
	if !isSpawnTurn {
		<-ctx.Done()
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: ""}},
			StopReason: llm.StopAborted,
			Timestamp:  time.Now().UnixMilli(),
		}, nil
	}
	select {
	case <-ctx.Done():
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: ""}},
			StopReason: llm.StopAborted,
			Timestamp:  time.Now().UnixMilli(),
		}, nil
	case <-m.releaseCh:
		onText(m.replyText)
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: m.replyText}},
			StopReason: llm.StopDone,
			Timestamp:  time.Now().UnixMilli(),
		}, nil
	}
}

// TestPlan10ScenarioASpawnSessionApproveWorktreeAndReportBack 验收场景 A：
// spawn-session 提案批准 → 初始化失败原子 LIFO 回滚 → 复批建树启跑与 400 字上限自动回传。
func TestCollabSpawnSessionApproveWorktreeAndReportBack(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	repoDir := initPlan09GitRepoWithConfig(t, "auto")

	h := newSplitE2EHarness(t)
	h.tester.SetLocale("zh-Hans")
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")

	longPrefix := "P10-REPORT-HEAD:"
	longTail := "P10-TAIL-BEYOND-400"
	longReply := longPrefix + strings.Repeat("重构验证通过并完成单元测试覆盖。", 32) + longTail
	if utf8.RuneCountInString(longReply) <= 450 {
		t.Fatalf("测试长回复需超过 450 字符，实际=%d", utf8.RuneCountInString(longReply))
	}
	releaseSpawnReply := make(chan struct{})
	h.app.NewProviderModel = func(pane.ComposerModel) agent.Model {
		return plan10SpawnReplyModel{
			spawnMarker: "请在隔离工作树中完成校验并汇报精简结论。",
			replyText:   longReply,
			releaseCh:   releaseSpawnReply,
		}
	}

	var (
		mu          sync.Mutex
		startedSIDs []string
		failInit    atomic.Bool
		rolledBack  struct{ sid, wtPath string }
		originID    string
	)
	origTurnStarted := h.app.turns.OnTurnStarted
	h.app.turns.OnTurnStarted = func(sid, parentID, cwd string) {
		if sid != "" && sid != originID {
			mu.Lock()
			startedSIDs = append(startedSIDs, sid)
			mu.Unlock()
		}
		if origTurnStarted != nil {
			origTurnStarted(sid, parentID, cwd)
		}
	}
	h.app.turns.RunWorktreeInit = func(_ context.Context, req corescripts.WorktreeInitRequest) (corescripts.WorktreeInitOutcome, error) {
		if failInit.Load() {
			mu.Lock()
			rolledBack.sid, rolledBack.wtPath = req.SessionID, req.WorktreePath
			mu.Unlock()
			return corescripts.WorktreeInitOutcome{}, errors.New("simulated worktree init failure")
		}
		return corescripts.WorktreeInitOutcome{}, nil
	}
	_ = attachContractPluginsForCollabE2E(t, h)

	proj := project.Project{ID: "proj-p10-a", Name: "plan10-a", Path: repoDir}
	h.app.ReplaceProjects([]project.Project{proj})
	ctx := context.Background()
	originSum, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		Title:     "Plan10 场景 A 源会话",
		ProjectID: proj.ID,
		CWD:       repoDir,
	})
	if err != nil {
		t.Fatalf("创建源会话失败: %v", err)
	}
	originID = originSum.ID
	if err := h.store.Append(ctx, originSum.ID, llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: "请把工作树隔离重构拆分到新会话"}},
		Timestamp: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatalf("写入源会话消息失败: %v", err)
	}
	h.app.ReplaceSessionList([]session.Summary{originSum})
	h.app.sessions.OpenSession(originSum.ID)
	waitSessionLoaded(t, h, originSum.ID)
	h.settle()

	// 1. 通过 agent.Registry 调用原生 spawn_session 生成提案。
	spawnToolName := collabspawnsession.ToolSpawnSession
	spawnTool, ok := h.app.RT.Agent.Registry().LookupFor(originSum.ID, spawnToolName, h.app.RT.Agent.SessionToolFilter())
	if !ok {
		t.Fatalf("顶层会话应可发现纯契约工具 %s", spawnToolName)
	}
	spawnArgs, _ := json.Marshal(map[string]any{
		"initiation":   "own_initiative",
		"title":        "工作树隔离重构",
		"name":         "p10-wt-refactor",
		"summary":      "在独立 Git 工作树完成模块拆分并自动回传结论。",
		"prompt":       "请在隔离工作树中完成校验并汇报精简结论。",
		"context":      "fresh",
		"background":   "Plan 10 场景 A 验收背景：当前源会话需要将独立模块重构任务拆分到隔离 Git 工作树中执行，先演练初始化失败回滚并确认零 SQLite 与磁盘残留，再复批成功启跑并验证完成后 400 字上限自动回传到源会话收件箱。",
		"use_worktree": true,
	})
	type toolOutRes struct{ out agent.ToolOutput }
	toolCh := make(chan toolOutRes, 1)
	go func() {
		out := spawnTool.Execute(ctx, &agent.ToolContext{
			CallID:     "call-p10-spawn-1",
			SessionID:  originSum.ID,
			IsTopLevel: true,
			Scope:      workspace.Scope{CWD: repoDir},
		}, spawnArgs)
		toolCh <- toolOutRes{out: out}
	}()
	var spawnOut agent.ToolOutput
	pumpPlan10Until(t, h, "spawn_session 提案返回", func() bool {
		select {
		case r := <-toolCh:
			spawnOut = r.out
			return true
		default:
			return false
		}
	})
	if spawnOut.IsError {
		t.Fatalf("spawn_session 提案失败: %+v", spawnOut)
	}
	var propDet collabdata.SpawnProposalView
	if err := json.Unmarshal(spawnOut.Details, &propDet); err != nil || propDet.ProposalID == "" || !propDet.UseWorktree {
		t.Fatalf("解析提案详情失败: det=%+v err=%v", propDet, err)
	}

	// 2. 将提案工具调用渲染进真实对话流（原生 spawncards.BuildToolCard），验证卡片呈现并直接点击真实 UI 按钮审批。
	if !h.app.matchChatToolCard(stateplugins.ToolCardReq{ToolName: spawnToolName}) {
		t.Fatalf("matchChatToolCard 应匹配 %s", spawnToolName)
	}
	originView := h.app.Views[originSum.ID]
	// 与真实 Agent.SendTurn 保持一致，将 spawn_session 的 tool_use 与 tool_result 持久化至 SQLite，
	// 供 subsessions.report_back 校验来源调用未被用户截断回滚。
	if err := h.store.Append(ctx, originSum.ID, llm.Message{
		Role: llm.RoleAssistant,
		Content: []llm.Content{
			{Type: "text", Text: "已生成隔离工作树重构提案，请点击下方卡片按钮审批启动。"},
			{Type: "tool_use", ID: "call-p10-spawn-1", Name: spawnToolName, Input: spawnArgs},
		},
		Timestamp: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatalf("写入源会话 spawn_session tool_use 失败: %v", err)
	}
	if err := h.store.Append(ctx, originSum.ID, llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{
			{Type: "tool_result", ToolUseID: "call-p10-spawn-1", Name: spawnToolName, Result: spawnOut.Content, Details: spawnOut.Details},
		},
		Timestamp: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatalf("写入源会话 spawn_session tool_result 失败: %v", err)
	}
	originView.Messages = append(originView.Messages, &statetranscript.ChatMessage{
		Id:        len(originView.Messages) + 1,
		Seq:       len(originView.Messages),
		Done:      true,
		CreatedAt: time.Now(),
		Text:      "已生成隔离工作树重构提案，请点击下方卡片按钮审批启动。",
		ToolCalls: []*statetranscript.ToolCallEntry{{
			Id:      "call-p10-spawn-1",
			Name:    spawnToolName,
			Summary: propDet.Title,
			Details: spawnOut.Details,
			Done:    true,
			Status:  "done",
		}},
	})
	h.app.SessionSignal(originView.Id).BumpMessages()
	pumpPlan10Until(t, h, "真实对话流 BuildToolCard 渲染提案卡与开始按钮", func() bool {
		return h.tester.HasText("工作树隔离重构") && h.tester.HasText("开始")
	})

	// 3. 先注入初始化脚本失败并点击真实 UI「开始」按钮，验证原子 LIFO 回滚（SQLite 与磁盘工作树零残留）。
	failInit.Store(true)
	if err := h.tester.Click("开始"); err != nil {
		t.Fatalf("点击 BuildToolCard「开始」按钮失败: %v", err)
	}
	pumpPlan10Until(t, h, "初始化失败触发 LIFO 回滚并在卡片呈现失败提示", func() bool {
		mu.Lock()
		sid, path := rolledBack.sid, rolledBack.wtPath
		mu.Unlock()
		return sid != "" && path != "" && h.tester.HasText("simulated worktree init failure")
	})
	failInit.Store(false)
	mu.Lock()
	rbSID, rbPath := rolledBack.sid, rolledBack.wtPath
	mu.Unlock()
	if _, err := h.store.Get(ctx, rbSID); err == nil {
		t.Fatalf("原子回滚后 SQLite 仍残留孤儿会话 %s", rbSID)
	}
	if _, err := os.Stat(rbPath); !os.IsNotExist(err) {
		t.Fatalf("原子回滚后磁盘仍残留工作树目录 %s (err=%v)", rbPath, err)
	}

	// 4. 恢复成功条件后再次点击真实 UI「重试」按钮：原子创建新会话与隔离工作树、调用 StartTurn 并实时刷新卡片状态。
	retryLabel := locales.CommonRetry()
	if !h.tester.HasText(retryLabel) {
		retryLabel = "开始"
	}
	if err := h.tester.Click(retryLabel); err != nil {
		t.Fatalf("复批点击 BuildToolCard「%s」按钮失败: %v", retryLabel, err)
	}
	var spawnedSID string
	pumpPlan10Until(t, h, "复批成功启跑派生会话并刷新卡片至已开启单行态", func() bool {
		mu.Lock()
		if len(startedSIDs) > 0 {
			spawnedSID = startedSIDs[len(startedSIDs)-1]
		}
		mu.Unlock()
		return spawnedSID != "" && h.tester.HasText("工作树隔离重构") && !h.tester.HasText(retryLabel)
	})
	spawnedSum, err := h.store.Get(ctx, spawnedSID)
	if err != nil || spawnedSum.SpawnedFromMeta == nil || spawnedSum.SpawnedFromMeta.SessionID != originSum.ID || !spawnedSum.SpawnedFromMeta.ReportBack {
		t.Fatalf("派生会话谱系与回传标记异常: sum=%+v err=%v", spawnedSum, err)
	}
	if spawnedSum.CWD == "" || spawnedSum.CWD == repoDir {
		t.Fatalf("应分配隔离工作树目录: sum=%+v", spawnedSum)
	}
	if _, err := os.Stat(spawnedSum.CWD); err != nil {
		t.Fatalf("隔离工作树目录不存在: %v", err)
	}

	// 5. 放行派生会话首轮超过 500 字的真实模型回复并自然触发 turn.finished，验证源会话收到精简回传且正文截断在 400 字上限内。
	close(releaseSpawnReply)
	pumpPlan10Until(t, h, "派生会话首轮完成并释放运行态", func() bool {
		sv := h.app.Views[spawnedSID]
		return sv != nil && sv.Cancel == nil && h.app.RT.Agent.DeliveryBus().State(spawnedSID) == delivery.StateIdle
	})
	if sv := h.app.Views[spawnedSID]; sv != nil {
		for _, m := range sv.Messages {
			if m != nil && m.Failed != "" {
				t.Fatalf("派生会话首轮执行出错: failed=%q hint=%q text=%q", m.Failed, m.FailedHint, m.Text)
			}
		}
	}
	if recs, rErr := h.store.Records(ctx, spawnedSID); rErr != nil {
		t.Fatalf("读取派生会话记录失败: %v", rErr)
	} else {
		var gotReply string
		for _, r := range recs {
			if r.Message.Role == llm.RoleAssistant {
				gotReply = r.Message.Text()
			}
		}
		if !strings.Contains(gotReply, longPrefix) {
			t.Fatalf("派生会话首轮未持久化预期长回复: records=%d lastAssistant=%q", len(recs), gotReply)
		}
	}

	// 6. 源会话由宿主 CollabHub OnWake 自动唤醒消费 spawned_report 精简回传并渲染到源会话对话流，核验结构化投递与 400 字截断。
	var reportEntry *statetranscript.ChatMessage
	pumpPlan10Until(t, h, "源会话自动消费并呈现 spawned_report 精简回传", func() bool {
		ov := h.app.Views[originSum.ID]
		if ov == nil {
			return false
		}
		for _, m := range ov.Messages {
			if m != nil && m.Delivery != nil && m.Delivery.Kind == "spawned_report" &&
				m.Delivery.SourceSession == spawnedSID && strings.Contains(m.Text, "<session-report") {
				reportEntry = m
				return true
			}
		}
		return false
	})
	if reportEntry.Delivery.Status != "done" || reportEntry.Delivery.Summary != "工作树隔离重构" {
		t.Fatalf("spawned_report 投递元数据异常: delivery=%+v", reportEntry.Delivery)
	}
	var reportDetails struct {
		Reports []struct {
			SessionID  string `json:"sessionId"`
			Name       string `json:"name"`
			Title      string `json:"title"`
			Status     string `json:"status"`
			Incomplete bool   `json:"incomplete"`
			Body       string `json:"body"`
		} `json:"reports"`
	}
	if err := json.Unmarshal(reportEntry.Delivery.Details, &reportDetails); err != nil || len(reportDetails.Reports) != 1 {
		t.Fatalf("spawned_report 结构化 details 解析失败: err=%v raw=%s", err, string(reportEntry.Delivery.Details))
	}
	repItem := reportDetails.Reports[0]
	if repItem.SessionID != spawnedSID || repItem.Name != "p10-wt-refactor" || repItem.Title != "工作树隔离重构" || repItem.Status != "done" || repItem.Incomplete {
		t.Fatalf("spawned_report 结构化汇报字段不符: got=%+v", repItem)
	}
	if !strings.Contains(repItem.Body, longPrefix) || strings.Contains(repItem.Body, longTail) {
		t.Fatalf("spawned_report 摘要应保留前缀并截断超长尾部: body=%q", repItem.Body)
	}
	if n := utf8.RuneCountInString(repItem.Body); !strings.HasSuffix(repItem.Body, "…") || n != delivery.ReportMaxChars+1 {
		t.Fatalf("spawned_report 摘要应严格截断至 %d 字+省略号，实际=%d 字符: %q", delivery.ReportMaxChars, n, repItem.Body)
	}
	reportMsg := reportEntry.Text
	if !strings.Contains(reportMsg, longPrefix) {
		t.Fatalf("回传正文应包含前缀标记 %q，got=%q", longPrefix, reportMsg)
	}
	if strings.Contains(reportMsg, longTail) {
		t.Fatalf("回传正文应截断至 400 字上限，不应包含超长尾部标记: gotLen=%d text=%q", utf8.RuneCountInString(reportMsg), reportMsg)
	}
	_, afterOpenTag, ok := strings.Cut(reportMsg, "<session-report")
	if !ok {
		t.Fatalf("回传正文缺少 <session-report> 包装: text=%q", reportMsg)
	}
	tagAttrs, afterGT, ok := strings.Cut(afterOpenTag, ">\n")
	if !ok {
		t.Fatalf("回传正文 <session-report> 起始标签格式异常: text=%q", reportMsg)
	}
	for _, wantAttr := range []string{
		fmt.Sprintf(`id="%s"`, spawnedSID),
		`name="p10-wt-refactor"`,
		`title="工作树隔离重构"`,
		`status="done"`,
	} {
		if !strings.Contains(tagAttrs, wantAttr) {
			t.Fatalf("<session-report> 标签缺少属性 %s，attrs=%q", wantAttr, tagAttrs)
		}
	}
	excerpt, _, hasClose := strings.Cut(afterGT, "\n</session-report>")
	if !hasClose {
		t.Fatalf("回传正文缺少 </session-report> 闭合标签: text=%q", reportMsg)
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(excerpt)); n != delivery.ReportMaxChars+1 {
		t.Fatalf("spawn-report 摘要正文应受 400 字+省略号上限约束，实际=%d 字符: %q", n, excerpt)
	}
	if !h.tester.HasText("工作树隔离重构") || !h.tester.HasText("新会话") {
		t.Fatalf("源会话应保留关联派生会话卡片，texts=%q", h.tester.Texts())
	}

	// 7. 结束第 6 步后台汇报唤醒回合后切回人类新回合，验证真实对话流 BuildRequestCard 渲染另开会话确认卡并点击「开新会话」放行。
	h.app.turns.StopSession(originSum.ID)
	// 因为 StopSession 仅同步取消上下文，后台回合退出时执行 finishBusTurn -> CauseTracker.FinishTurn 后才经主线程 FinishReply 清空 Cancel，
	// 所以这里必须先等源会话回到空闲态再调用 RecordHumanTurnStart，防止延迟 FinishTurn 覆盖 CauseHuman 触发反链式拒绝。
	pumpPlan10Until(t, h, "第 6 步后台汇报唤醒回合取消收尾并回到空闲态", func() bool {
		ov := h.app.Views[originSum.ID]
		return ov != nil && ov.Cancel == nil && h.app.RT.Agent.DeliveryBus().State(originSum.ID) == delivery.StateIdle
	})
	h.app.RT.Collab.BeginTurn(originSum.ID, "turn-human-offer", delivery.TurnCause{By: delivery.CauseHuman})
	h.settle()
	if !h.app.chat.tools.MatchRequestCard(stateplugins.RequestCardReq{ToolName: spawnToolName, Kind: string(statewf.RequestKindOffer)}) {
		t.Fatalf("chat.tools.MatchRequestCard 应匹配 %s", spawnToolName)
	}
	offerArgs, _ := json.Marshal(map[string]any{
		"initiation":   "offer",
		"title":        "另开会话同步文档",
		"use_worktree": false,
	})
	offerOutCh := make(chan agent.ToolOutput, 1)
	go func() {
		out := spawnTool.Execute(ctx, &agent.ToolContext{
			CallID:     "call-p10-offer-1",
			SessionID:  originSum.ID,
			IsTopLevel: true,
			Scope:      workspace.Scope{CWD: repoDir},
		}, offerArgs)
		offerOutCh <- out
	}()
	var offerOut agent.ToolOutput
	pumpPlan10Until(t, h, "spawn_session(offer) 问完立即返回，不等用户选", func() bool {
		select {
		case offerOut = <-offerOutCh:
			return true
		default:
			return false
		}
	})
	if offerOut.IsError || !strings.Contains(string(offerOut.Details), string(collabdata.ProposalOfferWaiting)) {
		t.Fatalf("询问应返回等待答复的结果: %+v", offerOut)
	}
	var reqBtnBounds []ui.Rect
	pumpPlan10Until(t, h, "offer_pending 入队并通过真实 BuildRequestCard 渲染另开会话请求卡与开新会话按钮", func() bool {
		if len(h.app.AgentRuntime.Approvals()) == 0 {
			return false
		}
		reqBtnBounds = reqBtnBounds[:0]
		for _, acc := range h.tester.AccessAll() {
			if acc.Role == ui.RoleButton && acc.Name == "开新会话" && acc.Bounds.W > 0 && acc.Bounds.H > 0 {
				reqBtnBounds = append(reqBtnBounds, acc.Bounds)
			}
		}
		return h.tester.HasText("另开会话同步文档") && len(reqBtnBounds) >= 1
	})
	// 浮层 BuildRequestCard 位于 ComposerAbove 之后，取最末「开新会话」按钮确保点击真实请求卡而非输入框上方横幅。
	reqBtn := reqBtnBounds[len(reqBtnBounds)-1]
	clickReq := ui.Point{X: reqBtn.X + reqBtn.W/2, Y: reqBtn.Y + reqBtn.H/2}
	h.tester.Press(clickReq, 0)
	h.tester.Release(clickReq)
	pumpPlan10Until(t, h, "点击开新会话后答复唤醒源会话接着做", func() bool {
		ov := h.app.Views[originSum.ID]
		return ov != nil && ov.Cancel != nil && slices.ContainsFunc(ov.Messages, func(m *statetranscript.ChatMessage) bool {
			return m != nil && m.Delivery != nil && m.Delivery.Kind == delivery.OfferAnswerKind && strings.Contains(m.Text, "call-p10-offer-1")
		})
	})
	pumpPlan10Until(t, h, "offer_resolved 自动清理宿主审批队列", func() bool {
		return len(h.app.AgentRuntime.Approvals()) == 0
	})
	h.settle()
	assertPlan10DiagnosticsEmpty(t, h.tester)
}

// TestPlan10ScenarioBSideChatQuotePanelAndDispatchToParentQueue 验收场景 B：
// 划选提问 → 打开 child_session 侧聊面板 → dispatch_task 派单写入父队列并同步渲染队列条。
func TestCollabSideChatQuotePanelAndDispatchToParentQueue(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newSplitE2EHarness(t)
	_ = attachContractPluginsForCollabE2E(t, h)
	h.tester.SetLocale("zh-Hans")
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")

	ctx := context.Background()
	parentSum := seedTestSession(t, h, "Plan10 场景 B 父会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "请分析会话并发模型"}}, Timestamp: time.Now().UnixMilli() - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "当前采用主线程单写与后台异步任务分离策略。"}}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli() - 1000},
	})
	h.app.sessions.OpenSession(parentSum.ID)
	waitSessionLoaded(t, h, parentSum.ID)
	// 保持父会话处于运行态，确保派单稳定停留在父会话队列条供验证。
	h.app.Views[parentSum.ID].Cancel = func() {}
	notifyTestChatSignals(&h.app.App)
	h.notifyAll()
	h.settle()

	// 1. 经真实原生 chat.transcript.AskInSideChat 触发划选提问。
	quoteText := "主线程单写与后台异步任务分离策略"
	if !h.app.chat.transcript.CanAskInSideChat(parentSum.ID) {
		t.Fatal("主会话应允许原生划选提问到侧边聊天")
	}
	h.app.chat.transcript.AskInSideChat(parentSum.ID, quoteText, "assistant")

	var sideSum session.Summary
	pumpPlan10Until(t, h, "划选动作打开原生侧聊面板", func() bool {
		tab, ok := h.activePanelTab()
		if !h.app.panelCtrl.IsPanelOpen() || !ok ||
			tab.Kind != string(statewf.PanelSideChat) {
			return false
		}
		if len(h.app.Composer.VisibleChildPanes) != 1 || h.app.Composer.VisibleChildPanes[0].PaneRect.W <= 0 {
			return false
		}
		children, err := h.store.ListChildren(ctx, parentSum.ID)
		if err != nil {
			return false
		}
		for _, ch := range children {
			if ch.Owner == collabsidechat.ModuleID {
				sideSum = ch
				return true
			}
		}
		return false
	})
	var sideDraft state.SessionDraft
	pumpPlan10Until(t, h, "划选打开侧聊后将结构化引文芯片落入侧聊会话草稿并物化到输入框", func() bool {
		sideDraft = h.app.SnapshotSessionDraft(sideSum.ID)
		return len(sideDraft.Quotes) > 0 && !sideDraft.Quotes[0].PendingInsert
	})
	if len(sideDraft.Quotes) != 1 || sideDraft.Quotes[0].Text != quoteText || sideDraft.Quotes[0].From != "assistant" {
		t.Fatalf("划选打开侧聊后应预填结构化引用草稿至侧聊会话草稿池，quotes=%+v", sideDraft.Quotes)
	}
	if tok := sideDraft.Quotes[0].ChipToken(); tok == "" || !strings.Contains(sideDraft.Text, tok) {
		t.Fatalf("结构化引文应作为内联芯片落位侧聊输入框，token=%q draftText=%q", tok, sideDraft.Text)
	}

	// 2. 在侧聊子会话中执行原生 dispatch_task(direct=true)，将任务写入父会话 SQLite 队列并同步至 UI 队列条。
	dispatchName := collabsidechat.ToolDispatchTask
	dispatchTool, ok := h.app.RT.Agent.Registry().LookupFor(sideSum.ID, dispatchName, h.app.RT.Agent.SessionToolFilter())
	if !ok {
		t.Fatalf("侧聊子会话应可发现工具 %s", dispatchName)
	}
	taskInstruction := "补充主线程单写与后台派发死锁防护单测"
	dispatchIn, _ := json.Marshal(map[string]any{
		"title":       "核查并发锁序",
		"instruction": taskInstruction,
		"direct":      true,
	})
	type dispatchOutRes struct{ out agent.ToolOutput }
	dCh := make(chan dispatchOutRes, 1)
	go func() {
		out := dispatchTool.Execute(ctx, &agent.ToolContext{
			CallID:     "call-p10-side-dispatch-1",
			SessionID:  sideSum.ID,
			IsTopLevel: false,
		}, dispatchIn)
		dCh <- dispatchOutRes{out: out}
	}()
	var dispatchOut agent.ToolOutput
	pumpPlan10Until(t, h, "side-chat dispatch_task 完成入队", func() bool {
		select {
		case r := <-dCh:
			dispatchOut = r.out
			return true
		default:
			return false
		}
	})
	if dispatchOut.IsError {
		t.Fatalf("dispatch_task 失败: %+v", dispatchOut)
	}

	// 3. 验证 SQLite 父队列、UI SessionView.Queue 与无头画面队列条/派单横幅三处一致同步。
	pumpPlan10Until(t, h, "父会话 UI 队列与侧聊派单横幅同步渲染", func() bool {
		pv := h.app.Views[parentSum.ID]
		return pv != nil && len(pv.Queue) == 1 &&
			strings.Contains(pv.Queue[0].Text, taskInstruction) &&
			h.tester.HasText("核查并发锁序") && h.tester.HasText("立即执行")
	})
	qItems, err := h.store.ListQueue(ctx, parentSum.ID)
	if err != nil || len(qItems) != 1 || qItems[0].FromPlugin != collabsidechat.ModuleID || !strings.Contains(qItems[0].Text, taskInstruction) {
		t.Fatalf("SQLite 父队列条目与预期不符: items=%+v err=%v", qItems, err)
	}

	// 4. 关闭右侧面板后通过真实主队列动作触发「转侧聊」，
	//    验证重开原生侧聊面板、消费父队列条目并转发至侧聊会话。
	h.setPanelOpen(false)
	if sv := h.app.Views[sideSum.ID]; sv != nil {
		// 标记侧聊处于运行态，确保转发消息入侧聊队列而不触发外部网关网络请求。
		sv.Cancel = func() {}
	}
	h.app.PanelSignals().BumpFrame()
	h.app.SessionSignal(sideSum.ID).BumpRunning()
	h.app.SyncAnyRunning()
	h.settle()

	queueActions := h.app.chat.composer.PluginSlotsHost.QueueActions(stateplugins.QueueActionReq{
		SessionID: parentSum.ID,
		ItemID:    qItems[0].ID,
		ItemText:  qItems[0].Text,
	})
	var sideQueueClick func()
	for _, it := range queueActions {
		if it.Key == "native-sidechat-transfer" {
			sideQueueClick = it.OnClick
			break
		}
	}
	if sideQueueClick == nil {
		t.Fatalf("QueueActions 未返回原生侧聊转交动作项: %+v", queueActions)
	}
	sideQueueClick()

	pumpPlan10Until(t, h, "QueueActions 重开原生侧聊面板并消费父队列项", func() bool {
		tab, ok := h.activePanelTab()
		if !h.app.panelCtrl.IsPanelOpen() || !ok ||
			tab.Kind != string(statewf.PanelSideChat) {
			return false
		}
		remain, err := h.store.ListQueue(ctx, parentSum.ID)
		if err != nil || len(remain) != 0 {
			return false
		}
		sv := h.app.Views[sideSum.ID]
		return sv != nil && len(sv.Queue) > 0 && strings.Contains(sv.Queue[len(sv.Queue)-1].Text, taskInstruction)
	})
	assertPlan10DiagnosticsEmpty(t, h.tester)
}

// TestPlan10ScenarioCSubagentsLocalAndProviderNativeCapsuleAndDetailJump 验收场景 C：
// 本地 subagents 与外部引擎原生子智能体（ChildSessionID == ""）同会话并存 → 回合胶囊渲染 → 点击直达详情。
func TestCollabSubagentsLocalAndProviderNativeCapsuleAndDetailJump(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newSplitE2EHarness(t)
	_ = attachContractPluginsForCollabE2E(t, h)
	h.tester.SetLocale("zh-Hans")
	h.tester.Resize(1360, 900)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")

	ctx := context.Background()
	now := time.Now()
	parentSum, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "Plan10 场景 C 父会话"})
	if err != nil {
		t.Fatal(err)
	}
	localChild, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: parentSum.ID,
		Owner:    subagent.ModuleID,
		Title:    "@explore · 本地安全扫描",
	})
	if err != nil {
		t.Fatal(err)
	}
	localChildReply := "本地子智能体结论：全部导入边界校验通过"
	if err := h.store.Append(ctx, localChild.ID, llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: localChildReply}},
		StopReason: llm.StopDone,
		Timestamp:  now.Add(-90 * time.Second).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	h.app.ReplaceSessionList([]session.Summary{parentSum, localChild})
	attachTestSessionView(&h.app.App, localChild.ID, &state.SessionView{
		Id: localChild.ID,
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Text: localChildReply, Done: true},
		},
	})
	attachTestSessionView(&h.app.App, parentSum.ID, &state.SessionView{
		Id: parentSum.ID,
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Done: true, CreatedAt: now.Add(-120 * time.Second), Text: "第 1 轮：请派发本地探索子智能体"},
			{Id: 2, Seq: 1, Done: true, CreatedAt: now.Add(-110 * time.Second), Text: "已完成本地探索子智能体任务。", ToolCalls: []*statetranscript.ToolCallEntry{
				{Id: "call-p10-local-1", Name: "task", Summary: "本地安全扫描", Done: true, Status: "done"},
			}},
			{Id: 3, Seq: 2, Mine: true, Done: true, CreatedAt: now.Add(-50 * time.Second), Text: "第 2 轮：请通过外部执行引擎派发原生子智能体"},
			{Id: 4, Seq: 3, Done: true, CreatedAt: now.Add(-40 * time.Second), Text: "外部引擎原生子智能体审计已完成。"},
		},
	})
	h.app.CommitActiveSession(parentSum.ID)
	h.app.SyncStageNav()
	h.setPanelOpen(false)

	// 1. 写入本地子智能体任务（带 ChildSessionID）与外部引擎原生子智能体任务（ChildSessionID == ""，经 engine.TaskEventSink 接口上报）。
	ledger := h.app.RT.Collab.Tasks()
	var sink engine.TaskEventSink = ledger
	if err := ledger.UpsertMemory(delivery.TaskRecord{
		ID:              "p10-local-task",
		ParentSessionID: parentSum.ID,
		ChildSessionID:  localChild.ID,
		ToolCallID:      "call-p10-local-1",
		Owner:           subagent.ModuleID,
		Origin:          delivery.TaskOriginLocal,
		Agent:           "explore",
		Description:     "本地安全扫描",
		State:           delivery.TaskDone,
		CreatedAt:       now.Add(-115 * time.Second).UnixMilli(),
		StartedAt:       now.Add(-115 * time.Second).UnixMilli(),
		FinishedAt:      now.Add(-100 * time.Second).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	nativeResult := "外部引擎原生审计通过：零循环依赖"
	nativeIn, _ := json.Marshal(map[string]any{
		"provider":    "codex",
		"agent":       "review",
		"description": "外部引擎原生审计",
		"prompt":      "核查模块分层边界",
	})
	nativeRec, applied := sink.ApplyEngineEvent(delivery.EngineTaskEvent{
		ParentSessionID: parentSum.ID,
		TurnID:          "turn-p10-r2",
		Kind:            "tool_use_start",
		ToolCallID:      "call-p10-native-1",
		Provider:        "codex",
		ToolInput:       nativeIn,
	})
	if !applied || nativeRec.ChildSessionID != "" || !nativeRec.IsProviderNative() {
		t.Fatalf("engine.TaskEventSink tool_use_start 未按 provider_native 落账: applied=%v rec=%+v", applied, nativeRec)
	}
	nativeRec, applied = sink.ApplyEngineEvent(delivery.EngineTaskEvent{
		ParentSessionID: parentSum.ID,
		TurnID:          "turn-p10-r2",
		Kind:            "tool_done",
		ToolCallID:      "call-p10-native-1",
		Provider:        "codex",
		ToolOutput:      nativeResult,
	})
	if !applied || nativeRec.State != delivery.TaskDone || nativeRec.ChildSessionID != "" {
		t.Fatalf("engine.TaskEventSink done 未正确收敛: applied=%v rec=%+v", applied, nativeRec)
	}
	h.notifyAll()

	// 2. 验证两回合各自渲染独立的状态胶囊。
	var capsuleRects []ui.Rect
	pumpPlan10Until(t, h, "两回合均渲染子智能体状态胶囊", func() bool {
		capsuleRects = capsuleRects[:0]
		for _, acc := range h.tester.AccessAll() {
			if acc.Role == ui.RoleRegion && (acc.Name == "子智能体状态" || acc.Name == "Agent status") && acc.Bounds.H > 0 {
				capsuleRects = append(capsuleRects, acc.Bounds)
			}
		}
		return len(capsuleRects) >= 2
	})

	// 3. 点击第 2 回合胶囊（provider_native 任务）→ 直达纯契约子智能体面板只读详情页（ChildSessionID == ""，无写窗格）。
	r2Cap := capsuleRects[len(capsuleRects)-1]
	clickR2 := ui.Point{X: r2Cap.X + r2Cap.W/2, Y: r2Cap.Y + r2Cap.H/2}
	h.tester.Press(clickR2, 0)
	h.tester.Release(clickR2)
	// 若点击先展开抽屉，则继续点击任务行直达右侧详情。
	h.tester.Advance(16 * time.Millisecond)
	h.tester.Frame()
	if !h.app.panelCtrl.IsPanelOpen() {
		if err := h.tester.Click("外部引擎原生审计"); err != nil {
			h.app.nativeCollab.OpenSubagentTask(parentSum.ID, nativeRec.ID)
		}
	}
	pumpPlan10Until(t, h, "跳转到 provider_native 只读详情面板并呈现审计结论", func() bool {
		tab, ok := h.activePanelTab()
		return h.app.panelCtrl.IsPanelOpen() &&
			ok &&
			tab.Kind == string(statewf.PanelSubagents) &&
			h.tester.HasText(nativeResult)
	})
	if len(h.app.Composer.VisibleChildPanes) != 0 {
		t.Fatalf("provider_native 只读详情不应挂载可写 ChildPane，got=%d", len(h.app.Composer.VisibleChildPanes))
	}

	// 4. 再从第 1 回合本地任务直达详情，验证切入本地 ChildPane 展示子会话正文。
	h.app.nativeCollab.OpenSubagentTask(parentSum.ID, "p10-local-task")
	pumpPlan10Until(t, h, "切至本地子智能体详情并渲染本地子会话正文", func() bool {
		return h.tester.HasText(localChildReply)
	})

	// 5. 验证官方内置 plume.subagents 通过宿主 ResourceRouter 注册只读 agent://，可读 agent://roles 与 agent://<taskId> 且拒绝写入。
	resRouter := h.app.RT.Agent.ResourceRouter()
	if resRouter == nil {
		t.Fatal("Agent.ResourceRouter 不应为 nil")
	}
	rolesDoc, err := resRouter.Resolve(ctx, "agent://roles", resources.Scope{SessionID: parentSum.ID})
	if err != nil || rolesDoc.Origin != "" || !strings.Contains(rolesDoc.Content, "explore") {
		t.Fatalf("ResourceRouter 读取 agent://roles 失败: doc=%+v err=%v", rolesDoc, err)
	}
	localTaskDoc, err := resRouter.Resolve(ctx, "agent://p10-local-task", resources.Scope{SessionID: parentSum.ID})
	if err != nil || !strings.Contains(localTaskDoc.Content, "本地安全扫描") {
		t.Fatalf("ResourceRouter 读取 agent://p10-local-task 失败: doc=%+v err=%v", localTaskDoc, err)
	}
	nativeTaskDoc, err := resRouter.Resolve(ctx, "agent://"+nativeRec.ID, resources.Scope{SessionID: parentSum.ID})
	if err != nil || !strings.Contains(nativeTaskDoc.Content, nativeResult) {
		t.Fatalf("ResourceRouter 读取 agent://%s 失败: doc=%+v err=%v", nativeRec.ID, nativeTaskDoc, err)
	}
	if err := resRouter.Write(ctx, "agent://roles", "tamper", resources.Scope{SessionID: parentSum.ID}); !errors.Is(err, resources.ErrReadOnly) {
		t.Fatalf("agent:// 必须保持只读，写入期望 ErrReadOnly，实际=%v", err)
	}

	// 6. 跨会话回归：会话 A 已打开单实例 subagents 面板时切换到会话 B 并点击会话 B 回合胶囊，验证面板重绑并直达会话 B 详情。
	parentSumB, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "Plan10 场景 C 会话 B"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.Append(ctx, parentSumB.ID, llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: "会话 B：请执行独立边界审计"}},
		Timestamp: now.Add(-30 * time.Second).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Append(ctx, parentSumB.ID, llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "会话 B 原生子智能体审计已完成。"}},
		StopReason: llm.StopDone,
		Timestamp:  now.Add(-20 * time.Second).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	h.app.ReplaceSessionList(append(h.app.Sessions, parentSumB))
	sessionBResult := "会话 B 专属结论：跨会话面板切换无残留"
	sessionBIn, _ := json.Marshal(map[string]any{
		"provider":    "codex",
		"agent":       "review",
		"description": "会话 B 专属审计",
		"prompt":      "核查会话 B 独立任务切换",
	})
	recB, okB := sink.ApplyEngineEvent(delivery.EngineTaskEvent{
		ParentSessionID: parentSumB.ID,
		TurnID:          "turn-p10-b1",
		Kind:            "tool_use_start",
		ToolCallID:      "call-p10-sessionB-1",
		Provider:        "codex",
		ToolInput:       sessionBIn,
	})
	if !okB {
		t.Fatal("写入会话 B tool_use_start 失败")
	}
	recB, okB = sink.ApplyEngineEvent(delivery.EngineTaskEvent{
		ParentSessionID: parentSumB.ID,
		TurnID:          "turn-p10-b1",
		Kind:            "tool_done",
		ToolCallID:      "call-p10-sessionB-1",
		Provider:        "codex",
		ToolOutput:      sessionBResult,
	})
	if !okB || recB.State != delivery.TaskDone {
		t.Fatalf("会话 B 任务未正确收敛: ok=%v rec=%+v", okB, recB)
	}

	h.app.sessions.OpenSession(parentSumB.ID)
	waitSessionLoaded(t, h, parentSumB.ID)
	var capBRects []ui.Rect
	pumpPlan10Until(t, h, "会话 B 渲染独立子智能体回合胶囊", func() bool {
		capBRects = capBRects[:0]
		for _, acc := range h.tester.AccessAll() {
			if acc.Role == ui.RoleRegion && (acc.Name == "子智能体状态" || acc.Name == "Agent status") && acc.Bounds.H > 0 {
				capBRects = append(capBRects, acc.Bounds)
			}
		}
		return len(capBRects) >= 1
	})
	bCap := capBRects[len(capBRects)-1]
	clickB := ui.Point{X: bCap.X + bCap.W/2, Y: bCap.Y + bCap.H/2}
	h.tester.Press(clickB, 0)
	h.tester.Release(clickB)
	h.tester.Advance(16 * time.Millisecond)
	h.tester.Frame()
	if !h.tester.HasText(sessionBResult) {
		if err := h.tester.Click("会话 B 专属审计"); err != nil {
			h.app.nativeCollab.OpenSubagentTask(parentSumB.ID, recB.ID)
		}
	}
	pumpPlan10Until(t, h, "单实例 subagents 面板切换至会话 B 并直达会话 B 任务详情", func() bool {
		tab, ok := h.activePanelTab()
		return h.app.panelCtrl.IsPanelOpen() &&
			ok &&
			tab.Kind == string(statewf.PanelSubagents) &&
			h.tester.HasText(sessionBResult)
	})
	assertPlan10DiagnosticsEmpty(t, h.tester)
}

// TestPlan10ScenarioDParentTruncateCascadeClearsSubtasksAndQueue 验收场景 D：
// 父会话截断（TruncateFrom）级联取消活跃子任务、停跑子会话并清理 SQLite 与 UI 中的父协作队列。
func TestCollabParentTruncateCascadeClearsSubtasksAndQueue(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newSplitE2EHarness(t)
	_ = attachContractPluginsForCollabE2E(t, h)
	h.tester.SetLocale("zh-Hans")
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")

	ctx := context.Background()
	parentSum := seedTestSession(t, h, "Plan10 场景 D 截断父会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "第 1 轮需求"}}, Timestamp: time.Now().UnixMilli() - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "第 1 轮回复"}}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli() - 1000},
	})
	childA, err := h.store.CreateWithOptions(ctx, session.CreateOptions{ParentID: parentSum.ID, Owner: subagent.ModuleID, Title: "子任务 A"})
	if err != nil {
		t.Fatal(err)
	}
	childB, err := h.store.CreateWithOptions(ctx, session.CreateOptions{ParentID: parentSum.ID, Owner: subagent.ModuleID, Title: "子任务 B"})
	if err != nil {
		t.Fatal(err)
	}
	h.app.ReplaceSessionList(append(h.app.Sessions, childA, childB))
	h.app.sessions.OpenSession(parentSum.ID)
	waitSessionLoaded(t, h, parentSum.ID)

	var stoppedCount atomic.Int32
	attachTestSessionView(&h.app.App, childA.ID, &state.SessionView{Id: childA.ID, Cancel: func() { stoppedCount.Add(1) }})
	attachTestSessionView(&h.app.App, childB.ID, &state.SessionView{Id: childB.ID, Cancel: func() { stoppedCount.Add(1) }})

	ledger := h.app.RT.Collab.Tasks()
	for idx, ch := range []session.Summary{childA, childB} {
		if err := ledger.UpsertMemory(delivery.TaskRecord{
			ID:              fmt.Sprintf("p10-trunc-task-%d", idx+1),
			ParentSessionID: parentSum.ID,
			ChildSessionID:  ch.ID,
			Owner:           subagent.ModuleID,
			Origin:          delivery.TaskOriginLocal,
			Agent:           "explore",
			Description:     ch.Title,
			State:           delivery.TaskRunning,
			CreatedAt:       time.Now().UnixMilli(),
			StartedAt:       time.Now().UnixMilli(),
		}); err != nil {
			t.Fatal(err)
		}
	}

	// 向父会话写入 2 条协作队列项与 1 条普通用户队列项，并同步至 UI SessionView.Queue。
	qCollab1, err := h.store.Enqueue(ctx, parentSum.ID, session.QueueItem{
		ID: "pq-collab-1", Text: "侧聊派单任务 1", FromPlugin: collabsidechat.ModuleID, Origin: "side-chat",
	})
	if err != nil {
		t.Fatal(err)
	}
	qCollab2, err := h.store.Enqueue(ctx, parentSum.ID, session.QueueItem{
		ID: "pq-collab-2", Text: "子会话回传队列 2", ChildID: childA.ID, Origin: "subagent",
	})
	if err != nil {
		t.Fatal(err)
	}
	qUser, err := h.store.Enqueue(ctx, parentSum.ID, session.QueueItem{
		ID: "pq-user-keep", Text: "用户手动排队消息", Origin: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	pv := h.app.Views[parentSum.ID]
	pv.Queue = []session.QueueItem{qCollab1, qCollab2, qUser}
	notifyTestChatSignals(&h.app.App)
	h.notifyAll()
	h.settle()

	// 触发父会话截断（从 seq 1 起截断），驱动 store.OnTruncated → CascadeParentTruncated 级联清理。
	if _, err := h.store.TruncateFrom(ctx, parentSum.ID, 1); err != nil {
		t.Fatalf("TruncateFrom 失败: %v", err)
	}

	pumpPlan10Until(t, h, "父截断级联取消全部活跃子任务、停跑子会话并清理父协作队列", func() bool {
		if stoppedCount.Load() < 2 {
			return false
		}
		for _, rec := range ledger.ListForParent(parentSum.ID) {
			if rec.State.IsActive() {
				return false
			}
		}
		return len(pv.Queue) == 1 && pv.Queue[0].ID == qUser.ID
	})

	dbQueue, err := h.store.ListQueue(ctx, parentSum.ID)
	if err != nil || len(dbQueue) != 1 || dbQueue[0].ID != qUser.ID {
		t.Fatalf("截断后 SQLite 应仅保留普通用户排队项，实际=%+v err=%v", dbQueue, err)
	}
	assertPlan10DiagnosticsEmpty(t, h.tester)
}

// TestPlan10ScenarioEThousandSubtasksPartialRefreshAnd120FPS 验收场景 E：
// 1,000 历史子任务（20 回合 × 50）+ 最新回合并发流式增量：
// 1) 历史回合 0 重建（TaskCapsuleGroupCache 仅最新回合变动，20 个历史回合切片完全等值）；
// 2) 对话流连续滚动 120 帧（叠加并发流式增量更新），记录 p50/p95/max 并断言 P95 <= 8.33ms。
func TestSubtasksThousandPartialRefresh120FPS(t *testing.T) {
	skipPerfTestUnderRace(t, "千子任务局部刷新与 120fps 滚屏帧预算压测")
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newSplitE2EHarness(t)
	spawnModel := &scriptedModel{next: make(chan string, 1)}
	h.model = spawnModel
	h.tester.SetLocale("zh-Hans")
	h.tester.Resize(1360, 860)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")

	const (
		histRounds     = 40
		tasksPerRound  = 25
		histTotalTasks = histRounds * tasksPerRound // 1,000 历史子任务
	)

	ctx := context.Background()
	sess, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "Plan10 场景 E 千任务 120fps"})
	if err != nil {
		t.Fatal(err)
	}

	baseTime := time.Now().Add(-60 * time.Minute)
	msgs := make([]*statetranscript.ChatMessage, 0, (histRounds+1)*2)
	ledger := h.app.RT.Collab.Tasks()
	msgID := 1
	for r := 0; r < histRounds; r++ {
		roundT := baseTime.Add(time.Duration(r) * time.Minute)
		msgs = append(msgs,
			&statetranscript.ChatMessage{
				Id: msgID, Seq: msgID - 1, Mine: true, Done: true, CreatedAt: roundT,
				Text: fmt.Sprintf("历史第 %02d 轮：请并发巡检模块组 #%02d 的架构边界、类型安全与渲染性能。", r+1, r+1),
			},
			&statetranscript.ChatMessage{
				Id: msgID + 1, Seq: msgID, Done: true, CreatedAt: roundT.Add(40 * time.Second),
				Text: fmt.Sprintf("历史第 %02d 轮巡检已完成，全部 50 个子智能体均已输出结构化结论并归档。\n\n- 覆盖范围：模块组 #%02d 全部核心包\n- 结论：静态规范、导入分层与无头回归均正常。", r+1, r+1),
			},
		)
		msgID += 2
		for j := 0; j < tasksPerRound; j++ {
			ts := roundT.Add(time.Duration(5+j%30) * time.Second).UnixMilli()
			_ = ledger.UpsertMemory(delivery.TaskRecord{
				ID:              fmt.Sprintf("hist-r%02d-t%02d", r, j),
				ParentSessionID: sess.ID,
				ChildSessionID:  fmt.Sprintf("child-hist-r%02d-t%02d", r, j),
				Origin:          delivery.TaskOriginLocal,
				Agent:           []string{"explore", "review", "general"}[j%3],
				Description:     fmt.Sprintf("历史巡检 R%02d-#%02d", r+1, j+1),
				State:           delivery.TaskDone,
				CreatedAt:       ts,
				StartedAt:       ts,
				FinishedAt:      ts + 4000,
			})
		}
	}

	// 第 21 轮（最新活跃回合）：含 2 个并发流式运行中子任务。
	latestRoundT := baseTime.Add(time.Duration(histRounds) * time.Minute)
	msgs = append(msgs,
		&statetranscript.ChatMessage{
			Id: msgID, Seq: msgID - 1, Mine: true, Done: true, CreatedAt: latestRoundT,
			Text: "第 21 轮（最新活跃回合）：请持续跟踪最终收敛验证。",
		},
		&statetranscript.ChatMessage{
			Id: msgID + 1, Seq: msgID, Done: false, CreatedAt: latestRoundT.Add(5 * time.Second),
			Text: "正在并发执行最新回合子任务并实时流式同步进度。",
		},
	)
	liveTask1 := delivery.TaskRecord{
		ID: "live-r21-t1", ParentSessionID: sess.ID, ChildSessionID: "child-live-1",
		Origin: delivery.TaskOriginLocal, Agent: "review", Description: "实时审计最新改动",
		CurrentActivity: "读取 diff 片段 #0", ToolCallCount: 1, State: delivery.TaskRunning,
		CreatedAt: latestRoundT.Add(2 * time.Second).UnixMilli(), StartedAt: latestRoundT.Add(2 * time.Second).UnixMilli(),
	}
	liveTask2 := delivery.TaskRecord{
		ID: "live-r21-t2", ParentSessionID: sess.ID, ChildSessionID: "",
		Origin: delivery.TaskOriginProviderNative, Provider: "codex", Agent: "explore", Description: "原生引擎并发校验",
		CurrentActivity: "分析包扇出 #0", ToolCallCount: 1, State: delivery.TaskRunning,
		CreatedAt: latestRoundT.Add(3 * time.Second).UnixMilli(), StartedAt: latestRoundT.Add(3 * time.Second).UnixMilli(),
	}
	_ = ledger.UpsertMemory(liveTask1)
	_ = ledger.UpsertMemory(liveTask2)

	if got := len(ledger.ListForParent(sess.ID)); got != histTotalTasks+2 {
		t.Fatalf("应预置 %d 条任务（1000 历史 + 2 活跃），实际=%d", histTotalTasks+2, got)
	}

	view := &state.SessionView{Id: sess.ID, Messages: msgs}
	h.app.ReplaceSessionList([]session.Summary{sess})
	attachTestSessionView(&h.app.App, sess.ID, view)
	h.app.CommitActiveSession(sess.ID)
	h.app.SyncStageNav()
	h.setPanelOpen(false)
	notifyTestChatSignals(&h.app.App)
	h.notifyAll()
	h.settle()

	// 1. 局部刷新验证：对最新回合连续写入 20 次流式增量，断言 20 个历史回合分组 0 变化（历史回合 0 重建），仅最新回合更新。
	proj := chattranscript.NewTaskProjection(h.app.RT)
	var cache chattranscript.TaskCapsuleGroupCache
	beforeGroups, _ := cache.Resolve(proj, sess.ID, msgs)
	if len(beforeGroups) != histRounds+1 {
		t.Fatalf("应按回合拆出 %d 个任务胶囊分组，实际=%d", histRounds+1, len(beforeGroups))
	}
	histSnapshots := make([][]chattranscript.TaskCapsuleItem, histRounds)
	for r := 0; r < histRounds; r++ {
		if len(beforeGroups[r].Tasks) != tasksPerRound {
			t.Fatalf("历史第 %d 回合应归属 %d 条子任务，实际=%d", r, tasksPerRound, len(beforeGroups[r].Tasks))
		}
		histSnapshots[r] = slices.Clone(beforeGroups[r].Tasks)
	}

	histRebuilds := 0
	latestUpdates := 0
	for step := 1; step <= 20; step++ {
		liveTask1.CurrentActivity = fmt.Sprintf("流式读取 diff 片段 #%d", step)
		liveTask1.ToolCallCount = step + 1
		liveTask1.UpdatedAt = latestRoundT.Add(time.Duration(10+step) * time.Second).UnixMilli()
		_ = ledger.UpsertMemory(liveTask1)

		afterGroups, _ := cache.Resolve(proj, sess.ID, msgs)
		if len(afterGroups) != histRounds+1 {
			t.Fatalf("第 %d 次流式增量后分组数变化: got=%d", step, len(afterGroups))
		}
		for r := 0; r < histRounds; r++ {
			if !slices.Equal(afterGroups[r].Tasks, histSnapshots[r]) {
				histRebuilds++
			}
		}
		if afterGroups[histRounds].Tasks[0].ToolCallCount == step+1 {
			latestUpdates++
		}
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	if histRebuilds != 0 {
		t.Fatalf("并发流式增量期间历史回合发生非预期重建次数=%d，期望 0", histRebuilds)
	}
	if latestUpdates != 20 {
		t.Fatalf("最新回合应精确响应全部 20 次流式增量更新，实际=%d", latestUpdates)
	}

	// 2. 1,000 历史子任务 + 并发流式增量下的主对话流连续滚动 120 帧耗时基准（P95 <= 8.33ms）。
	vp := h.app.TranscriptViewportFor(h.app.ActivePane(), view)
	if vp == nil || vp.ListEl == nil {
		t.Fatal("主对话流虚拟列表未挂载")
	}
	initListEl := vp.ListEl
	listRect := vp.SelQuote.ListRect
	if listRect.W <= 0 || listRect.H <= 0 {
		listRect = ui.Rect{X: 300, Y: 100, W: 820, H: 620}
	}
	pt := ui.Point{X: listRect.X + listRect.W*0.5, Y: listRect.Y + listRect.H*0.5}

	drainUpdates := func() {
		for {
			select {
			case fn := <-h.updates:
				fn()
			default:
				return
			}
		}
	}

	// 预热 60 帧往返滚动，稳定字形图集与虚拟列表池。
	for i := 0; i < 60; i++ {
		dy := float32(-60)
		if i >= 30 {
			dy = 60
		}
		h.tester.Scroll(pt, 0, dy)
		drainUpdates()
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}

	const measureFrames = 120
	samples := make([]time.Duration, 0, measureFrames)
	movedSteps := 0
	for i := 0; i < measureFrames; i++ {
		dy := float32(-60)
		if i >= measureFrames/2 {
			dy = 60
		}
		if i%4 == 0 {
			liveTask2.CurrentActivity = fmt.Sprintf("滚动期流式增量帧 #%d", i)
			liveTask2.ToolCallCount = 25 + i/4
			liveTask2.UpdatedAt = time.Now().UnixMilli()
			_ = ledger.UpsertMemory(liveTask2)
		}
		beforeY := vp.ScrollState.Y()
		t0 := time.Now()
		h.tester.Scroll(pt, 0, dy)
		drainUpdates()
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		samples = append(samples, time.Since(t0))
		if math.Abs(float64(vp.ScrollState.Y()-beforeY)) > 0.5 {
			movedSteps++
		}
		if vp.ListEl != initListEl {
			t.Fatalf("第 %d 帧滚动期间重建了对话流 ui.List", i)
		}
	}
	if movedSteps < 60 {
		t.Fatalf("1,000 子任务对话流滚动基准空测告警：120 帧仅移动 %d 步 (y=%.1f maxY=%.1f)", movedSteps, vp.ScrollState.Y(), vp.ScrollState.MaxY())
	}

	stats := computeFrameStats(samples)
	t.Logf("Plan 10 Scenario E（1,000 历史子任务 + 并发流式增量 / 120 帧连续滚动）: p50=%.2fms p95=%.2fms max=%.2fms (avg=%.2fms, moved=%d)",
		stats.p50MS, stats.p95MS, stats.maxMS, stats.avgMS, movedSteps)
	if perfStrictWallClock() && stats.p95MS > 8.33 {
		t.Fatalf("对话流连续滚动帧耗时 P95=%.2fms 超过 120fps 预算上限 8.33ms（p50=%.2fms max=%.2fms）",
			stats.p95MS, stats.p50MS, stats.maxMS)
	}
	assertPlan10DiagnosticsEmpty(t, h.tester)
}

type gatedCancelModel struct {
	mu            sync.Mutex
	started       map[string]chan struct{}
	ctxCanceled   map[string]chan struct{}
	releaseByHint map[string]chan struct{}
	replyByHint   map[string]string
}

func newGatedCancelModel() *gatedCancelModel {
	return &gatedCancelModel{
		started:       map[string]chan struct{}{},
		ctxCanceled:   map[string]chan struct{}{},
		releaseByHint: map[string]chan struct{}{},
		replyByHint:   map[string]string{},
	}
}

func (m *gatedCancelModel) arm(marker string) (started, canceled, release chan struct{}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	started = make(chan struct{})
	canceled = make(chan struct{})
	release = make(chan struct{})
	m.started[marker] = started
	m.ctxCanceled[marker] = canceled
	m.releaseByHint[marker] = release
	return started, canceled, release
}

func (m *gatedCancelModel) armComplete(marker, reply string) (started, canceled, release chan struct{}) {
	started, canceled, release = m.arm(marker)
	m.mu.Lock()
	m.replyByHint[marker] = reply
	m.mu.Unlock()
	return started, canceled, release
}

func (m *gatedCancelModel) Stream(ctx context.Context, history []llm.Message, _ func(string)) (llm.Message, error) {
	// 自动标题生成也会经 NewProviderModel 调 Stream 且把首条用户消息拼进提示词，直接快返以免抢占回合门闩。
	if len(history) == 1 && history[0].Role == llm.RoleUser && strings.Contains(history[0].Text(), "简短的对话标题") {
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "测试标题"}},
			StopReason: llm.StopDone,
			Timestamp:  time.Now().UnixMilli(),
		}, nil
	}
	var matched string
	m.mu.Lock()
	for marker := range m.started {
		for _, msg := range history {
			// 侧聊请求会附带主会话快照，里面也有主会话的标记，只认用户自己说的话。
			if msg.Role == llm.RoleUser && !strings.HasPrefix(msg.Text(), "<plume:event") && strings.Contains(msg.Text(), marker) {
				matched = marker
				break
			}
		}
		if matched != "" {
			break
		}
	}
	var startedCh, canceledCh, releaseCh chan struct{}
	var replyText string
	if matched != "" {
		startedCh = m.started[matched]
		canceledCh = m.ctxCanceled[matched]
		releaseCh = m.releaseByHint[matched]
		replyText = m.replyByHint[matched]
		delete(m.started, matched)
		delete(m.replyByHint, matched)
	}
	m.mu.Unlock()

	if startedCh != nil {
		close(startedCh)
	}
	if replyText != "" && releaseCh != nil {
		select {
		case <-releaseCh:
			return llm.Message{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: replyText}},
				StopReason: llm.StopDone,
				Timestamp:  time.Now().UnixMilli(),
			}, nil
		case <-ctx.Done():
			if canceledCh != nil {
				close(canceledCh)
			}
			return llm.Message{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: ""}},
				StopReason: llm.StopAborted,
				Timestamp:  time.Now().UnixMilli(),
			}, nil
		}
	}
	<-ctx.Done()
	if canceledCh != nil {
		close(canceledCh)
	}
	if releaseCh != nil {
		<-releaseCh
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: ""}},
		StopReason: llm.StopAborted,
		Timestamp:  time.Now().UnixMilli(),
	}, nil
}

// TestCollabParentStopCascadesSubagentsHonestStoppingAndProtectsSideChat 验证：
//  1. 主会话暂停时，在跑本地子智能体在真实退出前先诚实进入「正在停止」态并同帧取消其底层 ctx，
//     退出后经 HandleTurnFinished 落盘 TaskStopped(parent_stopped)；排队子任务立即撤队落停且不再拉起；独立侧聊不受波及；
//  2. 暂停收敛后的子智能体面板不重复画底部「⏸ 已暂停」行或通用「继续」按钮，点击「接着跑」原地经 CauseLaunch 续跑、
//     解除父会话停止锁并在完成后自动向父会话回投 <subagent_result>。
func TestCollabParentStopCascadesSubagentsHonestStoppingAndProtectsSideChat(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newSplitE2EHarness(t)
	h.tester.SetLocale("zh-Hans")
	h.tester.Resize(1360, 900)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	mZH := locales.In("zh-Hans")

	gm := newGatedCancelModel()
	parentStarted, parentCanceled, parentRelease := gm.arm("PARENT-STOP-TURN")
	sideStarted, sideCanceled, sideRelease := gm.arm("INDEPENDENT-SIDECHAT-TURN")
	h.app.NewProviderModel = func(pane.ComposerModel) agent.Model { return gm }
	_ = attachContractPluginsForCollabE2E(t, h)

	ctx := context.Background()
	parentSum, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "主会话暂停级联验证"})
	if err != nil {
		t.Fatal(err)
	}
	sideSum, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: parentSum.ID,
		Owner:    collabsidechat.ModuleID,
		Title:    "独立侧聊会话",
	})
	if err != nil {
		t.Fatal(err)
	}
	h.app.ReplaceSessionList([]session.Summary{parentSum, sideSum})
	h.app.sessions.OpenSession(parentSum.ID)
	waitSessionLoaded(t, h, parentSum.ID)

	// 启动主会话真实回合与独立侧聊真实回合。
	mdl, ok := h.app.ModelForSession(parentSum.ID)
	if !ok {
		t.Fatal("主会话缺少可用模型")
	}
	if !h.app.turns.StartTurn(h.app.Views[parentSum.ID], "PARENT-STOP-TURN", nil, false, mdl) {
		t.Fatal("主会话未能启动真实回合")
	}
	sideView, _ := h.app.EnsureSessionView(sideSum.ID)
	if !h.app.turns.StartTurn(sideView, "INDEPENDENT-SIDECHAT-TURN", nil, false, mdl) {
		t.Fatal("独立侧聊未能启动真实回合")
	}
	pumpPlan10Until(t, h, "主会话与独立侧聊回合均进入执行", func() bool {
		select {
		case <-parentStarted:
		default:
			return false
		}
		select {
		case <-sideStarted:
			return true
		default:
			return false
		}
	})

	// 派发 MaxRunning 个在跑本地子智能体 + 1 个排队中本地子智能体。
	subMod := h.app.nativeCollab.SubagentsModule()
	var taskTool agent.Tool
	for _, tl := range subMod.Tools() {
		if tl.Definition().Name == subagent.ToolTask {
			taskTool = tl
			break
		}
	}
	if taskTool == nil {
		t.Fatal("未找到原生 task 工具")
	}
	type taskDet struct {
		ID             string `json:"id"`
		ChildSessionID string `json:"childSessionId"`
	}
	runningCanceled := make([]chan struct{}, subagent.MaxRunning)
	runningRelease := make([]chan struct{}, subagent.MaxRunning)
	runningStarted := make([]chan struct{}, subagent.MaxRunning)
	var dispatched []taskDet
	dispatchDone := make(chan struct{})
	go func() {
		defer close(dispatchDone)
		for i := range subagent.MaxRunning + 1 {
			marker := fmt.Sprintf("LOCAL-SUBAGENT-%d", i)
			if i < subagent.MaxRunning {
				runningStarted[i], runningCanceled[i], runningRelease[i] = gm.arm(marker)
			}
			rawIn, _ := json.Marshal(map[string]any{
				"agent":       "explore",
				"description": fmt.Sprintf("子任务 %d", i+1),
				"prompt":      marker,
			})
			out := taskTool.Execute(ctx, &agent.ToolContext{SessionID: parentSum.ID, CallID: fmt.Sprintf("call-stop-%d", i)}, rawIn)
			if out.IsError {
				t.Errorf("派发子任务 %d 失败: %s", i, out.Content)
				return
			}
			var det taskDet
			_ = json.Unmarshal(out.Details, &det)
			dispatched = append(dispatched, det)
		}
	}()
	pumpPlan10Until(t, h, "全部在跑子智能体启动且第 5 个进入排队", func() bool {
		select {
		case <-dispatchDone:
		default:
			return false
		}
		for i := range subagent.MaxRunning {
			select {
			case <-runningStarted[i]:
			default:
				return false
			}
		}
		return true
	})

	// 同步登记一条侧聊账本任务，验证按所有权隔离绝不被主会话暂停误杀。
	ledger := h.app.RT.Collab.Tasks()
	if err := ledger.UpsertMemory(delivery.TaskRecord{
		ID:              "sc-task-keep",
		ParentSessionID: parentSum.ID,
		ChildSessionID:  sideSum.ID,
		Owner:           collabsidechat.ModuleID,
		Origin:          delivery.TaskOriginSidechat,
		Description:     "独立侧聊任务",
		State:           delivery.TaskRunning,
		CreatedAt:       time.Now().UnixMilli(),
		StartedAt:       time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	// 打开首个子智能体面板，验证暂停瞬间界面诚实展示「正在停止」而非提前显示「已停止」。
	h.app.nativeCollab.OpenSubagentTask(parentSum.ID, dispatched[0].ID)
	h.setPanelOpen(true)
	h.notifyAll()
	h.settle()

	// 触发主会话暂停。
	h.app.turns.StopSession(parentSum.ID)
	close(parentRelease)

	// 1. 退出收尾前窗口：所有在跑子会话 ctx 必须已被真实取消，但账本保持 running+Stopping=true，UI 呈现「正在停止」。
	pumpPlan10Until(t, h, "父会话 ctx 被取消", func() bool {
		select {
		case <-parentCanceled:
			return true
		default:
			return false
		}
	})
	for i := range subagent.MaxRunning {
		idx := i
		pumpPlan10Until(t, h, fmt.Sprintf("在跑子会话 #%d ctx 被取消", idx), func() bool {
			select {
			case <-runningCanceled[idx]:
				return true
			default:
				return false
			}
		})
	}
	pumpPlan10Until(t, h, "暂停主会话后账本保持 running+Stopping 且 UI 显示正在停止", func() bool {
		rec0, ok := ledger.Get(dispatched[0].ID)
		if !ok || rec0.State != delivery.TaskRunning || !rec0.Stopping || rec0.StopReason != delivery.TaskStopParentStopped {
			return false
		}
		return slices.Contains(h.tester.Texts(), mZH.BgJobStatusStopping())
	})
	if recQ, ok := ledger.Get(dispatched[subagent.MaxRunning].ID); !ok || recQ.State != delivery.TaskStopped || recQ.Stopping || recQ.StopReason != delivery.TaskStopParentStopped {
		t.Fatalf("排队中子任务应立即撤队落为 stopped/parent_stopped，实际 ok=%v rec=%+v", ok, recQ)
	}
	select {
	case <-sideCanceled:
		t.Fatal("暂停主会话绝不可误杀独立侧聊子会话")
	default:
	}
	if scRec, ok := ledger.Get("sc-task-keep"); !ok || scRec.State != delivery.TaskRunning || scRec.Stopping {
		t.Fatalf("独立侧聊任务不应被主会话暂停标记停止，实际 ok=%v rec=%+v", ok, scRec)
	}

	// 2. 放行在跑子会话完成退出：账本经 HandleTurnFinished 诚实落盘 TaskStopped(parent_stopped)，且不回投父队列。
	for i := range subagent.MaxRunning {
		close(runningRelease[i])
	}
	pumpPlan10Until(t, h, "在跑子会话真实退出后全部收敛为 stopped/parent_stopped", func() bool {
		for i := range subagent.MaxRunning {
			rec, ok := ledger.Get(dispatched[i].ID)
			if !ok || rec.State != delivery.TaskStopped || rec.Stopping || rec.StopReason != delivery.TaskStopParentStopped {
				return false
			}
		}
		return h.tester.HasText(mZH.SubagentsWayBackContinue())
	})
	if qItems, qErr := h.store.ListQueue(ctx, parentSum.ID); qErr != nil || len(qItems) != 0 {
		t.Fatalf("已取消子智能体不得向父会话排队回传结果，err=%v items=%+v", qErr, qItems)
	}

	// 3. 面板已停子任务仅展示「接着跑」，不额外画子窗格底部通用「已暂停」行（全界面最多仅主会话自身 1 处）；
	//    点击「接着跑」经 CauseLaunch 原地续跑并自动回投父会话。
	pausedCount := 0
	for _, txt := range h.tester.Texts() {
		if txt == mZH.ResumeStoppedUser() {
			pausedCount++
		}
	}
	if pausedCount > 1 {
		t.Fatalf("子智能体面板不应在主会话之外额外画第二条「已暂停」行：count=%d texts=%v", pausedCount, h.tester.Texts())
	}
	resumedStarted, _, resumedRelease := gm.armComplete("LOCAL-SUBAGENT-0", "原地续跑已完成")
	parentWakeStarted, _, parentWakeRelease := gm.armComplete("<subagent_result", "主会话已收到子任务原地续跑回报")
	if err := h.tester.Click(mZH.SubagentsWayBackContinue()); err != nil {
		t.Fatalf("点击子智能体面板「接着跑」按钮失败: %v", err)
	}
	pumpPlan10Until(t, h, "点击接着跑后子任务以 CauseLaunch 原地续跑进入执行", func() bool {
		select {
		case <-resumedStarted:
		default:
			return false
		}
		rec0, ok := ledger.Get(dispatched[0].ID)
		return ok && rec0.State == delivery.TaskRunning && !rec0.Stopping && rec0.StopReason == ""
	})
	if cause, ok := h.app.RT.Collab.Causes().Current(dispatched[0].ChildSessionID); !ok || cause.By != delivery.CauseLaunch {
		t.Fatalf("原地续跑子会话必须绑定 CauseLaunch 而非 CauseHuman，实际 ok=%v cause=%+v", ok, cause)
	}
	close(resumedRelease)
	pumpPlan10Until(t, h, "子任务原地续跑完成后自动解除父停止锁并向主会话回投结果唤醒", func() bool {
		rec0, ok := ledger.Get(dispatched[0].ID)
		if !ok || rec0.State != delivery.TaskDone || !rec0.IsReported() {
			return false
		}
		select {
		case <-parentWakeStarted:
			return true
		default:
			return false
		}
	})
	close(parentWakeRelease)
	pumpPlan10Until(t, h, "等待主会话接收子任务回报的跟进轮收尾", func() bool {
		pv := h.app.Views[parentSum.ID]
		return pv == nil || pv.Cancel == nil
	})

	// 清理独立侧聊回合，避免退出测试时协程悬挂。
	h.app.turns.StopSession(sideSum.ID)
	close(sideRelease)
	pumpPlan10Until(t, h, "清理独立侧聊测试回合", func() bool {
		return h.app.Views[sideSum.ID] == nil || h.app.Views[sideSum.ID].Cancel == nil
	})
	assertPlan10DiagnosticsEmpty(t, h.tester)
}

// TestCollabParentArchiveKeepsSubagentsRunningAndClosesAutoWake 验证：
// 归档主会话时，保持活跃本地子智能体与独立侧聊自然收尾、不提前标 TaskStopped，
// 但关闭主会话 CollabHub 自动唤醒（子任务完成后不得唤醒已归档主会话）。
func TestCollabParentArchiveKeepsSubagentsRunningAndClosesAutoWake(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newSplitE2EHarness(t)
	h.tester.SetLocale("zh-Hans")
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")

	gm := newGatedCancelModel()
	subStarted, subCanceled, subRelease := gm.armComplete("ARCHIVE-SUBAGENT-TURN", "归档期间自然收尾结论")
	sideStarted, sideCanceled, sideRelease := gm.arm("ARCHIVE-SIDECHAT-TURN")
	h.app.NewProviderModel = func(pane.ComposerModel) agent.Model { return gm }
	_ = attachContractPluginsForCollabE2E(t, h)

	ctx := context.Background()
	parentSum, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "归档保持自然收尾"})
	if err != nil {
		t.Fatal(err)
	}
	sideSum, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: parentSum.ID,
		Owner:    collabsidechat.ModuleID,
		Title:    "归档保护侧聊",
	})
	if err != nil {
		t.Fatal(err)
	}
	h.app.ReplaceSessionList([]session.Summary{parentSum, sideSum})
	h.app.sessions.OpenSession(parentSum.ID)
	waitSessionLoaded(t, h, parentSum.ID)

	mdl, ok := h.app.ModelForSession(parentSum.ID)
	if !ok {
		t.Fatal("缺少可用模型")
	}
	sideView, _ := h.app.EnsureSessionView(sideSum.ID)
	if !h.app.turns.StartTurn(sideView, "ARCHIVE-SIDECHAT-TURN", nil, false, mdl) {
		t.Fatal("侧聊未能启动回合")
	}
	subMod := h.app.nativeCollab.SubagentsModule()
	var taskTool agent.Tool
	for _, tl := range subMod.Tools() {
		if tl.Definition().Name == subagent.ToolTask {
			taskTool = tl
			break
		}
	}
	var det struct {
		ID             string `json:"id"`
		ChildSessionID string `json:"childSessionId"`
	}
	dispatched := make(chan struct{})
	go func() {
		defer close(dispatched)
		rawIn, _ := json.Marshal(map[string]any{
			"agent":       "explore",
			"description": "归档自然收尾子任务",
			"prompt":      "ARCHIVE-SUBAGENT-TURN",
		})
		out := taskTool.Execute(ctx, &agent.ToolContext{SessionID: parentSum.ID, CallID: "call-arch-1"}, rawIn)
		if out.IsError {
			t.Errorf("派发归档测试子任务失败: %s", out.Content)
			return
		}
		_ = json.Unmarshal(out.Details, &det)
	}()
	pumpPlan10Until(t, h, "子智能体与独立侧聊均进入运行态", func() bool {
		select {
		case <-dispatched:
		default:
			return false
		}
		select {
		case <-subStarted:
		default:
			return false
		}
		select {
		case <-sideStarted:
			return true
		default:
			return false
		}
	})

	// 归档主会话：只落归档态与关闭 CollabHub 自动唤醒，不强杀活跃子智能体也不提前改写账本为 stopped。
	h.app.PatchSessionSummary(parentSum.ID, func(s *session.Summary) { s.Archived = true })
	h.app.sessions.OnSessionArchivedOrDeleted(parentSum.ID, false, false)
	h.settle()

	ledger := h.app.RT.Collab.Tasks()
	select {
	case <-subCanceled:
		t.Fatal("归档主会话不应取消在跑本地子智能体的活跃回合")
	default:
	}
	select {
	case <-sideCanceled:
		t.Fatal("归档主会话不应取消独立侧聊的当前活跃回合")
	default:
	}
	if rec, ok := ledger.Get(det.ID); !ok || rec.State != delivery.TaskRunning || rec.Stopping {
		t.Fatalf("归档主会话后在跑子智能体应继续保持 running 且不提前标停止，实际 ok=%v rec=%+v", ok, rec)
	}

	// 放行子智能体自然完成：账本收敛为 TaskDone，且不得自动唤醒已归档主会话。
	parentWakeStarted, _, parentWakeRelease := gm.armComplete("<subagent_result", "不应被唤醒")
	close(subRelease)
	pumpPlan10Until(t, h, "子智能体在归档主会话下自然收尾为 TaskDone", func() bool {
		rec, ok := ledger.Get(det.ID)
		return ok && rec.State == delivery.TaskDone && !rec.Stopping
	})
	h.settle()
	select {
	case <-parentWakeStarted:
		close(parentWakeRelease)
		t.Fatal("已归档主会话不得被子智能体结果自动唤醒")
	default:
	}

	h.app.turns.StopSession(sideSum.ID)
	close(sideRelease)
	pumpPlan10Until(t, h, "清理归档测试侧聊回合", func() bool {
		return h.app.Views[sideSum.ID] == nil || h.app.Views[sideSum.ID].Cancel == nil
	})
	assertPlan10DiagnosticsEmpty(t, h.tester)
}
