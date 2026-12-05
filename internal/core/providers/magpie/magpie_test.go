package magpie

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSetupAndRead(t *testing.T) {
	dataDir := t.TempDir()
	if err := Setup(dataDir); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(CredentialsPath(dataDir))
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("credentials.json 应建成 0600：%v，%v", info, err)
	}
	script, err := os.ReadFile(filepath.Join(AgentDir(dataDir), "plume-mygo.agent.js"))
	if err != nil {
		t.Fatal(err)
	}
	// 临时目录不在家目录下，路径原样写进去。
	if !strings.Contains(string(script), `"config": "`+CredentialsPath(dataDir)+`"`) {
		t.Errorf("Agent 插件没写 credentials.json 的路径：%s", script)
	}
	gateway, err := Read(dataDir)
	if err != nil || gateway.Connected {
		t.Fatalf("空文件应是没接上：%+v，%v", gateway, err)
	}

	// Magpie 写过之后，Setup 不能把它盖掉。
	written := `{"magpie":{"baseUrl":"http://127.0.0.1:1","apiKey":"k","models":[{"id":"company/a","name":"A","context":400000},{"id":""},{"id":"b"}]},"defaultModel":"magpie/b"}`
	if err := os.WriteFile(CredentialsPath(dataDir), []byte(written), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Setup(dataDir); err != nil {
		t.Fatal(err)
	}
	gateway, err = Read(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if !gateway.Connected || gateway.APIKey != "k" || len(gateway.Models) != 2 || gateway.Models[1].Name != "b" || gateway.DefaultModel != "b" {
		t.Errorf("网关 %+v", gateway)
	}

	// 断开后只剩空块。
	os.WriteFile(CredentialsPath(dataDir), []byte(`{"magpie":{},"defaultModel":"other/x"}`), 0o600)
	if gateway, err := Read(dataDir); err != nil || gateway.Connected || gateway.DefaultModel != "" {
		t.Errorf("断开后 %+v，%v", gateway, err)
	}

	os.WriteFile(CredentialsPath(dataDir), []byte(`{"magpie":{"apiKey":"secret"`), 0o600)
	if _, err := Read(dataDir); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("读不懂时应报错且不带原文：%v", err)
	}
}

