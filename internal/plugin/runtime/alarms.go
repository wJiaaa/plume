// alarms.go 实现宿主级通用持久化闹钟引擎（alarms.manage），负责独立原子落盘、单一轻量时钟轮询、
// 启动补跑一次（fire_once）及按需唤醒对应插件派发 alarm.fired 事件（与任何插件业务完全解耦）。
package pluginruntime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/infra/storage/atomicfile"
)

const (
	defaultAlarmTickInterval        = 15 * time.Second
	defaultAlarmStartupCatchupDelay = 5 * time.Second
	alarmFileName                   = "plugin-alarms.json"
)

type persistedAlarmEntry struct {
	PluginID string                `json:"pluginId"`
	Record   pluginapi.AlarmRecord `json:"record"`
}

type persistedAlarmsFile struct {
	Version int                   `json:"version"`
	Alarms  []persistedAlarmEntry `json:"alarms"`
}

// AlarmManagerOptions 配置通用闹钟引擎的时钟、扫描周期、启动补跑延迟及外部依赖回调。
type AlarmManagerOptions struct {
	DataDir             string
	Clock               func() time.Time
	TickInterval        time.Duration
	StartupCatchupDelay time.Duration
	IsPluginEnabled     func(pluginID string) bool
	OnFire              func(ctx context.Context, pluginID string, payload pluginapi.AlarmFiredPayload)
}

type alarmKey struct {
	pluginID string
	alarmID  string
}

// AlarmManager 托管全部插件的通用持久化闹钟（按 pluginID 命名空间隔离），实现 capext.AlarmOps。
type AlarmManager struct {
	path         string
	nowFn        func() time.Time
	tickInterval time.Duration
	catchupDelay time.Duration
	isEnabled    func(string) bool
	onFire       func(context.Context, string, pluginapi.AlarmFiredPayload)

	mu       sync.Mutex
	alarms   map[alarmKey]pluginapi.AlarmRecord
	inFlight map[alarmKey]struct{}
	started  bool
	closed   bool
	stopCh   chan struct{}
	doneCh   chan struct{}
	wg       sync.WaitGroup
}

// NewAlarmManager 初始化通用闹钟管理器，若存在 <DataDir>/plugin-alarms.json 则自动恢复合法条目。
func NewAlarmManager(opts AlarmManagerOptions) *AlarmManager {
	nowFn := opts.Clock
	if nowFn == nil {
		nowFn = time.Now
	}
	tick := opts.TickInterval
	if tick <= 0 {
		tick = defaultAlarmTickInterval
	}
	catchup := opts.StartupCatchupDelay
	if catchup == 0 {
		catchup = defaultAlarmStartupCatchupDelay
	}
	var storePath string
	if dir := strings.TrimSpace(opts.DataDir); dir != "" {
		storePath = filepath.Join(filepath.Clean(dir), alarmFileName)
	}
	m := &AlarmManager{
		path:         storePath,
		nowFn:        nowFn,
		tickInterval: tick,
		catchupDelay: catchup,
		isEnabled:    opts.IsPluginEnabled,
		onFire:       opts.OnFire,
		alarms:       make(map[alarmKey]pluginapi.AlarmRecord),
		inFlight:     make(map[alarmKey]struct{}),
		stopCh:       make(chan struct{}),
		doneCh:       make(chan struct{}),
	}
	m.loadFromDisk()
	return m
}

func (m *AlarmManager) loadFromDisk() {
	if m.path == "" {
		return
	}
	raw, err := os.ReadFile(m.path)
	if err != nil {
		return
	}
	var disk persistedAlarmsFile
	if err := json.Unmarshal(raw, &disk); err != nil {
		return
	}
	for _, entry := range disk.Alarms {
		pid := strings.TrimSpace(entry.PluginID)
		if pid == "" {
			continue
		}
		spec := entry.Record.AlarmSpec
		if err := pluginapi.ValidateAlarmSpec(&spec); err != nil {
			continue
		}
		entry.Record.AlarmSpec = spec
		m.alarms[alarmKey{pluginID: pid, alarmID: spec.ID}] = entry.Record
	}
}

