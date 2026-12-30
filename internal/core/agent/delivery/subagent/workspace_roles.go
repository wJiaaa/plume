// workspace_roles.go 实现工作区 .plume/agents/*.md 的 os.OpenRoot 防逃逸读写、
// 符号链接与授权目录校验、TTL 缓存及 YAML Frontmatter 解析与渲染。
package subagent

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	workspacePlumeDir    = ".plume"
	workspaceAgentsDir   = ".plume/agents"
	maxWorkspaceRoles    = 64
	maxWorkspaceRoleSize = 256 << 10
	workspaceCacheTTL    = 3 * time.Second
)

var (
	strictNameRE  = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9_-]{0,62}[a-z0-9])?$`)
	positiveIntRE = regexp.MustCompile(`^[1-9]\d*$`)
	frontKeyRE    = regexp.MustCompile(`^([A-Za-z0-9_-]+)\s*:`)
)

// SaveWorkspaceRole 校验目录归属与路径安全后，经 os.OpenRoot 原子写入 <cwd>/.plume/agents/<name>.md。
func (s *RoleStore) SaveWorkspaceRole(cwd string, draft RoleDraft, authorizedRoots []string) (RoleSpec, error) {
	name, err := validateStrictName(draft.Name)
	if err != nil {
		return RoleSpec{}, err
	}
	prompt := strings.TrimSpace(draft.Prompt)
	if prompt == "" {
		return RoleSpec{}, fmt.Errorf("%w: role prompt is required", ErrInvalidArgument)
	}
	rootPath, err := authorizeWorkspaceRoot(cwd, authorizedRoots)
	if err != nil {
		return RoleSpec{}, err
	}
	r, err := os.OpenRoot(rootPath)
	if err != nil {
		return RoleSpec{}, fmt.Errorf("%w: open workspace root: %v", ErrPermissionDenied, err)
	}
	defer func() { _ = r.Close() }()

	fileName := name + ".md"
	targetRel := workspaceAgentsDir + "/" + fileName
	if err := checkRootNoSymlink(r, targetRel); err != nil {
		return RoleSpec{}, err
	}
	if err := r.MkdirAll(workspaceAgentsDir, 0o755); err != nil {
		return RoleSpec{}, err
	}
	if err := checkRootNoSymlink(r, targetRel); err != nil {
		return RoleSpec{}, err
	}

	clean := draft.Clone()
	clean.Name, clean.Prompt = name, prompt
	if IsBuiltinReadOnlyRole(name) || clean.ReadOnly {
		clean.ReadOnly, clean.AllTools = true, false
		clean.Tools = SanitizeReadOnlyTools(name, clean.Tools)
	}
	rendered := RenderRoleMarkdown(clean)
	if err := writeAtomicInRoot(r, workspaceAgentsDir, fileName, rendered); err != nil {
		return RoleSpec{}, err
	}
	s.InvalidateWorkspaceCache()

	absTarget := filepath.Join(rootPath, ".plume", "agents", fileName)
	parsed, err := ParseRoleMarkdown(fileName, rendered, RoleWorkspace, absTarget)
	if err != nil {
		return RoleSpec{}, err
	}
	for _, spec := range MergeRoles(s.current().customRoles, []RoleSpec{parsed}) {
		if spec.Name == name {
			return spec, nil
		}
	}
	return parsed, nil
}

// DeleteWorkspaceRole 经 os.OpenRoot 安全删除项目级 <cwd>/.plume/agents/<name>.md。
func (s *RoleStore) DeleteWorkspaceRole(cwd, rawName string, authorizedRoots []string) error {
	name, err := validateStrictName(rawName)
	if err != nil {
		return err
	}
	rootPath, err := authorizeWorkspaceRoot(cwd, authorizedRoots)
	if err != nil {
		return err
	}
	r, err := os.OpenRoot(rootPath)
	if err != nil {
		return fmt.Errorf("%w: open workspace root: %v", ErrPermissionDenied, err)
	}
	defer func() { _ = r.Close() }()

	targetRel := workspaceAgentsDir + "/" + name + ".md"
	if err := checkRootNoSymlink(r, targetRel); err != nil {
		return err
	}
	info, err := r.Lstat(targetRel)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: workspace role %q does not exist", ErrNotFound, name)
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("%w: target workspace role must be a regular file", ErrPermissionDenied)
	}
	if err := r.Remove(targetRel); err != nil {
		return err
	}
	s.InvalidateWorkspaceCache()
	return nil
}

func (s *RoleStore) loadWorkspaceRolesCached(cwd string) []RoleSpec {
	dir := strings.TrimSpace(cwd)
	if dir == "" {
		return nil
	}
	now := s.nowFn()
	if entry, ok := s.current().wsCache[dir]; ok && now.Sub(entry.loadedAt) < workspaceCacheTTL {
		return cloneRoleSpecs(entry.roles)
	}
	loaded := readWorkspaceRoles(dir)
	// 仅刷新内存缓存；队列关闭时直接返回已读切片。
	_ = s.mutate(func(next *rolesSnapshot) error {
		next.wsCache[dir] = wsCacheEntry{loadedAt: now, roles: cloneRoleSpecs(loaded)}
		return nil
	}, false)
	return loaded
}

// ParseRoleMarkdown 解析工作区 .plume/agents/*.md 的 YAML Frontmatter 与提示词正文。
func ParseRoleMarkdown(filename, raw string, source RoleSource, sourcePath string) (RoleSpec, error) {
	front, body := splitFrontmatter(raw)
	kv, lists, hasKey, outputRaw := parseFrontmatterFields(front)
	stem := strings.TrimSuffix(filepath.Base(strings.ReplaceAll(filename, "\\", "/")), filepath.Ext(filename))
	name := NormalizeRoleName(cmp.Or(kv["name"], stem))
	if name == "" {
		return RoleSpec{}, fmt.Errorf("%w: empty role name in %q", ErrInvalidArgument, filename)
	}
	allTools, tools := resolveToolsField(hasKey["tools"], kv["tools"], lists["tools"])
	spec := RoleSpec{
		RoleDraft: RoleDraft{
			Name: name, Label: kv["label"], Description: kv["description"],
			Color: kv["color"], Avatar: kv["avatar"], Tag: kv["tag"],
			AllTools: allTools, Tools: tools,
			DisallowedTools: resolveListField(kv["disallowed_tools"], lists["disallowed_tools"]),
			ReadOnly:        parseBool(cmp.Or(kv["readonly"], kv["read_only"])),
			Model:           kv["model"],
			Thinking:        NormalizeThinking(cmp.Or(kv["thinking"], kv["thinking_effort"])),
			OutputSchema:    outputRaw,
			YieldMode:       parseYieldMode(cmp.Or(kv["schema-mode"], kv["schemamode"], kv["yield_mode"], kv["yield-mode"])),
			Prompt:          strings.TrimSpace(body),
		},
		Source:             source,
		SourcePath:         sourcePath,
		hasToolsField:      hasKey["tools"],
		hasReadOnlyField:   hasKey["readonly"] || hasKey["read_only"],
		hasDisallowedField: hasKey["disallowed_tools"],
		hasOutputField:     len(outputRaw) > 0,
	}
	if turnsRaw := cmp.Or(kv["max-turns"], kv["maxturns"], kv["checkpoint_turns"], kv["checkpoint-turns"]); positiveIntRE.MatchString(turnsRaw) {
		if n, err := strconv.Atoi(turnsRaw); err == nil && n > 0 {
			spec.CheckpointTurns = n
		}
	}
	finalizeRole(&spec)
	return spec, nil
}

// RenderRoleMarkdown 将 RoleDraft 渲染为带 YAML Frontmatter 的 .plume/agents/<name>.md 内容。
func RenderRoleMarkdown(d RoleDraft) string {
	var b strings.Builder
	b.WriteString("---\n")
	writeField := func(k, v string) {
		if strings.TrimSpace(v) != "" {
			q, _ := json.Marshal(strings.TrimSpace(v))
			fmt.Fprintf(&b, "%s: %s\n", k, string(q))
		}
	}
	writeField("name", d.Name)
	writeField("description", d.Description)
	if d.ReadOnly {
		b.WriteString("readOnly: true\n")
	}
	if d.AllTools && !d.ReadOnly {
		b.WriteString("tools: \"*\"\n")
	} else {
		fmt.Fprintf(&b, "tools: [%s]\n", strings.Join(d.Tools, ", "))
	}
	writeField("model", d.Model)
	writeField("thinking", d.Thinking)
	writeField("avatar", d.Avatar)
	if len(bytes.TrimSpace(d.OutputSchema)) > 0 && json.Valid(d.OutputSchema) {
		var comp bytes.Buffer
		if json.Compact(&comp, d.OutputSchema) == nil {
			fmt.Fprintf(&b, "output: %s\n", comp.String())
		}
	}
	b.WriteString("---\n")
	b.WriteString(strings.TrimSpace(d.Prompt))
	b.WriteByte('\n')
	return b.String()
}

func validateStrictName(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "/\\.\x00") || !strictNameRE.MatchString(trimmed) {
		return "", fmt.Errorf("%w: invalid workspace role name %q", ErrInvalidArgument, raw)
	}
	return trimmed, nil
}

func authorizeWorkspaceRoot(rawCWD string, authorizedRoots []string) (string, error) {
	cwd := strings.TrimSpace(rawCWD)
	if cwd == "" || strings.ContainsRune(cwd, 0) || !filepath.IsAbs(cwd) {
		return "", fmt.Errorf("%w: workspace cwd must be an absolute path", ErrInvalidArgument)
	}
	root, err := filepath.Abs(filepath.Clean(cwd))
	if err != nil {
		return "", fmt.Errorf("%w: invalid workspace cwd", ErrInvalidArgument)
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: workspace cwd must be an existing non-symlink directory", ErrPermissionDenied)
	}
	if len(authorizedRoots) == 0 {
		return root, nil
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("%w: resolve workspace root", ErrPermissionDenied)
	}
	for _, cand := range authorizedRoots {
		if abs, aErr := filepath.Abs(filepath.Clean(strings.TrimSpace(cand))); aErr == nil {
			if realCand, eErr := filepath.EvalSymlinks(abs); eErr == nil && realCand == realRoot {
				return root, nil
			} else if abs == realRoot {
				return root, nil
			}
		}
	}
	return "", fmt.Errorf("%w: workspace cwd is not an authorized project directory", ErrPermissionDenied)
}

func checkRootNoSymlink(r *os.Root, targetRel string) error {
	segs := []string{workspacePlumeDir, workspaceAgentsDir}
	if targetRel != "" {
		segs = append(segs, targetRel)
	}
	for _, seg := range segs {
		info, err := r.Lstat(seg)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink or inaccessible path in workspace agents dir", ErrPermissionDenied)
		}
		if seg != targetRel && !info.IsDir() {
			return fmt.Errorf("%w: workspace agents parent is not a directory", ErrInvalidArgument)
		}
	}
	return nil
}

func writeAtomicInRoot(r *os.Root, dirRel, fileName, content string) error {
	targetRel := dirRel + "/" + fileName
	if info, err := r.Lstat(targetRel); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("%w: target workspace role must be a regular file", ErrPermissionDenied)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return err
	}
	tmpRel := fmt.Sprintf("%s/.tmp-%s-%s", dirRel, fileName, hex.EncodeToString(buf[:]))
	f, err := r.OpenFile(tmpRel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, wErr := f.WriteString(content)
	if err := errors.Join(wErr, f.Sync(), f.Close()); err != nil {
		_ = r.Remove(tmpRel)
		return err
	}
	if err := r.Rename(tmpRel, targetRel); err != nil {
		_ = r.Remove(tmpRel)
		return err
	}
	return nil
}

func readWorkspaceRoles(rawCWD string) []RoleSpec {
	rootPath, err := authorizeWorkspaceRoot(rawCWD, nil)
	if err != nil {
		return nil
	}
	r, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil
	}
	defer func() { _ = r.Close() }()
	if checkRootNoSymlink(r, "") != nil {
		return nil
	}
	dirFile, err := r.Open(workspaceAgentsDir)
	if err != nil {
		return nil
	}
	defer func() { _ = dirFile.Close() }()
	entries, err := dirFile.ReadDir(-1)
	if err != nil {
		return nil
	}
	var names []string
	for _, ent := range entries {
		if n := ent.Name(); !ent.IsDir() && !strings.HasPrefix(n, ".") && strings.EqualFold(filepath.Ext(n), ".md") {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	if len(names) > maxWorkspaceRoles {
		names = names[:maxWorkspaceRoles]
	}
	out := make([]RoleSpec, 0, len(names))
	for _, name := range names {
		data, rErr := readRegularInRoot(r, workspaceAgentsDir+"/"+name)
		if rErr != nil {
			continue
		}
		absPath := filepath.Join(rootPath, ".plume", "agents", name)
		if spec, pErr := ParseRoleMarkdown(name, string(data), RoleWorkspace, absPath); pErr == nil {
			out = append(out, spec)
		}
	}
	return out
}

func readRegularInRoot(r *os.Root, relPath string) ([]byte, error) {
	info, err := r.Lstat(relPath)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, ErrPermissionDenied
	}
	f, err := r.Open(relPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxWorkspaceRoleSize+1))
	if err != nil || len(data) > maxWorkspaceRoleSize {
		return nil, ErrInvalidArgument
	}
	return data, nil
}

func splitFrontmatter(raw string) ([]string, string) {
	text := strings.ReplaceAll(strings.TrimPrefix(raw, "\uFEFF"), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return nil, text
	}
	idx := strings.Index(text[4:], "\n---")
	if idx < 0 {
		return nil, text
	}
	end := 4 + idx
	rest := strings.TrimPrefix(text[end+4:], "\n")
	return strings.Split(text[4:end], "\n"), rest
}

func parseFrontmatterFields(lines []string) (map[string]string, map[string][]string, map[string]bool, json.RawMessage) {
	kv := map[string]string{}
	lists := map[string][]string{}
	hasKey := map[string]bool{}
	var outputRaw json.RawMessage
	for i := 0; i < len(lines); i++ {
		m := frontKeyRE.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		lk := strings.ToLower(m[1])
		hasKey[lk] = true
		_, after, _ := strings.Cut(lines[i], ":")
		val := strings.TrimSpace(after)
		var cont []string
		for i+1 < len(lines) && (strings.HasPrefix(lines[i+1], " ") || strings.HasPrefix(lines[i+1], "\t") || strings.HasPrefix(lines[i+1], "- ")) {
			i++
			cont = append(cont, lines[i])
		}
		if lk == "output" || lk == "output_schema" {
			candidate := strings.TrimSpace(val + "\n" + strings.Join(cont, "\n"))
			if strings.HasPrefix(candidate, "{") && json.Valid([]byte(candidate)) {
				outputRaw = json.RawMessage(candidate)
			}
			continue
		}
		if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
			lists[lk] = splitCSV(val[1 : len(val)-1])
		} else if val == "" && len(cont) > 0 {
			for _, cl := range cont {
				if item, ok := strings.CutPrefix(strings.TrimSpace(cl), "-"); ok {
					if clean := trimQuotes(item); clean != "" {
						lists[lk] = append(lists[lk], clean)
					}
				}
			}
		} else {
			kv[lk] = trimQuotes(val)
		}
	}
	return kv, lists, hasKey, outputRaw
}

func resolveToolsField(present bool, raw string, list []string) (bool, []string) {
	if !present {
		return true, nil
	}
	if list != nil {
		return false, list
	}
	if trimmed := strings.TrimSpace(raw); trimmed == "" || trimmed == "*" {
		return true, nil
	}
	items := splitCSV(raw)
	return len(items) == 0, items
}

func resolveListField(raw string, list []string) []string {
	if len(list) > 0 {
		return list
	}
	return splitCSV(raw)
}

func splitCSV(raw string) []string {
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		if clean := trimQuotes(part); clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

func trimQuotes(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func parseBool(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "yes", "1", "on":
		return true
	default:
		return false
	}
}

func parseYieldMode(raw string) YieldMode {
	if strings.EqualFold(strings.TrimSpace(raw), string(YieldStrict)) {
		return YieldStrict
	}
	return YieldPermissive
}
