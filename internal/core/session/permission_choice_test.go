// permission_choice_test.go 验证会话自己的权限选择在 context 与摘要两处始终一致，以及旧数据补齐、降级后纠正和损坏数据的处理。
package session

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/sqlitedb"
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

func execOnSession(t *testing.T, st *Store, sql string, args ...any) {
	t.Helper()
	err := st.eng.ExecWrite(context.Background(), func(rw *sqlitedb.DB) error {
		_, execErr := rw.Execute(context.Background(), sql, args...)
		return execErr
	})
	if err != nil {
		t.Fatal(err)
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

func TestSyncPermissionChoicesFillsLegacyRowsAndFixesDrift(t *testing.T) {
	ctx := context.Background()
	st := openPermissionStore(t)
	newLocked := func(mode string) string {
		t.Helper()
		sum, err := st.CreateWithOptions(ctx, CreateOptions{PermissionChoice: mode})
		if err != nil {
			t.Fatal(err)
		}
		return sum.ID
	}
	legacyLocked, legacyPlain := newLocked("ask"), newLocked("")
	execOnSession(t, st, "UPDATE sessions SET summary = json_remove(summary, '$.permissionChoice')")
	wantStoredChoice(t, st, legacyLocked, "", false)
	wantStoredChoice(t, st, legacyPlain, "", false)

	// 降级回旧版期间，旧版只改 context，摘要停在升级前的较宽选择。
	drifted := newLocked("bypass")
	execOnSession(t, st, "UPDATE sessions SET context = json_set(context, '$.permissionMode', 'ask') WHERE id = ?", drifted)
	corrupt := newLocked("bypass")
	execOnSession(t, st, `UPDATE sessions SET context = '{"permissionMode":"ask"' WHERE id = ?`, corrupt)
	settled := newLocked("auto")

	changed, err := st.SyncPermissionChoices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 4 || changed[legacyLocked] != "ask" || changed[drifted] != "ask" ||
		changed[legacyPlain] != permissionChoiceInherit || changed[corrupt] != "" {
		t.Fatalf("核对结果不对：%v", changed)
	}
	if _, touched := changed[settled]; touched {
		t.Fatal("本来就一致的会话不应被改写")
	}
	wantStoredChoice(t, st, legacyLocked, "ask", true)
	wantStoredChoice(t, st, legacyPlain, "", true)
	wantStoredChoice(t, st, drifted, "ask", true)
	wantStoredChoice(t, st, settled, "auto", true)
	wantStoredChoice(t, st, corrupt, "", false)

	again, err := st.SyncPermissionChoices(ctx)
	if err != nil || len(again) != 0 {
		t.Fatalf("再核对一次不应有改动：%v err=%v", again, err)
	}
}

func TestSyncPermissionChoicesCoversEveryWindow(t *testing.T) {
	ctx := context.Background()
	st := openPermissionStore(t)
	total := permissionChoiceSyncWindow*2 + 3
	for range total {
		if _, err := st.Create(ctx); err != nil {
			t.Fatal(err)
		}
	}
	execOnSession(t, st, "UPDATE sessions SET summary = json_remove(summary, '$.permissionChoice')")
	changed, err := st.SyncPermissionChoices(ctx)
	if err != nil || len(changed) != total {
		t.Fatalf("应补齐全部 %d 个会话，实际 %d，err=%v", total, len(changed), err)
	}
}
