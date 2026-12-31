// permission_inheritance_flow_test.go 在真实壳层中验证：重启后没打开过的会话，自己锁过的权限和来源的收紧照样生效。
package shell

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/storage/sqlitedb"
)

// lockedChatHistory 是两问两答的旧历史，用来核对打开会话后旧消息还在。
func lockedChatHistory() []llm.Message {
	text := func(role, body string) llm.Message {
		return llm.Message{Role: role, Content: []llm.Content{{Type: "text", Text: body}}, StopReason: llm.StopDone}
	}
	return []llm.Message{
		text(llm.RoleUser, "先看看项目结构"),
		text(llm.RoleAssistant, "看完了，入口在 main.go。"),
		text(llm.RoleUser, "再看看测试"),
		text(llm.RoleAssistant, "测试都在同目录下。"),
	}
}

// newRestartedHarness 建好全局完全访问的壳层，模型每轮先跑一条会写文件的命令。
func newRestartedHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.Prefs.SetPermissionMode(string(agent.PermissionBypass))
	h.app.NewProviderModel = func(pane.ComposerModel) agent.Model {
		return &approvalTestModel{command: "echo hi && touch x", reply: ranReply}
	}
	return h
}

// lockInStore 只写库、不碰内存，等同于上次运行时锁好、这次启动还没打开过。
func lockInStore(t *testing.T, h *harness, sid, cwd string) {
	t.Helper()
	ctx := context.Background()
	if _, err := h.store.SetCWD(ctx, sid, cwd); err != nil {
		t.Fatal(err)
	}
	if err := h.store.SetSessionPermissionMode(ctx, sid, string(agent.PermissionAsk), false); err != nil {
		t.Fatal(err)
	}
}

func reloadHarnessSessions(t *testing.T, h *harness) {
	t.Helper()
	list, err := h.store.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h.app.ReplaceSessionList(list)
	h.notifyAll()
	h.settle()
}

// denyFirstApproval 等目标会话弹出批准卡再拒绝；这一轮要是没弹卡就跑完了，直接判失败。
func denyFirstApproval(t *testing.T, h *harness, sid, dir string) {
	t.Helper()
	var reqID string
	h.applyUntil("弹出批准卡", func() bool {
		h.tester.Frame()
		for _, pa := range h.app.AgentRuntime.Approvals() {
			if pa.Req.SessionID == sid {
				reqID = pa.Req.ID
				return true
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "x")); err == nil {
			t.Fatal("锁成请求批准的会话没弹批准卡，命令已经直接执行了")
		}
		return false
	})
	chattools.ResolveApproval(&h.app.App, reqID, agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman})
	h.applyUntil("拒绝后这一轮收尾", func() bool {
		h.tester.Frame()
		return !h.app.IsRunning(sid)
	})
	if _, err := os.Stat(filepath.Join(dir, "x")); !os.IsNotExist(err) {
		t.Fatalf("拒绝后命令不应执行过：%v", err)
	}
}

// TestForkAsksWhenLockedSourceWasNeverOpened 来源会话上次锁成请求批准，重启后直接打开它的分叉发消息，仍要先问。
func TestForkAsksWhenLockedSourceWasNeverOpened(t *testing.T) {
	h := newRestartedHarness(t)
	source := seedTestSession(t, h, "来源会话", lockedChatHistory())
	forked, err := h.store.Fork(context.Background(), source.ID, 3)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := h.store.SetCWD(context.Background(), forked.ID, dir); err != nil {
		t.Fatal(err)
	}
	lockInStore(t, h, source.ID, dir)
	reloadHarnessSessions(t, h)

	h.app.sessions.OpenSession(forked.ID)
	h.applyUntil("分叉会话加载完成", func() bool {
		v := h.app.Views[forked.ID]
		return v != nil && !v.Loading
	})
	if h.app.Views[source.ID] != nil {
		t.Fatal("本用例要求来源会话始终没被打开过")
	}
	h.app.turns.StartTurn(h.app.CurrentView(), "跑一下", nil, false, h.app.Models()[0])
	denyFirstApproval(t, h, forked.ID, dir)
}

