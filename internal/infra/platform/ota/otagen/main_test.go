package main

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/infra/platform/ota"
)

func TestOTAGenKeygenPubkeyReleaseAndVerify(t *testing.T) {
	tmp := t.TempDir()
	privFile := filepath.Join(tmp, "ota.key")
	pubFile := filepath.Join(tmp, "ota.pub")

	var out, errOut bytes.Buffer
	if err := run([]string{"keygen", "-out-priv", privFile, "-out-pub", pubFile}, &out, &errOut); err != nil {
		t.Fatalf("keygen failed: %v", err)
	}
	pubRaw, err := os.ReadFile(pubFile)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := strings.TrimSpace(string(pubRaw))

	out.Reset()
	if err := run([]string{"pubkey", "-priv-file", privFile}, &out, &errOut); err != nil {
		t.Fatalf("pubkey failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != pubB64 {
		t.Fatalf("pubkey 派生结果与 keygen 不一致: got=%q want=%q", strings.TrimSpace(out.String()), pubB64)
	}

	// 构造两个版本高熵模拟二进制应用目录，确保全量包压缩后依然显著大于差分补丁。
	rng := rand.New(rand.NewPCG(2026, 17))
	shared := make([]byte, 512<<10)
	for i := range shared {
		shared[i] = byte(rng.Uint32())
	}
	v1Dir := filepath.Join(tmp, "v0.1.0")
	v2Dir := filepath.Join(tmp, "v0.1.1")
	for _, item := range []struct {
		dir, ver string
	}{
		{v1Dir, "0.1.0"},
		{v2Dir, "0.1.1"},
	} {
		if err := os.MkdirAll(item.dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(item.dir, "app.bin"), append(append([]byte(nil), shared...), []byte(item.ver)...), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// 先将 v0.1.0 打包并通过本地 mock GitHub Releases API 暴露，测试自动拉取历史正式版生成差分。
	ghDir := filepath.Join(tmp, "gh-assets")
	v1Archive := filepath.Join(ghDir, ota.FullArchiveFileName("0.1.0", "darwin", "arm64"))
	out.Reset()
	if err := run([]string{"package", "-src", v1Dir, "-out", v1Archive}, &out, &errOut); err != nil {
		t.Fatalf("package failed: %v", err)
	}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/wJiaaa/plume/releases":
			rels := []map[string]any{
				{
					"tag_name":   "v0.1.0",
					"draft":      false,
					"prerelease": false,
					"assets": []map[string]any{
						{
							"name":                 filepath.Base(v1Archive),
							"browser_download_url": srv.URL + "/download/" + filepath.Base(v1Archive),
						},
					},
				},
				{
					"tag_name":   "v0.1.1-beta.1",
					"draft":      false,
					"prerelease": true,
					"assets":     []map[string]any{},
				},
			}
			_ = json.NewEncoder(w).Encode(rels)
		case "/download/" + filepath.Base(v1Archive):
			http.ServeFile(w, r, v1Archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	distDir := filepath.Join(tmp, "dist")
	out.Reset()
	if err := run([]string{
		"release",
		"-version", "0.1.1",
		"-os", "darwin",
		"-arch", "arm64",
		"-src", v2Dir,
		"-out-dir", distDir,
		"-base-url", srv.URL + "/releases/v0.1.1",
		"-priv-file", privFile,
		"-github-repo", "wJiaaa/plume",
		"-github-api", srv.URL,
		"-prev-count", "3",
	}, &out, &errOut); err != nil {
		t.Fatalf("release failed: %v", err)
	}

	manifestPath := filepath.Join(distDir, "update-darwin-arm64.json")
	patchPath := filepath.Join(distDir, ota.PatchFileName("0.1.0", "0.1.1", "darwin", "arm64"))
	out.Reset()
	if err := run([]string{
		"verify",
		"-manifest", manifestPath,
		"-pub", pubB64,
		"-old", v1Dir,
		"-patch", patchPath,
	}, &out, &errOut); err != nil {
		t.Fatalf("verify failed: %v", err)
	}
	if !strings.Contains(out.String(), `"delta_verified": true`) {
		t.Fatalf("verify 输出未确认 delta_verified=true: %s", out.String())
	}
}
