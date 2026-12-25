package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/sqlitedb"
)

func TestNativeUIStatesExportBackupAndHardening(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "v5.db")
	store, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open 失败：%v", err)
	}

	s1, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("Create s1 失败：%v", err)
	}
	s2, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("Create s2 失败：%v", err)
	}

	// 1. 载荷体积超过 512 KiB 必须拒绝。
	oversized := json.RawMessage(`"` + strings.Repeat("a", MaxNativeUIStateBytes) + `"`)
	if err := store.SaveNativeUIState(ctx, s1.ID, "big", oversized); !errors.Is(err, ErrNativeUIStateTooLarge) {
		t.Fatalf("超大载荷应返回 ErrNativeUIStateTooLarge，got=%v", err)
	}

	// 2. 单调时间戳保护：较旧时间戳写入不可覆盖较新记录。
	if err := store.saveNativeUIStateAt(ctx, s1.ID, "block-a", json.RawMessage(`{"v":2}`), 2000); err != nil {
		t.Fatalf("写入新版本失败：%v", err)
	}
	if err := store.saveNativeUIStateAt(ctx, s1.ID, "block-a", json.RawMessage(`{"v":1}`), 1500); err != nil {
		t.Fatalf("旧时间戳写入不应报 SQL 错误：%v", err)
	}
	loaded, err := store.LoadNativeUIStates(ctx, s1.ID)
	if err != nil || string(loaded["block-a"]) != `{"v":2}` {
		t.Fatalf("旧时间戳不得覆盖新状态：got=%q err=%v", string(loaded["block-a"]), err)
	}
	// 相等或更大时间戳允许更新。
	if err := store.saveNativeUIStateAt(ctx, s1.ID, "block-a", json.RawMessage(`{"v":3}`), 2000); err != nil {
		t.Fatalf("同时间戳更新失败：%v", err)
	}
	if err := store.saveNativeUIStateAt(ctx, s2.ID, "block-other", json.RawMessage(`{"other":true}`), 2100); err != nil {
		t.Fatalf("写入 s2 状态失败：%v", err)
	}

	// 3. 单会话 SQLite 导出必须包含该会话的 native_ui_states 且隔离其它会话。
	singlePath := filepath.Join(dir, "single.db")
	if err := store.ExportSessionSQLite(ctx, s1.ID, singlePath); err != nil {
		t.Fatalf("ExportSessionSQLite 失败：%v", err)
	}
	singleStore, err := Open(ctx, singlePath)
	if err != nil {
		t.Fatalf("打开单会话导出库失败：%v", err)
	}
	singleStates, err := singleStore.LoadNativeUIStates(ctx, s1.ID)
	if err != nil || string(singleStates["block-a"]) != `{"v":3}` {
		t.Fatalf("单会话导出丢失 native_ui_states：got=%+v err=%v", singleStates, err)
	}
	otherStates, err := singleStore.LoadNativeUIStates(ctx, s2.ID)
	_ = singleStore.Close()
	if err != nil || len(otherStates) != 0 {
		t.Fatalf("单会话导出不应混入其它会话状态：got=%+v err=%v", otherStates, err)
	}

	// 4. 整库热备（sqlitedb.Engine.Backup / VacuumIntoBackup）必须完整复制 native_ui_states。
	memBakPath := filepath.Join(dir, "mem-fallback.db")
	if err := store.eng.Backup(ctx, memBakPath); err != nil {
		t.Fatalf("Backup 失败：%v", err)
	}
	memStore, err := Open(ctx, memBakPath)
	if err != nil {
		t.Fatalf("打开降级热备库失败：%v", err)
	}
	gotS1, err := memStore.LoadNativeUIStates(ctx, s1.ID)
	gotS2, err2 := memStore.LoadNativeUIStates(ctx, s2.ID)
	_ = memStore.Close()
	if err != nil || err2 != nil || string(gotS1["block-a"]) != `{"v":3}` || string(gotS2["block-other"]) != `{"other":true}` {
		t.Fatalf("降级热备丢失 native_ui_states：s1=%+v s2=%+v err=%v/%v", gotS1, gotS2, err, err2)
	}

	// 5. 同毫秒写入超过 200 条时按 (updated_at DESC, rowid DESC) 稳定淘汰最早记录。
	sCap, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("Create sCap 失败：%v", err)
	}
	const total = MaxNativeUIStatesPerSession + 5
	for i := 0; i < total; i++ {
		key := fmt.Sprintf("k-%03d", i)
		val := json.RawMessage(fmt.Sprintf(`{"i":%d}`, i))
		if err := store.saveNativeUIStateAt(ctx, sCap.ID, key, val, 5000); err != nil {
			t.Fatalf("写入第 %d 条状态失败：%v", i, err)
		}
	}
	capStates, err := store.LoadNativeUIStates(ctx, sCap.ID)
	if err != nil {
		t.Fatalf("LoadNativeUIStates sCap 失败：%v", err)
	}
	if len(capStates) != MaxNativeUIStatesPerSession {
		t.Fatalf("淘汰后条目数应为 %d，got=%d", MaxNativeUIStatesPerSession, len(capStates))
	}
	for i := 0; i < 5; i++ {
		if _, ok := capStates[fmt.Sprintf("k-%03d", i)]; ok {
			t.Fatalf("最早条目 k-%03d 应被稳定淘汰", i)
		}
	}
	for i := 5; i < total; i++ {
		if _, ok := capStates[fmt.Sprintf("k-%03d", i)]; !ok {
			t.Fatalf("最新条目 k-%03d 不应被淘汰", i)
		}
	}

	// 6. Store 关闭后读写均返回错误。
	if err := store.Close(); err != nil {
		t.Fatalf("Close 失败：%v", err)
	}
	if err := store.SaveNativeUIState(ctx, s1.ID, "after-close", json.RawMessage(`{}`)); err == nil {
		t.Fatalf("关闭后 SaveNativeUIState 必须返回错误")
	}
	if _, err := store.LoadNativeUIStates(ctx, s1.ID); err == nil {
		t.Fatalf("关闭后 LoadNativeUIStates 必须返回错误")
	}
	if err := store.ClearNativeUIStates(ctx, s1.ID); err == nil {
		t.Fatalf("关闭后 ClearNativeUIStates 必须返回错误")
	}
}

