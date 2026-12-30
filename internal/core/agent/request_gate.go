// request_gate.go 实现发包前串行世代准入闸门（RequestGate），在并发隐私撤销、策略收紧或历史截断时立即拦截在途旧世代计划。
package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"plume/internal/core/session"
)

// ErrStaleContextVersion 表示编译产物对应的上下文世代已被并发撤销、策略收紧或历史变更淘汰，严禁继续发包。
var ErrStaleContextVersion = errors.New("agent: stale context version rejected by request gate")

// RequestGate 在模型或外部引擎实际发包前核验 ContextPlan 世代未过期，杜绝撤销竞态下旧计划漏发。
type RequestGate interface {
	Admit(ctx context.Context, sessionID string, ver ContextVersion) (release func(), err error)
}

type sessionGateEntry struct {
	mu     sync.RWMutex
	minVer ContextVersion
}

// SerialRequestGate 提供按会话分片读写锁串行化的世代准入闸门：
// Admit 持读锁核对内存最新失效水位与 SQLite 权威版本，Invalidate/WithInvalidationLock 持写锁推进水位并阻塞过期发包。
type SerialRequestGate struct {
	store     *session.Store
	entriesMu sync.Mutex
	entries   map[string]*sessionGateEntry
}

// NewSerialRequestGate 构造绑定会话持久化库的串行世代准入闸门（store 可为 nil，退化为纯内存世代校验）。
func NewSerialRequestGate(store *session.Store) *SerialRequestGate {
	return &SerialRequestGate{
		store:   store,
		entries: make(map[string]*sessionGateEntry),
	}
}

func (g *SerialRequestGate) entryOf(sessionID string) *sessionGateEntry {
	sid := strings.TrimSpace(sessionID)
	g.entriesMu.Lock()
	defer g.entriesMu.Unlock()
	if g.entries == nil {
		g.entries = make(map[string]*sessionGateEntry)
	}
	ent := g.entries[sid]
	if ent == nil {
		ent = &sessionGateEntry{}
		g.entries[sid] = ent
	}
	return ent
}

// Admit 校验 ver 未落后于内存失效水位与存储最新世代；通过时返回必须成对调用的 release 释放回调。
func (g *SerialRequestGate) Admit(ctx context.Context, sessionID string, ver ContextVersion) (func(), error) {
	if g == nil {
		return func() {}, nil
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return func() {}, nil
	}
	ent := g.entryOf(sid)
	ent.mu.RLock()

	if minVer := ent.minVer; isVersionStale(ver, minVer) {
		ent.mu.RUnlock()
		return nil, fmt.Errorf("%w: compiled=%+v required>=%+v", ErrStaleContextVersion, ver, minVer)
	}
	if g.store != nil {
		rec, err := g.store.ContextStrict(ctx, sid)
		if err != nil {
			ent.mu.RUnlock()
			return nil, err
		}
		live := ContextVersion{
			Epoch:           rec.State.Epoch,
			HistoryRevision: rec.State.HistoryRevision,
			PolicyRevision:  rec.State.PolicyRevision,
			RevocationGen:   rec.State.RevocationGen,
		}
		if isVersionStale(ver, live) {
			ent.mu.RUnlock()
			return nil, fmt.Errorf("%w: compiled=%+v live=%+v", ErrStaleContextVersion, ver, live)
		}
	}

	var once sync.Once
	return func() {
		once.Do(ent.mu.RUnlock)
	}, nil
}

// Invalidate 持写锁推进指定会话的内存最小可接受世代水位，确保后续或并发等待中的旧世代 Admit 一律被拒。
func (g *SerialRequestGate) Invalidate(sessionID string, minVer ContextVersion) {
	if g == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	ent := g.entryOf(sid)
	ent.mu.Lock()
	ent.minVer = mergeMaxVersion(ent.minVer, minVer)
	ent.mu.Unlock()
}

// WithInvalidationLock 在会话级写锁保护下执行撤销或策略收紧变更，并同步推进门禁最小世代，
// 保证“持久化撤销”与“阻断旧世代发包”原子衔接。
func (g *SerialRequestGate) WithInvalidationLock(sessionID string, mutate func() (ContextVersion, error)) error {
	if mutate == nil {
		return nil
	}
	sid := strings.TrimSpace(sessionID)
	if g == nil || sid == "" {
		_, err := mutate()
		return err
	}
	ent := g.entryOf(sid)
	ent.mu.Lock()
	defer ent.mu.Unlock()
	nextVer, err := mutate()
	if err != nil {
		return err
	}
	ent.minVer = mergeMaxVersion(ent.minVer, nextVer)
	return nil
}

// ForgetSession 释放已删除会话在门禁中的锁条目与水位缓存。
func (g *SerialRequestGate) ForgetSession(sessionID string) {
	if g == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	g.entriesMu.Lock()
	delete(g.entries, sid)
	g.entriesMu.Unlock()
}

func isVersionStale(compiled, required ContextVersion) bool {
	return compiled.Epoch < required.Epoch ||
		compiled.RevocationGen < required.RevocationGen ||
		compiled.PolicyRevision < required.PolicyRevision ||
		compiled.HistoryRevision < required.HistoryRevision
}

func mergeMaxVersion(a, b ContextVersion) ContextVersion {
	return ContextVersion{
		Epoch:           max(a.Epoch, b.Epoch),
		HistoryRevision: max(a.HistoryRevision, b.HistoryRevision),
		PolicyRevision:  max(a.PolicyRevision, b.PolicyRevision),
		RevocationGen:   max(a.RevocationGen, b.RevocationGen),
	}
}
