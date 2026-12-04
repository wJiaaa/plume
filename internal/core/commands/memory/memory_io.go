// memory_io.go 封装记忆配置文件、用户条目文件与项目元数据的 0600 原子落盘及键规范化辅助函数。
package memory

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (s *Store) readSettingsLocked() (Settings, error) {
	path := filepath.Join(s.rootDir, settingsFileName)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return DefaultSettings(), nil
	}
	if err != nil {
		return Settings{}, fmt.Errorf("read memory settings: %w", err)
	}
	cfg := DefaultSettings()
	if strings.TrimSpace(string(raw)) != "" {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return Settings{}, fmt.Errorf("parse memory settings: %w", err)
		}
	}
	return cfg, nil
}

func (s *Store) readUserEntriesLocked() ([]UserEntry, error) {
	path := filepath.Join(s.rootDir, userJSONName)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read user memory: %w", err)
	}
	var entries []UserEntry
	if strings.TrimSpace(string(raw)) != "" {
		if err := json.Unmarshal(raw, &entries); err != nil {
			return nil, fmt.Errorf("parse user memory: %w", err)
		}
	}
	return entries, nil
}

func (s *Store) writeUserEntriesLocked(entries []UserEntry) error {
	raw, err := json.MarshalIndent(entries, "", "\t")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := atomicWriteFile(filepath.Join(s.rootDir, userJSONName), raw, 0o600); err != nil {
		return err
	}
	var b strings.Builder
	if len(entries) > 0 {
		b.WriteString("# User Memory\n\n")
		for _, e := range entries {
			b.WriteString("- ")
			b.WriteString(e.Content)
			b.WriteByte('\n')
		}
	}
	return atomicWriteFile(s.UserMemoryFilePath(), []byte(b.String()), 0o600)
}

func (s *Store) invalidateProjectFrozenLocked(canonicalProject string) {
	for id, snap := range s.frozen {
		if sameCanonicalPath(snap.CanonicalProject, canonicalProject) {
			delete(s.frozen, id)
		}
	}
}

func readProjectMetaFile(path string) (ProjectMeta, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ProjectMeta{}, nil
	}
	if err != nil {
		return ProjectMeta{}, fmt.Errorf("read project memory meta: %w", err)
	}
	var meta ProjectMeta
	if strings.TrimSpace(string(raw)) != "" {
		if err := json.Unmarshal(raw, &meta); err != nil {
			return ProjectMeta{}, fmt.Errorf("parse project memory meta: %w", err)
		}
	}
	return meta, nil
}

func writeProjectMetaFile(path string, meta ProjectMeta) error {
	raw, err := json.MarshalIndent(meta, "", "\t")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return atomicWriteFile(path, raw, 0o600)
}

func readOptionalText(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.ReplaceAll(strings.TrimPrefix(string(raw), "\uFEFF"), "\r\n", "\n"), nil
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".mem-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = os.Remove(tmpPath) // 失败路径尽力清理临时文件，保留原始错误。
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

func newEntryID() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand 在现代 OS 上不返回错误，退化零字节也安全。
	return "mem-" + hex.EncodeToString(b[:])
}

func normalizeMemoryKey(s string) string {
	trimmed := strings.TrimSpace(s)
	trimmed = strings.TrimPrefix(trimmed, "- ")
	trimmed = strings.TrimPrefix(trimmed, "* ")
	fields := strings.Fields(strings.ToLower(trimmed))
	return strings.Join(fields, " ")
}
