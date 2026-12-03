// manage.go 负责命令目录准备、互斥创建命令文件、已知路径核验与已占用名统计。
package commands

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// IsAbsoluteProject 校验并返回清理后的绝对项目路径；空串或相对路径返回空串。
func IsAbsoluteProject(cwd string) string {
	if cwd == "" || !filepath.IsAbs(cwd) {
		return ""
	}
	return filepath.Clean(cwd)
}

// EnsureFolder 确保指定作用域对应的 Plume 命令目录存在并返回其路径。
// 当 scope 为 ScopeWorkspace 且 cwd 非绝对路径时返回 ErrScopeNeedsProject。
func EnsureFolder(appDataDir, cwd string, scope Scope) (string, error) {
	var dir string
	if scope == ScopeWorkspace {
		project := IsAbsoluteProject(cwd)
		if project == "" {
			return "", ErrScopeNeedsProject
		}
		dir = ProjectDir(project)
	} else {
		dir = PersonalDir(appDataDir)
		if dir == "" {
			return "", errors.New("commands: personal commands directory is empty")
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// CreateFile 校验命令名并互斥写入新的 Markdown 命令文件，重名时返回包装后的 ErrAlreadyExists。
func CreateFile(appDataDir, cwd string, scope Scope, name, template string) (string, error) {
	if !ValidCreateName(name) {
		return "", ErrInvalidName
	}
	dir, err := EnsureFolder(appDataDir, cwd, scope)
	if err != nil {
		return "", err
	}
	file := filepath.Join(dir, name+".md")
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if os.IsExist(err) {
			return "", fmt.Errorf("%w: %v", ErrAlreadyExists, err)
		}
		return "", err
	}
	_, writeErr := f.WriteString(template)
	closeErr := f.Close()
	if writeErr != nil {
		return "", writeErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	return file, nil
}

// KnownPaths 汇总加载结果中出现过的全部命令与诊断文件路径，供删除前安全核验。
func KnownPaths(res LoadResult) map[string]bool {
	known := make(map[string]bool, len(res.Commands)+len(res.Diagnostics))
	for _, cmd := range res.Commands {
		if cmd.Path != "" {
			known[cmd.Path] = true
		}
	}
	for _, diag := range res.Diagnostics {
		if diag.Path != "" {
			known[diag.Path] = true
		}
	}
	return known
}

// TakenPlumeNames 按作用域统计已由 Plume 目录定义的命令名；Claude 来源同名命令不阻挡新建。
func TakenPlumeNames(cmds []DiskCommand) map[Scope]map[string]bool {
	taken := map[Scope]map[string]bool{
		ScopeWorkspace: make(map[string]bool),
		ScopeUser:      make(map[string]bool),
	}
	for _, cmd := range cmds {
		if cmd.Origin != OriginPlume {
			continue
		}
		if taken[cmd.Scope] == nil {
			taken[cmd.Scope] = make(map[string]bool)
		}
		taken[cmd.Scope][cmd.Name] = true
	}
	return taken
}
