// desktop_ops.go 实现全局快捷键、原生屏幕采集/贴图、剪贴板写入、受控目录导出、通用持久化闹钟与顶栏通知中心能力处理器。
package capext

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

// AlarmOps 抽象宿主级通用持久化闹钟引擎（alarms.manage，按调用插件 ID 隔离）。
type AlarmOps interface {
	SetAlarm(pluginID string, spec pluginapi.AlarmSpec) (pluginapi.AlarmSetResponse, error)
	GetAlarm(pluginID, alarmID string) (pluginapi.AlarmGetResponse, error)
	ListAlarms(pluginID string) (pluginapi.AlarmListResponse, error)
	ClearAlarms(pluginID, alarmID string, all bool) (pluginapi.AlarmClearResponse, error)
}

// NotificationOps 抽象宿主顶栏通知中心通用持久化注册表（ui.notifications，按调用插件 ID 隔离）。
type NotificationOps interface {
	UpsertNotification(pluginID string, spec pluginapi.NotificationSpec) (pluginapi.NotificationUpsertResponse, error)
	RemoveNotification(pluginID, id string) (pluginapi.NotificationRemoveResponse, error)
	ListNotifications(pluginID string) (pluginapi.NotificationListResponse, error)
	ClearNotifications(pluginID string) (pluginapi.NotificationClearResponse, error)
}

// ShortcutStatus 描述宿主侧单条全局快捷键的注册与冲突状态。
type ShortcutStatus struct {
	Registered  bool   `json:"registered"`
	Conflict    bool   `json:"conflict,omitempty"`
	Invalid     bool   `json:"invalid,omitempty"`
	Suspended   bool   `json:"suspended,omitempty"`
	Accelerator string `json:"accelerator,omitempty"`
	Message     string `json:"message,omitempty"`
}

// ScreenPermission 描述宿主录屏系统权限检测结果。
type ScreenPermission struct {
	Granted   bool   `json:"granted"`
	Platform  string `json:"platform,omitempty"`
	GuideText string `json:"guideText,omitempty"`
}

// ScreenRect 描述屏幕逻辑坐标矩形。
type ScreenRect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// CaptureInteractiveRequest 描述原生交互式截屏会话选项。
type CaptureInteractiveRequest struct {
	ShowLoupe     *bool `json:"showLoupe,omitempty"`
	AllowAnnotate *bool `json:"allowAnnotate,omitempty"`
	AllowPin      *bool `json:"allowPin,omitempty"`
	AllowSave     *bool `json:"allowSave,omitempty"`
}

// CaptureInteractiveResult 描述原生交互式截屏会话结果。
type CaptureInteractiveResult struct {
	Action       string      `json:"action"`
	MediaRef     string      `json:"mediaRef,omitempty"`
	Width        int         `json:"width,omitempty"`
	Height       int         `json:"height,omitempty"`
	Bounds       *ScreenRect `json:"bounds,omitempty"`
	ColorHex     string      `json:"colorHex,omitempty"`
	GestureToken string      `json:"gestureToken,omitempty"`
}

// OverlayToastRequest 描述桌面居中穿透确认浮卡请求。
type OverlayToastRequest struct {
	Title      string `json:"title"`
	Subtitle   string `json:"subtitle,omitempty"`
	Icon       string `json:"icon,omitempty"`
	DurationMs int    `json:"durationMs,omitempty"`
}

// ScreenPinOpenRequest 描述在桌面指定逻辑位置打开无边框置顶贴图窗口的请求。
type ScreenPinOpenRequest struct {
	MediaRef string `json:"mediaRef"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Title    string `json:"title,omitempty"`
}

// ExportFileResult 描述受控目录导出结果。
type ExportFileResult struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// SaveAsFileRequest 描述经系统「另存为」保存对话框导出文件的宿主请求。
// MediaRef、ContentBase64 与 SourcePath 三者严格互斥且必须恰填其一。
type SaveAsFileRequest struct {
	Title         string `json:"title,omitempty"`
	Filename      string `json:"filename,omitempty"`
	GestureToken  string `json:"gestureToken,omitempty"`
	MediaRef      string `json:"mediaRef,omitempty"`
	ContentBase64 string `json:"contentBase64,omitempty"`
	SourcePath    string `json:"sourcePath,omitempty"`
}

// SaveAsFileResult 描述原生「另存为」导出的目标路径、写入字节数及用户取消状态。
type SaveAsFileResult struct {
	Path      string `json:"path,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Cancelled bool   `json:"cancelled,omitempty"`
}

