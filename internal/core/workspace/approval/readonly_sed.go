// readonly_sed.go 负责 sed 只读参数校验（组合短选项 -ne/-ni/-nf 与正则/块地址跳过，拦截 w/W/e/r/R 写盘与执行）。
package approval

import "strings"

var sedSafeNoArgLongOpts = map[string]bool{
	"--quiet":           true,
	"--silent":          true,
	"--regexp-extended": true,
	"--posix":           true,
	"--separate":        true,
	"--unbuffered":      true,
	"--zero-terminated": true,
	"--null-data":       true,
	"--sandbox":         true,
	"--help":            true,
	"--version":         true,
}

func isReadOnlySedArgs(args []string) bool {
	sawScript := false
	endOpts := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !endOpts && a == "--" {
			endOpts = true
			continue
		}
		if !endOpts && strings.HasPrefix(a, "--") {
			if a == "--expression" {
				if i+1 >= len(args) || sedScriptMayWriteOrExec(args[i+1]) {
					return false
				}
				sawScript = true
				i++
				continue
			}
			if strings.HasPrefix(a, "--expression=") {
				if sedScriptMayWriteOrExec(a[len("--expression="):]) {
					return false
				}
				sawScript = true
				continue
			}
			// 严格长选项白名单：拒绝 --in / --fi= / --ex= 等 GNU 缩写及所有未列长选项。
			if !sedSafeNoArgLongOpts[a] {
				return false
			}
			continue
		}
		if !endOpts && strings.HasPrefix(a, "-") && len(a) > 1 {
			for k := 1; k < len(a); k++ {
				switch a[k] {
				case 'n', 'E', 'r', 's', 'u', 'z':
				case 'e':
					var expr string
					if k+1 < len(a) {
						expr = a[k+1:]
					} else if i+1 < len(args) {
						i++
						expr = args[i]
					} else {
						return false
					}
					if sedScriptMayWriteOrExec(expr) {
						return false
					}
					sawScript = true
					k = len(a)
				default:
					return false
				}
			}
			continue
		}
		if !sawScript {
			sawScript = true
			if sedScriptMayWriteOrExec(a) {
				return false
			}
		}
	}
	return true
}

// sedScriptMayWriteOrExec 感知正则地址 /.../、\c...c 与 s/y 替换体边界逐语句扫描，拦截 w/W/e/r/R 及 s/y 尾标志 w/W/e。
func sedScriptMayWriteOrExec(script string) bool {
	for _, stmt := range splitSedStatements(script) {
		cmd := stripSedAddresses(strings.TrimSpace(stmt))
		if cmd == "" {
			continue
		}
		switch cmd[0] {
		case 'w', 'W', 'e', 'r', 'R':
			return true
		case 's', 'y':
			if len(cmd) >= 2 {
				delim := cmd[1]
				firstEnd := -1
				if cmd[0] == 's' {
					firstEnd = scanSedRegexEnd(cmd, 2, delim)
				} else {
					firstEnd = scanSedPlainEnd(cmd, 2, delim)
				}
				if firstEnd >= 0 {
					secondEnd := scanSedPlainEnd(cmd, firstEnd+1, delim)
					if secondEnd >= 0 && secondEnd+1 < len(cmd) {
						if strings.ContainsAny(cmd[secondEnd+1:], "wWe") {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

// splitSedStatements 区分地址阶段、s/y 三分隔符命令体与普通命令参数，按 ;、\n、{、} 准确切分 sed 语句。
func splitSedStatements(script string) []string {
	var out []string
	var cur strings.Builder
	inCmd := false
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			out = append(out, s)
		}
		cur.Reset()
		inCmd = false
	}
	for i := 0; i < len(script); i++ {
		ch := script[i]
		if ch == ';' || ch == '\n' || ch == '{' || ch == '}' {
			flush()
			continue
		}
		if !inCmd {
			if ch == ' ' || ch == '\t' || ch == ',' || ch == '$' || ch == '!' || ch == '~' || ch == '+' || (ch >= '0' && ch <= '9') {
				cur.WriteByte(ch)
				continue
			}
			if ch == '/' || (ch == '\\' && i+1 < len(script) && !isAlphaNumByte(script[i+1])) {
				delim, start := ch, i+1
				if ch == '\\' {
					delim, start = script[i+1], i+2
				}
				end := scanSedRegexEnd(script, start, delim)
				if end < 0 {
					cur.WriteString(script[i:])
					break
				}
				cur.WriteString(script[i : end+1])
				i = end
				for i+1 < len(script) && strings.ContainsRune("IiMm", rune(script[i+1])) {
					i++
					cur.WriteByte(script[i])
				}
				continue
			}
			inCmd = true
			cur.WriteByte(ch)
			if (ch == 's' || ch == 'y') && i+1 < len(script) {
				delim := script[i+1]
				if delim != '\n' && delim != '\\' {
					var firstEnd int
					if ch == 's' {
						firstEnd = scanSedRegexEnd(script, i+2, delim)
					} else {
						firstEnd = scanSedPlainEnd(script, i+2, delim)
					}
					if firstEnd < 0 {
						cur.WriteString(script[i+1:])
						break
					}
					secondEnd := scanSedPlainEnd(script, firstEnd+1, delim)
					if secondEnd < 0 {
						cur.WriteString(script[i+1:])
						break
					}
					cur.WriteString(script[i+1 : secondEnd+1])
					i = secondEnd
				}
			}
			continue
		}
		cur.WriteByte(ch)
	}
	flush()
	return out
}

func scanSedRegexEnd(s string, start int, delim byte) int {
	inBracket := false
	bracketStart := -1
	for i := start; i < len(s); i++ {
		ch := s[i]
		if inBracket {
			if ch == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if ch == ']' && i > bracketStart && !(i == bracketStart+1 && s[bracketStart] == '^') {
				inBracket = false
			}
			continue
		}
		if ch == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if ch == '[' {
			inBracket = true
			bracketStart = i + 1
			continue
		}
		if ch == delim {
			return i
		}
	}
	return -1
}

func scanSedPlainEnd(s string, start int, delim byte) int {
	for i := start; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if s[i] == delim {
			return i
		}
	}
	return -1
}

func isAlphaNumByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// stripSedAddresses 剥离数字/步长(~)/偏移(+)/$/正则地址及其 I/i/M/m 修饰符与取反标志。
func stripSedAddresses(s string) string {
	for {
		s = strings.TrimLeft(s, "0123456789,$!~+ \t")
		if s == "" {
			return ""
		}
		var delim byte
		start := 0
		if s[0] == '/' {
			delim, start = '/', 1
		} else if s[0] == '\\' && len(s) >= 2 {
			delim, start = s[1], 2
		} else {
			return s
		}
		end := scanSedRegexEnd(s, start, delim)
		if end < 0 {
			return s
		}
		// 剥离 GNU sed 正则地址修饰符（I/i/M/m）。
		s = strings.TrimLeft(s[end+1:], "IiMm")
	}
}
