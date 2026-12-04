// skills_commands_crud.go 提供自定义 `/` 命令的创建、编辑、安全删除（移至废纸篓）及路径安全校验辅助。
package skills

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/core/commands"
)

const maxCommandDocBytes int64 = 2 * 1024 * 1024

// CommandManager 管理个人与项目自定义 `/` 命令的增删改与实时读取。
type CommandManager struct {
	AppDataDir    string
	ClaudeHome    string
	Builtins      []BuiltinCommand
	AllowSymlinks bool
	Trash         TrashFunc
}

// List 加载指定项目（可选）和个人的全部命令、诊断与遮蔽信息。
func (m *CommandManager) List(workspaceDir string) CommandLoadResult {
	return LoadCommands(m.loadOptions(workspaceDir))
}

// Expand 每次实时从磁盘加载并展开斜杠命令。
func (m *CommandManager) Expand(workspaceDir, name, rest string) (CommandExpandResult, error) {
	return ExpandCommand(m.loadOptions(workspaceDir), name, rest)
}

// Create 在个人或项目 Plume 命令目录中新建 Markdown 命令文件（拒绝与内置命令重名与非法名）。
func (m *CommandManager) Create(workspaceDir string, scope commands.Scope, name, content string) (string, error) {
	trimmedName := strings.TrimSpace(name)
	if !commands.ValidCreateName(trimmedName) {
		return "", fmt.Errorf("%w: %q", commands.ErrInvalidName, name)
	}
	if m.isBuiltinName(trimmedName) {
		return "", fmt.Errorf("%w: /%s", ErrBuiltinReadOnly, trimmedName)
	}
	baseDir, expectedDir, err := m.targetCommandDirs(workspaceDir, scope)
	if err != nil {
		return "", err
	}
	// 创建目录与文件前逐段 Lstat 校验从 baseDir 到目标命令目录的所有已存在父目录均非软链。
	if err := rejectSymlinkParentSegments(baseDir, expectedDir); err != nil {
		return "", err
	}
	dir, err := commands.EnsureFolder(m.AppDataDir, workspaceDir, scope)
	if err != nil {
		return "", err
	}
	if err := rejectSymlinkParentSegments(baseDir, dir); err != nil {
		return "", err
	}
	target := filepath.Join(dir, trimmedName+".md")
	if info, lErr := os.Lstat(target); lErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: %s", ErrSymlinkRejected, target)
		}
		return "", fmt.Errorf("%w: %s", commands.ErrAlreadyExists, target)
	}
	body := content
	if strings.TrimSpace(body) == "" {
		body = DefaultCommandTemplate(trimmedName)
	}
	return commands.CreateFile(m.AppDataDir, workspaceDir, scope, trimmedName, body)
}

// Update 编辑已加载的命令文件内容（先校验属于已知命令路径、非内置且先 Lstat 防软链覆盖，再原子替换）。
func (m *CommandManager) Update(workspaceDir, path, content string) error {
	cleanPath, err := m.verifyKnownCommandPath(workspaceDir, path)
	if err != nil {
		return err
	}
	info, err := os.Lstat(cleanPath)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s", ErrSymlinkRejected, cleanPath)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("skills: command path is not a regular file: %s", cleanPath)
	}
	return atomicWriteFile(cleanPath, []byte(content), 0o644)
}

// Delete 将已知自定义命令文件移至废纸篓（强校验普通文件、.md 后缀且位于合法扫描源目录内，绝不删目录或软链）。
func (m *CommandManager) Delete(workspaceDir, path string) error {
	cleanPath, err := m.verifyKnownCommandPath(workspaceDir, path)
	if err != nil {
		return err
	}
	if m.Trash == nil {
		return ErrTrashFuncMissing
	}
	if !strings.HasSuffix(strings.ToLower(cleanPath), ".md") {
		return fmt.Errorf("%w: only .md command files can be deleted: %s", commands.ErrNotLoaded, cleanPath)
	}
	info, err := os.Lstat(cleanPath)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s", ErrSymlinkRejected, cleanPath)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("skills: refusing to delete non-regular command path: %s", cleanPath)
	}
	return m.Trash(cleanPath)
}

// DefaultCommandTemplate 生成新建自定义命令时的默认 Markdown 模板。
func DefaultCommandTemplate(name string) string {
	return fmt.Sprintf("---\ndescription: %s\nargument-hint: <args>\n---\n\n请完成以下任务：\n\n$ARGUMENTS\n", name)
}

func (m *CommandManager) loadOptions(workspaceDir string) CommandLoadOptions {
	return CommandLoadOptions{
		AppDataDir:    m.AppDataDir,
		WorkspaceDir:  commands.IsAbsoluteProject(workspaceDir),
		ClaudeHome:    m.ClaudeHome,
		Builtins:      m.Builtins,
		AllowSymlinks: m.AllowSymlinks,
	}
}

func (m *CommandManager) isBuiltinName(name string) bool {
	builtins := m.Builtins
	if builtins == nil {
		builtins = DefaultBuiltinCommands()
	}
	low := strings.ToLower(strings.TrimSpace(name))
	for _, b := range builtins {
		if strings.ToLower(strings.TrimSpace(b.Name)) == low {
			return true
		}
	}
	return false
}

func (m *CommandManager) targetCommandDirs(workspaceDir string, scope commands.Scope) (baseDir, targetDir string, err error) {
	if scope == commands.ScopeWorkspace {
		proj := commands.IsAbsoluteProject(workspaceDir)
		if proj == "" {
			return "", "", commands.ErrScopeNeedsProject
		}
		return proj, commands.ProjectDir(proj), nil
	}
	appDir := strings.TrimSpace(m.AppDataDir)
	if appDir == "" {
		return "", "", errors.New("commands: personal commands directory is empty")
	}
	return filepath.Clean(appDir), commands.PersonalDir(appDir), nil
}

