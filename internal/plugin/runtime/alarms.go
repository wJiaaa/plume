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

type pendingAlarmDelivery struct {
	ScheduledForUnixMs int64           `json:"scheduledForUnixMs"`
	FiredAtUnixMs      int64           `json:"firedAtUnixMs"`
	CatchUp            bool            `json:"catchUp,omitempty"`
	Payload            json.RawMessage `json:"payload,omitempty"`
	Attempts           int             `json:"attempts,omitempty"`
}

type persistedAlarmEntry struct {
	PluginID string                `json:"pluginId"`
	Record   pluginapi.AlarmRecord `json:"record"`
	Pending  *pendingAlarmDelivery `json:"pending,omitempty"`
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
	OnFire              func(ctx context.Context, pluginID string, payload pluginapi.AlarmFiredPayload) error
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
	onFire       func(context.Context, string, pluginapi.AlarmFiredPayload) error

	mu               sync.Mutex
	alarms           map[alarmKey]pluginapi.AlarmRecord
	pending          map[alarmKey]pendingAlarmDelivery
	inFlight         map[alarmKey]struct{}
	started          bool
	stoppingTriggers bool
	closed           bool
	stopLoopOnce     sync.Once
	stopCh           chan struct{}
	doneCh           chan struct{}
	wg               sync.WaitGroup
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
		pending:      make(map[alarmKey]pendingAlarmDelivery),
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
		key := alarmKey{pluginID: pid, alarmID: spec.ID}
		m.alarms[key] = entry.Record
		if entry.Pending != nil && entry.Pending.ScheduledForUnixMs > 0 {
			pend := *entry.Pending
			pend.Payload = append(json.RawMessage(nil), pend.Payload...)
			m.pending[key] = pend
		}
	}
}

