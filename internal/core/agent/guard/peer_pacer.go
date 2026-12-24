// peer_pacer.go 实现跨会话互通消息的长度校验、30s 原文去重、令牌桶限流、原子预留（Reserve/Finish）与 256 对 LRU 淘汰。
// 核心入口：PeerReservation、PeerPacer（Reserve、Finish、ForgetSession、PairCount、SetClock）。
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
	// PeerPairLRULimit 内存中最多保留的定向会话对配额状态数，超限时按 LRU 淘汰最久未用且无在途预留的项。
	PeerPairLRULimit = 256
)

var (
	// ErrPeerInvalidTarget 表示发件方或收件方会话 ID 非法（为空或自发自收）。
	ErrPeerInvalidTarget = errors.New("peer source and target session IDs must be non-empty and distinct")
	// ErrPeerEmptyMessage 表示互通来信正文为空。
	ErrPeerEmptyMessage = errors.New("peer message text cannot be empty")
	// ErrPeerMessageTooLong 表示互通来信超过 PeerMaxChars（20000 字符）上限。
	ErrPeerMessageTooLong = errors.New("peer message exceeds maximum length")
	// ErrPeerDuplicate 表示 30s 去重窗口内（含并发在途预留）重复发送了完全相同的原文。
	ErrPeerDuplicate = errors.New("duplicate peer message within dedup window")
	// ErrPeerRateLimited 表示当前定向会话对令牌桶余额不足。
	ErrPeerRateLimited = errors.New("peer session pair rate limit exceeded")
)

type peerPairKey struct {
	from string
	to   string
}

type peerPairState struct {
	key           peerPairKey
	tokens        float64
	lastRefill    time.Time
	recent        map[string]time.Time
	pendingHashes map[string]int
	inFlight      int
	lruElem       *list.Element
}

// PeerReservation 表示一次由 Reserve 原子预留的定向发信配额与去重占位；
// 调用方须在投递落地或失败后调用 Finish(res, accepted)，重复调用幂等安全。
type PeerReservation struct {
	key      peerPairKey
	hash     string
	state    *peerPairState
	finished bool
}

// PeerPacer 线程安全地为定向会话对提供原子预留（Reserve）与提交/回滚（Finish），消除并发 TOCTOU 穿透。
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

// Reserve 在单把互斥锁内原子校验消息长度、30s 原文去重（含并发在途预留）与令牌桶余量，
// 并立即扣除 1 枚令牌、登记在途占位且锁定该会话对不被 LRU 淘汰，直到配对的 Finish 被调用。
func (p *PeerPacer) Reserve(fromID, toID, text string) (*PeerReservation, error) {
	fromID = strings.TrimSpace(fromID)
	toID = strings.TrimSpace(toID)
	if fromID == "" || toID == "" || fromID == toID {
		return nil, ErrPeerInvalidTarget
	}
	if strings.TrimSpace(text) == "" {
		return nil, ErrPeerEmptyMessage
	}
	if n := utf8.RuneCountInString(text); n > PeerMaxChars {
		return nil, fmt.Errorf("%w: got %d chars, limit %d", ErrPeerMessageTooLong, n, PeerMaxChars)
	}
	if p == nil {
		return &PeerReservation{finished: true}, nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.nowLocked()
	key := peerPairKey{from: fromID, to: toID}
	hash := peerTextHash(text)
	st := p.pairs[key]
	if st != nil {
		pruneDedupWindow(st.recent, now)
		if st.pendingHashes[hash] > 0 {
			return nil, ErrPeerDuplicate
		}
		if sentAt, ok := st.recent[hash]; ok {
			if elapsed := now.Sub(sentAt); elapsed >= 0 && elapsed < PeerDedupWindow {
				return nil, ErrPeerDuplicate
			}
		}
		avail := refilledTokens(st, now)
		if avail < 1.0 {
			return nil, ErrPeerRateLimited
		}
		st.tokens = avail - 1.0
		st.lastRefill = now
		p.lru.MoveToFront(st.lruElem)
	} else {
		st = &peerPairState{
			key:           key,
			tokens:        PeerBucketCapacity - 1.0,
			lastRefill:    now,
			recent:        map[string]time.Time{},
			pendingHashes: map[string]int{},
		}
		st.lruElem = p.lru.PushFront(st)
		p.pairs[key] = st
	}

	st.inFlight++
	st.pendingHashes[hash]++
	p.evictLRULocked()
	return &PeerReservation{
		key:   key,
		hash:  hash,
		state: st,
	}, nil
}

// Finish 结束由 Reserve 获取的预留：
// accepted=true 时正式写入 30s 去重窗口并确认扣费；
// accepted=false 时撤回在途去重占位并归还 1 枚令牌（上限 PeerBucketCapacity）；
// 两种路径均解除会话对的 LRU 锁定并执行超限淘汰。对同一预留重复调用安全幂等。
func (p *PeerPacer) Finish(res *PeerReservation, accepted bool) {
	if p == nil || res == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if res.finished {
		return
	}
	res.finished = true

	st := res.state
	if st == nil || p.pairs[res.key] != st {
		return
	}
	if st.inFlight > 0 {
		st.inFlight--
	}
	if n := st.pendingHashes[res.hash]; n <= 1 {
		delete(st.pendingHashes, res.hash)
	} else {
		st.pendingHashes[res.hash] = n - 1
	}

	now := p.nowLocked()
	pruneDedupWindow(st.recent, now)
	if accepted {
		st.recent[res.hash] = now
		if st.lruElem != nil {
			p.lru.MoveToFront(st.lruElem)
		}
	} else {
		avail := refilledTokens(st, now) + 1.0
		if avail > PeerBucketCapacity {
			avail = PeerBucketCapacity
		}
		st.tokens = avail
		st.lastRefill = now
		// 若该配对既无历史去重记录也无其他在途预留且满桶，移除空壳不占 LRU 名额。
		if st.inFlight == 0 && len(st.recent) == 0 && st.tokens >= PeerBucketCapacity {
			if st.lruElem != nil {
				p.lru.Remove(st.lruElem)
			}
			delete(p.pairs, st.key)
		}
	}
	p.evictLRULocked()
}

func (p *PeerPacer) evictLRULocked() {
	limit := p.pairLimit
	if limit <= 0 {
		limit = PeerPairLRULimit
	}
	if p.lru.Len() <= limit {
		return
	}
	for elem := p.lru.Back(); elem != nil && p.lru.Len() > limit; {
		prev := elem.Prev()
		cand := elem.Value.(*peerPairState)
		// 存在在途预留的配对受锁定保护，跳过淘汰以避免回滚/提交丢失配额状态。
		if cand.inFlight > 0 {
			elem = prev
			continue
		}
		p.lru.Remove(elem)
		delete(p.pairs, cand.key)
		elem = prev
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
