// part_cache.go 实现 diagnostics parts 的两级有界 LRU 缓存、低分配流式指纹与硬体积截断保护，
// 将多并发子智能体重复历史消息的 O(N^2) 脱敏与写盘风暴压降至 O(1)。
package diagnostics

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"sync"
	"sync/atomic"

	"plume/internal/infra/redact"
)

const (
	maxPartStringBytes    = 32 * 1024       // 单个字符串字段脱敏前硬上限（32KB）
	maxPartBodyBytes      = 128 * 1024      // 单条序列化 part JSON 落盘硬上限（128KB）
	maxRawUnmarshalBytes  = 4 * 1024 * 1024 // 允许 Unmarshal 树净化的原始 JSON 上限（4MB）
	maxCleanCacheEntries  = 256             // 跨会话共享脱敏正文 LRU 条数上限
	maxCleanCacheBytes    = 4 * 1024 * 1024 // 跨会话共享脱敏正文总内存硬上限（4MB）
	maxSessionPartEntries = 4096            // 按会话已落盘 part 哈希 LRU 条数上限
	maxPoolBufCap         = 256 * 1024      // sync.Pool 缓冲归还容量上限（避免大 buffer 常驻）
)

// PartCacheStats 记录诊断库 parts 缓存命中、截断与背压丢弃的累计运行指标。
type PartCacheStats struct {
	Lookups        uint64
	SessionHits    uint64
	CleanHits      uint64
	Misses         uint64
	TruncatedParts uint64
	DroppedWrites  uint64
}

type sessionPartKey struct {
	sessionID string
	rawKey    [32]byte
}

type sessionPartEntry struct {
	key       sessionPartKey
	cleanHash string
}

type cleanPartEntry struct {
	rawKey [32]byte
	hash   string
	body   string
}

type partCache struct {
	mu           sync.Mutex
	sessionList  *list.List
	sessionMap   map[sessionPartKey]*list.Element
	cleanList    *list.List
	cleanMap     map[[32]byte]*list.Element
	cleanBytes   int
	lookups      atomic.Uint64
	sessionHits  atomic.Uint64
	cleanHits    atomic.Uint64
	misses       atomic.Uint64
	truncatedCnt atomic.Uint64
}

var partBufPool = sync.Pool{
	New: func() any { return bytes.NewBuffer(make([]byte, 0, 4096)) },
}

func newPartCache() *partCache {
	return &partCache{
		sessionList: list.New(),
		sessionMap:  make(map[sessionPartKey]*list.Element, 256),
		cleanList:   list.New(),
		cleanMap:    make(map[[32]byte]*list.Element, 64),
	}
}

func (c *partCache) getSessionHash(sessionID string, rawKey [32]byte) (string, bool) {
	k := sessionPartKey{sessionID: sessionID, rawKey: rawKey}
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.sessionMap[k]; ok {
		c.sessionList.MoveToFront(elem)
		return elem.Value.(*sessionPartEntry).cleanHash, true
	}
	return "", false
}

func (c *partCache) putSessionHash(sessionID string, rawKey [32]byte, cleanHash string) {
	if sessionID == "" || cleanHash == "" {
		return
	}
	k := sessionPartKey{sessionID: sessionID, rawKey: rawKey}
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.sessionMap[k]; ok {
		elem.Value.(*sessionPartEntry).cleanHash = cleanHash
		c.sessionList.MoveToFront(elem)
		return
	}
	elem := c.sessionList.PushFront(&sessionPartEntry{key: k, cleanHash: cleanHash})
	c.sessionMap[k] = elem
	for c.sessionList.Len() > maxSessionPartEntries {
		back := c.sessionList.Back()
		if back == nil {
			break
		}
		ev := back.Value.(*sessionPartEntry)
		delete(c.sessionMap, ev.key)
		c.sessionList.Remove(back)
	}
}

func (c *partCache) deleteSessionHash(sessionID string, rawKey [32]byte) {
	k := sessionPartKey{sessionID: sessionID, rawKey: rawKey}
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.sessionMap[k]; ok {
		delete(c.sessionMap, k)
		c.sessionList.Remove(elem)
	}
}

func (c *partCache) deleteSession(sessionID string) {
	if sessionID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, elem := range c.sessionMap {
		if k.sessionID == sessionID {
			delete(c.sessionMap, k)
			c.sessionList.Remove(elem)
		}
	}
}

func (c *partCache) keepOnlySessions(live map[string]bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, elem := range c.sessionMap {
		if !live[k.sessionID] {
			delete(c.sessionMap, k)
			c.sessionList.Remove(elem)
		}
	}
}

func (c *partCache) getClean(rawKey [32]byte) (string, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.cleanMap[rawKey]; ok {
		c.cleanList.MoveToFront(elem)
		ent := elem.Value.(*cleanPartEntry)
		return ent.hash, ent.body, true
	}
	return "", "", false
}

