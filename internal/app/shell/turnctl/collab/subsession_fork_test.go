// subsession_fork_test.go 验证派生出的顶层会话带走来源此刻的权限收紧，真子会话仍实时跟随父会话。
package collab

import (
	"context"
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
)

func TestLaunchCarriesSourcePermissionLock(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	source, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "来源", CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, source.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "先聊两句"}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateContext(ctx, source.ID, func(cur *session.ContextRecord) {
		cur.PermissionMode = "ask"
		cur.State.RoleID = "role-keep"
	}); err != nil {
		t.Fatal(err)
	}
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir(), Store: store, Dispatch: func(fn func()) { fn() }})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	list, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a := &state.App{RT: rt, Prefs: prefs.NewStore(prefs.Preferences{PermissionMode: string(approval.PermissionBypass)}), Sessions: list}
	svc := New(Deps{App: a, Runtime: rt, Store: store})
	t.Cleanup(svc.Close)

	launch := func(req LaunchRequest) session.Summary {
		t.Helper()
		req.CallerOwner, req.Owner, req.ParentSessionID = "plume.fixture", "plume.fixture", source.ID
		res, err := svc.Launch(ctx, req)
		if err != nil {
			t.Fatalf("派生会话失败：%v", err)
		}
		sum, err := store.Get(ctx, res.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		return sum
	}
	wantOwn := func(name string, sum session.Summary, want string) {
		t.Helper()
		rec, err := store.ContextStrict(ctx, sum.ID)
		if err != nil {
			t.Fatal(err)
		}
		if own, known := sum.OwnPermissionChoice(); !known || own != want || rec.PermissionMode != want {
			t.Fatalf("%s 自己的权限应为 %q，摘要里是 %q（已知=%v），context 里是 %q", name, want, own, known, rec.PermissionMode)
		}
	}
	wantOwn("派生会话", launch(LaunchRequest{Kind: "spawn", Title: "派生"}), "ask")
	withHistory := launch(LaunchRequest{Kind: "spawn", Title: "带历史派生", ForkFromSessionID: source.ID})
	wantOwn("带历史的派生会话", withHistory, "ask")
	if rec, err := store.ContextStrict(ctx, withHistory.ID); err != nil || rec.State.RoleID != "role-keep" || withHistory.MessageCount != 1 {
		t.Fatalf("历史和上下文应照常带过来：%+v messages=%d err=%v", rec.State, withHistory.MessageCount, err)
	}
	wantOwn("真子会话", launch(LaunchRequest{Kind: "subagent", Title: "子智能体"}), "")
}
