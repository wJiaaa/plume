package workspace

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSecretListsStayWriteProtected(t *testing.T) {
	protected := HostProtectedPaths()
	for _, dir := range protected.SecretHomeDirs {
		if !slices.Contains(protected.HomeDirs, dir) {
			t.Errorf("%s 不许读，就更不许写，也要列在 HomeDirs 里", dir)
		}
	}
	data := t.TempDir()
	for _, rel := range dataDirSecretFiles {
		path := filepath.Join(data, filepath.FromSlash(strings.ReplaceAll(rel, "*", "vendor.demo")))
		if !IsDataDirSecretPath(data, path) {
			t.Errorf("%s 应同时被文件工具当成密钥", rel)
		}
	}
	for _, rel := range []string{"preferences.json", "mcp/readme.md", "plugin-data/vendor.demo/store.json", "xsettings.json", "settings.json.d/a"} {
		if IsDataDirSecretPath(data, filepath.Join(data, filepath.FromSlash(rel))) {
			t.Errorf("%s 不是密钥文件", rel)
		}
	}
}

func TestMixedConfigsAreHiddenOnlyWhenTheyHoldSecrets(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, tc := range []struct {
		rel, body string
		hidden    bool
	}{
		{".npmrc", "//registry.example.com/:_authToken=npm_x\n", true},
		{".npmrc", "registry=https://a.example.com\n_auth = \"dXNlcjpwYXNz\"\n", true},
		{".npmrc", "//registry.example.com/:_password=cGFzcw==\n", true},
		{".npmrc", "//registry.example.com/:_authToken=${NPM_TOKEN}\nregistry=https://a.example.com\n", false},
		{".npmrc", "# //registry.example.com/:_authToken=old\n;_auth=old\nalways-auth=true\n", false},
		{".docker/config.json", `{"auths":{"r.example.com":{"auth":"dXNlcjpwYXNz"}}}`, true},
		{".docker/config.json", `{"auths":{"r.example.com":{"identitytoken": "x"}}}`, true},
		{".docker/config.json", `{"auths":{"r.example.com":{}},"credsStore":"osxkeychain","currentContext":"colima"}`, false},
		{".config/gh/hosts.yml", "github.com:\n    oauth_token: gho_x\n    user: a\n", true},
		{".config/gh/hosts.yml", "github.com:\n    user: a\n    git_protocol: ssh\n", false},
	} {
		path := filepath.Join(home, filepath.FromSlash(tc.rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := slices.Contains(SandboxSecretReads("").Files, path); got != tc.hidden {
			t.Errorf("%s 内容为 %q 时，藏起来=%v，期望=%v", tc.rel, tc.body, got, tc.hidden)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if slices.Contains(SandboxSecretReads("").Files, path) {
			t.Errorf("%s 不存在时没有东西可藏", tc.rel)
		}
	}
}

func TestPublicNpmrcDropsAccountsAndTokens(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	body := "registry=https://a.example.com/\n@team:registry=https://b.example.com/\n//b.example.com/:_authToken=npm_x\n" +
		"//b.example.com/:username=me\n//b.example.com/:_password=cGFzcw==\n_auth=abc\n# _auth 说明\nproxy=http://127.0.0.1:7890\nstrict-ssl=true"
	if err := os.WriteFile(filepath.Join(home, ".npmrc"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := PublicNpmrc()
	want := "registry=https://a.example.com/\n@team:registry=https://b.example.com/\n# _auth 说明\nproxy=http://127.0.0.1:7890\nstrict-ssl=true"
	if err != nil || string(got) != want {
		t.Fatalf("公开设置应原样保留、账号和令牌去掉：%v\n%s", err, got)
	}
}
