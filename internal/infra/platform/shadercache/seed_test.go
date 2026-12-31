package shadercache

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSeedAddsMissingAndKeepsExisting(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "MyGo", "ShaderCache")
	files := fstest.MapFS{"a.dxbc": {Data: []byte("new-a")}, "b.dxbc": {Data: []byte("new-b")}, "README.md": {Data: []byte("x")}}
	if added, err := seed(files, dir); err != nil || added != 2 {
		t.Fatalf("应放入两份：added=%d err=%v", added, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.dxbc"), []byte("user"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "b.dxbc")); err != nil {
		t.Fatal(err)
	}
	if added, err := seed(files, dir); err != nil || added != 1 {
		t.Fatalf("只该补上缺的那份：added=%d err=%v", added, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "a.dxbc")); string(got) != "user" {
		t.Fatalf("已有的被覆盖成 %q", got)
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(left) != 2 {
		t.Fatalf("不该留下别的文件：%v", left)
	}
}

func TestSeedReportsUnwritableDirectory(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := seed(fstest.MapFS{"a.dxbc": {Data: []byte("a")}}, filepath.Join(blocked, "sub")); err == nil {
		t.Fatal("目录建不出来时应返回错误")
	}
}

// introShaders 是小狐狸开场的着色器个数：它们首次使用时才编译，不写成 shader.MustCompile 字面量，单独计数。
const introShaders = 9

// 新增着色器却忘了带上字节码，Windows 用户就要现场编译；源码里有几个，随包就该有几份。
func TestEveryShaderIsPackaged(t *testing.T) {
	declared := introShaders
	err := filepath.WalkDir("../../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := os.ReadFile(path)
		declared += strings.Count(string(src), "shader.MustCompile(`")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	packaged, err := filepath.Glob("compiled/*.dxbc")
	if err != nil {
		t.Fatal(err)
	}
	if declared == introShaders || declared != len(packaged) {
		t.Fatalf("源码里有 %d 个着色器，随包 %d 份；重新生成的做法见 compiled/README.md", declared, len(packaged))
	}
}
