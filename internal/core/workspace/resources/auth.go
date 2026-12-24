// auth.go 实现资源路由的受信任会话鉴权上下文（SessionAuth）、隔离态策略与单次读取硬体积限制。
package resources

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
)

// SessionAuth 描述由可信宿主执行边界注入到 context.Context 中的会话鉴权与隔离凭据。
// Router 在 ListScheme、Resolve、Locate、Write 与 ResolveSearchTarget 入口强制核验其与 Scope 的一致性，
// 防止调用方通过空 SessionID、伪造 Scope.SessionID 或绕过隔离标记越权读取其它会话资源。
type SessionAuth struct {
	SessionID       string
	Owner           string
	RoleID          string
	ProjectCWD      string
	IsolatedContext bool
	// MemoryAccess 为角色或会话的记忆访问级别（"" | "none" | "read" | "readwrite"）；多层叠加时仅单向收紧。
	MemoryAccess string
	// MemoryEnabled 控制 memory://user 与 memory://project 总开关；nil 表示交由 SessionAuthResolver 核定，最终仍为 nil 时按 fail-closed 拒绝。
	MemoryEnabled *bool
	// RoleMemoryEnabled 可选显式授权角色私有 memory://role（例如独立私人记忆的拍档），但仍受 IsolatedContext 硬拦截。
	RoleMemoryEnabled *bool
	// RevocationGen 为本请求绑定的记忆撤销世代号；大于 0 且落后于存储最新撤销世代时拒绝陈旧读取。
	RevocationGen uint64
	// AllowedSchemes 为可选协议白名单；nil 表示不按白名单额外收紧，非 nil（含空切片）仅放行列表内协议。
	AllowedSchemes []string
	// MaxReadBytes 为可选单次读取字节硬上限；<= 0 或大于全局 MaxReadBytes 时回落到 MaxReadBytes。
	MaxReadBytes int
}

// BoolPtr 返回布尔值指针，便于构造 SessionAuth.MemoryEnabled / RoleMemoryEnabled。
func BoolPtr(v bool) *bool { return &v }

// IsReservedScheme 报告协议名是否为宿主保留内置协议（memory/session/scratch/artifact），禁止第三方插件抢注。
func IsReservedScheme(scheme string) bool {
	return isReservedBuiltinScheme(strings.ToLower(strings.TrimSpace(scheme)))
}

// SessionAuthResolver 按会话 ID 查询宿主权威的会话归属与隔离策略，用于路由层二次强制核验。
type SessionAuthResolver func(ctx context.Context, sessionID string) (SessionAuth, error)

type sessionAuthContextKey struct{}

// WithSessionAuth 将宿主核定的会话鉴权凭据绑定到 ctx，供 Router 与各协议处理器统一校验。
func WithSessionAuth(ctx context.Context, auth SessionAuth) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	auth.SessionID = strings.TrimSpace(auth.SessionID)
	auth.Owner = strings.TrimSpace(auth.Owner)
	auth.RoleID = strings.TrimSpace(auth.RoleID)
	auth.ProjectCWD = strings.TrimSpace(auth.ProjectCWD)
	auth.MemoryAccess = normalizeMemoryAccess(auth.MemoryAccess)
	if auth.MemoryEnabled != nil {
		v := *auth.MemoryEnabled
		auth.MemoryEnabled = &v
	}
	if auth.RoleMemoryEnabled != nil {
		v := *auth.RoleMemoryEnabled
		auth.RoleMemoryEnabled = &v
	}
	if auth.AllowedSchemes != nil {
		auth.AllowedSchemes = normalizeSchemeList(auth.AllowedSchemes)
	}
	return context.WithValue(ctx, sessionAuthContextKey{}, auth)
}

// SessionAuthFromContext 提取由 WithSessionAuth 绑定的可信会话鉴权凭据。
func SessionAuthFromContext(ctx context.Context) (SessionAuth, bool) {
	if ctx == nil {
		return SessionAuth{}, false
	}
	auth, ok := ctx.Value(sessionAuthContextKey{}).(SessionAuth)
	return auth, ok
}

// SetSessionAuthResolver 注入权威会话状态解析器；非空时 Router 会在鉴权阶段叠加核验归属与隔离态。
func (r *Router) SetSessionAuthResolver(fn SessionAuthResolver) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.authResolver = fn
	r.mu.Unlock()
}

func (r *Router) sessionAuthResolver() SessionAuthResolver {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	fn := r.authResolver
	r.mu.RUnlock()
	return fn
}

