// relaunch_marker.go 管理 OTA 的两种一次性记号：更新触发的重启（供新进程区分是不是用户主动打开），以及退出后替换没做成。
package ota

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"plume/internal/infra/storage/atomicfile"
)

const (
	relaunchMarkerFilename = ".ota-relaunch-marker"
	relaunchMarkerTTL      = 5 * time.Minute
	relaunchMarkerSkew     = time.Minute

	swapFailureMarkerFilename = ".ota-swap-failed"
)

// WriteRelaunchMarker 在 OTA 安装成功、即将触发热重启前原子写入一次性时间戳标记。
func WriteRelaunchMarker(workDir string, now time.Time) error {
	dir := strings.TrimSpace(workDir)
	if dir == "" {
		return errors.New("ota relaunch marker: empty workDir")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	payload := []byte(strconv.FormatInt(now.UTC().UnixNano(), 10) + "\n")
	return atomicfile.WritePrivate(filepath.Join(dir, relaunchMarkerFilename), payload)
}

// ConsumeRelaunchMarker 读取并立即删除一次性 OTA 重启标记，仅当标记存在且处于有效时间窗内返回 true。
func ConsumeRelaunchMarker(workDir string, now time.Time) bool {
	dir := strings.TrimSpace(workDir)
	if dir == "" {
		return false
	}
	path := filepath.Join(dir, relaunchMarkerFilename)
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	// 因为重启标记仅对紧随其后的这一次进程启动生效，无论内容是否过期或损坏都须立即清理，
	// 防止后续正常启动被误判为 OTA 重启而跳过首播。
	_ = os.Remove(path)
	ts, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return false
	}
	writtenAt := time.Unix(0, ts).UTC()
	cur := now.UTC()
	if cur.Before(writtenAt.Add(-relaunchMarkerSkew)) {
		return false
	}
	return cur.Sub(writtenAt) <= relaunchMarkerTTL
}

func swapFailureMarkerPath(workDir string) string {
	return filepath.Join(strings.TrimSpace(workDir), swapFailureMarkerFilename)
}

// ConsumeSwapFailure 报告上次「退出后替换」有没有失败，读过即清，只提示一次。
func ConsumeSwapFailure(workDir string) bool {
	return strings.TrimSpace(workDir) != "" && os.Remove(swapFailureMarkerPath(workDir)) == nil
}
