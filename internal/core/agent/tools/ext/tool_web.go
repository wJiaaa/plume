// tool_web.go 实现 Phase 6 只读网页搜索（web_search）与网页抓取（web_fetch）扩展工具。
package ext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/core/llm"
	"plume/internal/infra/redact"
)

// --- web_search ---

type webSearchTool struct {
	bundle *Bundle
}

type webSearchDetails struct {
	ProviderID string                   `json:"providerId,omitempty"`
	Query      string                   `json:"query,omitempty"`
	Count      int                      `json:"count,omitempty"`
	Truncated  bool                     `json:"truncated,omitempty"`
	ErrorCode  string                   `json:"errorCode,omitempty"`
	Sources    []websearch.SearchSource `json:"sources,omitempty"`
}

// ReadOnly 返回 true，网页检索为只读外部查询。
func (*webSearchTool) ReadOnly() bool { return true }

// Meta 返回 web_search 工具的系统提示词元信息。
func (*webSearchTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:    "web_search",
		Kind:    prompt.ToolKindSearch,
		Plugin:  PluginWeb,
		Builtin: true,
	}
}

// Definition 返回 web_search 工具的 JSON Schema 定义。
func (*webSearchTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "web_search",
		Description: "在互联网上检索实时信息（只读，最多返回 8 条结果、30 秒超时，结果已标注为不可信外部内容）。免配置默认通过内置浏览器搜必应（支持中英文、实时天气卡片、新闻与常规网页）；检索近期新闻或动态时可传 topic=\"news\" 以命中高速新闻通道。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "搜索关键词或问题（兼容别名 pattern / search）",
				},
				"topic": map[string]any{
					"type":        "string",
					"enum":        []string{"general", "news"},
					"description": "可选搜索主题：general（默认，常规网页/文档/天气/实时问答）或 news（新闻与近期热点，带时间戳）",
				},
			},
			"required": []string{"query"},
		},
	}
}

// Execute 调用已配置的网页搜索引擎路由并返回格式化检索结果。
func (t *webSearchTool) Execute(ctx context.Context, _ *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if t.bundle == nil || t.bundle.SearchEngine == nil {
		return agent.ToolOutput{Content: "网页搜索引擎未初始化。", IsError: true, Summary: "Search the web"}
	}
	aliasMap := make(map[string]string, len(websearch.QueryAliases))
	for _, alias := range websearch.QueryAliases {
		aliasMap[alias] = "query"
	}
	norm := remapJSONAliases(input, aliasMap)
	var args struct {
		Query string `json:"query"`
		Topic string `json:"topic"`
	}
	if err := json.Unmarshal(norm, &args); err != nil || strings.TrimSpace(args.Query) == "" {
		return agent.ToolOutput{
			Content:        "`query` is required.",
			IsError:        true,
			Summary:        "web_search: 缺少 query",
			SkipRepetition: true,
		}
	}

	out, err := t.bundle.SearchEngine.SearchWithRequest(ctx, websearch.SearchRequest{
		Query: args.Query,
		Topic: args.Topic,
	})
	if err != nil {
		status := ""
		if ctx.Err() != nil {
			status = "stopped"
		}
		code := ""
		var se *websearch.SearchError
		if errors.As(err, &se) {
			code = se.Code
		}
		return agent.ToolOutput{
			Content: redact.Text(err.Error()),
			IsError: true,
			Status:  status,
			Summary: websearch.DescribeSearch(args.Query),
			Details: marshalDetails(webSearchDetails{
				Query:     strings.TrimSpace(args.Query),
				ErrorCode: code,
			}),
		}
	}

	return agent.ToolOutput{
		Content: out.Formatted,
		IsError: false,
		Summary: websearch.DescribeSearch(out.Query),
		Details: marshalDetails(webSearchDetails{
			ProviderID: out.ProviderID,
			Query:      out.Query,
			Count:      out.Count,
			Truncated:  out.Result.Truncated,
			Sources:    out.Result.Sources,
		}),
	}
}

// --- web_fetch ---

