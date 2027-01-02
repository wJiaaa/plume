// view_validate.go 提供跨设备视图契约共享的无业务语义纯函数边界校验（路径、文本、数值安全范围）。
package manifestcheck

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

// MaxPanelShortcutBytes 是 panel 槽位应用内快捷键声明的最大字节长度。
const MaxPanelShortcutBytes = 32

// ParsedPanelShortcut 保存解析后的 panel 槽位快捷键修饰键与按键标识。
// Mod 在 macOS 映射为 Cmd，在 Windows/Linux 映射为 Ctrl。
type ParsedPanelShortcut struct {
	Mod   bool
	Ctrl  bool
	Alt   bool
	Shift bool
	Key   string
}

// Canonical 返回规范化格式的快捷键字符串（如 "Mod+L"、"Mod+Shift+Alt+K"、"Ctrl+Backquote"）。
func (s ParsedPanelShortcut) Canonical() string {
	parts := make([]string, 0, 5)
	if s.Mod {
		parts = append(parts, "Mod")
	}
	if s.Ctrl {
		parts = append(parts, "Ctrl")
	}
	if s.Mod || s.Ctrl {
		if s.Shift {
			parts = append(parts, "Shift")
		}
		if s.Alt {
			parts = append(parts, "Alt")
		}
	} else {
		if s.Alt {
			parts = append(parts, "Alt")
		}
		if s.Shift {
			parts = append(parts, "Shift")
		}
	}
	parts = append(parts, s.Key)
	return strings.Join(parts, "+")
}

// ParsePanelShortcut 严格解析并校验 panel 槽位应用内快捷键声明。
// 规范格式为 <Mod>+[Shift+][Alt+]<Key>：大小写敏感，总长不超过 32 字节，
// 必须包含至少一个主修饰键（Mod / Ctrl / Alt），可选修饰键不重复，按键仅限 A-Z、0-9 或 Backquote。
func ParsePanelShortcut(raw string) (ParsedPanelShortcut, error) {
	if len(raw) == 0 || len(raw) > MaxPanelShortcutBytes {
		return ParsedPanelShortcut{}, fmt.Errorf("shortcut length must be in 1..%d", MaxPanelShortcutBytes)
	}
	if !ValidViewChars(raw, MaxPanelShortcutBytes, false) || strings.ContainsRune(raw, ' ') {
		return ParsedPanelShortcut{}, fmt.Errorf("shortcut %q must not contain whitespace or control characters", raw)
	}
	parts := strings.Split(raw, "+")
	if len(parts) < 2 {
		return ParsedPanelShortcut{}, fmt.Errorf("shortcut %q requires at least one modifier and a key", raw)
	}
	var spec ParsedPanelShortcut
	for _, mod := range parts[:len(parts)-1] {
		switch mod {
		case "Mod":
			if spec.Mod {
				return ParsedPanelShortcut{}, fmt.Errorf("shortcut %q has duplicate modifier %q", raw, mod)
			}
			spec.Mod = true
		case "Ctrl":
			if spec.Ctrl {
				return ParsedPanelShortcut{}, fmt.Errorf("shortcut %q has duplicate modifier %q", raw, mod)
			}
			spec.Ctrl = true
		case "Alt":
			if spec.Alt {
				return ParsedPanelShortcut{}, fmt.Errorf("shortcut %q has duplicate modifier %q", raw, mod)
			}
			spec.Alt = true
		case "Shift":
			if spec.Shift {
				return ParsedPanelShortcut{}, fmt.Errorf("shortcut %q has duplicate modifier %q", raw, mod)
			}
			spec.Shift = true
		default:
			return ParsedPanelShortcut{}, fmt.Errorf("shortcut %q has unsupported modifier %q", raw, mod)
		}
	}
	if !spec.Mod && !spec.Ctrl && !spec.Alt {
		return ParsedPanelShortcut{}, fmt.Errorf("shortcut %q requires at least one primary modifier (Mod, Ctrl, or Alt)", raw)
	}
	key := parts[len(parts)-1]
	if !isValidPanelShortcutKey(key) {
		return ParsedPanelShortcut{}, fmt.Errorf("shortcut %q has unsupported key %q", raw, key)
	}
	spec.Key = key
	return spec, nil
}

func isValidPanelShortcutKey(key string) bool {
	if key == "Backquote" {
		return true
	}
	if len(key) != 1 {
		return false
	}
	c := key[0]
	return (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// CheckUISlotShortcut 校验单个 UI 槽位的可选应用内快捷键声明（仅限 panel 与 composer_item 槽位、禁止抢占系统编辑/窗口键且清单内不可重复）。
func CheckUISlotShortcut(kind, id, shortcut string, seen map[string]struct{}) error {
	if shortcut == "" {
		return nil
	}
	if kind != "panel" && kind != "composer_item" {
		return fmt.Errorf("uiSlot %q (%s) must not declare shortcut", id, kind)
	}
	parsed, err := ParsePanelShortcut(shortcut)
	if err != nil {
		return fmt.Errorf("uiSlot %q %w", id, err)
	}
	if isReservedSystemPanelShortcut(parsed) {
		return fmt.Errorf("uiSlot %q shortcut %q conflicts with reserved system shortcut", id, parsed.Canonical())
	}
	if seen != nil {
		canon := parsed.Canonical()
		if _, dup := seen[canon]; dup {
			return fmt.Errorf("duplicate panel shortcut %q", canon)
		}
		seen[canon] = struct{}{}
	}
	return nil
}

// isReservedSystemPanelShortcut 拒绝跨平台通用系统文本编辑与窗口管理快捷键，避免插件清单位抢占复制/粘贴/撤销/关闭等基础操作。
func isReservedSystemPanelShortcut(spec ParsedPanelShortcut) bool {
	if spec.Alt || (spec.Mod && spec.Ctrl) {
		return false
	}
	if spec.Mod {
		if spec.Shift {
			return spec.Key == "Z"
		}
		switch spec.Key {
		case "A", "C", "V", "X", "Z", "Y", "W", "Q", "M", "H":
			return true
		}
		return false
	}
	if spec.Ctrl {
		if spec.Shift {
			return spec.Key == "Z"
		}
		switch spec.Key {
		case "A", "C", "V", "X", "Z", "Y", "W", "Q":
			return true
		}
	}
	return false
}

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
