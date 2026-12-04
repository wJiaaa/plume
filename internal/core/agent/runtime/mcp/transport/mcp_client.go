// mcp_client.go 在 JSON-RPC 会话之上封装标准 MCP 客户端协议方法：
// initialize、tools/list、tools/call、resources/list、resources/read、prompts/list 与 prompts/get。
package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

// ClientInfo 描述客户端身份与版本号。
type ClientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Client 表示已连接到单台 MCP 服务器的协议客户端。
type Client struct {
	session *Session
	tr      Transport

	mu              sync.RWMutex
	protocolVersion string
	capabilities    ServerCapabilities
}

// NewClient 在指定 Transport 之上构造 MCP 客户端（需调用 Connect 完成握手）。
func NewClient(tr Transport) *Client {
	return &Client{
		session: NewSession(tr),
		tr:      tr,
	}
}

// Session 返回底层 JSON-RPC 会话，供调用方注册 elicitation/create 或列表变更通知处理器。
func (c *Client) Session() *Session {
	return c.session
}

// Capabilities 返回握手协商得到的服务端能力集。
func (c *Client) Capabilities() ServerCapabilities {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.capabilities
}

// ProtocolVersion 返回最终协商通过的协议版本。
func (c *Client) ProtocolVersion() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.protocolVersion
}

// Connect 启动底层传输、完成 initialize 握手并发送 notifications/initialized。
func (c *Client) Connect(ctx context.Context, info ClientInfo, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = DefaultConnectTimeout
	}
	if info.Name == "" {
		info.Name = "plume"
	}
	if info.Version == "" {
		info.Version = "0.1.0"
	}
	if err := c.session.Start(ctx); err != nil {
		return err
	}

	initParams := map[string]any{
		"protocolVersion": ProtocolVersionLatest,
		"capabilities": map[string]any{
			"elicitation": map[string]any{
				"form": map[string]any{},
			},
		},
		"clientInfo": info,
	}
	var initResp struct {
		ProtocolVersion string             `json:"protocolVersion"`
		Capabilities    ServerCapabilities `json:"capabilities"`
	}
	if err := c.session.Call(ctx, "initialize", initParams, CallOptions{Timeout: timeout}, &initResp); err != nil {
		_ = c.Close() // 握手失败时回收底层传输，向上返回主握手错误
		return err
	}

	c.mu.Lock()
	c.protocolVersion = initResp.ProtocolVersion
	c.capabilities = initResp.Capabilities
	c.mu.Unlock()

	if sh, ok := c.tr.(*StreamableHTTPTransport); ok && initResp.ProtocolVersion != "" {
		sh.SetProtocolVersion(initResp.ProtocolVersion)
	}
	if err := c.session.Notify(ctx, "notifications/initialized", map[string]any{}); err != nil {
		_ = c.Close() // 发送 initialized 失败时关闭传输释放资源
		return err
	}
	return nil
}

// ListTools 分页拉取服务端全部工具定义（最多 MaxListPages 页）。
func (c *Client) ListTools(ctx context.Context, timeout time.Duration) ([]RawTool, error) {
	if timeout <= 0 {
		timeout = DefaultConnectTimeout
	}
	var all []RawTool
	cursor := ""
	for page := 0; page < MaxListPages; page++ {
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		}
		var resp struct {
			Tools      []RawTool `json:"tools"`
			NextCursor string    `json:"nextCursor"`
		}
		if err := c.session.Call(ctx, "tools/list", params, CallOptions{Timeout: timeout}, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Tools...)
		if resp.NextCursor == "" {
			break
		}
		cursor = resp.NextCursor
	}
	return all, nil
}

// CallTool 调用指定工具，支持进度通知并自动按进度重置 5 分钟无动静超时。
func (c *Client) CallTool(ctx context.Context, name string, arguments map[string]any, opts CallOptions) (CallToolResponse, error) {
	if arguments == nil {
		arguments = map[string]any{}
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultCallTimeout
	}
	opts.ResetTimeoutOnUpdate = true
	params := map[string]any{
		"name":      name,
		"arguments": arguments,
	}
	var resp CallToolResponse
	if err := c.session.Call(ctx, "tools/call", params, opts, &resp); err != nil {
		return CallToolResponse{}, err
	}
	return resp, nil
}

// ListResources 分页拉取服务端声明的资源列表（服务端未声明 resources 能力时直接返回空）。
func (c *Client) ListResources(ctx context.Context, timeout time.Duration) ([]ResourceListing, error) {
	if c.Capabilities().Resources == nil {
		return nil, nil
	}
	if timeout <= 0 {
		timeout = DefaultConnectTimeout
	}
	var all []ResourceListing
	cursor := ""
	for page := 0; page < MaxListPages; page++ {
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		}
		var resp struct {
			Resources  []ResourceListing `json:"resources"`
			NextCursor string            `json:"nextCursor"`
		}
		if err := c.session.Call(ctx, "resources/list", params, CallOptions{Timeout: timeout}, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Resources...)
		if resp.NextCursor == "" {
			break
		}
		cursor = resp.NextCursor
	}
	return all, nil
}