func (m *AlarmManager) saveLocked() error {
	if m.path == "" {
		return nil
	}
	entries := make([]persistedAlarmEntry, 0, len(m.alarms))
	for k, rec := range m.alarms {
		entries = append(entries, persistedAlarmEntry{PluginID: k.pluginID, Record: rec})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].PluginID != entries[j].PluginID {
			return entries[i].PluginID < entries[j].PluginID
		}
		return entries[i].Record.ID < entries[j].Record.ID
	})
	raw, err := json.MarshalIndent(persistedAlarmsFile{Version: 1, Alarms: entries}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		return err
	}
	return atomicfile.WritePrivate(m.path, raw)
}

// Start 启动单一后台时钟协程与可选的启动期补跑检查；幂等且受 ctx 与 Close 双重取消保护。
func (m *AlarmManager) Start(ctx context.Context) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.started || m.closed {
		m.mu.Unlock()
		return
	}
	m.started = true
	m.mu.Unlock()

	runCtx := cmp.Or(ctx, context.Background())
	go m.loop(runCtx)
}

// Close 幂等停止后台时钟协程并等待在途唤醒收敛退出。
func (m *AlarmManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	started := m.started
	close(m.stopCh)
	m.mu.Unlock()

	if started {
		<-m.doneCh
	}
	m.wg.Wait()
}

func (m *AlarmManager) loop(ctx context.Context) {
	defer close(m.doneCh)
	var catchupCh <-chan time.Time
	var catchupTimer *time.Timer
	if m.catchupDelay > 0 {
		catchupTimer = time.NewTimer(m.catchupDelay)
		defer catchupTimer.Stop()
		catchupCh = catchupTimer.C
	}
	ticker := time.NewTicker(m.tickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.stopCh:
			return
		case <-catchupCh:
			catchupCh = nil
			m.CheckDueNow(ctx, true)
		case <-ticker.C:
			m.CheckDueNow(ctx, false)
		}
	}
}

// SetAlarm 创建或覆写调用插件的一条通用闹钟，按宿主当前时钟计算下次触发时刻并原子落盘。
func (m *AlarmManager) SetAlarm(pluginID string, spec pluginapi.AlarmSpec) (pluginapi.AlarmSetResponse, error) {
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return pluginapi.AlarmSetResponse{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "missing caller plugin id")
	}
	if err := pluginapi.ValidateAlarmSpec(&spec); err != nil {
		return pluginapi.AlarmSetResponse{}, err
	}
	now := m.nowFn()
	nowMs := now.UnixMilli()

	m.mu.Lock()
	key := alarmKey{pluginID: pid, alarmID: spec.ID}
	_, exists := m.alarms[key]
	if !exists && m.countForPluginLocked(pid) >= pluginapi.MaxAlarmsPerPlugin {
		m.mu.Unlock()
		return pluginapi.AlarmSetResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "plugin alarm limit exceeded")
	}
	prev := m.alarms[key]
	rec := pluginapi.AlarmRecord{
		AlarmSpec:       spec,
		NextRunAtUnixMs: computeNextAlarmRunMs(spec, now),
		LastFiredAtMs:   prev.LastFiredAtMs,
		UpdatedAtUnixMs: nowMs,
	}
	m.alarms[key] = rec
	err := m.saveLocked()
	if err != nil {
		if exists {
			m.alarms[key] = prev
		} else {
			delete(m.alarms, key)
		}
	}
	m.mu.Unlock()
	if err != nil {
		return pluginapi.AlarmSetResponse{}, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to persist alarm: "+err.Error())
	}
	return pluginapi.AlarmSetResponse{Alarm: rec, ServerNowUnixMs: nowMs}, nil
}

// GetAlarm 查询调用插件的指定闹钟记录。
func (m *AlarmManager) GetAlarm(pluginID, alarmID string) (pluginapi.AlarmGetResponse, error) {
	pid := strings.TrimSpace(pluginID)
	aid := strings.TrimSpace(alarmID)
	if pid == "" || aid == "" {
		return pluginapi.AlarmGetResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "alarm id is required")
	}
	nowMs := m.nowFn().UnixMilli()
	m.mu.Lock()
	rec, ok := m.alarms[alarmKey{pluginID: pid, alarmID: aid}]
	m.mu.Unlock()
	if !ok {
		return pluginapi.AlarmGetResponse{Found: false, ServerNowUnixMs: nowMs}, nil
	}
	cp := rec
	return pluginapi.AlarmGetResponse{Found: true, Alarm: &cp, ServerNowUnixMs: nowMs}, nil
}

