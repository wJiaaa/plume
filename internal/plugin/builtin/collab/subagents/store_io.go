// store_io.go 实现子智能体持久化库加载/对账/原子落盘、定义文件路径安全校验与 Frontmatter 基础行扫描辅助。
package subagents

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// OpenStore 打开并加载 <dataDir>/plugins/plume.subagents/subagents.json；文件不存在时初始化空库。
func OpenStore(dataDir string) (*Store, error) {
	s := NewMemoryStore()
	s.path = StorePath(dataDir)
	if s.path == "" {
		return s, nil
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, fmt.Errorf("subagents store read %q: %w", s.path, err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return s, nil
	}
	var snap storeSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, fmt.Errorf("subagents store parse %q: %w", s.path, err)
	}
	for _, t := range snap.Tasks {
		if strings.TrimSpace(t.ID) == "" {
			continue
		}
		if _, exists := s.tasks[t.ID]; !exists {
			s.order = append(s.order, t.ID)
		}
		s.tasks[t.ID] = t.Clone()
	}
	for k, v := range snap.Choices {
		if norm := normalizeRoleName(k); norm != "" {
			v.Agent = norm
			s.choices[norm] = v
		}
	}
	for k, v := range snap.Disabled {
		if norm := normalizeRoleName(k); norm != "" && v {
			s.disabled[norm] = true
		}
	}
	return s, nil
}

// Reconcile 在启动加载时对照存活会话集合清理孤儿任务、将遗留 queued/running 对账为 stopped(interrupted) 并校对 resumable。
func (s *Store) Reconcile(liveIDs map[string]bool) (ReconcileReport, error) {
	if s == nil {
		return ReconcileReport{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var report ReconcileReport
	changed, now, kept := false, s.nowMsLocked(), s.order[:0]
	for _, id := range s.order {
		t, ok := s.tasks[id]
		if !ok {
			continue
		}
		if liveIDs != nil && t.ParentID != "" && !liveIDs[t.ParentID] {
			delete(s.tasks, id)
			report.OrphansRemoved++
			changed = true
			continue
		}
		if t.State.IsActive() {
			t.State, t.StopReason, t.FinishedAt, t.UpdatedAt = TaskStopped, StopInterrupted, now, now
			report.InterruptedRecovered++
			changed = true
		}
		if want := t.SessionID != "" && (liveIDs == nil || liveIDs[t.SessionID]); t.Resumable != want {
			t.Resumable, t.UpdatedAt = want, now
			report.ResumableFixed++
			changed = true
		}
		s.tasks[id] = t
		kept = append(kept, id)
	}
	s.order = kept
	if !changed {
		return report, nil
	}
	s.invalidateTasksCacheLocked()
	return report, s.flushLocked()
}

func (s *Store) flushLocked() error {
	if s.path == "" {
		return nil
	}
	tasks := make([]TaskRecord, 0, len(s.order))
	for _, id := range s.order {
		if t, ok := s.tasks[id]; ok {
			tasks = append(tasks, t.Clone())
		}
	}
	body, err := json.MarshalIndent(storeSnapshot{
		Version:  storeSchemaVersion,
		Tasks:    tasks,
		Choices:  s.choices,
		Disabled: s.disabled,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("subagents store marshal: %w", err)
	}
	return writeFileAtomic(s.path, append(body, '\n'))
}

// writeFileAtomic 使用同目录临时文件 Write + Sync + Close + Rename 实现崩溃安全的原子落盘。
func writeFileAtomic(dst string, data []byte) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".subagents-*.tmp")
	if err != nil {
		return err
	}
	tmpPath, cleanup := tmp.Name(), true
	defer func() {
		if cleanup {
			// 写盘失败时尽力回收临时文件，不覆盖主错误。
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	if d, openErr := os.Open(dir); openErr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// writeExclusiveTempFile 在同目录以 O_CREATE|O_EXCL(0600) 写出并 fsync 临时文件，供定义文件原子替换或硬链接使用。
func writeExclusiveTempFile(dir, content string) (string, error) {
	tmpPath := filepath.Join(dir, "."+randomHex(12)+".tmp")
	f, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, werr := f.WriteString(content)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}

// guardAgentPath 校验目标定义路径位于 <root>/.plume/agents 内且沿途无任何符号链接，再创建目录并复核真实路径。
func guardAgentPath(rootRaw, targetPath string) error {
	root, err := filepath.Abs(rootRaw)
	if err != nil {
		return ErrDefOutsideDir
	}
	absDir := filepath.Join(root, ".plume", "agents")
	absTarget, err := filepath.Abs(targetPath)
	if err != nil || !pathWithin(absDir, absTarget) || filepath.Dir(absTarget) != absDir {
		return ErrDefOutsideDir
	}
	for _, seg := range []string{root, filepath.Join(root, ".plume"), absDir, absTarget} {
		info, lerr := os.Lstat(seg)
		if errors.Is(lerr, os.ErrNotExist) {
			continue
		}
		if lerr != nil {
			return lerr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return ErrDefSymlink
		}
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	realDir, err := filepath.EvalSymlinks(absDir)
	if err != nil {
		return err
	}
	if !pathWithin(realRoot, realDir) {
		return ErrDefOutsideDir
	}
	return nil
}

func pathWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "" || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

func sha256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// writeDefinitionAtomic 通过临时文件 + 路径二次校验 + 修订号核验实现定义文件的原子更新或无覆盖新建。
func writeDefinitionAtomic(root, dir, targetPath, original, expectedRev string, isExisting bool, content string) error {
	tmpPath, err := writeExclusiveTempFile(dir, content)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmpPath) }()

	if err := guardAgentPath(root, targetPath); err != nil {
		return err
	}
	if original != "" {
		diskRaw, rerr := os.ReadFile(targetPath)
		if errors.Is(rerr, os.ErrNotExist) {
			return ErrDefModified
		}
		if rerr != nil {
			return rerr
		}
		if sha256Hex(string(diskRaw)) != expectedRev {
			return ErrDefModified
		}
		return os.Rename(tmpPath, targetPath)
	}
	if err := os.Link(tmpPath, targetPath); err != nil {
		if errors.Is(err, os.ErrExist) {
			if isExisting {
				return ErrDefModified
			}
			return ErrDefNameTaken
		}
		return err
	}
	return nil
}

var (
	frontKeyRE   = regexp.MustCompile(`^([A-Za-z0-9_-]+)\s*:`)
	frontEndRE   = regexp.MustCompile(`\n---(?:\n|$)`)
	inlineCommRE = regexp.MustCompile(`\s+#.*$`)
)

type frontmatterEntry struct {
	key   string
	lines []string
}

func splitFrontmatterLines(raw string) ([]string, bool, string, bool) {
	text := strings.ReplaceAll(strings.TrimPrefix(raw, "\uFEFF"), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return nil, false, text, false
	}
	loc := frontEndRE.FindStringIndex(text[3:])
	if loc == nil {
		return nil, false, text, true
	}
	var lines []string
	if end := 3 + loc[0]; end > 4 {
		lines = strings.Split(text[4:end], "\n")
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
	}
	return lines, true, text[3+loc[1]:], false
}

func parseFrontmatterEntries(front []string) []frontmatterEntry {
	out := make([]frontmatterEntry, 0, len(front))
	for _, line := range front {
		if m := frontKeyRE.FindStringSubmatch(line); m != nil {
			out = append(out, frontmatterEntry{key: m[1], lines: []string{line}})
		} else if len(out) > 0 && out[len(out)-1].key != "" &&
			(strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "- ") || line == "-") {
			out[len(out)-1].lines = append(out[len(out)-1].lines, line)
		} else {
			out = append(out, frontmatterEntry{lines: []string{line}})
		}
	}
	return out
}

func unquoteFrontmatter(val string) string {
	val = strings.TrimSpace(val)
	if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
		var s string
		if json.Unmarshal([]byte(val), &s) == nil {
			return s
		}
		return val[1 : len(val)-1]
	}
	if len(val) >= 2 && val[0] == '\'' && val[len(val)-1] == '\'' {
		return strings.ReplaceAll(val[1:len(val)-1], "''", "'")
	}
	return strings.TrimSpace(inlineCommRE.ReplaceAllString(val, ""))
}

func scanUnquoted(s string, onChar func(i int, ch byte, depth int) bool) (depth int, closed bool) {
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case escaped:
			escaped = false
		case inDouble:
			escaped, inDouble = ch == '\\', ch != '"'
		case inSingle:
			inSingle = ch != '\''
		case ch == '"':
			inDouble = true
		case ch == '\'':
			inSingle = true
		case ch == '{' || ch == '[':
			depth++
		case ch == '}' || ch == ']':
			depth--
		case onChar != nil && onChar(i, ch, depth):
			return depth, true
		}
	}
	return depth, !inSingle && !inDouble
}

