// export_clipboard.go 实现受控剪贴板写入（clipboard.write）及用户授权目录持久化与安全文件导出（files.export）。
package screenhost

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/infra/storage/atomicfile"
	"plume/internal/plugin/runtime/capext"
)

const (
	exportDirsFileName     = "plugin-export-dirs.json"
	maxExportDirsPerPlugin = 32
	maxSaveAsFileBytes     = 64 << 20
)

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
	s.exportMu.Lock()
	defer s.exportMu.Unlock()
	if err := s.loadExportDirsLocked(); err != nil {
		return err
	}
	cur := s.exportDirs[pid]
	if slices.Contains(cur, resolved) {
		return nil
	}
	nextSlice := make([]string, 0, min(len(cur)+1, maxExportDirsPerPlugin))
	if len(cur) >= maxExportDirsPerPlugin {
		nextSlice = append(nextSlice, cur[len(cur)-maxExportDirsPerPlugin+1:]...)
	} else {
		nextSlice = append(nextSlice, cur...)
	}
	nextSlice = append(nextSlice, resolved)

	nextMap := cloneExportDirsMap(s.exportDirs)
	nextMap[pid] = nextSlice

	// 因为写盘可能因权限或磁盘异常失败，所以先对候选快照原子落盘，成功后再提交内存表。
	if err := s.saveExportDirsMap(nextMap); err != nil {
		return err
	}
	s.exportDirs = nextMap
	return nil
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

// ExportFileBytes 将受控报表或文本数据字节（白名单安全扩展名）原子写入桌面或该插件已授权导出目录，严防目录穿越与符号链接覆盖。
func (s *Service) ExportFileBytes(_ context.Context, pluginID, rawDir, filename string, data []byte) (capext.ExportFileResult, error) {
	if s == nil {
		return capext.ExportFileResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "screenhost unavailable")
	}
	if len(data) == 0 {
		return capext.ExportFileResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "export file content is empty")
	}
	safeName, err := sanitizeExportBytesFilename(filename)
	if err != nil {
		return capext.ExportFileResult{}, err
	}
	targetDir, err := s.resolveAuthorizedExportDir(strings.TrimSpace(pluginID), rawDir)
	if err != nil {
		return capext.ExportFileResult{}, err
	}
	dst := filepath.Join(targetDir, safeName)
	if info, lerr := os.Lstat(dst); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
		return capext.ExportFileResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "refusing to overwrite symlink export target")
	}
	if err := atomicfile.WritePrivate(dst, data); err != nil {
		return capext.ExportFileResult{}, err
	}
	return capext.ExportFileResult{Path: dst, Size: int64(len(data))}, nil
}

// SaveAsFile 经原生「另存为」保存对话框将受控媒体、Base64 字节或插件自有目录文件原子落盘。
// 严格按「手势一次性核验 → 安全文件名与白名单后缀 → 数据源/软链/自有根/64 MiB 校验 → 主线程保存框 → 非软链目标原子写盘」顺序执行。
func (s *Service) SaveAsFile(ctx context.Context, pluginID string, req capext.SaveAsFileRequest) (capext.SaveAsFileResult, error) {
	if s == nil {
		return capext.SaveAsFileResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "screenhost unavailable")
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return capext.SaveAsFileResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "pluginId is required")
	}
	// ① 先核验并消费用户手势令牌，避免未授权调用探测文件存在性或弹窗骚扰。
	if !s.verifyGesture(pid, req.GestureToken) {
		return capext.SaveAsFileResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "save_as gesture verification failed")
	}
	// ② 校验安全文件名与扩展名白名单。
	safeName, ext, err := validateSaveAsFilename(req.Filename)
	if err != nil {
		return capext.SaveAsFileResult{}, err
	}
	// ③ 校验数据源三选一与插件自有根/软链/大小边界。
	data, sourcePath, err := s.prepareSaveAsSource(ctx, pid, req)
	if err != nil {
		return capext.SaveAsFileResult{}, err
	}
	// ④ 经主线程同步通道调用原生另存为保存对话框，同时监听 ctx 与 lifeCtx 防卡死。
	extNoDot := strings.TrimPrefix(ext, ".")
	opts := mygo.SaveDialogOptions{
		Title:       strings.TrimSpace(req.Title),
		DefaultPath: safeName,
		Filters: []mygo.FileFilter{
			{Name: strings.ToUpper(extNoDot), Extensions: []string{extNoDot}},
		},
	}
	dst, err := s.runSaveFileDialog(ctx, opts)
	if err != nil {
		return capext.SaveAsFileResult{}, err
	}
	dst = strings.TrimSpace(dst)
	if dst == "" {
		return capext.SaveAsFileResult{Cancelled: true}, nil
	}
	// ⑤ 复核目标非符号链接/目录后通过 atomicfile.WritePrivate 原子落盘（0 B2 违规）。
	dst = filepath.Clean(dst)
	if strings.ContainsRune(dst, 0) {
		return capext.SaveAsFileResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid save_as destination path")
	}
	if info, lerr := os.Lstat(dst); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return capext.SaveAsFileResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "refusing to overwrite symlink export target")
		}
		if info.IsDir() {
			return capext.SaveAsFileResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "export target is a directory")
		}
	}
	if sourcePath != "" {
		// 因为用户操作保存对话框期间源文件可能变化，所以落盘前复检自有根、软链与大小边界后再读入。
		data, err = s.readPluginOwnedSourceFile(pid, sourcePath)
		if err != nil {
			return capext.SaveAsFileResult{}, err
		}
	}
	if err := atomicfile.WritePrivate(dst, data); err != nil {
		return capext.SaveAsFileResult{}, err
	}
	return capext.SaveAsFileResult{Path: dst, Size: int64(len(data))}, nil
}