// ReadResource 按 URI 读取服务端资源内容段列表（支持文本与二进制 Blob）。
func (c *Client) ReadResource(ctx context.Context, uri string, timeout time.Duration) ([]ResourceContent, error) {
	if timeout <= 0 {
		timeout = DefaultCallTimeout
	}
	var resp struct {
		Contents []ResourceContent `json:"contents"`
	}
	if err := c.session.Call(ctx, "resources/read", map[string]any{"uri": uri}, CallOptions{Timeout: timeout}, &resp); err != nil {
		return nil, err
	}
	return resp.Contents, nil
}

// ListPrompts 分页拉取服务端声明的提示词列表（服务端未声明 prompts 能力时直接返回空）。
func (c *Client) ListPrompts(ctx context.Context, timeout time.Duration) ([]PromptEntry, error) {
	if c.Capabilities().Prompts == nil {
		return nil, nil
	}
	if timeout <= 0 {
		timeout = DefaultConnectTimeout
	}
	var all []PromptEntry
	cursor := ""
	for page := 0; page < MaxListPages; page++ {
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		}
		var resp struct {
			Prompts    []PromptEntry `json:"prompts"`
			NextCursor string        `json:"nextCursor"`
		}
		if err := c.session.Call(ctx, "prompts/list", params, CallOptions{Timeout: timeout}, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Prompts...)
		if resp.NextCursor == "" {
			break
		}
		cursor = resp.NextCursor
	}
	return all, nil
}

// GetPrompt 按名称和参数调用 prompts/get 获取展开后的消息列表。
func (c *Client) GetPrompt(ctx context.Context, name string, args map[string]string, timeout time.Duration) ([]PromptMessage, error) {
	if timeout <= 0 {
		timeout = DefaultCallTimeout
	}
	params := map[string]any{"name": name}
	if len(args) > 0 {
		params["arguments"] = args
	}
	var resp struct {
		Messages []PromptMessage `json:"messages"`
	}
	if err := c.session.Call(ctx, "prompts/get", params, CallOptions{Timeout: timeout}, &resp); err != nil {
		return nil, err
	}
	return resp.Messages, nil
}

// Close 关闭底层传输与 JSON-RPC 会话。
func (c *Client) Close() error {
	return c.session.Close()
}

// ParseRawJSON 辅助解码任意 JSON 对象（便于扩展测试与调用方解构）。
func ParseRawJSON(raw json.RawMessage, dst any) error {
	return json.Unmarshal(raw, dst)
}

func canonicalIDKey(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return "s:" + s
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		return n.String()
	}
	return string(raw)
}

func marshalOptionalParams(params any) (json.RawMessage, error) {
	if params == nil {
		return nil, nil
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("mcp rpc marshal params: %w", err)
	}
	return raw, nil
}

func injectProgressToken(params any, token string) any {
	raw, err := json.Marshal(params)
	if err != nil {
		return params
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return params
	}
	meta, _ := obj["_meta"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
	}
	meta["progressToken"] = token
	obj["_meta"] = meta
	return obj
}

func resetTimer(t *time.Timer, d time.Duration) {
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
	t.Reset(d)
}

func (s *Session) sendRPCError(id json.RawMessage, code int, msg string) {
	_ = s.tr.Send(s.sessionCtx, Message{ // 发送协议错误回执失败时通道已断开，交由 onClose 统一收尾
		JSONRPC: "2.0",
		ID:      id,
		Error:   &RPCError{Code: code, Message: msg},
	})
}

func (s *Session) handleProgressNotification(raw json.RawMessage) {
	var p Progress
	if err := json.Unmarshal(raw, &p); err != nil {
		return
	}
	tokKey := fmt.Sprint(p.Token)
	s.mu.RLock()
	call := s.progressByTok[tokKey]
	s.mu.RUnlock()
	if call == nil {
		return
	}
	select {
	case call.resetCh <- struct{}{}:
	default:
	}
	if call.onProg != nil {
		call.onProg(p)
	}
}

func (s *Session) closedErr() error {
	s.mu.RLock()
	cerr := s.closeErr
	s.mu.RUnlock()
	if cerr != nil {
		return fmt.Errorf("%w: %v", ErrClosed, cerr)
	}
	return ErrClosed
}

func (s *Session) dispatchServerRequest(reqCtx context.Context, req Message, h RequestHandler) {
	if h == nil {
		s.sendRPCError(req.ID, CodeMethodNotFound, fmt.Sprintf("method not supported: %s", req.Method))
		return
	}
	res, err := h(reqCtx, req.Params)
	if err != nil {
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) {
			s.sendRPCError(req.ID, rpcErr.Code, rpcErr.Message)
		} else {
			s.sendRPCError(req.ID, CodeInternalError, err.Error())
		}
		return
	}
	raw, merr := json.Marshal(res)
	if merr != nil {
		s.sendRPCError(req.ID, CodeInternalError, merr.Error())
		return
	}
	_ = s.tr.Send(s.sessionCtx, Message{JSONRPC: "2.0", ID: req.ID, Result: raw}) // 回执发送失败由底层断连回调接管
}

func (s *Session) sendCancelled(idRaw json.RawMessage, reason string) {
	var idVal any
	_ = json.Unmarshal(idRaw, &idVal) // 最佳努力解码请求 ID，失败时按 nil 跳过
	cctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.Notify(cctx, "notifications/cancelled", map[string]any{"requestId": idVal, "reason": reason}) // 尽力通知服务端取消，不阻断调用方返回
}
