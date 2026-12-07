// toolrun.go 定义单次工具调用上下文封装 ToolRun 及其全部类型化能力快捷入口。
package pluginsdk

import (
	"context"
	"encoding/json"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// ToolRun 封装当次工具调用载荷（Call）与已绑定 callId/sessionId 的宿主能力客户端（Host）。
type ToolRun struct {
	Call pluginapi.ToolCall
	Host *Host
}

// Progress 发送流式工具进度通知；当 p.CallID 为空时自动补齐当前工具的 CallID。
func (r ToolRun) Progress(ctx context.Context, p pluginapi.ToolProgress) error {
	if r.Host == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "tool run has nil host")
	}
	if p.CallID == "" {
		p.CallID = r.Call.CallID
	}
	return r.Host.ToolProgress(ctx, p)
}

// ProgressMessage 是发送纯文本阶段进度通知的便捷方法。
func (r ToolRun) ProgressMessage(ctx context.Context, message string) error {
	return r.Progress(ctx, pluginapi.ToolProgress{
		CallID:  r.Call.CallID,
		Message: message,
	})
}

// Secrets 返回绑定当次调用上下文的密钥封装/解封客户端。
func (r ToolRun) Secrets() *SecretsClient {
	return &SecretsClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// Settings 返回绑定当次调用上下文的插件设置客户端。
func (r ToolRun) Settings() *SettingsClient {
	return &SettingsClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// Store 返回绑定当次调用上下文的插件持久化 KV 存储客户端。
func (r ToolRun) Store() *KVClient {
	return &KVClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// SessionStore 返回绑定当前会话的会话级 KV 存储客户端。
func (r ToolRun) SessionStore() *SessionKVClient {
	return &SessionKVClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// Workspace 返回绑定当次调用上下文的工作区读取、CAS 写入、临时区、溢流产物与 Git 客户端。
func (r ToolRun) Workspace() *WorkspaceClient {
	return &WorkspaceClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// Exec 经宿主沙箱命令执行原语（process.exec）运行受控命令。
func (r ToolRun) Exec(ctx context.Context, req ExecRequest) (ExecResult, error) {
	if r.Host == nil {
		return ExecResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "tool run has nil host")
	}
	if req.CWD == "" {
		req.CWD = r.Call.CWD
	}
	var out ExecResult
	err := r.Host.callCapabilityJSON(ctx, pluginapi.CapProcessExec, "exec", r.Call.CallID, r.Call.SessionID, req, &out)
	return out, err
}

// Approve 经宿主统一审批卡（approval.request）发起人工审批。
func (r ToolRun) Approve(ctx context.Context, req ApproveRequest) (ApproveResult, error) {
	if r.Host == nil {
		return ApproveResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "tool run has nil host")
	}
	var out ApproveResult
	err := r.Host.callCapabilityJSON(ctx, pluginapi.CapApprovalRequest, "request", r.Call.CallID, r.Call.SessionID, req, &out)
	return out, err
}

// AskHuman 经宿主非审批人工提问通道（human.request）向用户收集输入（默认允许最长 30 分钟等待）。
func (r ToolRun) AskHuman(ctx context.Context, req AskHumanRequest) (AskHumanResult, error) {
	if r.Host == nil {
		return AskHumanResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "tool run has nil host")
	}
	if err := pluginapi.ValidateAskHumanAction(req.ActionURL, req.ActionLabel); err != nil {
		return AskHumanResult{}, err
	}
	var out AskHumanResult
	err := r.Host.callCapabilityJSON(ctx, pluginapi.CapHumanRequest, "ask", r.Call.CallID, r.Call.SessionID, req, &out)
	return out, err
}

// Fetch 经宿主网络代理（net.fetch，按清单域名白名单与 SSRF 防护校验）代发 HTTP(S) 请求。
func (r ToolRun) Fetch(ctx context.Context, req FetchRequest) (FetchResult, error) {
	if r.Host == nil {
		return FetchResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "tool run has nil host")
	}
	var out FetchResult
	err := r.Host.callCapabilityJSON(ctx, pluginapi.CapNetFetch, "fetch", r.Call.CallID, r.Call.SessionID, req, &out)
	return out, err
}

// Sessions 返回绑定当次调用上下文的会话查询与子会话客户端。
func (r ToolRun) Sessions() *SessionsClient {
	return &SessionsClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// Model 返回绑定当次调用上下文的宿主模型推理、生图与花销统计客户端。
func (r ToolRun) Model() *ModelClient {
	return &ModelClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// Media 返回绑定当次调用上下文的会话媒体存储客户端。
func (r ToolRun) Media() *MediaClient {
	return &MediaClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// Service 经宿主服务拓扑调用指定命名服务的方法。
func (r ToolRun) Service(ctx context.Context, service, method string, payload json.RawMessage) (pluginapi.ServiceCallResponse, error) {
	if r.Host == nil {
		return pluginapi.ServiceCallResponse{}, pluginapi.NewError(pluginapi.CodeProcessExited, "tool run has nil host")
	}
	return r.Host.CallService(ctx, pluginapi.ServiceCallRequest{
		Service:   service,
		Method:    method,
		SessionID: r.Call.SessionID,
		Payload:   payload,
	})
}