type webFetchTool struct {
	bundle *Bundle
}

type webFetchDetails struct {
	URL         string               `json:"url,omitempty"`
	Status      int                  `json:"status,omitempty"`
	ContentType string               `json:"contentType,omitempty"`
	Bytes       int                  `json:"bytes,omitempty"`
	Truncated   bool                 `json:"truncated,omitempty"`
	Spill       *websearch.SpillInfo `json:"spill,omitempty"`
	SpillError  string               `json:"spillError,omitempty"`
}

// ReadOnly 返回 true，网页正文抓取为只读外部查询。
func (*webFetchTool) ReadOnly() bool { return true }

// Meta 返回 web_fetch 工具的系统提示词元信息。
func (*webFetchTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:    "web_fetch",
		Kind:    prompt.ToolKindView,
		Plugin:  PluginWeb,
		Builtin: true,
	}
}

// Definition 返回 web_fetch 工具的 JSON Schema 定义。
func (*webFetchTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "web_fetch",
		Description: "抓取单个网页或文本接口内容并转为可读 Markdown/原文（只读，≤2MB、同站 ≤3 跳、标注不可信内容，遇反爬或 JS 动态页自动通过内置浏览器渲染提取，超长全文自动落盘 scratch 供分段 read）。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{
					"type":        "string",
					"description": "要读取的 http:// 或 https:// 完整网址",
				},
				"format": map[string]any{
					"type":        "string",
					"enum":        []string{"text", "raw"},
					"description": "返回格式：text（默认，HTML 自动转 Markdown）或 raw（解码后原文）",
				},
			},
			"required": []string{"url"},
		},
	}
}

// Execute 经 SSRF 守卫抓取目标网页正文并按请求格式提取返回。
func (t *webFetchTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if t.bundle == nil || t.bundle.Fetcher == nil {
		return agent.ToolOutput{Content: "网页抓取引擎未初始化。", IsError: true, Summary: "Fetch"}
	}
	norm := remapJSONAliases(input, map[string]string{
		"uri":  "url",
		"href": "url",
	})
	var args struct {
		URL    string `json:"url"`
		Format string `json:"format"`
	}
	if err := json.Unmarshal(norm, &args); err != nil || strings.TrimSpace(args.URL) == "" {
		return agent.ToolOutput{
			Content:        "`url` is required.",
			IsError:        true,
			Summary:        "web_fetch: 缺少 url",
			SkipRepetition: true,
		}
	}

	format := websearch.FetchFormatText
	switch strings.ToLower(strings.TrimSpace(args.Format)) {
	case "", "text":
		format = websearch.FetchFormatText
	case "raw":
		format = websearch.FetchFormatRaw
	default:
		return agent.ToolOutput{
			Content:        fmt.Sprintf("不支持的 format 参数 %q（仅允许 text 或 raw）。", args.Format),
			IsError:        true,
			Summary:        "web_fetch: format 无效",
			SkipRepetition: true,
		}
	}

	sessionID := ""
	if tc != nil {
		sessionID = tc.SessionID
	}
	out, err := t.bundle.Fetcher.Fetch(ctx, websearch.FetchRequest{
		URL:        args.URL,
		Format:     format,
		SessionID:  sessionID,
		ReaderTool: "read",
	})
	if err != nil {
		status := ""
		if ctx.Err() != nil {
			status = "stopped"
		}
		return agent.ToolOutput{
			Content: redact.Text(err.Error()),
			IsError: true,
			Status:  status,
			Summary: websearch.DescribeFetch(args.URL),
		}
	}

	return agent.ToolOutput{
		Content: out.Formatted,
		IsError: false,
		Summary: websearch.DescribeFetch(out.URL),
		Details: marshalDetails(webFetchDetails{
			URL:         out.URL,
			Status:      out.Status,
			ContentType: out.ContentType,
			Bytes:       out.Bytes,
			Truncated:   out.Truncated,
			Spill:       out.Spill,
			SpillError:  out.SpillError,
		}),
	}
}
