// fileops.go 封装工作区文件树、本地网页与预览共用的安全路径校验、符号链接规范化与根目录 Containment、递归拷贝及带备份原子替换原语。
package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"plume/internal/infra/locales"
	"plume/internal/infra/storage/atomicfile"
)

// IsWithinRoots 判断目标路径经规范化后是否落在任一允许的工作区根目录内。
func IsWithinRoots(roots []string, target string) bool {
	if target == "" || len(roots) == 0 {
		return false
	}
	cleanTarget := Canonical(target)
	for _, r := range roots {
		canonRoot := Canonical(r)
		if canonRoot != "" && WithinOrIs(canonRoot, cleanTarget) {
			return true
		}
	}
	return false
}

// CanonicalizePath 裁剪首尾空白并规范化路径中的符号链接（含尚未创建的多级子目录，沿最近已存在父目录展开）。
// 空白输入或规范化后为 "." 时返回空串；与 Canonical 的区别在于：本函数不展开断裂软链目标，也不对 ".." 做前驱软链回溯，
// 专供配置根目录、数据目录与已规范本地路径的对称比对（如消除 macOS /var -> /private/var 别名差异）。
func CanonicalizePath(p string) string {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return ""
	}
	if real, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(real)
	}
	var tail []string
	cur := clean
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				real = filepath.Join(real, tail[i])
			}
			return filepath.Clean(real)
		}
	}
}

