// openai_responses.go 实现 OpenAI Responses 协议（/v1/responses）的流式调用客户端。
package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"plume/internal/core/llm"
)

// errResponsesStreamDone 用于在收到终态 SSE 事件（response.completed/incomplete）后立即停止读取，
// 避免上游在终态事件后关闭或重置连接把已成功回复误判为流中断。
var errResponsesStreamDone = errors.New("responses stream done")

// OpenAIResponsesConfig 描述一个 OpenAI Responses 协议端点。
type OpenAIResponsesConfig struct {
	BaseURL     string
	APIKey      string
	TokenSource func(context.Context) (string, error)
	Model       string
	Provider    string
	Route       string
	MaxTokens   int
	Client      *http.Client
	Retry       *llm.RetryPolicy
	Sleep       func(context.Context, time.Duration) error
}

// OpenAIResponses 使用 `/v1/responses` 流式调用模型。
type OpenAIResponses struct {
	config OpenAIResponsesConfig
}

// NewOpenAIResponses 构造 OpenAI Responses 客户端。
func NewOpenAIResponses(config OpenAIResponsesConfig) *OpenAIResponses {
	return &OpenAIResponses{config: config}
}

// EndpointURL 返回该客户端配置的上游接口根地址，供压缩热缓存窗口等厂商规则查询。
func (o *OpenAIResponses) EndpointURL() string {
	return o.config.BaseURL
}

// Stream 以默认选项流式调用模型。
func (o *OpenAIResponses) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return o.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (o *OpenAIResponses) compatEndpoint(providerID string) llm.CompatEndpoint {
	pid := strings.TrimSpace(providerID)
	if pid == "" {
		pid = "openai"
	}
	return llm.CompatEndpoint{
		ProviderID:   pid,
		BaseURL:      o.config.BaseURL,
		WireProtocol: llm.APIOpenAIResponses,
		ModelID:      o.config.Model,
	}
}

// StreamWithOptions 发起带思考档位、多模态工具结果、运行期 400 降级自愈与双轨热生效重试的 Responses 流式请求。
func (o *OpenAIResponses) StreamWithOptions(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	providerID := o.config.Provider
	if providerID == "" {
		providerID = "openai"
	}
	ep := o.compatEndpoint(providerID)
	dialect := llm.ResolveVendorThinking(ep.BaseURL, ep.ModelID)
	requiredHeaders := llm.RequiredSessionHeaders(o.config.BaseURL, opts.SessionID)
	return llm.RunWithCompatRetry(ctx, o.config.Retry, opts.Retry, opts.RetrySource, o.config.Sleep, cb,
		func(startedAt time.Time) (llm.Message, bool, llm.SentParams, error) {
			return o.streamOnce(ctx, history, opts, cb, startedAt, requiredHeaders)
		},
		func(errText string, sent *llm.SentParams) bool {
			pairMoved := learnResponsesToolPairing(ep, errText)
			imgMoved := learnResponsesToolImages(ep, errText, sent)
			sysMoved := learnResponsesSystemFallback(ep, errText, sent)
			effortMoved := llm.LearnEffortClamp(ep, errText, sent)
			paramMoved := llm.LearnDroppedParamFor(ep, errText, sent, responsesDroppedParamsAllowlist...)
			leadMoved := learnLeadingReasoning(ep, dialect, errText)
			if pairMoved || imgMoved || sysMoved || effortMoved || paramMoved || leadMoved {
				return true
			}
			return llm.LearnReasoningCompat(ep, errText)
		},
	)
}

func (o *OpenAIResponses) streamOnce(
	ctx context.Context,
	history []llm.Message,
	opts llm.StreamOptions,
	cb llm.StreamCallbacks,
	startedAt time.Time,
	requiredHeaders map[string]string,
) (llm.Message, bool, llm.SentParams, error) {
	providerName := o.config.Provider
	if providerName == "" {
		providerName = "openai"
	}
	codec := llm.NewToolNameCodec(opts.Tools, history)
	st := newResponsesStreamState(providerName, o.config.Model, startedAt, codec, cb)

	req, sentParams, err := o.newRequestCompat(ctx, providerName, history, opts, codec, requiredHeaders)
	if err != nil {
		return st.failed(ctx, sentParams, err)
	}
	client := prepareResponsesHTTPClient(o.config.Client, opts.Route, o.config.Route)
	resp, err := client.Do(req)
	if err != nil {
		return st.failed(ctx, sentParams, llm.ClassifyTransportError(err))
	}
	defer resp.Body.Close()
	if err := validateResponsesHTTPResponse(resp); err != nil {
		return st.failed(ctx, sentParams, err)
	}
	streamErr := llm.ReadEventsWithTimeout(ctx, resp.Body, opts.IdleTimeout, st.handleEvent)
	return st.finalize(ctx, sentParams, streamErr)
}

func (o *OpenAIResponses) newRequest(ctx context.Context, history []llm.Message, opts llm.StreamOptions) (*http.Request, error) {
	codec := llm.NewToolNameCodec(opts.Tools, history)
	req, _, err := o.newRequestCompat(ctx, o.config.Provider, history, opts, codec, llm.RequiredSessionHeaders(o.config.BaseURL, opts.SessionID))
	return req, err
}

func (o *OpenAIResponses) newRequestCompat(
	ctx context.Context,
	providerID string,
	history []llm.Message,
	opts llm.StreamOptions,
	codec *llm.ToolNameCodec,
	requiredHeaders map[string]string,
) (*http.Request, llm.SentParams, error) {
	maxTokens := resolveOpenAIMaxTokens(o.config.MaxTokens, opts)

	route := strings.TrimSpace(opts.Route)
	if route == "" {
		route = strings.TrimSpace(o.config.Route)
	}
	payload, sent, cacheHeaders, err := buildResponsesPayload(o.compatEndpoint(providerID), route, maxTokens, history, opts, codec)
	if err != nil {
		return nil, sent, err
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, sent, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, llm.JoinURL(o.config.BaseURL, "/v1/responses"), bytes.NewReader(body))
	if err != nil {
		return nil, sent, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "text/event-stream")
	req.Header.Set("user-agent", "Plume")
	bearer, err := resolveResponsesBearer(ctx, o.config.APIKey, o.config.TokenSource)
	if err != nil {
		return nil, sent, err
	}
	if bearer != "" {
		req.Header.Set("authorization", "Bearer "+bearer)
	}
	for k, v := range cacheHeaders {
		req.Header.Set(k, v)
	}
	for k, v := range requiredHeaders {
		req.Header.Set(k, v)
	}
	return req, sent, nil
}
