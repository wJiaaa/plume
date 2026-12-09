// session_scope.go 实现基于 SurfaceID 前缀（session:<sessionId>:<key>）的原生轻槽位会话作用域解析与按会话合批发布。
package uibatch

import (
	"strings"

	"github.com/wJiaaa/plume/pkg/uischema"
)

const sessionSurfacePrefix = "session:"

// ParseSessionScopeFromSurfaceID 从 ui.publish 的 surfaceId 中解析可选会话作用域：
// 形如 "session:<sessionId>:<surfaceKey>" 且两段均非空且不含空白时返回 <sessionId>，否则返回 ""（全局可见）。
func ParseSessionScopeFromSurfaceID(surfaceID string) string {
	if !strings.HasPrefix(surfaceID, sessionSurfacePrefix) {
		return ""
	}
	rest := surfaceID[len(sessionSurfacePrefix):]
	sid, tail, ok := strings.Cut(rest, ":")
	if !ok || sid == "" || tail == "" {
		return ""
	}
	if strings.ContainsAny(sid, " \t\r\n") {
		return ""
	}
	return sid
}

// PublishForSession 合并或插入一条可选绑定到 sessionID 的经验证 UI 文档。
// 当 sessionID 非空且文档标记为 Disabled 且无节点时，视作清空该会话槽位：删除旧记录、归还文档配额并触发一次快照投递。
func (b *UIBatch) PublishForSession(
	pluginID, displayName, generation, sessionID string,
	revision uint64,
	doc uischema.Document,
	rawBytes int,
) bool {
	if pluginID == "" || generation == "" || revision < 1 || revision > uischema.MaxRevision || rawBytes <= 0 || rawBytes > uischema.MaxDocumentBytes {
		b.recordDrop()
		return false
	}
	if err := doc.Validate(); err != nil {
		b.recordDrop()
		return false
	}
	sid := strings.TrimSpace(sessionID)

	b.mu.Lock()
	if b.closed {
		b.dropped++
		b.mu.Unlock()
		return false
	}
	if gens := b.revokedGen[pluginID]; gens != nil {
		if _, dead := gens[generation]; dead {
			b.dropped++
			b.mu.Unlock()
			return false
		}
	}

	k := docKey{pluginID: pluginID, generation: generation, sessionID: sid, docID: doc.ID}
	clearSessionDoc := sid != "" && doc.Disabled && len(doc.Nodes) == 0
	if prev, exists := b.docs[k]; exists {
		if revision <= prev.pub.Revision {
			b.dropped++
			b.mu.Unlock()
			return false
		}
		if clearSessionDoc {
			delete(b.docs, k)
			b.totalBytes -= prev.size
			b.perPluginCount[pluginID]--
			if b.perPluginCount[pluginID] <= 0 {
				delete(b.perPluginCount, pluginID)
			}
			b.dirty = true
			dispatchNow := b.scheduleLocked()
			b.mu.Unlock()
			if dispatchNow {
				b.deliver(b.flush)
			}
			return true
		}
		nextTotal := b.totalBytes - prev.size + rawBytes
		if nextTotal > MaxTotalPendingUIBytes {
			b.dropped++
			b.mu.Unlock()
			return false
		}
		b.docs[k] = storedDoc{
			pub: PublishedDocument{
				PluginID:    pluginID,
				DisplayName: displayName,
				Generation:  generation,
				SessionID:   sid,
				Revision:    revision,
				Document:    doc.Clone(),
			},
			size: rawBytes,
		}
		b.totalBytes = nextTotal
	} else {
		if clearSessionDoc {
			b.mu.Unlock()
			return true
		}
		if b.perPluginCount[pluginID] >= MaxDocsPerPlugin || b.totalBytes+rawBytes > MaxTotalPendingUIBytes {
			b.dropped++
			b.mu.Unlock()
			return false
		}
		b.docs[k] = storedDoc{
			pub: PublishedDocument{
				PluginID:    pluginID,
				DisplayName: displayName,
				Generation:  generation,
				SessionID:   sid,
				Revision:    revision,
				Document:    doc.Clone(),
			},
			size: rawBytes,
		}
		b.perPluginCount[pluginID]++
		b.totalBytes += rawBytes
	}

	b.dirty = true
	dispatchNow := b.scheduleLocked()
	b.mu.Unlock()

	if dispatchNow {
		b.deliver(b.flush)
	}
	return true
}
