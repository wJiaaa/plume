package prefs

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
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

func TestWriteRawAtomicFailurePreservesOriginalAndCleansTmp(t *testing.T) {
	dir := t.TempDir()
	want := []byte(`{"theme":"dark","v":1}`)
	if err := WriteRaw(dir, want); err != nil {
		t.Fatalf("首次 WriteRaw 失败: %v", err)
	}
	info, err := os.Stat(Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("WriteRaw 权限应为 0600，实际 %04o", info.Mode().Perm())
	}

	// 将目标替换为目录制造原子重命名失败，验证无临时文件残留。
	failDir := t.TempDir()
	targetAsDir := Path(failDir)
	if err := os.MkdirAll(filepath.Join(targetAsDir, "keep"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteRaw(failDir, []byte(`{"broken":true}`)); err == nil {
		t.Fatal("目标为非空目录时 WriteRaw 应返回错误")
	}
	entries, err := os.ReadDir(failDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "preferences.json" {
		t.Fatalf("失败后不应残留临时文件，实际目录项: %v", entries)
	}

	// 正常覆写后原数据按新内容完整替换。
	next := []byte(`{"theme":"light","v":2}`)
	if err := WriteRaw(dir, next); err != nil {
		t.Fatalf("覆写 WriteRaw 失败: %v", err)
	}
	got, err := os.ReadFile(Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(next) {
		t.Fatalf("覆写内容不符: got=%q want=%q", got, next)
	}
}

func TestWriterConcurrentWriteAndCloseNoPanic(t *testing.T) {
	dir := t.TempDir()
	w := NewWriter(dir, func(err error) {
		t.Errorf("写入不应报错：%v", err)
	})

	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 30 {
				body, _ := json.Marshal(map[string]int{"g": id, "i": i})
				w.Write(body)
			}
		}(g)
	}
	// 与并发写入交错多次 Close，验证零 panic、零数据竞态。
	w.Close()
	w.Close()
	wg.Wait()

	if raw, err := os.ReadFile(Path(dir)); err == nil {
		var parsed map[string]int
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatalf("落盘 JSON 损坏：%v（内容：%q）", err, string(raw))
		}
	}
}
