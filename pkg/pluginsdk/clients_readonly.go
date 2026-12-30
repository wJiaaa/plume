// clients_readonly.go 定义文档文字层抽取（documents.extract）、只读脱敏用量聚合（usage.read）、
// 受控网页搜索（web.search）、可用工具清单（tools.list）与外部执行引擎目录（engine.list）的 Go SDK 类型化客户端。
package pluginsdk

import (
	"context"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// Documents 返回绑定到当前 Host 的文档文字层抽取客户端（documents.extract）。
func (h *Host) Documents() *DocumentsClient { return &DocumentsClient{host: h} }

// Usage 返回绑定到当前 Host 的只读用量统计客户端（usage.read）。
func (h *Host) Usage() *UsageClient { return &UsageClient{host: h} }

// WebSearch 返回绑定到当前 Host 的受控网页搜索客户端（web.search）。
func (h *Host) WebSearch() *WebSearchClient { return &WebSearchClient{host: h} }

// Documents 返回绑定当次工具调用上下文的文档文字层抽取客户端（documents.extract）。
func (r ToolRun) Documents() *DocumentsClient {
	return &DocumentsClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// Usage 返回绑定当次工具调用上下文的只读用量统计客户端（usage.read）。
func (r ToolRun) Usage() *UsageClient {
	return &UsageClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// WebSearch 返回绑定当次工具调用上下文的受控网页搜索客户端（web.search）。
func (r ToolRun) WebSearch() *WebSearchClient {
	return &WebSearchClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// DocumentsClient 封装宿主文档抽字能力（documents.extract）。
type DocumentsClient struct {
	host      *Host
	callID    string
	sessionID string
}

// Extract 从授权 media:// 引用或工作区文档路径抽取纯文本与页数信息（documents.extract/extract）。
func (c *DocumentsClient) Extract(ctx context.Context, req pluginapi.DocumentExtractRequest) (pluginapi.DocumentExtractResponse, error) {
	if c == nil || c.host == nil {
		return pluginapi.DocumentExtractResponse{}, pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	if err := req.Validate(); err != nil {
		return pluginapi.DocumentExtractResponse{}, err
	}
	var out pluginapi.DocumentExtractResponse
	err := c.host.callCapabilityJSON(
		ctx,
		pluginapi.CapDocumentsExtract,
		pluginapi.DocumentsExtractActionExtract,
		c.callID,
		c.sessionID,
		req,
		&out,
	)
	return out, err
}

// UsageClient 封装宿主无锁只读费用与 Token 聚合查询能力（usage.read）。
type UsageClient struct {
	host      *Host
	callID    string
	sessionID string
}

// Summary 查询指定时间区间或单个会话的脱敏用量与费用汇总（usage.read/summary）。
func (c *UsageClient) Summary(ctx context.Context, req pluginapi.UsageSummaryRequest) (pluginapi.UsageSummaryResponse, error) {
	if c == nil || c.host == nil {
		return pluginapi.UsageSummaryResponse{}, pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	if err := req.Validate(); err != nil {
		return pluginapi.UsageSummaryResponse{}, err
	}
	var out pluginapi.UsageSummaryResponse
	err := c.host.callCapabilityJSON(
		ctx,
		pluginapi.CapUsageRead,
		pluginapi.UsageReadActionSummary,
		c.callID,
		c.sessionID,
		req,
		&out,
	)
	if out.ByModel == nil {
		out.ByModel = []pluginapi.UsageModelBucket{}
	}
	if out.ByProvider == nil {
		out.ByProvider = []pluginapi.UsageProviderBucket{}
	}
	return out, err
}

// Hourly 查询指定时间区间内按 UTC 小时分桶的全库用量与费用汇总（usage.read/hourly）。
func (c *UsageClient) Hourly(ctx context.Context, req pluginapi.UsageHourlyRequest) (pluginapi.UsageHourlyResponse, error) {
	if c == nil || c.host == nil {
		return pluginapi.UsageHourlyResponse{}, pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	if err := req.Validate(); err != nil {
		return pluginapi.UsageHourlyResponse{}, err
	}
	var out pluginapi.UsageHourlyResponse
	err := c.host.callCapabilityJSON(
		ctx,
		pluginapi.CapUsageRead,
		pluginapi.UsageReadActionHourly,
		c.callID,
		c.sessionID,
		req,
		&out,
	)
	if out.Buckets == nil {
		out.Buckets = []pluginapi.UsageHourlyBucket{}
	}
	return out, err
}

// WebSearchClient 封装宿主受控网页搜索能力（web.search）。
type WebSearchClient struct {
	host      *Host
	callID    string
	sessionID string
}

// Search 通过宿主已配置搜索源执行脱敏网页搜索（web.search/search）。
func (c *WebSearchClient) Search(ctx context.Context, req pluginapi.WebSearchRequest) (pluginapi.WebSearchResponse, error) {
	if c == nil || c.host == nil {
		return pluginapi.WebSearchResponse{}, pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	if err := req.Validate(); err != nil {
		return pluginapi.WebSearchResponse{}, err
	}
	var out pluginapi.WebSearchResponse
	err := c.host.callCapabilityJSON(
		ctx,
		pluginapi.CapWebSearch,
		pluginapi.WebSearchActionSearch,
		c.callID,
		c.sessionID,
		req,
		&out,
	)
	if out.Sources == nil {
		out.Sources = []pluginapi.WebSearchSource{}
	}
	return out, err
}

// ToolMetaSummary 描述宿主当前会话已注册的单个工具元信息摘要（tools.list）。
type ToolMetaSummary struct {
	Name     string `json:"name"`
	Kind     string `json:"kind,omitempty"`
	Plugin   string `json:"plugin,omitempty"`
	Category string `json:"category,omitempty"`
	Builtin  bool   `json:"builtin,omitempty"`
}

// ToolsListResult 是查询会话可用工具目录后的返回结果（tools.list）。
type ToolsListResult struct {
	Tools []ToolMetaSummary `json:"tools"`
}

// EngineListRequest 描述查询宿主已注册外部执行引擎与缓存模型的筛选参数（engine.list）。
type EngineListRequest struct {
	IncludeModels *bool  `json:"includeModels,omitempty"`
	AgentID       string `json:"agentId,omitempty"`
}

// EngineModelSummary 描述单个外部执行引擎缓存的脱敏模型摘要（engine.list）。
type EngineModelSummary struct {
	ModelID          string `json:"modelId"`
	Name             string `json:"name"`
	ContextWindow    int    `json:"contextWindow,omitempty"`
	MaxOutputTokens  int    `json:"maxOutputTokens,omitempty"`
	SupportsThinking bool   `json:"supportsThinking,omitempty"`
	SupportsImages   bool   `json:"supportsImages,omitempty"`
	SupportsTools    bool   `json:"supportsTools,omitempty"`
}

// EngineListItem 描述单条已注册智能体执行引擎的只读状态与能力摘要（engine.list）。
type EngineListItem struct {
	ID           string                       `json:"id"`
	PluginID     string                       `json:"pluginId,omitempty"`
	EngineID     string                       `json:"engineId,omitempty"`
	Builtin      bool                         `json:"builtin,omitempty"`
	DisplayName  string                       `json:"displayName"`
	Description  string                       `json:"description,omitempty"`
	Icon         string                       `json:"icon,omitempty"`
	ModelMode    pluginapi.EngineModelMode    `json:"modelMode"`
	Capabilities pluginapi.EngineCapabilities `json:"capabilities"`
	NativeTools  []string                     `json:"nativeTools,omitempty"`
	Status       string                       `json:"status"`
	ModelCount   int                          `json:"modelCount"`
	Models       []EngineModelSummary         `json:"models,omitempty"`
	ErrorSummary string                       `json:"errorSummary,omitempty"`
}

// EngineListResult 是查询宿主已注册智能体执行引擎列表的返回结果（engine.list）。
type EngineListResult struct {
	Agents []EngineListItem `json:"agents"`
	Total  int              `json:"total"`
}

// ListTools 查询目标会话当前可用的全部工具元信息摘要（tools.list）；sessionID 为空时返回顶层默认工具集合。
func (h *Host) ListTools(ctx context.Context, sessionID string) (ToolsListResult, error) {
	return listToolsWithBinding(ctx, h, "", sessionID)
}

// ListTools 查询当前工具调用所属会话可用的全部工具元信息摘要（tools.list）。
func (r ToolRun) ListTools(ctx context.Context) (ToolsListResult, error) {
	return listToolsWithBinding(ctx, r.Host, r.Call.CallID, r.Call.SessionID)
}

func listToolsWithBinding(ctx context.Context, host *Host, callID, sessionID string) (ToolsListResult, error) {
	if host == nil {
		return ToolsListResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	sid := strings.TrimSpace(sessionID)
	var payload any
	if sid != "" {
		payload = map[string]string{"sessionId": sid}
	}
	var out ToolsListResult
	err := host.callCapabilityJSON(ctx, pluginapi.CapToolsList, "list", callID, sid, payload, &out)
	if out.Tools == nil {
		out.Tools = []ToolMetaSummary{}
	}
	return out, err
}

// ListEngines 查询宿主当前已注册的外部执行引擎目录及其缓存模型摘要（engine.list）。
func (h *Host) ListEngines(ctx context.Context, req EngineListRequest) (EngineListResult, error) {
	return listEnginesWithBinding(ctx, h, "", "", req)
}

// ListEngines 在工具调用上下文内查询宿主当前已注册的外部执行引擎目录及其缓存模型摘要（engine.list）。
func (r ToolRun) ListEngines(ctx context.Context, req EngineListRequest) (EngineListResult, error) {
	return listEnginesWithBinding(ctx, r.Host, r.Call.CallID, r.Call.SessionID, req)
}

func listEnginesWithBinding(ctx context.Context, host *Host, callID, sessionID string, req EngineListRequest) (EngineListResult, error) {
	if host == nil {
		return EngineListResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	var out EngineListResult
	err := host.callCapabilityJSON(ctx, pluginapi.CapEngineList, "list", callID, sessionID, req, &out)
	if out.Agents == nil {
		out.Agents = []EngineListItem{}
	}
	return out, err
}
