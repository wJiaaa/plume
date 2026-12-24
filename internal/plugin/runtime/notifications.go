// notifications.go 实现宿主顶栏通知中心通用持久化注册表（ui.notifications），
// 按插件 ID 隔离存储、支持离线休眠态保活红点、支持宿主原子全量同步与点击回派插件。
package pluginruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/infra/storage/atomicfile"
)

const notificationsFileName = "plugin-notifications.json"

// PluginNotification 表示归属到具体插件的一条顶栏通用通知快照。
type PluginNotification struct {
	PluginID string
	Spec     pluginapi.NotificationSpec
}

type persistedNotificationsFile struct {
	Version int                                     `json:"version"`
	Plugins map[string][]pluginapi.NotificationSpec `json:"plugins"`
}

// NotificationManager 托管全部插件经 ui.notifications 发布的顶栏通知，实现 capext.NotificationOps。
type NotificationManager struct {
	path string

	mu        sync.RWMutex
	byPlugin  map[string]map[string]pluginapi.NotificationSpec
	transient map[string]bool
	onChanged func()
}

// NewNotificationManager 构造通用通知管理器，若存在持久化文件则自动加载合法条目。
func NewNotificationManager(dataDir string) *NotificationManager {
	var storePath string
	if dir := strings.TrimSpace(dataDir); dir != "" {
		storePath = filepath.Join(filepath.Clean(dir), notificationsFileName)
	}
	m := &NotificationManager{
		path:      storePath,
		byPlugin:  make(map[string]map[string]pluginapi.NotificationSpec),
		transient: make(map[string]bool),
	}
	m.loadFromDisk()
	return m
}

// SetChangedCallback 注册通知集变化时的轻量刷新通知回调。
func (m *NotificationManager) SetChangedCallback(fn func()) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onChanged = fn
	m.mu.Unlock()
}

func (m *NotificationManager) loadFromDisk() {
	if m.path == "" {
		return
	}
	raw, err := os.ReadFile(m.path)
	if err != nil {
		return
	}
	var disk persistedNotificationsFile
	if err := json.Unmarshal(raw, &disk); err != nil {
		return
	}
	for pid, list := range disk.Plugins {
		cleanPID := strings.TrimSpace(pid)
		if cleanPID == "" {
			continue
		}
		for _, spec := range list {
			item := spec
			if err := pluginapi.ValidateNotificationSpec(&item); err != nil {
				continue
			}
			if m.byPlugin[cleanPID] == nil {
				m.byPlugin[cleanPID] = make(map[string]pluginapi.NotificationSpec)
			}
			m.byPlugin[cleanPID][item.ID] = item
		}
	}
}

func (m *NotificationManager) saveLocked() error {
	if m.path == "" {
		return nil
	}
	out := persistedNotificationsFile{
		Version: 1,
		Plugins: make(map[string][]pluginapi.NotificationSpec, len(m.byPlugin)),
	}
	for pid, items := range m.byPlugin {
		if len(items) == 0 || m.transient[pid] {
			continue
		}
		list := make([]pluginapi.NotificationSpec, 0, len(items))
		for _, spec := range items {
			list = append(list, spec)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		out.Plugins[pid] = list
	}
	raw, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		return err
	}
	return atomicfile.WritePrivate(m.path, raw)
}

func (m *NotificationManager) notifyChanged(cb func()) {
	if cb != nil {
		cb()
	}
}

// UpsertNotification 创建或更新调用插件的一条持久通知。
func (m *NotificationManager) UpsertNotification(pluginID string, spec pluginapi.NotificationSpec) (pluginapi.NotificationUpsertResponse, error) {
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return pluginapi.NotificationUpsertResponse{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "missing caller plugin id")
	}
	if err := pluginapi.ValidateNotificationSpec(&spec); err != nil {
		return pluginapi.NotificationUpsertResponse{}, err
	}
	m.mu.Lock()
	bucket := m.byPlugin[pid]
	if bucket == nil {
		bucket = make(map[string]pluginapi.NotificationSpec)
		m.byPlugin[pid] = bucket
	}
	delete(m.transient, pid)
	prev, existed := bucket[spec.ID]
	if !existed && len(bucket) >= pluginapi.MaxNotificationsPerPlugin {
		m.mu.Unlock()
		return pluginapi.NotificationUpsertResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "plugin notification limit exceeded")
	}
	bucket[spec.ID] = spec
	err := m.saveLocked()
	if err != nil {
		if existed {
			bucket[spec.ID] = prev
		} else {
			delete(bucket, spec.ID)
		}
	}
	cb := m.onChanged
	m.mu.Unlock()
	if err != nil {
		return pluginapi.NotificationUpsertResponse{}, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to persist notification: "+err.Error())
	}
	m.notifyChanged(cb)
	return pluginapi.NotificationUpsertResponse{Notification: spec}, nil
}

