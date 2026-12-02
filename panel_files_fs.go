// panel_files_fs.go 封装文件树与预览共用的安全路径校验、递归拷贝、防重名生成与带备份原子替换原语。
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"plume/internal/locales"
	"plume/internal/workspace"
)

func isWithinFilesRoots(roots []string, target string) bool {
	if target == "" || len(roots) == 0 {
		return false
	}
	cleanTarget := workspace.Canonical(target)
	for _, r := range roots {
		canonRoot := workspace.Canonical(r)
		if canonRoot != "" && workspace.WithinOrIs(canonRoot, cleanTarget) {
			return true
		}
	}
	return false
}

func sameFilePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func isProtectedFilesRoot(roots []string, target string) bool {
	cleanTarget := workspace.Canonical(target)
	for _, r := range roots {
		if canonRoot := workspace.Canonical(r); sameFilePath(canonRoot, cleanTarget) {
			return true
		}
	}
	return false
}

func isSelfOrDescendantPath(src, dstDir string) bool {
	cSrc := workspace.Canonical(src)
	cDst := workspace.Canonical(dstDir)
	return cSrc != "" && cDst != "" && workspace.WithinOrIs(cSrc, cDst)
}

// isSafeLocalPreviewPath 允许用户只读预览工作区外的本机普通文件，但拦截网络共享（UNC）、软链指向系统伪文件系统与 Windows 设备名。
func isSafeLocalPreviewPath(rawPath string, roots []string) error {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return errors.New(locales.PreviewUnsafePathError())
	}
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return errors.New(locales.PreviewUnsafePathError())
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
		// Windows 设备名对多扩展名（如 CON.txt.bak）及尾点/尾空格同样生效，需取首个 '.' 前主干判断。
		stem := strings.TrimRight(lastSeg, ". ")
		if dot := strings.IndexByte(stem, '.'); dot >= 0 {
			stem = stem[:dot]
		}
		switch strings.ToUpper(strings.TrimSpace(stem)) {
		case "CON", "PRN", "AUX", "NUL",
			"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
			"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
			return errors.New(locales.PreviewUnsafePathError())
		}
		return nil
	}
	if err := checkSlash(p); err != nil {
		return err
	}
	if canon := workspace.Canonical(p); canon != "" {
		if err := checkSlash(canon); err != nil {
			return err
		}
	}
	return nil
}

// uniqueSiblingPath 在 dir 内生成不冲突的副本目标路径（如 foo copy.go、foo copy 2.go）。
func uniqueSiblingPath(dir, origName string) string {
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

// copyPathRecursive 递归复制文件或目录（拒绝复制符号链接与非常规文件以防逃逸）。
func copyPathRecursive(src, dst string) error {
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
			if err := copyPathRecursive(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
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

// transferWithAtomicBackup 将 src 移动或复制到 dst；若 overwrite 且目标存在，先改名备份，失败自动恢复原目标。
func transferWithAtomicBackup(src, dst string, cut, overwrite bool) error {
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
			if cpErr := copyPathRecursive(src, dst); cpErr == nil {
				opErr = os.RemoveAll(src)
			} else {
				opErr = cpErr
			}
		}
	} else {
		opErr = copyPathRecursive(src, dst)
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
