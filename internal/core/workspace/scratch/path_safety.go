// path_safety.go 提供会话 ID 跨平台合法性校验、相对路径清洗、符号链接防护与安全子节点移除辅助函数。
package scratch

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"plume/internal/core/workspace"
)

func validateSessionID(sessionID string) error {
	if sessionID == "" || sessionID == "." || sessionID == ".." {
		return ErrInvalidSessionID
	}
	// 拦截 Windows 尾随点/空格静默裁剪导致的目录碰撞。
	if last := sessionID[len(sessionID)-1]; last == '.' || last == ' ' {
		return ErrInvalidSessionID
	}
	for _, r := range sessionID {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\\:<>|?*`, r) || r == '"' {
			return ErrInvalidSessionID
		}
	}
	if filepath.Base(sessionID) != sessionID || isWindowsReservedName(sessionID) {
		return ErrInvalidSessionID
	}
	return nil
}

func isWindowsReservedName(name string) bool {
	base := name
	if dot := strings.IndexByte(base, '.'); dot >= 0 {
		base = base[:dot]
	}
	switch strings.ToUpper(base) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	default:
		return false
	}
}

func isAllowedSubdir(sub string) bool {
	switch sub {
	case SubdirSpill, SubdirToolOutput, SubdirPlans, SubdirMCPImages:
		return true
	default:
		return false
	}
}

func sanitizeRelativePath(rel string) (string, error) {
	if strings.TrimSpace(rel) == "" || strings.ContainsRune(rel, '\x00') {
		return "", ErrInvalidPath
	}
	if filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" {
		return "", ErrPathEscape
	}
	if len(rel) >= 2 && isASCIIAlpha(rel[0]) && rel[1] == ':' {
		return "", ErrPathEscape
	}
	if strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) {
		return "", ErrPathEscape
	}
	return strings.ReplaceAll(rel, `\`, "/"), nil
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func ensureRootDir(root string) error {
	if info, err := os.Lstat(root); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return ErrPathEscape
		}
		if !info.IsDir() {
			return ErrInvalidPath
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.MkdirAll(root, 0o700)
}

func ensureNotEscapingSymlink(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return ErrPathEscape
	}
	return nil
}

func removeSafeChild(root, child string) error {
	if err := ensureNotEscapingSymlink(root); err != nil {
		return err
	}
	info, err := os.Lstat(child)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return os.Remove(child)
	}
	if !workspace.WithinOrIs(root, child) || samePathCaseAware(workspace.Canonical(root), workspace.Canonical(child)) {
		return ErrPathEscape
	}
	return os.RemoveAll(child)
}

func joinRaw(base, rel string) string {
	sep := string(filepath.Separator)
	trimmed := strings.TrimRight(base, `/\`)
	return trimmed + sep + strings.TrimLeft(rel, `/\`)
}

func samePathCaseAware(a, b string) bool {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
