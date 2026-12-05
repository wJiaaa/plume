package applog

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestOpenRotatesOverThresholdAndFiltersWebviewErrors(t *testing.T) {
	dataDir := t.TempDir()
	logsDir := filepath.Join(dataDir, "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(logsDir, "plume.log")
	rotPath := filepath.Join(logsDir, "plume.log.1")

	// 1. 预置超过阈值（1024 字节测试阈值）的旧日志，验证启动即轮转为 plume.log.1。
	oldPayload := strings.Repeat("A", 2048)
	if err := os.WriteFile(logPath, []byte(oldPayload), 0o600); err != nil {
		t.Fatal(err)
	}

	lg, err := Open(dataDir, 1024)
	if err != nil {
		t.Fatalf("Open 失败：%v", err)
	}

	rotRaw, err := os.ReadFile(rotPath)
	if err != nil || string(rotRaw) != oldPayload {
		t.Fatalf("超阈值旧日志应原子轮转至 plume.log.1：err=%v len=%d", err, len(rotRaw))
	}

	// 2. 并发写入宿主日志与应被忽略的 webview 报错源。
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			lg.WriteEntry("host", "plugin sandbox ready")
			lg.WriteEntry("webview", "TypeError: page script failed")
			lg.WriteEntry("webview:preview", "Uncaught ReferenceError")
		}()
	}
	wg.Wait()
	if err := lg.Close(); err != nil {
		t.Fatalf("Close 失败：%v", err)
	}

	curRaw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	content := string(curRaw)
	if !strings.Contains(content, "[host] plugin sandbox ready") {
		t.Fatalf("主日志缺少宿主条目：%s", content)
	}
	if strings.Contains(content, "TypeError") || strings.Contains(content, "ReferenceError") {
		t.Fatalf("宿主运行日志严禁记录 webview 网页内报错：%s", content)
	}

	// 3. 再次以未超阈值打开时应保留追加而非清空轮转。
	lg2, err := Open(dataDir, DefaultMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	lg2.WriteEntry("updater", "second boot")
	_ = lg2.Close()

	afterRaw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(afterRaw), "plugin sandbox ready") || !strings.Contains(string(afterRaw), "second boot") {
		t.Fatalf("未超阈值重启应保留原日志并追加：%s", string(afterRaw))
	}
}
