// memory_resource.go 提供将 memory.Store 直接桥接至宿主保留只读 memory:// 资源协议的适配器与一行注册入口。
package memory

import (
	"context"
	"strings"

	"plume/internal/core/workspace/resources"
)

// NewResourceProvider 构造桥接 Store 的只读 resources.MemoryProvider，
// 仅返回没有被撤销的记忆条目。
func (s *Store) NewResourceProvider(sessionCWD func(string) string) resources.MemoryProvider {
	if s == nil {
		return nil
	}
	resolveCWD := func(req resources.MemoryReadRequest) string {
		if cwd := strings.TrimSpace(req.ProjectCWD); cwd != "" {
			return cwd
		}
		if sessionCWD != nil && strings.TrimSpace(req.SessionID) != "" {
			return strings.TrimSpace(sessionCWD(req.SessionID))
		}
		return ""
	}
	toScope := func(ms resources.MemoryScope) Scope {
		switch ms {
		case resources.MemoryScopeUser:
			return ScopeUser
		case resources.MemoryScopeProject:
			return ScopeProject
		default:
			return ""
		}
	}
	return &resources.MemoryProviderFunc{
		ListMemoryFn: func(ctx context.Context, req resources.MemoryReadRequest) ([]resources.MemoryRecord, error) {
			sc := toScope(req.Scope)
			if sc == "" {
				return nil, nil
			}
			cfg, err := s.Settings()
			if err != nil {
				return nil, err
			}
			if (sc == ScopeUser && !cfg.UserEnabled) || (sc == ScopeProject && !cfg.ProjectEnabled) {
				return nil, nil
			}
			entries, err := s.ListEntries(ctx, resolveCWD(req), EntryFilter{Scope: sc})
			if err != nil {
				return nil, err
			}
			out := make([]resources.MemoryRecord, 0, len(entries))
			for _, e := range entries {
				out = append(out, resources.MemoryRecord{
					ID: e.ID, Scope: req.Scope, Kind: string(e.Kind),
					Ownership: e.Ownership.String(), Revision: e.Revision, Content: e.Content,
				})
			}
			return out, nil
		},
		ReadMemoryFn: func(ctx context.Context, req resources.MemoryReadRequest) (resources.MemoryRecord, error) {
			sc := toScope(req.Scope)
			if sc == "" {
				return resources.MemoryRecord{}, resources.ErrNotFound
			}
			cfg, err := s.Settings()
			if err != nil {
				return resources.MemoryRecord{}, err
			}
			if (sc == ScopeUser && !cfg.UserEnabled) || (sc == ScopeProject && !cfg.ProjectEnabled) {
				return resources.MemoryRecord{}, resources.ErrNotFound
			}
			ent, err := s.GetEntry(ctx, resolveCWD(req), sc, req.EntryID)
			if err != nil || ent.Status != StatusActive {
				return resources.MemoryRecord{}, resources.ErrNotFound
			}
			return resources.MemoryRecord{
				ID: ent.ID, Scope: req.Scope, Kind: string(ent.Kind),
				Ownership: ent.Ownership.String(), Revision: ent.Revision, Content: ent.Content,
			}, nil
		},
		CurrentRevocationGenFn: func(context.Context) uint64 { return s.RevocationGen() },
	}
}

// RegisterMemoryResources 将基于当前 Store 的只读 memory:// 协议处理器注册到资源路由器。
func (s *Store) RegisterMemoryResources(router *resources.Router, sessionCWD func(string) string) error {
	return resources.RegisterMemoryProvider(router, s.NewResourceProvider(sessionCWD))
}
