// verify_tsx.go 实施外部 TSX 插件模块的统一静态安全扫描（供运行期 tsxhost 与开发期 plume-plugin check 共享单一事实源）：
// 过滤非脚本资产、拦截 mygo/app 与高危 mygo/ui 导入、拦截未导入的内置高危小写 JSX 标签（a/link/dialog/overlay）、
// 封堵动态 import 模板串/表达式/转义绕过与 mygo-tsx 内部全局符号。
package trust

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// MaxTSXScriptFileBytes 限定单份 TSX/JS 脚本模块参与静态扫描与内存加载的字节上限（4 MiB）。
const MaxTSXScriptFileBytes int64 = 4 * 1024 * 1024

// ErrForbiddenTSXAPI 表示外部 TSX 模块试图导入、渲染或访问绕过 Plume 能力网关的宿主机原语。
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

var forbiddenIntrinsicJSXTags = map[string]struct{}{
	"a":       {},
	"link":    {},
	"dialog":  {},
	"overlay": {},
}

// ForbiddenTSXExports 按字母序返回不给外部 TSX 模块用的 mygo/ui 导出名；运行时按这份名单拿掉对应能力。
func ForbiddenTSXExports() []string { return slices.Sorted(maps.Keys(forbiddenMyGoUIImports)) }

// IsTSXModuleAsset 报告相对路径是否属于 TSX/JS 脚本模块或 JSON 资产；
// 过滤图片、字体、CSS/HTML 等非脚本文件，避免大型静态资源挤占模块内存预算。
func IsTSXModuleAsset(relPath string) bool {
	switch strings.ToLower(path.Ext(strings.TrimSpace(relPath))) {
	case ".tsx", ".ts", ".jsx", ".js", ".mjs", ".cjs", ".json":
		return true
	default:
		return false
	}
}

// VerifyTSXAssets 对插件目录内 manifest.uiAssets 声明的全部 TSX/JS 脚本执行防软链读取与静态安全预检。
func VerifyTSXAssets(pluginDir string, assets []pluginapi.AssetDigest) error {
	if len(assets) == 0 {
		return nil
	}
	if err := checkPluginBaseDir(pluginDir); err != nil {
		return err
	}
	for _, asset := range assets {
		if !IsTSXModuleAsset(asset.Path) || strings.EqualFold(path.Ext(asset.Path), ".json") {
			continue
		}
		if !pluginapi.IsSafeRelativePath(asset.Path) || !strings.HasPrefix(asset.Path, "ui/") {
			return pluginapi.NewError(pluginapi.CodeUntrusted, fmt.Sprintf("uiAsset path %q must be a safe relative path under ui/", asset.Path))
		}
		fullPath, err := checkRegularFileNoSymlink(pluginDir, asset.Path, 0, MaxTSXScriptFileBytes)
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			return fmt.Errorf("read tsx asset %s: %w", asset.Path, err)
		}
		if err := ValidateTSXModuleSource(asset.Path, raw); err != nil {
			return err
		}
	}
	return nil
}

// ValidateTSXModuleSource 对单份 TSX/JS 源码执行静态安全扫描，
// 拦截 mygo/app、高危 mygo/ui 原语导入、内置小写高危 JSX 标签（a/link/dialog/overlay）、
// 非常量或模板串动态 import() 以及 mygo-tsx 内部私有全局符号。
func ValidateTSXModuleSource(relPath string, raw []byte) error {
	if strings.EqualFold(path.Ext(relPath), ".json") {
		return nil
	}
	stripped := stripJSComments(string(raw))
	if strings.Contains(stripped, "__mygo_ui") || strings.Contains(stripped, "__mygo_app") {
		return fmt.Errorf("%w: %s references internal mygo-tsx global", ErrForbiddenTSXAPI, relPath)
	}
	return scanTSXSource(relPath, stripped)
}

