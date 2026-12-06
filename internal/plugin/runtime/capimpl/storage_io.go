// storage_io.go 提供 plugin-data 路径构建、防穿越标识符校验、防软链核查与 0600 跨平台原子文件落盘辅助原语。
package capimpl

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/workspace"
)

func (r *Router) pluginStorageFile(pluginID, fileName string) (string, error) {
	if r.dataDir == "" {
		return "", pluginapi.NewError(pluginapi.CodeUnsupported, "plugin data directory is not configured")
	}
	if !isSafePluginID(pluginID) {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid pluginId")
	}
	root := filepath.Join(r.dataDir, pluginDataDirName)
	pluginDir := filepath.Join(root, pluginID)
	target := filepath.Join(pluginDir, fileName)
	if err := verifyStorageHierarchy(root, pluginDir, target); err != nil {
		return "", err
	}
	return target, nil
}

func (r *Router) pluginSessionFile(pluginID, sessionID string) (string, error) {
	if r.dataDir == "" {
		return "", pluginapi.NewError(pluginapi.CodeUnsupported, "plugin data directory is not configured")
	}
	if !isSafePluginID(pluginID) {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid pluginId")
	}
	root := filepath.Join(r.dataDir, pluginDataDirName)
	pluginDir := filepath.Join(root, pluginID)
	sessDir := filepath.Join(pluginDir, sessionStoreDirName)
	target := filepath.Join(sessDir, sessionID+".json")
	if err := verifyStorageHierarchy(root, pluginDir, sessDir, target); err != nil {
		return "", err
	}
	return target, nil
}

func verifyStorageHierarchy(root string, paths ...string) error {
	if err := rejectSymlinkNode(root); err != nil {
		return err
	}
	for _, p := range paths {
		if err := rejectSymlinkNode(p); err != nil {
			return err
		}
		if !workspace.WithinOrIs(root, p) {
			return pluginapi.NewError(pluginapi.CodePermissionDenied, "storage path escapes plugin-data root")
		}
	}
	return nil
}

func rejectSymlinkNode(p string) error {
	info, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return pluginapi.NewError(pluginapi.CodeHandlerError, "stat path failed: "+err.Error())
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "refusing symlink target")
	}
	return nil
}

func readJSONObjectFile(path string) (map[string]json.RawMessage, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]json.RawMessage{}, nil
		}
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "read storage stat failed: "+err.Error())
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "storage file is not a regular file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "read storage file failed: "+err.Error())
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]json.RawMessage{}, nil
	}
	out := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "corrupted storage JSON file")
	}
	if out == nil {
		out = map[string]json.RawMessage{}
	}
	return out, nil
}

func writeJSONObjectAtomic(target string, data map[string]json.RawMessage) error {
	if data == nil {
		data = map[string]json.RawMessage{}
	}
	encoded, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return pluginapi.NewError(pluginapi.CodeHandlerError, "encode storage JSON failed")
	}
	encoded = append(encoded, '\n')
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return pluginapi.NewError(pluginapi.CodeHandlerError, "create storage dir failed: "+err.Error())
	}
	if err := rejectSymlinkNode(target); err != nil {
		return err
	}
	if err := writeBytesAtomic(target, encoded, 0o600); err != nil {
		return pluginapi.NewError(pluginapi.CodeHandlerError, "write storage file failed: "+err.Error())
	}
	return nil
}

func writeBytesAtomic(target string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(target), ".plume-cap-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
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
	if err := renameFileWithRetry(tmpPath, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func renameFileWithRetry(src, dst string) error {
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 8
	}
	var lastErr error
	for i := 0; i < attempts; i++ {
		if err := os.Rename(src, dst); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i+1 < attempts {
			time.Sleep(time.Duration(i+1) * 15 * time.Millisecond)
		}
	}
	return lastErr
}

func validateStorageKey(key string) error {
	if key == "" || len(key) > maxStorageKeyLen {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "storage key must be 1..256 bytes")
	}
	for _, r := range key {
		if r < 0x20 || r == 0x7f {
			return pluginapi.NewError(pluginapi.CodeInvalidArgument, "storage key contains control character")
		}
	}
	return nil
}

func isSafePluginID(id string) bool {
	if len(id) == 0 || len(id) > 96 || id == "." || id == ".." || strings.Contains(id, "..") {
		return false
	}
	first, last := id[0], id[len(id)-1]
	if !isASCIIAlphaNum(first) || last == '.' || last == '-' {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !isASCIIAlphaNum(c) && c != '.' && c != '-' && c != '_' {
			return false
		}
	}
	return !isWindowsReservedName(id)
}

func isSafeSessionID(id string) bool {
	if len(id) == 0 || len(id) > 128 || id == "." || id == ".." {
		return false
	}
	if last := id[len(id)-1]; last == '.' || last == ' ' {
		return false
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\\:<>|?*"`, r) {
			return false
		}
	}
	return filepath.Base(id) == id && !isWindowsReservedName(id)
}

func isASCIIAlphaNum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func isWindowsReservedName(name string) bool {
	stem := strings.TrimRight(name, ". ")
	if dot := strings.IndexByte(stem, '.'); dot >= 0 {
		stem = stem[:dot]
	}
	switch strings.ToUpper(stem) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	default:
		return false
	}
}

func cloneRaw(raw json.RawMessage) json.RawMessage {
	cp := make(json.RawMessage, len(raw))
	copy(cp, raw)
	return cp
}
