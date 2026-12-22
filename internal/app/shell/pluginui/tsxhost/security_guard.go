// security_guard.go 实施 Plume 侧对外部 TSX 模块的纵深安全过滤：
// 仅载入脚本模块资产、静态拦截绕过能力网关的 mygo/app 与高危 mygo/ui 导入及内部全局符号、收口 console 日志并校验安全外链协议。
package tsxhost

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
)

const maxConsoleMessageBytes = 1024

// ErrForbiddenTSXAPI 表示外部 TSX 模块试图导入或访问绕过 Plume 能力网关的宿主机原语。
var ErrForbiddenTSXAPI = errors.New("tsx module imports forbidden host API")

var forbiddenMyGoUIImports = map[string]struct{}{
	"clipboard":   {},
	"openURL":     {},
	"setTheme":    {},
	"onShortcut":  {},
	"toast":       {},
	"toastAction": {},
	"Link":        {},
	"Dialog":      {},
	"Overlay":     {},
}

// isTSXModuleAsset 报告相对路径是否属于 TSX/JS 模块或 JSON 资产；
// 过滤图片、字体、CSS/HTML 等非脚本文件，避免大型静态资源挤占 4 MiB 模块内存预算。
func isTSXModuleAsset(relPath string) bool {
	switch strings.ToLower(path.Ext(strings.TrimSpace(relPath))) {
	case ".tsx", ".ts", ".jsx", ".js", ".mjs", ".cjs", ".json":
		return true
	default:
		return false
	}
}

// validateTSXModuleSource 在加载进内存只读 FS 前对脚本源码执行静态安全扫描，
// 拦截 mygo/app、高危 mygo/ui 原语导入及 mygo-tsx 私有全局对象（作为上游 VM 沙箱补齐前的纵深防线）。
func validateTSXModuleSource(relPath string, raw []byte) error {
	if strings.EqualFold(path.Ext(relPath), ".json") {
		return nil
	}
	stripped := stripJSComments(string(raw))
	if strings.Contains(stripped, "__mygo_ui") || strings.Contains(stripped, "__mygo_app") {
		return fmt.Errorf("%w: %s references internal mygo-tsx global", ErrForbiddenTSXAPI, relPath)
	}
	if err := scanForbiddenModuleDirectives(relPath, stripped); err != nil {
		return err
	}
	return nil
}

func scanForbiddenModuleDirectives(relPath, src string) error {
	n := len(src)
	i := 0
	for i < n {
		c := src[i]
		if c == '\'' || c == '"' || c == '`' {
			i = skipQuotedLiteral(src, i)
			continue
		}
		if !isIdentStart(c) {
			i++
			continue
		}
		start := i
		for i < n && isIdentPart(src[i]) {
			i++
		}
		word := src[start:i]
		if word != "import" && word != "export" {
			continue
		}
		if start > 0 && src[start-1] == '.' {
			continue
		}
		nextIdx, err := inspectModuleDirective(relPath, src, word, i)
		if err != nil {
			return err
		}
		if nextIdx > i {
			i = nextIdx
		}
	}
	return nil
}

func inspectModuleDirective(relPath, src, kw string, pos int) (int, error) {
	p := skipSpaces(src, pos)
	if p >= len(src) {
		return pos, nil
	}
	// 动态 import("...") 禁止加载受控虚拟模块。
	if kw == "import" && src[p] == '(' {
		argPos := skipSpaces(src, p+1)
		if argPos < len(src) && (src[argPos] == '"' || src[argPos] == '\'') {
			spec, endPos := readQuotedString(src, argPos)
			if isGuardedVirtualModule(spec) {
				return endPos, fmt.Errorf("%w: %s dynamic import(%q) is not allowed", ErrForbiddenTSXAPI, relPath, spec)
			}
			return endPos, nil
		}
		return p + 1, nil
	}
	// 跳过纯类型导入（TypeScript 编译期擦除，不产生运行期绑定）。
	if hasKeywordAt(src, p, "type") {
		afterType := skipSpaces(src, p+4)
		if afterType < len(src) && (src[afterType] == '{' || src[afterType] == '*' || isIdentStart(src[afterType])) && !hasKeywordAt(src, afterType, "from") {
			return afterType, nil
		}
	}
	// 副作用导入：import "mygo/app"
	if kw == "import" && (src[p] == '"' || src[p] == '\'') {
		spec, endPos := readQuotedString(src, p)
		if spec == "mygo/app" {
			return endPos, fmt.Errorf("%w: %s cannot import %q", ErrForbiddenTSXAPI, relPath, spec)
		}
		return endPos, nil
	}
	// export 仅在重导出形态（export { ... } from / export * ... from）时才存在 from 子句，跳过常规 export const/function/default 声明。
	if kw == "export" && src[p] != '{' && src[p] != '*' {
		return pos, nil
	}
	// 常规静态导入/重导出：查找匹配的 from "specifier"
	fromIdx, ok := findFromClause(src, p)
	if !ok {
		return pos, nil
	}
	specPos := skipSpaces(src, fromIdx+4)
	if specPos >= len(src) || (src[specPos] != '"' && src[specPos] != '\'') {
		return pos, nil
	}
	spec, endPos := readQuotedString(src, specPos)
	clause := strings.TrimSpace(src[p:fromIdx])
	if err := validateModuleSpecAndClause(relPath, spec, clause); err != nil {
		return endPos, err
	}
	return endPos, nil
}