func scanTSXSource(relPath, src string) error {
	n := len(src)
	i := 0
	for i < n {
		c := src[i]
		if c == '\'' || c == '"' {
			i = skipPlainQuoted(src, i)
			continue
		}
		if c == '`' {
			nextIdx, err := scanTemplateLiteral(relPath, src, i)
			if err != nil {
				return err
			}
			i = nextIdx
			continue
		}
		if c == '<' {
			nextIdx, err := inspectJSXTag(relPath, src, i)
			if err != nil {
				return err
			}
			i = nextIdx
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

// scanTemplateLiteral 跳过反引号纯文本段，同时递归扫描 `${ ... }` 插值表达式，防止通过模板插值偷渡动态 import 或高危 JSX 标签。
func scanTemplateLiteral(relPath, src string, start int) (int, error) {
	n := len(src)
	i := start + 1
	for i < n {
		if src[i] == '\\' {
			i += 2
			continue
		}
		if src[i] == '`' {
			return i + 1, nil
		}
		if src[i] == '$' && i+1 < n && src[i+1] == '{' {
			exprStart := i + 2
			exprEnd := findMatchingBrace(src, exprStart)
			if err := scanTSXSource(relPath, src[exprStart:exprEnd]); err != nil {
				return exprEnd, err
			}
			if exprEnd < n {
				i = exprEnd + 1
			} else {
				i = n
			}
			continue
		}
		i++
	}
	return n, nil
}

func inspectJSXTag(relPath, src string, ltPos int) (int, error) {
	n := len(src)
	if ltPos+1 >= n {
		return ltPos + 1, nil
	}
	first := src[ltPos+1]
	if first < 'a' || first > 'z' {
		return ltPos + 1, nil
	}
	endName := ltPos + 1
	for endName < n && isIdentPart(src[endName]) {
		endName++
	}
	tag := src[ltPos+1 : endName]
	if _, blocked := forbiddenIntrinsicJSXTags[tag]; !blocked {
		return endName, nil
	}
	if endName >= n {
		return endName, nil
	}
	delim := src[endName]
	if delim != ' ' && delim != '\t' && delim != '\r' && delim != '\n' && delim != '>' && delim != '/' {
		return endName, nil
	}
	tagEnd, selfClosing, valid := parseJSXOpeningTagEnd(src, endName)
	if !valid {
		return endName, nil
	}
	if selfClosing || hasClosingJSXTag(src, tagEnd, tag) {
		return tagEnd, fmt.Errorf("%w: %s uses forbidden built-in JSX tag <%s>", ErrForbiddenTSXAPI, relPath, tag)
	}
	return endName, nil
}

func parseJSXOpeningTagEnd(src string, start int) (endPos int, selfClosing bool, valid bool) {
	n := len(src)
	i := start
	braceDepth := 0
	for i < n {
		c := src[i]
		if c == '\'' || c == '"' {
			i = skipPlainQuoted(src, i)
			continue
		}
		if c == '`' {
			i = skipTemplateLiteral(src, i)
			continue
		}
		if braceDepth > 0 {
			switch c {
			case '{':
				braceDepth++
			case '}':
				braceDepth--
			}
			i++
			continue
		}
		if c == '{' {
			braceDepth++
			i++
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '>' {
			return i + 2, true, true
		}
		if c == '>' {
			return i + 1, false, true
		}
		if isIdentStart(c) {
			wStart := i
			for i < n && (isIdentPart(src[i]) || src[i] == '-' || src[i] == ':') {
				i++
			}
			word := src[wStart:i]
			next := skipSpaces(src, i)
			// 排除 TypeScript 泛型约束语法（如 <a extends string>），不将其误判为 JSX 属性。
			if word == "extends" && (next >= n || src[next] != '=') {
				return 0, false, false
			}
			continue
		}
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '=' {
			i++
			continue
		}
		// 出现非 JSX 属性字符（如 &&、||、;、,、?、+、(、)、[、]、<）表明属于比较运算或泛型而非 JSX 开标签。
		return 0, false, false
	}
	return 0, false, false
}

func hasClosingJSXTag(src string, start int, tag string) bool {
	n := len(src)
	i := start
	for i < n {
		c := src[i]
		if c == '\'' || c == '"' {
			i = skipPlainQuoted(src, i)
			continue
		}
		if c == '`' {
			i = skipTemplateLiteral(src, i)
			continue
		}
		if c == '<' && i+1 < n && src[i+1] == '/' {
			j := i + 2
			if j+len(tag) <= n && src[j:j+len(tag)] == tag {
				after := skipSpaces(src, j+len(tag))
				if after < n && src[after] == '>' {
					return true
				}
			}
		}
		i++
	}
	return false
}

func inspectModuleDirective(relPath, src, kw string, pos int) (int, error) {
	p := skipSpaces(src, pos)
	if p >= len(src) {
		return pos, nil
	}
	// 动态 import(...) 仅放行单个纯单/双引号静态模块字面量（且禁止反斜杠转义、拼接、模板字符串与非常量表达式），
	// 并禁止加载受控虚拟模块。
	if kw == "import" && src[p] == '(' {
		return inspectDynamicImport(relPath, src, p)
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
		if err := checkModuleSpecifierEscape(relPath, spec); err != nil {
			return endPos, err
		}
		if spec == "mygo/app" {
			return endPos, fmt.Errorf("%w: %s cannot import %q", ErrForbiddenTSXAPI, relPath, spec)
		}
		return endPos, nil
	}
	// export 仅在重导出形态（export { ... } from / export * ... from）时才存在 from 子句，跳过常规 export const/function/default 声明。
	if kw == "export" && src[p] != '{' && src[p] != '*' {
		return pos, nil
	}
	fromIdx, ok := findFromClause(src, p)
	if !ok {
		return pos, nil
	}
	specPos := skipSpaces(src, fromIdx+4)
	if specPos >= len(src) || (src[specPos] != '"' && src[specPos] != '\'') {
		return pos, nil
	}
	spec, endPos := readQuotedString(src, specPos)
	if err := checkModuleSpecifierEscape(relPath, spec); err != nil {
		return endPos, err
	}
	clause := strings.TrimSpace(src[p:fromIdx])
	if err := validateModuleSpecAndClause(relPath, spec, clause); err != nil {
		return endPos, err
	}
	return endPos, nil
}

func inspectDynamicImport(relPath, src string, parenPos int) (int, error) {
	argPos := skipSpaces(src, parenPos+1)
	if argPos >= len(src) || (src[argPos] != '"' && src[argPos] != '\'') {
		return parenPos + 1, fmt.Errorf("%w: %s dynamic import() must use a static quoted string literal", ErrForbiddenTSXAPI, relPath)
	}
	spec, endPos := readQuotedString(src, argPos)
	if err := checkModuleSpecifierEscape(relPath, spec); err != nil {
		return endPos, err
	}
	after := skipSpaces(src, endPos)
	if after >= len(src) || (src[after] != ')' && src[after] != ',') {
		return endPos, fmt.Errorf("%w: %s dynamic import() cannot use computed expressions", ErrForbiddenTSXAPI, relPath)
	}
	if isGuardedVirtualModule(spec) {
		return endPos, fmt.Errorf("%w: %s dynamic import(%q) is not allowed", ErrForbiddenTSXAPI, relPath, spec)
	}
	return endPos, nil
}

func checkModuleSpecifierEscape(relPath, spec string) error {
	if strings.ContainsRune(spec, '\\') {
		return fmt.Errorf("%w: %s module specifier %q cannot contain escape sequences", ErrForbiddenTSXAPI, relPath, spec)
	}
	return nil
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
