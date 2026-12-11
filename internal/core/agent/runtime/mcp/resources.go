// resources.go 实现兼容 internal/core/workspace/resources.Handler 接口的 mcp:// 只读资源处理器，
// 支持列举所有已连接服务资源与读取文本/二进制资源（兼容 per-session 独立连接与原始 URI 保真）。
package mcp

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"

	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/core/agent/runtime/mcp/transport"
	"plume/internal/core/workspace/resources"
)

// ResourceItem 描述单台已连接 MCP 服务声明的可发现资源条目。
type ResourceItem struct {
	Server      string
	URI         string
	Name        string
	Description string
	MimeType    string
}

// ResourcePayload 描述从服务端 resources/read 读回的单段文本或原始二进制资源。
type ResourcePayload struct {
	URI      string
	MimeType string
	Text     string
	IsBinary bool
	Binary   []byte
}

// SetDocumentPreviewOpener 挂接 Phase 8 统一只读文档预览面板回调。
func (m *Manager) SetDocumentPreviewOpener(opener DocumentPreviewOpener) {
	m.openerMu.Lock()
	m.opener = opener
	m.openerMu.Unlock()
}

// OpenDocumentPreview 经安全校验与内容寻址只读句柄触发已挂接的 DocumentPreviewOpener。
func (m *Manager) OpenDocumentPreview(ctx context.Context, sessionID string, doc DocumentRef) error {
	m.openerMu.RLock()
	opener := m.opener
	m.openerMu.RUnlock()
	if opener == nil {
		return errors.New("mcp: document preview opener is not configured")
	}
	if !content.IsValidDocumentList([]DocumentRef{doc}) {
		return errors.New("mcp: invalid document ref")
	}
	req := m.documents.BuildPreviewRequest(sessionID, doc)
	return opener.OpenDocumentPreview(ctx, req)
}

// ListResources 并发汇总全部已连接 MCP 服务声明的资源列表；单台失败跳过不阻断其他服务。
func (m *Manager) ListResources(ctx context.Context) []ResourceItem {
	m.mu.RLock()
	order := append([]string(nil), m.order...)
	slotsCopy := make([]*slot, 0, len(order))
	for _, id := range order {
		if sl, ok := m.slots[id]; ok {
			slotsCopy = append(slotsCopy, sl)
		}
	}
	m.mu.RUnlock()

	type slotRes struct {
		items []ResourceItem
	}
	results := make([]slotRes, len(slotsCopy))
	var wg sync.WaitGroup
	for i, sl := range slotsCopy {
		sl.mu.Lock()
		st := sl.state
		client := sl.client
		srvName := sl.server.Name
		sl.mu.Unlock()
		if st != StateConnected || client == nil {
			continue
		}
		wg.Add(1)
		go func(idx int, c *transport.Client, sname string) {
			defer wg.Done()
			listed, err := c.ListResources(ctx, m.connectTimeout)
			if err != nil || len(listed) == 0 {
				return
			}
			sanitized := content.Sanitize(sname)
			items := make([]ResourceItem, len(listed))
			for j, r := range listed {
				items[j] = ResourceItem{
					Server:      sanitized,
					URI:         r.URI,
					Name:        r.Name,
					Description: r.Description,
					MimeType:    r.MimeType,
				}
			}
			results[idx].items = items
		}(i, client, srvName)
	}
	wg.Wait()

	var all []ResourceItem
	for _, r := range results {
		all = append(all, r.items...)
	}
	return all
}

