// peer_pacer.go 实现跨会话互通消息的长度校验、30s 原文去重、令牌桶限流与 256 对 LRU 淘汰。
// 核心入口：PeerPacer（Check、Commit、ForgetSession、SetClock）。
package guard

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// PeerMaxChars 单封会话互通来信允许的最大 Unicode 字符数。
	PeerMaxChars = 20000
	// PeerDedupWindow 同一会话对之间相同原文的去重时间窗口。
	PeerDedupWindow = 30 * time.Second
	// PeerBucketCapacity 单个定向会话对（from -> to）令牌桶容量。
	PeerBucketCapacity = 30.0
	// PeerBucketRefillPerSec 令牌桶每秒补充速率（每 2 秒恢复 1 枚）。
	PeerBucketRefillPerSec = 0.5
	// PeerPairLRULimit 内存中最多保留的定向会话对配额状态数，超限时按 LRU 淘汰最久未用项。
	PeerPairLRULimit = 256
)

var (
	// ErrPeerInvalidTarget 表示发件方或收件方会话 ID 非法（为空或自发自收）。
	ErrPeerInvalidTarget = errors.New("peer source and target session IDs must be non-empty and distinct")
	// ErrPeerEmptyMessage 表示互通来信正文为空。
	ErrPeerEmptyMessage = errors.New("peer message text cannot be empty")
	// ErrPeerMessageTooLong 表示互通来信超过 PeerMaxChars（20000 字符）上限。
	ErrPeerMessageTooLong = errors.New("peer message exceeds maximum length")
	// ErrPeerDuplicate 表示 30s 去重窗口内重复发送了完全相同的原文。
	ErrPeerDuplicate = errors.New("duplicate peer message within dedup window")
	// ErrPeerRateLimited 表示当前定向会话对令牌桶余额不足。
	ErrPeerRateLimited = errors.New("peer session pair rate limit exceeded")
)

type peerPairKey struct {
	from string
	to   string
}

type peerPairState struct {
	key        peerPairKey
	tokens     float64
	lastRefill time.Time
	recent     map[string]time.Time
	lruElem    *list.Element
}

// PeerPacer 线程安全地为定向会话对提供发送前校验（Check）与投递成功后扣费记账（Commit）。
type PeerPacer struct {
	mu        sync.Mutex
	clock     func() time.Time
	pairLimit int
	pairs     map[peerPairKey]*peerPairState
	lru       *list.List
}

// NewPeerPacer 创建使用默认参数与系统时钟的会话互通限流去重器。
func NewPeerPacer() *PeerPacer {
	return NewPeerPacerWithClock(nil)
}

// NewPeerPacerWithClock 创建支持可注入时钟的会话互通限流去重器（clock 为空时使用 time.Now）。
func NewPeerPacerWithClock(clock func() time.Time) *PeerPacer {
	if clock == nil {
		clock = time.Now
	}
	return &PeerPacer{
		clock:     clock,
		pairLimit: PeerPairLRULimit,
		pairs:     map[peerPairKey]*peerPairState{},
		lru:       list.New(),
	}
}

// SetClock 替换时钟函数（供确定性单测控制时间推进）。
func (p *PeerPacer) SetClock(clock func() time.Time) {
	if p == nil {
		return
	}
	p.mu.Lock()
	if clock == nil {
		p.clock = time.Now
	} else {
		p.clock = clock
	}
	p.mu.Unlock()
}

func (p *PeerPacer) nowLocked() time.Time {
	if p.clock != nil {
		return p.clock()
	}
	return time.Now()
}

// Check 在真正投递前只读校验消息长度、30s 原文去重与令牌桶余量；绝不提前扣令牌或写入去重记录。
func (p *PeerPacer) Check(fromID, toID, text string) error {
	fromID = strings.TrimSpace(fromID)
	toID = strings.TrimSpace(toID)
	if fromID == "" || toID == "" || fromID == toID {
		return ErrPeerInvalidTarget
	}
	if strings.TrimSpace(text) == "" {
		return ErrPeerEmptyMessage
	}
	if n := utf8.RuneCountInString(text); n > PeerMaxChars {
		return fmt.Errorf("%w: got %d chars, limit %d", ErrPeerMessageTooLong, n, PeerMaxChars)
	}
	if p == nil {
		return nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	key := peerPairKey{from: fromID, to: toID}
	st := p.pairs[key]
	if st == nil {
		return nil
	}
	now := p.nowLocked()
	hash := peerTextHash(text)
	if sentAt, ok := st.recent[hash]; ok {
		elapsed := now.Sub(sentAt)
		if elapsed >= 0 && elapsed < PeerDedupWindow {
			return ErrPeerDuplicate
		}
	}
	if refilledTokens(st, now) < 1.0 {
		return ErrPeerRateLimited
	}
	return nil
}

// Commit 仅在宿主确认来信投递成功后调用，扣除 1 枚令牌、登记 30s 去重窗口并维护 256 对 LRU 上限。
func (p *PeerPacer) Commit(fromID, toID, text string) {
	if p == nil {
		return
	}
	fromID = strings.TrimSpace(fromID)
	toID = strings.TrimSpace(toID)
	if fromID == "" || toID == "" || fromID == toID || strings.TrimSpace(text) == "" {
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.nowLocked()
	key := peerPairKey{from: fromID, to: toID}
	st := p.pairs[key]
	if st == nil {
		st = &peerPairState{
			key:        key,
			tokens:     PeerBucketCapacity,
			lastRefill: now,
			recent:     map[string]time.Time{},
		}
		st.lruElem = p.lru.PushFront(st)
		p.pairs[key] = st
	} else {
		p.lru.MoveToFront(st.lruElem)
	}

	st.tokens = refilledTokens(st, now)
	st.lastRefill = now
	if st.tokens >= 1.0 {
		st.tokens -= 1.0
	} else {
		st.tokens = 0
	}

	pruneDedupWindow(st.recent, now)
	st.recent[peerTextHash(text)] = now

	limit := p.pairLimit
	if limit <= 0 {
		limit = PeerPairLRULimit
	}
	for p.lru.Len() > limit {
		back := p.lru.Back()
		if back == nil {
			break
		}
		evicted := back.Value.(*peerPairState)
		p.lru.Remove(back)
		delete(p.pairs, evicted.key)
	}
}

// ForgetSession 清理与指定会话（作为发件方或收件方）相关的全部配对限流与去重记录。
func (p *PeerPacer) ForgetSession(sessionID string) {
	if p == nil {
		return
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for key, st := range p.pairs {
		if key.from == sessionID || key.to == sessionID {
			if st.lruElem != nil {
				p.lru.Remove(st.lruElem)
			}
			delete(p.pairs, key)
		}
	}
}

// PairCount 返回当前内存 LRU 中活跃的定向会话对数量。
func (p *PeerPacer) PairCount() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.pairs)
}

func refilledTokens(st *peerPairState, now time.Time) float64 {
	elapsed := now.Sub(st.lastRefill).Seconds()
	if elapsed <= 0 {
		return st.tokens
	}
	avail := st.tokens + elapsed*PeerBucketRefillPerSec
	if avail > PeerBucketCapacity {
		return PeerBucketCapacity
	}
	return avail
}

func pruneDedupWindow(recent map[string]time.Time, now time.Time) {
	for h, ts := range recent {
		if d := now.Sub(ts); d >= PeerDedupWindow || d < 0 {
			delete(recent, h)
		}
	}
}

func peerTextHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
