// clients_runtime.go 定义会话、模型推理/生图/花销统计、媒体存储与受控子进程 stdio 能力的类型化客户端。
package pluginsdk

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"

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

// ProcessResolveRequest 描述探测白名单可执行文件位置的请求（process.stdio/resolve）。
type ProcessResolveRequest struct {
	Binary       string `json:"binary"`
	OverridePath string `json:"overridePath,omitempty"`
}

// ProcessResolveResult 是受控子进程二进制探测结果。
type ProcessResolveResult struct {
	Found       bool   `json:"found"`
	Path        string `json:"path,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	SSHEnvVar   string `json:"sshEnvVar,omitempty"`
	Platform    string `json:"platform,omitempty"`
}

// ProcessTempDirSeedFile 描述在启用 TempDir 时由宿主从用户目录只读复制到私有临时目录的单个非受保护配置小文件。
type ProcessTempDirSeedFile struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

// ProcessSpawnRequest 描述拉起受控长生命周期子进程的请求（process.stdio/spawn）。
type ProcessSpawnRequest struct {
	Binary           string                   `json:"binary"`
	OverridePath     string                   `json:"overridePath,omitempty"`
	Args             []string                 `json:"args,omitempty"`
	CWD              string                   `json:"cwd,omitempty"`
	CWDMode          string                   `json:"cwdMode,omitempty"`
	Env              map[string]string        `json:"env,omitempty"`
	StripEnv         []string                 `json:"stripEnv,omitempty"`
	SandboxMode      string                   `json:"sandboxMode,omitempty"`
	AllowWriteDirs   []string                 `json:"allowWriteDirs,omitempty"`
	TempDir          bool                     `json:"tempDir,omitempty"`
	TempDirEnvKey    string                   `json:"tempDirEnvKey,omitempty"`
	TempDirSeedFiles []ProcessTempDirSeedFile `json:"tempDirSeedFiles,omitempty"`
}

// ProcessSpawnResult 是受控子进程拉起成功后的句柄与环境信息。
type ProcessSpawnResult struct {
	ProcID      string `json:"procId"`
	PID         int    `json:"pid"`
	ResolvedCWD string `json:"resolvedCwd"`
	TempDir     string `json:"tempDir,omitempty"`
}

// ProcessWriteResult 是向受控子进程 stdin 写入字节后的返回结果。
type ProcessWriteResult struct {
	BytesWritten int `json:"bytesWritten"`
}

// ProcessKillResult 是终止受控子进程后的退出状态结果。
type ProcessKillResult struct {
	OK       bool `json:"ok"`
	Exited   bool `json:"exited"`
	ExitCode int  `json:"exitCode,omitempty"`
}

// ProcessStdioClient 封装宿主受控子进程 stdio 能力（process.stdio）与保序事件订阅。
type ProcessStdioClient struct {
	host      *Host
	callID    string
	sessionID string
}

func (c *ProcessStdioClient) call(ctx context.Context, action string, req, dst any) error {
	if c == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	return c.host.callCapabilityJSON(ctx, pluginapi.CapProcessStdio, action, c.callID, c.sessionID, req, dst)
}

// Resolve 探测白名单内可执行文件的宿主解析路径与环境指纹。
func (c *ProcessStdioClient) Resolve(ctx context.Context, req ProcessResolveRequest) (ProcessResolveResult, error) {
	if req.Binary == "" {
		return ProcessResolveResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "process.stdio resolve requires binary")
	}
	var out ProcessResolveResult
	return out, c.call(ctx, "resolve", req, &out)
}

// Spawn 拉起白名单内的受控长生命周期子进程并返回 procId。
func (c *ProcessStdioClient) Spawn(ctx context.Context, req ProcessSpawnRequest) (ProcessSpawnResult, error) {
	if req.Binary == "" {
		return ProcessSpawnResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "process.stdio spawn requires binary")
	}
	var out ProcessSpawnResult
	return out, c.call(ctx, "spawn", req, &out)
}

// Write 向指定受控子进程 stdin 写入单块原始字节（自动 Base64 编码，且受 MaxStdioChunkBytes 限制）。
func (c *ProcessStdioClient) Write(ctx context.Context, procID string, data []byte) (ProcessWriteResult, error) {
	if procID == "" {
		return ProcessWriteResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "process.stdio write requires procId")
	}
	if len(data) > pluginapi.MaxStdioChunkBytes {
		return ProcessWriteResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("process.stdio write chunk exceeds %d bytes", pluginapi.MaxStdioChunkBytes))
	}
	req := map[string]string{"procId": procID, "dataBase64": base64.StdEncoding.EncodeToString(data)}
	var out ProcessWriteResult
	return out, c.call(ctx, "write", req, &out)
}

// CloseStdin 关闭指定受控子进程的 stdin 管道。
func (c *ProcessStdioClient) CloseStdin(ctx context.Context, procID string) error {
	if procID == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "process.stdio close_stdin requires procId")
	}
	return c.call(ctx, "close_stdin", map[string]string{"procId": procID}, nil)
}

// Kill 终止指定受控子进程（force=true 时强制结束）。
func (c *ProcessStdioClient) Kill(ctx context.Context, procID string, force bool) (ProcessKillResult, error) {
	if procID == "" {
		return ProcessKillResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "process.stdio kill requires procId")
	}
	req := struct {
		ProcID string `json:"procId"`
		Force  bool   `json:"force,omitempty"`
	}{ProcID: procID, Force: force}
	var out ProcessKillResult
	return out, c.call(ctx, "kill", req, &out)
}

// OnEvent 为指定 procId 注册同步保序的 process.stdio_event 监听器，返回幂等注销函数。
func (c *ProcessStdioClient) OnEvent(procID string, fn func(pluginapi.ProcessStdioEvent)) func() {
	if c == nil || c.host == nil || c.host.peer == nil || procID == "" || fn == nil {
		return func() {}
	}
	return c.host.peer.v21.subscribeProc(procID, fn)
}
