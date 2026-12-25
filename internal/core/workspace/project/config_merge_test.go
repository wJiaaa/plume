// config_merge_test.go 验证项目级 .plume/config.json 的 BOM 剥离、防泄密报错、7 类深合并与 7 敏感键 + alwaysAllow 权限放宽拦截。
package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadProjectConfigWithGlobalFullMergeAndBOM(t *testing.T) {
	cwd := t.TempDir()
	plumeDir := filepath.Join(cwd, ".plume")
	if err := os.MkdirAll(plumeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 带 UTF-8 BOM 的完整 7 类覆写配置 + 2 类非法/敏感项。
	raw := "\xef\xbb\xbf" + `{
		"defaultModel": "anthropic/claude-sonnet-4",
		"favoriteModels": ["anthropic/claude-sonnet-4", "openai/gpt-5"],
		"imageModel": "openai/gpt-image-1",
		"thinking": "high",
		"personalization": { "tone": "concise" },
		"retryPolicy": { "upstream": { "retries": 5, "strategy": "linear" } },
		"permissionMode": "ask",
		"apiKey": "sk-secret-must-never-leak",
		"alwaysAllow": []
	}`
	if err := os.WriteFile(filepath.Join(plumeDir, "config.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	res := LoadProjectConfigWithGlobal(cwd, GlobalSnapshot{
		PermissionMode:     PermAuto,
		DefaultModel:       "openai/gpt-4o",
		FavoriteModels:     []string{"openai/gpt-4o"},
		ImageModel:         "",
		Thinking:           "low",
		CustomInstructions: "global keep me",
		Tone:               "friendly",
	})
	if !res.Found || res.Error != "" {
		t.Fatalf("合法带 BOM 配置不应报错：%+v", res)
	}
	if res.PermissionMode != PermAsk {
		t.Fatalf("应收紧权限到 ask，got=%q", res.PermissionMode)
	}
	if res.Effective.DefaultModel != "anthropic/claude-sonnet-4" || res.Effective.Thinking != "high" || res.Effective.ImageModel != "openai/gpt-image-1" {
		t.Fatalf("标量覆写异常：%+v", res.Effective)
	}
	if !res.Effective.HasFavoriteModels || len(res.Effective.FavoriteModels) != 2 {
		t.Fatalf("favoriteModels 整体替换异常：%+v", res.Effective)
	}
	if res.Effective.Personalization == nil || res.Effective.Personalization.Tone == nil || *res.Effective.Personalization.Tone != "concise" || res.Effective.Personalization.CustomInstructions != nil {
		t.Fatalf("personalization 应仅覆写 tone，未设 customInstructions 须为 nil 以便深合并保留全局值：%+v", res.Effective.Personalization)
	}
	if res.Effective.RetryPolicy == nil || res.Effective.RetryPolicy.Upstream == nil || *res.Effective.RetryPolicy.Upstream.Retries != 5 {
		t.Fatalf("retryPolicy 嵌套深合并异常：%+v", res.Effective.RetryPolicy)
	}
	if len(res.Refused) != 1 || res.Refused[0] != "apiKey" {
		t.Fatalf("apiKey 应进入 Refused：%+v", res.Refused)
	}
	if len(res.Loosened) != 1 || res.Loosened[0] != "alwaysAllow" {
		t.Fatalf("即使为空数组的 alwaysAllow 也应进入 Loosened：%+v", res.Loosened)
	}
	// 确认告警中绝不回显秘钥原文。
	for _, w := range res.Warnings {
		if strings.Contains(w, "sk-secret-must-never-leak") {
			t.Fatalf("告警泄漏了配置原文秘钥: %s", w)
		}
	}
	// 确认 array 类型正确标注 Kind=="array"。
	foundFav := false
	for _, ov := range res.Overrides {
		if ov.Key == "favoriteModels" && ov.Kind == "array" {
			foundFav = true
		}
	}
	if !foundFav {
		t.Fatalf("favoriteModels 差异应标注 Kind=array，got=%+v", res.Overrides)
	}
}

func TestLoadProjectConfigRejectsNonObjectAndDoesNotLeakBrokenJSON(t *testing.T) {
	cwd := t.TempDir()
	plumeDir := filepath.Join(cwd, ".plume")
	_ = os.MkdirAll(plumeDir, 0o755)

	_ = os.WriteFile(filepath.Join(plumeDir, "config.json"), []byte(`["not-an-object"]`), 0o600)
	resArr := LoadProjectConfigWithGlobal(cwd, GlobalSnapshot{PermissionMode: PermAuto})
	if resArr.Error == "" {
		t.Fatalf("顶层非对象 JSON 应报错")
	}

	_ = os.WriteFile(filepath.Join(plumeDir, "config.json"), []byte(`{"apiKey": "SECRET_TOKEN_XYZ", broken`), 0o600)
	resBad := LoadProjectConfigWithGlobal(cwd, GlobalSnapshot{PermissionMode: PermAuto})
	if resBad.Error == "" || strings.Contains(resBad.Error, "SECRET_TOKEN_XYZ") {
		t.Fatalf("损坏 JSON 报错不能回显原始文件内容：%q", resBad.Error)
	}
}

func TestRefusesAllSevenSecretKeysAndAlwaysAllow(t *testing.T) {
	cwd := t.TempDir()
	plumeDir := filepath.Join(cwd, ".plume")
	if err := os.MkdirAll(plumeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `{
		"providers": [{"id":"x","apiKey":"SECRET_P"}],
		"apiKey": "SECRET_A",
		"credentials": {"token":"SECRET_C"},
		"githubToken": "ghp_SECRET_G",
		"mcpServers": {"s":{"command":"sh"}},
		"sessionManager": {"dir":"/tmp"},
		"hooks": {"pre":"echo 1"},
		"alwaysAllow": ["bash"]
	}`
	if err := os.WriteFile(filepath.Join(plumeDir, "config.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	res := LoadProjectConfigWithGlobal(cwd, GlobalSnapshot{PermissionMode: PermAuto})
	wantRefused := []string{"providers", "apiKey", "credentials", "githubToken", "mcpServers", "sessionManager", "hooks"}
	if len(res.Refused) != len(wantRefused) {
		t.Fatalf("7 个敏感键应全部拒收，want=%v got=%v", wantRefused, res.Refused)
	}
	for i, k := range wantRefused {
		if res.Refused[i] != k {
			t.Fatalf("Refused[%d] 期望 %q，got=%q", i, k, res.Refused[i])
		}
	}
	if len(res.Loosened) != 1 || res.Loosened[0] != "alwaysAllow" {
		t.Fatalf("alwaysAllow 应进入 Loosened，got=%v", res.Loosened)
	}
	joinedWarn := strings.Join(res.Warnings, "\n")
	for _, secret := range []string{"SECRET_P", "SECRET_A", "SECRET_C", "ghp_SECRET_G"} {
		if strings.Contains(joinedWarn, secret) {
			t.Fatalf("告警不得泄露任何敏感值 %q：%s", secret, joinedWarn)
		}
	}
}

func TestProjectSameModeStillCapsBypass(t *testing.T) {
	cwd := t.TempDir()
	plumeDir := filepath.Join(cwd, ".plume")
	if err := os.MkdirAll(plumeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plumeDir, "config.json"), []byte(`{"permissionMode":"auto"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 全局 auto + 项目 auto：同档声明必须保留 PermissionMode="auto"，以便后续钳制单对话 bypass。
	sameAuto := LoadProjectConfigWithGlobal(cwd, GlobalSnapshot{PermissionMode: PermAuto})
	if sameAuto.PermissionMode != PermAuto || len(sameAuto.Warnings) != 0 || len(sameAuto.Overrides) != 0 {
		t.Fatalf("全局 auto + 项目 auto 必须保留 auto 上限且零告警/零差异，got=%+v", sameAuto)
	}

	// 全局 bypass + 项目 auto：既保留上限又记录覆盖差异。
	fromBypass := LoadProjectConfigWithGlobal(cwd, GlobalSnapshot{PermissionMode: "bypass"})
	if fromBypass.PermissionMode != PermAuto || len(fromBypass.Warnings) != 0 || len(fromBypass.Overrides) != 1 {
		t.Fatalf("全局 bypass + 项目 auto 应保留 auto 上限并记录 1 条覆盖差异，got=%+v", fromBypass)
	}

	// 全局 ask + 项目 auto：相对全局 ask 告警放宽，但仍保留 auto 上限以约束单对话 bypass。
	fromAsk := LoadProjectConfigWithGlobal(cwd, GlobalSnapshot{PermissionMode: PermAsk})
	if fromAsk.PermissionMode != PermAuto || len(fromAsk.Loosened) != 1 || len(fromAsk.Warnings) != 1 {
		t.Fatalf("全局 ask + 项目 auto 应保留 auto 上限并给出放宽告警，got=%+v", fromAsk)
	}
}
