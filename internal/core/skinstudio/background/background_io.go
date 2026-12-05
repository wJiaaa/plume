// background_io.go 实现全局背景图的磁盘目录管理、原子写盘、导入校验与孤儿文件清理。
package background

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

var fileSeq atomic.Uint64

// Dir 返回全局背景图存储目录 <dataDir>/backgrounds。
func Dir(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		return ""
	}
	return filepath.Join(dataDir, "backgrounds")
}

// ResolveGlobalFilePath 安全拼接并校验全局背景图绝对路径。
func ResolveGlobalFilePath(dataDir, fileName string) (string, error) {
	if !IsValidFileName(fileName) {
		return "", ErrInvalidFileName
	}
	dir := Dir(dataDir)
	if dir == "" {
		return "", ErrInvalidFileName
	}
	return filepath.Join(dir, fileName), nil
}

// SaveGlobalImage 校验原图字节（≤ 20 MiB 且格式合法），原子写入 <dataDir>/backgrounds/chat-<ms>-<seq>.<ext>。
func SaveGlobalImage(dataDir string, raw []byte) (string, error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", errors.New("background: empty data dir")
	}
	if len(raw) == 0 {
		return "", ErrUnsupportedFormat
	}
	if len(raw) > MaxGlobalFileBytes {
		return "", ErrFileTooLarge
	}
	_, ext, err := SniffImageFormat(raw)
	if err != nil {
		return "", err
	}
	dir := Dir(dataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	seq := fileSeq.Add(1)
	name := fmt.Sprintf("chat-%d-%d%s", time.Now().UnixMilli(), seq, ext)
	if !IsValidFileName(name) {
		return "", ErrInvalidFileName
	}
	dst := filepath.Join(dir, name)
	if err := writeFileAtomic(dst, raw, 0o600); err != nil {
		return "", err
	}
	return name, nil
}

// SaveGlobalImageFromFile 读取用户选定的本地图片文件（先检体积 ≤ 20 MiB 防 OOM）并写入背景目录。
func SaveGlobalImageFromFile(dataDir, srcPath string) (string, error) {
	clean := filepath.Clean(srcPath)
	info, err := os.Stat(clean)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 {
		return "", ErrUnsupportedFormat
	}
	if info.Size() > MaxGlobalFileBytes {
		return "", ErrFileTooLarge
	}
	raw, err := os.ReadFile(clean)
	if err != nil {
		return "", err
	}
	return SaveGlobalImage(dataDir, raw)
}

// PruneOrphans 清理 <dataDir>/backgrounds/ 下除 keepFiles 外的所有孤儿背景图文件，返回删除数量。
func PruneOrphans(dataDir string, keepFiles ...string) (int, error) {
	dir := Dir(dataDir)
	if dir == "" {
		return 0, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	keep := make(map[string]bool, len(keepFiles))
	for _, f := range keepFiles {
		if IsValidFileName(f) {
			keep[f] = true
		}
	}
	removed := 0
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if keep[name] || !IsValidFileName(name) {
			continue
		}
		if rmErr := os.Remove(filepath.Join(dir, name)); rmErr == nil {
			removed++
		}
	}
	return removed, nil
}

func writeFileAtomic(path string, body []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".bg-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpPath) // 写入失败时回收临时文件
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	ok = true
	return nil
}