// RevealMediaRequest 描述 files.export/reveal 在系统文件管理器中定位已授权媒体对象的宿主请求。
type RevealMediaRequest struct {
	MediaRef     string `json:"mediaRef"`
	GestureToken string `json:"gestureToken"`
}

// MediaRevealOps 是 DesktopOps 的可选扩展接口，供宿主实现 files.export/reveal 定位已授权媒体文件。
type MediaRevealOps interface {
	RevealMediaFile(ctx context.Context, pluginID, callerSessionID string, req RevealMediaRequest) error
}

// DesktopOps 抽象 v2 桌面快捷键、原生屏幕采集/贴图、剪贴板写入、受控目录导出与原生「另存为」导出能力。
type DesktopOps interface {
	RegisterShortcut(ctx context.Context, pluginID, id, accelerator string, instanceGen uint64) (ShortcutStatus, error)
	UnregisterShortcut(ctx context.Context, pluginID, id string, instanceGen uint64) error
	ReleaseShortcut(pluginID, id string, instanceGen uint64)
	ShortcutStatus(ctx context.Context, pluginID, id string) (ShortcutStatus, error)

	ScreenPermissionCheck(ctx context.Context) (ScreenPermission, error)
	ScreenPermissionGuide(ctx context.Context) (ScreenPermission, error)
	CaptureInteractive(ctx context.Context, pluginID string, req CaptureInteractiveRequest) (CaptureInteractiveResult, error)
	ShowOverlayToast(ctx context.Context, req OverlayToastRequest) error

	OpenPin(ctx context.Context, pluginID string, req ScreenPinOpenRequest) (string, error)
	ClosePin(ctx context.Context, pluginID, pinID string) error
	CloseAllPins(ctx context.Context, pluginID string) error

	WriteClipboardText(ctx context.Context, text string) error
	WriteClipboardImage(ctx context.Context, mediaRef string) error

	ExportMediaFile(ctx context.Context, pluginID, mediaRef, dir, filename string) (ExportFileResult, error)
	ExportFileBytes(ctx context.Context, pluginID, dir, filename string, data []byte) (ExportFileResult, error)
	SaveAsFile(ctx context.Context, pluginID string, req SaveAsFileRequest) (SaveAsFileResult, error)
}

func registerDesktopHandlers(r *capimpl.Router, deps Deps) {
	ops := deps.DesktopOps
	regCleanup := deps.RegisterInstanceCleanup
	registerAudited(r, deps, pluginapi.CapGlobalShortcut, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		return handleGlobalShortcut(ctx, ops, regCleanup, req)
	})
	registerAudited(r, deps, pluginapi.CapScreenCapture, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		return handleScreenCapture(ctx, ops, req)
	})
	registerAudited(r, deps, pluginapi.CapScreenPin, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		return handleScreenPin(ctx, ops, regCleanup, req)
	})
	registerAudited(r, deps, pluginapi.CapClipboardWrite, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		return handleClipboardWrite(ctx, ops, req)
	})
	registerAudited(r, deps, pluginapi.CapFilesExport, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		return handleFilesExport(ctx, r, ops, req)
	})
	registerAudited(r, deps, pluginapi.CapAlarmsManage, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		return handleAlarmsManageAction(ctx, deps.AlarmOps, req)
	})
	registerAudited(r, deps, pluginapi.CapUINotifications, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		return handleUINotificationsAction(ctx, deps.NotificationOps, req)
	})
}

