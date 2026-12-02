// provider_ops.go 实现设置页「拉取模型列表」与「测试连接 / 单模型连通性探测」（对齐 Electron providers.ts）。
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

const (
	providerListingTimeout = 15 * time.Second
	providerAnswerTimeout  = 30 * time.Second
)

// NewProviderClient 根据供应商协议格式构造对应流式客户端（满足 agent.Model 接口）。
func NewProviderClient(p ProviderConfig, modelID string, maxTokens int, client *http.Client) interface {
	Stream(ctx context.Context, history []Message, onText func(string)) (Message, error)
	StreamWithOptions(ctx context.Context, history []Message, opts StreamOptions, cb StreamCallbacks) (Message, error)
} {
	switch p.API {
	case APIOpenAIResponses:
		return NewOpenAIResponses(OpenAIResponsesConfig{
			BaseURL:   p.BaseURL,
			APIKey:    p.APIKey,
			Model:     modelID,
			Provider:  p.ID,
			MaxTokens: maxTokens,
			Client:    client,
		})
	case APIOpenAIChat:
		return NewOpenAIChat(OpenAIChatConfig{
			BaseURL:   p.BaseURL,
			APIKey:    p.APIKey,
			Model:     modelID,
			Provider:  p.ID,
			MaxTokens: maxTokens,
			Client:    client,
		})
	default:
		return NewAnthropic(AnthropicConfig{
			BaseURL:   p.BaseURL,
			APIKey:    p.APIKey,
			Model:     modelID,
			MaxTokens: maxTokens,
			Client:    client,
		})
	}
}

// FetchProviderModels 请求供应商 `/v1/models` 并解析 OpenAI `data`、中转 `models` 或纯字符串数组三种返回格式。
func FetchProviderModels(ctx context.Context, p ProviderConfig, client *http.Client) FetchModelsResult {
	if client == nil {
		client = http.DefaultClient
	}
	reqCtx, cancel := context.WithTimeout(ctx, providerListingTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, joinURL(p.BaseURL, "/v1/models"), nil)
	if err != nil {
		return FetchModelsResult{Error: err.Error()}
	}
	req.Header.Set("user-agent", "Plume")
	if p.API == APIAnthropicMessages {
		req.Header.Set("anthropic-version", "2023-06-01")
		if p.APIKey != "" {
			req.Header.Set("x-api-key", p.APIKey)
		}
	} else if p.APIKey != "" {
		req.Header.Set("authorization", "Bearer "+p.APIKey)
	}

	resp, err := client.Do(req)
	if err != nil {
		return FetchModelsResult{Error: err.Error()}
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return FetchModelsResult{Error: err.Error()}
	}
	if resp.StatusCode != http.StatusOK {
		detail := strings.TrimSpace(string(raw))
		if len(detail) > 200 {
			detail = detail[:200]
		}
		if detail == "" {
			detail = resp.Status
		}
		return FetchModelsResult{Error: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, detail)}
	}

	ids, err := parseModelListJSON(raw)
	if err != nil {
		return FetchModelsResult{Error: err.Error()}
	}
	return FetchModelsResult{OK: true, Models: ids}
}