// TestStewardPostToUnopenedSessionKeepsLockAndHistory 主事往没打开过的会话投递：先问再执行，打开后旧历史都在。
func TestStewardPostToUnopenedSessionKeepsLockAndHistory(t *testing.T) {
	h := newRestartedHarness(t)
	target := seedTestSession(t, h, "被代管的会话", lockedChatHistory())
	dir := t.TempDir()
	lockInStore(t, h, target.ID, dir)
	reloadHarnessSessions(t, h)

	var postErr error
	h.runOffUI(func() {
		_, postErr = h.app.steward.PostMessage(context.Background(), "com.example.fixture", target.ID, "接着跑一下", "")
	})
	if postErr != nil {
		t.Fatalf("主事投递失败：%v", postErr)
	}
	denyFirstApproval(t, h, target.ID, dir)

	h.app.sessions.OpenSession(target.ID)
	h.applyUntil("会话加载完成", func() bool {
		v := h.app.Views[target.ID]
		return v != nil && !v.Loading
	})
	msgs := h.app.Views[target.ID].Messages
	if len(msgs) < 5 || msgs[0].Text != "先看看项目结构" || msgs[4].Text != "接着跑一下" {
		t.Fatalf("旧的 4 条消息应排在投递内容前面，实际 %d 条，第一条是 %q", len(msgs), firstMessageText(h, target))
	}
}

// gatedCommandModel 开口前先等 release，留出“这一轮已经在跑、还没用工具”的窗口。
type gatedCommandModel struct {
	approvalTestModel
	started, release chan struct{}
	once             sync.Once
}

func (m *gatedCommandModel) StreamWithOptions(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	m.once.Do(func() { close(m.started) })
	select {
	case <-m.release:
	case <-ctx.Done():
		return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopAborted}, nil
	}
	return m.approvalTestModel.StreamWithOptions(ctx, history, opts, cb)
}

// rewriteSummaries 直接改库里的摘要，造出旧版本留下的或降级期间没跟上的数据。
func rewriteSummaries(t *testing.T, h *harness, sql string, args ...any) {
	t.Helper()
	ctx := context.Background()
	raw, err := sqlitedb.Open(ctx, sqlitedb.Config{Path: h.store.Path()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	if err := raw.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, execErr := rw.Execute(ctx, sql, args...)
		return execErr
	}); err != nil {
		t.Fatal(err)
	}
}

// openForkOf 分叉来源会话并打开分叉，来源本身不打开；返回分叉 ID 与它的工作目录。
func openForkOf(t *testing.T, h *harness, source session.Summary, prepare func()) (forkID, dir string) {
	t.Helper()
	ctx := context.Background()
	forked, err := h.store.Fork(ctx, source.ID, 3)
	if err != nil {
		t.Fatal(err)
	}
	dir = t.TempDir()
	if _, err := h.store.SetCWD(ctx, forked.ID, dir); err != nil {
		t.Fatal(err)
	}
	prepare()
	reloadHarnessSessions(t, h)
	openLoadedSession(h, forked.ID)
	return forked.ID, dir
}

func openLoadedSession(h *harness, sid string) {
	h.t.Helper()
	h.app.sessions.OpenSession(sid)
	h.applyUntil("会话加载完成", func() bool {
		v := h.app.Views[sid]
		return v != nil && !v.Loading
	})
}