func (s *Service) prepareSaveAsSource(ctx context.Context, pid string, req capext.SaveAsFileRequest) ([]byte, string, error) {
	mediaRef := strings.TrimSpace(req.MediaRef)
	rawB64 := strings.TrimSpace(req.ContentBase64)
	sourcePath := strings.TrimSpace(req.SourcePath)
	sources := 0
	if mediaRef != "" {
		sources++
	}
	if rawB64 != "" {
		sources++
	}
	if sourcePath != "" {
		sources++
	}
	if sources != 1 {
		return nil, "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "save_as requires exactly one of mediaRef, contentBase64, or sourcePath")
	}
	if mediaRef != "" {
		if !strings.HasPrefix(mediaRef, "media://") {
			return nil, "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "save_as requires media:// mediaRef")
		}
		if s.cfg.ReadMedia == nil {
			return nil, "", pluginapi.NewError(pluginapi.CodeUnsupported, "media store unavailable")
		}
		_, raw, err := s.cfg.ReadMedia(ctx, mediaRef)
		if err != nil {
			return nil, "", err
		}
		if len(raw) == 0 {
			return nil, "", pluginapi.NewError(pluginapi.CodeNotFound, "media asset is empty")
		}
		if len(raw) > maxSaveAsFileBytes {
			return nil, "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "media asset exceeds 64 MiB limit")
		}
		return raw, "", nil
	}
	if rawB64 != "" {
		raw, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil || len(raw) == 0 {
			return nil, "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "save_as requires valid non-empty contentBase64")
		}
		if len(raw) > maxSaveAsFileBytes {
			return nil, "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "contentBase64 exceeds 64 MiB limit")
		}
		return raw, "", nil
	}
	if strings.ContainsRune(req.SourcePath, 0) {
		return nil, "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid sourcePath")
	}
	if _, err := s.validatePluginOwnedSourceFile(pid, sourcePath); err != nil {
		return nil, "", err
	}
	return nil, sourcePath, nil
}

func (s *Service) validatePluginOwnedSourceFile(pid, rawPath string) (string, error) {
	if strings.ContainsRune(rawPath, 0) || !filepath.IsAbs(rawPath) {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "sourcePath must be an absolute path")
	}
	cleanSrc := filepath.Clean(rawPath)
	info, err := os.Lstat(cleanSrc)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", pluginapi.NewError(pluginapi.CodeNotFound, "sourcePath does not exist")
		}
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "failed to stat sourcePath")
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "refusing to export symlink sourcePath")
	}
	if !info.Mode().IsRegular() {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "sourcePath must be a regular file")
	}
	if info.Size() <= 0 {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "sourcePath file is empty")
	}
	if info.Size() > maxSaveAsFileBytes {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "sourcePath file exceeds 64 MiB limit")
	}
	realSrc, err := filepath.EvalSymlinks(cleanSrc)
	if err != nil {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "failed to resolve sourcePath")
	}
	realSrc = filepath.Clean(realSrc)
	roots := s.resolvePluginOwnedRoots(pid)
	for _, root := range roots {
		if realSrc != root && isWithinDir(realSrc, root) {
			return realSrc, nil
		}
	}
	return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "sourcePath is outside plugin-owned directories")
}

