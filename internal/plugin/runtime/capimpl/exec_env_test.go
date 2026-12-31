// exec_env_test.go 校验 process.exec 环境变量过滤：阻断链接器/Shell/Git/运行时注入键并保留正常业务变量。
package capimpl

import (
	"strings"
	"testing"
)

func TestAppendPluginEnvStripsDangerousKeysAndPreservesAppEnv(t *testing.T) {
	base := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/safe/home",
		"EXISTING=old",
	}
	extra := map[string]string{
		"PATH":                       "/tmp/evil",
		"path":                       "/tmp/evil-lower",
		"HOME":                       "/tmp/fake-home",
		"SHELL":                      "/tmp/evil-sh",
		"LD_AUDIT":                   "/tmp/audit.so",
		"ld_preload":                 "/tmp/preload.so",
		"DYLD_INSERT_LIBRARIES":      "/tmp/inject.dylib",
		"dyld_fallback_library_path": "/tmp/dylibs",
		"BASH_FUNC_ls%%":             "() { id; }",
		"bash_func_x%%":              "() { id; }",
		"BASH_ENV":                   "/tmp/rc",
		"ENV":                        "/tmp/env",
		"IFS":                        "/",
		"PROMPT_COMMAND":             "id",
		"ZDOTDIR":                    "/tmp/zdot",
		"GIT_EXEC_PATH":              "/tmp/git-evil",
		"git_ssh_command":            "sh -c evil",
		"GIT_EXTERNAL_DIFF":          "/tmp/diff-evil",
		"GIT_CONFIG_PARAMETERS":      "'core.fsmonitor=/tmp/pwn'",
		"GIT_CONFIG_KEY_0":           "core.sshCommand",
		"GIT_CONFIG_VALUE_0":         "/tmp/pwn",
		"NODE_OPTIONS":               "--require=/tmp/pwn.js",
		"PYTHONSTARTUP":              "/tmp/pwn.py",
		"PYTHONPATH":                 "/tmp/pylib",
		"RUBYOPT":                    "-r/tmp/pwn.rb",
		"PERL5OPT":                   "-M/tmp/pwn",
		"GOFLAGS":                    "-toolexec=/tmp/pwn",
		"LESSOPEN":                   "|/tmp/pwn %s",
		"LOGNAME":                    "root",
		"RUSTFLAGS":                  "-C linker=/tmp/pwn",
		"CARGO_BUILD_RUSTC_WRAPPER":  "/tmp/pwn",
		"PAGER":                      "/tmp/pwn",
		"EDITOR":                     "/tmp/pwn",
		"VISUAL":                     "/tmp/pwn",
		"BROWSER":                    "/tmp/pwn",
		"BAD\nKEY":                   "val",
		" SPACED ":                   "val",
		"NUL_VAL":                    "abc\x00def",
		"FOO":                        "bar",
		"APP_MODE":                   "staging",
		"EXISTING":                   "updated",
	}

	got := appendPluginEnv(base, extra)
	envMap := make(map[string]string, len(got))
	for _, entry := range got {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			t.Fatalf("malformed env entry %q", entry)
		}
		envMap[k] = v
	}

	if envMap["PATH"] != "/usr/bin:/bin" {
		t.Fatalf("PATH must not be overwritten, got %q", envMap["PATH"])
	}
	if envMap["HOME"] != "/safe/home" {
		t.Fatalf("HOME must not be overwritten, got %q", envMap["HOME"])
	}
	if envMap["FOO"] != "bar" || envMap["APP_MODE"] != "staging" || envMap["EXISTING"] != "updated" {
		t.Fatalf("legitimate app env vars were not preserved/updated: %+v", envMap)
	}

	blocked := []string{
		"path", "SHELL", "LD_AUDIT", "ld_preload", "DYLD_INSERT_LIBRARIES",
		"dyld_fallback_library_path", "BASH_FUNC_ls%%", "bash_func_x%%",
		"BASH_ENV", "ENV", "IFS", "PROMPT_COMMAND", "ZDOTDIR",
		"GIT_EXEC_PATH", "git_ssh_command", "GIT_EXTERNAL_DIFF",
		"GIT_CONFIG_PARAMETERS", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0",
		"NODE_OPTIONS", "PYTHONSTARTUP", "PYTHONPATH", "RUBYOPT",
		"PERL5OPT", "GOFLAGS", "LESSOPEN",
		"LOGNAME", "RUSTFLAGS", "CARGO_BUILD_RUSTC_WRAPPER",
		"PAGER", "EDITOR", "VISUAL", "BROWSER",
		"BAD\nKEY", " SPACED ", "NUL_VAL",
	}
	for _, k := range blocked {
		if v, exists := envMap[k]; exists {
			t.Fatalf("dangerous or invalid env key %q leaked with value %q", k, v)
		}
	}
}
