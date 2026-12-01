package prefs

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestLoadMissingAndInvalidJSON(t *testing.T) {
	dir := t.TempDir()

	got, err := Load(dir)
	if err != nil {
		t.Fatalf("缺失文件不应报错：%v", err)
	}
	if got.Theme != ThemeSystem {
		t.Fatalf("默认主题应为 %q，实际 %q", ThemeSystem, got.Theme)
	}

	if err := os.WriteFile(Path(dir), []byte("{bad-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = Load(dir)
	if err == nil {
		t.Fatal("无效 JSON 应返回错误")
	}
	if got.Theme != ThemeSystem {
		t.Fatalf("无效 JSON 回退默认值异常：%+v", got)
	}
}

func TestStoreFIFOAtomicAndAllFields(t *testing.T) {
	dir := t.TempDir()
	var writeErr error
	store := NewStore(dir, func(err error) { writeErr = err })

	for i := 1; i <= 25; i++ {
		v := Value{
			Theme:         ThemeDark,
			Accent:        i % 5,
			Model:         "magpie/company/model-a",
			StarredModels: []string{"magpie/company/model-a", "magpie/company/model-b"},
			MagpieDefault: "company/model-b",
			SidebarWidth:  float32(240 + i),
		}
		if err := store.Save(v); err != nil {
			t.Fatalf("第 %d 次保存失败：%v", i, err)
		}
	}
	final := Value{
		Theme:         ThemeLight,
		Accent:        3,
		Model:         "magpie/company/final",
		StarredModels: []string{"magpie/company/final"},
		MagpieDefault: "company/default",
		SidebarWidth:  312,
	}
	if err := store.Save(final); err != nil {
		t.Fatalf("最后一次保存失败：%v", err)
	}
	store.Close()

	if writeErr != nil {
		t.Fatalf("后台落盘不应失败：%v", writeErr)
	}
	if _, err := os.Stat(Path(dir) + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("原子替换后不应残留 .tmp 文件：%v", err)
	}
	info, err := os.Stat(Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("偏好文件权限应为 0600，实际 %04o", info.Mode().Perm())
	}

	loaded, err := Load(dir)
	if err != nil {
		t.Fatalf("读取落盘结果失败：%v", err)
	}
	if !reflect.DeepEqual(loaded, final) {
		t.Fatalf("连续写入未保留最后一次结果：got=%+v want=%+v", loaded, final)
	}
	if filepath.Base(Path(dir)) != "preferences.json" {
		t.Fatalf("文件名应为 preferences.json，实际 %s", Path(dir))
	}
}
