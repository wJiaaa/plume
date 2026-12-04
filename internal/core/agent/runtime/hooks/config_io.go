// config_io.go 实现用户级 hooks.json 持久化、防软链加载与保存项目级 .plume/config.json 及双格式解析。
package hooks

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/core/workspace"
	"plume/internal/infra/redact"
)

// LoadUserHooks 读取用户级全局钩子配置（不存在时返回空集合）。
func (s *Store) LoadUserHooks() (HookSet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(s.userHooksPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return HookSet{Events: map[Event][]MatcherGroup{}}, nil
		}
		return HookSet{}, fmt.Errorf("hooks: read user hooks: %s", redact.Text(err.Error()))
	}
	return parseHookSetJSON(raw)
}

// SaveUserHooks 原子保存用户级全局钩子配置（权限 0600）。
func (s *Store) SaveUserHooks(set HookSet) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeJSONAtomic(s.userHooksPath, normalizeHookSet(set), 0o600)
}

// LoadProjectHooks 从 <workspaceDir>/.plume/config.json 安全读取项目钩子。
// 先对 .plume 目录与 config.json 执行 Lstat 防符号链接攻击，并核验解析后仍在 workspaceDir 内部。
func LoadProjectHooks(workspaceDir string) (HookSet, string, error) {
	ws := strings.TrimSpace(workspaceDir)
	if ws == "" {
		return HookSet{Events: map[Event][]MatcherGroup{}}, "", nil
	}
	plumeDir := filepath.Join(ws, ".plume")
	cfgPath := filepath.Join(plumeDir, "config.json")

	dirInfo, err := os.Lstat(plumeDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return HookSet{Events: map[Event][]MatcherGroup{}}, cfgPath, nil
		}
		return HookSet{}, cfgPath, fmt.Errorf("hooks: stat .plume dir: %w", err)
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return HookSet{}, cfgPath, fmt.Errorf("%w: %s", ErrSymlinkRejected, plumeDir)
	}

	fileInfo, err := os.Lstat(cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return HookSet{Events: map[Event][]MatcherGroup{}}, cfgPath, nil
		}
		return HookSet{}, cfgPath, fmt.Errorf("hooks: stat project config: %w", err)
	}
	if fileInfo.Mode()&os.ModeSymlink != 0 || !fileInfo.Mode().IsRegular() {
		return HookSet{}, cfgPath, fmt.Errorf("%w: %s", ErrSymlinkRejected, cfgPath)
	}
	if !workspace.WithinOrIs(workspace.Canonical(ws), workspace.Canonical(cfgPath)) {
		return HookSet{}, cfgPath, fmt.Errorf("%w: path escapes workspace", ErrSymlinkRejected)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return HookSet{}, cfgPath, fmt.Errorf("hooks: read project config: %s", redact.Text(err.Error()))
	}
	raw = bytesTrimBOM(raw)
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return HookSet{}, cfgPath, fmt.Errorf("hooks: parse project config: %s", redact.Text(err.Error()))
	}
	hooksRaw, ok := doc["hooks"]
	if !ok || len(hooksRaw) == 0 || string(hooksRaw) == "null" {
		return HookSet{Events: map[Event][]MatcherGroup{}}, cfgPath, nil
	}
	set, err := parseHookSetJSON(hooksRaw)
	return set, cfgPath, err
}

// SaveProjectHooks 保存项目级钩子至 <workspaceDir>/.plume/config.json（保留其他配置键，防软链覆盖），
// 并在设置页新建/编辑后（autoApprove=true）自动将本次保存的全部项目钩子指纹标记为该工作区已信任。
func (s *Store) SaveProjectHooks(workspaceDir string, set HookSet, autoApprove bool) error {
	ws := strings.TrimSpace(workspaceDir)
	if ws == "" {
		return errors.New("hooks: workspaceDir is required")
	}
	plumeDir := filepath.Join(ws, ".plume")
	cfgPath := filepath.Join(plumeDir, "config.json")

	if info, err := os.Lstat(plumeDir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("%w: %s", ErrSymlinkRejected, plumeDir)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if info, err := os.Lstat(cfgPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("%w: %s", ErrSymlinkRejected, cfgPath)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if err := os.MkdirAll(plumeDir, 0o755); err != nil {
		return fmt.Errorf("hooks: mkdir .plume: %w", err)
	}
	doc := map[string]any{}
	if raw, err := os.ReadFile(cfgPath); err == nil && len(bytesTrimBOM(raw)) > 0 {
		if uerr := json.Unmarshal(bytesTrimBOM(raw), &doc); uerr != nil {
			return fmt.Errorf("hooks: parse existing project config: %w", uerr)
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	normalized := normalizeHookSet(set)
	doc["hooks"] = normalized
	if err := writeJSONAtomic(cfgPath, doc, 0o644); err != nil {
		return err
	}
	if autoApprove {
		for ev, groups := range normalized.Events {
			for _, g := range groups {
				for _, h := range g.Hooks {
					if err := s.Approve(ws, Fingerprint(ev, g.Matcher, h)); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// parseHookSetJSON 同时兼容 Plume 包装格式 {"events":{...}} 与 Claude Code 扁平格式 {"PreToolUse":[...]}.
func parseHookSetJSON(raw []byte) (HookSet, error) {
	trimmed := bytesTrimBOM(raw)
	if len(trimmed) == 0 {
		return HookSet{Events: map[Event][]MatcherGroup{}}, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return HookSet{}, fmt.Errorf("hooks: invalid hooks json: %w", err)
	}
	eventsRaw := obj
	if nested, ok := obj["events"]; ok && len(nested) > 0 && string(nested) != "null" {
		var nestedMap map[string]json.RawMessage
		if err := json.Unmarshal(nested, &nestedMap); err != nil {
			return HookSet{}, fmt.Errorf("hooks: invalid events map: %w", err)
		}
		eventsRaw = nestedMap
	}
	out := HookSet{Events: map[Event][]MatcherGroup{}}
	for k, v := range eventsRaw {
		ev := Event(k)
		if !IsValidEvent(ev) {
			continue
		}
		var groups []MatcherGroup
		if err := json.Unmarshal(v, &groups); err != nil {
			return HookSet{}, fmt.Errorf("hooks: invalid groups for event %s: %w", ev, err)
		}
		out.Events[ev] = groups
	}
	return normalizeHookSet(out), nil
}

func normalizeHookSet(in HookSet) HookSet {
	out := HookSet{Events: map[Event][]MatcherGroup{}}
	for ev, groups := range in.Events {
		if !IsValidEvent(ev) || len(groups) == 0 {
			continue
		}
		cleanGroups := make([]MatcherGroup, 0, len(groups))
		for _, g := range groups {
			cleanHooks := make([]HookDefinition, 0, len(g.Hooks))
			for _, h := range g.Hooks {
				if strings.TrimSpace(h.Command) == "" {
					continue
				}
				if h.Type == "" {
					h.Type = "command"
				}
				cleanHooks = append(cleanHooks, h)
			}
			if len(cleanHooks) > 0 {
				cleanGroups = append(cleanGroups, MatcherGroup{Matcher: strings.TrimSpace(g.Matcher), Hooks: cleanHooks})
			}
		}
		if len(cleanGroups) > 0 {
			out.Events[ev] = cleanGroups
		}
	}
	return out
}

func bytesTrimBOM(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		return b[3:]
	}
	return b
}
