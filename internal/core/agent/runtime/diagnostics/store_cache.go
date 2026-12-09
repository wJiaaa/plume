// store_cache.go 维护 diagnostics.Store 的按会话版本号、原始字节 SHA-256 脱敏缓存与会话级已落盘 parts 索引，
// 将多轮请求的重复消息脱敏与 SQL 去重写入从 O(N^2) 降至均摊 O(1)。
package diagnostics

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"

	"plume/internal/infra/redact"
)

const (
	maxPartCacheEntries   = 4096
	maxSessionPartEntries = 4096
)

type cachedPart struct {
	cleanHash string
	cleanBody string
}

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

// sanitizePartCached 按原始 JSON 字节的 256 位 SHA-256 命中缓存时跳过 Unmarshal -> SanitizeDiagnosticMap -> Marshal；
// 同时查询当前会话是否已确认写入该 cleanHash，以跳过冗余 INSERT OR IGNORE 语句。
func (s *Store) sanitizePartCached(sessionID string, v any) (cleanHash string, cleanBody string, alreadyInDB bool, ok bool) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", "", false, false
	}
	rawKey := sha256.Sum256(raw)

	var hit cachedPart
	found := false
	if s != nil {
		s.cacheMu.RLock()
		if s.partCache != nil {
			hit, found = s.partCache[rawKey]
		}
		if found && s.sessionParts != nil {
			if set := s.sessionParts[sessionID]; set != nil {
				_, alreadyInDB = set[hit.cleanHash]
			}
		}
		s.cacheMu.RUnlock()
	}
	if found {
		return hit.cleanHash, hit.cleanBody, alreadyInDB, true
	}

	h, body, ok := sanitizeRawPart(raw)
	if !ok {
		return "", "", false, false
	}
	if s != nil {
		s.cacheMu.Lock()
		if s.partCache == nil {
			s.partCache = make(map[[32]byte]cachedPart, 128)
		} else if len(s.partCache) >= maxPartCacheEntries {
			// 有界淘汰半数条目，避免长运行进程缓存无限增长。
			drop := len(s.partCache) / 2
			for k := range s.partCache {
				delete(s.partCache, k)
				drop--
				if drop <= 0 {
					break
				}
			}
		}
		s.partCache[rawKey] = cachedPart{cleanHash: h, cleanBody: body}
		if s.sessionParts != nil {
			if set := s.sessionParts[sessionID]; set != nil {
				_, alreadyInDB = set[h]
			}
		}
		s.cacheMu.Unlock()
	}
	return h, body, alreadyInDB, true
}

func (s *Store) markSessionPartsWritten(sessionID string, hashes []string) {
	if s == nil || sessionID == "" || len(hashes) == 0 {
		return
	}
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if s.sessionParts == nil {
		s.sessionParts = make(map[string]map[string]struct{})
	}
	set := s.sessionParts[sessionID]
	if set == nil {
		set = make(map[string]struct{}, len(hashes))
		s.sessionParts[sessionID] = set
	} else if len(set) >= maxSessionPartEntries {
		set = make(map[string]struct{}, len(hashes))
		s.sessionParts[sessionID] = set
	}
	for _, h := range hashes {
		if h != "" {
			set[h] = struct{}{}
		}
	}
}

func (s *Store) invalidateSessionParts(sessionID string) {
	if s == nil || sessionID == "" {
		return
	}
	s.cacheMu.Lock()
	delete(s.sessionParts, sessionID)
	s.cacheMu.Unlock()
}

func (s *Store) clearCaches() {
	if s == nil {
		return
	}
	s.cacheMu.Lock()
	s.partCache = nil
	s.sessionParts = nil
	s.cacheMu.Unlock()
}

func sanitizeRawPart(raw []byte) (hash string, body string, ok bool) {
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		clean := redact.Text(string(raw))
		return shortHash(clean), clean, true
	}
	sanitized := redact.SanitizeDiagnosticMap(generic)
	cleanBytes, err := json.Marshal(sanitized)
	if err != nil {
		return "", "", false
	}
	cleanStr := string(cleanBytes)
	return shortHash(cleanStr), cleanStr, true
}

func shortHash(body string) string {
	sum := sha256.Sum256([]byte(body))
	enc := base64.RawURLEncoding.EncodeToString(sum[:])
	if len(enc) > partHashChars {
		return enc[:partHashChars]
	}
	return enc
}
