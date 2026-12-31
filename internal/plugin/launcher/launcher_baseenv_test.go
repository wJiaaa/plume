// launcher_baseenv_test.go 验证 Launcher 注入自定义 BaseEnv 时生效且仍强制经过敏感键净化与回环 NO_PROXY 硬化。
package launcher

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	pluginhost "plume/internal/plugin/host"
)

func TestLauncherCustomBaseEnvInjectedAndSanitized(t *testing.T) {
	probeBin := buildProbeBytes(t)
	stagedBin := stageProbeCopy(t, probeBin)
	tempDir := t.TempDir()

	var ctxSeen bool
	l := &Launcher{
		BaseEnv: func(ctx context.Context) []string {
			ctxSeen = ctx != nil
			return []string{
				probeModeEnv + "=inspect",
				"PATH=/custom/login/bin:/usr/bin",
				"HTTPS_PROXY=http://login-proxy.example.com:8080",
				"LOGIN_SHELL_API_KEY=from-login-shell",
				"DYLD_INSERT_LIBRARIES=/evil/injected.dylib",
				"LD_PRELOAD=/evil/injected.so",
				"NODE_OPTIONS=--require=/evil/preload.js",
				"BASH_ENV=/evil/bash_env.sh",
				"no_proxy=corp.example.com",
				"PLUME_PLUGIN_ID=spoofed.plugin",
			}
		},
	}

	child, err := l.Launch(context.Background(), pluginhost.VerifiedImage{
		PluginID:   "com.plumeai.acp",
		Generation: "g-baseenv",
		Runtime:    pluginapi.RuntimeNativeBin,
		StagedPath: stagedBin,
	}, pluginhost.LaunchPolicy{
		PluginID:   "com.plumeai.acp",
		Generation: "g-baseenv",
		Runtime:    pluginapi.RuntimeNativeBin,
		TempDir:    tempDir,
		Locale:     "zh-Hans",
	})
	if err != nil {
		t.Fatalf("Launcher with custom BaseEnv failed: %v", err)
	}
	outBytes, _ := io.ReadAll(child.Stdout())
	errBytes, _ := io.ReadAll(child.Stderr())
	if waitErr := child.Wait(); waitErr != nil {
		t.Fatalf("probe exited with error: %v stderr=%s", waitErr, string(errBytes))
	}
	if !ctxSeen {
		t.Fatal("expected BaseEnv to receive non-nil context")
	}

	var rep struct {
		Env []string `json:"env"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(outBytes), &rep); err != nil {
		t.Fatalf("parse probe output failed: %v raw=%q", err, string(outBytes))
	}
	kv := make(map[string]string, len(rep.Env))
	for _, entry := range rep.Env {
		if k, v, ok := strings.Cut(entry, "="); ok {
			if k == "no_proxy" {
				t.Fatal("lowercase no_proxy must be stripped even with custom BaseEnv")
			}
			kv[k] = v
		}
	}
	if kv["PATH"] != "/custom/login/bin:/usr/bin" ||
		kv["HTTPS_PROXY"] != "http://login-proxy.example.com:8080" ||
		kv["LOGIN_SHELL_API_KEY"] != "from-login-shell" {
		t.Fatalf("custom BaseEnv variables were not propagated: %v", kv)
	}
	for _, forbidden := range []string{"DYLD_INSERT_LIBRARIES", "LD_PRELOAD", "NODE_OPTIONS", "BASH_ENV"} {
		if _, exists := kv[forbidden]; exists {
			t.Fatalf("dangerous key %q from custom BaseEnv must still be stripped", forbidden)
		}
	}
	noProxyNorm := "," + strings.ToLower(kv["NO_PROXY"]) + ","
	for _, want := range []string{"corp.example.com", "127.0.0.1", "localhost", "::1"} {
		if !strings.Contains(noProxyNorm, ","+want+",") {
			t.Fatalf("NO_PROXY=%q missing %q", kv["NO_PROXY"], want)
		}
	}
	if kv[envPlumePluginID] != "com.plumeai.acp" {
		t.Fatalf("host PLUME_PLUGIN_ID must override spoofed value, got %q", kv[envPlumePluginID])
	}
}

func TestLauncherWithholdsEnvFromEverySource(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("用 Shell 脚本充当插件程序")
	}
	t.Setenv("LAUNCHER_TEST_API_KEY", "must-not-leak")
	staged := filepath.Join(t.TempDir(), "plugin")
	if err := os.WriteFile(staged, []byte("#!/bin/sh\nexec /usr/bin/env\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, baseEnv := range map[string]func(context.Context) []string{
		"注入的登录环境":     func(context.Context) []string { return []string{"LAUNCHER_TEST_API_KEY=x", "KEEP_ME=1"} },
		"注入为空时回退系统环境": func(context.Context) []string { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			var seen pluginhost.LaunchPolicy
			l := &Launcher{BaseEnv: baseEnv, WithholdEnv: func(policy pluginhost.LaunchPolicy) func(string) bool {
				seen = policy
				return func(name string) bool { return name == "LAUNCHER_TEST_API_KEY" }
			}}
			child, err := l.Launch(context.Background(), pluginhost.VerifiedImage{StagedPath: staged}, pluginhost.LaunchPolicy{
				PluginID: "vendor.tool", Origin: pluginhost.OriginLocal, DeclaredEnv: []string{"ACME_API_KEY"}, TempDir: t.TempDir(),
			})
			if err != nil {
				t.Fatal(err)
			}
			out, _ := io.ReadAll(child.Stdout())
			if err := child.Wait(); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(out), "LAUNCHER_TEST_API_KEY") || !strings.Contains(string(out), "PLUME_PLUGIN_ID=vendor.tool") {
				t.Fatalf("要扣下的变量不能传给插件：%s", out)
			}
			if seen.Origin != pluginhost.OriginLocal || len(seen.DeclaredEnv) != 1 {
				t.Fatalf("判断函数应拿到插件的来源和声明：%+v", seen)
			}
		})
	}
}