func (s *Service) readPluginOwnedSourceFile(pid, rawPath string) ([]byte, error) {
	realSrc, err := s.validatePluginOwnedSourceFile(pid, rawPath)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(realSrc)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sourcePath must be a regular file")
	}
	if fi.Size() <= 0 || fi.Size() > maxSaveAsFileBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sourcePath file size out of allowed range")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxSaveAsFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || len(raw) > maxSaveAsFileBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sourcePath file size out of allowed range")
	}
	return raw, nil
}

func (s *Service) resolvePluginOwnedRoots(pid string) []string {
	if pid == "" || pid == "." || pid == ".." || strings.ContainsAny(pid, `/\`) {
		return nil
	}
	var candidates []string
	if s.cfg.ResolvePluginOwnedRoots != nil {
		candidates = s.cfg.ResolvePluginOwnedRoots(pid)
	} else if strings.TrimSpace(s.cfg.DataDir) != "" {
		candidates = []string{filepath.Join(s.cfg.DataDir, "plugin-data", pid)}
	}
	roots := make([]string, 0, len(candidates))
	for _, raw := range candidates {
		dir := strings.TrimSpace(raw)
		if dir == "" {
			continue
		}
		if realRoot, err := resolveSafeDir(dir); err == nil {
			roots = append(roots, realRoot)
		}
	}
	return roots
}

func validateSaveAsFilename(raw string) (string, string, error) {
	if !utf8.ValidString(raw) {
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid save_as filename")
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "save_as filename contains control character")
		}
	}
	name := strings.TrimSpace(raw)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\:<>|?*"`) || filepath.Base(name) != name {
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid save_as filename")
	}
	if strings.Trim(name, ". ") == "" {
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid save_as filename")
	}
	rawExt := filepath.Ext(name)
	stem := strings.TrimSpace(strings.TrimSuffix(name, rawExt))
	if stem == "" || strings.Trim(stem, ".") == "" {
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid save_as filename")
	}
	ext := strings.ToLower(rawExt)
	switch ext {
	case ".json", ".md", ".csv", ".tsv", ".txt", ".png", ".jpg", ".jpeg", ".webp":
		return name, ext, nil
	default:
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "unsupported save_as file extension")
	}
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

	allowed, err := s.allowedExportDirs(pluginID)
	if err != nil {
		return "", err
	}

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

func (s *Service) allowedExportDirs(pluginID string) ([]string, error) {
	s.exportMu.Lock()
	defer s.exportMu.Unlock()
	if err := s.loadExportDirsLocked(); err != nil {
		return nil, err
	}
	return slices.Clone(s.exportDirs[pluginID]), nil
}

func (s *Service) loadExportDirsLocked() error {
	if s.exportLoaded {
		return nil
	}
	if strings.TrimSpace(s.cfg.DataDir) == "" {
		s.exportLoaded = true
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(s.cfg.DataDir, exportDirsFileName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.exportLoaded = true
			return nil
		}
		// 因为真实读盘错误不能当作空表处理，所以不置 exportLoaded 且不覆盖已有授权。
		return err
	}
	var loaded map[string][]string
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return err
	}
	if loaded == nil {
		loaded = make(map[string][]string)
	}
	s.exportDirs = loaded
	s.exportLoaded = true
	return nil
}

func (s *Service) saveExportDirsMap(dirs map[string][]string) error {
	if strings.TrimSpace(s.cfg.DataDir) == "" {
		return nil
	}
	if err := os.MkdirAll(s.cfg.DataDir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(dirs, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WritePrivate(filepath.Join(s.cfg.DataDir, exportDirsFileName), raw)
}

func cloneExportDirsMap(src map[string][]string) map[string][]string {
	dst := make(map[string][]string, len(src)+1)
	for k, v := range src {
		dst[k] = slices.Clone(v)
	}
	return dst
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

func sanitizeExportBytesFilename(raw string) (string, error) {
	base := strings.TrimSpace(filepath.Base(strings.TrimSpace(raw)))
	if base == "" || base == "." || base == ".." {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "export filename is required")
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
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid export filename")
	}
	switch strings.ToLower(filepath.Ext(clean)) {
	case ".csv", ".tsv", ".json", ".txt", ".md":
		return clean, nil
	default:
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "unsupported export file extension")
	}
}