// AuthorizeScheme 对指定协议执行路由级会话鉴权与隔离预检（含 memory:// 访问资格判定），供外部桥过滤可见模板与说明。
func (r *Router) AuthorizeScheme(ctx context.Context, scheme string, scope Scope) error {
	if r == nil {
		return ErrUnknownScheme
	}
	norm := strings.ToLower(strings.TrimSpace(scheme))
	if _, ok := r.lookup(norm); !ok {
		return fmt.Errorf("%w: %s", ErrUnknownScheme, norm)
	}
	effCtx, effScope, _, err := r.authorize(ctx, norm, scope)
	if err != nil {
		return err
	}
	if norm == SchemeMemory {
		if _, _, _, memErr := authorizeMemoryRead(effCtx, effScope, "", 0); memErr != nil {
			return memErr
		}
	}
	return nil
}

// authorize 在路由入口统一核验会话身份、归属一致性、IsolatedContext、记忆权限、协议白名单与单次读取硬上限。
func (r *Router) authorize(ctx context.Context, scheme string, scope Scope) (context.Context, Scope, int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	normScheme := strings.ToLower(strings.TrimSpace(scheme))
	scopeSID := strings.TrimSpace(scope.SessionID)
	scopeOwner := strings.TrimSpace(scope.Owner)
	scopeRole := strings.TrimSpace(scope.RoleID)
	scopeCWD := strings.TrimSpace(scope.ProjectCWD)

	ctxAuth, hasCtxAuth := SessionAuthFromContext(ctx)
	var (
		effSID         string
		effOwner       string
		effRole        string
		effCWD         string
		isolated       bool
		memAccess      string
		memEnabled     *bool
		roleMemEnabled *bool
		revGen         uint64
		allowedSchemes []string
		hasAllowList   bool
		maxBytes       = MaxReadBytes
	)

	if hasCtxAuth {
		authSID := strings.TrimSpace(ctxAuth.SessionID)
		if authSID == "" {
			return ctx, scope, 0, fmt.Errorf("%w: missing authenticated session id", ErrUnauthorized)
		}
		if scopeSID != "" && scopeSID != authSID {
			return ctx, scope, 0, fmt.Errorf("%w: scope session %q does not match authenticated session %q", ErrUnauthorized, scopeSID, authSID)
		}
		authOwner := strings.TrimSpace(ctxAuth.Owner)
		if authOwner != "" && scopeOwner != "" && !strings.EqualFold(authOwner, scopeOwner) {
			return ctx, scope, 0, fmt.Errorf("%w: scope owner %q does not match authenticated owner %q", ErrUnauthorized, scopeOwner, authOwner)
		}
		effSID = authSID
		effOwner = cmp.Or(authOwner, scopeOwner)
		effRole = cmp.Or(strings.TrimSpace(ctxAuth.RoleID), scopeRole)
		effCWD = cmp.Or(strings.TrimSpace(ctxAuth.ProjectCWD), scopeCWD)
		isolated = ctxAuth.IsolatedContext || scope.IsolatedContext
		memAccess = normalizeMemoryAccess(ctxAuth.MemoryAccess)
		memEnabled = cloneBoolPtr(ctxAuth.MemoryEnabled)
		roleMemEnabled = cloneBoolPtr(ctxAuth.RoleMemoryEnabled)
		revGen = ctxAuth.RevocationGen
		if ctxAuth.AllowedSchemes != nil {
			allowedSchemes = normalizeSchemeList(ctxAuth.AllowedSchemes)
			hasAllowList = true
		}
		maxBytes = clampReadBytes(maxBytes, ctxAuth.MaxReadBytes)
	} else {
		effSID = scopeSID
		effOwner = scopeOwner
		effRole = scopeRole
		effCWD = scopeCWD
		isolated = scope.IsolatedContext
	}

	if resolver := r.sessionAuthResolver(); resolver != nil && effSID != "" {
		resolved, err := resolver(ctx, effSID)
		if err != nil {
			return ctx, scope, 0, fmt.Errorf("%w: %v", ErrUnauthorized, err)
		}
		resSID := strings.TrimSpace(resolved.SessionID)
		if resSID != "" && resSID != effSID {
			return ctx, scope, 0, fmt.Errorf("%w: resolved session %q does not match %q", ErrUnauthorized, resSID, effSID)
		}
		resOwner := strings.TrimSpace(resolved.Owner)
		if resOwner != "" && effOwner != "" && !strings.EqualFold(resOwner, effOwner) {
			return ctx, scope, 0, fmt.Errorf("%w: owner %q does not match authoritative owner %q", ErrUnauthorized, effOwner, resOwner)
		}
		effOwner = cmp.Or(resOwner, effOwner)
		effRole = cmp.Or(strings.TrimSpace(resolved.RoleID), effRole)
		effCWD = cmp.Or(strings.TrimSpace(resolved.ProjectCWD), effCWD)
		isolated = isolated || resolved.IsolatedContext
		memAccess = tightenMemoryAccess(memAccess, resolved.MemoryAccess)
		memEnabled = tightenBoolPtr(memEnabled, resolved.MemoryEnabled)
		roleMemEnabled = tightenBoolPtr(roleMemEnabled, resolved.RoleMemoryEnabled)
		revGen = max(revGen, resolved.RevocationGen)
		if resolved.AllowedSchemes != nil {
			resAllowed := normalizeSchemeList(resolved.AllowedSchemes)
			if hasAllowList {
				allowedSchemes = intersectSchemes(allowedSchemes, resAllowed)
			} else {
				allowedSchemes = resAllowed
				hasAllowList = true
			}
		}
		maxBytes = clampReadBytes(maxBytes, resolved.MaxReadBytes)
	}

	if schemeRequiresSession(normScheme) && effSID == "" {
		return ctx, scope, 0, fmt.Errorf("%w: scheme %s:// requires an authenticated session", ErrUnauthorized, normScheme)
	}
	if isolated && schemeForbiddenInIsolation(normScheme) {
		return ctx, scope, 0, fmt.Errorf("%w: %s://", ErrIsolatedContext, normScheme)
	}
	if hasAllowList && !slices.Contains(allowedSchemes, normScheme) {
		return ctx, scope, 0, fmt.Errorf("%w: scheme %s:// is not allowed for session", ErrUnauthorized, normScheme)
	}

	effScope := Scope{
		SessionID:       effSID,
		ScratchDir:      scope.ScratchDir,
		Owner:           effOwner,
		RoleID:          effRole,
		ProjectCWD:      effCWD,
		IsolatedContext: isolated,
	}
	effCtx := ctx
	if effSID != "" || hasCtxAuth || isolated || hasAllowList || maxBytes < MaxReadBytes ||
		memAccess != "" || memEnabled != nil || roleMemEnabled != nil || revGen > 0 {
		var allowedCopy []string
		if hasAllowList {
			allowedCopy = allowedSchemes
		}
		effCtx = WithSessionAuth(ctx, SessionAuth{
			SessionID:         effSID,
			Owner:             effOwner,
			RoleID:            effRole,
			ProjectCWD:        effCWD,
			IsolatedContext:   isolated,
			MemoryAccess:      memAccess,
			MemoryEnabled:     memEnabled,
			RoleMemoryEnabled: roleMemEnabled,
			RevocationGen:     revGen,
			AllowedSchemes:    allowedCopy,
			MaxReadBytes:      maxBytes,
		})
	}
	return effCtx, effScope, maxBytes, nil
}

