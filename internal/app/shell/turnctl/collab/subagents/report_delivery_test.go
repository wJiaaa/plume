// report_delivery_test.go 用真实回合控制器验证子智能体结果如何送进父会话：
// 同时结束只唤醒一次、忙时排队、停止后不唤醒也不丢、重启后补送、不重复送达。
package subagents

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/shell/turnhost"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

// replyModel 记录父会话每次请求看到的完整历史，gate 非空时每次请求先等放行。
type replyModel struct {
	mu    sync.Mutex
	seen  []string
	gate  chan struct{}
	enter chan struct{}
}

func (m *replyModel) Stream(ctx context.Context, history []llm.Message, _ func(string)) (llm.Message, error) {
	var all strings.Builder
	for _, msg := range history {
		all.WriteString(msg.Text() + "\n")
	}
	m.mu.Lock()
	m.seen = append(m.seen, all.String())
	gate := m.gate
	m.mu.Unlock()
	if m.enter != nil {
		m.enter <- struct{}{}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopAborted, Timestamp: time.Now().UnixMilli()}, nil
		}
	}
	return llm.Message{
		Role: llm.RoleAssistant, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli(),
		Content: []llm.Content{{Type: "text", Text: "收到"}},
	}, nil
}

func (m *replyModel) requests() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.seen...)
}

type reportEnv struct {
	t        *testing.T
	dataDir  string
	svc      *collab.Service
	app      *state.App
	rt       *state.Runtime
	store    *session.Store
	sessions *sessionctl.Controller
	turns    *turnctl.Controller
	mod      *Module
	model    *replyModel
	updates  chan func()
}

