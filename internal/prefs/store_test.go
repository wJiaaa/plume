package prefs

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriterFIFOAtomicAndPermissions(t *testing.T) {
	dir := t.TempDir()
	var writeErr error
	w := NewWriter(dir, func(err error) { writeErr = err })

	for i := 1; i <= 25; i++ {
		w.Write([]byte(fmt.Sprintf(`{"step":%d}`, i)))
	}
	final := `{"theme":"light","accent":3,"sidebarWidth":312}`
	w.Write([]byte(final))
	w.Close()

	// 关闭后再次 Write 应安全忽略不 panic。
	w.Write([]byte(`{"step":999}`))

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

	got, err := os.ReadFile(Path(dir))
	if err != nil {
		t.Fatalf("读取落盘结果失败：%v", err)
	}
	if string(got) != final {
		t.Fatalf("连续写入未保留最后一次结果：got=%q want=%q", string(got), final)
	}
	if filepath.Base(Path(dir)) != "preferences.json" {
		t.Fatalf("文件名应为 preferences.json，实际 %s", Path(dir))
	}
}