func (c *partCache) putClean(rawKey [32]byte, hash, body string) {
	if len(body) > maxCleanCacheBytes/4 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.cleanMap[rawKey]; ok {
		ent := elem.Value.(*cleanPartEntry)
		c.cleanBytes += len(body) - len(ent.body)
		ent.hash, ent.body = hash, body
		c.cleanList.MoveToFront(elem)
	} else {
		elem := c.cleanList.PushFront(&cleanPartEntry{rawKey: rawKey, hash: hash, body: body})
		c.cleanMap[rawKey] = elem
		c.cleanBytes += len(body)
	}
	for c.cleanList.Len() > maxCleanCacheEntries || c.cleanBytes > maxCleanCacheBytes {
		back := c.cleanList.Back()
		if back == nil {
			break
		}
		ev := back.Value.(*cleanPartEntry)
		c.cleanBytes -= len(ev.body)
		delete(c.cleanMap, ev.rawKey)
		c.cleanList.Remove(back)
	}
}

// hashRawString 零堆分配计算原始字符串内容的 SHA-256 指纹（带前缀字节隔离 JSON 空间）。
func hashRawString(s string) [32]byte {
	h := sha256.New()
	var hdr [9]byte
	hdr[0] = 0x01
	binary.LittleEndian.PutUint64(hdr[1:], uint64(len(s)))
	_, _ = h.Write(hdr[:])
	var chunk [1024]byte
	for off := 0; off < len(s); {
		n := copy(chunk[:], s[off:])
		_, _ = h.Write(chunk[:n])
		off += n
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

// preparePart 解析并缓存单条 part：命中会话缓存直接跳过脱敏与写盘，命中全局脱敏缓存直接跳过正则与重编。
func (c *partCache) preparePart(sessionID string, v any) (cleanHash string, rawKey [32]byte, body string, needInsert bool, ok bool) {
	c.lookups.Add(1)
	if sv, isStr := v.(string); isStr {
		rawKey = hashRawString(sv)
		if h, hit := c.getSessionHash(sessionID, rawKey); hit {
			c.sessionHits.Add(1)
			return h, rawKey, "", false, true
		}
		if h, b, hit := c.getClean(rawKey); hit {
			c.cleanHits.Add(1)
			return h, rawKey, b, true, true
		}
		c.misses.Add(1)
		clipped, wasClipped := redact.ClipUTF8Bytes(sv, maxPartStringBytes)
		if wasClipped {
			c.truncatedCnt.Add(1)
		}
		cleanBytes, err := json.Marshal(redact.Text(clipped))
		if err != nil {
			return "", rawKey, "", false, false
		}
		cleanStr := string(cleanBytes)
		h := shortHash(cleanStr)
		c.putClean(rawKey, h, cleanStr)
		return h, rawKey, cleanStr, true, true
	}

	buf := partBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer func() {
		if buf.Cap() <= maxPoolBufCap {
			buf.Reset()
			partBufPool.Put(buf)
		}
	}()
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(true)
	if err := enc.Encode(v); err != nil {
		return "", rawKey, "", false, false
	}
	raw := bytes.TrimSuffix(buf.Bytes(), []byte{'\n'})
	rawKey = sha256.Sum256(raw)

	if h, hit := c.getSessionHash(sessionID, rawKey); hit {
		c.sessionHits.Add(1)
		return h, rawKey, "", false, true
	}
	if h, b, hit := c.getClean(rawKey); hit {
		c.cleanHits.Add(1)
		return h, rawKey, b, true, true
	}
	c.misses.Add(1)
	cleanStr, clipped, okClean := c.sanitizeAndBoundJSON(raw)
	if !okClean {
		return "", rawKey, "", false, false
	}
	if clipped {
		c.truncatedCnt.Add(1)
	}
	h := shortHash(cleanStr)
	c.putClean(rawKey, h, cleanStr)
	return h, rawKey, cleanStr, true, true
}

func (c *partCache) sanitizeAndBoundJSON(raw []byte) (string, bool, bool) {
	if len(raw) > maxRawUnmarshalBytes {
		return buildTruncatedPartJSON(raw), true, true
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		clipped, wasClipped := redact.ClipUTF8Bytes(string(raw), maxPartStringBytes)
		return redact.Text(clipped), wasClipped, true
	}
	sanitized := redact.SanitizeDiagnosticMapBounded(generic, maxPartStringBytes)
	cleanBytes, err := json.Marshal(sanitized)
	if err != nil {
		return "", false, false
	}
	if len(cleanBytes) > maxPartBodyBytes {
		return buildTruncatedPartJSON(cleanBytes), true, true
	}
	return string(cleanBytes), false, true
}

func buildTruncatedPartJSON(raw []byte) string {
	const previewLimit = 4096
	take := min(len(raw), previewLimit)
	preview, _ := redact.ClipUTF8Bytes(string(raw[:take]), previewLimit)
	wrapped, err := json.Marshal(map[string]any{
		"_truncated":    true,
		"originalBytes": len(raw),
		"preview":       redact.Text(preview),
	})
	if err != nil {
		return `{"_truncated":true}`
	}
	return string(wrapped)
}