// RemoveNotification 删除调用插件的指定通知。
func (m *NotificationManager) RemoveNotification(pluginID, id string) (pluginapi.NotificationRemoveResponse, error) {
	pid := strings.TrimSpace(pluginID)
	nid := strings.TrimSpace(id)
	if pid == "" || nid == "" {
		return pluginapi.NotificationRemoveResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "notification id is required")
	}
	m.mu.Lock()
	bucket := m.byPlugin[pid]
	prev, existed := bucket[nid]
	removed := 0
	var err error
	if existed {
		delete(bucket, nid)
		if len(bucket) == 0 {
			delete(m.byPlugin, pid)
		}
		removed = 1
		err = m.saveLocked()
		if err != nil {
			if m.byPlugin[pid] == nil {
				m.byPlugin[pid] = make(map[string]pluginapi.NotificationSpec)
			}
			m.byPlugin[pid][nid] = prev
		}
	}
	cb := m.onChanged
	m.mu.Unlock()
	if err != nil {
		return pluginapi.NotificationRemoveResponse{}, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to persist notification removal: "+err.Error())
	}
	if removed > 0 {
		m.notifyChanged(cb)
	}
	return pluginapi.NotificationRemoveResponse{OK: true, Removed: removed}, nil
}

// ListNotifications 列举调用插件发布的全部持久通知。
func (m *NotificationManager) ListNotifications(pluginID string) (pluginapi.NotificationListResponse, error) {
	pid := strings.TrimSpace(pluginID)
	m.mu.RLock()
	bucket := m.byPlugin[pid]
	out := make([]pluginapi.NotificationSpec, 0, len(bucket))
	for _, spec := range bucket {
		out = append(out, spec)
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return pluginapi.NotificationListResponse{Notifications: out}, nil
}

// ClearNotifications 清空调用插件发布的全部持久通知。
func (m *NotificationManager) ClearNotifications(pluginID string) (pluginapi.NotificationClearResponse, error) {
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return pluginapi.NotificationClearResponse{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "missing caller plugin id")
	}
	m.mu.Lock()
	prev := m.byPlugin[pid]
	removed := len(prev)
	var err error
	if removed > 0 {
		delete(m.byPlugin, pid)
		err = m.saveLocked()
		if err != nil {
			m.byPlugin[pid] = prev
		}
	}
	cb := m.onChanged
	m.mu.Unlock()
	if err != nil {
		return pluginapi.NotificationClearResponse{}, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to persist notification clear: "+err.Error())
	}
	if removed > 0 {
		m.notifyChanged(cb)
	}
	return pluginapi.NotificationClearResponse{OK: true, Removed: removed}, nil
}

// ReplacePluginNotifications 原子替换指定插件的全部运行期通知集合（供进程内适配器如待审批任务直接同步至统一通知通道，不落盘临时审批）。
func (m *NotificationManager) ReplacePluginNotifications(pluginID string, specs []pluginapi.NotificationSpec, persist bool) {
	if m == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return
	}
	next := make(map[string]pluginapi.NotificationSpec, len(specs))
	for _, s := range specs {
		cp := s
		if err := pluginapi.ValidateNotificationSpec(&cp); err != nil {
			continue
		}
		next[cp.ID] = cp
	}
	m.mu.Lock()
	prev := m.byPlugin[pid]
	if notificationBucketsEqual(prev, next) {
		m.mu.Unlock()
		return
	}
	if len(next) == 0 {
		delete(m.byPlugin, pid)
		delete(m.transient, pid)
	} else {
		m.byPlugin[pid] = next
		if persist {
			delete(m.transient, pid)
		} else {
			m.transient[pid] = true
		}
	}
	if persist {
		_ = m.saveLocked()
	}
	cb := m.onChanged
	m.mu.Unlock()
	m.notifyChanged(cb)
}

