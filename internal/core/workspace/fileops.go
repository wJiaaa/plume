// fileops.go 封装工作区文件树与预览共用的安全路径校验、递归拷贝、防重名生成与带备份原子替换原语。
package workspace

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"plume/internal/infra/locales"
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
		if isWindowsReservedDeviceName(lastSeg) {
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
	server, share, relSegs, ok := parseUNCSharePath(rawPath)
	if !ok {
		return errors.New(locales.PreviewUnsafePathError())
	}
	for _, seg := range relSegs {
		if isWindowsReservedDeviceName(seg) {
			return errors.New(locales.PreviewUnsafePathError())
		}
	}
	for _, r := range roots {
		rServer, rShare, _, rOK := parseUNCSharePath(r)
		if rOK && strings.EqualFold(server, rServer) && strings.EqualFold(share, rShare) {
			return nil
		}
	}
	return errors.New(locales.PreviewUnsafePathError())
}

// parseUNCSharePath 解析 \\server\share\...、//server/share/... 与 \\?\UNC\server\share\...；
// 拒绝 Windows 设备命名空间（\\.\、\\?\ 非 UNC）及通过 ".." 越出共享根的路径。
func parseUNCSharePath(raw string) (server, share string, cleanSegs []string, ok bool) {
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

func isWindowsReservedDeviceName(seg string) bool {
	// Windows 设备名对多扩展名（如 CON.txt.bak）及尾点/尾空格同样生效，需取首个 '.' 前主干判断。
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
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("refusing to copy symlink")
	}
	if info.IsDir() {
		_, existedErr := os.Lstat(dst)
		existed := existedErr == nil
		if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			if !existed {
				_ = os.RemoveAll(dst)
			}
			return err
		}
		for _, e := range entries {
			if err := CopyPathRecursive(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				if !existed {
					_ = os.RemoveAll(dst)
				}
				return err
			}
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return errors.New("refusing to copy non-regular file")
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

// TransferWithAtomicBackup 将 src 移动或复制到 dst；若 overwrite 且目标存在，先改名备份，失败自动恢复原目标。
func TransferWithAtomicBackup(src, dst string, cut, overwrite bool) error {
	if filepath.Clean(src) == filepath.Clean(dst) {
		return nil
	}
	var backupPath string
	if _, err := os.Lstat(dst); err == nil {
		if !overwrite {
			return os.ErrExist
		}
		backupPath = fmt.Sprintf("%s.plume-bak-%d", dst, os.Getpid())
		for i := 1; ; i++ {
			if _, statErr := os.Lstat(backupPath); errors.Is(statErr, os.ErrNotExist) {
				break
			}
			backupPath = fmt.Sprintf("%s.plume-bak-%d-%d", dst, os.Getpid(), i)
		}
		if err := os.Rename(dst, backupPath); err != nil {
			return err
		}
	}
	restore := func() {
		if backupPath != "" {
			_ = os.RemoveAll(dst)
			_ = os.Rename(backupPath, dst)
		}
	}
	var opErr error
	if cut {
		opErr = os.Rename(src, dst)
		if opErr != nil {
			if cpErr := CopyPathRecursive(src, dst); cpErr == nil {
				opErr = os.RemoveAll(src)
			} else {
				opErr = cpErr
			}
		}
	} else {
		opErr = CopyPathRecursive(src, dst)
	}
	if opErr != nil {
		restore()
		return opErr
	}
	if backupPath != "" {
		_ = os.RemoveAll(backupPath)
	}
	return nil
}
