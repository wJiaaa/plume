// builtin_memory.go 实现宿主保留只读 memory:// 资源协议处理器（memory://user、memory://project、memory://role
// 及 memory://<scope>/<id>[:from-to]），在处理器内部强制核验会话身份、隔离态、记忆开关、角色访问级别、
// 撤销世代号与读取体积硬上限，且 Locate 永不暴露宿主机真实磁盘路径。
package resources

import (
	"context"
	"fmt"
	"strings"
)

// MemoryScope 表示 memory:// 协议支持的三类逻辑作用域。
type MemoryScope string

const (
	// MemoryScopeUser 表示用户全局长期记忆作用域（memory://user）。
	MemoryScopeUser MemoryScope = "user"
	// MemoryScopeProject 表示当前主仓项目长期记忆作用域（memory://project）。
	MemoryScopeProject MemoryScope = "project"
	// MemoryScopeRole 表示当前角色/拍档私有记忆作用域（memory://role）。
	MemoryScopeRole MemoryScope = "role"
)

// MemoryRecord 描述供 memory:// 只读渲染的单条生效记忆快照（绝不含宿主机路径）。
type MemoryRecord struct {
	ID        string
	Scope     MemoryScope
	Kind      string
	Ownership string
	Revision  uint64
	Content   string
}

// MemoryReadRequest 封装经处理器内鉴权后的受信任记忆读取上下文。
type MemoryReadRequest struct {
	SessionID     string
	Owner         string
	RoleID        string
	ProjectCWD    string
	Scope         MemoryScope
	EntryID       string
	RevocationGen uint64
}

// MemoryProvider 解耦 memory:// 处理器与具体长期记忆存储，避免 internal/core/workspace 反向依赖 commands/memory。
type MemoryProvider interface {
	ListMemory(ctx context.Context, req MemoryReadRequest) ([]MemoryRecord, error)
	ReadMemory(ctx context.Context, req MemoryReadRequest) (MemoryRecord, error)
	CurrentRevocationGen(ctx context.Context) uint64
}

// MemoryProviderFunc 以函数回调轻量实现 MemoryProvider，便于生产装配与单元测试接线。
type MemoryProviderFunc struct {
	ListMemoryFn           func(ctx context.Context, req MemoryReadRequest) ([]MemoryRecord, error)
	ReadMemoryFn           func(ctx context.Context, req MemoryReadRequest) (MemoryRecord, error)
	CurrentRevocationGenFn func(ctx context.Context) uint64
}

// ListMemory 调用 ListMemoryFn 列出指定作用域下生效的记忆条目。
func (f *MemoryProviderFunc) ListMemory(ctx context.Context, req MemoryReadRequest) ([]MemoryRecord, error) {
	if f == nil || f.ListMemoryFn == nil {
		return nil, nil
	}
	return f.ListMemoryFn(ctx, req)
}

// ReadMemory 调用 ReadMemoryFn 读取指定 ID 的生效记忆条目。
func (f *MemoryProviderFunc) ReadMemory(ctx context.Context, req MemoryReadRequest) (MemoryRecord, error) {
	if f == nil || f.ReadMemoryFn == nil {
		return MemoryRecord{}, ErrNotFound
	}
	return f.ReadMemoryFn(ctx, req)
}

// CurrentRevocationGen 返回当前存储的最新记忆撤销世代号。
func (f *MemoryProviderFunc) CurrentRevocationGen(ctx context.Context) uint64 {
	if f == nil || f.CurrentRevocationGenFn == nil {
		return 0
	}
	return f.CurrentRevocationGenFn(ctx)
}

// RegisterMemoryProvider 向资源路由器注册宿主保留只读 memory:// 协议处理器。
func RegisterMemoryProvider(router *Router, provider MemoryProvider) error {
	if router == nil {
		return fmt.Errorf("%w: nil router", ErrInvalidURL)
	}
	if provider == nil {
		return fmt.Errorf("%w: nil memory provider", ErrNotFound)
	}
	return router.Register(NewMemoryHandler(provider))
}

type memoryHandler struct {
	provider MemoryProvider
}