func handleGlobalShortcut(
	ctx context.Context,
	ops DesktopOps,
	regCleanup func(pluginID string, instanceGen uint64, key string, cleanup func()) bool,
	req capgate.Request,
) (json.RawMessage, error) {
	if ops == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "global.shortcut host service unavailable")
	}
	pid := strings.TrimSpace(req.Caller.PluginID)
	gen := req.Caller.InstanceGen
	switch strings.TrimSpace(req.Action) {
	case "register":
		var in struct {
			ID          string `json:"id"`
			Accelerator string `json:"accelerator"`
		}
		if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
			return nil, err
		}
		id := strings.TrimSpace(in.ID)
		if !capimpl.IsSafeID(id) {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "global.shortcut register requires valid id")
		}
		cleanupKey := "screenhost.shortcut:" + id
		var cleanup func()
		if gen > 0 && regCleanup != nil {
			cleanup = func() {
				// 因为租约撤销可能在 UI 主线程停用插件时同步触发，所以必须走非阻塞且按代际精确校验的 ReleaseShortcut。
				ops.ReleaseShortcut(pid, id, gen)
			}
			// 因为已撤销实例不得再触及主线程快捷键表，所以先预登记租约清理闭包作为准入守卫。
			if !regCleanup(pid, gen, cleanupKey, cleanup) {
				return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance stopped")
			}
		}
		res, err := ops.RegisterShortcut(ctx, pid, id, strings.TrimSpace(in.Accelerator), gen)
		if err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		if gen > 0 && regCleanup != nil {
			// 注册完成后复检租约（活跃态按 key 原地更新幂等，撤销态返回 false）：
			// 若注册在途期间实例恰被撤销，立即补投非阻塞 ReleaseShortcut 回滚，防止已停用代际遗留热键。
			if !regCleanup(pid, gen, cleanupKey, cleanup) {
				ops.ReleaseShortcut(pid, id, gen)
				return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance stopped")
			}
		}
		return capimpl.MarshalResult(ctx, res, `{}`, nil)
	case "unregister":
		var in struct {
			ID string `json:"id"`
		}
		if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
			return nil, err
		}
		id := strings.TrimSpace(in.ID)
		if !capimpl.IsSafeID(id) {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "global.shortcut unregister requires valid id")
		}
		if err := ops.UnregisterShortcut(ctx, pid, id, gen); err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "status":
		var in struct {
			ID string `json:"id"`
		}
		if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
			return nil, err
		}
		if !capimpl.IsSafeID(strings.TrimSpace(in.ID)) {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "global.shortcut status requires valid id")
		}
		res, err := ops.ShortcutStatus(ctx, pid, strings.TrimSpace(in.ID))
		return capimpl.MarshalResult(ctx, res, `{}`, err)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unsupported global.shortcut action")
	}
}

func handleScreenCapture(ctx context.Context, ops DesktopOps, req capgate.Request) (json.RawMessage, error) {
	if ops == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "screen.capture host service unavailable")
	}
	pid := strings.TrimSpace(req.Caller.PluginID)
	switch strings.TrimSpace(req.Action) {
	case "permission_check":
		res, err := ops.ScreenPermissionCheck(ctx)
		return capimpl.MarshalResult(ctx, res, `{}`, err)
	case "permission_guide":
		res, err := ops.ScreenPermissionGuide(ctx)
		return capimpl.MarshalResult(ctx, res, `{}`, err)
	case "interactive":
		var in CaptureInteractiveRequest
		if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
			return nil, err
		}
		res, err := ops.CaptureInteractive(ctx, pid, in)
		return capimpl.MarshalResult(ctx, res, `{}`, err)
	case "toast":
		var in OverlayToastRequest
		if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
			return nil, err
		}
		in.Title = strings.TrimSpace(in.Title)
		if in.Title == "" {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "screen.capture toast requires non-empty title")
		}
		if err := ops.ShowOverlayToast(ctx, in); err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		return json.RawMessage(`{"ok":true}`), nil
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unsupported screen.capture action")
	}
}

func handleScreenPin(
	ctx context.Context,
	ops DesktopOps,
	regCleanup func(pluginID string, instanceGen uint64, key string, cleanup func()) bool,
	req capgate.Request,
) (json.RawMessage, error) {
	if ops == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "screen.pin host service unavailable")
	}
	pid := strings.TrimSpace(req.Caller.PluginID)
	switch strings.TrimSpace(req.Action) {
	case "open":
		var in ScreenPinOpenRequest
		if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
			return nil, err
		}
		in.MediaRef = strings.TrimSpace(in.MediaRef)
		if !strings.HasPrefix(in.MediaRef, "media://") {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "screen.pin open requires media:// mediaRef")
		}
		pinID, err := ops.OpenPin(ctx, pid, in)
		if err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		if gen := req.Caller.InstanceGen; gen > 0 && regCleanup != nil {
			closedPinID := pinID
			if !regCleanup(pid, gen, "screenhost.pin:"+closedPinID, func() {
				// 租约撤销时关闭该实例代际打开的贴图窗；若用户已提前手动关闭则按幂等忽略。
				_ = ops.ClosePin(context.Background(), pid, closedPinID)
			}) {
				// 目标实例租约已撤销，立即回收刚创建的贴图窗防止窗口泄漏。
				_ = ops.ClosePin(context.Background(), pid, closedPinID)
				return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance stopped")
			}
		}
		return capimpl.MarshalJSON(map[string]string{"pinId": pinID})
	case "close":
		var in struct {
			PinID string `json:"pinId"`
		}
		if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
			return nil, err
		}
		if !capimpl.IsSafeID(strings.TrimSpace(in.PinID)) {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "screen.pin close requires valid pinId")
		}
		if err := ops.ClosePin(ctx, pid, strings.TrimSpace(in.PinID)); err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "close_all":
		if err := ops.CloseAllPins(ctx, pid); err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		return json.RawMessage(`{"ok":true}`), nil
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unsupported screen.pin action")
	}
}