func schemeRequiresSession(scheme string) bool {
	switch scheme {
	case SchemeSession, SchemeMemory, SchemeScratch, SchemeArtifact:
		return true
	default:
		return false
	}
}

func schemeForbiddenInIsolation(scheme string) bool {
	return scheme == SchemeSession || scheme == SchemeMemory
}

func isReservedBuiltinScheme(scheme string) bool {
	return schemeRequiresSession(scheme)
}

func clampReadBytes(cur, candidate int) int {
	if cur <= 0 || cur > MaxReadBytes {
		cur = MaxReadBytes
	}
	if candidate > 0 && candidate < cur {
		return candidate
	}
	return cur
}

func effectiveMaxReadBytes(ctx context.Context) int {
	if auth, ok := SessionAuthFromContext(ctx); ok {
		return clampReadBytes(MaxReadBytes, auth.MaxReadBytes)
	}
	return MaxReadBytes
}

func normalizeSchemeList(list []string) []string {
	out := make([]string, 0, len(list))
	for _, raw := range list {
		s := strings.ToLower(strings.TrimSpace(raw))
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func intersectSchemes(a, b []string) []string {
	out := make([]string, 0, min(len(a), len(b)))
	for _, s := range a {
		if slices.Contains(b, s) {
			out = append(out, s)
		}
	}
	return out
}

// authorizeHandlerSessionScope 供内置会话型处理器在绕过 Router 直调时独立执行纵深防御鉴权。
func authorizeHandlerSessionScope(ctx context.Context, scheme string, scope Scope) (Scope, error) {
	effSID := strings.TrimSpace(scope.SessionID)
	effOwner := strings.TrimSpace(scope.Owner)
	isolated := scope.IsolatedContext

	if auth, ok := SessionAuthFromContext(ctx); ok {
		authSID := strings.TrimSpace(auth.SessionID)
		if authSID == "" {
			return scope, fmt.Errorf("%w: missing authenticated session id", ErrUnauthorized)
		}
		if effSID != "" && effSID != authSID {
			return scope, fmt.Errorf("%w: scope session %q does not match authenticated session %q", ErrUnauthorized, effSID, authSID)
		}
		authOwner := strings.TrimSpace(auth.Owner)
		if authOwner != "" && effOwner != "" && !strings.EqualFold(authOwner, effOwner) {
			return scope, fmt.Errorf("%w: scope owner %q does not match authenticated owner %q", ErrUnauthorized, effOwner, authOwner)
		}
		effSID = authSID
		effOwner = cmp.Or(authOwner, effOwner)
		isolated = isolated || auth.IsolatedContext
	}
	if effSID == "" {
		return scope, fmt.Errorf("%w: scheme %s:// requires an authenticated session", ErrUnauthorized, scheme)
	}
	if isolated && schemeForbiddenInIsolation(scheme) {
		return scope, fmt.Errorf("%w: %s://", ErrIsolatedContext, scheme)
	}
	scope.SessionID = effSID
	scope.Owner = effOwner
	scope.IsolatedContext = isolated
	return scope, nil
}

func normalizeMemoryAccess(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "none":
		return "none"
	case "read":
		return "read"
	case "readwrite":
		return "readwrite"
	default:
		return ""
	}
}

func memoryAccessRank(level string) int {
	switch normalizeMemoryAccess(level) {
	case "none":
		return 1
	case "read":
		return 2
	case "readwrite":
		return 3
	default:
		return 4
	}
}

func tightenMemoryAccess(a, b string) string {
	na := normalizeMemoryAccess(a)
	nb := normalizeMemoryAccess(b)
	if na == "" {
		return nb
	}
	if nb == "" {
		return na
	}
	if memoryAccessRank(na) <= memoryAccessRank(nb) {
		return na
	}
	return nb
}

func cloneBoolPtr(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func tightenBoolPtr(a, b *bool) *bool {
	if a == nil {
		return cloneBoolPtr(b)
	}
	if b == nil {
		return cloneBoolPtr(a)
	}
	v := *a && *b
	return &v
}

// authorizeMemoryRead 在 memory:// 处理器与路由预检内部统一核验 SessionID、IsolatedContext、
// MemoryEnabled、Role.MemoryAccess、RevocationGen 与单次读取硬体积上限，做到绕过 Router 直调也不失守。
func authorizeMemoryRead(
	ctx context.Context,
	scope Scope,
	memScope MemoryScope,
	providerRevGen uint64,
) (SessionAuth, Scope, int, error) {
	effScope, err := authorizeHandlerSessionScope(ctx, SchemeMemory, scope)
	if err != nil {
		return SessionAuth{}, scope, 0, err
	}
	auth, hasAuth := SessionAuthFromContext(ctx)
	if !hasAuth {
		return SessionAuth{}, effScope, 0, fmt.Errorf("%w: memory:// requires trusted session auth context", ErrUnauthorized)
	}
	if auth.IsolatedContext || effScope.IsolatedContext {
		return auth, effScope, 0, fmt.Errorf("%w: memory://", ErrIsolatedContext)
	}
	if auth.RevocationGen > 0 && providerRevGen > auth.RevocationGen {
		return auth, effScope, 0, fmt.Errorf("%w: memory revocation generation stale (%d < %d)", ErrUnauthorized, auth.RevocationGen, providerRevGen)
	}

	effScope.RoleID = cmp.Or(strings.TrimSpace(auth.RoleID), strings.TrimSpace(effScope.RoleID))
	effScope.ProjectCWD = cmp.Or(strings.TrimSpace(auth.ProjectCWD), strings.TrimSpace(effScope.ProjectCWD))

	coreAllowed := auth.MemoryEnabled != nil && *auth.MemoryEnabled && normalizeMemoryAccess(auth.MemoryAccess) != "none"
	roleAllowed := coreAllowed
	if auth.RoleMemoryEnabled != nil {
		roleAllowed = *auth.RoleMemoryEnabled
	}

	switch memScope {
	case MemoryScopeUser, MemoryScopeProject:
		if !coreAllowed {
			return auth, effScope, 0, fmt.Errorf("%w: memory://%s is disabled or denied for session", ErrUnauthorized, memScope)
		}
	case MemoryScopeRole:
		if !roleAllowed {
			return auth, effScope, 0, fmt.Errorf("%w: memory://role is disabled or denied for session", ErrUnauthorized)
		}
	default:
		if !coreAllowed && !roleAllowed {
			return auth, effScope, 0, fmt.Errorf("%w: memory:// is disabled or denied for session", ErrUnauthorized)
		}
	}

	return auth, effScope, effectiveMaxReadBytes(ctx), nil
}