// NewMemoryHandler 创建宿主保留只读 memory:// 协议处理器。
func NewMemoryHandler(provider MemoryProvider) Handler {
	return &memoryHandler{provider: provider}
}

// Scheme 返回 memory 协议名。
func (h *memoryHandler) Scheme() string { return SchemeMemory }

// Description 返回长期记忆只读协议的中文说明。
func (h *memoryHandler) Description() string {
	return "受会话鉴权保护的长期记忆（用户、项目与角色私有）"
}

// Writable 始终返回 false，memory:// 资源协议严格只读。
func (h *memoryHandler) Writable() bool { return false }

// Locate 始终返回空路径，严禁经 Locate 暴露宿主机真实磁盘文件路径。
func (h *memoryHandler) Locate(context.Context, ParsedURL, Scope) (string, error) {
	return "", nil
}

// Write 拒绝一切写入并固定返回 ErrReadOnly。
func (h *memoryHandler) Write(context.Context, ParsedURL, string, Scope) error {
	return ErrReadOnly
}

// List 列举当前会话获准访问的 memory:// 作用域与生效条目；内部独立执行会话鉴权、隔离与体积硬边界校验。
func (h *memoryHandler) List(ctx context.Context, scope Scope) ([]Entry, error) {
	revGen := h.currentRevGen(ctx)
	auth, effScope, maxBytes, err := authorizeMemoryRead(ctx, scope, "", revGen)
	if err != nil {
		return nil, err
	}
	if h.provider == nil {
		return nil, nil
	}

	scopes := []MemoryScope{MemoryScopeUser, MemoryScopeProject, MemoryScopeRole}
	var out []Entry
	totalBytes := 0
	for _, ms := range scopes {
		if _, _, _, sErr := authorizeMemoryRead(ctx, effScope, ms, revGen); sErr != nil {
			continue
		}
		records, lErr := h.provider.ListMemory(ctx, MemoryReadRequest{
			SessionID:     effScope.SessionID,
			Owner:         effScope.Owner,
			RoleID:        effScope.RoleID,
			ProjectCWD:    effScope.ProjectCWD,
			Scope:         ms,
			RevocationGen: auth.RevocationGen,
		})
		if lErr != nil {
			return nil, lErr
		}
		if len(records) == 0 {
			continue
		}
		rootEntry := Entry{
			Value:       fmt.Sprintf("%s://%s", SchemeMemory, ms),
			Description: fmt.Sprintf("%s memory (%d entries)", ms, len(records)),
		}
		totalBytes += len(rootEntry.Value) + len(rootEntry.Description)
		if totalBytes > maxBytes {
			return nil, fmt.Errorf("%w: memory:// listing exceeds %d bytes", ErrSizeLimitExceeded, maxBytes)
		}
		out = append(out, rootEntry)
		for _, rec := range records {
			id := strings.TrimSpace(rec.ID)
			if id == "" {
				continue
			}
			desc := summarizeMemoryLine(rec.Content, 80)
			ent := Entry{
				Value:       fmt.Sprintf("%s://%s/%s", SchemeMemory, ms, id),
				Description: desc,
			}
			totalBytes += len(ent.Value) + len(ent.Description)
			if totalBytes > maxBytes {
				return nil, fmt.Errorf("%w: memory:// listing exceeds %d bytes", ErrSizeLimitExceeded, maxBytes)
			}
			out = append(out, ent)
		}
	}
	return out, nil
}

