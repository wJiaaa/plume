// clients_readonly.go 定义文档文字层抽取（documents.extract）、只读脱敏用量聚合（usage.read）
// 与受控网页搜索（web.search）的 Go SDK 类型化客户端及 Host / ToolRun 快捷入口。
package pluginsdk

import (
	"context"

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