func (m *AlarmManager) saveLocked() error {
	if m.path == "" {
		return nil
	}
	entries := make([]persistedAlarmEntry, 0, len(m.alarms))
	for k, rec := range m.alarms {
		item := persistedAlarmEntry{PluginID: k.pluginID, Record: rec}
		if pend, ok := m.pending[k]; ok {
			cp := pend
			cp.Payload = append(json.RawMessage(nil), pend.Payload...)
			item.Pending = &cp
		}
		entries = append(entries, item)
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
	if m.started || m.closed || m.stoppingTriggers {
		m.mu.Unlock()
		return
	}
	m.started = true
	m.mu.Unlock()

	runCtx := cmp.Or(ctx, context.Background())
	go m.loop(runCtx)
}

// StopTriggering 停止后续闹钟定时扫描与新触发（不等待在途回调），供退出排空首阶段阻断新闹钟唤起。
func (m *AlarmManager) StopTriggering() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.stoppingTriggers = true
	started := m.started
	m.stopLoopOnce.Do(func() { close(m.stopCh) })
	m.mu.Unlock()

	if started {
		<-m.doneCh
	}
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
	m.stoppingTriggers = true
	started := m.started
	m.stopLoopOnce.Do(func() { close(m.stopCh) })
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
	prevPend, hadPend := m.pending[key]
	rec := pluginapi.AlarmRecord{
		AlarmSpec:       spec,
		NextRunAtUnixMs: computeNextAlarmRunMs(spec, now),
		LastFiredAtMs:   prev.LastFiredAtMs,
		UpdatedAtUnixMs: nowMs,
	}
	m.alarms[key] = rec
	delete(m.pending, key)
	err := m.saveLocked()
	if err != nil {
		if exists {
			m.alarms[key] = prev
		} else {
			delete(m.alarms, key)
		}
		if hadPend {
			m.pending[key] = prevPend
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
	var pendBackup map[alarmKey]pendingAlarmDelivery
	if all {
		backup = make(map[alarmKey]pluginapi.AlarmRecord)
		pendBackup = make(map[alarmKey]pendingAlarmDelivery)
		for k, rec := range m.alarms {
			if k.pluginID == pid {
				backup[k] = rec
				delete(m.alarms, k)
				if pend, ok := m.pending[k]; ok {
					pendBackup[k] = pend
					delete(m.pending, k)
				}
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
			if pend, okPend := m.pending[k]; okPend {
				pendBackup = map[alarmKey]pendingAlarmDelivery{k: pend}
				delete(m.pending, k)
			}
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
			for k, pend := range pendBackup {
				m.pending[k] = pend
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
// 仅跳过 nil 集合；非 nil 空表表示所有外部插件均已卸载，需清空全部残留闹钟。
func (m *AlarmManager) PrunePlugins(known map[string]struct{}) {
	if m == nil || known == nil {
		return
	}
	m.mu.Lock()
	changed := false
	for k := range m.alarms {
		if _, ok := known[k.pluginID]; !ok {
			delete(m.alarms, k)
			delete(m.pending, k)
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

// CheckDueNow 扫描全部待确认或到期闹钟，落盘待确认状态并以稳定幂等键（pluginID+alarmID+scheduledFor）异步投递至插件；
// 仅在收到插件确认或不可重试契约错误后才推进周期闹钟或删除一次性闹钟。返回本次触发个数。
func (m *AlarmManager) CheckDueNow(ctx context.Context, isStartupCatchup bool) int {
	if m == nil {
		return 0
	}
	now := m.nowFn()
	nowMs := now.UnixMilli()

	m.mu.Lock()
	if m.closed || m.stoppingTriggers {
		m.mu.Unlock()
		return 0
	}
	var toFire []dueAlarmFire
	dirty := false
	for k, rec := range m.alarms {
		if m.isEnabled != nil && !m.isEnabled(k.pluginID) {
			continue
		}
		if _, busy := m.inFlight[k]; busy {
			continue
		}
		if pend, hasPending := m.pending[k]; hasPending {
			pend.Attempts++
			m.pending[k] = pend
			dirty = true
			m.inFlight[k] = struct{}{}
			toFire = append(toFire, dueAlarmFire{
				key: k,
				payload: pluginapi.AlarmFiredPayload{
					AlarmID:            k.alarmID,
					ScheduledForUnixMs: pend.ScheduledForUnixMs,
					FiredAtUnixMs:      pend.FiredAtUnixMs,
					CatchUp:            pend.CatchUp || isStartupCatchup,
					Payload:            append(json.RawMessage(nil), pend.Payload...),
				},
			})
			continue
		}
		if rec.NextRunAtUnixMs <= 0 || rec.NextRunAtUnixMs > nowMs {
			continue
		}
		scheduledFor := rec.NextRunAtUnixMs
		lag := time.Duration(nowMs-scheduledFor) * time.Millisecond
		misfired := isStartupCatchup || lag > max(m.tickInterval*4, 2*time.Minute)
		shouldFire := !misfired || rec.MisfirePolicy == pluginapi.AlarmMisfireFireOnce

		if !shouldFire {
			if rec.Kind == pluginapi.AlarmKindOnce {
				delete(m.alarms, k)
			} else {
				rec.NextRunAtUnixMs = computeNextAlarmRunMs(rec.AlarmSpec, now)
				rec.UpdatedAtUnixMs = nowMs
				m.alarms[k] = rec
			}
			dirty = true
			continue
		}

		// 先落盘待确认状态，待插件经 host.callback 确认后再推进下次时间或删除一次性闹钟。
		pend := pendingAlarmDelivery{
			ScheduledForUnixMs: scheduledFor,
			FiredAtUnixMs:      nowMs,
			CatchUp:            misfired,
			Payload:            append(json.RawMessage(nil), rec.Payload...),
			Attempts:           1,
		}
		m.pending[k] = pend
		dirty = true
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
	// 因为 Close 置 m.closed 后立刻调用 m.wg.Wait()，所以必须在释放 m.mu 前完成 wg.Add 避免并发 Add/Wait 竞态。
	if len(toFire) > 0 && m.onFire != nil {
		m.wg.Add(len(toFire))
	}
	m.mu.Unlock()

	if len(toFire) == 0 {
		return 0
	}
	if m.onFire == nil {
		for _, item := range toFire {
			m.finishAlarmDelivery(item.key, item.payload, nil)
		}
		return len(toFire)
	}

	runCtx := cmp.Or(ctx, context.Background())
	for _, item := range toFire {
		fireItem := item
		go func() {
			defer m.wg.Done()
			callCtx, cancel := context.WithTimeout(runCtx, 30*time.Second)
			err := m.onFire(callCtx, fireItem.key.pluginID, fireItem.payload)
			cancel()
			m.finishAlarmDelivery(fireItem.key, fireItem.payload, err)
		}()
	}
	return len(toFire)
}

func isPermanentAlarmDeliveryErr(err error) bool {
	var perr *pluginapi.Error
	if !errors.As(err, &perr) {
		return false
	}
	switch perr.Code {
	case pluginapi.CodeNotFound, pluginapi.CodePermissionDenied, pluginapi.CodeInvalidArgument:
		return true
	default:
		return false
	}
}

func (m *AlarmManager) finishAlarmDelivery(key alarmKey, payload pluginapi.AlarmFiredPayload, deliveryErr error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.inFlight, key)
	pend, ok := m.pending[key]
	if !ok || pend.ScheduledForUnixMs != payload.ScheduledForUnixMs {
		return
	}
	if deliveryErr != nil && !isPermanentAlarmDeliveryErr(deliveryErr) {
		return
	}
	delete(m.pending, key)
	if rec, exists := m.alarms[key]; exists {
		if rec.Kind == pluginapi.AlarmKindOnce {
			delete(m.alarms, key)
		} else {
			now := m.nowFn()
			rec.NextRunAtUnixMs = computeNextAlarmRunMs(rec.AlarmSpec, now)
			if deliveryErr == nil {
				rec.LastFiredAtMs = payload.FiredAtUnixMs
			}
			rec.UpdatedAtUnixMs = now.UnixMilli()
			m.alarms[key] = rec
		}
	}
	_ = m.saveLocked()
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
