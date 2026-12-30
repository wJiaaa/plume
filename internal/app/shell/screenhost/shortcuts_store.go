// shortcuts_store.go 实现外部插件全局快捷键的原子持久化存储（<DataDir>/plugin-shortcuts.json）与启动期恢复。
package screenhost

import (
	"cmp"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"plume/internal/infra/storage/atomicfile"
)

const persistedShortcutsFileName = "plugin-shortcuts.json"

type persistedShortcutItem struct {
	ID          string `json:"id"`
	Accelerator string `json:"accelerator"`
}

type persistedPluginShortcuts struct {
	Shortcuts []persistedShortcutItem `json:"shortcuts"`
}

type persistedShortcutsFile struct {
	Version int                                 `json:"version"`
	Plugins map[string]persistedPluginShortcuts `json:"plugins"`
}

// HasPersistedShortcutState 报告指定插件是否已有宿主持久化快捷键记录（含显式清空后的空记录），
// 用于区分首次安装待一次性引导与用户已同步配置后的零进程冷启动。
func (s *Service) HasPersistedShortcutState(pluginID string) bool {
	if s == nil {
		return false
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return false
	}
	s.shortcutMu.RLock()
	ok := s.persistedPlugins[pid]
	s.shortcutMu.RUnlock()
	return ok
}

// RestorePersistedShortcuts 从 <DataDir>/plugin-shortcuts.json 加载已持久化的全局快捷键，
// 仅为当前处于启用态的插件恢复系统热键绑定，确保 onDemand 插件无需开机常驻进程即可响应热键。
func (s *Service) RestorePersistedShortcuts(isEnabled func(pluginID string) bool) {
	if s == nil || strings.TrimSpace(s.cfg.DataDir) == "" {
		return
	}
	disk, ok := s.loadPersistedShortcutsFile()
	if !ok || len(disk.Plugins) == 0 {
		return
	}

	type restoreItem struct {
		pid string
		id  string
		acc string
	}
	pids := make([]string, 0, len(disk.Plugins))
	for pid := range disk.Plugins {
		clean := strings.TrimSpace(pid)
		if clean == "" {
			continue
		}
		if isEnabled != nil && !isEnabled(clean) {
			continue
		}
		pids = append(pids, clean)
	}
	slices.Sort(pids)

	var toBind []restoreItem
	for _, pid := range pids {
		rec := disk.Plugins[pid]
		for _, item := range rec.Shortcuts {
			sid := strings.TrimSpace(item.ID)
			acc := NormalizeAccelerator(item.Accelerator)
			if sid == "" || acc == "" {
				continue
			}
			toBind = append(toBind, restoreItem{pid: pid, id: sid, acc: acc})
		}
	}

	// 先在 shortcutMu 下同步登记已恢复的持久化标记，确保启动引导紧随返回即可准确判定跳过冷启动；
	// 随后主线程绑定阶段仍须在锁外复核 isEnabled、锁内复核 persistedPlugins，防止并发 ClosePlugin 后误绑已停用插件热键。
	s.shortcutMu.Lock()
	for _, pid := range pids {
		s.persistedPlugins[pid] = true
	}
	s.shortcutMu.Unlock()

	s.postUI(func() {
		active := make(map[string]bool, len(pids))
		for _, pid := range pids {
			active[pid] = isEnabled == nil || isEnabled(pid)
		}
		var pending []struct {
			key   shortcutKey
			entry *shortcutEntry
		}
		s.shortcutMu.Lock()
		for _, it := range toBind {
			if !active[it.pid] || !s.persistedPlugins[it.pid] {
				continue
			}
			key := shortcutKey{pluginID: it.pid, id: it.id}
			// 若运行中插件已先一步注册了更新代际的热键，则保留运行期权威条目不被旧磁盘快照覆盖。
			if cur := s.shortcuts[key]; cur != nil {
				continue
			}
			entry := &shortcutEntry{
				pluginID:    it.pid,
				id:          it.id,
				accelerator: it.acc,
				instanceGen: 0,
				seq:         s.gestureSeq.Add(1),
			}
			s.shortcuts[key] = entry
			pending = append(pending, struct {
				key   shortcutKey
				entry *shortcutEntry
			}{key: key, entry: entry})
		}
		s.shortcutMu.Unlock()

		for _, it := range pending {
			s.bindEntryOnMain(it.key, it.entry)
		}
	})
}

func (s *Service) shortcutsStorePath() string {
	dir := strings.TrimSpace(s.cfg.DataDir)
	if dir == "" {
		return ""
	}
	return filepath.Join(filepath.Clean(dir), persistedShortcutsFileName)
}

func (s *Service) loadPersistedShortcutsFile() (persistedShortcutsFile, bool) {
	path := s.shortcutsStorePath()
	if path == "" {
		return persistedShortcutsFile{}, false
	}
	s.exportMu.Lock()
	raw, err := os.ReadFile(path)
	s.exportMu.Unlock()
	if err != nil {
		return persistedShortcutsFile{}, false
	}
	var disk persistedShortcutsFile
	if json.Unmarshal(raw, &disk) != nil {
		return persistedShortcutsFile{}, false
	}
	return disk, true
}

func (s *Service) persistShortcutsSnapshot() {
	path := s.shortcutsStorePath()
	if path == "" {
		return
	}
	// 先短持 shortcutMu 复制内存快照并释放，再锁外经 exportMu 串行原子落盘，严禁嵌套锁或持锁 I/O。
	s.shortcutMu.RLock()
	plugins := make(map[string]persistedPluginShortcuts, len(s.persistedPlugins))
	for pid := range s.persistedPlugins {
		plugins[pid] = persistedPluginShortcuts{Shortcuts: []persistedShortcutItem{}}
	}
	for _, entry := range s.shortcuts {
		if entry == nil || entry.pluginID == "" || entry.id == "" || entry.accelerator == "" {
			continue
		}
		rec := plugins[entry.pluginID]
		rec.Shortcuts = append(rec.Shortcuts, persistedShortcutItem{
			ID:          entry.id,
			Accelerator: entry.accelerator,
		})
		plugins[entry.pluginID] = rec
	}
	s.shortcutMu.RUnlock()

	for pid, rec := range plugins {
		slices.SortFunc(rec.Shortcuts, func(a, b persistedShortcutItem) int {
			return cmp.Compare(a.ID, b.ID)
		})
		plugins[pid] = rec
	}
	raw, err := json.MarshalIndent(persistedShortcutsFile{Version: 1, Plugins: plugins}, "", "  ")
	if err != nil {
		return
	}
	s.exportMu.Lock()
	// 快捷键快照落盘失败记日志但不影响内存热键生效，下次状态更新将重新原子写入。
	if wErr := atomicfile.WritePrivate(path, append(raw, '\n')); wErr != nil {
		log.Printf("plume: screenhost persist shortcuts %q failed: %v", path, wErr)
	}
	s.exportMu.Unlock()
}
