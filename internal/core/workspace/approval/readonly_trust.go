// readonly_trust.go 判断免审批命令里的程序是不是系统自带的，以及命令会不会把环境变量里的密钥读出来。
package approval

import (
	"path"
	"regexp"
	"strings"
)

var (
	// trustedProgramDirs 是带路径调用时仍可免审批的系统程序目录；仓库、临时目录和用户自建目录都不算。
	trustedProgramDirs = map[string]bool{
		"/bin": true, "/usr/bin": true, "/sbin": true, "/usr/sbin": true,
		"/usr/local/bin": true, "/opt/homebrew/bin": true,
	}

	secretEnvSegments = map[string]bool{
		"KEY": true, "KEYS": true, "TOKEN": true, "TOKENS": true, "SECRET": true, "SECRETS": true,
		"PASS": true, "PASSWD": true, "PASSWORD": true, "PWD": true, "PASSPHRASE": true,
		"CREDENTIAL": true, "CREDENTIALS": true, "AUTH": true, "COOKIE": true, "JWT": true, "PAT": true, "DSN": true,
	}
	secretEnvSuffixes = []string{"KEY", "TOKEN", "SECRET", "PASSWORD"}
	// 连接串里常带账号密码；parameters 是 zsh 里列出全部变量的特殊名字。
	secretEnvNames = map[string]bool{
		"DATABASE_URL": true, "REDIS_URL": true, "MONGODB_URI": true, "PARAMETERS": true,
	}

	// envQueryRe 匹配 jq / yq 读取环境变量的写法（env、$ENV、strenv），不误伤 .env 这样的字段名。
	envQueryRe = regexp.MustCompile(`(?:^|[^.\w"'])(?:env|strenv|envsubst)\b|\$ENV\b`)
	envNameRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*`)
)

// isTrustedProgramRef 判断程序写法是否可信：只写名字（经 PATH 查找）或位于系统程序目录。
// 因为仓库里可以放一个名叫 ls 的脚本，所以 ./ls、bin/git 这类写法不能只看文件名就当成只读命令。
func isTrustedProgramRef(raw string) bool {
	ref := strings.ReplaceAll(strings.TrimLeft(cleanWord(raw), "({&"), `\`, "/")
	if !strings.Contains(ref, "/") {
		return true
	}
	return path.Clean(ref) == ref && trustedProgramDirs[path.Dir(ref)]
}

// IsSecretEnvName 按名字判断环境变量是否像密钥（如 OPENAI_API_KEY、npm_token），供审批与插件启动环境共用。
func IsSecretEnvName(name string) bool {
	up := strings.ToUpper(strings.TrimSpace(name))
	if up == "" || up == "PWD" || up == "OLDPWD" {
		return false
	}
	if secretEnvNames[up] {
		return true
	}
	for _, seg := range strings.Split(up, "_") {
		if secretEnvSegments[seg] {
			return true
		}
	}
	for _, suffix := range secretEnvSuffixes {
		if strings.HasSuffix(up, suffix) {
			return true
		}
	}
	return false
}

// expandsSecretEnv 扫描 Shell 会展开的变量引用（单引号内与转义的 $ 除外），命中密钥类名字或间接引用时返回 true。
func expandsSecretEnv(cmd string) bool {
	inSingle, inDouble := false, false
	for i := 0; i < len(cmd); i++ {
		switch ch := cmd[i]; {
		case ch == '\'' && !inDouble:
			inSingle = !inSingle
		case inSingle:
		case ch == '\\':
			i++
		case ch == '"':
			inDouble = !inDouble
		case ch == '$' && isSecretEnvRef(cmd[i+1:]):
			return true
		}
	}
	return false
}

func isSecretEnvRef(ref string) bool {
	if body, ok := strings.CutPrefix(ref, "{"); ok {
		ref = strings.TrimPrefix(body, "#")
		// ${!name} 与 zsh 的 ${(P)name} 会间接取值，看不出最终读的是哪个变量。
		if strings.HasPrefix(ref, "!") || strings.HasPrefix(ref, "(") {
			return true
		}
	}
	if len(ref) >= 4 && strings.EqualFold(ref[:4], "env:") {
		ref = ref[4:]
	}
	return IsSecretEnvName(envNameRe.FindString(ref))
}

// readsEnvironmentSecrets 判断只读程序的参数是否会读出环境变量：printenv、ps 的环境列、jq/yq 的 env、
// PowerShell 的 env: 盘和 Linux 的 /proc/<pid>/environ。
func readsEnvironmentSecrets(prog string, args []string) bool {
	switch prog {
	case "printenv":
		names := 0
		for _, a := range args {
			if strings.HasPrefix(a, "-") {
				continue
			}
			names++
			if IsSecretEnvName(a) {
				return true
			}
		}
		return names == 0
	case "ps":
		return psShowsEnvironment(args)
	case "jq", "yq":
		for _, a := range args {
			if envQueryRe.MatchString(a) {
				return true
			}
		}
	case "grep", "egrep", "fgrep", "rg", "ag":
		// 搜索词里出现 env: 很常见，这些程序也不认识 env: 盘。
	default:
		for _, a := range args {
			if len(a) >= 4 && strings.EqualFold(a[:4], "env:") {
				return true
			}
		}
	}
	return false
}

// psShowsEnvironment 识别会列出其他进程环境变量的 ps 选项：macOS 的 -E，以及不带短横线的 BSD 选项 e。
func psShowsEnvironment(args []string) bool {
	skipValue := false
	for _, a := range args {
		if skipValue {
			skipValue = false
			continue
		}
		if a == "" || strings.HasPrefix(a, "--") {
			continue
		}
		if opts, dashed := strings.CutPrefix(a, "-"); dashed {
			if strings.Contains(opts, "E") {
				return true
			}
			skipValue = strings.ContainsAny(opts[max(0, len(opts)-1):], "oOpuUgGtC")
			continue
		}
		if strings.Contains(a, "e") {
			return true
		}
		skipValue = strings.ContainsAny(a[len(a)-1:], "oOpUt")
	}
	return false
}