func parseModelListJSON(raw []byte) ([]string, error) {
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}

	var plain []string
	if err := json.Unmarshal(raw, &plain); err == nil {
		for _, id := range plain {
			add(id)
		}
		sort.Strings(ids)
		return ids, nil
	}

	var envelope struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Models []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, err
	}
	for _, item := range envelope.Data {
		add(item.ID)
	}
	for _, item := range envelope.Models {
		if item.ID != "" {
			add(item.ID)
		} else {
			add(item.Name)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

func testImageProviderModel(ctx context.Context, p ProviderConfig, modelID string, client *http.Client) ProviderTestResult {
	started := time.Now()
	probeCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	body, err := json.Marshal(map[string]any{
		"model":  modelID,
		"prompt": "A single small red dot on a plain white background.",
		"n":      1,
	})
	if err != nil {
		return ProviderTestResult{OK: false, LatencyMs: time.Since(started).Milliseconds(), Message: err.Error()}
	}
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(probeCtx, http.MethodPost, joinURL(p.BaseURL, "/v1/images/generations"), bytes.NewReader(body))
	if err != nil {
		return ProviderTestResult{OK: false, LatencyMs: time.Since(started).Milliseconds(), Message: err.Error()}
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("user-agent", "Plume")
	if p.APIKey != "" {
		req.Header.Set("authorization", "Bearer "+p.APIKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return ProviderTestResult{OK: false, LatencyMs: time.Since(started).Milliseconds(), Message: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return ProviderTestResult{OK: false, LatencyMs: time.Since(started).Milliseconds(), Message: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))}
	}
	return ProviderTestResult{OK: true, LatencyMs: max(int64(1), time.Since(started).Milliseconds()), Message: modelID}
}

// TestProviderConnection 向供应商发送与真实对话同构的探测请求：收到首个增量即取消并返回首字延迟。
// 当未指定目标模型且供应商尚未配置模型时，回退用 `/v1/models` 判断连通性。
func TestProviderConnection(ctx context.Context, p ProviderConfig, targetModelID string, client *http.Client) ProviderTestResult {
	started := time.Now()
	var listedModels []string
	if targetModelID == "" {
		if listed := FetchProviderModels(ctx, p, client); listed.OK && len(listed.Models) > 0 {
			if len(listed.Models) > 200 {
				listedModels = listed.Models[:200]
			} else {
				listedModels = listed.Models
			}
		}
	}

	var model *ProviderModel
	if targetModelID != "" {
		for i := range p.Models {
			if p.Models[i].ModelID == targetModelID {
				model = &p.Models[i]
				break
			}
		}
		if model == nil {
			return ProviderTestResult{OK: false, LatencyMs: time.Since(started).Milliseconds(), Message: "model not found"}
		}
	} else if len(p.Models) > 0 {
		// 供应商测试优先使用可对话模型；只有配置里全是生图模型时才进入试画路径。
		for i := range p.Models {
			if !IsImageModel(p.Models[i]) {
				model = &p.Models[i]
				break
			}
		}
		if model == nil {
			model = &p.Models[0]
		}
	}

	if model != nil && IsImageModel(*model) {
		return testImageProviderModel(ctx, p, model.ModelID, client)
	}
	if model == nil {
		if len(listedModels) > 0 {
			return ProviderTestResult{
				OK:        true,
				LatencyMs: time.Since(started).Milliseconds(),
				Message:   fmt.Sprintf("%d models listed", len(listedModels)),
				Models:    listedModels,
			}
		}
		return ProviderTestResult{
			OK:        false,
			LatencyMs: time.Since(started).Milliseconds(),
			Message:   "add a model first or configure a reachable /v1/models endpoint",
		}
	}

	probeCtx, cancel := context.WithTimeout(ctx, providerAnswerTimeout)
	defer cancel()

	var answered atomic.Bool
	var answeredLatency atomic.Int64
	probeStart := time.Now()
	onFirst := func() {
		if answered.CompareAndSwap(false, true) {
			answeredLatency.Store(max(int64(1), time.Since(probeStart).Milliseconds()))
			cancel()
		}
	}

	noRetry := RetryPolicy{Enabled: false, MaxRetries: 0}
	streamClient := NewProviderClient(p, model.ModelID, min(max(model.MaxOutputTokens, 64), 256), client)
	history := []Message{{
		Role:      RoleUser,
		Content:   []Content{{Type: "text", Text: "hi"}},
		Timestamp: probeStart.UnixMilli(),
	}}
	reply, err := streamClient.StreamWithOptions(probeCtx, history, StreamOptions{
		Thinking:  ThinkingOff,
		MaxTokens: 64,
		Retry:     &noRetry,
	}, StreamCallbacks{
		OnText:         func(string) { onFirst() },
		OnThinking:     func(string) { onFirst() },
		OnToolUseStart: func(string, string) { onFirst() },
	})

	if answered.Load() {
		name := model.Name
		if name == "" {
			name = model.ModelID
		}
		return ProviderTestResult{
			OK:        true,
			LatencyMs: answeredLatency.Load(),
			Message:   name,
			Models:    listedModels,
		}
	}
	latency := time.Since(probeStart).Milliseconds()
	if err == nil && reply.StopReason != StopError && reply.StopReason != StopAborted {
		name := model.Name
		if name == "" {
			name = model.ModelID
		}
		return ProviderTestResult{OK: true, LatencyMs: max(int64(1), latency), Message: name, Models: listedModels}
	}
	msg := reply.ErrorMessage
	if msg == "" && err != nil {
		msg = err.Error()
	}
	if msg == "" {
		msg = "no response before timeout"
	}
	return ProviderTestResult{OK: false, LatencyMs: latency, Message: msg, Models: listedModels}
}
