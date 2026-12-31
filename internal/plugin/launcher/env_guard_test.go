// env_guard_test.go 校验宿主继承环境净化与外部插件覆写封禁双谓词、控制字符拦截及大小写写表语义。
package launcher

import (
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	pluginhost "plume/internal/plugin/host"
)

func TestEnvGuardDualPredicatesAndControlChars(t *testing.T) {
	// 1. IsStrippedInheritedEnvKey：剥离 3 类注入前缀与 10 个高危键，但必须放行宿主 PATH/HOME/USER/SHELL/LOGNAME。
	stripped := []string{
		"DYLD_INSERT_LIBRARIES", "dyld_library_path",
		"LD_PRELOAD", "ld_audit",
		"BASH_FUNC_ls%%", "bash_func_x%%",
		"NODE_OPTIONS", "node_options",
		"BASH_ENV", "ENV", "IFS",
		"PROMPT_COMMAND", "CDPATH", "ZDOTDIR",
		"PYTHONSTARTUP", "RUBYOPT", "PERL5OPT",
	}
	for _, k := range stripped {
		if !IsStrippedInheritedEnvKey(k) {
			t.Fatalf("IsStrippedInheritedEnvKey(%q) = false, want true", k)
		}
	}
	preservedHostKeys := []string{
		"PATH", "HOME", "USER", "SHELL", "LOGNAME",
		"path", "home", "APP_MODE", "RUSTFLAGS", "PAGER", "",
	}
	for _, k := range preservedHostKeys {
		if IsStrippedInheritedEnvKey(k) {
			t.Fatalf("IsStrippedInheritedEnvKey(%q) = true, want false", k)
		}
	}

	// 2. IsForbiddenOverrideEnvKey：拦截空键、5 类高危前缀与含 PATH/HOME/LOGNAME/RUSTFLAGS/PAGER 等全部禁止覆写键。
	forbidden := []string{
		"", "   ",
		"LD_PRELOAD", "dyld_insert_libraries", "BASH_FUNC_foo%%",
		"GIT_CONFIG_KEY_0", "git_config_value_0",
		"PATH", "PATHEXT", "COMSPEC", "HOME", "USER", "LOGNAME", "SHELL",
		"RUSTFLAGS", "CARGO_BUILD_RUSTC_WRAPPER",
		"PAGER", "EDITOR", "VISUAL", "BROWSER",
		"NODE_OPTIONS", "GOFLAGS", "GIT_SSH_COMMAND", "LESSOPEN",
	}
	for _, k := range forbidden {
		if !IsForbiddenOverrideEnvKey(k) {
			t.Fatalf("IsForbiddenOverrideEnvKey(%q) = false, want true", k)
		}
	}
	if IsForbiddenOverrideEnvKey("APP_MODE") || IsForbiddenOverrideEnvKey("CUSTOM_TOKEN") {
		t.Fatal("IsForbiddenOverrideEnvKey rejected benign app env keys")
	}

	// 3. HasEnvControlChar 拦截所有 ASCII 控制字符（含 \n/\r/\x1b/\x00/\x7f）并放行普通键值。
	for _, bad := range []string{"BAD\nKEY", "BAD\rKEY", "BAD\x1bKEY", "BAD\x00KEY", "BAD\x7fKEY"} {
		if !HasEnvControlChar(bad) {
			t.Fatalf("HasEnvControlChar(%q) = false, want true", bad)
		}
	}
	for _, ok := range []string{"APP_MODE", "PATH", "/usr/local/bin", "中文值"} {
		if HasEnvControlChar(ok) {
			t.Fatalf("HasEnvControlChar(%q) = true, want false", ok)
		}
	}

	// 4. SetEnvCaseAware 在大小写不敏感模式去重旧键，在大小写敏感模式保留独立键。
	winEnv := map[string]string{"Path": "C:\\Windows"}
	SetEnvCaseAware(winEnv, "PATH", "C:\\Bin", true)
	if len(winEnv) != 1 || winEnv["PATH"] != "C:\\Bin" {
		t.Fatalf("case-insensitive SetEnvCaseAware failed: %+v", winEnv)
	}
	unixEnv := map[string]string{"foo": "1"}
	SetEnvCaseAware(unixEnv, "FOO", "2", false)
	if len(unixEnv) != 2 || unixEnv["foo"] != "1" || unixEnv["FOO"] != "2" {
		t.Fatalf("case-sensitive SetEnvCaseAware failed: %+v", unixEnv)
	}
}

func TestBuildEnvPreservesHostIdentityAndStripsInjectionKeys(t *testing.T) {
	baseEnv := []string{
		"PATH=/usr/local/bin:/usr/bin",
		"HOME=/Users/tester",
		"USER=tester",
		"SHELL=/bin/zsh",
		"LOGNAME=tester",
		"DYLD_INSERT_LIBRARIES=/tmp/evil.dylib",
		"LD_PRELOAD=/tmp/evil.so",
		"BASH_FUNC_ls%%=() { id; }",
		"NODE_OPTIONS=--require=/tmp/pwn.js",
		"BAD\nKEY=1",
	}
	out := buildEnv(
		baseEnv,
		nil,
		pluginhost.VerifiedImage{PluginID: "com.example.demo", Generation: "gen-1"},
		pluginhost.LaunchPolicy{PluginID: "com.example.demo", Locale: "en"},
		"/tmp/plugin-tmp",
		"/tmp/plugin-data",
		false,
	)
	got := make(map[string]string, len(out))
	for _, kv := range out {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			t.Fatalf("malformed env entry %q", kv)
		}
		got[k] = v
	}
	for k, want := range map[string]string{
		"PATH":                    "/usr/local/bin:/usr/bin",
		"HOME":                    "/Users/tester",
		"USER":                    "tester",
		"SHELL":                   "/bin/zsh",
		"LOGNAME":                 "tester",
		pluginapi.EnvPluginLocale: "en",
		envPlumePluginID:          "com.example.demo",
		envPlumeTempDir:           "/tmp/plugin-tmp",
		envPlumePluginDataDir:     "/tmp/plugin-data",
	} {
		if got[k] != want {
			t.Fatalf("env[%q] = %q, want %q", k, got[k], want)
		}
	}
	for _, stripped := range []string{"DYLD_INSERT_LIBRARIES", "LD_PRELOAD", "BASH_FUNC_ls%%", "NODE_OPTIONS", "BAD\nKEY"} {
		if _, exists := got[stripped]; exists {
			t.Fatalf("stripped or invalid key %q leaked into plugin env", stripped)
		}
	}
}
