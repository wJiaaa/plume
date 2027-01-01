// compaction_views_privacy_test.go 验证默认代理插件上下文压缩的剪枝 Views 与并发隐私撤销的原子互斥。
package harness

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/infra/storage/sqlitedb"
)

func TestCompactionViewsCommitAtomicWithPrivacyRevocation(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	seedMessages := func(sessionID string) {
		t.Helper()
		baseTS := time.Now().UnixMilli()
		for i := 0; i < 10; i++ {
			role := llm.RoleUser
			if i%2 == 1 {
				role = llm.RoleAssistant
			}
			if _, err := st.AppendReturningSeq(ctx, sessionID, llm.Message{
				Role:      role,
				Content:   []llm.Content{{Type: "text", Text: strings.Repeat("历史记录片段 ", 80)}},
				Timestamp: baseTS + int64(i*1000),
			}); err != nil {
				t.Fatal(err)
			}
		}
	}

	// 1. 压缩期间并发执行隐私撤销（写入 tu-secret 遮蔽）：压缩与剪枝 Views 必须整体取消，绝不覆盖隐私遮蔽。
	sRevoked, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	seedMessages(sRevoked.ID)

	regRevoked := agent.NewRegistry()
	regRevoked.RegisterPluginHook("p.compact", agent.Hook{
		Name:  "compact-with-views",
		Order: 10,
		BeforeCompact: func(hctx context.Context, _ agent.CompactInput) (agent.CompactSuggestion, error) {
			if err := st.RevokeContextPrivacy(hctx, sRevoked.ID, []string{"tu-secret"}, "[privacy revoked]"); err != nil {
				return agent.CompactSuggestion{}, err
			}
			return agent.CompactSuggestion{
				Handled: true,
				Keep:    6,
				Summary: "## Goal\nstale summary",
				Via:     "hook",
				Views:   map[string][]string{"tu-tail": {"[pruned-by-compaction]"}},
			}, nil
		},
	})
	hRevoked := NewDefaultHarness(agent.NewKernel(st, regRevoked))
	_, err = hRevoked.Compact(ctx, nil, CompactOptions{
		SessionID:    sRevoked.ID,
		WindowTokens: 8000,
		Manual:       true,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on concurrent privacy revocation, got %v", err)
	}
	recRevoked, err := st.Context(ctx, sRevoked.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(recRevoked.Compactions) != 0 {
		t.Fatalf("stale compaction must not persist after concurrent revocation, got %+v", recRevoked.Compactions)
	}
	if len(recRevoked.Views["tu-secret"]) != 1 || recRevoked.Views["tu-secret"][0] != "[privacy revoked]" {
		t.Fatalf("privacy revocation mask must remain intact in Views, got %+v", recRevoked.Views)
	}
	if _, leaked := recRevoked.Views["tu-tail"]; leaked {
		t.Fatalf("aborted compaction views must not overwrite Views, got %+v", recRevoked.Views)
	}

	// 2. 无并发撤销时，压缩条目与 Views 在同一原子写操作内一起落盘。
	sClean, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	seedMessages(sClean.ID)

	regClean := agent.NewRegistry()
	regClean.RegisterPluginHook("p.compact", agent.Hook{
		Name:  "compact-with-views",
		Order: 10,
		BeforeCompact: func(_ context.Context, _ agent.CompactInput) (agent.CompactSuggestion, error) {
			return agent.CompactSuggestion{
				Handled: true,
				Keep:    6,
				Summary: "## Goal\nclean summary",
				Via:     "hook",
				Views:   map[string][]string{"tu-tail": {"[pruned-by-compaction]"}},
			}, nil
		},
	})
	hClean := NewDefaultHarness(agent.NewKernel(st, regClean))
	res, err := hClean.Compact(ctx, nil, CompactOptions{
		SessionID:    sClean.ID,
		WindowTokens: 8000,
		Manual:       true,
	})
	if err != nil || !res.Compacted {
		t.Fatalf("clean compaction with views failed: res=%+v err=%v", res, err)
	}
	recClean, err := st.Context(ctx, sClean.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(recClean.Compactions) != 1 || len(recClean.Views["tu-tail"]) != 1 || recClean.Views["tu-tail"][0] != "[pruned-by-compaction]" {
		t.Fatalf("expected compaction entry and views committed atomically, got %+v", recClean)
	}
}

type countingRichCompactionModel struct {
	calls int
}

func (m *countingRichCompactionModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *countingRichCompactionModel) StreamWithOptions(_ context.Context, _ []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	m.calls++
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "## Goal\nshould not send"}},
		StopReason: llm.StopDone,
	}, nil
}

