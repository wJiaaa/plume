// context_test.go 验证 sessions.context 列的并发原子更新（-race）与崩溃遗留 running 压缩记录结算。
package session

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/sqlitedb"
)

func TestStoreUpdateContextConcurrentRace(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	s, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	const workers = 8
	var wg sync.WaitGroup
	errCh := make(chan error, workers*3)
	for i := 0; i < workers; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			runID := fmt.Sprintf("run-%d", idx)
			if err := st.UpdateContext(ctx, s.ID, func(cur *ContextRecord) {
				cur.Runs = append(cur.Runs, CompactionRun{ID: runID, Status: "done", AfterSeq: idx})
			}); err != nil {
				errCh <- err
			}
			if err := st.UpdateContext(ctx, s.ID, func(cur *ContextRecord) {
				cur.Withheld = append(cur.Withheld, fmt.Sprintf("tu-%d", idx))
			}); err != nil {
				errCh <- err
			}
			if idx == 0 {
				if err := st.UpdateContext(ctx, s.ID, func(cur *ContextRecord) {
					cur.Estimate = &ContextEstimate{SystemPrompt: 500, Messages: 1200}
				}); err != nil {
					errCh <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatalf("并发 UpdateContext 不应报错: %v", e)
	}

	got, err := st.Context(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Runs) != workers {
		t.Fatalf("并发追加 Runs 应完整保留 %d 条不丢失，got=%d", workers, len(got.Runs))
	}
	if len(got.Withheld) != workers {
		t.Fatalf("并发追加 Withheld 应完整保留 %d 条不丢失，got=%d", workers, len(got.Withheld))
	}
	if got.Estimate == nil || got.Estimate.SystemPrompt != 500 || got.Estimate.Messages != 1200 {
		t.Fatalf("并发写入 Estimate 应完整保留，got=%+v", got.Estimate)
	}
}

func TestStoreSettleStaleCompactionRuns(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	s, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = st.UpdateContext(ctx, s.ID, func(cur *ContextRecord) {
		cur.Runs = []CompactionRun{
			{ID: "done-1", Status: "done", AfterSeq: 2},
			{ID: "stale-running", Status: "running", AfterSeq: 5},
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := st.SettleStaleCompactionRuns(ctx); err != nil {
		t.Fatalf("SettleStaleCompactionRuns 失败: %v", err)
	}
	got, err := st.Context(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Runs) != 2 || got.Runs[0].Status != "done" || got.Runs[1].Status != "cancelled" {
		t.Fatalf("遗留 running 应转为 cancelled 且保留已完成项，got=%+v", got.Runs)
	}
}

func TestStoreDemoteSteeredOrderForkRemapAndAtomicRejectOnTruncate(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	s, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// 1. 多条 Steered 洗白顺序：moveToTail=false 保持 [S1, S2, N1]，moveToTail=true 精确变为 [N1, S1, S2]。
	_, _ = st.PushSteered(ctx, s.ID, QueueItem{ID: "S1", Text: "插话1"})
	_, _ = st.PushSteered(ctx, s.ID, QueueItem{ID: "S2", Text: "插话2"})
	_, _ = st.Enqueue(ctx, s.ID, QueueItem{ID: "N1", Text: "普通1"})

	if err := st.DemoteSteered(ctx, s.ID, false); err != nil {
		t.Fatal(err)
	}
	qHead, err := st.ListQueue(ctx, s.ID)
	if err != nil || len(qHead) != 3 || qHead[0].ID != "S1" || qHead[1].ID != "S2" || qHead[2].ID != "N1" || qHead[0].Steered || qHead[1].Steered {
		t.Fatalf("moveToTail=false 应保原序 [S1, S2, N1] 且全部洗白，got=%+v err=%v", qHead, err)
	}

	_ = st.PromoteQueueItem(ctx, s.ID, "S1", true)
	_ = st.PromoteQueueItem(ctx, s.ID, "S2", true)
	if err := st.DemoteSteered(ctx, s.ID, true); err != nil {
		t.Fatal(err)
	}
	qTail, err := st.ListQueue(ctx, s.ID)
	if err != nil || len(qTail) != 3 || qTail[0].ID != "N1" || qTail[1].ID != "S1" || qTail[2].ID != "S2" || qTail[1].Steered || qTail[2].Steered {
		t.Fatalf("moveToTail=true 应保原序移至队尾 [N1, S1, S2] 且全部洗白，got=%+v err=%v", qTail, err)
	}

	// 2. 非连续真实 Record.Seq 经 Fork 重编号后，CompactionRun.AfterSeq 精确重映射到新序号 0..N-1。
	seq0, _ := st.AppendReturningSeq(ctx, s.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "m0"}}, Timestamp: 100})
	seq1, _ := st.AppendReturningSeq(ctx, s.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "m1"}}, Timestamp: 200})
	_, _ = st.AppendReturningSeq(ctx, s.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "m2"}}, Timestamp: 300})
	// 人为制造非 0 起步跳号（删除 seq0 或增大 seq），模拟真实数据库 seq != 切片下标。
	if err := st.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, err := rw.Execute(ctx, "UPDATE records SET seq = seq + 5 WHERE session_id = ?", s.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_ = st.UpdateContext(ctx, s.ID, func(cur *ContextRecord) {
		cur.Runs = []CompactionRun{{ID: "run-remap", Status: "done", AfterSeq: seq1 + 5, AfterStamp: 200}}
	})
	forked, err := st.Fork(ctx, s.ID, seq1+5)
	if err != nil {
		t.Fatal(err)
	}
	fCtx, err := st.Context(ctx, forked.ID)
	if err != nil || len(fCtx.Runs) != 1 || fCtx.Runs[0].AfterSeq != 1 {
		t.Fatalf("Fork 重编号后 AfterSeq 应由 %d 精确重映射为 1，got=%+v err=%v", seq1+5, fCtx.Runs, err)
	}
	_ = seq0

	// 3. AppendCompactionAtomic 在并发 TruncateFrom 截断历史后拒绝过期压缩结果脏写。
	preTruncCtx, err := st.Context(ctx, forked.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.TruncateFrom(ctx, forked.ID, 1); err != nil {
		t.Fatal(err)
	}
	applied, err := st.AppendCompactionAtomic(ctx, forked.ID, CompactionBaseline{
		CompactionCount: 0,
		LastCompactedAt: 0,
		HistoryRevision: preTruncCtx.State.HistoryRevision,
		RevocationGen:   preTruncCtx.State.RevocationGen,
		RecordCount:     2,
	}, CompactionCommit{
		Entry:    CompactionEntry{At: 999, KeptFrom: 1, KeptStamp: 200},
		Run:      CompactionRun{ID: "stale-idle", Status: "done", AfterSeq: 0},
		Estimate: &ContextEstimate{Messages: 100},
	})
	if err != nil || applied {
		t.Fatalf("会话已被截断后 AppendCompactionAtomic 必须原子拒绝过期压缩结果，applied=%v err=%v", applied, err)
	}

	// 4. AppendCompactionAtomic 在并发隐私撤销（RevocationGen 递增）后拒绝过期压缩摘要提交，防止复活已删记忆。
	revSess, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.AppendReturningSeq(ctx, revSess.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "m0"}}, Timestamp: 100})
	_, _ = st.AppendReturningSeq(ctx, revSess.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "m1"}}, Timestamp: 200})
	baseRec, err := st.Context(ctx, revSess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeContextPrivacy(ctx, revSess.ID, nil, ""); err != nil {
		t.Fatal(err)
	}
	appliedRev, err := st.AppendCompactionAtomic(ctx, revSess.ID, CompactionBaseline{
		CompactionCount: len(baseRec.Compactions),
		HistoryRevision: baseRec.State.HistoryRevision,
		RevocationGen:   baseRec.State.RevocationGen,
		RecordCount:     2,
	}, CompactionCommit{
		Entry:    CompactionEntry{At: 1001, KeptFrom: 1, KeptStamp: 200},
		Run:      CompactionRun{ID: "stale-rev", Status: "done", AfterSeq: 0},
		Estimate: &ContextEstimate{Messages: 50},
	})
	if err != nil || appliedRev {
		t.Fatalf("并发隐私撤销后 AppendCompactionAtomic 必须拒绝提交过期压缩，applied=%v err=%v", appliedRev, err)
	}
}