// ListAlarms 列举调用插件登记的全部闹钟（按 ID 稳定排序）。
func (m *AlarmManager) ListAlarms(pluginID string) (pluginapi.AlarmListResponse, error) {
	pid := strings.TrimSpace(pluginID)
	nowMs := m.nowFn().UnixMilli()
	m.mu.Lock()
	out := make([]pluginapi.AlarmRecord, 0)
	for k, rec := range m.alarms {
		if k.pluginID == pid {
			out = append(out, rec)
		}
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return pluginapi.AlarmListResponse{Alarms: out, ServerNowUnixMs: nowMs}, nil
}

// ClearAlarms 按 ID 删除单条闹钟，或当 all 为 true 时清空调用插件的全部闹钟。
func (m *AlarmManager) ClearAlarms(pluginID, alarmID string, all bool) (pluginapi.AlarmClearResponse, error) {
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return pluginapi.AlarmClearResponse{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "missing caller plugin id")
	}
	m.mu.Lock()
	removed := 0
	var backup map[alarmKey]pluginapi.AlarmRecord
	if all {
		backup = make(map[alarmKey]pluginapi.AlarmRecord)
		for k, rec := range m.alarms {
			if k.pluginID == pid {
				backup[k] = rec
				delete(m.alarms, k)
				removed++
			}
		}
	} else {
		aid := strings.TrimSpace(alarmID)
		if aid == "" {
			m.mu.Unlock()
			return pluginapi.AlarmClearResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "alarm id is required when all=false")
		}
		k := alarmKey{pluginID: pid, alarmID: aid}
		if rec, ok := m.alarms[k]; ok {
			backup = map[alarmKey]pluginapi.AlarmRecord{k: rec}
			delete(m.alarms, k)
			removed = 1
		}
	}
	var err error
	if removed > 0 {
		err = m.saveLocked()
		if err != nil {
			for k, rec := range backup {
				m.alarms[k] = rec
			}
		}
	}
	m.mu.Unlock()
	if err != nil {
		return pluginapi.AlarmClearResponse{}, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to persist alarm removal: "+err.Error())
	}
	return pluginapi.AlarmClearResponse{OK: true, Removed: removed}, nil
}

// PrunePlugins 清理已从目录彻底卸载的插件残留闹钟（仅在卸载后清理，普通停用保留配置）。
func (m *AlarmManager) PrunePlugins(known map[string]struct{}) {
	if m == nil || len(known) == 0 {
		return
	}
	m.mu.Lock()
	changed := false
	for k := range m.alarms {
		if _, ok := known[k.pluginID]; !ok {
			delete(m.alarms, k)
			changed = true
		}
	}
	if changed {
		_ = m.saveLocked()
	}
	m.mu.Unlock()
}

type dueAlarmFire struct {
	key     alarmKey
	payload pluginapi.AlarmFiredPayload
}