// Resolve 读取 memory://<scope> 或 memory://<scope>/<id> 的只读正文，内部独立强制执行鉴权、撤销世代与体积硬上限。
func (h *memoryHandler) Resolve(ctx context.Context, parsed ParsedURL, scope Scope) (Resource, error) {
	if len(parsed.Segments) == 0 || len(parsed.Segments) > 2 {
		return Resource{}, fmt.Errorf("%w: expected memory://<user|project|role>[/<id>]", ErrInvalidURL)
	}
	ms, ok := parseMemoryScope(parsed.Segments[0])
	if !ok {
		return Resource{}, fmt.Errorf("%w: unknown memory scope %q", ErrInvalidURL, parsed.Segments[0])
	}
	revGen := h.currentRevGen(ctx)
	auth, effScope, maxBytes, err := authorizeMemoryRead(ctx, scope, ms, revGen)
	if err != nil {
		return Resource{}, err
	}
	if h.provider == nil {
		return Resource{}, ErrNotFound
	}

	req := MemoryReadRequest{
		SessionID:     effScope.SessionID,
		Owner:         effScope.Owner,
		RoleID:        effScope.RoleID,
		ProjectCWD:    effScope.ProjectCWD,
		Scope:         ms,
		RevocationGen: auth.RevocationGen,
	}

	if len(parsed.Segments) == 2 {
		entryID := strings.TrimSpace(parsed.Segments[1])
		if entryID == "" || strings.Contains(entryID, "..") {
			return Resource{}, fmt.Errorf("%w: invalid memory entry id", ErrInvalidURL)
		}
		req.EntryID = entryID
		rec, rErr := h.provider.ReadMemory(ctx, req)
		if rErr != nil {
			return Resource{}, rErr
		}
		rendered := formatMemoryRecord(rec)
		if len(rendered) > maxBytes {
			return Resource{}, fmt.Errorf("%w: memory://%s/%s (%d > %d bytes)", ErrSizeLimitExceeded, ms, entryID, len(rendered), maxBytes)
		}
		return Resource{
			URL:         fmt.Sprintf("%s://%s/%s", SchemeMemory, ms, entryID),
			Content:     rendered,
			ContentType: "text/markdown",
			Origin:      OriginMemory,
		}, nil
	}

	records, lErr := h.provider.ListMemory(ctx, req)
	if lErr != nil {
		return Resource{}, lErr
	}
	if len(records) == 0 {
		return Resource{}, fmt.Errorf("%w: no active %s memory entries", ErrNotFound, ms)
	}
	var b strings.Builder
	for i, rec := range records {
		if i > 0 {
			b.WriteString("\n\n")
		}
		part := formatMemoryRecord(rec)
		if b.Len()+len(part) > maxBytes {
			return Resource{}, fmt.Errorf("%w: memory://%s (%d > %d bytes)", ErrSizeLimitExceeded, ms, b.Len()+len(part), maxBytes)
		}
		b.WriteString(part)
	}
	return Resource{
		URL:         fmt.Sprintf("%s://%s", SchemeMemory, ms),
		Content:     b.String(),
		ContentType: "text/markdown",
		Origin:      OriginMemory,
	}, nil
}

func (h *memoryHandler) currentRevGen(ctx context.Context) uint64 {
	if h == nil || h.provider == nil {
		return 0
	}
	return h.provider.CurrentRevocationGen(ctx)
}

func parseMemoryScope(raw string) (MemoryScope, bool) {
	switch MemoryScope(strings.ToLower(strings.TrimSpace(raw))) {
	case MemoryScopeUser:
		return MemoryScopeUser, true
	case MemoryScopeProject:
		return MemoryScopeProject, true
	case MemoryScopeRole:
		return MemoryScopeRole, true
	default:
		return "", false
	}
}

func formatMemoryRecord(rec MemoryRecord) string {
	var b strings.Builder
	if id := strings.TrimSpace(rec.ID); id != "" {
		fmt.Fprintf(&b, "### [%s]", id)
		if rec.Kind != "" {
			fmt.Fprintf(&b, " (%s", rec.Kind)
			if rec.Ownership != "" {
				fmt.Fprintf(&b, ", %s", rec.Ownership)
			}
			b.WriteByte(')')
		}
		b.WriteByte('\n')
	}
	b.WriteString(strings.TrimSpace(rec.Content))
	return strings.TrimSpace(b.String())
}

func summarizeMemoryLine(content string, maxRunes int) string {
	fields := strings.Fields(strings.TrimSpace(content))
	flat := strings.Join(fields, " ")
	runes := []rune(flat)
	if len(runes) <= maxRunes {
		return flat
	}
	return string(runes[:maxRunes]) + "…"
}
