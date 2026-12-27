package ota

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRelaunchMarkerWriteAndConsumeOnce(t *testing.T) {
	workDir := t.TempDir()
	now := time.Date(2026, 12, 27, 4, 0, 0, 0, time.UTC)

	if err := WriteRelaunchMarker(workDir, now); err != nil {
		t.Fatalf("写入 OTA 重启标记失败: %v", err)
	}
	if !ConsumeRelaunchMarker(workDir, now.Add(30*time.Second)) {
		t.Fatal("有效窗口内首次消费 OTA 重启标记应返回 true")
	}
	// 重复消费（幂等一次性）：第二次必须返回 false，且文件已删除。
	if ConsumeRelaunchMarker(workDir, now.Add(31*time.Second)) {
		t.Fatal("OTA 重启标记消费后再次读取必须返回 false")
	}
	if _, err := os.Stat(filepath.Join(workDir, relaunchMarkerFilename)); !os.IsNotExist(err) {
		t.Fatalf("消费后标记文件应被清理，实际 stat err=%v", err)
	}
}

func TestRelaunchMarkerEdgeCases(t *testing.T) {
	now := time.Date(2026, 12, 27, 4, 0, 0, 0, time.UTC)

	// 空路径不报错/返回 false。
	if err := WriteRelaunchMarker("", now); err == nil {
		t.Fatal("空目录写入应返回错误")
	}
	if ConsumeRelaunchMarker("", now) {
		t.Fatal("空目录消费应返回 false")
	}

	// 过期标记必须返回 false 且自动清理。
	expiredDir := t.TempDir()
	if err := WriteRelaunchMarker(expiredDir, now.Add(-10*time.Minute)); err != nil {
		t.Fatalf("写入过期标记失败: %v", err)
	}
	if ConsumeRelaunchMarker(expiredDir, now) {
		t.Fatal("超时过期标记应返回 false")
	}
	if _, err := os.Stat(filepath.Join(expiredDir, relaunchMarkerFilename)); !os.IsNotExist(err) {
		t.Fatalf("过期标记消费后也应删除，实际 stat err=%v", err)
	}

	// 损坏内容返回 false 且自动清理。
	corruptDir := t.TempDir()
	markerPath := filepath.Join(corruptDir, relaunchMarkerFilename)
	if err := os.WriteFile(markerPath, []byte("not-a-timestamp"), 0o600); err != nil {
		t.Fatalf("写入损坏标记失败: %v", err)
	}
	if ConsumeRelaunchMarker(corruptDir, now) {
		t.Fatal("损坏标记应返回 false")
	}
	if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
		t.Fatalf("损坏标记消费后应删除，实际 stat err=%v", err)
	}

	// 失败后重试写入：先写坏内容或覆盖后重新写入仍能正常消费。
	retryDir := t.TempDir()
	if err := WriteRelaunchMarker(retryDir, now); err != nil {
		t.Fatalf("重试写入失败: %v", err)
	}
	if err := WriteRelaunchMarker(retryDir, now.Add(5*time.Second)); err != nil {
		t.Fatalf("重复覆盖写入失败: %v", err)
	}
	if !ConsumeRelaunchMarker(retryDir, now.Add(10*time.Second)) {
		t.Fatal("覆盖写入后消费应返回 true")
	}
}