func handleClipboardWrite(ctx context.Context, ops DesktopOps, req capgate.Request) (json.RawMessage, error) {
	if ops == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "clipboard.write host service unavailable")
	}
	switch strings.TrimSpace(req.Action) {
	case "text":
		var in struct {
			Text string `json:"text"`
		}
		if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
			return nil, err
		}
		if err := ops.WriteClipboardText(ctx, in.Text); err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		return json.RawMessage(`{"ok":true}`), nil
	case "image":
		var in struct {
			MediaRef string `json:"mediaRef"`
		}
		if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
			return nil, err
		}
		ref := strings.TrimSpace(in.MediaRef)
		if !strings.HasPrefix(ref, "media://") {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "clipboard.write image requires media:// mediaRef")
		}
		if err := ops.WriteClipboardImage(ctx, ref); err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		return json.RawMessage(`{"ok":true}`), nil
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unsupported clipboard.write action")
	}
}

func handleFilesExport(ctx context.Context, r *capimpl.Router, ops DesktopOps, req capgate.Request) (json.RawMessage, error) {
	if ops == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "files.export host service unavailable")
	}
	switch strings.TrimSpace(req.Action) {
	case "save":
		return handleFilesExportSave(ctx, ops, req)
	case "save_as":
		return handleFilesExportSaveAs(ctx, ops, req)
	case pluginapi.FilesExportActionReveal:
		return handleFilesExportReveal(ctx, r, ops, req)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unsupported files.export action")
	}
}

func handleFilesExportReveal(ctx context.Context, r *capimpl.Router, ops DesktopOps, req capgate.Request) (json.RawMessage, error) {
	revealOps, ok := ops.(MediaRevealOps)
	if !ok {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "files.export reveal host service unavailable")
	}
	var in RevealMediaRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	gestureToken := strings.TrimSpace(in.GestureToken)
	if gestureToken == "" {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "files.export reveal requires gestureToken")
	}
	mediaRef := strings.TrimSpace(in.MediaRef)
	if !pluginapi.IsSafeMediaRef(mediaRef) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "files.export reveal requires safe media:// mediaRef")
	}
	callerSID := strings.TrimSpace(req.SessionID)
	if r != nil {
		if tc, found := r.LookupCall(req.CallID); found && tc != nil && strings.TrimSpace(tc.SessionID) != "" {
			callerSID = strings.TrimSpace(tc.SessionID)
		}
	}
	err := revealOps.RevealMediaFile(ctx, strings.TrimSpace(req.Caller.PluginID), callerSID, RevealMediaRequest{
		MediaRef:     mediaRef,
		GestureToken: gestureToken,
	})
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func handleFilesExportSave(ctx context.Context, ops DesktopOps, req capgate.Request) (json.RawMessage, error) {
	var in struct {
		MediaRef      string `json:"mediaRef"`
		ContentBase64 string `json:"contentBase64"`
		Dir           string `json:"dir"`
		Filename      string `json:"filename"`
	}
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	ref := strings.TrimSpace(in.MediaRef)
	rawB64 := strings.TrimSpace(in.ContentBase64)
	if (ref == "") == (rawB64 == "") {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "files.export save requires exactly one of mediaRef or contentBase64")
	}
	pid := strings.TrimSpace(req.Caller.PluginID)
	dir := strings.TrimSpace(in.Dir)
	filename := strings.TrimSpace(in.Filename)
	if ref != "" {
		if !strings.HasPrefix(ref, "media://") {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "files.export save requires media:// mediaRef")
		}
		res, err := ops.ExportMediaFile(ctx, pid, ref, dir, filename)
		return capimpl.MarshalResult(ctx, res, `{}`, err)
	}
	if filename == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "files.export save with contentBase64 requires filename")
	}
	data, err := base64.StdEncoding.DecodeString(rawB64)
	if err != nil || len(data) == 0 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "files.export save requires valid non-empty contentBase64")
	}
	res, err := ops.ExportFileBytes(ctx, pid, dir, filename, data)
	return capimpl.MarshalResult(ctx, res, `{}`, err)
}