// rejectSymlinkParentSegments 逐段 Lstat 校验 baseDir 与 targetDir 之间每一级已存在目录均非符号链接且为目录。
func rejectSymlinkParentSegments(baseDir, targetDir string) error {
	cleanBase := filepath.Clean(baseDir)
	cleanTarget := filepath.Clean(targetDir)
	rel, err := filepath.Rel(cleanBase, cleanTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("%w: %s", ErrSymlinkRejected, targetDir)
	}
	if rel == "." || rel == "" {
		return nil
	}
	cur := cleanBase
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		info, lErr := os.Lstat(cur)
		if errors.Is(lErr, os.ErrNotExist) {
			return nil
		}
		if lErr != nil {
			return lErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: parent directory is symlink: %s", ErrSymlinkRejected, cur)
		}
		if !info.IsDir() {
			return fmt.Errorf("skills: parent path is not a directory: %s", cur)
		}
	}
	return nil
}

func (m *CommandManager) isWithinAllowedCommandSources(workspaceDir, cleanPath string) bool {
	if !strings.HasSuffix(strings.ToLower(cleanPath), ".md") {
		return false
	}
	sources := CommandSources(m.AppDataDir, commands.IsAbsoluteProject(workspaceDir), m.ClaudeHome)
	targetCanon, okTarget := canonicalPathWithAncestors(cleanPath, 0)
	if !okTarget {
		return false
	}
	for _, src := range sources {
		if strings.TrimSpace(src.Dir) == "" {
			continue
		}
		srcClean := filepath.Clean(src.Dir)
		if !isPathInside(srcClean, cleanPath) || isPathSame(srcClean, cleanPath) {
			continue
		}
		if !m.AllowSymlinks {
			if err := rejectSymlinkParentSegments(srcClean, filepath.Dir(cleanPath)); err != nil {
				continue
			}
		}
		srcCanon, okSrc := canonicalPathWithAncestors(srcClean, 0)
		if okSrc && isPathInside(srcCanon, targetCanon) && !isPathSame(srcCanon, targetCanon) {
			return true
		}
	}
	return false
}

func isPathSame(a, b string) bool {
	return isPathInside(a, b) && isPathInside(b, a)
}

func (m *CommandManager) verifyKnownCommandPath(workspaceDir, path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", commands.ErrNotLoaded
	}
	clean := filepath.Clean(trimmed)
	if !m.isWithinAllowedCommandSources(workspaceDir, clean) {
		return "", fmt.Errorf("%w: %s", commands.ErrNotLoaded, path)
	}
	loaded := m.List(workspaceDir)
	for _, c := range loaded.Disk {
		if filepath.Clean(c.Path) == clean {
			return clean, nil
		}
	}
	for _, d := range loaded.Diagnostics {
		if filepath.Clean(d.Path) == clean {
			return clean, nil
		}
	}
	for _, s := range loaded.Shadows {
		if filepath.Clean(s.ShadowedPath) == clean {
			return clean, nil
		}
	}
	return "", fmt.Errorf("%w: %s", commands.ErrNotLoaded, path)
}

func readRegularFileNoSymlink(path string, checkSymlink bool) ([]byte, error) {
	return readRegularFileBounded(path, checkSymlink, maxCommandDocBytes)
}

func readRegularFileBounded(path string, checkSymlink bool, maxBytes int64) ([]byte, error) {
	linfo, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if linfo.Mode()&os.ModeSymlink != 0 && checkSymlink {
		return nil, ErrSymlinkRejected
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("skills: path is not a regular file: %s", path)
	}
	if st.Size() > maxBytes {
		return nil, fmt.Errorf("skills: file size %d exceeds max %d bytes", st.Size(), maxBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("skills: file content exceeds max %d bytes", maxBytes)
	}
	return raw, nil
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".plume-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = os.Remove(tmpPath) // 失败路径尽力清理临时文件，保留原始错误。
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close() // 写入已失败，关闭错误不覆盖主错误。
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

func commandSourceLabel(scope commands.Scope, origin commands.Origin) string {
	if origin == commands.OriginClaude {
		if scope == commands.ScopeWorkspace {
			return "项目 (.claude)"
		}
		return "个人 (.claude)"
	}
	if scope == commands.ScopeWorkspace {
		return "项目"
	}
	return "个人"
}

func firstPresent(m map[string]string, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v
		}
	}
	return ""
}

func parseCommandDelivery(raw string) (commands.Delivery, bool) {
	switch raw {
	case "", "prompt":
		return commands.DeliveryDefault, false
	case "steer":
		return commands.DeliverySteer, false
	case "followUp":
		return commands.DeliveryFollowUp, false
	default:
		return commands.DeliveryDefault, true
	}
}

func commandNameFromPath(dir, file string) string {
	rel, err := filepath.Rel(dir, file)
	if err != nil {
		rel = filepath.Base(file)
	}
	if len(rel) >= 3 && strings.EqualFold(rel[len(rel)-3:], ".md") {
		rel = rel[:len(rel)-3]
	}
	return strings.ToLower(strings.Join(strings.Split(rel, string(filepath.Separator)), ":"))
}

func firstNonEmptyBodyLine(body string) string {
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#"))
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func truncateByRunes(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit || limit <= 1 {
		return s
	}
	return string(runes[:limit-1]) + "…"
}