// TestOpeningLockedSourceTightensRunningFork 分叉已经在跑、来源才被打开并读到更严的权限：分叉这一轮后面的命令就要先问。
func TestOpeningLockedSourceTightensRunningFork(t *testing.T) {
	h := newRestartedHarness(t)
	source := seedTestSession(t, h, "来源会话", lockedChatHistory())
	forkID, dir := openForkOf(t, h, source, func() {
		lockInStore(t, h, source.ID, t.TempDir())
		// 模拟降级回旧版期间才锁上：旧版不认识摘要里的字段，停在“没设过”。
		rewriteSummaries(t, h, "UPDATE sessions SET summary = json_set(summary, '$.permissionChoice', 'inherit') WHERE id = ?", source.ID)
	})
	model := &gatedCommandModel{
		approvalTestModel: approvalTestModel{command: "echo hi && touch x", reply: ranReply},
		started:           make(chan struct{}), release: make(chan struct{}),
	}
	h.app.NewProviderModel = func(pane.ComposerModel) agent.Model { return model }
	h.app.turns.StartTurn(h.app.Views[forkID], "跑一下", nil, false, h.app.Models()[0])
	h.applyUntil("分叉这一轮已经在跑", func() bool {
		select {
		case <-model.started:
			return true
		default:
			return false
		}
	})
	openLoadedSession(h, source.ID)
	close(model.release)
	denyFirstApproval(t, h, forkID, dir)
}

// TestForkStaysLockedAfterSourceDeleted 从锁着的会话分叉出去，再把来源删掉：分叉仍然先问。
func TestForkStaysLockedAfterSourceDeleted(t *testing.T) {
	h := newRestartedHarness(t)
	source := seedTestSession(t, h, "来源会话", lockedChatHistory())
	dir := t.TempDir()
	lockInStore(t, h, source.ID, dir)
	reloadHarnessSessions(t, h)
	openLoadedSession(h, source.ID)
	sessionops.ForkAtMessageFor(&h.app.App, "", h.app.Views[source.ID].Messages[1], h.app.sessions.OpenSession, h.app.sessions.ReloadSessions)
	h.applyUntil("分叉完成", func() bool {
		v := h.app.CurrentView()
		return h.app.CurrentID != source.ID && v != nil && !v.Loading
	})
	forkID := h.app.CurrentID

	if err := h.store.Delete(context.Background(), source.ID); err != nil {
		t.Fatal(err)
	}
	h.app.sessions.CleanupDeletedSessions([]string{source.ID}, nil)
	h.settle()
	h.app.turns.StartTurn(h.app.Views[forkID], "跑一下", nil, false, h.app.Models()[0])
	denyFirstApproval(t, h, forkID, dir)
}

// TestStartupSyncRestoresSessionsWithoutOwnPermission 旧数据补齐前先按请求批准；后台补齐后，
// 从没设过权限的一支立刻恢复跟随全局，已经弹出的卡自动收掉，命令照常执行。
func TestStartupSyncRestoresSessionsWithoutOwnPermission(t *testing.T) {
	h := newRestartedHarness(t)
	source := seedTestSession(t, h, "来源会话", lockedChatHistory())
	forkID, dir := openForkOf(t, h, source, func() {
		rewriteSummaries(t, h, "UPDATE sessions SET summary = json_remove(summary, '$.permissionChoice')")
	})
	h.app.turns.StartTurn(h.app.Views[forkID], "跑一下", nil, false, h.app.Models()[0])
	h.applyUntil("补齐前先弹批准卡", func() bool {
		h.tester.Frame()
		return len(h.app.AgentRuntime.Approvals()) == 1
	})
	h.app.syncPermissionChoicesAsync()
	h.applyUntil("补齐后卡片收掉、命令跑完", func() bool {
		h.tester.Frame()
		return len(h.app.AgentRuntime.Approvals()) == 0 && !h.app.IsRunning(forkID)
	})
	if _, err := os.Stat(filepath.Join(dir, "x")); err != nil {
		t.Fatalf("恢复跟随全局后命令应真的执行：%v", err)
	}
}

func firstMessageText(h *harness, sum session.Summary) string {
	view := h.app.Views[sum.ID]
	if view == nil || len(view.Messages) == 0 {
		return ""
	}
	return view.Messages[0].Text
}
