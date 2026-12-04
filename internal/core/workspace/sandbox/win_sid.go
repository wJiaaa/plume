// win_sid.go 提供 Windows 受限令牌沙箱使用的确定性能力 SID 字符串、私有临时目录推导与通用辅助（跨平台可测）。
package sandbox

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func normalizeWinPathKey(p string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(p), `\`, "/"))
}

// WindowsCapabilitySID 为指定工作区或私有临时目录推导确定性的 S-1-4-* 受限能力 SID 字符串。
// domain 为 "temp" 时附加 "-1" 与工作区能力 SID 严格隔离。
func WindowsCapabilitySID(workspaceRoot, domain string) string {
	norm := normalizeWinPathKey(workspaceRoot)
	payload := norm
	if domain != "" {
		payload = domain + "\x00" + norm
	}
	sum := sha256.Sum256([]byte(payload))
	a := (binary.BigEndian.Uint32(sum[0:4]) % (1 << 30)) + 1
	b := (binary.BigEndian.Uint32(sum[4:8]) % (1 << 30)) + 1
	if domain == "temp" {
		return fmt.Sprintf("S-1-4-%d-%d-1", a, b)
	}
	return fmt.Sprintf("S-1-4-%d-%d", a, b)
}

// WindowsPrivateTempDir 返回该工作区专属的沙箱临时目录（<tmpdir>/plume-sandbox/<sha256[:16]>）。
// 即使在 read-only 沙箱下也必须提供并赋给 TEMP/TMP/TMPDIR，否则 PowerShell 探针写临时目录失败会退化为 ConstrainedLanguage。
func WindowsPrivateTempDir(workspaceRoot string) string {
	norm := normalizeWinPathKey(workspaceRoot)
	sum := sha256.Sum256([]byte(norm))
	return filepath.Join(os.TempDir(), "plume-sandbox", hex.EncodeToString(sum[:8]))
}
