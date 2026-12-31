// packaged_shaders_windows_test.go 守住随 Windows 安装包带上的着色器字节码：改了着色器却没重新生成时在这里失败。
//
// 重新生成：在 Windows 上执行 PLUME_UPDATE_SHADERS=1 go test -run TestPackagedShadersAreCurrent ./internal/app/shell
package shell

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/ui/engines/backdrop/foxintro"
)

const (
	shaderChildEnv   = "PLUME_SHADER_CHILD"
	shaderUpdateEnv  = "PLUME_UPDATE_SHADERS"
	shaderFolderEnv  = "PLUME_SHADER_DIR" // 单独拷出测试程序运行时，指明字节码目录
	shaderFolder     = "../../infra/platform/shadercache/compiled"
	shaderQuiet      = 60 * time.Second // 最复杂的着色器要编译半分钟，这么久没有新文件才算编完
	shaderCheckGrace = 5 * time.Second
)

// TestShaderCacheChild 只在子进程里跑：界面包初始化时已经开始读缓存或编译，小狐狸开场的要主动触发，这里等它们写完。
func TestShaderCacheChild(t *testing.T) {
	dir := os.Getenv(shaderChildEnv)
	if dir == "" {
		t.Skip("由 TestPackagedShadersAreCurrent 启动")
	}
	if err := foxintro.CompileShaders(); err != nil {
		t.Fatal(err)
	}
	quiet := shaderCheckGrace
	if os.Getenv(shaderUpdateEnv) != "" {
		quiet = shaderQuiet
	}
	seen, since := -1, time.Now()
	for time.Since(since) < quiet {
		if now := len(shaderFiles(t, dir)); now != seen {
			seen, since = now, time.Now()
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func TestPackagedShadersAreCurrent(t *testing.T) {
	folder := os.Getenv(shaderFolderEnv)
	if folder == "" {
		folder = shaderFolder
	}
	cache := t.TempDir()
	dir := filepath.Join(cache, "MyGo", "ShaderCache")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	long := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	packaged := map[string]bool{}
	for _, name := range shaderFiles(t, folder) {
		packaged[name] = true
		copyShader(t, filepath.Join(folder, name), filepath.Join(dir, name))
		if err := os.Chtimes(filepath.Join(dir, name), long, long); err != nil {
			t.Fatal(err)
		}
	}
	child := exec.Command(os.Args[0], "-test.run=^TestShaderCacheChild$", "-test.timeout=20m")
	child.Env = append(os.Environ(), "LOCALAPPDATA="+cache, shaderChildEnv+"="+dir)
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("子进程失败：%v\n%s", err, out)
	}

	// MyGo 命中缓存时会更新文件时间，因此时间没动的就是已经没人用的旧字节码。
	var stale, missing []string
	for _, name := range shaderFiles(t, dir) {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case !packaged[name]:
			missing = append(missing, name)
		case info.ModTime().Before(long.AddDate(1, 0, 0)):
			stale = append(stale, name)
		}
	}
	if os.Getenv(shaderUpdateEnv) == "" {
		if len(stale)+len(missing) > 0 {
			t.Fatalf("随包的着色器字节码过期了，按文件头的说明重新生成：没人用的 %v，缺的 %v", stale, missing)
		}
		return
	}
	for _, name := range stale {
		if err := os.Remove(filepath.Join(folder, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range missing {
		copyShader(t, filepath.Join(dir, name), filepath.Join(folder, name))
	}
	t.Logf("去掉 %d 份，新增 %d 份", len(stale), len(missing))
}

// 全新的电脑上缓存是空的：字节码要赶在界面包初始化之前放好。最复杂的几个现场编译要二十秒以上，
// 几秒内就齐全，说明没有走编译。
func TestShadersArePlacedBeforeFirstCompile(t *testing.T) {
	folder := os.Getenv(shaderFolderEnv)
	if folder == "" {
		folder = shaderFolder
	}
	cache := t.TempDir()
	dir := filepath.Join(cache, "MyGo", "ShaderCache")
	child := exec.Command(os.Args[0], "-test.run=^TestShaderCacheChild$", "-test.timeout=5m")
	child.Env = append(os.Environ(), "LOCALAPPDATA="+cache, shaderChildEnv+"="+dir, shaderUpdateEnv+"=")
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("子进程失败：%v\n%s", err, out)
	}
	if got, want := len(shaderFiles(t, dir)), len(shaderFiles(t, folder)); got != want {
		t.Fatalf("首次启动后缓存里应有 %d 份，got %d", want, got)
	}
}

func shaderFiles(t *testing.T, dir string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.dxbc"))
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(paths))
	for i, p := range paths {
		names[i] = filepath.Base(p)
	}
	return names
}

func copyShader(t *testing.T, from, to string) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
