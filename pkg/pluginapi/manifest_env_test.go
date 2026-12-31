// manifest_env_test.go 验证清单 env（插件启动时需要的密钥类环境变量名）的解码、往返和非法值拦截。
package pluginapi

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"testing"
)

func TestParseManifestEnvRoundTrip(t *testing.T) {
	m := baseManifestForSlotTest(nil)
	m.Env = []string{"OPENAI_API_KEY", "github_token", "_X1"}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	parsed, err := ParseManifest(raw)
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	if !reflect.DeepEqual(parsed.Env, m.Env) {
		t.Fatalf("env = %v, want %v", parsed.Env, m.Env)
	}
}

func TestParseManifestRejectsInvalidEnv(t *testing.T) {
	tooMany := make([]any, MaxEnvPerManifest+1)
	for i := range tooMany {
		tooMany[i] = "KEY_" + strconv.Itoa(i)
	}
	cases := map[string]any{
		"empty name":      []any{""},
		"starts with num": []any{"1KEY"},
		"assignment":      []any{"KEY=value"},
		"wildcard":        []any{"AWS_*"},
		"duplicate":       []any{"API_KEY", "API_KEY"},
		"too many":        tooMany,
		"not an array":    "API_KEY",
		"not strings":     []any{1},
	}
	base, err := json.Marshal(baseManifestForSlotTest(nil))
	if err != nil {
		t.Fatal(err)
	}
	for name, env := range cases {
		t.Run(name, func(t *testing.T) {
			var top map[string]any
			if err := json.Unmarshal(base, &top); err != nil {
				t.Fatal(err)
			}
			top["env"] = env
			raw, err := json.Marshal(top)
			if err != nil {
				t.Fatal(err)
			}
			var perr *Error
			if _, err := ParseManifest(raw); !errors.As(err, &perr) || perr.Code != CodeInvalidManifest {
				t.Fatalf("expected invalid_manifest, got %v", err)
			}
		})
	}
}
