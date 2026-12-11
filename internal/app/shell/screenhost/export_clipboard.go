// export_clipboard.go 实现受控剪贴板写入（clipboard.write）及用户授权目录持久化与安全文件导出（files.export）。
package screenhost

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/infra/storage/atomicfile"
	"plume/internal/plugin/runtime/capext"
)

const (
	exportDirsFileName     = "plugin-export-dirs.json"
	maxExportDirsPerPlugin = 32
)

func (s *Service) lockExport()   { s.exportSem <- struct{}{} }
func (s *Service) unlockExport() { <-s.exportSem }

// WriteClipboardText 将纯文本写入系统剪贴板。
func (s *Service) WriteClipboardText(_ context.Context, text string) error {
	if s == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "screenhost unavailable")
	}
	if s.cfg.WriteClipboardText != nil {
		s.cfg.WriteClipboardText(text)
		return nil
	}
	mygo.Clipboard.WriteText(text)
	return nil
}

// WriteClipboardImage 读取 media:// 指向的图片字节并写入系统剪贴板。
func (s *Service) WriteClipboardImage(ctx context.Context, mediaRef string) error {
	if s == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "screenhost unavailable")
	}
	if s.cfg.ReadMedia == nil {
		return pluginapi.NewError(pluginapi.CodeUnsupported, "media store unavailable")
	}
	_, raw, err := s.cfg.ReadMedia(ctx, mediaRef)
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		return pluginapi.NewError(pluginapi.CodeNotFound, "media asset is empty")
	}
	if s.cfg.WriteClipboardImage != nil {
		return s.cfg.WriteClipboardImage(raw)
	}
	return mygo.Clipboard.WriteImage(raw)
}

// AllowExportDir 记录用户通过原生目录选择器为指定插件授权的导出目录并持久化到 <DataDir>/plugin-export-dirs.json。
func (s *Service) AllowExportDir(pluginID, rawDir string) error {
	if s == nil {
		return nil
	}
	pid := strings.TrimSpace(pluginID)
	dir := expandHomeDir(rawDir)
	if pid == "" || dir == "" {
		return nil
	}
	resolved, err := resolveSafeDir(dir)
	if err != nil {
		return err
	}
	s.lockExport()
	defer s.unlockExport()
	s.loadExportDirsLocked()
	cur := s.exportDirs[pid]
	if slices.Contains(cur, resolved) {
		return nil
	}
	if len(cur) >= maxExportDirsPerPlugin {
		cur = append(cur[1:], resolved)
	} else {
		cur = append(cur, resolved)
	}
	s.exportDirs[pid] = cur
	return s.saveExportDirsLocked()
}

// ExportMediaFile 将 media:// 资产写入桌面目录或该插件已获用户授权的导出目录，严防目录穿越与符号链接越界。
func (s *Service) ExportMediaFile(ctx context.Context, pluginID, mediaRef, rawDir, filename string) (capext.ExportFileResult, error) {
	if s == nil {
		return capext.ExportFileResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "screenhost unavailable")
	}
	if s.cfg.ReadMedia == nil {
		return capext.ExportFileResult{}, pluginapi.NewError(pluginapi.CodeUnsupported, "media store unavailable")
	}
	pid := strings.TrimSpace(pluginID)
	targetDir, err := s.resolveAuthorizedExportDir(pid, rawDir)
	if err != nil {
		return capext.ExportFileResult{}, err
	}
	_, raw, err := s.cfg.ReadMedia(ctx, mediaRef)
	if err != nil {
		return capext.ExportFileResult{}, err
	}
	if len(raw) == 0 {
		return capext.ExportFileResult{}, pluginapi.NewError(pluginapi.CodeNotFound, "media asset is empty")
	}

	safeName := sanitizeExportFilename(filename)
	dst := filepath.Join(targetDir, safeName)
	if info, lerr := os.Lstat(dst); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
		return capext.ExportFileResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "refusing to overwrite symlink export target")
	}
	if err := atomicfile.WritePrivate(dst, raw); err != nil {
		return capext.ExportFileResult{}, err
	}
	return capext.ExportFileResult{Path: dst, Size: int64(len(raw))}, nil
}

