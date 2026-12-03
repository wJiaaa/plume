// chatgpt_source.go 将 plume.chatgpt OAuth 管理器适配为遵循 chatgpt-plan 安全约束的托管 ProviderSource。
package providers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
)

// ChatGPTSource 实现内置 plume.chatgpt 订阅通道托管源（支持自动暂停、只读连接锁定、动态令牌与全 0 定价）。
type ChatGPTSource struct {
	oauth *ChatGPTOAuthManager
}

// NewChatGPTSource 创建绑定 OAuth 管理器的 ChatGPT 订阅通道托管源。
func NewChatGPTSource(oauth *ChatGPTOAuthManager) *ChatGPTSource {
	return &ChatGPTSource{oauth: oauth}
}

// ID 返回托管源标识 "plume.chatgpt"。
func (c *ChatGPTSource) ID() string {
	return ChatGPTPluginID
}

// SupportsFailureCallback 显式声明本源支持套餐超限与资格失效自动暂停。
func (c *ChatGPTSource) SupportsFailureCallback() bool {
	return true
}

// OAuth 返回底层 OAuth 管理器供 UI 触发登录/换号/刷新。
func (c *ChatGPTSource) OAuth() *ChatGPTOAuthManager {
	return c.oauth
}

// DefaultChatGPTPlanModels 返回 ChatGPT 订阅通道的默认模型列表（强制全 0 定价）。
func DefaultChatGPTPlanModels() []llm.ProviderModel {
	m := catalog.DefaultProviderModel(ChatGPTBaseURL, "gpt-5.4")
	m.Name = "GPT-5.4"
	m.Pricing = llm.ZeroPricing()
	return []llm.ProviderModel{m}
}

// List 返回已连接的 ChatGPT 订阅供应商；未登录时返回空列表。
func (c *ChatGPTSource) List() ([]llm.ProviderConfig, error) {
	st, connected, err := c.oauth.Load()
	if err != nil {
		return nil, err
	}
	if !connected {
		return nil, nil
	}
	name := strings.TrimSpace(st.Name)
	if name == "" {
		name = "ChatGPT"
	}
	models := st.Models
	if len(models) == 0 {
		models = DefaultChatGPTPlanModels()
	}
	cleanModels := make([]llm.ProviderModel, len(models))
	for i, m := range models {
		m.Pricing = llm.ZeroPricing()
		cleanModels[i] = m
	}
	return []llm.ProviderConfig{{
		ID:                 ChatGPTProviderID,
		Name:               name,
		API:                llm.APIOpenAIResponses,
		BaseURL:            ChatGPTBaseURL,
		APIKey:             st.AccessToken,
		Enabled:            st.Enabled,
		Models:             cleanModels,
		Route:              llm.ProviderRouteChatGPTPlan,
		ManagedBy:          ChatGPTPluginID,
		ReadOnlyConnection: true,
		HasKey:             st.AccessToken != "" || st.RefreshToken != "",
		TokenSource:        c.oauth.EnsureAccessToken,
	}}, nil
}

// Save 仅允许修改显示名称、启停状态与模型列表；严禁修改 BaseURL、API 或 Route，且原子更新绝不覆写并发刷新的新令牌。
func (c *ChatGPTSource) Save(p llm.ProviderConfig) error {
	if strings.TrimSpace(p.ID) != ChatGPTProviderID {
		return fmt.Errorf("chatgpt source cannot save provider %q", p.ID)
	}
	if p.API != "" && p.API != llm.APIOpenAIResponses {
		return ErrReadOnlyConnection
	}
	if u := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/"); u != "" && !isExactChatGPTBaseURL(u) {
		return ErrReadOnlyConnection
	}
	if p.Route != "" && p.Route != llm.ProviderRouteChatGPTPlan {
		return ErrReadOnlyConnection
	}
	p.ID = ChatGPTProviderID
	p.API = llm.APIOpenAIResponses
	p.BaseURL = ChatGPTBaseURL
	p.Route = llm.ProviderRouteChatGPTPlan
	clean, err := llm.ValidateProvider(p)
	if err != nil {
		return err
	}
	models := make([]llm.ProviderModel, len(clean.Models))
	for i, m := range clean.Models {
		m.Pricing = llm.ZeroPricing()
		models[i] = m
	}
	_, err = c.oauth.UpdateMetadata(func(st *ChatGPTAuthState) bool {
		st.Name = clean.Name
		st.Enabled = clean.Enabled
		st.Models = models
		return true
	})
	return err
}

// Remove 吊销服务端令牌并清空本地加密凭据。
func (c *ChatGPTSource) Remove(providerID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return c.RemoveContext(ctx, providerID)
}

// RemoveContext 在给定上下文内吊销服务端令牌并清空本地加密凭据，支持应用关闭时及时取消。
func (c *ChatGPTSource) RemoveContext(ctx context.Context, providerID string) error {
	if strings.TrimSpace(providerID) != ChatGPTProviderID {
		return fmt.Errorf("chatgpt source cannot remove provider %q", providerID)
	}
	return c.oauth.RevokeAndClear(ctx)
}

// OnFailure 遇额度耗尽（provider-usage-limit）或账号无资格（provider-not-eligible）时原子持久化暂停该供应商。
func (c *ChatGPTSource) OnFailure(providerID string, failure llm.Failure) (bool, error) {
	if strings.TrimSpace(providerID) != ChatGPTProviderID {
		return false, nil
	}
	if failure.Code != llm.FailureCodeProviderUsageLimit && failure.Code != llm.FailureCodeProviderNotEligible {
		return false, nil
	}
	changed, err := c.oauth.UpdateMetadata(func(st *ChatGPTAuthState) bool {
		if !st.Enabled {
			return false
		}
		st.Enabled = false
		return true
	})
	if err != nil {
		if errors.Is(err, ErrOAuthInvalidToken) {
			return false, nil
		}
		return false, err
	}
	return changed, nil
}
