// env_guard.go 提供插件与受控子进程共用的环境变量安全双谓词（宿主继承净化 / 外部覆写封禁）、控制字符校验与大小写敏感写表辅助。
package launcher

import "strings"

// strippedInheritedEnvPrefixes 列出外部插件继承宿主环境时强制剥离的高危注入前缀（大写）。
var strippedInheritedEnvPrefixes = []string{
	"DYLD_",
	"LD_",
	"BASH_FUNC_",
}

// strippedInheritedEnvKeys 列出外部插件继承宿主环境时强制剥离的高危注入键（大写）；
// 刻意保留 PATH/HOME/USER/SHELL/LOGNAME 等常规宿主机环境，避免破坏外部插件自身二进制与子工具运行。
var strippedInheritedEnvKeys = map[string]bool{
	"NODE_OPTIONS":   true,
	"BASH_ENV":       true,
	"ENV":            true,
	"IFS":            true,
	"PROMPT_COMMAND": true,
	"CDPATH":         true,
	"ZDOTDIR":        true,
	"PYTHONSTARTUP":  true,
	"RUBYOPT":        true,
	"PERL5OPT":       true,
}

// forbiddenOverrideEnvPrefixes 列出禁止外部插件通过 env 或 tempDirEnvKey 覆写的高危注入前缀（大写）。
var forbiddenOverrideEnvPrefixes = []string{
	"LD_",
	"DYLD_",
	"BASH_FUNC_",
	"GIT_CONFIG_KEY_",
	"GIT_CONFIG_VALUE_",
}

// forbiddenOverrideEnvKeys 列出禁止外部插件通过显式覆盖注入的高危环境变量键（大写），
// 覆盖链接器、Shell、各语言解释器、Git 钩子、分页器/编辑器及基础宿主路径身份键。
var forbiddenOverrideEnvKeys = map[string]bool{
	"PATH":                      true,
	"PATHEXT":                   true,
	"COMSPEC":                   true,
	"HOME":                      true,
	"USER":                      true,
	"LOGNAME":                   true,
	"SHELL":                     true,
	"BASH_ENV":                  true,
	"ENV":                       true,
	"ZDOTDIR":                   true,
	"IFS":                       true,
	"PROMPT_COMMAND":            true,
	"CDPATH":                    true,
	"SHELLOPTS":                 true,
	"BASHOPTS":                  true,
	"PS4":                       true,
	"FPATH":                     true,
	"NODE_OPTIONS":              true,
	"NODE_PATH":                 true,
	"PYTHONSTARTUP":             true,
	"PYTHONPATH":                true,
	"PYTHONHOME":                true,
	"PYTHONUSERBASE":            true,
	"RUBYOPT":                   true,
	"RUBYLIB":                   true,
	"PERL5OPT":                  true,
	"PERL5LIB":                  true,
	"PERLLIB":                   true,
	"GOFLAGS":                   true,
	"GOENV":                     true,
	"JAVA_TOOL_OPTIONS":         true,
	"_JAVA_OPTIONS":             true,
	"JDK_JAVA_OPTIONS":          true,
	"DOTNET_STARTUP_HOOKS":      true,
	"RUSTFLAGS":                 true,
	"CARGO_BUILD_RUSTC_WRAPPER": true,
	"GIT_SSH_COMMAND":           true,
	"GIT_SSH":                   true,
	"GIT_EXEC_PATH":             true,
	"GIT_EXTERNAL_DIFF":         true,
	"GIT_PAGER":                 true,
	"GIT_EDITOR":                true,
	"GIT_SEQUENCE_EDITOR":       true,
	"GIT_ASKPASS":               true,
	"GIT_PROXY_COMMAND":         true,
	"GIT_TEMPLATE_DIR":          true,
	"GIT_CONFIG":                true,
	"GIT_CONFIG_GLOBAL":         true,
	"GIT_CONFIG_SYSTEM":         true,
	"GIT_CONFIG_PARAMETERS":     true,
	"GIT_CONFIG_COUNT":          true,
	"SSH_ASKPASS":               true,
	"PAGER":                     true,
	"LESSOPEN":                  true,
	"LESSCLOSE":                 true,
	"EDITOR":                    true,
	"VISUAL":                    true,
	"BROWSER":                   true,
}

// IsStrippedInheritedEnvKey 大小写不敏感判断宿主继承环境变量是否应在启动外部插件前剥离。
// 仅拦截动态链接器与 Shell/解释器注入键，保留 PATH/HOME/USER/SHELL/LOGNAME 等常规用户环境。
func IsStrippedInheritedEnvKey(key string) bool {
	upper := strings.ToUpper(strings.TrimSpace(key))
	if upper == "" {
		return false
	}
	for _, prefix := range strippedInheritedEnvPrefixes {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	return strippedInheritedEnvKeys[upper]
}

// IsForbiddenOverrideEnvKey 大小写不敏感判断外部插件主动提供的环境变量键是否属于禁止覆写的高危键。
// 空键名及所有链接器、Shell、解释器、Git 配置与宿主身份/路径覆盖键均返回 true。
func IsForbiddenOverrideEnvKey(key string) bool {
	upper := strings.ToUpper(strings.TrimSpace(key))
	if upper == "" {
		return true
	}
	for _, prefix := range forbiddenOverrideEnvPrefixes {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	return forbiddenOverrideEnvKeys[upper]
}

// HasEnvControlChar 报告字符串是否包含 ASCII 控制字符（< 0x20 或 0x7f），用于阻断键名或路径控制符注入。
func HasEnvControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// SetEnvCaseAware 按平台大小写规则向环境变量表写入键值对；在大小写不敏感平台先清除同义异形旧键。
func SetEnvCaseAware(env map[string]string, key, val string, caseInsensitive bool) {
	if env == nil {
		return
	}
	if caseInsensitive {
		for existing := range env {
			if existing != key && strings.EqualFold(existing, key) {
				delete(env, existing)
			}
		}
	}
	env[key] = val
}
