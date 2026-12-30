// context_integrity_test.go 验证 sessions.context 损坏防覆写、压缩视图与隐私撤销原子一致性及未来版本错误透传。
package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/sqlitedb"
)

func TestUpdateContextRejectsCorruptJSONWithoutOverwriting(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "corrupt-context.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	sum, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const rawCorrupt = `{"compactions":[{"at":123}],"state":{"revocationGen":4`
	if err := st.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, execErr := rw.Execute(ctx, "UPDATE sessions SET context = ? WHERE id = ?", rawCorrupt, sum.ID)
		return execErr
	}); err != nil {
		t.Fatal(err)
	}

	// 只读 Context() 保持容错返回空记录，不阻塞界面加载。
	readRec, err := st.Context(ctx, sum.ID)
	if err != nil || !readRec.IsEmpty() {
		t.Fatalf("read-only Context() should tolerate corrupt JSON, got rec=%+v err=%v", readRec, err)
	}

	// 写路径 UpdateContext 与 SetTurnStop 必须报错并保留磁盘原始内容，绝不抹除。
	if err := st.UpdateContext(ctx, sum.ID, func(cur *ContextRecord) {
		cur.PlanMode = true
	}); err == nil {
		t.Fatal("UpdateContext must reject corrupt sessions.context instead of overwriting")
	}
	if err := st.SetTurnStop(ctx, sum.ID, &TurnStop{Reason: StopReasonDone}); err == nil {
		t.Fatal("SetTurnStop must reject corrupt sessions.context instead of overwriting")
	}

	row, ok, err := st.eng.QueryRowRO(ctx, "SELECT context FROM sessions WHERE id = ?", sum.ID)
	if err != nil || !ok || row.String(0) != rawCorrupt {
		t.Fatalf("corrupt sessions.context was altered: ok=%v err=%v got=%q", ok, err, row.String(0))
	}
}

func TestAppendCompactionAtomicCommitsViewsAndGuardsRevocationGen(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "compaction-views.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	// 1. RevocationGen 一致时，压缩条目与剪枝 Views 在同一写锁内原子落盘。
	s1, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.AppendReturningSeq(ctx, s1.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "m0"}}, Timestamp: 100})
	_, _ = st.AppendReturningSeq(ctx, s1.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "m1"}}, Timestamp: 200})

	applied, err := st.AppendCompactionAtomic(ctx, s1.ID, CompactionBaseline{RecordCount: 2}, CompactionCommit{
		Entry:        CompactionEntry{At: 500, KeptFrom: 1, KeptStamp: 200},
		Run:          CompactionRun{ID: "cmp-ok", Status: "done", AfterSeq: 0},
		Estimate:     &ContextEstimate{Messages: 42},
		ViewsChanged: true,
		Views:        map[string][]string{"tu-pruned": {"[pruned]"}},
		ViewsAt:      500,
	})
	if err != nil || !applied {
		t.Fatalf("AppendCompactionAtomic failed: applied=%v err=%v", applied, err)
	}
	got1, err := st.Context(ctx, s1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got1.Compactions) != 1 || got1.ViewsAt != 500 || len(got1.Views["tu-pruned"]) != 1 || got1.Views["tu-pruned"][0] != "[pruned]" {
		t.Fatalf("expected atomic compaction + views commit, got=%+v", got1)
	}

	// 2. 并发隐私撤销推进 RevocationGen 并写入遮蔽 Views 后，过期压缩提交被整批拒绝，遮蔽 Views 完好保留。
	s2, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.AppendReturningSeq(ctx, s2.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "m0"}}, Timestamp: 100})
	_, _ = st.AppendReturningSeq(ctx, s2.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "m1"}}, Timestamp: 200})
	baseRec, err := st.Context(ctx, s2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeContextPrivacy(ctx, s2.ID, []string{"tu-secret"}, "[privacy revoked]"); err != nil {
		t.Fatal(err)
	}

	applied2, err := st.AppendCompactionAtomic(ctx, s2.ID, CompactionBaseline{
		CompactionCount: len(baseRec.Compactions),
		HistoryRevision: baseRec.State.HistoryRevision,
		RevocationGen:   baseRec.State.RevocationGen,
		RecordCount:     2,
	}, CompactionCommit{
		Entry:        CompactionEntry{At: 600, KeptFrom: 1, KeptStamp: 200},
		Run:          CompactionRun{ID: "cmp-stale", Status: "done", AfterSeq: 0},
		ViewsChanged: true,
		Views:        map[string][]string{"tu-other": {"[stale-pruned]"}},
		ViewsAt:      600,
	})
	if err != nil || applied2 {
		t.Fatalf("stale compaction after privacy revocation must be rejected: applied=%v err=%v", applied2, err)
	}
	got2, err := st.Context(ctx, s2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got2.Compactions) != 0 {
		t.Fatalf("rejected compaction must not persist entry: %+v", got2.Compactions)
	}
	if len(got2.Views["tu-secret"]) != 1 || got2.Views["tu-secret"][0] != "[privacy revoked]" {
		t.Fatalf("privacy revocation mask in Views must survive rejected compaction: %+v", got2.Views)
	}
	if _, leaked := got2.Views["tu-other"]; leaked {
		t.Fatalf("rejected compaction views must not be written: %+v", got2.Views)
	}
}

func TestOpenFutureSchemaSurfacesDiskVersion(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "future-disk-ver.db")
	rawDB, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	futureVer := CurrentSchemaVersion + 5
	if _, err := rawDB.Query(ctx, fmt.Sprintf("PRAGMA user_version = %d", futureVer)); err != nil {
		_ = rawDB.Close()
		t.Fatal(err)
	}
	_ = rawDB.Close()

	_, err = Open(ctx, dbPath)
	if !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("expected ErrSchemaTooNew, got %v", err)
	}
	wantToken := fmt.Sprintf("v%d", futureVer)
	if !strings.Contains(err.Error(), wantToken) || strings.Contains(err.Error(), "v0") {
		t.Fatalf("future schema error should surface disk version %s (not v0), got %q", wantToken, err.Error())
	}
}