func TestContextEstimateWindowTokensPersistence(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	s, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// 零值时应省略 windowTokens 字段，保持向后兼容。
	zeroRaw, err := json.Marshal(ContextEstimate{Messages: 320})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(zeroRaw), "windowTokens") {
		t.Fatalf("WindowTokens 为 0 时应由 omitempty 省略，got=%s", zeroRaw)
	}

	// 正整数窗口上限应准确落盘并读回。
	if err := st.UpdateContext(ctx, s.ID, func(cur *ContextRecord) {
		cur.Estimate = &ContextEstimate{Messages: 4096, WindowTokens: 1048576}
	}); err != nil {
		t.Fatal(err)
	}
	got, err := st.Context(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Estimate == nil || got.Estimate.Messages != 4096 || got.Estimate.WindowTokens != 1048576 {
		t.Fatalf("WindowTokens 落盘读回不匹配，got=%+v", got.Estimate)
	}
}

func TestForkAndTruncateAdvanceContextStateAndResetEngineBinding(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	s, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	_, err = st.AppendReturningSeq(ctx, s.ID, llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: "turn 1"}},
		Timestamp: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	seq1, err := st.AppendReturningSeq(ctx, s.ID, llm.Message{
		Role:      llm.RoleAssistant,
		Content:   []llm.Content{{Type: "text", Text: "reply 1"}},
		Timestamp: 2000,
	})
	if err != nil {
		t.Fatal(err)
	}
	seq2, err := st.AppendReturningSeq(ctx, s.ID, llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: "turn 2"}},
		Timestamp: 3000,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 写入旧版遗留 JSON 含已退役的 "prompt" 键与正常 ContextState/EngineBinding：读回必须静默丢弃遗留键并保留结构化状态。
	legacyJSON := `{"prompt":{"head":1000,"sections":[{"id":"memory","text":"DELETED-SECRET-MEM-42"}]},"state":{"epoch":2,"personaPresetId":"coding","roleId":"architect"},"engineBinding":{"engineId":"codex","instanceGeneration":"gen-1","contextEpoch":2}}`
	if err := st.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, e := rw.Execute(ctx, "UPDATE sessions SET context = ? WHERE id = ?", legacyJSON, s.ID)
		return e
	}); err != nil {
		t.Fatal(err)
	}

	// 1. 分叉（Fork）：保留人格/角色绑定，但不继承父会话的外部引擎绑定或遗留冻结 Prompt。
	forked, err := st.Fork(ctx, s.ID, seq1)
	if err != nil {
		t.Fatalf("Fork failed: %v", err)
	}
	forkCtx, err := st.Context(ctx, forked.ID)
	if err != nil {
		t.Fatalf("read forked context: %v", err)
	}
	if forkCtx.State.PersonaPresetID != "coding" || forkCtx.State.RoleID != "architect" || forkCtx.State.Epoch != 0 {
		t.Fatalf("Fork should carry persona/role binding with fresh epoch=0, got=%+v", forkCtx.State)
	}
	if forkCtx.EngineBinding != nil {
		t.Fatalf("Fork must not inherit parent EngineBinding, got=%+v", forkCtx.EngineBinding)
	}
	if raw, _ := json.Marshal(forkCtx); strings.Contains(string(raw), "DELETED-SECRET-MEM-42") {
		t.Fatalf("legacy prompt key must not survive Fork: %s", string(raw))
	}

	// 2. 部分截断（TruncateFrom）：递增 Epoch 与 HistoryRevision，并置 EngineBinding.PendingReset=true。
	if _, err := st.TruncateFrom(ctx, s.ID, seq2); err != nil {
		t.Fatalf("TruncateFrom failed: %v", err)
	}
	truncCtx, err := st.Context(ctx, s.ID)
	if err != nil {
		t.Fatalf("read truncated context: %v", err)
	}
	if truncCtx.State.Epoch != 3 || truncCtx.State.HistoryRevision != 1 {
		t.Fatalf("TruncateFrom must advance Epoch and HistoryRevision, got=%+v", truncCtx.State)
	}
	if truncCtx.EngineBinding == nil || !truncCtx.EngineBinding.PendingReset {
		t.Fatalf("TruncateFrom must mark bound external engine PendingReset=true, got=%+v", truncCtx.EngineBinding)
	}
}

