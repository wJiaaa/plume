// code.go 认出题面里没有标注的代码段，交给富文本按代码排版，保留缩进和等宽字体。
package quiz

import (
	"regexp"
	"strings"
)

var (
	// 肯定是代码的行：语句结尾、注释、关键字开头、带对象的调用。
	codeLine = regexp.MustCompile(`[;{}]\s*$|=>|^\s*(//|#include|[}\])])|` +
		`^\s*(let|const|var|def|for|while|if|elif|else|return|import|from|class|function|public|private|static|int|async|await|try|except|catch|with|fn|func)\b.*[(:;={]|` +
		`^\s*([\w$]+\.)+[\w$]+\(.*\)|^\s*print\w*\s*\(|^\s*(SELECT|INSERT|UPDATE|DELETE)\s`)
	// 单看像算式、与代码行放在一起才算代码的行。
	codeCompanion = regexp.MustCompile(`^\s+\S|^\s*[\w$.\[\]]+\s*[-+*/]?=\s*\S|^\s*[\w$]+\(.*\)\s*$|^\s*(FROM|WHERE|JOIN|GROUP|ORDER|LIMIT)\b`)
)

// fenceCode 给题面里成段的代码加上代码标记；已有标记或只有一段的题面不动。
func fenceCode(prompt string) string {
	if !strings.Contains(prompt, "\n") || strings.Contains(prompt, "```") {
		return prompt
	}
	var out, code []string
	flush := func() {
		if len(code) > 0 {
			out = append(out, "```\n"+strings.Join(code, "\n\n")+"\n```")
			code = nil
		}
	}
	for _, para := range strings.Split(prompt, "\n\n") {
		before, body := splitCode(para)
		if before != "" {
			flush()
			out = append(out, before)
		}
		if body != "" {
			code = append(code, body)
		}
	}
	flush()
	return strings.Join(out, "\n\n")
}

// splitCode 把一段拆成开头的说明和其后的代码；代码须一直延续到段尾。
func splitCode(para string) (before, code string) {
	lines := strings.Split(strings.Trim(para, "\n"), "\n")
	at, sure := len(lines), false
	for at > 0 {
		line := lines[at-1]
		strong := codeLine.MatchString(line)
		if !strong && !codeCompanion.MatchString(line) {
			break
		}
		sure = sure || strong
		at--
	}
	if !sure {
		return strings.Join(lines, "\n"), ""
	}
	return strings.Join(lines[:at], "\n"), strings.Join(lines[at:], "\n")
}
