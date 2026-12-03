// chatgpt_oauth_store.go 实现 plume.chatgpt 加密凭据文件的互斥持久化、元数据原子更新与跨平台 0600 写盘。
package providers

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/vault"
)

type chatGPTAuthDisk struct {
	Version            int                 `json:"version"`
	AgentHostID        string              `json:"agentHostId"`
	ClientID           string              `json:"clientId,omitempty"`
	SealedAccessToken  string              `json:"sealedAccessToken,omitempty"`
	SealedRefreshToken string              `json:"sealedRefreshToken,omitempty"`
	ExpiresAt          int64               `json:"expiresAt,omitempty"`
	TTLSeconds         int64               `json:"ttlSeconds,omitempty"`
	AccountSub         string              `json:"accountSub,omitempty"`
	AccountEmail       string              `json:"accountEmail,omitempty"`
	WorkspaceID        string              `json:"workspaceId,omitempty"`
	RevokeURL          string              `json:"revokeUrl,omitempty"`
	TokenURL           string              `json:"tokenUrl,omitempty"`
	Name               string              `json:"name,omitempty"`
	Enabled            bool                `json:"enabled"`
	Models             []llm.ProviderModel `json:"models,omitempty"`
}

type refreshFlight struct {
	done chan struct{}
	tok  string
	err  error
}

// ChatGPTOAuthManager 负责 plume.chatgpt 的完整 OAuth 生命周期与加密状态持久化。
type ChatGPTOAuthManager struct {
	cfg    ChatGPTOAuthConfig
	plugin *vault.PluginVault

	stateMu sync.Mutex
	authGen uint64

	refreshMu sync.Mutex
	inflight  *refreshFlight
}

// NewChatGPTOAuthManager 创建 ChatGPT OAuth 管理器（所有令牌经 vault.PluginSecrets("plume.chatgpt") 加密落盘）。
func NewChatGPTOAuthManager(cfg ChatGPTOAuthConfig) *ChatGPTOAuthManager {
	if strings.TrimSpace(cfg.IssuerURL) == "" {
		cfg.IssuerURL = defaultChatGPTIssuer
	}
	noRedirect := func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	if cfg.HTTPClient == nil {
		// 默认客户端禁止自动跟随重定向，防止 POST 表单中的 code_verifier / refresh_token 被转发到第三方主机。
		cfg.HTTPClient = &http.Client{
			Timeout:       30 * time.Second,
			CheckRedirect: noRedirect,
		}
	} else if cfg.HTTPClient.CheckRedirect == nil {
		// 浅拷贝调用方传入的客户端以强制禁止重定向，且不修改调用方原实例。
		cloned := *cfg.HTTPClient
		cloned.CheckRedirect = noRedirect
		cfg.HTTPClient = &cloned
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	v := cfg.Vault
	if v == nil {
		v = vault.New(cfg.DataDir)
	}
	cfg.Vault = v
	return &ChatGPTOAuthManager{
		cfg:    cfg,
		plugin: v.PluginSecrets(ChatGPTPluginID),
	}
}

// Load 读取并解密本地 ChatGPT 凭据状态；文件不存在时返回零值与 nil。
func (m *ChatGPTOAuthManager) Load() (ChatGPTAuthState, bool, error) {
	m.stateMu.Lock()
	defer m.stateMu.Unlock()
	return m.loadLocked()
}

// SaveState 将状态中的敏感令牌加密后以 0600 原子写入磁盘并递增世代号。
func (m *ChatGPTOAuthManager) SaveState(st ChatGPTAuthState) error {
	m.stateMu.Lock()
	defer m.stateMu.Unlock()
	if err := m.saveStateLocked(st); err != nil {
		return err
	}
	m.authGen++
	return nil
}

// UpdateMetadata 在 stateMu 保护下原子更新非凭据元数据（名称、启停、模型列表），
// 绝不覆盖并发刷新或换号写入的最新令牌与 client_id。
func (m *ChatGPTOAuthManager) UpdateMetadata(mutate func(*ChatGPTAuthState) bool) (bool, error) {
	m.stateMu.Lock()
	defer m.stateMu.Unlock()

	st, connected, err := m.loadLocked()
	if err != nil {
		return false, err
	}
	if !connected {
		return false, ErrOAuthInvalidToken
	}
	origHost, origClient := st.AgentHostID, st.ClientID
	origAccess, origRefresh := st.AccessToken, st.RefreshToken
	origExp, origTTL := st.ExpiresAt, st.TTLSeconds
	origSub, origEmail, origWS := st.AccountSub, st.AccountEmail, st.WorkspaceID
	origRevoke, origTokenURL := st.RevokeURL, st.TokenURL

	changed := mutate(&st)
	if !changed {
		return false, nil
	}
	st.AgentHostID, st.ClientID = origHost, origClient
	st.AccessToken, st.RefreshToken = origAccess, origRefresh
	st.ExpiresAt, st.TTLSeconds = origExp, origTTL
	st.AccountSub, st.AccountEmail, st.WorkspaceID = origSub, origEmail, origWS
	st.RevokeURL, st.TokenURL = origRevoke, origTokenURL

	if err := m.saveStateLocked(st); err != nil {
		return false, err
	}
	return true, nil
}

func (m *ChatGPTOAuthManager) loadLocked() (ChatGPTAuthState, bool, error) {
	raw, err := os.ReadFile(m.AuthFilePath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ChatGPTAuthState{}, false, nil
		}
		return ChatGPTAuthState{}, false, err
	}
	if strings.TrimSpace(string(raw)) == "" {
		return ChatGPTAuthState{}, false, nil
	}
	var disk chatGPTAuthDisk
	if err := json.Unmarshal(raw, &disk); err != nil {
		return ChatGPTAuthState{}, false, err
	}
	st := ChatGPTAuthState{
		AgentHostID:  disk.AgentHostID,
		ClientID:     disk.ClientID,
		ExpiresAt:    disk.ExpiresAt,
		TTLSeconds:   disk.TTLSeconds,
		AccountSub:   disk.AccountSub,
		AccountEmail: disk.AccountEmail,
		WorkspaceID:  disk.WorkspaceID,
		RevokeURL:    disk.RevokeURL,
		TokenURL:     disk.TokenURL,
		Name:         disk.Name,
		Enabled:      disk.Enabled,
		Models:       disk.Models,
	}
	if disk.SealedAccessToken != "" {
		plain, ok, uerr := m.plugin.Unseal(disk.SealedAccessToken)
		if uerr != nil {
			return ChatGPTAuthState{}, false, uerr
		}
		if ok {
			st.AccessToken = plain
		}
	}
	if disk.SealedRefreshToken != "" {
		plain, ok, uerr := m.plugin.Unseal(disk.SealedRefreshToken)
		if uerr != nil {
			return ChatGPTAuthState{}, false, uerr
		}
		if ok {
			st.RefreshToken = plain
		}
	}
	connected := st.ClientID != "" && (st.AccessToken != "" || st.RefreshToken != "")
	return st, connected, nil
}

