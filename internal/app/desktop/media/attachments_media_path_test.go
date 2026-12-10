// attachments_media_path_test.go 回归验证本地 Markdown 图片路径解析的 UNC 共享边界、Windows 保留设备名与敏感凭据拦截。
package media

import (
	"os"
	"path/filepath"
	"testing"

	"plume/internal/app/state"
)

func TestResolveMarkdownLocalImagePathGuards(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	app := &state.App{DataDir: dataDir}

	// 1. 合法本地图片（相对路径与 file://）放行。
	imgPath := filepath.Join(workDir, "diagram.png")
	if err := os.WriteFile(imgPath, makeTestPNGBytes(t), 0o600); err != nil {
		t.Fatal(err)
	}
	got, ok := ResolveMarkdownLocalImagePath(app, workDir, "diagram.png")
	if !ok || got == "" {
		t.Fatalf("valid relative image should resolve: got=%q ok=%v", got, ok)
	}
	if _, ok := ResolveMarkdownLocalImagePath(app, workDir, "file://"+imgPath); !ok {
		t.Fatalf("valid file:// image should resolve")
	}

	// 2. 保留 desktop/media 自身敏感凭据拦截策略（.env / dataDir settings.json），同时允许 .env.example。
	envFile := filepath.Join(workDir, ".env")
	if err := os.WriteFile(envFile, makeTestPNGBytes(t), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := ResolveMarkdownLocalImagePath(app, workDir, envFile); ok {
		t.Fatalf(".env must be blocked as secret image path")
	}
	settingsFile := filepath.Join(dataDir, "settings.json")
	if err := os.WriteFile(settingsFile, makeTestPNGBytes(t), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := ResolveMarkdownLocalImagePath(app, workDir, settingsFile); ok {
		t.Fatalf("dataDir settings.json must be blocked")
	}
	envExample := filepath.Join(workDir, ".env.example")
	if err := os.WriteFile(envExample, makeTestPNGBytes(t), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := ResolveMarkdownLocalImagePath(app, workDir, envExample); !ok {
		t.Fatalf(".env.example should not be treated as secret")
	}

	// 3. Windows 保留设备名在 ResolveMarkdownLocalImagePath 与 isSafeLocalImagePreviewPath 均被拦截。
	for _, badName := range []string{"CON", "CON.txt.bak", "LPT9 ."} {
		badPath := filepath.Join(workDir, badName)
		if err := os.WriteFile(badPath, makeTestPNGBytes(t), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, ok := ResolveMarkdownLocalImagePath(app, workDir, badName); ok {
			t.Fatalf("reserved Windows device name %q must be rejected", badName)
		}
	}

	// 4. UNC 共享边界：同 server/share 放行，设备命名空间、.. 越界、跨共享与含设备名段拒绝。
	roots := []string{`\\server\share\docs`}
	for _, allow := range []string{
		`\\server\share\a\b.png`,
		"//server/share/a/b.png",
		`\\?\UNC\server\share\a\b.png`,
	} {
		if !isSafeLocalImagePreviewPath(allow, roots, dataDir) {
			t.Fatalf("same-share UNC path %q should be allowed", allow)
		}
	}
	for _, deny := range []string{
		`\\.\device`,
		`\\server\share\..\other\b.png`,
		`\\server\other\b.png`,
		`\\server\share\CON.txt.bak`,
		`\\server\share\LPT9 .`,
		`\\server\share\.env`,
	} {
		if isSafeLocalImagePreviewPath(deny, roots, dataDir) {
			t.Fatalf("unsafe UNC path %q must be rejected", deny)
		}
	}
}
