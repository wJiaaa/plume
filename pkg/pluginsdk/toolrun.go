// toolrun.go 定义单次工具调用上下文封装 ToolRun 及其全部类型化能力快捷入口。
package pluginsdk

import (
	"context"
	"encoding/json"
	"strings"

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

// Approve 经宿主统一审批卡（approval.request）发起结构化权限裁决或显式人工确认。
func (r ToolRun) Approve(ctx context.Context, req ApproveRequest) (ApproveResult, error) {
	if r.Host == nil {
		return ApproveResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "tool run has nil host")
	}
	if err := pluginapi.ValidateApproveRequest(req); err != nil {
		return ApproveResult{}, err
	}
	var out ApproveResult
	err := r.Host.callCapabilityJSON(ctx, pluginapi.CapApprovalRequest, "request", r.Call.CallID, r.Call.SessionID, req, &out)
	return out, err
}

// AskHuman 经宿主非审批人工提问通道（human.request）向用户收集输入（生命周期绑定调用 ctx 与会话连接，不受 30 分钟帧超时截断）。
func (r ToolRun) AskHuman(ctx context.Context, req AskHumanRequest) (AskHumanResult, error) {
	if r.Host == nil {
		return AskHumanResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "tool run has nil host")
	}
	if err := pluginapi.ValidateAskHumanRequest(req); err != nil {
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

// PeerSessions 返回绑定当次调用上下文的同伴会话互通客户端（sessions.peer）。
func (r ToolRun) PeerSessions() *PeerSessionsClient {
	return &PeerSessionsClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// Model 返回绑定当次调用上下文的宿主模型推理、生图与花销统计客户端。
func (r ToolRun) Model() *ModelClient {
	return &ModelClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// Projects 返回绑定当次调用上下文的工作区项目只读查询客户端（projects.list）。
func (r ToolRun) Projects() *ProjectsClient {
	return &ProjectsClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
}

// Permissions 返回绑定当次调用上下文的全局权限档位只读查询客户端（permissions.read）。
func (r ToolRun) Permissions() *PermissionsClient {
	return &PermissionsClient{host: r.Host, callID: r.Call.CallID, sessionID: r.Call.SessionID}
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

// StartedHandler 在 v2 hello 握手完成后异步触发，供 onStartup 插件注册全局快捷键或发布初始原生 UI。
type StartedHandler func(context.Context, *Host)

// OnStarted 注册握手完成后的初始化回调（onStartup 插件用于启动期注册全局快捷键与轻槽位 UI）。
func (s *Server) OnStarted(fn StartedHandler) error {
	return s.registerOnce("started handler", fn == nil, func() bool {
		if s.onStarted != nil {
			return false
		}
		s.onStarted = fn
		return true
	})
}

func (p *peer) enqueueLocale(data json.RawMessage) {
	var payload struct {
		Locale string `json:"locale"`
	}
	if json.Unmarshal(data, &payload) != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	// 语言读取不能等回调完成，回调本身可能正通过协议反向调用宿主。
	if p.closing || p.draining {
		return
	}
	changed := p.server.setLocale(payload.Locale)
	if changed && !p.localeRunning {
		p.startLocaleCallbacksLocked()
	}
}

func (p *peer) startLocaleCallbacksLocked() {
	if p.inFlight[channelControl] >= p.limits[channelControl] {
		p.localePending = true
		return
	}
	if p.draining || !p.tryAddBusinessLocked() {
		return
	}
	p.localePending = false
	p.localeRunning = true
	p.inFlight[channelControl]++
	go p.runLocaleCallbacks()
}

func (p *peer) runLocaleCallbacks() {
	defer p.businessWG.Done()
	p.server.mu.RLock()
	fn := p.server.onLocaleChanged
	p.server.mu.RUnlock()
	for {
		locale := p.server.Locale()
		if fn != nil {
			func() {
				defer p.recoverPanic("notify:" + string(pluginapi.OpStateSync))
				// 异步语言同步通知无响应帧，回调返回值此处刻意忽略。
				_ = fn(p.sessionCtx, locale, p.host)
			}()
		}
		p.mu.Lock()
		if p.closing || p.draining || p.server.Locale() == locale {
			p.localeRunning = false
			p.inFlight[channelControl]--
			p.mu.Unlock()
			return
		}
		p.mu.Unlock()
	}
}

// ShortcutRegisterRequest 描述注册或更新全局快捷键的请求（global.shortcut/register）。
type ShortcutRegisterRequest struct {
	ID          string `json:"id"`
	Accelerator string `json:"accelerator"`
}

// ShortcutStatusResult 描述全局快捷键的注册与冲突状态。
type ShortcutStatusResult struct {
	Registered  bool   `json:"registered"`
	Conflict    bool   `json:"conflict,omitempty"`
	Invalid     bool   `json:"invalid,omitempty"`
	Suspended   bool   `json:"suspended,omitempty"`
	Accelerator string `json:"accelerator,omitempty"`
	Message     string `json:"message,omitempty"`
}

// ShortcutsClient 封装全局快捷键注册、注销与状态查询能力（global.shortcut）。
type ShortcutsClient struct {
	host *Host
}

// Register 注册或替换指定 ID 的全局快捷键；Accelerator 为空等价于注销。
func (c *ShortcutsClient) Register(ctx context.Context, req ShortcutRegisterRequest) (ShortcutStatusResult, error) {
	var out ShortcutStatusResult
	return out, c.host.callCapabilityJSON(ctx, pluginapi.CapGlobalShortcut, "register", "", "", req, &out)
}

// Unregister 注销指定 ID 的全局快捷键。
func (c *ShortcutsClient) Unregister(ctx context.Context, id string) error {
	return c.host.callCapabilityJSON(ctx, pluginapi.CapGlobalShortcut, "unregister", "", "", map[string]string{"id": id}, nil)
}

// Status 查询指定 ID 的全局快捷键当前注册与冲突状态。
func (c *ShortcutsClient) Status(ctx context.Context, id string) (ShortcutStatusResult, error) {
	var out ShortcutStatusResult
	return out, c.host.callCapabilityJSON(ctx, pluginapi.CapGlobalShortcut, "status", "", "", map[string]string{"id": id}, &out)
}

// ScreenRect 描述以屏幕逻辑坐标表示的矩形区域。
type ScreenRect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// ScreenPermissionResult 描述宿主的录屏系统权限状态（macOS 屏幕录制权限等）。
type ScreenPermissionResult struct {
	Granted   bool   `json:"granted"`
	Platform  string `json:"platform,omitempty"`
	GuideText string `json:"guideText,omitempty"`
}

// ScreenCaptureRequest 描述一次无状态交互式原生截屏会话的选项（screen.capture/interactive）。
type ScreenCaptureRequest struct {
	ShowLoupe     *bool `json:"showLoupe,omitempty"`
	AllowAnnotate *bool `json:"allowAnnotate,omitempty"`
	AllowPin      *bool `json:"allowPin,omitempty"`
	AllowSave     *bool `json:"allowSave,omitempty"`
}

// ScreenCaptureResult 是交互式截屏结束后的结构化输出（含 media:// 引用、区域坐标与短期手势令牌）。
type ScreenCaptureResult struct {
	Action       string      `json:"action"` // copy | save | pin | color | cancel
	MediaRef     string      `json:"mediaRef,omitempty"`
	Width        int         `json:"width,omitempty"`
	Height       int         `json:"height,omitempty"`
	Bounds       *ScreenRect `json:"bounds,omitempty"`
	ColorHex     string      `json:"colorHex,omitempty"`
	GestureToken string      `json:"gestureToken,omitempty"`
}

// OverlayToastRequest 描述桌面居中穿透毛玻璃确认浮卡（screen.capture/toast）。
type OverlayToastRequest struct {
	Title      string `json:"title"`
	Subtitle   string `json:"subtitle,omitempty"`
	Icon       string `json:"icon,omitempty"`
	DurationMs int    `json:"durationMs,omitempty"`
}

// ScreenPinOpenRequest 描述在桌面上打开一张无边框置顶贴图窗口（screen.pin/open）。
type ScreenPinOpenRequest struct {
	MediaRef string `json:"mediaRef"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Title    string `json:"title,omitempty"`
}

// ScreenPinOpenResult 返回新打开贴图窗口的句柄 ID。
type ScreenPinOpenResult struct {
	PinID string `json:"pinId"`
}

// ScreenClient 封装宿主原生屏幕权限检查、交互式选区标注、确认浮卡与桌面置顶贴图能力。
type ScreenClient struct {
	host *Host
}

// PermissionCheck 检查当前系统是否已授予屏幕录制权限。
func (c *ScreenClient) PermissionCheck(ctx context.Context) (ScreenPermissionResult, error) {
	var out ScreenPermissionResult
	return out, c.host.callCapabilityJSON(ctx, pluginapi.CapScreenCapture, "permission_check", "", "", nil, &out)
}

// PermissionGuide 打开系统录屏权限设置并触发系统授权引导。
func (c *ScreenClient) PermissionGuide(ctx context.Context) (ScreenPermissionResult, error) {
	var out ScreenPermissionResult
	return out, c.host.callCapabilityJSON(ctx, pluginapi.CapScreenCapture, "permission_guide", "", "", nil, &out)
}

// CaptureInteractive 启动一次原生全屏交互式选区/取色/标注采集会话。
func (c *ScreenClient) CaptureInteractive(ctx context.Context, req ScreenCaptureRequest) (ScreenCaptureResult, error) {
	var out ScreenCaptureResult
	return out, c.host.callCapabilityJSON(ctx, pluginapi.CapScreenCapture, "interactive", "", "", req, &out)
}

// ShowOverlayToast 在桌面居中展示短暂穿透毛玻璃确认卡片。
func (c *ScreenClient) ShowOverlayToast(ctx context.Context, req OverlayToastRequest) error {
	return c.host.callCapabilityJSON(ctx, pluginapi.CapScreenCapture, "toast", "", "", req, nil)
}

// PinOpen 将 media:// 图片作为无边框置顶窗口贴在桌面指定位置。
func (c *ScreenClient) PinOpen(ctx context.Context, req ScreenPinOpenRequest) (ScreenPinOpenResult, error) {
	var out ScreenPinOpenResult
	return out, c.host.callCapabilityJSON(ctx, pluginapi.CapScreenPin, "open", "", "", req, &out)
}

// PinClose 关闭指定 ID 的桌面贴图窗口。
func (c *ScreenClient) PinClose(ctx context.Context, pinID string) error {
	return c.host.callCapabilityJSON(ctx, pluginapi.CapScreenPin, "close", "", "", map[string]string{"pinId": pinID}, nil)
}

// PinCloseAll 关闭当前插件打开的全部桌面贴图窗口。
func (c *ScreenClient) PinCloseAll(ctx context.Context) error {
	return c.host.callCapabilityJSON(ctx, pluginapi.CapScreenPin, "close_all", "", "", nil, nil)
}

// ClipboardClient 封装受控剪贴板写入能力（clipboard.write）。
type ClipboardClient struct {
	host *Host
}

// WriteText 将纯文本写入系统剪贴板。
func (c *ClipboardClient) WriteText(ctx context.Context, text string) error {
	return c.host.callCapabilityJSON(ctx, pluginapi.CapClipboardWrite, "text", "", "", map[string]string{"text": text}, nil)
}

// WriteImage 将 media:// 引用指向的 PNG 图像写入系统剪贴板。
func (c *ClipboardClient) WriteImage(ctx context.Context, mediaRef string) error {
	return c.host.callCapabilityJSON(ctx, pluginapi.CapClipboardWrite, "image", "", "", map[string]string{"mediaRef": mediaRef}, nil)
}

// FileExportRequest 描述将 media:// 资产或受控数据字节写入用户已授权导出目录的请求（files.export/save）。
// MediaRef 与 ContentBase64 互斥二选一：导出图片媒体传 MediaRef，导出 CSV/JSON/文本报表传 ContentBase64 与安全文件名。
type FileExportRequest struct {
	MediaRef      string `json:"mediaRef,omitempty"`
	ContentBase64 string `json:"contentBase64,omitempty"`
	Dir           string `json:"dir,omitempty"`
	Filename      string `json:"filename,omitempty"`
}

// FileExportResult 描述导出落盘后的目标路径与字节数。
type FileExportResult struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// FilesExportClient 封装向桌面或用户已通过 pickDirectory 授权的目录导出文件的能力（files.export）。
type FilesExportClient struct {
	host *Host
}

// Save 将 media:// 图像或 ContentBase64 原始文件字节写入指定授权目录（Dir 为空时默认写入桌面目录）。
func (c *FilesExportClient) Save(ctx context.Context, req FileExportRequest) (FileExportResult, error) {
	var out FileExportResult
	return out, c.host.callCapabilityJSON(ctx, pluginapi.CapFilesExport, "save", "", "", req, &out)
}

// FileSaveAsRequest 描述经系统「另存为」保存对话框导出文件的请求（files.export/save_as）。
// MediaRef、ContentBase64 与 SourcePath 三者严格互斥且必须恰填其一：
// 导出 media:// 媒体资源传 MediaRef；导出内存生成的 Base64 字节传 ContentBase64；
// 导出插件沙箱或临时区既有文件传 SourcePath。交互场景应附带宿主签发的一次性 GestureToken。
type FileSaveAsRequest struct {
	Title         string `json:"title,omitempty"`
	Filename      string `json:"filename,omitempty"`
	GestureToken  string `json:"gestureToken,omitempty"`
	MediaRef      string `json:"mediaRef,omitempty"`
	ContentBase64 string `json:"contentBase64,omitempty"`
	SourcePath    string `json:"sourcePath,omitempty"`
}

// FileSaveAsResult 描述「另存为」导出完成后的目标路径、写入字节数及用户取消标记。
type FileSaveAsResult struct {
	Path      string `json:"path,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Cancelled bool   `json:"cancelled,omitempty"`
}

// SaveAs 弹出系统「另存为」保存对话框，将 MediaRef、ContentBase64 或 SourcePath 写入用户所选路径（files.export/save_as）。
// MediaRef、ContentBase64 与 SourcePath 三者互斥且必须恰选其一；用户取消对话框时返回 Cancelled=true。
func (c *FilesExportClient) SaveAs(ctx context.Context, req FileSaveAsRequest) (FileSaveAsResult, error) {
	if c == nil || c.host == nil {
		return FileSaveAsResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	sources := 0
	if strings.TrimSpace(req.MediaRef) != "" {
		sources++
	}
	if strings.TrimSpace(req.ContentBase64) != "" {
		sources++
	}
	if strings.TrimSpace(req.SourcePath) != "" {
		sources++
	}
	if sources != 1 {
		return FileSaveAsResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "files.export save_as requires exactly one of mediaRef, contentBase64, or sourcePath")
	}
	var out FileSaveAsResult
	return out, c.host.callCapabilityJSON(ctx, pluginapi.CapFilesExport, "save_as", "", "", req, &out)
}
