// shortcuts.go 实现跨插件隔离的全局快捷键注册表、冲突检测、引导期挂起/恢复与触发通知派发。
package screenhost

import (
	"context"
	"strings"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/plugin/runtime/capext"
)

type shortcutKey struct {
	pluginID string
	id       string
}

type shortcutEntry struct {
	pluginID    string
	id          string
	accelerator string
	seq         uint64
	bound       bool
	conflict    bool
	invalid     bool
	message     string
}

type mygoHotkeyBinder struct{}

func (mygoHotkeyBinder) Register(acc string, fn func()) error {
	if !mygo.App.IsReady() {
		return nil
	}
	return mygo.GlobalShortcut.Register(acc, fn)
}

func (mygoHotkeyBinder) Unregister(acc string) {
	if mygo.App.IsReady() {
		mygo.GlobalShortcut.Unregister(acc)
	}
}

// NormalizeAccelerator 规范化快捷键字符串（去除多余空格、统一各段首字母大写）；空串保持为空。
func NormalizeAccelerator(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	parts := strings.Split(trimmed, "+")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		tok := strings.TrimSpace(p)
		if tok == "" {
			continue
		}
		switch strings.ToLower(tok) {
		case "cmdorctrl", "commandorcontrol":
			out = append(out, "CmdOrCtrl")
		case "cmd", "command", "meta", "super":
			out = append(out, "Cmd")
		case "ctrl", "control":
			out = append(out, "Ctrl")
		case "alt", "option", "opt":
			out = append(out, "Alt")
		case "shift":
			out = append(out, "Shift")
		default:
			if len(tok) == 1 {
				out = append(out, strings.ToUpper(tok))
			} else {
				out = append(out, strings.ToUpper(tok[:1])+tok[1:])
			}
		}
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "+")
}

func (s *Service) lockShortcuts()   { s.shortcutSem <- struct{}{} }
func (s *Service) unlockShortcuts() { <-s.shortcutSem }

// RegisterShortcut 为指定插件注册或替换全局快捷键；accelerator 为空等价于注销。
func (s *Service) RegisterShortcut(_ context.Context, pluginID, id, accelerator string) (capext.ShortcutStatus, error) {
	if s == nil {
		return capext.ShortcutStatus{}, pluginapi.NewError(pluginapi.CodeProcessExited, "screenhost unavailable")
	}
	pid := strings.TrimSpace(pluginID)
	sid := strings.TrimSpace(id)
	if pid == "" || sid == "" {
		return capext.ShortcutStatus{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "pluginId and shortcut id are required")
	}
	acc := NormalizeAccelerator(accelerator)
	if acc == "" {
		_ = s.UnregisterShortcut(context.Background(), pid, sid)
		return capext.ShortcutStatus{Suspended: s.suspended.Load()}, nil
	}

	s.lockShortcuts()
	defer s.unlockShortcuts()

	key := shortcutKey{pluginID: pid, id: sid}
	s.unbindEntryLocked(key)

	entry := &shortcutEntry{
		pluginID:    pid,
		id:          sid,
		accelerator: acc,
		seq:         s.gestureSeq.Add(1),
	}
	s.shortcuts[key] = entry
	s.bindEntryLocked(key, entry)
	return s.entryStatusLocked(entry), nil
}

// UnregisterShortcut 注销指定插件的某条全局快捷键。
func (s *Service) UnregisterShortcut(_ context.Context, pluginID, id string) error {
	if s == nil {
		return nil
	}
	key := shortcutKey{pluginID: strings.TrimSpace(pluginID), id: strings.TrimSpace(id)}
	s.lockShortcuts()
	defer s.unlockShortcuts()
	s.unbindEntryLocked(key)
	delete(s.shortcuts, key)
	return nil
}

// ShortcutStatus 查询指定插件某条全局快捷键的当前注册与冲突状态。
func (s *Service) ShortcutStatus(_ context.Context, pluginID, id string) (capext.ShortcutStatus, error) {
	if s == nil {
		return capext.ShortcutStatus{}, nil
	}
	key := shortcutKey{pluginID: strings.TrimSpace(pluginID), id: strings.TrimSpace(id)}
	s.lockShortcuts()
	defer s.unlockShortcuts()
	entry, ok := s.shortcuts[key]
	if !ok {
		return capext.ShortcutStatus{Suspended: s.suspended.Load()}, nil
	}
	return s.entryStatusLocked(entry), nil
}

