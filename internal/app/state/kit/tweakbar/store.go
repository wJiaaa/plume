// store.go 实现单一 Tweak 事实源状态机（committed 权威态 + 控件信号投影）：
// 支持 80ms 防抖合批、失败显式回滚与错误上报，以及切快照/卸载前未落地补丁清理。
package tweakbar

import (
	"maps"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
)

// Config 定义 Store 所需的 UI 上下文、防抖时长与宿主回调（须在 UI 主线程独占使用，零互斥锁）。
type Config struct {
	Ctx           *ui.Context
	Debounce      time.Duration
	SessionID     func() string
	ApplyTweaks   func(sessionID, snapshotID string, values map[string]any) error
	ResetTweaks   func(sessionID, snapshotID string, defaults map[string]any) error
	SendTweaks    func(sessionID, snapshotID string, values map[string]any) error
	OnError       func(msg string)
	OnClearError  func()
	OnNotifyToast func(level, title, body string)
}

// Store 维护单个视图挂载实例的 Tweak 权威态、未提交编辑批次与分类型控件信号投影（主线程独占、零锁）。
type Store struct {
	cfg            Config
	disposed       bool
	snapID         string
	schema         *Schema
	defaults       map[string]any
	committed      map[string]any
	committedDirty bool
	pendingKeys    map[string]struct{}
	editGen        map[string]uint64
	flushGen       uint64
	timerCancel    func()

	boolSigs  map[string]*ui.Signal[bool]
	floatSigs map[string]*ui.Signal[float64]
	textSigs  map[string]*ui.Signal[string]

	dirtySig *ui.Signal[bool]
	busySig  *ui.Signal[bool]
}

// NewStore 创建绑定指定配置的单一 Tweak 事实源实例（未设 Debounce 时默认 80ms）。
func NewStore(cfg Config) *Store {
	if cfg.Debounce <= 0 {
		cfg.Debounce = DefaultDebounce
	}
	return &Store{
		cfg:         cfg,
		defaults:    map[string]any{},
		committed:   map[string]any{},
		pendingKeys: map[string]struct{}{},
		editGen:     map[string]uint64{},
		boolSigs:    map[string]*ui.Signal[bool]{},
		floatSigs:   map[string]*ui.Signal[float64]{},
		textSigs:    map[string]*ui.Signal[string]{},
		busySig:     ui.NewSignal(false),
	}
}

// Sync 将宿主权威快照同步进 Store，仅更新非待提交控件信号，并跳过等值写入防止渲染期 OwnedWrites。
func (s *Store) Sync(snap Snapshot) {
	if snap.ID == "" {
		return
	}
	switched := s.snapID != snap.ID
	if switched {
		s.cancelTimer()
		s.flushGen++
		s.snapID = snap.ID
		s.defaults = map[string]any{}
		s.committed = map[string]any{}
		s.pendingKeys = map[string]struct{}{}
		s.editGen = map[string]uint64{}
		s.committedDirty = snap.Dirty
		s.setDirty(snap.Dirty)
	}
	s.schema = snap.Schema
	if snap.Schema == nil {
		return
	}
	s.forEachControl(func(ct Control) {
		if _, ok := s.defaults[ct.Key]; !ok || switched {
			s.defaults[ct.Key] = ct.Value
		}
		authVal := ct.Value
		if v, ok := snap.Values[ct.Key]; ok {
			authVal = v
		}
		if _, pending := s.pendingKeys[ct.Key]; !pending {
			s.committed[ct.Key] = authVal
			s.writeControlSignal(snap.ID, ct, authVal)
		}
	})
	if len(s.pendingKeys) == 0 {
		s.committedDirty = snap.Dirty
		s.setDirty(snap.Dirty)
	}
}

// IsDirty 返回当前快照是否存在已修改或待防抖落地的参数变更。
func (s *Store) IsDirty() bool {
	return s.committedDirty || len(s.pendingKeys) > 0
}

// OnEdit 登记指定控件的本地编辑并启动防抖合批计时，立即点亮脏态。
func (s *Store) OnEdit(snapID, ctrlKey string) {
	if s.disposed || snapID == "" || ctrlKey == "" {
		return
	}
	s.pendingKeys[ctrlKey] = struct{}{}
	s.editGen[ctrlKey]++
	s.setDirty(true)
	s.scheduleFlush(snapID)
}