// ReadResourceRaw 按清洗后的服务段与原始资源 URI 读取文本或解码后的原始二进制内容。
// 若该服务配置了 per-session，自动路由到当前会话自己的独立连接。
func (m *Manager) ReadResourceRaw(ctx context.Context, serverSeg, uri, sessionID string) ([]ResourcePayload, error) {
	shared, ok := m.findSlotBySanitizedName(serverSeg)
	if !ok {
		return nil, fmt.Errorf("%w: 没有叫 %q 的 MCP 服务器", resources.ErrNotFound, serverSeg)
	}
	shared.mu.Lock()
	serverID := shared.server.ID
	shared.mu.Unlock()

	target, ok := m.slotForCall(serverID, sessionID)
	if !ok {
		return nil, fmt.Errorf("%w: MCP 服务器 %q 未连接", resources.ErrNotFound, serverSeg)
	}
	if err := m.waitSlotReady(ctx, target, 0); err != nil {
		return nil, err
	}

	target.mu.Lock()
	st := target.state
	client := target.client
	target.mu.Unlock()
	if st != StateConnected || client == nil {
		return nil, fmt.Errorf("MCP 服务器 %q 没有连上", serverSeg)
	}

	rawContents, err := client.ReadResource(ctx, uri, m.callTimeout)
	if err != nil {
		return nil, fmt.Errorf("%s", sanitizeSlotText(target, err.Error()))
	}
	out := make([]ResourcePayload, 0, len(rawContents))
	for _, item := range rawContents {
		if item.Text != nil {
			out = append(out, ResourcePayload{
				URI:      item.URI,
				MimeType: item.MimeType,
				Text:     *item.Text,
			})
			continue
		}
		if item.Blob != "" {
			if est := content.EstimateB64Bytes(item.Blob); est > content.MaxDocumentBytes {
				return nil, fmt.Errorf("mcp resource %s exceeds %s binary size limit", uri, content.FormatSize(content.MaxDocumentBytes))
			}
			decoded, derr := base64.StdEncoding.DecodeString(item.Blob)
			if derr != nil {
				return nil, fmt.Errorf("mcp resource %s invalid base64 blob: %w", uri, derr)
			}
			if len(decoded) > content.MaxDocumentBytes {
				return nil, fmt.Errorf("mcp resource %s exceeds %s binary size limit", uri, content.FormatSize(content.MaxDocumentBytes))
			}
			out = append(out, ResourcePayload{
				URI:      item.URI,
				MimeType: item.MimeType,
				IsBinary: true,
				Binary:   decoded,
			})
		}
	}
	return out, nil
}

func (m *Manager) findSlotBySanitizedName(seg string) (*slot, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, id := range m.order {
		sl, ok := m.slots[id]
		if !ok {
			continue
		}
		sl.mu.Lock()
		name := sl.server.Name
		sl.mu.Unlock()
		if content.Sanitize(name) == seg {
			return sl, true
		}
	}
	return nil, false
}

// ResourceHandler 返回可直接注册至 resources.Router 的只读 mcp:// 协议处理器。
func (m *Manager) ResourceHandler() resources.Handler {
	return &mcpResourceHandler{mgr: m}
}

type mcpResourceHandler struct {
	mgr *Manager
}

// Scheme 返回 mcp:// 协议名。
func (h *mcpResourceHandler) Scheme() string { return resources.SchemeMCP }

// Description 返回 mcp:// 资源协议的使用说明文案。
func (h *mcpResourceHandler) Description() string {
	return "`mcp://` 列出 MCP 服务器声明的资源；`mcp://<服务器>/<资源>` 读其中一个"
}

// Writable 返回 false，MCP 资源协议仅支持只读访问。
func (h *mcpResourceHandler) Writable() bool { return false }

// List 枚举所有已连接 MCP 服务器声明的只读资源条目。
func (h *mcpResourceHandler) List(ctx context.Context, _ resources.Scope) ([]resources.Entry, error) {
	items := h.mgr.ListResources(ctx)
	entries := make([]resources.Entry, len(items))
	for i, it := range items {
		desc := it.Name
		if desc == "" {
			desc = it.Description
		}
		entries[i] = resources.Entry{
			Value:       fmt.Sprintf("mcp://%s/%s", it.Server, it.URI),
			Description: desc,
		}
	}
	return entries, nil
}

