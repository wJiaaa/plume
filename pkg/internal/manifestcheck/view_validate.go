// view_validate.go 提供跨设备视图契约共享的无业务语义纯函数边界校验（路径、文本、数值安全范围）。
package manifestcheck

import (
	"math"
	"strings"
	"unicode/utf8"
)

// ValidViewChars 校验脱敏视图文本为合法 UTF-8、字节不超限，且拒绝 C0/C1 控制字符（可选放行 CR/LF/TAB）。
func ValidViewChars(s string, maxBytes int, allowCRLF bool) bool {
	if len(s) > maxBytes || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r == 0x7f || (r >= 0x80 && r <= 0x9f) || (r < 0x20 && (!allowCRLF || (r != '\n' && r != '\r' && r != '\t'))) {
			return false
		}
	}
	return true
}

// IsSafeBoundedPath 校验受限路径非空、字节不超限、无控制字符、无 ".." 穿越段，并按需拒绝反斜杠。
func IsSafeBoundedPath(p string, maxBytes int, allowBackslash bool) bool {
	if len(p) == 0 || (!allowBackslash && strings.ContainsRune(p, '\\')) || !ValidViewChars(p, maxBytes, false) {
		return false
	}
	return !strings.Contains("/"+strings.ReplaceAll(p, "\\", "/")+"/", "/../")
}

// IsOptDisplayText 校验可选单行展示文本：空串放行，非空时须满足 1..maxRunes 安全展示文本约束。
func IsOptDisplayText(s string, maxRunes int) bool {
	return s == "" || IsValidDisplayText(s, 1, maxRunes)
}

// IsSafeNonNegInt64 报告有符号 64 位整数是否落在 [0, maxSafe] 闭区间。
func IsSafeNonNegInt64(n, maxSafe int64) bool {
	return n >= 0 && n <= maxSafe
}

// IsSafeUint64 报告无符号 64 位整数是否不超过安全上限 maxSafe。
func IsSafeUint64(n, maxSafe uint64) bool {
	return n <= maxSafe
}

// IsFiniteNonNegFloat64 报告浮点数为有限非负值（拒绝 NaN、±Inf 与负数）。
func IsFiniteNonNegFloat64(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0
}
