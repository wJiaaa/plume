// builtin_memory_test.go 验证宿主保留只读 memory:// 资源协议的抢注防护、零路径泄露、
// 处理器内部会话鉴权（IsolatedContext/MemoryEnabled/MemoryAccess/RevocationGen/体积上限）及行区间切片。
package resources

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func newTestMemoryRouter(t *testing.T, revGen *uint64) (*Router, Handler) {
	t.Helper()
	records := map[MemoryScope][]MemoryRecord{
		MemoryScopeUser: {
			{ID: "u1", Scope: MemoryScopeUser, Kind: "preference", Ownership: "user_explicit", Revision: 1, Content: "Prefer concise Chinese replies."},
		},
		MemoryScopeProject: {
			{
				ID:        "p1",
				Scope:     MemoryScopeProject,
				Kind:      "lesson",
				Ownership: "project_convention",
				Revision:  2,
				Content:   "Line 1: run GOWORK=off\nLine 2: pass -trimpath=false\nLine 3: keep files <= 650 lines",
			},
		},
		MemoryScopeRole: {
			{ID: "r1", Scope: MemoryScopeRole, Kind: "role_fact", Ownership: "user_explicit", Revision: 1, Content: "Partner remembers user prefers morning standups."},
		},
	}
	provider := &MemoryProviderFunc{
		ListMemoryFn: func(_ context.Context, req MemoryReadRequest) ([]MemoryRecord, error) {
			return records[req.Scope], nil
		},
		ReadMemoryFn: func(_ context.Context, req MemoryReadRequest) (MemoryRecord, error) {
			for _, rec := range records[req.Scope] {
				if rec.ID == req.EntryID {
					return rec, nil
				}
			}
			return MemoryRecord{}, ErrNotFound
		},
		CurrentRevocationGenFn: func(context.Context) uint64 {
			if revGen == nil {
				return 0
			}
			return *revGen
		},
	}
	router := NewRouter()
	h := NewMemoryHandler(provider)
	if err := RegisterMemoryProvider(router, provider); err != nil {
		t.Fatalf("RegisterMemoryProvider: %v", err)
	}
	return router, h
}

func TestMemorySchemeReservedReadOnlyAndNeverLocatesDiskPath(t *testing.T) {
	if !IsReservedScheme(SchemeMemory) {
		t.Fatal("memory scheme must be host-reserved")
	}
	router := NewRouter()
	err := router.RegisterPlugin(&FuncHandler{SchemeName: SchemeMemory, Desc: "spoof"})
	if !errors.Is(err, ErrReadOnly) {
		t.Fatalf("third-party plugin must be forbidden from registering memory://, got %v", err)
	}

	var gen uint64 = 1
	router, _ = newTestMemoryRouter(t, &gen)
	authCtx := WithSessionAuth(context.Background(), SessionAuth{
		SessionID:     "sess-1",
		MemoryAccess:  "readwrite",
		MemoryEnabled: BoolPtr(true),
		RevocationGen: 1,
	})
	scope := Scope{SessionID: "sess-1"}

	if err := router.Write(authCtx, "memory://project/p1", "overwrite", scope); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("memory:// Write must fail with ErrReadOnly, got %v", err)
	}
	loc, err := router.Locate(authCtx, "memory://project/p1", scope)
	if err != nil || loc != "" {
		t.Fatalf("memory:// Locate must never expose host disk path, got loc=%q err=%v", loc, err)
	}
}

