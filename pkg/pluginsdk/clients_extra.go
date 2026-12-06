// clients_extra.go 定义会话、模型推理/生图/花销统计与媒体存储能力的类型化客户端。
package pluginsdk

import (
	"context"
	"encoding/json"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// SessionSummary 描述宿主返回的会话元信息摘要。
type SessionSummary struct {
	ID      string `json:"id"`
	Title   string `json:"title,omitempty"`
	CWD     string `json:"cwd,omitempty"`
	Status  string `json:"status,omitempty"`
	Updated int64  `json:"updatedAtUnix,omitempty"`
}

// SessionSendRequest 描述向目标会话写入消息或草稿的请求（sessions.write）。
type SessionSendRequest struct {
	SessionID string `json:"sessionId"`
	Text      string `json:"text"`
	Draft     bool   `json:"draft,omitempty"`
}

// SessionSendResult 是 sessions.write 返回的投递结果。
type SessionSendResult struct {
	OK      bool   `json:"ok"`
	TurnID  string `json:"turnId,omitempty"`
	Drafted bool   `json:"drafted,omitempty"`
}

// SpawnSubsessionRequest 描述拉起子会话的请求（sessions.subsession）。
type SpawnSubsessionRequest struct {
	Prompt string `json:"prompt"`
	Title  string `json:"title,omitempty"`
	CWD    string `json:"cwd,omitempty"`
}

// SessionsClient 封装会话读取、写入与子会话操作能力。
type SessionsClient struct {
	host      *Host
	callID    string
	sessionID string
}

// List 列举当前可见会话摘要（sessions.read）。
func (c *SessionsClient) List(ctx context.Context) ([]SessionSummary, error) {
	var resp struct {
		Sessions []SessionSummary `json:"sessions"`
	}
	err := c.host.callCapabilityJSON(ctx, pluginapi.CapSessionsRead, "list", c.callID, c.sessionID, nil, &resp)
	return resp.Sessions, err
}

// Get 读取指定会话的元信息摘要（sessions.read）。
func (c *SessionsClient) Get(ctx context.Context, sessionID string) (SessionSummary, error) {
	var resp struct {
		Session SessionSummary `json:"session"`
	}
	err := c.host.callCapabilityJSON(ctx, pluginapi.CapSessionsRead, "get", c.callID, c.sessionID, map[string]string{"sessionId": sessionID}, &resp)
	return resp.Session, err
}

// Send 向指定会话发送消息或草稿（sessions.write）。
func (c *SessionsClient) Send(ctx context.Context, req SessionSendRequest) (SessionSendResult, error) {
	var out SessionSendResult
	err := c.host.callCapabilityJSON(ctx, pluginapi.CapSessionsWrite, "send", c.callID, c.sessionID, req, &out)
	return out, err
}

// SpawnSubsession 创建子会话并返回新会话 ID（sessions.subsession）。
func (c *SessionsClient) SpawnSubsession(ctx context.Context, req SpawnSubsessionRequest) (string, error) {
	var resp struct {
		SessionID string `json:"sessionId"`
	}
	err := c.host.callCapabilityJSON(ctx, pluginapi.CapSessionsSubsession, "spawn", c.callID, c.sessionID, req, &resp)
	return resp.SessionID, err
}

// ModelMessage 表示模型补全请求中的单条对话消息。
type ModelMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ModelCompleteRequest 描述经宿主模型管线发起的补全请求（model.complete）。
type ModelCompleteRequest struct {
	Model       string         `json:"model,omitempty"`
	System      string         `json:"system,omitempty"`
	Messages    []ModelMessage `json:"messages"`
	MaxTokens   int            `json:"maxTokens,omitempty"`
	Temperature float64        `json:"temperature,omitempty"`
}

// ModelCompleteResult 是宿主模型管线返回的补全文本与用量信息。
type ModelCompleteResult struct {
	Text         string `json:"text"`
	Model        string `json:"model,omitempty"`
	InputTokens  int    `json:"inputTokens,omitempty"`
	OutputTokens int    `json:"outputTokens,omitempty"`
}

// ImageGenRequest 描述经宿主生图管线发起的图像生成请求（model.image）。
type ImageGenRequest struct {
	Prompt    string `json:"prompt"`
	Size      string `json:"size,omitempty"`
	Quality   string `json:"quality,omitempty"`
	Count     int    `json:"count,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
}

// GeneratedImage 描述 model.image 返回的单张生成图像媒体引用（ref 形如 media://<sid>/<file>）。
type GeneratedImage struct {
	Ref     string `json:"ref"`
	Mime    string `json:"mime"`
	Width   int    `json:"width,omitempty"`
	Height  int    `json:"height,omitempty"`
	Caption string `json:"caption,omitempty"`
}

// ImageGenResult 是宿主生图管线返回的媒体引用列表。
type ImageGenResult struct {
	Images []GeneratedImage `json:"images"`
}

// UsageScanRequest 描述用量统计扫描时间窗口与会话过滤条件（usage.scan）。
type UsageScanRequest struct {
	SinceUnix int64  `json:"sinceUnix,omitempty"`
	UntilUnix int64  `json:"untilUnix,omitempty"`
	Since     string `json:"since,omitempty"`
	Until     string `json:"until,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
}

// UsageScanResult 是宿主返回的花销与 token 汇总。
type UsageScanResult struct {
	InputTokens      int64             `json:"inputTokens"`
	OutputTokens     int64             `json:"outputTokens"`
	CacheReadTokens  int64             `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int64             `json:"cacheWriteTokens,omitempty"`
	Requests         int64             `json:"requests"`
	TotalCost        float64           `json:"totalCost,omitempty"`
	Entries          []json.RawMessage `json:"entries,omitempty"`
	Breakdown        json.RawMessage   `json:"breakdown,omitempty"`
}

// ModelClient 封装宿主模型补全、生图与花销查询能力（插件不接触明文 API Key）。
type ModelClient struct {
	host      *Host
	callID    string
	sessionID string
}

// Complete 调用宿主模型管线生成文本补全（model.complete）。
func (c *ModelClient) Complete(ctx context.Context, req ModelCompleteRequest) (ModelCompleteResult, error) {
	var out ModelCompleteResult
	err := c.host.callCapabilityJSON(ctx, pluginapi.CapModelComplete, "complete", c.callID, c.sessionID, req, &out)
	return out, err
}

// GenerateImage 调用宿主生图管线生成图片并返回 media:// 引用（model.image）。
func (c *ModelClient) GenerateImage(ctx context.Context, req ImageGenRequest) (ImageGenResult, error) {
	var out ImageGenResult
	err := c.host.callCapabilityJSON(ctx, pluginapi.CapModelImage, "generate", c.callID, c.sessionID, req, &out)
	return out, err
}

// ScanUsage 查询宿主记录的模型调用花销与 token 统计（usage.scan）。
func (c *ModelClient) ScanUsage(ctx context.Context, req UsageScanRequest) (UsageScanResult, error) {
	var out UsageScanResult
	err := c.host.callCapabilityJSON(ctx, pluginapi.CapUsageScan, "scan", c.callID, c.sessionID, req, &out)
	return out, err
}

// MediaSaveRequest 描述写入会话外置媒体存储的请求（media.rw）。
type MediaSaveRequest struct {
	Name       string `json:"name,omitempty"`
	MimeType   string `json:"mimeType"`
	DataBase64 string `json:"dataBase64"`
}

// MediaObject 描述外置媒体对象的元信息与 Base64 内容。
type MediaObject struct {
	URI        string `json:"uri"`
	MimeType   string `json:"mimeType,omitempty"`
	DataBase64 string `json:"dataBase64,omitempty"`
	Size       int64  `json:"size,omitempty"`
}

// MediaClient 封装会话外置媒体目录的读写能力（media.rw）。
type MediaClient struct {
	host      *Host
	callID    string
	sessionID string
}

// Save 将媒体字节写入外置存储并返回 media:// 引用（media.rw）。
func (c *MediaClient) Save(ctx context.Context, req MediaSaveRequest) (MediaObject, error) {
	var out MediaObject
	err := c.host.callCapabilityJSON(ctx, pluginapi.CapMediaRW, "save", c.callID, c.sessionID, req, &out)
	return out, err
}

// Read 按 media:// 引用读取媒体内容（media.rw）。
func (c *MediaClient) Read(ctx context.Context, uri string) (MediaObject, error) {
	var out MediaObject
	err := c.host.callCapabilityJSON(ctx, pluginapi.CapMediaRW, "read", c.callID, c.sessionID, map[string]string{"uri": uri}, &out)
	return out, err
}