func (s *Service) resolveAuthorizedExportDir(pluginID, rawDir string) (string, error) {
	desktop := DefaultDesktopDir()
	expanded := expandHomeDir(rawDir)
	if expanded == "" {
		if err := os.MkdirAll(desktop, 0o755); err != nil {
			return "", err
		}
		return resolveSafeDir(desktop)
	}
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid export directory path")
	}
	// 先校验目录存在性；若目录尚不存在则允许在其已授权的父目录下自动创建。
	cand, err := resolveDirOrAncestor(abs)
	if err != nil {
		return "", err
	}
	desktopReal, _ := resolveSafeDir(desktop)
	if desktopReal != "" && isWithinDir(cand, desktopReal) {
		if err := os.MkdirAll(abs, 0o755); err != nil {
			return "", err
		}
		return resolveSafeDir(abs)
	}

	s.lockExport()
	s.loadExportDirsLocked()
	allowed := slices.Clone(s.exportDirs[pluginID])
	s.unlockExport()

	for _, root := range allowed {
		if isWithinDir(cand, root) {
			if err := os.MkdirAll(abs, 0o755); err != nil {
				return "", err
			}
			return resolveSafeDir(abs)
		}
	}
	return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "export directory is not authorized; pick directory via host dialog first")
}

func (s *Service) loadExportDirsLocked() {
	if s.exportLoaded {
		return
	}
	s.exportLoaded = true
	if strings.TrimSpace(s.cfg.DataDir) == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(s.cfg.DataDir, exportDirsFileName))
	if err != nil || len(raw) == 0 {
		return
	}
	var loaded map[string][]string
	if json.Unmarshal(raw, &loaded) == nil && loaded != nil {
		s.exportDirs = loaded
	}
}

func (s *Service) saveExportDirsLocked() error {
	if strings.TrimSpace(s.cfg.DataDir) == "" {
		return nil
	}
	if err := os.MkdirAll(s.cfg.DataDir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s.exportDirs, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WritePrivate(filepath.Join(s.cfg.DataDir, exportDirsFileName), raw)
}

// DefaultDesktopDir 返回系统桌面路径（不存在时回退用户主目录或临时目录）。
func DefaultDesktopDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		desktop := filepath.Join(home, "Desktop")
		if info, statErr := os.Stat(desktop); statErr == nil && info.IsDir() {
			return desktop
		}
		return home
	}
	return os.TempDir()
}

func expandHomeDir(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || !strings.HasPrefix(trimmed, "~") {
		return trimmed
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return trimmed
	}
	rest := strings.TrimLeft(strings.TrimPrefix(trimmed, "~"), `/\`)
	if rest == "" {
		return home
	}
	return filepath.Join(home, rest)
}

func resolveSafeDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid directory path")
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(real)
	if err != nil || !info.IsDir() {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "export target is not a directory")
	}
	return filepath.Clean(real), nil
}

func resolveDirOrAncestor(abs string) (string, error) {
	if real, err := resolveSafeDir(abs); err == nil {
		return real, nil
	}
	// 目录不存在时向上寻找最近已存在的祖先目录，禁止经过符号链接穿越。
	cur := filepath.Clean(abs)
	var suffix []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "export directory has no existing ancestor")
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
		if real, err := resolveSafeDir(cur); err == nil {
			slices.Reverse(suffix)
			return filepath.Join(append([]string{real}, suffix...)...), nil
		}
	}
}

func isWithinDir(target, root string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func sanitizeExportFilename(raw string) string {
	base := strings.TrimSpace(filepath.Base(strings.TrimSpace(raw)))
	if base == "" || base == "." || base == ".." {
		return fmt.Sprintf("Plume-Capture-%s.png", time.Now().Format("20060102-150405"))
	}
	var b strings.Builder
	for _, r := range base {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\:<>|?*"`, r) {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.Trim(b.String(), ". ")
	if clean == "" {
		clean = fmt.Sprintf("Plume-Capture-%s", time.Now().Format("20060102-150405"))
	}
	ext := strings.ToLower(filepath.Ext(clean))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp":
		return clean
	default:
		return clean + ".png"
	}
}
