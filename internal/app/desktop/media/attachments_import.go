// attachments_import.go 负责工作区外普通文件附件的安全边界校验与内容寻址导入，统一落盘进 <DataDir>/media/blobs/。
package media

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
)

const (
	// MaxImportedFileAttachmentBytes 是工作区外普通文件同步导入托管媒体库的单文件字节上限（10 MiB）。
	MaxImportedFileAttachmentBytes = MaxImageAttachmentBytes
)

var errImportedFileTooLarge = errors.New("attachment exceeds 10 MiB import limit")

func (a *view) workspaceRootsForAttachments() []string {
	seen := map[string]struct{}{}
	var roots []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		if _, dup := seen[clean]; dup {
			return
		}
		seen[clean] = struct{}{}
		roots = append(roots, clean)
	}
	add(a.app.CurrentSessionCWD())
	if proj := a.app.ProjectForSession(a.app.CurrentID); proj != nil {
		add(proj.Path)
		for _, extra := range proj.ExtraFolders() {
			add(extra)
		}
	}
	return roots
}

func isPathWithinAnyRoot(target string, roots []string) bool {
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	realTarget, err := filepath.EvalSymlinks(absTarget)
	if err != nil || realTarget == "" {
		return false
	}
	realTarget = filepath.Clean(realTarget)
	for _, root := range roots {
		absRoot, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(absRoot); err == nil && resolved != "" {
			absRoot = resolved
		}
		rel, err := filepath.Rel(filepath.Clean(absRoot), realTarget)
		if err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))) {
			return true
		}
	}
	return false
}

// isOutsideWorkspaceForAttachment 判断给定路径是否位于当前会话工作区及附加目录之外；
// 未配置工作区根时返回 (false, false)，保持零工作区上下文的原路径语义。
func (a *view) isOutsideWorkspaceForAttachment(cleanPath string) (outside, hasWorkspace bool) {
	roots := a.workspaceRootsForAttachments()
	if len(roots) == 0 {
		return false, false
	}
	return !isPathWithinAnyRoot(cleanPath, roots), true
}

// checkOutsideWorkspaceAttachmentSafety 拦截工作区外符号链接逃逸、系统设备文件与敏感凭据路径。
func (a *view) checkOutsideWorkspaceAttachmentSafety(cleanPath string, isSymlink bool) error {
	if isSymlink {
		return errors.New("symlink attachment outside workspace is not allowed")
	}
	dataDir := ""
	if a != nil {
		dataDir = a.app.DataDir
	}
	if !isSafeLocalImagePreviewPath(cleanPath, nil, dataDir) {
		return errors.New("unsafe file path outside workspace is not allowed")
	}
	resolved, err := filepath.EvalSymlinks(cleanPath)
	if err != nil {
		return err
	}
	if !isSafeLocalImagePreviewPath(resolved, nil, dataDir) {
		return errors.New("unsafe resolved file path outside workspace is not allowed")
	}
	return nil
}

func safeImportedFileExt(name string) string {
	ext := strings.ToLower(strings.TrimSpace(filepath.Ext(name)))
	if len(ext) < 2 || len(ext) > 16 || ext[0] != '.' {
		return ".bin"
	}
	for i := 1; i < len(ext); i++ {
		c := ext[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return ".bin"
		}
	}
	return ext
}

// importFileToManagedMedia 将受控体积内的工作区外常规文件按内容哈希原子落盘进 <DataDir>/media/blobs/，
// 返回落盘绝对路径与单段对象 ID。
func (a *view) importFileToManagedMedia(cleanPath, name string) (dstPath, objectID string, err error) {
	linfo, err := os.Lstat(cleanPath)
	if err != nil {
		return "", "", err
	}
	if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
		return "", "", os.ErrPermission
	}
	if linfo.Size() > MaxImportedFileAttachmentBytes {
		return "", "", errImportedFileTooLarge
	}
	f, err := os.Open(cleanPath)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = f.Close() }() // 只读导入句柄关闭错误无害。
	finfo, err := f.Stat()
	if err != nil {
		return "", "", err
	}
	if !finfo.Mode().IsRegular() {
		return "", "", os.ErrPermission
	}
	if finfo.Size() > MaxImportedFileAttachmentBytes {
		return "", "", errImportedFileTooLarge
	}
	raw, err := io.ReadAll(io.LimitReader(f, MaxImportedFileAttachmentBytes+1))
	if err != nil {
		return "", "", err
	}
	if int64(len(raw)) > MaxImportedFileAttachmentBytes {
		return "", "", errImportedFileTooLarge
	}

	objectID, dst, err := llm.WriteMediaBlobAtomic(a.mediaDir(), safeImportedFileExt(name), raw)
	if err != nil {
		return "", "", err
	}
	return dst, objectID, nil
}

func (a *view) maybeImportOutsideWorkspaceFile(att pane.PendingAttachment, cleanPath string, info os.FileInfo, outsideWorkspace bool) (pane.PendingAttachment, error) {
	if !outsideWorkspace || att.IsImage || att.IsFolder || a.app.DataDir == "" {
		return att, nil
	}
	if info == nil || !info.Mode().IsRegular() {
		return att, nil
	}
	if info.Size() > MaxImportedFileAttachmentBytes {
		// 超过导入上限的普通文件降级为仅路径 bodiless，避免大文件拷贝与 OOM。
		att.MediaPath = ""
		return att, nil
	}
	dstPath, objectID, err := a.importFileToManagedMedia(cleanPath, att.Name)
	if errors.Is(err, errImportedFileTooLarge) {
		att.MediaPath = ""
		return att, nil
	}
	if err != nil {
		return pane.PendingAttachment{}, err
	}
	att.SourcePath = dstPath
	att.MediaPath = objectID
	return att, nil
}
