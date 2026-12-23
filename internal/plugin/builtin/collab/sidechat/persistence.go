// persistence.go 负责侧边聊天启动期从插件 KV 恢复设置、标签绑定与阅读水位，
// 以及按存活会话列表对账清理已失效的绑定与阅读水位。
package sidechat

import (
	"context"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

func (s *sideChatService) loadPersistedSettings(ctx context.Context, host *pluginsdk.Host) {
	var stored Settings
	found, err := loadKVJSON(ctx, host, kvKeySettings, &stored)
	if err == nil && found {
		stored.DefaultModelID = strings.TrimSpace(stored.DefaultModelID)
	} else {
		stored = Settings{}
	}
	s.mu.Lock()
	s.settings = stored
	s.mu.Unlock()
}

func (s *sideChatService) restorePersistedState(ctx context.Context, host *pluginsdk.Host) {
	s.loadPersistedBindings(ctx, host)
	s.loadPersistedMarks(ctx, host)
	prunedBindings, prunedMarks := s.reconcileAgainstLiveSessions(ctx, host)

	if prunedBindings > 0 {
		_ = s.persistBindings(ctx, host)
	}
	if prunedMarks > 0 {
		_ = s.persistMarks(ctx, host)
	}
}

func (s *sideChatService) loadPersistedBindings(ctx context.Context, host *pluginsdk.Host) {
	var bindSnap persistedBindings
	found, err := loadKVJSON(ctx, host, kvKeyBindings, &bindSnap)
	if err != nil || !found {
		return
	}
	s.mu.Lock()
	s.bindings.restore(bindSnap)
	s.mu.Unlock()
}

func (s *sideChatService) loadPersistedMarks(ctx context.Context, host *pluginsdk.Host) {
	var markSnap map[string]ReadMark
	found, err := loadKVJSON(ctx, host, kvKeyMarks, &markSnap)
	if err != nil || !found {
		return
	}
	s.mu.Lock()
	for sid, mk := range markSnap {
		sid = strings.TrimSpace(sid)
		mk.ParentID = strings.TrimSpace(mk.ParentID)
		if sid != "" && mk.ParentID != "" {
			s.marks[sid] = mk
		}
	}
	s.mu.Unlock()
}

func (s *sideChatService) reconcileAgainstLiveSessions(ctx context.Context, host *pluginsdk.Host) (prunedBindings, prunedMarks int) {
	s.mu.Lock()
	hasBindings := len(s.bindings.items) > 0
	hasMarks := len(s.marks) > 0
	s.mu.Unlock()
	if !hasBindings && !hasMarks {
		return 0, 0
	}

	sessions, err := listAllSessions(ctx, host)
	if err != nil {
		return 0, 0
	}
	live := make(map[string]sessionMeta, len(sessions))
	for _, sm := range sessions {
		if id := strings.TrimSpace(sm.ID); id != "" {
			live[id] = sm
		}
	}

	owner := s.ownerID()
	s.mu.Lock()
	prunedBindings = s.bindings.keepOnly(live, owner)
	for sideID, mk := range s.marks {
		sm, sideOK := live[sideID]
		_, parentOK := live[mk.ParentID]
		if !sideOK || !parentOK || !sm.isSideChatChild(owner) {
			delete(s.marks, sideID)
			prunedMarks++
		}
	}
	s.mu.Unlock()
	return prunedBindings, prunedMarks
}