func splitFlowTopLevel(s string, sep byte) []string {
	var parts []string
	start := 0
	scanUnquoted(s, func(i int, ch byte, depth int) bool {
		if depth == 0 && ch == sep {
			parts, start = append(parts, s[start:i]), i+1
		}
		return false
	})
	if tail := s[start:]; strings.TrimSpace(tail) != "" {
		parts = append(parts, tail)
	}
	return parts
}

func leadingSpaces(s string) int {
	n := 0
	for n < len(s) && (s[n] == ' ' || s[n] == '\t') {
		n++
	}
	return n
}

// StopTruncatedTasks 在主会话撤回或编辑截断后，停止挂在被截断区间上的运行中/排队中子智能体任务。
func (r *Registry) StopTruncatedTasks(parentID string, removedToolCallIDs []string, keptRecords int, cutoffMs int64) []TaskRecord {
	pid := strings.TrimSpace(parentID)
	if r == nil || pid == "" {
		return nil
	}
	removedSet := make(map[string]bool, len(removedToolCallIDs))
	for _, cid := range removedToolCallIDs {
		if trimmed := strings.TrimSpace(cid); trimmed != "" {
			removedSet[trimmed] = true
		}
	}
	var stopped []TaskRecord
	for _, t := range r.store.ListTasks(pid) {
		match := t.State.IsActive() && ((t.ToolCallID != "" && removedSet[t.ToolCallID]) || keptRecords == 0 ||
			(t.ToolCallID == "" && cutoffMs > 0 && t.CreatedAt >= cutoffMs))
		if match {
			if rec, err := r.StopTask(pid, t.ID); err == nil {
				stopped = append(stopped, rec)
			}
		}
	}
	return stopped
}
