// session_auth_test.go 验证 resources.Router 对 ListScheme 与 Resolve 强制执行会话鉴权与隔离边界。
package resources

import (
	"context"
	"errors"
	"strings"
	"testing"

	"plume/internal/core/workspace/scratch"
)

func TestRouterEnforcesSessionAuthForListAndResolve(t *testing.T) {
	ctx := context.Background()
	r := NewRouter()
	provider := &stubSessionProvider{
		sessions: []SessionSummary{
			{ID: "sess-private", Title: "Private Salary Audit", UpdatedAt: 2000},
		},
		transcripts: map[string][]TranscriptMessage{
			"sess-private": {
				{Role: RoleUser, Text: "CONFIDENTIAL_TRANSCRIPT_PAYLOAD"},
			},
		},
	}
	if err := r.Register(NewSessionHandler(provider)); err != nil {
		t.Fatalf("register session handler: %v", err)
	}

	// 1. 缺失会话身份（Scope.SessionID 为空）调用 ListScheme，严禁盲目枚举其它会话清单。
	entries, listErr := r.ListScheme(ctx, SchemeSession, Scope{SessionID: ""})
	if listErr == nil && len(entries) > 0 {
		t.Fatalf("Router.ListScheme served %d session entries without session authorization: %+v", len(entries), entries)
	}

	// 2. 缺失会话身份调用 Resolve("session://sess-private")，严禁泄露任意会话转录正文。
	res, resolveErr := r.Resolve(ctx, "session://sess-private", Scope{SessionID: ""})
	if resolveErr == nil || strings.Contains(res.Content, "CONFIDENTIAL_TRANSCRIPT_PAYLOAD") {
		t.Fatalf("Router.Resolve served private session transcript without session authorization: err=%v content=%q", resolveErr, res.Content)
	}

	// 3. 缺失会话身份调用 bare Resolve("session://")，同样严禁绕过鉴权列举会话。
	bareRes, bareErr := r.Resolve(ctx, "session://", Scope{SessionID: ""})
	if bareErr == nil && strings.Contains(bareRes.Content, "sess-private") {
		t.Fatalf("Router.Resolve(session://) listed private sessions without session authorization: content=%q", bareRes.Content)
	}
}

