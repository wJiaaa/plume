// chat_markdown_file_link.go 定义文件链接的安全路径边界与行内标题计算。
package main

import (
	"os"
	"path/filepath"
	"strings"
)

func workspaceRelativePath(cwd, path string) (string, bool) {
	if strings.HasPrefix(path, "//") || strings.HasPrefix(path, "\\\\") || strings.HasPrefix(path, "\\\\.\\") || strings.HasPrefix(path, "\\\\?\\") {
		return "", false
	}
	pathFS := filepath.FromSlash(path)
	if !filepath.IsAbs(pathFS) {
		return cleanWorkspaceQuery(path)
	}
	if strings.TrimSpace(cwd) == "" {
		return "", false
	}
	root, rootErr := filepath.Abs(cwd)
	target, targetErr := filepath.Abs(pathFS)
	if rootErr != nil || targetErr != nil {
		return "", false
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return cleanWorkspaceQuery(filepath.ToSlash(rel))
}

func workspacePathAllowed(cwd, path string) bool {
	_, ok := workspaceRelativePath(cwd, path)
	return ok
}

// isLexicalSubpath 以纯词法方式判断 target 是否落在 dir 之下，供渲染热路径免 I/O 拦截数据目录。
func isLexicalSubpath(dir, target string) bool {
	if dir == "" || target == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(target))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func workspacePathHasSymlink(root, rel string) bool {
	clean, ok := cleanWorkspaceQuery(rel)
	if !ok {
		return true
	}
	current := filepath.Clean(root)
	for _, part := range strings.Split(clean, "/") {
		current = filepath.Join(current, filepath.FromSlash(part))
		info, err := os.Lstat(current)
		if err != nil {
			return false
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

func markdownFileLinkCaption(ref workspaceFileRef, label string) (string, string) {
	pathPart := ref.written
	if pathPart == "" {
		pathPart = ref.relPath
	}
	pathPart = strings.TrimRight(pathPart, "/\\")
	labelPath, _, _ := splitFilePathAndLine(label)
	labelPath = filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(labelPath), "./"))
	relPath := filepath.ToSlash(strings.TrimRight(ref.relPath, "/\\"))
	pathPath := filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(pathPart), "./"))
	if labelPath == "" || labelPath != pathPath && labelPath != relPath {
		return "", ""
	}
	return filepath.Base(filepath.FromSlash(pathPart)), formatPathWithLine("", ref.line, ref.endLine)
}
