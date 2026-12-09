// store_cache.go 维护 diagnostics.Store 的按会话版本号隔离，供 PanelTrace 精准短路无关会话重拉。
package diagnostics

import (
	"fmt"
	"strings"
	"sync/atomic"
)

func (s *Store) sessionVerCounter(sessionID string) *atomic.Uint64 {
	if v, ok := s.sessVer.Load(sessionID); ok {
		return v.(*atomic.Uint64)
	}
	c := &atomic.Uint64{}
	actual, _ := s.sessVer.LoadOrStore(sessionID, c)
	return actual.(*atomic.Uint64)
}

func (s *Store) bumpSessionVersion(sessionID string) {
	if s == nil {
		return
	}
	s.verCount.Add(1)
	if sid := strings.TrimSpace(sessionID); sid != "" {
		s.sessionVerCounter(sid).Add(1)
	}
}

// SessionVersion 返回指定会话的轻量版本戳（<bootID>:<sessionCount>）；
// 其他会话并发写入时该版本戳不变，供 PanelTrace 面板精准短路无关重拉。
func (s *Store) SessionVersion(sessionID string) string {
	if s == nil {
		return ""
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return s.Version()
	}
	var cnt uint64
	if v, ok := s.sessVer.Load(sid); ok {
		cnt = v.(*atomic.Uint64).Load()
	}
	return fmt.Sprintf("%s:%d", s.bootID, cnt)
}