func TestMemoryHandlerEnforcesSessionAuthIsolationRevocationAndLineRanges(t *testing.T) {
	var gen uint64 = 2
	router, directHandler := newTestMemoryRouter(t, &gen)
	scope := Scope{SessionID: "sess-1"}

	// 1. 缺失 SessionAuth 或 MemoryEnabled=nil 时 fail-closed 拒绝（包括绕过 Router 直调 Handler）。
	if _, err := router.Resolve(context.Background(), "memory://project/p1", scope); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("missing SessionAuth must return ErrUnauthorized, got %v", err)
	}
	parsedP1, _ := Parse("memory://project/p1")
	if _, err := directHandler.Resolve(context.Background(), parsedP1, scope); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("direct handler call without SessionAuth must return ErrUnauthorized, got %v", err)
	}

	// 2. IsolatedContext 硬拦截全部 memory://（包括显式开启 RoleMemoryEnabled）。
	isoCtx := WithSessionAuth(context.Background(), SessionAuth{
		SessionID:         "sess-1",
		IsolatedContext:   true,
		MemoryAccess:      "readwrite",
		MemoryEnabled:     BoolPtr(true),
		RoleMemoryEnabled: BoolPtr(true),
		RevocationGen:     2,
	})
	for _, uri := range []string{"memory://user", "memory://project/p1", "memory://role/r1"} {
		if _, err := router.Resolve(isoCtx, uri, scope); !errors.Is(err, ErrIsolatedContext) {
			t.Fatalf("IsolatedContext must block %s with ErrIsolatedContext, got %v", uri, err)
		}
	}

	// 3. MemoryAccess="none" 拒绝全部 memory://；显式 RoleMemoryEnabled=true 仅开放 memory://role，仍拒绝 user/project。
	noneCtx := WithSessionAuth(context.Background(), SessionAuth{
		SessionID:     "sess-1",
		MemoryAccess:  "none",
		MemoryEnabled: BoolPtr(true),
		RevocationGen: 2,
	})
	if _, err := router.ListScheme(noneCtx, SchemeMemory, scope); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("MemoryAccess=none must block memory:// listing, got %v", err)
	}
	roleOnlyCtx := WithSessionAuth(context.Background(), SessionAuth{
		SessionID:         "sess-1",
		MemoryAccess:      "none",
		MemoryEnabled:     BoolPtr(false),
		RoleMemoryEnabled: BoolPtr(true),
		RevocationGen:     2,
	})
	if _, err := router.Resolve(roleOnlyCtx, "memory://project/p1", scope); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("role-only grant must still reject memory://project, got %v", err)
	}
	roleRes, err := router.Resolve(roleOnlyCtx, "memory://role/r1", scope)
	if err != nil || !strings.Contains(roleRes.Content, "morning standups") || roleRes.Origin != OriginMemory {
		t.Fatalf("role-only grant should allow memory://role/r1, got res=%+v err=%v", roleRes, err)
	}

	// 4. 正常鉴权下支持列举、全文与 :from-to 行区间切片，且受单次读取字节硬上限约束。
	okCtx := WithSessionAuth(context.Background(), SessionAuth{
		SessionID:     "sess-1",
		MemoryAccess:  "read",
		MemoryEnabled: BoolPtr(true),
		RevocationGen: 2,
	})
	entries, err := router.ListScheme(okCtx, SchemeMemory, scope)
	if err != nil || len(entries) < 6 {
		t.Fatalf("expected user/project/role listing entries, got %+v err=%v", entries, err)
	}
	sliced, err := router.Resolve(okCtx, "memory://project/p1:2-3", scope)
	if err != nil || !strings.Contains(sliced.Content, "GOWORK=off") || !strings.Contains(sliced.Content, "-trimpath=false") || strings.Contains(sliced.Content, "650 lines") {
		t.Fatalf("unexpected line-sliced memory://project/p1:2-3 result: %+v err=%v", sliced, err)
	}

	tinyCtx := WithSessionAuth(context.Background(), SessionAuth{
		SessionID:     "sess-1",
		MemoryAccess:  "read",
		MemoryEnabled: BoolPtr(true),
		RevocationGen: 2,
		MaxReadBytes:  16,
	})
	if _, err := router.Resolve(tinyCtx, "memory://project/p1", scope); !errors.Is(err, ErrSizeLimitExceeded) {
		t.Fatalf("exceeding MaxReadBytes must fail with ErrSizeLimitExceeded, got %v", err)
	}

	// 5. 撤销世代推进后，携带旧 RevocationGen 的在途读取必须被拒。
	gen = 3
	if _, err := router.Resolve(okCtx, "memory://project/p1", scope); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("stale RevocationGen must be rejected with ErrUnauthorized, got %v", err)
	}
}
