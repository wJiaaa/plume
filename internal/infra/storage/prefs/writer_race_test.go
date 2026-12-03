package prefs

import (
	"encoding/json"
	"os"
	"sync"
	"testing"
)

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
