// permission_choice_test.go 验证会话自己的权限选择在 context 与摘要两处始终一致，以及新建/分叉携带语义。
package session

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"plume/internal/core/llm"
)

func openPermissionStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("打开会话库失败：%v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// wantStoredChoice 同时核对摘要投影与 context 里的权威值，两者必须说的是同一件事。
func wantStoredChoice(t *testing.T, st *Store, sessionID, wantChoice string, wantKnown bool) {
	t.Helper()
	ctx := context.Background()
	sum, err := st.Get(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if choice, known := sum.OwnPermissionChoice(); choice != wantChoice || known != wantKnown {
		t.Fatalf("摘要里的选择应为 %q（已知=%v），实际 %q（已知=%v）", wantChoice, wantKnown, choice, known)
	}
	if !wantKnown {
		return
	}
	rec, err := st.ContextStrict(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.PermissionMode != wantChoice {
		t.Fatalf("context 里的选择应为 %q，实际 %q", wantChoice, rec.PermissionMode)
	}
}

func TestPermissionChoiceStaysInStepWithContext(t *testing.T) {
	ctx := context.Background()
	st := openPermissionStore(t)
	sum, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantStoredChoice(t, st, sum.ID, "", true)

	if err := st.SetSessionPermissionMode(ctx, sum.ID, "ask", true); err != nil {
		t.Fatal(err)
	}
	wantStoredChoice(t, st, sum.ID, "ask", true)

	// 其他字段的更新、改名和截断历史都不能把选择弄丢。
	if err := st.UpdateContext(ctx, sum.ID, func(cur *ContextRecord) { cur.PlanMode = true }); err != nil {
		t.Fatal(err)
	}
	if err := st.Append(ctx, sum.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "你好"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Rename(ctx, sum.ID, "改过名"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.TruncateFrom(ctx, sum.ID, 0); err != nil {
		t.Fatal(err)
	}
	wantStoredChoice(t, st, sum.ID, "ask", true)

	// 经通用上下文写入口改权限（计划交接走这里）同样要带上摘要。
	if err := st.UpdateContext(ctx, sum.ID, func(cur *ContextRecord) { cur.PermissionMode = "auto" }); err != nil {
		t.Fatal(err)
	}
	wantStoredChoice(t, st, sum.ID, "auto", true)
	if err := st.SetSessionPermissionMode(ctx, sum.ID, "", false); err != nil {
		t.Fatal(err)
	}
	wantStoredChoice(t, st, sum.ID, "", true)
}

func TestNewSessionCarriesPermissionChoice(t *testing.T) {
	ctx := context.Background()
	st := openPermissionStore(t)
	created, err := st.CreateWithOptions(ctx, CreateOptions{Title: "建时就锁好", PermissionChoice: "ask"})
	if err != nil {
		t.Fatal(err)
	}
	wantStoredChoice(t, st, created.ID, "ask", true)

	plainFork, err := st.Fork(ctx, created.ID, -1)
	if err != nil {
		t.Fatal(err)
	}
	wantStoredChoice(t, st, plainFork.ID, "", true)
	lockedFork, err := st.ForkWithPermission(ctx, created.ID, -1, "ask")
	if err != nil {
		t.Fatal(err)
	}
	wantStoredChoice(t, st, lockedFork.ID, "ask", true)

	// 建会话参数会从插件请求里解码，权限选择不能从那里进来。
	var opts CreateOptions
	if err := json.Unmarshal([]byte(`{"Title":"外部请求","PermissionChoice":"bypass","permissionChoice":"bypass"}`), &opts); err != nil {
		t.Fatal(err)
	}
	if opts.Title != "外部请求" || opts.PermissionChoice != "" {
		t.Fatalf("外部请求不应能指定会话自己的权限选择：%+v", opts)
	}
	if lockedFork.Equal(func() Summary { other := lockedFork; other.PermissionChoice = "inherit"; return other }()) {
		t.Fatal("权限选择不同的两条摘要不应判等")
	}
}
