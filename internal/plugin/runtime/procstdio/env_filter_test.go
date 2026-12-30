// env_filter_test.go 校验 procstdio 对 BASH_FUNC_*、GIT_CONFIG_* 及高危注入键的大小写不敏感阻断。
package procstdio

import (
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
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
	}
	for _, key := range blocked {
		if !isDangerousEnvKey(key) {
			t.Fatalf("isDangerousEnvKey(%q) = false, want true", key)
		}
		_, err := buildSpawnEnv(map[string]string{"PATH": "/usr/bin"}, nil, map[string]string{key: "evil"}, "", "", false)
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
