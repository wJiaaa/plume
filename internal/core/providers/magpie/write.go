// write.go 提供 Magpie credentials.json 的 0600 原子写回与断开清空能力，保留文件内其他未知键。
package magpie

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type wireModel struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Context int    `json:"context,omitempty"`
}

// Write 将用户在 Plume 设置页对 Magpie 网关的修改（改名、启停、URL/Key、模型列表）原子写回 magpie/credentials.json。
// 保留文件内原有未知顶层键与非空 defaultModel，且文件权限恒为 0600。
func Write(dataDir string, gw Gateway) error {
	baseURL := strings.TrimSpace(gw.BaseURL)
	apiKey := strings.TrimSpace(gw.APIKey)
	if baseURL == "" || apiKey == "" {
		return errors.New("magpie gateway requires baseUrl and apiKey")
	}

	root, err := loadCredentialsDoc(dataDir)
	if err != nil {
		return err
	}

	block := map[string]any{
		"baseUrl": baseURL,
		"apiKey":  apiKey,
	}
	if name := strings.TrimSpace(gw.Name); name != "" {
		block["name"] = name
	}
	if gw.Enabled != nil {
		block["enabled"] = *gw.Enabled
	}
	if api := strings.TrimSpace(gw.API); api != "" {
		block["api"] = api
	}
	models := make([]wireModel, 0, len(gw.Models))
	for _, m := range gw.Models {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = id
		}
		models = append(models, wireModel{ID: id, Name: name, Context: m.Context})
	}
	block["models"] = models
	root["magpie"] = block

	if def := strings.TrimSpace(gw.DefaultModel); def != "" {
		if !strings.HasPrefix(def, modelPrefix) {
			def = modelPrefix + def
		}
		root["defaultModel"] = def
	}
	return writeCredentialsDoc(dataDir, root)
}

// Disconnect 断开 Magpie 网关：清空 magpie 块并移除指向 magpie/ 的 defaultModel，保留其他未知键。
func Disconnect(dataDir string) error {
	root, err := loadCredentialsDoc(dataDir)
	if err != nil {
		return err
	}
	root["magpie"] = map[string]any{}
	if def, ok := root["defaultModel"].(string); ok && strings.HasPrefix(def, modelPrefix) {
		delete(root, "defaultModel")
	}
	return writeCredentialsDoc(dataDir, root)
}

func loadCredentialsDoc(dataDir string) (map[string]any, error) {
	path := CredentialsPath(dataDir)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]any{}, nil
		}
		return nil, err
	}
	if strings.TrimSpace(string(raw)) == "" {
		return map[string]any{}, nil
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	if root == nil {
		root = map[string]any{}
	}
	return root, nil
}

func writeCredentialsDoc(dataDir string, root map[string]any) error {
	dir := Dir(dataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	body, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	return writeFileAtomic0600(CredentialsPath(dataDir), body)
}

func writeFileAtomic0600(path string, body []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".credentials-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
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
	if err := renameFileWithRetry(tmpPath, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// renameFileWithRetry 执行原子重命名；Windows 上并发读或杀毒占用偶发 EACCES/EBUSY，退避重试 8 次。
func renameFileWithRetry(src, dst string) error {
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 8
	}
	var lastErr error
	for i := range attempts {
		if err := os.Rename(src, dst); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i+1 < attempts {
			time.Sleep(time.Duration(i+1) * 20 * time.Millisecond)
		}
	}
	return lastErr
}
