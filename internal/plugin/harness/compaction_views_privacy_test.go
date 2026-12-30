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
	"plume/internal/core/llm"
	"plume/internal/core/session"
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
