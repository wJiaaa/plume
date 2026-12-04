// skills_commands_crud.go 提供自定义 `/` 命令的创建、编辑、安全删除（移至废纸篓）及路径安全校验辅助。
package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/core/commands"
)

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
	dir, err := commands.EnsureFolder(m.AppDataDir, workspaceDir, scope)
	if err != nil {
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

// Delete 将已知自定义命令文件移至废纸篓（禁止删除内置只读命令或未加载路径）。
func (m *CommandManager) Delete(workspaceDir, path string) error {
	cleanPath, err := m.verifyKnownCommandPath(workspaceDir, path)
	if err != nil {
		return err
	}
	if m.Trash == nil {
		return ErrTrashFuncMissing
	}
	info, err := os.Lstat(cleanPath)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 && !m.AllowSymlinks {
		return fmt.Errorf("%w: %s", ErrSymlinkRejected, cleanPath)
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

func (m *CommandManager) verifyKnownCommandPath(workspaceDir, path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", commands.ErrNotLoaded
	}
	clean := filepath.Clean(trimmed)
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
	if checkSymlink {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, ErrSymlinkRejected
		}
	}
	return os.ReadFile(path)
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