// FlushPending 在切快照、移入面板或卸载前立即落地未防抖补丁，失败时经 Toast 上报且不吞错。
func (s *Store) FlushPending() {
	if s.disposed || s.snapID == "" || len(s.pendingKeys) == 0 || s.cfg.ApplyTweaks == nil {
		return
	}
	s.cancelTimer()
	s.flushGen++
	patch, _ := s.takePendingPatch(s.snapID)
	if err := s.cfg.ApplyTweaks(s.sessionID(), s.snapID, patch); err != nil {
		if s.cfg.OnNotifyToast != nil {
			s.cfg.OnNotifyToast("error", locales.PreviewWebTweakFailed(err.Error()), "")
		}
		return
	}
	maps.Copy(s.committed, patch)
	s.committedDirty = true
}

// Reset 将当前快照参数重置回默认值；宿主拒绝时显式回滚未确认控件信号并上报错误。
func (s *Store) Reset(snapID string) {
	if s.disposed || snapID == "" || s.busySig.Peek() {
		return
	}
	s.commitAction(snapID, s.cfg.ResetTweaks, cloneAnyMap(s.defaults), true)
}

// Send 将单一事实源全部当前参数发送给宿主；只读态短路拦截，失败时回滚未确认编辑并上报错误。
func (s *Store) Send(snapID string, readOnly bool) {
	if s.disposed || snapID == "" || s.busySig.Peek() || !s.IsDirty() || readOnly {
		return
	}
	s.commitAction(snapID, s.cfg.SendTweaks, s.collectAllValues(snapID), false)
}

// Dispose 标记 Store 已卸载、取消待执行防抖定时器并清理控件信号缓存（幂等）。
func (s *Store) Dispose() {
	s.disposed = true
	s.cancelTimer()
	clear(s.boolSigs)
	clear(s.floatSigs)
	clear(s.textSigs)
}

func (s *Store) commitAction(
	snapID string,
	action func(sessionID, snapshotID string, vals map[string]any) error,
	payload map[string]any,
	syncDefaults bool,
) {
	s.cancelTimer()
	s.flushGen++
	_, pendingCopy := s.takePendingPatch(snapID)
	s.busySig.Set(true)
	var err error
	if action != nil {
		err = action(s.sessionID(), snapID, payload)
	}
	s.busySig.Set(false)
	if err != nil {
		s.rollbackKeys(snapID, pendingCopy)
		s.reportError(err.Error())
		return
	}
	s.committed = cloneAnyMap(payload)
	s.committedDirty = false
	if syncDefaults {
		s.forEachControl(func(ct Control) {
			defVal, ok := s.defaults[ct.Key]
			if !ok {
				defVal = ct.Value
			}
			s.writeControlSignal(snapID, ct, defVal)
		})
	}
	s.setDirty(false)
	if s.cfg.OnClearError != nil {
		s.cfg.OnClearError()
	}
}

func (s *Store) forEachControl(fn func(Control)) {
	if s.schema == nil {
		return
	}
	for _, grp := range s.schema.Groups {
		for _, ct := range grp.Controls {
			fn(ct)
		}
	}
}

func (s *Store) sessionID() string {
	if s.cfg.SessionID != nil {
		return s.cfg.SessionID()
	}
	return ""
}

func (s *Store) dirtySignal() *ui.Signal[bool] {
	if s.dirtySig == nil {
		// 因为初始构建期 Sync 可能先于 BuildBar 执行，所以懒初始化脏信号以杜绝任意初值下的 OwnedWrites。
		s.dirtySig = ui.NewSignal(s.IsDirty())
	}
	return s.dirtySig
}

func (s *Store) setDirty(dirty bool) {
	// 因为构建期同步或重复刷新不得触发冗余信号写入，所以仅在信号已建且值变化时 Set，防止 OwnedWrites。
	if s.dirtySig != nil && s.dirtySig.Peek() != dirty {
		s.dirtySig.Set(dirty)
	}
}

func (s *Store) cancelTimer() {
	if s.timerCancel != nil {
		s.timerCancel()
		s.timerCancel = nil
	}
}

func (s *Store) takePendingPatch(snapID string) (map[string]any, map[string]uint64) {
	patch := make(map[string]any, len(s.pendingKeys))
	gens := make(map[string]uint64, len(s.pendingKeys))
	for k := range s.pendingKeys {
		gens[k] = s.editGen[k]
		if ct, ok := s.findControl(k); ok {
			patch[k] = s.readControlValue(snapID, ct)
		}
	}
	clear(s.pendingKeys)
	return patch, gens
}