func TestStoreRevokeContextPrivacyAndEngineBindingStateMachine(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	s, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ConfirmEngineBinding(ctx, s.ID, "codex", "gen-1", 0); err != nil {
		t.Fatalf("ConfirmEngineBinding failed: %v", err)
	}

	// 1. 隐私撤销原子推进 RevocationGen/Epoch/PolicyRevision、置 PendingReset=true 并通过 Views 遮蔽工具结果。
	if err := st.RevokeContextPrivacy(ctx, s.ID, []string{"tu-mem-1", " "}, "[memory revoked]"); err != nil {
		t.Fatalf("RevokeContextPrivacy failed: %v", err)
	}
	got, err := st.Context(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State.RevocationGen != 1 || got.State.Epoch != 1 || got.State.PolicyRevision != 1 {
		t.Fatalf("RevokeContextPrivacy must advance RevocationGen/Epoch/PolicyRevision, got=%+v", got.State)
	}
	if got.EngineBinding == nil || !got.EngineBinding.PendingReset {
		t.Fatalf("RevokeContextPrivacy must set EngineBinding.PendingReset=true, got=%+v", got.EngineBinding)
	}
	if len(got.Views["tu-mem-1"]) != 1 || got.Views["tu-mem-1"][0] != "[memory revoked]" || got.ViewsAt <= 0 {
		t.Fatalf("RevokeContextPrivacy must mask revoked tool_result via Views, got=%+v at=%d", got.Views, got.ViewsAt)
	}

	// 2. 用过旧 epoch 确认绑定不得清除 PendingReset；用最新 epoch 确认绑定后才清除 PendingReset。
	staleBind, err := st.ConfirmEngineBinding(ctx, s.ID, "codex", "gen-2", 0)
	if err != nil || !staleBind.PendingReset {
		t.Fatalf("ConfirmEngineBinding with stale epoch must retain PendingReset=true, got=%+v err=%v", staleBind, err)
	}
	freshBind, err := st.ConfirmEngineBinding(ctx, s.ID, "codex", "gen-2", got.State.Epoch)
	if err != nil || freshBind.PendingReset || freshBind.ContextEpoch != got.State.Epoch || freshBind.InstanceGeneration != "gen-2" {
		t.Fatalf("ConfirmEngineBinding with latest epoch must clear PendingReset, got=%+v err=%v", freshBind, err)
	}

	// 3. 策略收紧（tighten=true）推进 Epoch/PolicyRevision 并重新置位 PendingReset。
	stTight, err := st.BumpContextPolicy(ctx, s.ID, true)
	if err != nil || stTight.Epoch != 2 || stTight.PolicyRevision != 2 {
		t.Fatalf("BumpContextPolicy(tighten=true) mismatch: %+v err=%v", stTight, err)
	}
	afterTight, err := st.Context(ctx, s.ID)
	if err != nil || afterTight.EngineBinding == nil || !afterTight.EngineBinding.PendingReset {
		t.Fatalf("BumpContextPolicy(tighten=true) must set PendingReset=true, got=%+v err=%v", afterTight.EngineBinding, err)
	}
}

func TestPermissionTightenAdvancesPolicyRevisionAndEngineReset(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	s, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ConfirmEngineBinding(ctx, s.ID, "codex", "gen-1", 0); err != nil {
		t.Fatalf("ConfirmEngineBinding failed: %v", err)
	}

	// 1. 放宽/设档（tightened=false）：更新 PermissionMode，不递增 PolicyRevision，不置 PendingReset。
	if err := st.SetSessionPermissionMode(ctx, s.ID, "bypass", false); err != nil {
		t.Fatalf("SetSessionPermissionMode(bypass, false) failed: %v", err)
	}
	gotUp, err := st.Context(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotUp.PermissionMode != "bypass" || gotUp.State.PolicyRevision != 0 {
		t.Fatalf("放宽写档应保留 PolicyRevision=0 并落盘 bypass，got=%+v", gotUp)
	}
	if gotUp.EngineBinding == nil || gotUp.EngineBinding.PendingReset {
		t.Fatalf("放宽写档不应置 PendingReset=true，got=%+v", gotUp.EngineBinding)
	}

	// 2. 收紧（tightened=true）：原子更新 PermissionMode、递增 PolicyRevision 并置 EngineBinding.PendingReset=true。
	if err := st.SetSessionPermissionMode(ctx, s.ID, "auto", true); err != nil {
		t.Fatalf("SetSessionPermissionMode(auto, true) failed: %v", err)
	}
	gotDown, err := st.Context(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotDown.PermissionMode != "auto" || gotDown.State.PolicyRevision != 1 {
		t.Fatalf("收紧写档必须递增 PolicyRevision 至 1 并更新为 auto，got=%+v", gotDown)
	}
	if gotDown.EngineBinding == nil || !gotDown.EngineBinding.PendingReset {
		t.Fatalf("收紧写档必须在已绑定外部引擎时置 PendingReset=true，got=%+v", gotDown.EngineBinding)
	}

	// 3. 恢复跟随默认（""）且无外部引擎绑定的新会话：仅更新 PermissionMode，且清空后能准确落盘。
	s2, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSessionPermissionMode(ctx, s2.ID, "bypass", false); err != nil {
		t.Fatal(err)
	}
	if c2, err := st.Context(ctx, s2.ID); err != nil || c2.PermissionMode != "bypass" {
		t.Fatalf("仅设置 PermissionMode 时 IsEmpty 必须为 false 以便落盘，got=%+v err=%v", c2, err)
	}
	if err := st.SetSessionPermissionMode(ctx, s2.ID, "", true); err != nil {
		t.Fatal(err)
	}
	if c2, err := st.Context(ctx, s2.ID); err != nil || c2.PermissionMode != "" || c2.State.PolicyRevision != 1 || c2.EngineBinding != nil {
		t.Fatalf("无绑定会话收紧清空覆盖档位结果异常：got=%+v err=%v", c2, err)
	}
}

func TestForkResetsSessionPermissionViaRemapSeq(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	s, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.AppendReturningSeq(ctx, s.ID, llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: "m0"}},
		Timestamp: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	seq1, err := st.AppendReturningSeq(ctx, s.ID, llm.Message{
		Role:      llm.RoleAssistant,
		Content:   []llm.Content{{Type: "text", Text: "m1"}},
		Timestamp: 2000,
	})
	if err != nil {
		t.Fatal(err)
	}
	seq2, err := st.AppendReturningSeq(ctx, s.ID, llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: "m2"}},
		Timestamp: 3000,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := st.SetSessionPermissionMode(ctx, s.ID, "bypass", false); err != nil {
		t.Fatal(err)
	}

	// 1. Fork（remapSeq=true）：新会话必须重置 PermissionMode 为空（跟随全局默认）。
	forked, err := st.Fork(ctx, s.ID, seq1)
	if err != nil {
		t.Fatalf("Fork failed: %v", err)
	}
	forkCtx, err := st.Context(ctx, forked.ID)
	if err != nil {
		t.Fatal(err)
	}
	if forkCtx.PermissionMode != "" {
		t.Fatalf("Fork（remapSeq=true）必须清空 PermissionMode，got=%q", forkCtx.PermissionMode)
	}

	// 2. TruncateFrom（remapSeq=false）：同会话撤回截断必须保留 PermissionMode（含全部截断为空记录）。
	if _, err := st.TruncateFrom(ctx, s.ID, seq2); err != nil {
		t.Fatalf("TruncateFrom(seq2) failed: %v", err)
	}
	truncCtx, err := st.Context(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if truncCtx.PermissionMode != "bypass" {
		t.Fatalf("同会话部分截断（remapSeq=false）必须保留 PermissionMode=bypass，got=%q", truncCtx.PermissionMode)
	}
	if _, err := st.TruncateFrom(ctx, s.ID, 0); err != nil {
		t.Fatalf("TruncateFrom(0) failed: %v", err)
	}
	emptyTruncCtx, err := st.Context(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if emptyTruncCtx.PermissionMode != "bypass" {
		t.Fatalf("同会话全量截断（len(remaining)==0）也必须保留 PermissionMode=bypass，got=%q", emptyTruncCtx.PermissionMode)
	}
}

func TestTurnStopReasonsBatchReadAndCorruptContextTolerance(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	sDone, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sAborted, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sErr, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sEmpty, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sCorrupt, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if err := st.SetTurnStop(ctx, sDone.ID, &TurnStop{Reason: StopReasonDone}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTurnStop(ctx, sAborted.ID, &TurnStop{Reason: StopReasonAborted}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTurnStop(ctx, sErr.ID, &TurnStop{Reason: StopReasonError, Error: "timeout"}); err != nil {
		t.Fatal(err)
	}
	// 注入包含 "stop" 子串的损坏非 JSON 上下文，验证 json_valid 守卫不拖垮整批查询。
	if err := st.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, execErr := rw.Execute(ctx, `UPDATE sessions SET context = '{"stop":broken' WHERE id = ?`, sCorrupt.ID)
		return execErr
	}); err != nil {
		t.Fatal(err)
	}

	got, err := st.TurnStopReasons(ctx, []string{"", sDone.ID, sDone.ID, sAborted.ID, sErr.ID, sEmpty.ID, sCorrupt.ID})
	if err != nil {
		t.Fatalf("TurnStopReasons failed: %v", err)
	}
	if got[sDone.ID] != StopReasonDone || got[sAborted.ID] != StopReasonAborted || got[sErr.ID] != StopReasonError {
		t.Fatalf("unexpected stop reasons: %+v", got)
	}
	if _, exists := got[sEmpty.ID]; exists {
		t.Fatalf("empty context session must not appear in stop reasons: %+v", got)
	}
	if _, exists := got[sCorrupt.ID]; exists {
		t.Fatalf("corrupt context session must be skipped cleanly: %+v", got)
	}
}

func TestCorruptContextBlocksWritePathsAndPreservesRawColumn(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	s, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendReturningSeq(ctx, s.ID, llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: "m0"}},
		Timestamp: 1000,
	}); err != nil {
		t.Fatal(err)
	}
	seq1, err := st.AppendReturningSeq(ctx, s.ID, llm.Message{
		Role:      llm.RoleAssistant,
		Content:   []llm.Content{{Type: "text", Text: "m1"}},
		Timestamp: 2000,
	})
	if err != nil {
		t.Fatal(err)
	}

	const corruptRaw = `{"withheld":["tu-secret"],"pendingStopFailure":{"turnId":"t1"},"runs":[{"status":"running"`
	if err := st.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, e := rw.Execute(ctx, "UPDATE sessions SET context = ? WHERE id = ?", corruptRaw, s.ID)
		return e
	}); err != nil {
		t.Fatal(err)
	}

	assertRawIntact := func(action string) {
		t.Helper()
		var gotRaw string
		if err := st.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
			rows, qerr := ro.Query(ctx, "SELECT context FROM sessions WHERE id = ?", s.ID)
			if qerr != nil {
				return qerr
			}
			gotRaw = sqlitedb.RowOf(rows.Values[0]).String(0)
			return nil
		}); err != nil {
			t.Fatalf("%s 后读取原始 context 失败: %v", action, err)
		}
		if gotRaw != corruptRaw {
			t.Fatalf("%s 覆写了损坏的 context 原列: got=%q want=%q", action, gotRaw, corruptRaw)
		}
	}

	if err := st.UpdateContext(ctx, s.ID, func(cur *ContextRecord) { cur.PlanMode = true }); err == nil {
		t.Fatal("UpdateContext 遇损坏 context 必须报错拒绝覆写")
	}
	assertRawIntact("UpdateContext")

	if err := st.SetTurnStop(ctx, s.ID, &TurnStop{Reason: StopReasonDone}); err == nil {
		t.Fatal("SetTurnStop 遇损坏 context 必须报错拒绝覆写")
	}
	assertRawIntact("SetTurnStop")

	if err := st.ClearRecoveredStopFailure(ctx, s.ID, "t1"); err == nil {
		t.Fatal("ClearRecoveredStopFailure 遇损坏 context 必须报错拒绝覆写")
	}
	assertRawIntact("ClearRecoveredStopFailure")

	if applied, err := st.AppendCompactionAtomic(ctx, s.ID, CompactionBaseline{RecordCount: 2}, CompactionCommit{
		Entry: CompactionEntry{At: 999, KeptFrom: 1, KeptStamp: 2000},
		Run:   CompactionRun{ID: "r1", Status: "done", AfterSeq: 0},
	}); err == nil || applied {
		t.Fatalf("AppendCompactionAtomic 遇损坏 context 必须报错拒绝覆写: applied=%v err=%v", applied, err)
	}
	assertRawIntact("AppendCompactionAtomic")

	if _, err := st.TruncateFrom(ctx, s.ID, seq1); err == nil {
		t.Fatal("TruncateFrom 遇损坏 context 必须报错拒绝覆写")
	}
	assertRawIntact("TruncateFrom")

	if _, err := st.Fork(ctx, s.ID, seq1); err == nil {
		t.Fatal("Fork 遇损坏 context 必须报错避免丢失隐私与压缩上下文")
	}
	assertRawIntact("Fork")

	if _, err := st.ContextStrict(ctx, s.ID); err == nil {
		t.Fatal("ContextStrict 遇损坏 context 必须返回解码错误")
	}
	if got, err := st.Context(ctx, s.ID); err != nil || !got.IsEmpty() {
		t.Fatalf("只读 Context 遇损坏列应安全降级为空记录: got=%+v err=%v", got, err)
	}
	assertRawIntact("ContextStrict/Context")

	// 冷启动批扫与只读读取应安全跳过损坏行而不覆写原列。
	if err := st.SettleStaleCompactionRuns(ctx); err != nil {
		t.Fatalf("SettleStaleCompactionRuns 应跳过损坏会话而不失败: %v", err)
	}
	assertRawIntact("SettleStaleCompactionRuns")

	if claimed, err := st.TakeRecoveredStopFailures(ctx); err != nil || len(claimed) != 0 {
		t.Fatalf("TakeRecoveredStopFailures 应跳过损坏会话: claimed=%+v err=%v", claimed, err)
	}
	assertRawIntact("TakeRecoveredStopFailures")
}