// Resolve 按 mcp://<服务器>/<资源> 解析并读取远端 MCP 服务器暴露的资源正文。
func (h *mcpResourceHandler) Resolve(ctx context.Context, parsed resources.ParsedURL, scope resources.Scope) (resources.Resource, error) {
	const usage = "地址是 `mcp://<服务器>/<资源>`。`mcp://` 可以列出有哪些。"
	if len(parsed.Segments) == 0 {
		return resources.Resource{}, fmt.Errorf("%w: %s", resources.ErrInvalidURL, usage)
	}
	server := parsed.Segments[0]
	// 直接从原始 parsed.Path 切片，避免 parsed.Segments 吃掉 file:///var/log/x 中的空路径段。
	idx := strings.Index(parsed.Path, server)
	if idx < 0 || idx+len(server)+1 >= len(parsed.Path) {
		return resources.Resource{}, fmt.Errorf("%w: %s", resources.ErrInvalidURL, usage)
	}
	uri := parsed.Path[idx+len(server)+1:]
	if uri == "" {
		return resources.Resource{}, fmt.Errorf("%w: %s", resources.ErrInvalidURL, usage)
	}

	payloads, err := h.mgr.ReadResourceRaw(ctx, server, uri, scope.SessionID)
	if err != nil {
		return resources.Resource{}, fmt.Errorf("读不到 %s：%w", uri, err)
	}
	if len(payloads) == 0 {
		return resources.Resource{}, fmt.Errorf("%w: %s 返回了空内容", resources.ErrNotFound, uri)
	}

	var textParts []string
	contentType := "text/plain"
	for _, p := range payloads {
		if !p.IsBinary {
			if p.MimeType != "" && contentType == "text/plain" {
				contentType = p.MimeType
			}
			textParts = append(textParts, p.Text)
			continue
		}
		if p.MimeType != "" && len(textParts) == 0 {
			contentType = p.MimeType
		}
		textParts = append(textParts, h.formatBinaryPayload(p, uri, scope))
	}

	return resources.Resource{
		URL:         parsed.Raw,
		Content:     strings.Join(textParts, "\n\n"),
		ContentType: contentType,
		Label:       fmt.Sprintf("MCP 服务器“%s”提供的 %s", server, uri),
		Origin:      resources.OriginMCP(server),
	}, nil
}

func (h *mcpResourceHandler) formatBinaryPayload(p ResourcePayload, uri string, scope resources.Scope) string {
	mime := p.MimeType
	if mime == "" {
		mime = "application/octet-stream"
	}
	sizeStr := content.FormatSize(len(p.Binary))
	if h.mgr.scratchMgr != nil && scope.SessionID != "" && strings.HasPrefix(mime, "image/") && len(p.Binary) <= content.MaxImageBytes {
		ext := strings.TrimPrefix(mime, "image/")
		if saved, err := h.mgr.scratchMgr.SaveMCPImage(scope.SessionID, ext, p.Binary); err == nil {
			return fmt.Sprintf("[binary image resource %s (%s, %s) saved at %s]", uri, mime, sizeStr, saved)
		}
	}
	if h.mgr.documents != nil && scope.SessionID != "" && len(p.Binary) <= content.MaxDocumentBytes {
		if ref, err := h.mgr.documents.SaveBytes(scope.SessionID, p.Binary, mime, uri); err == nil && ref != nil {
			return fmt.Sprintf("[binary document resource %s (%s, %s) saved for preview as %s]", uri, mime, sizeStr, ref.ID)
		}
	}
	return fmt.Sprintf("[binary resource %s (%s, %s)]", uri, mime, sizeStr)
}

// Locate 返回空路径，远端 MCP 资源不对应宿主机本地文件。
func (h *mcpResourceHandler) Locate(context.Context, resources.ParsedURL, resources.Scope) (string, error) {
	return "", nil
}

// Write 拒绝写入并固定返回 resources.ErrReadOnly。
func (h *mcpResourceHandler) Write(context.Context, resources.ParsedURL, string, resources.Scope) error {
	return resources.ErrReadOnly
}
