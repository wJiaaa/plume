package magpie

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupAndRead(t *testing.T) {
	dataDir := t.TempDir()
	if err := Setup(dataDir); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(CredentialsPath(dataDir))
	if err != nil || info.Mode().Perm() != 0o600 {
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