func TestCollectMemoryExportStatementsSkipsMissingNativeUIStates(t *testing.T) {
	ctx := context.Background()
	raw, err := sqlite.Open(ctx, ":memory:", sqlite.OpenOptions{})
	if err != nil {
		t.Fatalf("打开内存库失败：%v", err)
	}
	defer func() { _ = raw.Close() }()
	if _, err := raw.Query(ctx, `CREATE TABLE sessions (id TEXT PRIMARY KEY, updated_at INTEGER NOT NULL, summary TEXT NOT NULL, context TEXT)`); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := raw.Execute(ctx, `INSERT INTO sessions (id, updated_at, summary) VALUES ('s1', 1, '{"id":"s1"}')`); err != nil {
		t.Fatalf("插入失败：%v", err)
	}
	bakPath := filepath.Join(t.TempDir(), "legacy-mem-bak.db")
	if err := sqlitedb.VacuumIntoBackup(ctx, raw, bakPath); err != nil {
		t.Fatalf("无 native_ui_states 表的旧内存库热备应成功：err=%v", err)
	}
	bakDB, err := sqlite.Open(ctx, bakPath, sqlite.OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("打开旧内存库热备失败：%v", err)
	}
	defer func() { _ = bakDB.Close() }()
	rows, err := bakDB.Query(ctx, "SELECT id FROM sessions")
	if err != nil || len(rows.Values) != 1 || sqlitedb.RowOf(rows.Values[0]).String(0) != "s1" {
		t.Fatalf("旧内存库热备内容异常：rows=%+v err=%v", rows.Values, err)
	}
}

func TestTruncateFromPrunesNativeUIStates(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "truncate-ui.db"))
	if err != nil {
		t.Fatalf("Open 失败：%v", err)
	}
	defer func() { _ = store.Close() }()

	s1, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"u0", "a1", "a2"} {
		if err := store.Append(ctx, s1.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: text}}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, kv := range [][2]string{
		{"seq:0:idx:1", `{"values":{"n":1}}`},
		{"seq:1:idx:2", `{"values":{"n":8}}`},
		{"seq:2:idx:3", `{"values":{"n":9}}`},
		{"legacy-block", `{"values":{"keep":true}}`},
	} {
		if err := store.SaveNativeUIState(ctx, s1.ID, kv[0], json.RawMessage(kv[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SaveNativeUIState(ctx, s2.ID, "seq:2:idx:1", json.RawMessage(`{"values":{"other":1}}`)); err != nil {
		t.Fatal(err)
	}

	if _, err := store.TruncateFrom(ctx, s1.ID, 1); err != nil {
		t.Fatalf("TruncateFrom(1) 失败：%v", err)
	}
	states1, err := store.LoadNativeUIStates(ctx, s1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := states1["seq:0:idx:1"]; !ok {
		t.Fatalf("seq:0:idx:1 应保留，got=%v", states1)
	}
	if _, ok := states1["legacy-block"]; !ok {
		t.Fatalf("非 seq: 键应保留，got=%v", states1)
	}
	if _, ok := states1["seq:1:idx:2"]; ok {
		t.Fatalf("seq:1:idx:2 应被删除，got=%v", states1)
	}
	if _, ok := states1["seq:2:idx:3"]; ok {
		t.Fatalf("seq:2:idx:3 应被删除，got=%v", states1)
	}
	states2, err := store.LoadNativeUIStates(ctx, s2.ID)
	if err != nil || len(states2) != 1 {
		t.Fatalf("其他会话 s2 状态不应受影响：got=%v err=%v", states2, err)
	}

	// 验证 fromSeq=0 删除剩余 seq: 键，仍保留非 seq: 键。
	if _, err := store.TruncateFrom(ctx, s1.ID, 0); err != nil {
		t.Fatalf("TruncateFrom(0) 失败：%v", err)
	}
	states0, err := store.LoadNativeUIStates(ctx, s1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := states0["seq:0:idx:1"]; ok {
		t.Fatalf("TruncateFrom(0) 后 seq:0:idx:1 应被删除，got=%v", states0)
	}
	if _, ok := states0["legacy-block"]; !ok {
		t.Fatalf("TruncateFrom(0) 后非 seq: 键应保留，got=%v", states0)
	}
}