// openReportEnv 在 dataDir 上打开一套完整的协作运行时；同一目录再次打开等同于应用重启。
func openReportEnv(t *testing.T, dataDir string, model *replyModel) *reportEnv {
	t.Helper()
	store, err := session.Open(context.Background(), filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	env := &reportEnv{t: t, dataDir: dataDir, store: store, model: model, updates: make(chan func(), 1024)}
	env.rt = state.NewRuntime(state.RuntimeOptions{
		DataDir: dataDir, Store: store, Dispatch: func(fn func()) { env.updates <- fn },
	})
	env.rt.Agent = agent.NewKernel(store, agent.NewRegistry())
	env.app = &state.App{
		RT: env.rt, DataDir: dataDir, Views: map[string]*state.SessionView{},
		Prefs:            prefs.NewStore(prefs.DefaultPreferences()),
		NewProviderModel: func(pane.ComposerModel) agent.Model { return model },
	}
	env.app.ReplaceModels([]pane.ComposerModel{{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"}})
	env.app.SetModelIdx(0)
	env.app.PushHistory("")
	all, err := store.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	env.app.ReplaceSessionList(all)

	env.sessions = sessionctl.New(env.app)
	env.turns = turnctl.New(env.app, env.sessions)
	env.turns.SidebarSess = &sidebarsess.Host{Deps: sidebarsess.Deps{
		AllDisplayProviders: func() []llm.ProviderConfig { return env.app.Providers },
	}}
	env.turns.TurnHost = &turnhost.Host{TurnOps: turnhost.TurnOps{
		CreateTurnModel: func(pane.ComposerModel) agent.Model { return model },
	}}
	env.svc = collab.New(collab.Deps{
		App: env.app, Runtime: env.rt, Store: store, DataDir: dataDir, Sessions: env.sessions, Turns: env.turns,
		// 子会话只登记不真跑，由测试直接给出回合结束事件。
		StartTurn: func(*state.SessionView, string, string, []llm.Content, bool, pane.ComposerModel, delivery.TurnCause, ...llm.FileAttachment) bool {
			return true
		},
	})
	env.svc.WireCollabHub(func(isActive func() bool, _ *delivery.CollabHub) func() {
		env.turns.WakeCollabSession = func(sid string) {
			if isActive() {
				env.svc.WakeCollabSessionOnUI(sid)
			}
		}
		return func() { env.turns.WakeCollabSession = nil }
	})
	env.mod = NewModule(env.svc, dataDir, Options{LoadMessages: store.Messages})
	t.Cleanup(env.close)
	return env
}

func (e *reportEnv) close() {
	if e.store == nil {
		return
	}
	e.mod.Close()
	e.svc.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.rt.Close(2*time.Second, nil, nil)
	}()
	for open := true; open; {
		select {
		case fn := <-e.updates:
			fn()
		case <-done:
			open = false
		}
	}
	_ = e.store.Close()
	e.store = nil
}

func (e *reportEnv) pumpUntil(what string, cond func() bool) {
	e.t.Helper()
	deadline := time.After(8 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for !cond() {
		select {
		case fn := <-e.updates:
			fn()
		case <-tick.C:
		case <-deadline:
			e.t.Fatalf("等待超时：%s（请求 %d 次）", what, len(e.model.requests()))
		}
	}
}

// pumpFor 在给定时长内持续处理界面回调，用来确认「没有多余的事情发生」。
func (e *reportEnv) pumpFor(d time.Duration) {
	stop := time.After(d)
	for {
		select {
		case fn := <-e.updates:
			fn()
		case <-stop:
			return
		}
	}
}

// inBackground 在后台协程执行会等主线程的操作，同时由测试协程处理界面回调。
func (e *reportEnv) inBackground(fn func()) {
	e.t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	e.pumpUntil("后台操作完成", func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
}

func (e *reportEnv) newParent() (string, *state.SessionView) {
	e.t.Helper()
	sum, err := e.store.CreateWithOptions(context.Background(), session.CreateOptions{
		ProjectID: "p1", CWD: e.dataDir, Title: "主会话", Model: "openai/gpt-5",
	})
	if err != nil {
		e.t.Fatal(err)
	}
	e.app.InsertSessionSummary(sum, 0)
	// 预置一条消息，避免首轮自动取标题多请求一次模型。
	view := &state.SessionView{Id: sum.ID, Messages: []*statetranscript.ChatMessage{{Id: 1, Mine: true, Text: "开场", Done: true}}}
	e.app.Views[sum.ID] = view
	return sum.ID, view
}

type dispatchedTask struct {
	ID             string `json:"id"`
	ChildSessionID string `json:"childSessionId"`
}

func (e *reportEnv) dispatchTask(parentID, callID string) dispatchedTask {
	e.t.Helper()
	var det dispatchedTask
	e.inBackground(func() {
		tool := &taskTool{mod: e.mod}
		tc := &agent.ToolContext{SessionID: parentID, CallID: callID, Scope: workspace.Scope{CWD: e.dataDir}}
		raw, _ := json.Marshal(map[string]any{"agent": "explore", "description": "看 " + callID, "prompt": "inspect"})
		out := tool.Execute(context.Background(), tc, raw)
		if out.IsError {
			e.t.Errorf("派发失败：%s", out.Content)
			return
		}
		_ = json.Unmarshal(out.Details, &det)
	})
	if det.ID == "" || det.ChildSessionID == "" {
		e.t.Fatalf("派发 %s 没拿到子会话：%+v", callID, det)
	}
	return det
}

// finishTask 让子会话写下回复并结束回合；须在 inBackground 内调用。
func (e *reportEnv) finishTask(task dispatchedTask, reply string) {
	if _, err := e.store.AppendRecord(context.Background(), task.ChildSessionID, session.Record{Message: llm.Message{
		Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: reply}}, Timestamp: time.Now().UnixMilli(),
	}}); err != nil {
		e.t.Errorf("写子会话回复失败：%v", err)
	}
	e.mod.HandleTurnFinished(context.Background(), task.ChildSessionID, "completed", "done", "")
}

func (e *reportEnv) send(view *state.SessionView, text string) {
	e.t.Helper()
	model, ok := e.app.ModelForSession(view.Id)
	if !ok || !e.turns.StartTurn(view, text, nil, false, model) {
		e.t.Fatalf("发送 %q 没有启动回合", text)
	}
}

func resultBlock(task dispatchedTask) string { return `<subagent_result id="` + task.ID + `"` }

func TestConcurrentResultsWakeParentOnce(t *testing.T) {
	model := &replyModel{}
	env := openReportEnv(t, t.TempDir(), model)
	parentID, view := env.newParent()
	var tasks []dispatchedTask
	for _, name := range []string{"call-a", "call-b", "call-c"} {
		tasks = append(tasks, env.dispatchTask(parentID, name))
	}

	env.inBackground(func() {
		for i, task := range tasks {
			env.finishTask(task, "结果-"+string(rune('A'+i)))
		}
	})
	env.pumpUntil("结果唤醒父会话并跑完", func() bool { return len(model.requests()) >= 1 && view.Cancel == nil })
	env.pumpFor(600 * time.Millisecond)

	reqs := model.requests()
	if len(reqs) != 1 {
		t.Fatalf("三个结果几乎同时回来应该只唤醒一次，实际请求模型 %d 次", len(reqs))
	}
	last := -1
	for i, task := range tasks {
		pos := strings.Index(reqs[0], resultBlock(task))
		if pos <= last || strings.Count(reqs[0], resultBlock(task)) != 1 {
			t.Fatalf("第 %d 个结果应按完成顺序恰好出现一次：\n%s", i+1, reqs[0])
		}
		last = pos
	}
	if len(view.Queue) != 0 {
		t.Fatalf("子智能体结果不应占用用户的待发队列：%+v", view.Queue)
	}
}

// claimParentReports 等合并窗口结束，取出父会话待收的结果全文。
func claimParentReports(t *testing.T, rt *state.Runtime, parentID string) string {
	t.Helper()
	hub := rt.Collab.Hub()
	deadline := time.After(5 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for hub.ReadyCount(parentID) == 0 {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("等待超时：投递中心没有收到结果")
		}
	}
	batch, _ := hub.Claim(parentID, delivery.ClaimStep, delivery.InboundPolicyModeParity, "auto")
	hub.Ack(batch)
	return batch.Text
}

func TestResultsJoinRunningParentTurn(t *testing.T) {
	model := &replyModel{gate: make(chan struct{}), enter: make(chan struct{}, 8)}
	env := openReportEnv(t, t.TempDir(), model)
	parentID, view := env.newParent()
	first, second := env.dispatchTask(parentID, "call-a"), env.dispatchTask(parentID, "call-b")

	env.send(view, "先忙一会儿")
	env.pumpUntil("父会话开始请求模型", func() bool { return len(model.enter) == 1 })
	env.inBackground(func() {
		env.finishTask(first, "结果-A")
		env.finishTask(second, "结果-B")
	})
	env.pumpFor(600 * time.Millisecond)
	if n := len(model.requests()); n != 1 || len(view.Queue) != 0 {
		t.Fatalf("父会话正忙时结果应留在投递中心：请求 %d 次，待发队列 %+v", n, view.Queue)
	}

	close(model.gate)
	env.pumpUntil("父会话读完结果后停下", func() bool { return view.Cancel == nil })
	env.pumpFor(600 * time.Millisecond)
	reqs := model.requests()
	if len(reqs) != 2 {
		t.Fatalf("两个结果应在同一轮里一次读完，实际请求模型 %d 次", len(reqs))
	}
	a, b := strings.Index(reqs[1], resultBlock(first)), strings.Index(reqs[1], resultBlock(second))
	if a < 0 || b < a || strings.Count(reqs[1], "<subagent_result ") != 2 {
		t.Fatalf("结果应按完成顺序各出现一次：\n%s", reqs[1])
	}
}

func TestStoppedParentGetsResultsWithNextMessage(t *testing.T) {
	model := &replyModel{gate: make(chan struct{}), enter: make(chan struct{}, 8)}
	env := openReportEnv(t, t.TempDir(), model)
	parentID, view := env.newParent()
	task := env.dispatchTask(parentID, "call-a")

	env.send(view, "先忙一会儿")
	env.pumpUntil("父会话开始请求模型", func() bool { return len(model.enter) == 1 })
	env.inBackground(func() { env.finishTask(task, "结果-A") })
	env.turns.StopSession(parentID)
	env.pumpUntil("父会话停下", func() bool { return view.Cancel == nil })
	close(model.gate)
	env.pumpFor(700 * time.Millisecond)
	if n := len(model.requests()); n != 1 {
		t.Fatalf("用户停止后结果不该唤醒会话，实际请求模型 %d 次", n)
	}

	if !env.turns.SendMessageToViewWithDelivery(view, false, "继续", nil, nil, commands.DeliveryDefault, false) {
		t.Fatal("停止后发送消息被拒绝")
	}
	env.pumpUntil("新消息跑完", func() bool { return len(model.requests()) == 2 && view.Cancel == nil })
	got := model.requests()[1]
	result, message := strings.Index(got, resultBlock(task)), strings.LastIndex(got, "继续")
	if result < 0 || message < result || strings.Count(got, resultBlock(task)) != 1 {
		t.Fatalf("停止时扣下的结果应随下一条消息送达一次：\n%s", got)
	}
}

func TestUndeliveredResultsSurviveRestart(t *testing.T) {
	dataDir := t.TempDir()
	model := &replyModel{gate: make(chan struct{}), enter: make(chan struct{}, 8)}
	env := openReportEnv(t, dataDir, model)
	parentID, view := env.newParent()
	task := env.dispatchTask(parentID, "call-a")
	env.send(view, "先忙一会儿")
	env.pumpUntil("父会话开始请求模型", func() bool { return len(model.enter) == 1 })
	env.inBackground(func() { env.finishTask(task, "结果-A") })
	env.close()

	model = &replyModel{}
	env = openReportEnv(t, dataDir, model)
	env.svc.RestorePendingReports("")
	env.svc.RestorePendingReports(parentID)
	view = &state.SessionView{Id: parentID, Messages: []*statetranscript.ChatMessage{{Id: 1, Mine: true, Text: "开场", Done: true}}}
	env.app.Views[parentID] = view
	env.pumpFor(600 * time.Millisecond)
	if n := len(model.requests()); n != 0 {
		t.Fatalf("重启后不该自己开轮，实际请求模型 %d 次", n)
	}
	env.send(view, "接着来")
	env.pumpUntil("新消息跑完", func() bool { return len(model.requests()) == 1 && view.Cancel == nil })
	if got := model.requests()[0]; strings.Count(got, resultBlock(task)) != 1 || !strings.Contains(got, "结果-A") {
		t.Fatalf("重启前没送到的结果应补送一次：\n%s", got)
	}
	env.close()

	env = openReportEnv(t, dataDir, &replyModel{})
	if pending := env.rt.Collab.Tasks().PendingReports(""); len(pending) != 0 {
		t.Fatalf("送达后再重启不应再补送：%+v", pending)
	}
}

func TestArchivedAndDeletedParentsAreNotWoken(t *testing.T) {
	model := &replyModel{}
	env := openReportEnv(t, t.TempDir(), model)
	archivedID, archivedView := env.newParent()
	deletedID, _ := env.newParent()
	early, late := env.dispatchTask(archivedID, "call-a"), env.dispatchTask(archivedID, "call-b")
	orphan := env.dispatchTask(deletedID, "call-c")

	setArchived := func(on bool) {
		env.app.PatchSessionSummary(archivedID, func(sum *session.Summary) { sum.Archived = on })
	}
	env.inBackground(func() { env.finishTask(early, "结果-A") })
	setArchived(true)
	env.rt.OnSessionArchived(archivedID)
	env.inBackground(func() { env.finishTask(late, "结果-B") })
	env.rt.OnSessionDeleted(deletedID)
	env.app.RemoveSessionSummaries(map[string]bool{deletedID: true})
	delete(env.app.Views, deletedID)
	env.inBackground(func() { env.finishTask(orphan, "结果-C") })
	env.pumpFor(700 * time.Millisecond)
	if n := len(model.requests()); n != 0 {
		t.Fatalf("已归档或已删除的会话不该被唤醒，实际请求模型 %d 次", n)
	}

	setArchived(false)
	env.svc.RestorePendingReports(archivedID)
	env.send(archivedView, "恢复了")
	env.pumpUntil("新消息跑完", func() bool { return len(model.requests()) == 1 && archivedView.Cancel == nil })
	got := model.requests()[0]
	if strings.Count(got, resultBlock(early)) != 1 || strings.Count(got, resultBlock(late)) != 1 {
		t.Fatalf("恢复会话后归档期间的结果应各补送一次：\n%s", got)
	}
}

func TestResumedTaskDeliversEveryResult(t *testing.T) {
	model := &replyModel{gate: make(chan struct{}), enter: make(chan struct{}, 8)}
	env := openReportEnv(t, t.TempDir(), model)
	parentID, view := env.newParent()
	task := env.dispatchTask(parentID, "call-a")
	env.send(view, "先忙一会儿")
	env.pumpUntil("父会话开始请求模型", func() bool { return len(model.enter) == 1 })
	env.inBackground(func() {
		env.finishTask(task, "第一次结果")
		if _, err := env.mod.ResumeTask(context.Background(), parentID, task.ID, "再看一遍"); err != nil {
			t.Errorf("续跑失败：%v", err)
		}
		env.finishTask(task, "第二次结果")
	})
	env.pumpFor(600 * time.Millisecond)
	close(model.gate)
	env.pumpUntil("父会话读完结果后停下", func() bool { return view.Cancel == nil })
	got := model.requests()[len(model.requests())-1]
	a, b := strings.Index(got, "第一次结果"), strings.Index(got, "第二次结果")
	if a < 0 || b < a || strings.Count(got, resultBlock(task)) != 2 {
		t.Fatalf("同一任务续跑前后的两次结果都应送达：\n%s", got)
	}
	if pending := env.rt.Collab.Tasks().PendingReports(""); len(pending) != 0 {
		t.Fatalf("两次结果都写进会话后不应还有待送：%+v", pending)
	}
}

// TestResultsQueuedByOlderVersionAreDelivered 旧版本把结果放在会话待发队列里，升级后仍要读出来送达，且不重复。
func TestResultsQueuedByOlderVersionAreDelivered(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	parent, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", CWD: dataDir, Title: "主会话", Model: "openai/gpt-5"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendRecord(ctx, parent.ID, session.Record{Message: llm.Message{
		Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "开场"}}, Timestamp: time.Now().UnixMilli(),
	}}); err != nil {
		t.Fatal(err)
	}
	old := dispatchedTask{ID: "sa-old", ChildSessionID: "child-old"}
	if _, err := store.Enqueue(ctx, parent.ID, session.QueueItem{
		ID: "pq-old", Origin: "subagent", ChildID: old.ChildSessionID, FromPlugin: subagent.ModuleID,
		Text: resultBlock(old) + ` agent="explore" status="done">` + "\n旧版本的结果\n</subagent_result>",
		Delivery: &session.RecordDeliveryMeta{
			Kind: "subagent", FromPlugin: subagent.ModuleID, SourceSession: old.ChildSessionID, TargetSession: parent.ID, ToolCallID: old.ID,
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	writeOlderTaskRow(t, dataDir, parent.ID, old)

	model := &replyModel{}
	env := openReportEnv(t, dataDir, model)
	env.svc.RestorePendingReports("")
	env.inBackground(func() {
		if err := env.sessions.EnsureSessionLoaded(ctx, parent.ID); err != nil {
			t.Errorf("加载会话失败：%v", err)
		}
	})
	view := env.app.Views[parent.ID]
	if view == nil || len(view.Queue) != 1 {
		t.Fatalf("旧队列应随会话加载读出：%+v", view)
	}
	if !env.turns.SendMessageToViewWithDelivery(view, false, "接着来", nil, nil, commands.DeliveryDefault, false) {
		t.Fatal("发送消息被拒绝")
	}
	env.pumpUntil("旧结果和新消息都跑完", func() bool {
		reqs := model.requests()
		return len(reqs) > 0 && strings.Contains(reqs[len(reqs)-1], "接着来") && view.Cancel == nil && len(view.Queue) == 0
	})
	reqs := model.requests()
	if got := reqs[len(reqs)-1]; strings.Count(got, resultBlock(old)) != 1 {
		t.Fatalf("旧版本留下的结果应恰好送达一次：\n%s", got)
	}
}

// writeOlderTaskRow 按旧版本的字段写一条已完成任务（没有待送标记）。
func writeOlderTaskRow(t *testing.T, dataDir, parentID string, task dispatchedTask) {
	t.Helper()
	ledger, err := delivery.OpenTaskLedger(filepath.Join(dataDir, "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	var rec delivery.TaskRecord
	raw := `{"id":"` + task.ID + `","parentSessionId":"` + parentID + `","childSessionId":"` + task.ChildSessionID +
		`","owner":"plume.subagents","origin":"local","agent":"explore","state":"done","stopReason":"done",` +
		`"resultText":"旧版本的结果","resumable":true,"reported":true,"createdAt":1,"updatedAt":2,"finishedAt":2}`
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		t.Fatal(err)
	}
	if err := ledger.Upsert(rec); err != nil {
		t.Fatal(err)
	}
	if err := ledger.Close(); err != nil {
		t.Fatal(err)
	}
}
