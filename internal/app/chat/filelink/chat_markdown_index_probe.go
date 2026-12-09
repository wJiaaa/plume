// chat_markdown_index_probe.go 提供工作区外本机绝对路径的零主线程 lstat 异步探测缓存与纯词法快速安全过滤。
package filelink

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/workspace"
)

const (
	workspaceExtProbeTTL        = 30 * time.Second
	workspaceExtProbeCacheLimit = 512
)

type extProbeEntry struct {
	safe    bool
	kind    state.WorkspacePathKind
	at      time.Time
	ready   bool
	probing bool
}

// isLexicalUnsafeLocalPath 纯词法快速拦截系统伪文件系统、UNC 共享与 Windows 保留设备名，零磁盘 syscall。
func isLexicalUnsafeLocalPath(rawPath string) bool {
	p := strings.TrimSpace(rawPath)
	if p == "" || strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return true
	}
	slash := filepath.ToSlash(filepath.Clean(strings.ReplaceAll(p, `\`, "/")))
	lower := strings.ToLower(slash)
	if lower == "/dev" || strings.HasPrefix(lower, "/dev/") || strings.HasPrefix(lower, "/proc/") || strings.HasPrefix(lower, "/sys/") {
		return true
	}
	lastSeg := slash
	if idx := strings.LastIndexByte(slash, '/'); idx >= 0 {
		lastSeg = slash[idx+1:]
	}
	if dot := strings.IndexByte(lastSeg, '.'); dot >= 0 {
		lastSeg = lastSeg[:dot]
	}
	switch strings.ToUpper(lastSeg) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	}
	return false
}

// ProbeExternalLocal 在渲染热路径非阻塞查询工作区外本机绝对路径：
// 1. 纯词法零 I/O 拦截敏感/数据/伪设备路径；
// 2. 命中内存缓存直接返回（主线程 0 lstat / 0 os.Stat）；
// 3. 未命中或过期时经 ScanSlots 在后台协程探测并推送 Revision 通知 UI 刷新。
func (s *WorkspaceIndexStore) ProbeExternalLocal(dataDir, absPath string, onReady func()) (state.WorkspacePathKind, bool, bool) {
	clean := filepath.Clean(absPath)
	if clean == "" || !filepath.IsAbs(clean) || isLexicalUnsafeLocalPath(clean) || workspace.IsSecretPath(clean) || isLexicalSubpath(dataDir, clean) {
		return state.WorkspacePathMissing, false, true
	}
	now := time.Now()
	key := dataDir + "\x00" + clean

	s.Mu.Lock()
	if s.extProbes == nil {
		s.extProbes = map[string]*extProbeEntry{}
	}
	entry := s.extProbes[key]
	if entry == nil {
		entry = &extProbeEntry{}
		s.extProbes[key] = entry
		s.pruneExtProbesLocked(key)
	}
	if entry.ready {
		kind, safe := entry.kind, entry.safe
		if (entry.at.IsZero() || now.Sub(entry.at) >= workspaceExtProbeTTL) && !entry.probing {
			s.startExtProbeLocked(entry, dataDir, clean, onReady)
		}
		s.Mu.Unlock()
		return kind, safe, true
	}
	if !entry.probing {
		s.startExtProbeLocked(entry, dataDir, clean, onReady)
	}
	s.Mu.Unlock()
	return state.WorkspacePathMissing, false, false
}

// ProbeExternalLocalSync 供低频点击/菜单与无事件循环的同步单测解析本机绝对路径，复用有界缓存并避免重复 Canonical。
func (s *WorkspaceIndexStore) ProbeExternalLocalSync(dataDir, absPath string) (state.WorkspacePathKind, bool) {
	clean := filepath.Clean(absPath)
	if clean == "" || !filepath.IsAbs(clean) || isLexicalUnsafeLocalPath(clean) || workspace.IsSecretPath(clean) || isLexicalSubpath(dataDir, clean) {
		return state.WorkspacePathMissing, false
	}
	now := time.Now()
	key := dataDir + "\x00" + clean
	s.Mu.Lock()
	if entry := s.extProbes[key]; entry != nil && entry.ready && !entry.at.IsZero() && now.Sub(entry.at) < workspaceExtProbeTTL {
		kind, safe := entry.kind, entry.safe
		s.Mu.Unlock()
		return kind, safe
	}
	s.Mu.Unlock()

	kind, safe := probeExternalLocalDisk(dataDir, clean)
	s.Mu.Lock()
	if s.extProbes == nil {
		s.extProbes = map[string]*extProbeEntry{}
	}
	entry := s.extProbes[key]
	if entry == nil {
		entry = &extProbeEntry{}
		s.extProbes[key] = entry
		s.pruneExtProbesLocked(key)
	}
	entry.kind, entry.safe, entry.ready, entry.at = kind, safe, true, time.Now()
	s.Mu.Unlock()
	return kind, safe
}

func (s *WorkspaceIndexStore) startExtProbeLocked(entry *extProbeEntry, dataDir, clean string, onReady func()) {
	entry.probing = true
	go func() {
		kind, safe := func() (state.WorkspacePathKind, bool) {
			s.AcquireScanSlot()
			defer s.ReleaseScanSlot()
			return probeExternalLocalDisk(dataDir, clean)
		}()
		s.Mu.Lock()
		changed := !entry.ready || entry.kind != kind || entry.safe != safe
		entry.kind = kind
		entry.safe = safe
		entry.ready = true
		entry.probing = false
		entry.at = time.Now()
		var rev uint64
		if changed {
			rev = s.Revision.Add(1)
		}
		s.Mu.Unlock()
		if changed {
			s.notifyWorkspaceWaiters(nil, rev)
			if onReady != nil {
				onReady()
			}
		}
	}()
}

func (s *WorkspaceIndexStore) invalidateExtProbesLocked() {
	for _, entry := range s.extProbes {
		entry.at = time.Time{}
	}
}

func (s *WorkspaceIndexStore) pruneExtProbesLocked(keep string) {
	for len(s.extProbes) > workspaceExtProbeCacheLimit {
		oldestKey := ""
		var oldest time.Time
		for key, entry := range s.extProbes {
			if key == keep || (oldestKey != "" && !entry.at.Before(oldest)) {
				continue
			}
			oldestKey, oldest = key, entry.at
		}
		if oldestKey == "" {
			return
		}
		delete(s.extProbes, oldestKey)
	}
}

func probeExternalLocalDisk(dataDir, clean string) (state.WorkspacePathKind, bool) {
	canonAbs := workspace.Canonical(clean)
	if workspace.IsSecretPath(canonAbs) || workspace.IsDataDirPath(dataDir, canonAbs) {
		return state.WorkspacePathMissing, false
	}
	if err := workspace.IsSafeLocalPreviewPath(clean, nil); err != nil {
		return state.WorkspacePathMissing, false
	}
	info, err := os.Stat(clean)
	if err != nil {
		return state.WorkspacePathMissing, false
	}
	if info.IsDir() {
		return state.WorkspacePathDir, true
	}
	return state.WorkspacePathFile, true
}

func (s *WorkspaceIndexStore) pruneRootsLocked(keep string) {
	for len(s.Roots) > workspaceIndexRootLimit {
		oldestKey := ""
		var oldest time.Time
		for key, entry := range s.Roots {
			if key == keep || oldestKey != "" && !entry.At.Before(oldest) {
				continue
			}
			oldestKey, oldest = key, entry.At
		}
		if oldestKey == "" {
			return
		}
		if old, exists := s.Roots[oldestKey]; exists && old.pendingTimer != nil {
			old.pendingTimer.Stop()
			old.pendingTimer = nil
		}
		delete(s.Roots, oldestKey)
	}
}

func (s *WorkspaceIndexStore) pruneQueriesLocked(keep string) {
	for len(s.Queries) > workspaceQueryCacheLimit {
		oldestKey := ""
		var oldest time.Time
		for key, entry := range s.Queries {
			if key == keep || oldestKey != "" && !entry.at.Before(oldest) {
				continue
			}
			oldestKey, oldest = key, entry.at
		}
		if oldestKey == "" {
			return
		}
		delete(s.Queries, oldestKey)
	}
}

// AcquireScanSlot 获取后台工作区扫描并发槽位，限制同时运行的 WalkDir / 探测协程数。
func (s *WorkspaceIndexStore) AcquireScanSlot() {
	s.Mu.Lock()
	if s.ScanSlots == nil {
		s.ScanSlots = make(chan struct{}, WorkspaceScanConcurrency)
	}
	slots := s.ScanSlots
	s.Mu.Unlock()
	slots <- struct{}{}
}

// ReleaseScanSlot 释放后台工作区扫描并发槽位。
func (s *WorkspaceIndexStore) ReleaseScanSlot() {
	s.Mu.Lock()
	slots := s.ScanSlots
	s.Mu.Unlock()
	if slots != nil {
		<-slots
	}
}

func cleanWorkspaceQuery(written string) (string, bool) {
	clean := strings.TrimSpace(strings.ReplaceAll(written, `\`, "/"))
	clean = strings.TrimPrefix(clean, "./")
	clean = strings.TrimRight(clean, "/")
	if clean == "" || strings.ContainsAny(clean, "\x00*?[]") || strings.HasPrefix(clean, "//") || strings.HasPrefix(clean, "\\\\") {
		return "", false
	}
	parts := strings.Split(clean, "/")
	for _, part := range parts {
		if part == "" || part == ".." {
			return "", false
		}
	}
	return strings.Join(parts, "/"), true
}
