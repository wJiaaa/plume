// approval_claims.go 提供线程安全的引用计数审批认领管理器，管理子会话审批展示归属，防止切换面板标签时闪烁或重复弹窗。
package workflow

import "sync"

type approvalClaimEntry struct {
	id       uint64
	ownerKey string
}

// ApprovalClaims 以引用计数方式管理子会话的审批展示归属，防止切换面板标签时出现审批闪烁或重复弹窗。
type ApprovalClaims struct {
	mu        sync.RWMutex
	nextID    uint64
	bySession map[string][]approvalClaimEntry
}

// NewApprovalClaims 创建线程安全的引用计数审批认领管理器。
func NewApprovalClaims() *ApprovalClaims {
	return &ApprovalClaims{bySession: map[string][]approvalClaimEntry{}}
}

// Claim 为指定会话登记一条由 ownerKey 持有的审批认领，返回幂等释放函数；
// 多个面板/标签同时认领时引用计数累加，仅当全部释放后才解除认领。
func (c *ApprovalClaims) Claim(sessionID, ownerKey string) func() {
	if c == nil || sessionID == "" || ownerKey == "" {
		return func() {}
	}
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	c.bySession[sessionID] = append(c.bySession[sessionID], approvalClaimEntry{id: id, ownerKey: ownerKey})
	c.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() { c.releaseByID(sessionID, id) })
	}
}

func (c *ApprovalClaims) releaseByID(sessionID string, id uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entries := c.bySession[sessionID]
	for i, e := range entries {
		if e.id == id {
			entries = append(entries[:i], entries[i+1:]...)
			if len(entries) == 0 {
				delete(c.bySession, sessionID)
			} else {
				c.bySession[sessionID] = entries
			}
			return
		}
	}
}

// IsClaimed 报告指定会话当前是否存在至少一个有效审批认领。
func (c *ApprovalClaims) IsClaimed(sessionID string) bool {
	if c == nil || sessionID == "" {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.bySession[sessionID]) > 0
}

// Owner 返回指定会话当前生效的认领者标识（存在多个叠加认领时返回最近一次认领者），未认领返回空串。
func (c *ApprovalClaims) Owner(sessionID string) string {
	if c == nil || sessionID == "" {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	entries := c.bySession[sessionID]
	if len(entries) == 0 {
		return ""
	}
	return entries[len(entries)-1].ownerKey
}

// RefCount 返回指定会话当前的活跃认领引用计数。
func (c *ApprovalClaims) RefCount(sessionID string) int {
	if c == nil || sessionID == "" {
		return 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.bySession[sessionID])
}

// ReleaseOwner 一次性释放指定 ownerKey 在所有会话上持有的全部审批认领（如关闭整个插件面板时）。
func (c *ApprovalClaims) ReleaseOwner(ownerKey string) {
	if c == nil || ownerKey == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for sid, entries := range c.bySession {
		kept := entries[:0]
		for _, e := range entries {
			if e.ownerKey != ownerKey {
				kept = append(kept, e)
			}
		}
		if len(kept) == 0 {
			delete(c.bySession, sid)
		} else {
			c.bySession[sid] = kept
		}
	}
}

// ForgetSession 清除指定会话的全部审批认领记录（用于会话归档或删除）。
func (c *ApprovalClaims) ForgetSession(sessionID string) {
	if c == nil || sessionID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.bySession, sessionID)
}