func (s *Store) scheduleFlush(snapID string) {
	s.cancelTimer()
	s.flushGen++
	gen := s.flushGen
	if s.cfg.Ctx == nil {
		s.flushPending(snapID, gen)
		return
	}
	s.timerCancel = s.cfg.Ctx.After(s.cfg.Debounce, func() {
		if s.disposed || s.flushGen != gen {
			return
		}
		s.timerCancel = nil
		s.flushPending(snapID, gen)
	})
}

func (s *Store) flushPending(snapID string, gen uint64) {
	if s.disposed || s.flushGen != gen || len(s.pendingKeys) == 0 {
		return
	}
	patch, snapGens := s.takePendingPatch(snapID)
	if s.cfg.ApplyTweaks != nil {
		if err := s.cfg.ApplyTweaks(s.sessionID(), snapID, patch); err != nil {
			// 应用失败时把本批未确认控件信号回滚到单一提交事实源 committed，防止 UI 与实际预览分裂。
			s.rollbackKeys(snapID, snapGens)
			s.reportError(locales.PreviewWebTweakFailed(err.Error()))
			return
		}
	}
	maps.Copy(s.committed, patch)
	s.committedDirty = true
	s.setDirty(true)
	if s.cfg.OnClearError != nil {
		s.cfg.OnClearError()
	}
}

func (s *Store) rollbackKeys(snapID string, keys map[string]uint64) {
	for key, expectedGen := range keys {
		if s.editGen[key] != expectedGen {
			continue
		}
		if ct, ok := s.findControl(key); ok {
			fallback := s.committed[key]
			if fallback == nil {
				fallback = s.defaults[key]
			}
			s.writeControlSignal(snapID, ct, fallback)
		}
	}
	s.setDirty(s.IsDirty())
}

func (s *Store) reportError(msg string) {
	if s.cfg.OnError != nil {
		s.cfg.OnError(msg)
	}
	if s.cfg.OnNotifyToast != nil {
		s.cfg.OnNotifyToast("error", msg, "")
	}
}

func ensureSignal[T comparable](m map[string]*ui.Signal[T], snapID, ctrlKey string, initial T) *ui.Signal[T] {
	k := snapID + "\x00" + ctrlKey
	if sig, ok := m[k]; ok {
		return sig
	}
	sig := ui.NewSignal(initial)
	m[k] = sig
	return sig
}

func writeSignalIfChanged[T comparable](m map[string]*ui.Signal[T], key string, next T) {
	if sig, ok := m[key]; ok && sig.Peek() != next {
		sig.Set(next)
	}
}

func (s *Store) writeControlSignal(snapID string, ct Control, val any) {
	k := snapID + "\x00" + ct.Key
	switch ct.Type {
	case ControlToggle:
		b, _ := val.(bool)
		writeSignalIfChanged(s.boolSigs, k, b)
	case ControlSlider, ControlNumber:
		writeSignalIfChanged(s.floatSigs, k, toFloat64(val, ct.Min))
	case ControlSelect, ControlColor, ControlText:
		writeSignalIfChanged(s.textSigs, k, stringifyValue(val))
	}
}

func (s *Store) readControlValue(snapID string, ct Control) any {
	k := snapID + "\x00" + ct.Key
	switch ct.Type {
	case ControlToggle:
		if sig, ok := s.boolSigs[k]; ok {
			return sig.Peek()
		}
	case ControlSlider, ControlNumber:
		if sig, ok := s.floatSigs[k]; ok {
			return sig.Peek()
		}
	case ControlSelect, ControlColor, ControlText:
		if sig, ok := s.textSigs[k]; ok {
			return sig.Peek()
		}
	}
	if v, ok := s.committed[ct.Key]; ok {
		return v
	}
	return ct.Value
}

func (s *Store) findControl(ctrlKey string) (Control, bool) {
	var found Control
	ok := false
	s.forEachControl(func(ct Control) {
		if !ok && ct.Key == ctrlKey {
			found = ct
			ok = true
		}
	})
	return found, ok
}

func (s *Store) collectAllValues(snapID string) map[string]any {
	out := cloneAnyMap(s.committed)
	s.forEachControl(func(ct Control) {
		out[ct.Key] = s.readControlValue(snapID, ct)
	})
	return out
}