func validateModuleSpecAndClause(relPath, spec, clause string) error {
	if spec == "mygo/app" {
		return fmt.Errorf("%w: %s cannot import %q", ErrForbiddenTSXAPI, relPath, spec)
	}
	if spec != "mygo/ui" && spec != "mygo" {
		return nil
	}
	if strings.Contains(clause, "*") {
		return fmt.Errorf("%w: %s namespace import from %q is not allowed", ErrForbiddenTSXAPI, relPath, spec)
	}
	openBrace := strings.IndexByte(clause, '{')
	closeBrace := strings.LastIndexByte(clause, '}')
	if openBrace < 0 || closeBrace <= openBrace {
		return fmt.Errorf("%w: %s must use explicit named imports from %q", ErrForbiddenTSXAPI, relPath, spec)
	}
	if strings.TrimSpace(clause[:openBrace]) != "" {
		return fmt.Errorf("%w: %s default import from %q is not allowed", ErrForbiddenTSXAPI, relPath, spec)
	}
	named := clause[openBrace+1 : closeBrace]
	for _, item := range strings.Split(named, ",") {
		part := strings.TrimSpace(item)
		if part == "" {
			continue
		}
		if strings.HasPrefix(part, "type ") || strings.HasPrefix(part, "type\t") {
			continue
		}
		orig := part
		if fields := strings.Fields(part); len(fields) > 0 {
			orig = fields[0]
		}
		if _, blocked := forbiddenMyGoUIImports[orig]; blocked {
			return fmt.Errorf("%w: %s cannot import %q from %q", ErrForbiddenTSXAPI, relPath, orig, spec)
		}
	}
	return nil
}

func isGuardedVirtualModule(spec string) bool {
	return spec == "mygo/app" || spec == "mygo/ui" || spec == "mygo"
}

func findFromClause(src string, start int) (int, bool) {
	depth := 0
	for i := start; i < len(src); {
		c := src[i]
		if c == '\'' || c == '"' || c == '`' {
			i = skipQuotedLiteral(src, i)
			continue
		}
		if c == ';' || (c == '\n' && depth == 0 && i > start && looksLikeStmtBreak(src, start, i)) {
			return 0, false
		}
		switch c {
		case '{', '(', '[':
			depth++
			i++
		case '}', ')', ']':
			if depth > 0 {
				depth--
			}
			i++
		default:
			if depth == 0 && hasKeywordAt(src, i, "from") {
				return i, true
			}
			i++
		}
	}
	return 0, false
}

func looksLikeStmtBreak(src string, start, nl int) bool {
	seg := strings.TrimSpace(src[start:nl])
	if seg == "" {
		return false
	}
	// 允许合法多行 import 块（以逗号或开括号结尾）继续向下找 from。
	last := seg[len(seg)-1]
	if last == ',' || last == '{' || last == '(' || last == '}' {
		return false
	}
	// 若当前行已经出现 export const/function/class/default 等非 re-export 声明则提前停止。
	for _, kw := range []string{"const", "let", "var", "function", "class", "default", "interface", "enum"} {
		if strings.HasPrefix(seg, kw+" ") || strings.HasPrefix(seg, kw+"\t") || seg == kw {
			return true
		}
	}
	return false
}

func stripJSComments(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	n := len(src)
	for i := 0; i < n; {
		c := src[i]
		if c == '\'' || c == '"' || c == '`' {
			end := skipQuotedLiteral(src, i)
			b.WriteString(src[i:end])
			i = end
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '/' {
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				if src[i] == '\n' {
					b.WriteByte('\n')
				}
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

func skipQuotedLiteral(src string, start int) int {
	quote := src[start]
	i := start + 1
	for i < len(src) {
		if src[i] == '\\' {
			i += 2
			continue
		}
		if src[i] == quote {
			return i + 1
		}
		i++
	}
	return len(src)
}

func readQuotedString(src string, start int) (string, int) {
	end := skipQuotedLiteral(src, start)
	if end <= start+1 {
		return "", end
	}
	return src[start+1 : end-1], end
}

func skipSpaces(src string, i int) int {
	for i < len(src) && (src[i] == ' ' || src[i] == '\t' || src[i] == '\r' || src[i] == '\n') {
		i++
	}
	return i
}

func hasKeywordAt(src string, pos int, kw string) bool {
	if pos < 0 || pos+len(kw) > len(src) || src[pos:pos+len(kw)] != kw {
		return false
	}
	if pos > 0 && isIdentPart(src[pos-1]) {
		return false
	}
	end := pos + len(kw)
	if end < len(src) && isIdentPart(src[end]) {
		return false
	}
	return true
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

// makeSafeConsoleHandler 拦截插件 console.* 输出，避免未受控日志直接写入宿主全局标准日志。
func makeSafeConsoleHandler(pluginID string, onConsole func(pluginID, level, message string)) func(level, message string) {
	pid := strings.TrimSpace(pluginID)
	return func(level, message string) {
		if onConsole == nil {
			return
		}
		clean := strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == '\t' {
				return ' '
			}
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, strings.TrimSpace(message))
		if len(clean) > maxConsoleMessageBytes {
			clean = clean[:maxConsoleMessageBytes]
		}
		onConsole(pid, strings.TrimSpace(level), clean)
	}
}

// validateSafeExternalURL 严格校验外链协议，仅放行带有效 Host 的 http:// 与 https://，
// 拦截 file://、mailto:、smb://、UNC 与脚本协议。
func validateSafeExternalURL(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", errors.New("empty external url")
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < 0x20 || trimmed[i] == 0x7f {
			return "", errors.New("external url contains control character")
		}
	}
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
		return "", fmt.Errorf("blocked unsafe external url: %q", trimmed)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid external url: %w", err)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("blocked unsafe url scheme %q: only http/https allowed", u.Scheme)
	}
	if strings.TrimSpace(u.Host) == "" {
		return "", fmt.Errorf("invalid external url without host: %q", trimmed)
	}
	return trimmed, nil
}