// FindPluginsBySession 按关联会话 ID 查找全部发布过通知的插件 ID（按优先级升序、插件 ID 字典序去重）。
// 仅用于业务唤醒，绝不授予 sessions.read(scope=owned) 数据读取权限。
func (m *NotificationManager) FindPluginsBySession(sessionID string) []string {
	if m == nil {
		return nil
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil
	}
	type rankedPlugin struct {
		pid string
		pri int
	}
	m.mu.RLock()
	bestByPID := make(map[string]int)
	for pid, bucket := range m.byPlugin {
		for _, spec := range bucket {
			if spec.SessionID != sid {
				continue
			}
			if cur, ok := bestByPID[pid]; !ok || spec.Priority < cur {
				bestByPID[pid] = spec.Priority
			}
		}
	}
	m.mu.RUnlock()
	if len(bestByPID) == 0 {
		return nil
	}
	ranked := make([]rankedPlugin, 0, len(bestByPID))
	for pid, pri := range bestByPID {
		ranked = append(ranked, rankedPlugin{pid: pid, pri: pri})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].pri != ranked[j].pri {
			return ranked[i].pri < ranked[j].pri
		}
		return ranked[i].pid < ranked[j].pid
	})
	out := make([]string, len(ranked))
	for i, item := range ranked {
		out[i] = item.pid
	}
	return out
}

// FindPluginBySession 按关联会话 ID 查找最高优先级发布过通知的插件 ID。
func (m *NotificationManager) FindPluginBySession(sessionID string) string {
	ids := m.FindPluginsBySession(sessionID)
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}

// SnapshotEnabled 返回全部已启用插件的通知快照，按 Priority 升序、PluginID 与 ID 字典序稳定排列。
func (m *NotificationManager) SnapshotEnabled(isEnabled func(pluginID string) bool) []PluginNotification {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	var out []PluginNotification
	for pid, bucket := range m.byPlugin {
		if isEnabled != nil && !isEnabled(pid) {
			continue
		}
		for _, spec := range bucket {
			out = append(out, PluginNotification{PluginID: pid, Spec: spec})
		}
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Spec.Priority != out[j].Spec.Priority {
			return out[i].Spec.Priority < out[j].Spec.Priority
		}
		if out[i].PluginID != out[j].PluginID {
			return out[i].PluginID < out[j].PluginID
		}
		return out[i].Spec.ID < out[j].Spec.ID
	})
	return out
}

func notificationBucketsEqual(a, b map[string]pluginapi.NotificationSpec) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok {
			return false
		}
		if va.ID != vb.ID || va.Title != vb.Title || va.Status != vb.Status || va.Tone != vb.Tone ||
			va.Unread != vb.Unread || va.Priority != vb.Priority || va.SessionID != vb.SessionID ||
			va.PageSlotID != vb.PageSlotID || va.AutoReadOnPage != vb.AutoReadOnPage ||
			va.ActionID != vb.ActionID || !slices.Equal(va.Payload, vb.Payload) {
			return false
		}
	}
	return true
}

// Notifications 返回宿主顶栏通知中心通用持久化注册表。
func (rt *Runtime) Notifications() *NotificationManager {
	if rt == nil {
		return nil
	}
	return rt.notifs
}

// DispatchNotificationClick 异步按需唤醒目标插件处理用户对顶栏持久通知的点击回调（host.callback: notification.clicked）。
func (rt *Runtime) DispatchNotificationClick(pluginID string, payload pluginapi.NotificationClickedPayload) {
	if rt == nil || rt.host == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	cb := pluginapi.HostCallbackRequest{
		Name:      pluginapi.CallbackNotificationClicked,
		EventID:   fmt.Sprintf("notif-%d", rt.hookSeq.Add(1)),
		SessionID: strings.TrimSpace(payload.SessionID),
		Payload:   raw,
	}
	rt.mu.Lock()
	if rt.closing.Load() || rt.IsClosed() {
		rt.mu.Unlock()
		return
	}
	rt.serviceLifecycleWG.Add(1)
	rt.mu.Unlock()

	go func() {
		defer rt.serviceLifecycleWG.Done()
		ctx, cancel := context.WithTimeout(rt.workerBaseCtx(), 15*time.Second)
		defer cancel()
		if err := rt.host.DeliverCallback(ctx, pid, cb); err != nil {
			var perr *pluginapi.Error
			if !errors.As(err, &perr) || perr.Code != pluginapi.CodeNotFound {
				rt.reportError("notification-click:"+pid, err)
			}
		}
	}()
}