// CheckDueNow 扫描全部到期闹钟，推进下次触发时刻并异步按需唤醒对应插件。返回本次触发个数。
func (m *AlarmManager) CheckDueNow(ctx context.Context, isStartupCatchup bool) int {
	if m == nil {
		return 0
	}
	now := m.nowFn()
	nowMs := now.UnixMilli()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return 0
	}
	var toFire []dueAlarmFire
	dirty := false
	for k, rec := range m.alarms {
		if rec.NextRunAtUnixMs <= 0 || rec.NextRunAtUnixMs > nowMs {
			continue
		}
		if m.isEnabled != nil && !m.isEnabled(k.pluginID) {
			continue
		}
		if _, busy := m.inFlight[k]; busy {
			continue
		}
		scheduledFor := rec.NextRunAtUnixMs
		lag := time.Duration(nowMs-scheduledFor) * time.Millisecond
		misfired := isStartupCatchup || lag > max(m.tickInterval*4, 2*time.Minute)
		shouldFire := !misfired || rec.MisfirePolicy == pluginapi.AlarmMisfireFireOnce

		if rec.Kind == pluginapi.AlarmKindOnce {
			delete(m.alarms, k)
		} else {
			rec.NextRunAtUnixMs = computeNextAlarmRunMs(rec.AlarmSpec, now)
			if shouldFire {
				rec.LastFiredAtMs = nowMs
			}
			rec.UpdatedAtUnixMs = nowMs
			m.alarms[k] = rec
		}
		dirty = true

		if !shouldFire {
			continue
		}
		m.inFlight[k] = struct{}{}
		toFire = append(toFire, dueAlarmFire{
			key: k,
			payload: pluginapi.AlarmFiredPayload{
				AlarmID:            k.alarmID,
				ScheduledForUnixMs: scheduledFor,
				FiredAtUnixMs:      nowMs,
				CatchUp:            misfired,
				Payload:            append(json.RawMessage(nil), rec.Payload...),
			},
		})
	}
	if dirty {
		_ = m.saveLocked()
	}
	m.mu.Unlock()

	if len(toFire) == 0 || m.onFire == nil {
		if len(toFire) > 0 {
			m.mu.Lock()
			for _, item := range toFire {
				delete(m.inFlight, item.key)
			}
			m.mu.Unlock()
		}
		return len(toFire)
	}

	runCtx := cmp.Or(ctx, context.Background())
	for _, item := range toFire {
		fireItem := item
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			defer func() {
				m.mu.Lock()
				delete(m.inFlight, fireItem.key)
				m.mu.Unlock()
			}()
			callCtx, cancel := context.WithTimeout(runCtx, 30*time.Second)
			defer cancel()
			m.onFire(callCtx, fireItem.key.pluginID, fireItem.payload)
		}()
	}
	return len(toFire)
}

func (m *AlarmManager) countForPluginLocked(pluginID string) int {
	n := 0
	for k := range m.alarms {
		if k.pluginID == pluginID {
			n++
		}
	}
	return n
}

func computeNextAlarmRunMs(spec pluginapi.AlarmSpec, now time.Time) int64 {
	switch spec.Kind {
	case pluginapi.AlarmKindOnce:
		return spec.AtUnixMs
	case pluginapi.AlarmKindInterval:
		return now.Add(time.Duration(spec.IntervalSeconds) * time.Second).UnixMilli()
	case pluginapi.AlarmKindDaily:
		h, minVal, err := parseDailyAlarmHM(spec.DailyTime)
		if err != nil {
			return 0
		}
		loc := now.Location()
		cand := time.Date(now.Year(), now.Month(), now.Day(), h, minVal, 0, 0, loc)
		if !cand.After(now) {
			cand = time.Date(now.Year(), now.Month(), now.Day()+1, h, minVal, 0, 0, loc)
		}
		return cand.UnixMilli()
	default:
		return 0
	}
}

func parseDailyAlarmHM(raw string) (int, int, error) {
	if len(raw) != 5 || raw[2] != ':' {
		return 0, 0, errors.New("invalid dailyTime")
	}
	h, errH := strconv.Atoi(raw[:2])
	m, errM := strconv.Atoi(raw[3:])
	if errH != nil || errM != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, fmt.Errorf("invalid dailyTime %q", raw)
	}
	return h, m, nil
}

// Alarms 返回宿主级通用持久化闹钟管理器，供能力网关与单测触发时钟核验。
func (rt *Runtime) Alarms() *AlarmManager {
	if rt == nil {
		return nil
	}
	return rt.alarms
}

// DeliverHookEvent 向指定插件定向投递生命周期或回调事件（休眠态按需唤醒）。
func (rt *Runtime) DeliverHookEvent(ctx context.Context, pluginID string, ev pluginapi.HookEvent) error {
	if rt == nil || rt.host == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin runtime unavailable")
	}
	return rt.host.DeliverHookEvent(ctx, pluginID, ev)
}

func (rt *Runtime) isPluginEnabledForAlarm(pluginID string) bool {
	return rt != nil && rt.IsPluginEnabled(pluginID)
}

func (rt *Runtime) firePluginAlarm(ctx context.Context, pluginID string, payload pluginapi.AlarmFiredPayload) {
	if rt == nil || rt.host == nil {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ev := pluginapi.HookEvent{
		Name:    pluginapi.EventAlarmFired,
		EventID: fmt.Sprintf("alarm-%d", rt.hookSeq.Add(1)),
		Payload: raw,
	}
	if err := rt.host.DeliverHookEvent(ctx, pluginID, ev); err != nil {
		rt.reportError("alarm:"+pluginID+":"+payload.AlarmID, err)
	}
}