func handleFilesExportSaveAs(ctx context.Context, ops DesktopOps, req capgate.Request) (json.RawMessage, error) {
	var in SaveAsFileRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	gestureToken := strings.TrimSpace(in.GestureToken)
	if gestureToken == "" {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "files.export save_as requires gestureToken")
	}
	safeName, ok := validateSafeExportFilename(in.Filename)
	if !ok {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "files.export save_as requires a safe filename")
	}
	mediaRef := strings.TrimSpace(in.MediaRef)
	rawB64 := strings.TrimSpace(in.ContentBase64)
	sourcePath := strings.TrimSpace(in.SourcePath)
	sources := 0
	if mediaRef != "" {
		sources++
	}
	if rawB64 != "" {
		sources++
	}
	if sourcePath != "" {
		sources++
	}
	if sources != 1 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "files.export save_as requires exactly one of mediaRef, contentBase64, or sourcePath")
	}
	if mediaRef != "" && !strings.HasPrefix(mediaRef, "media://") {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "files.export save_as requires media:// mediaRef")
	}
	if rawB64 != "" {
		data, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil || len(data) == 0 {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "files.export save_as requires valid non-empty contentBase64")
		}
	}
	if sourcePath != "" {
		if strings.ContainsRune(in.SourcePath, 0) || !filepath.IsAbs(sourcePath) {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "files.export save_as requires valid absolute sourcePath")
		}
	}
	pid := strings.TrimSpace(req.Caller.PluginID)
	res, err := ops.SaveAsFile(ctx, pid, SaveAsFileRequest{
		Title:         strings.TrimSpace(in.Title),
		Filename:      safeName,
		GestureToken:  gestureToken,
		MediaRef:      mediaRef,
		ContentBase64: rawB64,
		SourcePath:    sourcePath,
	})
	return capimpl.MarshalResult(ctx, res, `{}`, err)
}

func validateSafeExportFilename(raw string) (string, bool) {
	if !utf8.ValidString(raw) {
		return "", false
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return "", false
		}
	}
	name := strings.TrimSpace(raw)
	if name == "" || name == "." || name == ".." {
		return "", false
	}
	if strings.ContainsAny(name, `/\`) || filepath.Base(name) != name {
		return "", false
	}
	return name, true
}

func handleAlarmsManageAction(ctx context.Context, ops AlarmOps, req capgate.Request) (json.RawMessage, error) {
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	if ops == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "alarms.manage capability is not configured")
	}
	pid := strings.TrimSpace(req.Caller.PluginID)
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case pluginapi.AlarmActionSet:
		var in pluginapi.AlarmSetRequest
		if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
			return nil, err
		}
		res, err := ops.SetAlarm(pid, in.Alarm)
		if err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		return capimpl.MarshalJSON(res)
	case pluginapi.AlarmActionGet:
		var in pluginapi.AlarmGetRequest
		if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
			return nil, err
		}
		res, err := ops.GetAlarm(pid, in.ID)
		if err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		return capimpl.MarshalJSON(res)
	case "", pluginapi.AlarmActionList:
		res, err := ops.ListAlarms(pid)
		if err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		return capimpl.MarshalJSON(res)
	case pluginapi.AlarmActionClear:
		var in pluginapi.AlarmClearRequest
		if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
			return nil, err
		}
		res, err := ops.ClearAlarms(pid, in.ID, in.All)
		if err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		return capimpl.MarshalJSON(res)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown alarms.manage action %q", req.Action))
	}
}

func handleUINotificationsAction(ctx context.Context, ops NotificationOps, req capgate.Request) (json.RawMessage, error) {
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	if ops == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "ui.notifications capability is not configured")
	}
	pid := strings.TrimSpace(req.Caller.PluginID)
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case pluginapi.NotificationActionUpsert:
		var in pluginapi.NotificationUpsertRequest
		if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
			return nil, err
		}
		res, err := ops.UpsertNotification(pid, in.Notification)
		if err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		return capimpl.MarshalJSON(res)
	case pluginapi.NotificationActionRemove:
		var in pluginapi.NotificationRemoveRequest
		if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
			return nil, err
		}
		res, err := ops.RemoveNotification(pid, in.ID)
		if err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		return capimpl.MarshalJSON(res)
	case "", pluginapi.NotificationActionList:
		res, err := ops.ListNotifications(pid)
		if err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		return capimpl.MarshalJSON(res)
	case pluginapi.NotificationActionClear:
		res, err := ops.ClearNotifications(pid)
		if err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		return capimpl.MarshalJSON(res)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown ui.notifications action %q", req.Action))
	}
}