// SetShortcutsSuspended 在引导页等场景临时挂起全部外部插件全局快捷键，结束时自动重新绑定。
func (s *Service) SetShortcutsSuspended(suspended bool) {
	if s == nil {
		return
	}
	prev := s.suspended.Swap(suspended)
	if prev == suspended {
		return
	}
	s.lockShortcuts()
	defer s.unlockShortcuts()

	if suspended {
		for key, entry := range s.shortcuts {
			if entry.bound {
				s.cfg.HotkeyBinder.Unregister(entry.accelerator)
				delete(s.boundByAcc, entry.accelerator)
				entry.bound = false
			}
			_ = key
		}
		return
	}
	type pendingItem struct {
		key   shortcutKey
		entry *shortcutEntry
	}
	items := make([]pendingItem, 0, len(s.shortcuts))
	for key, entry := range s.shortcuts {
		if entry != nil && !entry.conflict && !entry.invalid {
			items = append(items, pendingItem{key: key, entry: entry})
		}
	}
	for i := 0; i < len(items); i++ {
		for j := i + 1; j < len(items); j++ {
			if items[j].entry.seq < items[i].entry.seq {
				items[i], items[j] = items[j], items[i]
			}
		}
	}
	for _, it := range items {
		s.bindEntryLocked(it.key, it.entry)
	}
}

func (s *Service) unregisterPluginShortcuts(pluginID string) {
	s.lockShortcuts()
	defer s.unlockShortcuts()
	for key := range s.shortcuts {
		if key.pluginID == pluginID {
			s.unbindEntryLocked(key)
			delete(s.shortcuts, key)
		}
	}
}

func (s *Service) unregisterAllShortcuts() {
	s.lockShortcuts()
	defer s.unlockShortcuts()
	for key := range s.shortcuts {
		s.unbindEntryLocked(key)
		delete(s.shortcuts, key)
	}
}

func (s *Service) unbindEntryLocked(key shortcutKey) {
	prev, ok := s.shortcuts[key]
	if !ok || !prev.bound {
		return
	}
	if owner, owned := s.boundByAcc[prev.accelerator]; owned && owner == key {
		s.cfg.HotkeyBinder.Unregister(prev.accelerator)
		delete(s.boundByAcc, prev.accelerator)
	}
	prev.bound = false
}

func (s *Service) bindEntryLocked(key shortcutKey, entry *shortcutEntry) {
	if entry == nil || entry.accelerator == "" {
		return
	}
	if s.suspended.Load() {
		entry.bound = false
		entry.conflict = false
		entry.invalid = false
		entry.message = ""
		return
	}
	if owner, exists := s.boundByAcc[entry.accelerator]; exists && owner != key {
		entry.bound = false
		entry.conflict = true
		entry.invalid = false
		entry.message = "shortcut already registered by " + owner.pluginID
		return
	}
	_, isProd := s.cfg.HotkeyBinder.(mygoHotkeyBinder)
	if isProd && !mygo.App.IsReady() {
		entry.bound = false
		entry.conflict = false
		entry.invalid = false
		entry.message = ""
		s.whenReadyOnce.Do(func() {
			mygo.App.WhenReady(func() {
				s.rebindPendingAfterReady()
			})
		})
		return
	}
	pid, sid, acc := entry.pluginID, entry.id, entry.accelerator
	if err := s.cfg.HotkeyBinder.Register(acc, func() {
		if s.suspended.Load() {
			return
		}
		if s.cfg.OnShortcutTriggered != nil {
			s.cfg.OnShortcutTriggered(pid, pluginapi.ShortcutTriggeredEvent{
				ID:           sid,
				Accelerator:  acc,
				GestureToken: s.mintGestureToken("hk"),
			})
		}
	}); err != nil {
		msg := err.Error()
		entry.bound = false
		entry.conflict = true
		entry.invalid = isInvalidShortcutErr(msg)
		entry.message = msg
		return
	}
	entry.bound = true
	entry.conflict = false
	entry.invalid = false
	entry.message = ""
	s.boundByAcc[acc] = key
}

func (s *Service) rebindPendingAfterReady() {
	if s.suspended.Load() {
		return
	}
	s.lockShortcuts()
	defer s.unlockShortcuts()
	for key, entry := range s.shortcuts {
		if !entry.bound && entry.accelerator != "" {
			s.bindEntryLocked(key, entry)
		}
	}
}

func (s *Service) entryStatusLocked(entry *shortcutEntry) capext.ShortcutStatus {
	if entry == nil {
		return capext.ShortcutStatus{Suspended: s.suspended.Load()}
	}
	return capext.ShortcutStatus{
		Registered:  entry.bound,
		Conflict:    entry.conflict,
		Invalid:     entry.invalid,
		Suspended:   s.suspended.Load(),
		Accelerator: entry.accelerator,
		Message:     entry.message,
	}
}

func isInvalidShortcutErr(msg string) bool {
	low := strings.ToLower(msg)
	return strings.Contains(low, "invalid") || strings.Contains(low, "unknown key") || strings.Contains(low, "parse")
}
