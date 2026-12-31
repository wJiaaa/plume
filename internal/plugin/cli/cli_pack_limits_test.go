// cli_pack_limits_test.go 验证 pack 按插件市场的同一套体积上限提前报错，并写明文件名和上限。
package plugincli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/trust"
)

// writeSparseFile 建一个指定大小的空洞文件，不真的占磁盘。
func writeSparseFile(t *testing.T, path string, size int64) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestPackRejectsPackagesTheMarketWouldRefuse(t *testing.T) {
	const miB = 1 << 20
	target := trust.CurrentPlatform()
	cases := []struct {
		name    string
		files   map[string]int64
		wantErr []string
	}{
		{name: "20 MiB 的程序文件可以打包", files: map[string]int64{"bin/" + target + "/plugin": 20 * miB}},
		{
			name:    "单文件超过上限",
			files:   map[string]int64{"bin/" + target + "/plugin": 65 * miB},
			wantErr: []string{"bin/" + target + "/plugin", "64 MiB"},
		},
		{
			name:    "全部文件加起来超过上限",
			files:   map[string]int64{"bin/" + target + "/plugin": 50 * miB, "ui/a.bin": 50 * miB, "ui/b.bin": 50 * miB},
			wantErr: []string{"ui/b.bin", "128 MiB"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			raw, err := json.Marshal(pluginapi.Manifest{
				ManifestVersion: pluginapi.ManifestVersion, ID: "com.example.big", Version: "1.0.0", DisplayName: "Big",
				API: pluginapi.HostAPIRange, Runtime: pluginapi.RuntimeNativeBin,
				Artifacts: map[string]pluginapi.Artifact{target: {Path: "bin/" + target + "/plugin", SHA256: strings.Repeat("a", 64)}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			for rel, size := range tc.files {
				writeSparseFile(t, filepath.Join(dir, filepath.FromSlash(rel)), size)
			}

			_, errOut, code := runCLI("pack", dir)
			if len(tc.wantErr) == 0 {
				if code != 0 {
					t.Fatalf("应能打包：%s", errOut)
				}
				return
			}
			if code == 0 {
				t.Fatal("市场会拒收的包应在打包时就报错")
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(errOut, want) {
					t.Fatalf("错误信息应写明 %q：%s", want, errOut)
				}
			}
			if left, _ := filepath.Glob(filepath.Join(dir, "release", "*", "*.tgz*")); len(left) != 0 {
				t.Fatalf("报错后不应留下安装包：%v", left)
			}
		})
	}
}
