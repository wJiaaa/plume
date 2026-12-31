// env_filter_test.go 校验 procstdio 对高危覆写环境变量键（含控制字符键名）的大小写不敏感阻断。
package procstdio

import (
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	pluginlauncher "plume/internal/plugin/launcher"
)

func TestDangerousEnvRejectsBashFuncAndGitConfigKeys(t *testing.T) {
	blocked := []string{
		"BASH_FUNC_ls%%",
		"bash_func_x%%",
		"LD_AUDIT",
		"dyld_insert_libraries",
		"GIT_EXEC_PATH",
		"GIT_SSH_COMMAND",
		"GIT_EXTERNAL_DIFF",
		"GIT_CONFIG_PARAMETERS",
		"GIT_CONFIG_KEY_0",
		"GIT_CONFIG_VALUE_0",
		"NODE_OPTIONS",
		"PYTHONSTARTUP",
		"LESSOPEN",
		"LOGNAME",
		"logname",
		"RUSTFLAGS",
		"CARGO_BUILD_RUSTC_WRAPPER",
		"PAGER",
		"EDITOR",
		"VISUAL",
		"BROWSER",
	}
	for _, key := range blocked {
		if !pluginlauncher.IsForbiddenOverrideEnvKey(key) {
			t.Fatalf("IsForbiddenOverrideEnvKey(%q) = false, want true", key)
		}
		_, err := buildSpawnEnv(map[string]string{"PATH": "/usr/bin"}, nil, map[string]string{key: "evil"}, "", "", false)
		assertErrCode(t, err, pluginapi.CodeInvalidArgument)
	}

	// 键名含控制字符（\n/\r/\x1b）必须返回 CodeInvalidArgument。
	for _, badKey := range []string{"BAD\nKEY", "BAD\rKEY", "BAD\x1bKEY"} {
		_, err := buildSpawnEnv(map[string]string{"PATH": "/usr/bin"}, nil, map[string]string{badKey: "v"}, "", "", false)
		assertErrCode(t, err, pluginapi.CodeInvalidArgument)
	}

	// TempDirEnvKey 同样必须拦截新增的 7 个高危覆写键。
	for _, key := range []string{"LOGNAME", "RUSTFLAGS", "CARGO_BUILD_RUSTC_WRAPPER", "PAGER", "EDITOR", "VISUAL", "BROWSER"} {
		err := validateSpawnArgsAndModes(SpawnRequest{Binary: "echo", TempDir: true, TempDirEnvKey: key})
		assertErrCode(t, err, pluginapi.CodeInvalidArgument)
	}

	env, err := buildSpawnEnv(map[string]string{"PATH": "/usr/bin"}, nil, map[string]string{"APP_FLAG": "on"}, "", "", false)
	if err != nil {
		t.Fatalf("normal app env rejected: %v", err)
	}
	found := false
	for _, kv := range env {
		if kv == "APP_FLAG=on" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected APP_FLAG=on in spawn env: %v", env)
	}
}