type plainStreamOnlyModel struct {
	calls int
}

func (m *plainStreamOnlyModel) Stream(_ context.Context, _ []llm.Message, _ func(string)) (llm.Message, error) {
	m.calls++
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "## Goal\nshould not send"}},
		StopReason: llm.StopDone,
	}, nil
}

func seedCompactionHistory(t *testing.T, ctx context.Context, st *session.Store, sessionID string) {
	t.Helper()
	baseTS := time.Now().UnixMilli()
	for i := 0; i < 10; i++ {
		role := llm.RoleUser
		if i%2 == 1 {
			role = llm.RoleAssistant
		}
		if _, err := st.AppendReturningSeq(ctx, sessionID, llm.Message{
			Role:      role,
			Content:   []llm.Content{{Type: "text", Text: strings.Repeat("历史上下文消息片段 ", 100)}},
			Timestamp: baseTS + int64(i*1000),
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCompactionGateEnforcesRevocationAcrossAllModelPaths(t *testing.T) {
	ctx := context.Background()

	// 1. 热缓存 L1 RichModel：在 buildForkCompactionPrefix 编译期后、发包进入 RequestGate.Admit 前撤销隐私，
	// 必须阻断 L1 且禁止降级至 L2/L3/L4（0 次上游模型调用）。
	t.Run("hot_l1_rich_model", func(t *testing.T) {
		st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = st.Close() }()
		s, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		seedCompactionHistory(t, ctx, st, s.ID)

		var k *agent.Kernel
		revoked := false
		reg := agent.NewRegistry()
		reg.RegisterHook(agent.Hook{
			Name: "revoke-before-l1-admit",
			ObserveModelEvents: func(_ context.Context, _ []llm.Message) []prompt.EventInput {
				if !revoked {
					revoked = true
					_ = k.RevokeSessionPrivacy(ctx, s.ID, nil, "")
				}
				return nil
			},
		})
		k = agent.NewKernel(st, reg)
		mdl := &countingRichCompactionModel{}
		res, err := NewDefaultHarness(k).Compact(ctx, mdl, CompactOptions{
			SessionID:    s.ID,
			WindowTokens: 16_000,
			Manual:       true,
			LastReqAt:    time.Now().Add(-30 * time.Second),
		})
		if !errors.Is(err, agent.ErrStaleContextVersion) || !compaction.IsAbort(err) {
			t.Fatalf("L1 隐私撤销竞态应返回不可降级的 ErrStaleContextVersion，got err=%v", err)
		}
		if res.Compacted || mdl.calls != 0 {
			t.Fatalf("L1 门禁拒绝后不得外发模型或降级落盘：compacted=%v calls=%d", res.Compacted, mdl.calls)
		}
	})

	// 2. 冷缓存 L2 RichModel（LastReqAt 为零值跳过 L1）：同样必须经过 RequestGate.Admit 拦截且零降级。
	t.Run("cold_l2_rich_model", func(t *testing.T) {
		st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = st.Close() }()
		s, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		seedCompactionHistory(t, ctx, st, s.ID)

		var k *agent.Kernel
		reg := agent.NewRegistry()
		reg.RegisterPluginHook("p.revoke", agent.Hook{
			Name:  "revoke-before-l2",
			Order: 10,
			BeforeCompact: func(hctx context.Context, _ agent.CompactInput) (agent.CompactSuggestion, error) {
				_ = k.RevokeSessionPrivacy(hctx, s.ID, nil, "")
				return agent.CompactSuggestion{Handled: false}, nil
			},
		})
		k = agent.NewKernel(st, reg)
		mdl := &countingRichCompactionModel{}
		res, err := NewDefaultHarness(k).Compact(ctx, mdl, CompactOptions{
			SessionID:    s.ID,
			WindowTokens: 16_000,
			Manual:       true,
			LastReqAt:    time.Time{},
		})
		if !errors.Is(err, agent.ErrStaleContextVersion) || !compaction.IsAbort(err) {
			t.Fatalf("冷缓存 L2 隐私撤销应返回不可降级的 ErrStaleContextVersion，got err=%v", err)
		}
		if res.Compacted || mdl.calls != 0 {
			t.Fatalf("冷缓存 L2 门禁拒绝后不得外发模型或降级落盘：compacted=%v calls=%d", res.Compacted, mdl.calls)
		}
	})

	// 3. 非 RichModel 压缩路径（仅实现 agent.Model.Stream）：同样必须受 RequestGate.Admit 保护且零降级。
	t.Run("non_rich_model", func(t *testing.T) {
		st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = st.Close() }()
		s, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		seedCompactionHistory(t, ctx, st, s.ID)

		var k *agent.Kernel
		reg := agent.NewRegistry()
		reg.RegisterPluginHook("p.revoke", agent.Hook{
			Name:  "revoke-before-plain",
			Order: 10,
			BeforeCompact: func(hctx context.Context, _ agent.CompactInput) (agent.CompactSuggestion, error) {
				_ = k.RevokeSessionPrivacy(hctx, s.ID, nil, "")
				return agent.CompactSuggestion{Handled: false}, nil
			},
		})
		k = agent.NewKernel(st, reg)
		mdl := &plainStreamOnlyModel{}
		res, err := NewDefaultHarness(k).Compact(ctx, mdl, CompactOptions{
			SessionID:    s.ID,
			WindowTokens: 16_000,
			Manual:       true,
			LastReqAt:    time.Now().Add(-30 * time.Second),
		})
		if !errors.Is(err, agent.ErrStaleContextVersion) || !compaction.IsAbort(err) {
			t.Fatalf("非 RichModel 隐私撤销应返回不可降级的 ErrStaleContextVersion，got err=%v", err)
		}
		if res.Compacted || mdl.calls != 0 {
			t.Fatalf("非 RichModel 门禁拒绝后不得外发模型或降级落盘：compacted=%v calls=%d", res.Compacted, mdl.calls)
		}
	})
}

func TestCorruptSessionContextFailsClosedInCompactAndRunTurn(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "sessions.db")
	st, err := session.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	s, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	seedCompactionHistory(t, ctx, st, s.ID)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	eng, err := sqlitedb.Open(ctx, sqlitedb.Config{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, e := rw.Execute(ctx, "UPDATE sessions SET context = ? WHERE id = ?", `{"views":{"tu-secret":["[revoked]"`, s.ID)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}

	st, err = session.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	k := agent.NewKernel(st, nil)
	h := NewDefaultHarness(k)
	mdl := &countingRichCompactionModel{}

	if res, err := h.Compact(ctx, mdl, CompactOptions{
		SessionID:    s.ID,
		WindowTokens: 16_000,
		Manual:       true,
	}); err == nil || res.Compacted || mdl.calls != 0 {
		t.Fatalf("损坏 sessions.context 下 Compact 必须 fail-closed 且零发包：res=%+v err=%v calls=%d", res, err, mdl.calls)
	}

	if _, err := h.RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID:    s.ID,
		Text:         "继续对话",
		WindowTokens: 16_000,
		Scope:        workspace.Scope{CWD: cwd},
	}, agent.TurnCallbacks{}); err == nil || mdl.calls != 0 {
		t.Fatalf("损坏 sessions.context 下 RunTurn 必须 fail-closed 且零发包：err=%v calls=%d", err, mdl.calls)
	}
}
