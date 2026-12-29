// local_bus.go 提供同一插件内多 TSX 槽位（page ↔ page_sidebar ↔ page_header ↔ panel ↔ modal）的零 IPC 本地共享状态与广播总线，
// 严格按 pluginID 隔离、限制键数与载荷上限，随插件停用或宿主关闭自动清空（零 sync.Mutex）。
package tsxhost

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	maxLocalStateKeysPerPlugin = 64
	maxLocalPayloadBytes       = 256 * 1024
)

type pluginLocalStateBucket struct {
	entries sync.Map // key -> []byte (canonical JSON)
	count   atomic.Int32
}

type pluginLocalStore struct {
	byPlugin sync.Map // pluginID -> *pluginLocalStateBucket
}

func (s *pluginLocalStore) get(pluginID, key string) any {
	pid := strings.TrimSpace(pluginID)
	k := strings.TrimSpace(key)
	if s == nil || pid == "" || k == "" {
		return nil
	}
	bVal, ok := s.byPlugin.Load(pid)
	if !ok {
		return nil
	}
	rawVal, hit := bVal.(*pluginLocalStateBucket).entries.Load(k)
	if !hit {
		return nil
	}
	raw, ok := rawVal.([]byte)
	if !ok {
		return nil
	}
	return decodeJSONAny(raw)
}

func (s *pluginLocalStore) set(pluginID, key string, raw []byte) bool {
	pid := strings.TrimSpace(pluginID)
	k := strings.TrimSpace(key)
	if s == nil || pid == "" || k == "" || len(raw) > maxLocalPayloadBytes {
		return false
	}
	bVal, _ := s.byPlugin.LoadOrStore(pid, &pluginLocalStateBucket{})
	bucket := bVal.(*pluginLocalStateBucket)
	if len(raw) == 0 {
		if _, loaded := bucket.entries.LoadAndDelete(k); loaded {
			bucket.count.Add(-1)
		}
		return true
	}
	cp := bytes.Clone(raw)
	if _, loaded := bucket.entries.LoadOrStore(k, cp); !loaded {
		if bucket.count.Add(1) > maxLocalStateKeysPerPlugin {
			bucket.entries.Delete(k)
			bucket.count.Add(-1)
			return false
		}
		return true
	}
	bucket.entries.Store(k, cp)
	return true
}

func (s *pluginLocalStore) clearPlugin(pluginID string) {
	pid := strings.TrimSpace(pluginID)
	if s == nil || pid == "" {
		return
	}
	s.byPlugin.Delete(pid)
}

func (s *pluginLocalStore) clearAll() {
	if s == nil {
		return
	}
	s.byPlugin.Range(func(k, _ any) bool {
		s.byPlugin.Delete(k)
		return true
	})
}

func marshalLocalPayload(value any) ([]byte, bool) {
	if value == nil {
		return nil, true
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, true
	}
	if len(trimmed) > maxLocalPayloadBytes {
		return nil, false
	}
	return trimmed, true
}

// PublishLocal 在同一插件全部存活的 TSX 表面间直接广播进程内本地事件（零 IPC 往返、严禁跨插件投递）。
func (b *pluginHostBridge) PublishLocal(topic string, payload any) bool {
	if b == nil || b.ctrl == nil || b.rec == nil || b.rec.closed.Load() {
		return false
	}
	cleanTopic := strings.TrimSpace(topic)
	if cleanTopic == "" || len(cleanTopic) > 128 {
		return false
	}
	raw, ok := marshalLocalPayload(payload)
	if !ok {
		return false
	}
	b.ctrl.emitPluginLocalEvent(b.rec.spec.PluginID, b.rec.spec.SurfaceID, "local", map[string]any{
		"topic":           cleanTopic,
		"payload":         decodeJSONAny(raw),
		"sourceSurfaceId": b.rec.spec.SurfaceID,
	})
	return true
}

// GetLocalState 读取归属当前插件的进程内本地共享状态（供 page / page_sidebar / page_header / panel 零延迟共享选态与未读标记）。
func (b *pluginHostBridge) GetLocalState(key string) any {
	if b == nil || b.ctrl == nil || b.rec == nil || b.rec.closed.Load() {
		return nil
	}
	return b.ctrl.localStore.get(b.rec.spec.PluginID, key)
}

// SetLocalState 更新归属当前插件的进程内本地共享状态，并立即向同插件其余存活 TSX 表面推送 localState 事件。
func (b *pluginHostBridge) SetLocalState(key string, value any) bool {
	if b == nil || b.ctrl == nil || b.rec == nil || b.rec.closed.Load() {
		return false
	}
	cleanKey := strings.TrimSpace(key)
	if cleanKey == "" || len(cleanKey) > 128 {
		return false
	}
	raw, ok := marshalLocalPayload(value)
	if !ok {
		return false
	}
	if !b.ctrl.localStore.set(b.rec.spec.PluginID, cleanKey, raw) {
		return false
	}
	b.ctrl.emitPluginLocalEvent(b.rec.spec.PluginID, b.rec.spec.SurfaceID, "localState", map[string]any{
		"key":             cleanKey,
		"value":           decodeJSONAny(raw),
		"sourceSurfaceId": b.rec.spec.SurfaceID,
	})
	return true
}

func (c *Controller) emitPluginLocalEvent(pluginID, sourceSurfaceID, eventName string, body map[string]any) {
	if c == nil || pluginID == "" {
		return
	}
	snap := c.liveSurfaces.Load()
	if snap == nil {
		return
	}
	for _, target := range *snap {
		if target == nil || target.closed.Load() || target.app == nil {
			continue
		}
		if target.spec.PluginID != pluginID || target.spec.SurfaceID == sourceSurfaceID {
			continue
		}
		target.app.Emit(eventName, body)
	}
}