// IsPathWithinAny 判断目标路径经 CanonicalizePath 规范化后是否等于任一允许根目录或位于其目录边界内。
// target 或某项 root 规范化为空（空白或 "."）时返回 false 或跳过该根；通过 filepath.Rel 按整段目录边界比较，
// 拦截同前缀兄弟目录（如 /a/bc 相对 /a/b）、".." 穿越以及经符号链接逃逸越界。
func IsPathWithinAny(target string, roots []string) bool {
	canonTarget := CanonicalizePath(target)
	if canonTarget == "" {
		return false
	}
	for _, r := range roots {
		canonRoot := CanonicalizePath(r)
		if canonRoot == "" {
			continue
		}
		rel, err := filepath.Rel(canonRoot, canonTarget)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// SameFilePath 按当前平台大小写敏感习惯判断两个路径字符串是否指向同一路径。
func SameFilePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// IsProtectedRoot 判断目标路径是否为受保护的工作区根目录本身（禁止直接删除或移动）。
func IsProtectedRoot(roots []string, target string) bool {
	cleanTarget := Canonical(target)
	for _, r := range roots {
		if canonRoot := Canonical(r); SameFilePath(canonRoot, cleanTarget) {
			return true
		}
	}
	return false
}

// IsSelfOrDescendant 判断 dstDir 是否为 src 自身或其子目录（防止自包含递归拷贝/移动）。
func IsSelfOrDescendant(src, dstDir string) bool {
	cSrc := Canonical(src)
	cDst := Canonical(dstDir)
	return cSrc != "" && cDst != "" && WithinOrIs(cSrc, cDst)
}

// IsSafeLocalPreviewPath 允许只读预览本机普通文件及位于工作区同 UNC 共享（同 server/share）内的文件，
// 拦截跨共享/无匹配工作区根的 UNC 网络共享、系统伪文件系统与 Windows 设备名。
func IsSafeLocalPreviewPath(rawPath string, roots []string) error {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return errors.New(locales.PreviewUnsafePathError())
	}
	if isUNCLikePath(p) {
		return checkUNCPreviewPath(p, roots)
	}
	checkSlash := func(cand string) error {
		slash := filepath.ToSlash(filepath.Clean(strings.ReplaceAll(cand, `\`, "/")))
		lower := strings.ToLower(slash)
		if lower == "/dev" || strings.HasPrefix(lower, "/dev/") || strings.HasPrefix(lower, "/proc/") || strings.HasPrefix(lower, "/sys/") {
			return errors.New(locales.PreviewUnsafePathError())
		}
		lastSeg := slash
		if idx := strings.LastIndexByte(slash, '/'); idx >= 0 {
			lastSeg = slash[idx+1:]
		}
		if IsWindowsReservedDeviceName(lastSeg) {
			return errors.New(locales.PreviewUnsafePathError())
		}
		return nil
	}
	if err := checkSlash(p); err != nil {
		return err
	}
	if canon := Canonical(p); canon != "" {
		if isUNCLikePath(canon) {
			return checkUNCPreviewPath(canon, roots)
		}
		if err := checkSlash(canon); err != nil {
			return err
		}
	}
	return nil
}

func isUNCLikePath(p string) bool {
	return strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//")
}

func checkUNCPreviewPath(rawPath string, roots []string) error {
	server, share, relSegs, ok := ParseUNCSharePath(rawPath)
	if !ok {
		return errors.New(locales.PreviewUnsafePathError())
	}
	for _, seg := range relSegs {
		if IsWindowsReservedDeviceName(seg) {
			return errors.New(locales.PreviewUnsafePathError())
		}
	}
	for _, r := range roots {
		rServer, rShare, _, rOK := ParseUNCSharePath(r)
		if rOK && strings.EqualFold(server, rServer) && strings.EqualFold(share, rShare) {
			return nil
		}
	}
	return errors.New(locales.PreviewUnsafePathError())
}

// ParseUNCSharePath 解析 Windows UNC 共享路径并返回 server、share 与清理后的共享内相对路径段 cleanSegs。
//
// 支持 \\server\share\...、//server/share/...、\\?\UNC\server\share\... 与 \\.\UNC\server\share\...（前缀大小写无关）；
// 拒绝空串、包含 NUL 字节、非 UNC 的 Windows 设备命名空间（\\.\、\\?\）、缺失或非法 server/share（如 "."、".."、"?"），
// 以及通过 ".." 越出共享根目录的路径；共享内的 "." 与空段会被剔除，合法的共享内 ".." 会折叠回退。
func ParseUNCSharePath(raw string) (server, share string, cleanSegs []string, ok bool) {
	p := strings.TrimSpace(raw)
	if p == "" || strings.ContainsRune(p, '\x00') {
		return "", "", nil, false
	}
	low := strings.ToLower(p)
	if strings.HasPrefix(low, `\\?\unc\`) || strings.HasPrefix(low, `\\.\unc\`) {
		p = `\\` + p[8:]
	} else if strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\.\`) {
		return "", "", nil, false
	}
	if !isUNCLikePath(p) {
		return "", "", nil, false
	}
	rest := strings.ReplaceAll(p[2:], `\`, "/")
	if rest == "" || strings.HasPrefix(rest, "/") {
		return "", "", nil, false
	}
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return "", "", nil, false
	}
	server, share = parts[0], parts[1]
	if server == "" || share == "" || server == "." || server == ".." || server == "?" || share == "." || share == ".." {
		return "", "", nil, false
	}
	for _, seg := range parts[2:] {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if len(cleanSegs) == 0 {
				return "", "", nil, false
			}
			cleanSegs = cleanSegs[:len(cleanSegs)-1]
			continue
		}
		cleanSegs = append(cleanSegs, seg)
	}
	return server, share, cleanSegs, true
}

// IsWindowsReservedDeviceName 判断单个路径段是否为 Windows 保留设备名（CON、PRN、AUX、NUL、COM1–COM9、LPT1–LPT9）。
//
// 匹配大小写无关，先去除末尾所有 '.' 与空格并取首个 '.' 之前的主干，再裁剪首尾空白后判定，
// 以覆盖多扩展名（如 CON.txt.bak）与带尾点/尾空格（如 "LPT9 ."）的绕过写法。
func IsWindowsReservedDeviceName(seg string) bool {
	stem := strings.TrimRight(seg, ". ")
	if dot := strings.IndexByte(stem, '.'); dot >= 0 {
		stem = stem[:dot]
	}
	switch strings.ToUpper(strings.TrimSpace(stem)) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	}
	return false
}

// UniqueSiblingPath 在 dir 内生成不冲突的副本目标路径（如 foo copy.go、foo copy 2.go）。
func UniqueSiblingPath(dir, origName string) string {
	ext := filepath.Ext(origName)
	stem := strings.TrimSuffix(origName, ext)
	if stem == "" {
		stem = origName
		ext = ""
	}
	for n := 1; n < 1000; n++ {
		var cand string
		if n == 1 {
			cand = stem + " copy" + ext
		} else {
			cand = fmt.Sprintf("%s copy %d%s", stem, n, ext)
		}
		full := filepath.Join(dir, cand)
		if _, err := os.Lstat(full); errors.Is(err, os.ErrNotExist) {
			return full
		}
	}
	return filepath.Join(dir, stem+" copy"+ext)
}

// CopyPathRecursive 递归复制文件或目录（拒绝复制符号链接与非常规文件以防逃逸）。
func CopyPathRecursive(src, dst string) error {
	return CopyPathRecursiveContext(context.Background(), src, dst)
}

// TransferWithAtomicBackup 将 src 移动或复制到 dst；若 overwrite 且目标存在，先改名备份，失败自动恢复原目标。
func TransferWithAtomicBackup(src, dst string, cut, overwrite bool) error {
	return TransferWithAtomicBackupContext(context.Background(), src, dst, cut, overwrite)
}

// CopyPathRecursiveContext 递归复制文件或目录并支持 context 取消（拒绝符号链接与非常规文件）。
func CopyPathRecursiveContext(ctx context.Context, src, dst string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("refusing to copy symlink")
	}
	if info.IsDir() {
		return copyDirRecursiveContext(ctx, src, dst, info.Mode().Perm())
	}
	if !info.Mode().IsRegular() {
		return errors.New("refusing to copy non-regular file")
	}
	return copyRegularFileContext(ctx, src, dst, info.Mode().Perm())
}

func copyDirRecursiveContext(ctx context.Context, src, dst string, perm os.FileMode) error {
	_, existedErr := os.Lstat(dst)
	existed := existedErr == nil
	if err := os.MkdirAll(dst, perm); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		if !existed {
			_ = os.RemoveAll(dst) // 创建失败或取消后尽力清理半成品目录
		}
		return err
	}
	for _, e := range entries {
		if err := CopyPathRecursiveContext(ctx, filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
			if !existed {
				_ = os.RemoveAll(dst) // 递归拷贝中途出错或取消时回滚新建目录
			}
			return err
		}
	}
	return nil
}

func copyRegularFileContext(ctx context.Context, src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }() // 只读源文件关闭错误无影响
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	buf := make([]byte, 64*1024)
	for {
		if err := ctx.Err(); err != nil {
			_ = out.Close()
			_ = os.Remove(dst) // 取消时清理半写文件，避免残留损坏副本
			return err
		}
		n, rerr := in.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				_ = out.Close()
				_ = os.Remove(dst)
				return werr
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			_ = out.Close()
			_ = os.Remove(dst)
			return rerr
		}
	}
	return out.Close()
}

// RemovePathRecursiveContext 递归删除文件或目录，每层目录项检查 context 取消状态以便大目录删除可及时中止。
func RemovePathRecursiveContext(ctx context.Context, target string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Lstat(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return os.Remove(target)
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return os.RemoveAll(target)
	}
	for _, e := range entries {
		if err := RemovePathRecursiveContext(ctx, filepath.Join(target, e.Name())); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Remove(target)
}

// TransferWithAtomicBackupContext 将 src 移动或复制到 dst（支持 ctx 取消）；若 overwrite 且目标存在，先改名备份，失败或取消自动恢复原目标。
func TransferWithAtomicBackupContext(ctx context.Context, src, dst string, cut, overwrite bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if filepath.Clean(src) == filepath.Clean(dst) {
		return nil
	}
	var backupPath string
	if _, err := os.Lstat(dst); err == nil {
		if !overwrite {
			return os.ErrExist
		}
		backupPath = nextAtomicBackupPath(dst)
		if err := atomicfile.RenameWithRetry(dst, backupPath); err != nil {
			return err
		}
	}
	restore := func(cause error) error {
		if backupPath == "" {
			return cause
		}
		_ = os.RemoveAll(dst)
		if rbErr := atomicfile.RenameWithRetry(backupPath, dst); rbErr != nil {
			return fmt.Errorf("%w (rollback %s failed: %v)", cause, backupPath, rbErr)
		}
		return cause
	}
	var opErr error
	if cut {
		opErr = atomicfile.RenameWithRetry(src, dst)
		if opErr != nil {
			if cpErr := CopyPathRecursiveContext(ctx, src, dst); cpErr == nil {
				opErr = RemovePathRecursiveContext(ctx, src)
			} else {
				opErr = cpErr
			}
		}
	} else {
		opErr = CopyPathRecursiveContext(ctx, src, dst)
	}
	if opErr != nil {
		return restore(opErr)
	}
	if backupPath != "" {
		_ = os.RemoveAll(backupPath) // 替换已提交，备份清理失败不影响新目标完整性
	}
	return nil
}

func nextAtomicBackupPath(dst string) string {
	backupPath := fmt.Sprintf("%s.plume-bak-%d", dst, os.Getpid())
	for i := 1; ; i++ {
		if _, statErr := os.Lstat(backupPath); errors.Is(statErr, os.ErrNotExist) {
			return backupPath
		}
		backupPath = fmt.Sprintf("%s.plume-bak-%d-%d", dst, os.Getpid(), i)
	}
}

func createEmptyWorkspaceFile(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	return f.Close()
}
