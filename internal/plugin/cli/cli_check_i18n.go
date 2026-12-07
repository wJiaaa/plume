// cli_check_i18n.go 实现 plume-plugin check 的硬编码中文（汉字与中文标点）静态门禁，
// 规则对齐 Electron 版 lint/i18n.mjs：排除词表文件（*messages*/*i18n*）、注释、日志调用及 // i18n-exempt 块。
package plugincli

import (
	"fmt"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// I18nViolation 表示单处未走多语言词表的硬编码中文文本命中位置。
type I18nViolation struct {
	File    string
	Line    int
	Snippet string
}

const chinesePunct = "、，：；（）「」『』。！？"

// CheckPluginI18n 扫描插件源码目录（.go/.ts/.tsx/.js/.jsx/.mjs），返回所有违规的硬编码中文命中。
func CheckPluginI18n(rootDir string) ([]I18nViolation, error) {
	var violations []I18nViolation
	err := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != rootDir && shouldSkipI18nDir(name) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if shouldSkipI18nFile(relSlash, name) {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		switch ext {
		case ".go":
			raw, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			violations = append(violations, scanGoFileI18n(relSlash, raw)...)
		case ".ts", ".tsx", ".js", ".jsx", ".mjs":
			raw, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			violations = append(violations, scanJSFileI18n(relSlash, string(raw))...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(violations, func(i, j int) bool {
		if violations[i].File != violations[j].File {
			return violations[i].File < violations[j].File
		}
		return violations[i].Line < violations[j].Line
	})
	return violations, nil
}

func shouldSkipI18nDir(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch name {
	case "node_modules", "dist", "bin", "vendor", "testdata", "locales":
		return true
	default:
		return false
	}
}

func shouldSkipI18nFile(relSlash, name string) bool {
	low := strings.ToLower(name)
	if strings.HasSuffix(low, "_test.go") || strings.Contains(low, ".test.") || strings.Contains(low, ".spec.") {
		return true
	}
	if strings.Contains(low, "messages") || strings.Contains(low, "i18n") || strings.Contains(low, "locale") {
		return true
	}
	if strings.Contains(strings.ToLower(relSlash), "/locales/") {
		return true
	}
	return false
}

func containsChineseUI(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) || strings.ContainsRune(chinesePunct, r) {
			return true
		}
	}
	return false
}

func computeExemptLines(lines []string) map[int]bool {
	exempt := make(map[int]bool)
	inBlock := false
	for i, line := range lines {
		ln := i + 1
		trimmed := strings.TrimSpace(line)
		if strings.Contains(trimmed, "i18n-exempt") {
			inBlock = true
			exempt[ln] = true
			continue
		}
		if inBlock {
			if trimmed == "" {
				inBlock = false
			} else {
				exempt[ln] = true
			}
		}
	}
	return exempt
}

func isLogLine(line string) bool {
	t := strings.TrimSpace(line)
	for _, prefix := range []string{"log.", "logger.", "p.logger.", "console.", "fmt.Fprintf(os.Stderr"} {
		if strings.Contains(t, prefix) {
			return true
		}
	}
	return false
}

func scanGoFileI18n(rel string, src []byte) []I18nViolation {
	lines := strings.Split(string(src), "\n")
	exempt := computeExemptLines(lines)

	fset := token.NewFileSet()
	file := fset.AddFile(rel, fset.Base(), len(src))
	var sc scanner.Scanner
	sc.Init(file, src, nil, scanner.ScanComments)

	var out []I18nViolation
	seenLine := make(map[int]bool)
	for {
		pos, tok, lit := sc.Scan()
		if tok == token.EOF {
			break
		}
		if tok != token.STRING {
			continue
		}
		ln := fset.Position(pos).Line
		if seenLine[ln] || exempt[ln] {
			continue
		}
		if ln >= 1 && ln <= len(lines) && isLogLine(lines[ln-1]) {
			continue
		}
		unquoted := lit
		if u, err := strconv.Unquote(lit); err == nil {
			unquoted = u
		}
		if containsChineseUI(unquoted) {
			seenLine[ln] = true
			out = append(out, I18nViolation{
				File:    rel,
				Line:    ln,
				Snippet: trimSnippet(unquoted, 48),
			})
		}
	}
	return out
}

func scanJSFileI18n(rel, src string) []I18nViolation {
	lines := strings.Split(src, "\n")
	exempt := computeExemptLines(lines)
	stripped := stripJSCommentsPreserveLines(src)
	sLines := strings.Split(stripped, "\n")

	var out []I18nViolation
	for i, line := range sLines {
		ln := i + 1
		if exempt[ln] || isLogLine(line) {
			continue
		}
		if containsChineseUI(line) {
			out = append(out, I18nViolation{
				File:    rel,
				Line:    ln,
				Snippet: trimSnippet(strings.TrimSpace(line), 48),
			})
		}
	}
	return out
}

func stripJSCommentsPreserveLines(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	var quote byte
	for i := 0; i < len(src); i++ {
		c := src[i]
		if quote != 0 {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(src) {
				i++
				b.WriteByte(src[i])
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			quote = c
			b.WriteByte(c)
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '/' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			if i < len(src) {
				b.WriteByte('\n')
			}
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '*' {
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				if src[i] == '\n' {
					b.WriteByte('\n')
				}
				i++
			}
			i++
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func trimSnippet(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}

func formatI18nViolations(violations []I18nViolation) error {
	if len(violations) == 0 {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "发现 %d 处未走 i18n 的硬编码中文（请收入 messages.go / messages.ts，或以 // i18n-exempt 说明原因）：", len(violations))
	limit := min(len(violations), 10)
	for i := 0; i < limit; i++ {
		v := violations[i]
		fmt.Fprintf(&b, "\n  - %s:%d: %q", v.File, v.Line, v.Snippet)
	}
	if len(violations) > limit {
		fmt.Fprintf(&b, "\n  - ... 其余 %d 处已省略", len(violations)-limit)
	}
	return fmt.Errorf("%s", b.String())
}