func TestRouterEnforcesIsolationSpoofingOwnershipAndReadBounds(t *testing.T) {
	ctx := context.Background()
	mgr := scratch.NewManager(t.TempDir())
	r := NewRouter()
	provider := &stubSessionProvider{
		sessions: []SessionSummary{
			{ID: "sess-user", Title: "User Main", UpdatedAt: 3000},
			{ID: "sess-other", Title: "Other Main", UpdatedAt: 2000},
			{ID: "sess-alpha-1", Title: "Alpha One", Owner: "owner-alpha", UpdatedAt: 4100},
			{ID: "sess-alpha-2", Title: "Alpha Two", Owner: "owner-alpha", UpdatedAt: 4050},
			{ID: "sess-beta", Title: "Beta Private", Owner: "owner-beta", UpdatedAt: 4000},
			{ID: "sess-archived", Title: "Archived", Archived: true, UpdatedAt: 3500},
			{ID: "sess-child", Title: "Child", ParentID: "sess-user", UpdatedAt: 3600},
		},
		transcripts: map[string][]TranscriptMessage{
			"sess-other":    {{Role: RoleUser, Text: "OTHER_SESSION_SECRET"}},
			"sess-alpha-2":  {{Role: RoleUser, Text: "ALPHA_TWO_SHARED"}},
			"sess-beta":     {{Role: RoleUser, Text: "BETA_OWNER_SECRET"}},
			"sess-archived": {{Role: RoleUser, Text: "ARCHIVED_SECRET"}},
			"sess-child":    {{Role: RoleUser, Text: "CHILD_SECRET"}},
			"sess-unlisted": {{Role: RoleUser, Text: "UNLISTED_BOT_SECRET"}},
		},
	}
	if err := r.Register(NewSessionHandler(provider)); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(NewScratchHandler(mgr)); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(NewArtifactHandler(mgr.Artifacts())); err != nil {
		t.Fatal(err)
	}

	// 1. 可信 SessionAuth 拒绝 Scope.SessionID 冒用其它会话。
	authCtx := WithSessionAuth(ctx, SessionAuth{SessionID: "sess-user"})
	if err := r.Write(authCtx, "scratch://note.txt", strings.Repeat("A", 128), Scope{SessionID: "sess-user"}); err != nil {
		t.Fatalf("write own scratch failed: %v", err)
	}
	if _, err := r.Resolve(authCtx, "scratch://note.txt", Scope{SessionID: "sess-other"}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("spoofed Scope.SessionID must fail with ErrUnauthorized, got %v", err)
	}
	if _, err := r.ListScheme(authCtx, SchemeScratch, Scope{SessionID: "sess-other"}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("spoofed ListScheme must fail with ErrUnauthorized, got %v", err)
	}

	// 2. 正常认证会话可列出同归属顶层会话，绝不暴露其它插件归属、归档、子会话或未列举会话。
	entries, err := r.ListScheme(authCtx, SchemeSession, Scope{SessionID: "sess-user"})
	if err != nil {
		t.Fatalf("authorized ListScheme(session) failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Value != "session://sess-other" {
		t.Fatalf("expected only sess-other (excluding self and foreign owner), got %+v", entries)
	}
	if res, err := r.Resolve(authCtx, "session://sess-beta", Scope{SessionID: "sess-user"}); !errors.Is(err, ErrUnauthorized) || strings.Contains(res.Content, "BETA_OWNER_SECRET") {
		t.Fatalf("user session must not resolve plugin-owned session: err=%v content=%q", err, res.Content)
	}
	if res, err := r.Resolve(authCtx, "session://sess-archived", Scope{SessionID: "sess-user"}); !errors.Is(err, ErrUnauthorized) || strings.Contains(res.Content, "ARCHIVED_SECRET") {
		t.Fatalf("archived session must not be resolved: err=%v content=%q", err, res.Content)
	}
	if res, err := r.Resolve(authCtx, "session://sess-child", Scope{SessionID: "sess-user"}); !errors.Is(err, ErrUnauthorized) || strings.Contains(res.Content, "CHILD_SECRET") {
		t.Fatalf("child session must not be resolved: err=%v content=%q", err, res.Content)
	}
	if res, err := r.Resolve(authCtx, "session://sess-unlisted", Scope{SessionID: "sess-user"}); !errors.Is(err, ErrNotFound) || strings.Contains(res.Content, "UNLISTED_BOT_SECRET") {
		t.Fatalf("unlisted session ID must fail closed with ErrNotFound: err=%v content=%q", err, res.Content)
	}

	// 2b. 对称归属：owner-alpha 仅可见同 owner-alpha 会话，不可枚举或读取用户顶层会话与 owner-beta 会话。
	alphaCtx := WithSessionAuth(ctx, SessionAuth{SessionID: "sess-alpha-1", Owner: "owner-alpha"})
	alphaEntries, err := r.ListScheme(alphaCtx, SchemeSession, Scope{SessionID: "sess-alpha-1", Owner: "owner-alpha"})
	if err != nil {
		t.Fatalf("alpha ListScheme(session) failed: %v", err)
	}
	if len(alphaEntries) != 1 || alphaEntries[0].Value != "session://sess-alpha-2" {
		t.Fatalf("owner-alpha must only list owner-alpha siblings, got %+v", alphaEntries)
	}
	if res, err := r.Resolve(alphaCtx, "session://sess-beta", Scope{SessionID: "sess-alpha-1", Owner: "owner-alpha"}); !errors.Is(err, ErrUnauthorized) || strings.Contains(res.Content, "BETA_OWNER_SECRET") {
		t.Fatalf("owner-alpha must not resolve owner-beta session: err=%v content=%q", err, res.Content)
	}
	if res, err := r.Resolve(alphaCtx, "session://sess-other", Scope{SessionID: "sess-alpha-1", Owner: "owner-alpha"}); !errors.Is(err, ErrUnauthorized) || strings.Contains(res.Content, "OTHER_SESSION_SECRET") {
		t.Fatalf("owner-alpha must not resolve user-owned session: err=%v content=%q", err, res.Content)
	}
	if res, err := r.Resolve(alphaCtx, "session://sess-alpha-2", Scope{SessionID: "sess-alpha-1", Owner: "owner-alpha"}); err != nil || !strings.Contains(res.Content, "ALPHA_TWO_SHARED") {
		t.Fatalf("owner-alpha should resolve same-owner sibling session, got content=%q err=%v", res.Content, err)
	}

	// 3. IsolatedContext 在路由层与处理器层双重拒绝 session:// 列举与读取，但仍允许本会话 scratch://。
	isoCtx := WithSessionAuth(ctx, SessionAuth{SessionID: "sess-user", IsolatedContext: true})
	if _, err := r.ListScheme(isoCtx, SchemeSession, Scope{SessionID: "sess-user"}); !errors.Is(err, ErrIsolatedContext) {
		t.Fatalf("isolated ListScheme(session) must return ErrIsolatedContext, got %v", err)
	}
	if _, err := r.Resolve(isoCtx, "session://sess-other", Scope{SessionID: "sess-user"}); !errors.Is(err, ErrIsolatedContext) {
		t.Fatalf("isolated Resolve(session://sess-other) must return ErrIsolatedContext, got %v", err)
	}
	if res, err := r.Resolve(isoCtx, "scratch://note.txt", Scope{SessionID: "sess-user"}); err != nil || len(res.Content) != 128 {
		t.Fatalf("isolated session should still read own scratch://, got len=%d err=%v", len(res.Content), err)
	}

	// 4. 硬体积读取上限拦截超大 scratch 与通用资源。
	boundedCtx := WithSessionAuth(ctx, SessionAuth{SessionID: "sess-user", MaxReadBytes: 64})
	if _, err := r.Resolve(boundedCtx, "scratch://note.txt", Scope{SessionID: "sess-user"}); !errors.Is(err, ErrSizeLimitExceeded) {
		t.Fatalf("oversized scratch read must fail with ErrSizeLimitExceeded, got %v", err)
	}

	// 5. SessionAuthResolver 可从权威源强制叠加强隔离态（即使调用方仅传 Scope）。
	r.SetSessionAuthResolver(func(_ context.Context, sid string) (SessionAuth, error) {
		return SessionAuth{SessionID: sid, IsolatedContext: sid == "sess-resolved-iso"}, nil
	})
	if _, err := r.ListScheme(ctx, SchemeSession, Scope{SessionID: "sess-resolved-iso"}); !errors.Is(err, ErrIsolatedContext) {
		t.Fatalf("resolver-enforced IsolatedContext must reject session://, got %v", err)
	}

	// 6. 插件严禁抢注宿主保留协议（scratch / artifact / session / memory）。
	for _, reserved := range []string{SchemeScratch, SchemeArtifact, SchemeSession, SchemeMemory} {
		if err := r.RegisterPlugin(&FuncHandler{SchemeName: reserved}); !errors.Is(err, ErrReadOnly) {
			t.Fatalf("RegisterPlugin(%q) must be rejected with ErrReadOnly, got %v", reserved, err)
		}
	}
}
