// chat_tools_shell.go 实现只读 Shell 管道命令词法拆解与安全分级判定。
package main

import (
	"path/filepath"
	"strings"
)

// isReadOnlyShellCommand 对齐旧 Plume shell-reads.ts：
// 支持引号、环境变量前缀、cd/pushd、管道 | 与链式 && / || / ; 逐段校验，排除写重定向与 sed -i / find -delete / sort -o。
func isReadOnlyShellCommand(cmd string) bool {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return false
	}
	segments, ok := splitShellSegments(trimmed)
	if !ok || len(segments) == 0 {
		return false
	}
	hasRealRead := false
	for _, seg := range segments {
		tokens, hasWriteRedir := tokenizeShellSegment(seg)
		if hasWriteRedir {
			return false
		}
		// 跳过前导环境变量赋值（FOO=1 BAR=2 cmd）
		i := 0
		for i < len(tokens) && isShellEnvAssign(tokens[i]) {
			i++
		}
		tokens = tokens[i:]
		if len(tokens) == 0 {
			continue
		}
		head := filepath.Base(tokens[0])
		args := tokens[1:]
		// 纯切目录在链式命令里不改变只读属性（如 cd src && rg foo）
		if head == "cd" || head == "pushd" || head == "popd" {
			continue
		}
		if !isReadOnlySimpleCommand(head, args) {
			return false
		}
		hasRealRead = true
	}
	return hasRealRead
}

func splitShellSegments(cmd string) ([]string, bool) {
	var segs []string
	var cur strings.Builder
	inSingle, inDouble, escaped := false, false, false
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			segs = append(segs, s)
		}
		cur.Reset()
	}
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if !inSingle && ch == '\\' {
			escaped = true
			cur.WriteByte(ch)
			continue
		}
		if !inDouble && ch == '\'' {
			inSingle = !inSingle
			cur.WriteByte(ch)
			continue
		}
		if !inSingle && ch == '"' {
			inDouble = !inDouble
			cur.WriteByte(ch)
			continue
		}
		if !inSingle && !inDouble {
			// 子命令替换或反引号默认按非只读处理，防止隐含副作用
			if ch == '`' || (ch == '$' && i+1 < len(cmd) && cmd[i+1] == '(') {
				return nil, false
			}
			if ch == ';' || ch == '\n' {
				flush()
				continue
			}
			if ch == '|' {
				if i+1 < len(cmd) && cmd[i+1] == '|' {
					i++
				}
				flush()
				continue
			}
			if ch == '&' {
				if i+1 < len(cmd) && cmd[i+1] == '&' {
					i++
					flush()
					continue
				}
				// 后台运行符 & 不算只读探索
				return nil, false
			}
		}
		cur.WriteByte(ch)
	}
	if inSingle || inDouble {
		return nil, false
	}
	flush()
	return segs, true
}

func tokenizeShellSegment(seg string) (tokens []string, hasWriteRedir bool) {
	var cur strings.Builder
	inSingle, inDouble, escaped := false, false, false
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(seg); i++ {
		ch := seg[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if !inSingle && ch == '\\' {
			escaped = true
			continue
		}
		if !inDouble && ch == '\'' {
			inSingle = !inSingle
			continue
		}
		if !inSingle && ch == '"' {
			inDouble = !inDouble
			continue
		}
		if !inSingle && !inDouble {
			if ch == '>' {
				// 允许 2>/dev/null 或 2>&1 等常见 stderr 静音/合并，其余重定向均视为写入
				rest := strings.TrimSpace(seg[i:])
				if strings.HasPrefix(rest, ">/dev/null") || strings.HasPrefix(rest, ">&1") || strings.HasPrefix(rest, "> /dev/null") {
					if strings.HasPrefix(rest, ">/dev/null") {
						i += len(">/dev/null") - 1
					} else if strings.HasPrefix(rest, ">&1") {
						i += len(">&1") - 1
					} else {
						i += len("> /dev/null") - 1
					}
					if cur.String() == "2" || cur.String() == "1" {
						cur.Reset()
					}
					continue
				}
				return nil, true
			}
			if ch == ' ' || ch == '\t' {
				flush()
				continue
			}
		}
		cur.WriteByte(ch)
	}
	flush()
	return tokens, false
}

func isShellEnvAssign(tok string) bool {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		c := tok[i]
		if !(c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (i > 0 && c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func isReadOnlySimpleCommand(head string, args []string) bool {
	switch head {
	case "ls", "cat", "head", "tail", "wc", "file", "stat", "pwd", "which", "type",
		"env", "printenv", "uname", "id", "whoami", "date", "tree", "rg", "grep",
		"egrep", "fgrep", "ag", "fd", "jq", "yq", "awk", "cut", "tr", "uniq",
		"diff", "cmp", "md5", "md5sum", "shasum", "sha256sum", "realpath",
		"dirname", "basename", "echo", "printf", "nl", "column", "xargs":
		if head == "xargs" {
			// xargs 默认可能执行写命令，仅当其子命令明确只读才放行
			for _, a := range args {
				if !strings.HasPrefix(a, "-") {
					return isReadOnlySimpleCommand(filepath.Base(a), nil)
				}
			}
			return false
		}
		return true
	case "find":
		for _, a := range args {
			switch a {
			case "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fls", "-fprint", "-fprint0", "-fprintf":
				return false
			}
		}
		return true
	case "sed":
		for _, a := range args {
			if a == "-i" || strings.HasPrefix(a, "-i") || a == "--in-place" || strings.HasPrefix(a, "--in-place=") {
				return false
			}
		}
		return true
	case "sort":
		for _, a := range args {
			if a == "-o" || strings.HasPrefix(a, "-o") || a == "--output" || strings.HasPrefix(a, "--output=") {
				return false
			}
		}
		return true
	case "git":
		// 跳过 -C <dir> / --no-pager 等全局选项找到真正子命令
		i := 0
		for i < len(args) {
			a := args[i]
			if a == "-C" || a == "--git-dir" || a == "--work-tree" || a == "-c" {
				i += 2
				continue
			}
			if strings.HasPrefix(a, "-") {
				i++
				continue
			}
			break
		}
		if i >= len(args) {
			return false
		}
		switch args[i] {
		case "status", "log", "diff", "show", "rev-parse", "ls-files", "ls-tree",
			"blame", "describe", "shortlog", "cat-file", "merge-base", "rev-list":
			return true
		case "branch", "tag", "remote":
			for _, flag := range args[i+1:] {
				if flag == "-d" || flag == "-D" || flag == "-m" || flag == "-M" || flag == "add" || flag == "remove" || flag == "set-url" {
					return false
				}
			}
			return true
		}
	}
	return false
}