func TestWriteAndDisconnectPreservesUnknownKeys(t *testing.T) {
	dataDir := t.TempDir()
	if err := Setup(dataDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(CredentialsPath(dataDir), []byte(`{"extraKey":"keep-me","defaultModel":"magpie/old"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	disabled := false
	if err := Write(dataDir, Gateway{
		Name:         "My Magpie",
		Enabled:      &disabled,
		API:          "openai-responses",
		BaseURL:      "http://127.0.0.1:4321",
		APIKey:       "mg-key",
		Models:       []Model{{ID: "company/gpt-5", Name: "GPT-5", Context: 256000}},
		DefaultModel: "company/gpt-5",
	}); err != nil {
		t.Fatalf("Write failed: %v", err)
	}

	info, err := os.Stat(CredentialsPath(dataDir))
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("Write 后权限应保持 0600：%v %v", info, err)
	}
	gw, err := Read(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if !gw.Connected || gw.Name != "My Magpie" || gw.IsEnabled() || gw.API != "openai-responses" || gw.BaseURL != "http://127.0.0.1:4321" || gw.APIKey != "mg-key" || len(gw.Models) != 1 || gw.DefaultModel != "company/gpt-5" {
		t.Fatalf("Write 后读回不匹配：%+v", gw)
	}
	raw, _ := os.ReadFile(CredentialsPath(dataDir))
	if !strings.Contains(string(raw), `"extraKey": "keep-me"`) {
		t.Fatalf("Write 必须保留其他顶层键：%s", raw)
	}

	if err := Disconnect(dataDir); err != nil {
		t.Fatalf("Disconnect failed: %v", err)
	}
	gw, err = Read(dataDir)
	if err != nil || gw.Connected || gw.DefaultModel != "" {
		t.Fatalf("Disconnect 后应断开连接：%+v err=%v", gw, err)
	}
	raw, _ = os.ReadFile(CredentialsPath(dataDir))
	if !strings.Contains(string(raw), `"extraKey": "keep-me"`) || strings.Contains(string(raw), "mg-key") {
		t.Fatalf("Disconnect 应保留其他键并清掉凭证：%s", raw)
	}
}

func TestWritePreservesNestedUnknownKeysCRUDAndFetchModels(t *testing.T) {
	dataDir := t.TempDir()
	if err := Setup(dataDir); err != nil {
		t.Fatal(err)
	}
	seed := `{
  "topExtra": 42,
  "magpie": {
    "baseUrl": "http://127.0.0.1:4000",
    "apiKey": "orig-key",
    "customMeta": "keep-magpie-field",
    "models": [
      {"id": "acme/m1", "name": "M1", "context": 128000, "tier": "pro"}
    ]
  },
  "defaultModel": "magpie/acme/m1"
}`
	if err := os.WriteFile(CredentialsPath(dataDir), []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Update 修改名称、API 格式与 Key，无损保留 magpie 内部未知字段与模型上的 tier 字段。
	updated, err := Update(dataDir, func(gw *Gateway) error {
		gw.Name = "Corp Magpie"
		gw.API = "openai-chat"
		gw.APIKey = "new-key"
		return nil
	})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if updated.Name != "Corp Magpie" || updated.API != "openai-chat" || updated.APIKey != "new-key" {
		t.Fatalf("Update 结果不符：%+v", updated)
	}
	raw, _ := os.ReadFile(CredentialsPath(dataDir))
	for _, want := range []string{`"topExtra": 42`, `"customMeta": "keep-magpie-field"`, `"tier": "pro"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("Write 必须保留未知字段 %s，实际：\n%s", want, raw)
		}
	}

	// 2. UpsertModel 新增与重命名模型（重命名当前 defaultModel 时同步迁移）。
	gw, err := UpsertModel(dataDir, "", Model{ID: "acme/m2", Name: "M2", Context: 200000})
	if err != nil || len(gw.Models) != 2 {
		t.Fatalf("新增模型失败：err=%v models=%+v", err, gw.Models)
	}
	gw, err = UpsertModel(dataDir, "acme/m1", Model{ID: "acme/m1-v2", Name: "M1 V2", Context: 256000})
	if err != nil || gw.DefaultModel != "acme/m1-v2" {
		t.Fatalf("重命名模型应同步 DefaultModel：err=%v default=%q", err, gw.DefaultModel)
	}

	// 3. DeleteModels 删除模型。
	gw, err = DeleteModels(dataDir, []string{"acme/m2"})
	if err != nil || len(gw.Models) != 1 || gw.Models[0].ID != "acme/m1-v2" {
		t.Fatalf("删除模型失败：err=%v models=%+v", err, gw.Models)
	}

	// 4. FetchModels 拉取远端模型列表。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("x-api-key") != "new-key" {
			http.Error(w, "bad req", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "beta/model-b", "display_name": "Model B", "context_window": 128000},
				{"id": "alpha/model-a", "name": "Model A", "context_length": 64000},
			},
		})
	}))
	defer srv.Close()

	fetched, err := FetchModels(context.Background(), Gateway{BaseURL: srv.URL, APIKey: "new-key"}, srv.Client())
	if err != nil || len(fetched) != 2 || fetched[0].ID != "alpha/model-a" || fetched[1].Context != 128000 {
		t.Fatalf("FetchModels 解析异常：err=%v got=%+v", err, fetched)
	}
}

func TestAgentFilesRegisterResourcesAndReadRefresh(t *testing.T) {
	dataDir := t.TempDir()
	if err := Setup(dataDir); err != nil {
		t.Fatal(err)
	}
	scriptRaw, err := os.ReadFile(filepath.Join(AgentDir(dataDir), "plume-mygo.agent.js"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(scriptRaw)
	for _, want := range []string{`"globalPrompt":`, `"skills":`, `"mcp":`, `"mcpServers"`} {
		if !strings.Contains(script, want) {
			t.Fatalf("agentFiles 必须按 magpie-agent.ts 约定登记资源库 %s：\n%s", want, script)
		}
	}

	// 写入全局指令、技能与 mcp.json 后调用 RefreshResources 读取。
	if err := os.WriteFile(InstructionsPath(dataDir), []byte("始终使用简体中文回答。\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	skillPath := filepath.Join(SkillsDir(dataDir), "code-review", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skillPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skillPath, []byte("# Code Review\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(MCPConfigPath(dataDir), []byte(`{"mcpServers":{"gh":{"command":"npx","args":["mcp-gh"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	snap, err := RefreshResources(dataDir)
	if err != nil {
		t.Fatalf("RefreshResources failed: %v", err)
	}
	if !strings.Contains(snap.Instructions, "始终使用简体中文回答") || len(snap.SkillNames) != 1 || snap.SkillNames[0] != "code-review" || !snap.MCPPresent || snap.MCPServers["gh"] == nil {
		t.Fatalf("RefreshResources 结果不完整：%+v", snap)
	}
}