func (m *ChatGPTOAuthManager) readAgentHostIDOnly() string {
	raw, err := os.ReadFile(m.AuthFilePath())
	if err != nil {
		return ""
	}
	var doc struct {
		AgentHostID string `json:"agentHostId"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	return strings.TrimSpace(doc.AgentHostID)
}

func (m *ChatGPTOAuthManager) saveStateLocked(st ChatGPTAuthState) error {
	if strings.TrimSpace(st.AgentHostID) == "" {
		st.AgentHostID = newAgentHostUUID()
	}
	disk := chatGPTAuthDisk{
		Version:      1,
		AgentHostID:  st.AgentHostID,
		ClientID:     st.ClientID,
		ExpiresAt:    st.ExpiresAt,
		TTLSeconds:   st.TTLSeconds,
		AccountSub:   st.AccountSub,
		AccountEmail: st.AccountEmail,
		WorkspaceID:  st.WorkspaceID,
		RevokeURL:    st.RevokeURL,
		TokenURL:     st.TokenURL,
		Name:         st.Name,
		Enabled:      st.Enabled,
		Models:       st.Models,
	}
	if st.AccessToken != "" {
		sealed, err := m.plugin.Seal(st.AccessToken)
		if err != nil {
			return err
		}
		disk.SealedAccessToken = sealed
	}
	if st.RefreshToken != "" {
		sealed, err := m.plugin.Seal(st.RefreshToken)
		if err != nil {
			return err
		}
		disk.SealedRefreshToken = sealed
	}
	body, err := json.MarshalIndent(disk, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	if err := os.MkdirAll(m.cfg.DataDir, 0o700); err != nil {
		return err
	}
	return writeFileAtomic0600(m.AuthFilePath(), body)
}

func writeFileAtomic0600(path string, body []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".chatgpt-auth-*.tmp")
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
