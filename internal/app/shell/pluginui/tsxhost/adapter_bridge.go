// adapter_bridge.go 提供供上层壳适配器（pluginui）接入 tsxhost.Controller 的窄桥接装配，
// 统一收敛受控图片导入转换、宿主通知异步派发与错误上报包装，避免壳层在缓存文件中平铺 TSX 胶水代码。
package tsxhost

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

const tsxNotifyTimeout = 2 * time.Second

// ErrHostUnavailable 表示底层插件运行时宿主已关闭或未装配。
var ErrHostUnavailable = errors.New("plugin host unavailable")

// MediaBridge 封装壳层向外部 TSX 视图注入的受控图片缩略图查询、异步选图/拖放导入与受控批注回调（零反向依赖）。
type MediaBridge struct {
	ResolveImageRef func(pluginID, imageRef string, maxSide int) (*ui.Bitmap, bool)
	ImageReadyRev   func() uint64
	ImportImage     func(owner, generation, surfaceID string, droppedPaths []string, deliver func(status, imageRef, fileName, errMsg string))
	AnnotateMedia   func(owner, generation, surfaceID, sessionID, mediaRef string, deliver func(MediaAnnotateResult))
}

// InteractionBridge 封装壳层向外部 TSX 视图注入的受控剪贴板写入、文件/目录选择器与拖放文件核验回调（零反向依赖）。
type InteractionBridge struct {
	CopyText              func(ctx context.Context, pluginID, text string) error
	PickPaths             func(owner, generation, surfaceID string, opts PathPickOptions, deliver func(PathPickResult))
	AuthorizeDroppedFiles func(owner, generation, surfaceID string, paths []string, deliver func(PathPickResult))
	CloseSidebarDrawer    func()
	SetPanelScope         func(pluginID, pageID, surfaceID string, scope *PanelScopeSpec)
}

// ChatPaneBridge 封装壳层向外部 TSX 视图注入的受限专属会话聊天窗格与多 Agent 高复用原生宿主原语回调（强制 Owner == pluginID）。
type ChatPaneBridge struct {
	Build                func(pluginID, surfaceID string, opts ChatPaneOptions)
	SendPrompt           func(pluginID, surfaceID, sessionID, text string) bool
	DraftPrompt          func(pluginID, surfaceID, sessionID, text string) bool
	ReleasePane          func(pluginID, surfaceID, paneID string)
	ReleaseSurface       func(pluginID, surfaceID string)
	BuildRequests        func(pluginID, surfaceID string, opts RequestsOptions)
	BuildTurnTools       func(pluginID, surfaceID string, opts TurnToolsOptions)
	ModelCatalog         func() ModelCatalogSnapshot
	BuildAttachmentStrip func(pluginID, surfaceID, key string, paths func() []string, onRemove func(string))
	BuildSentAttachments func(pluginID, surfaceID, key, sessionID string, paths []string)
	BuildBackToBottom    func(key string, scroll *ui.ScrollState, unread func() bool, onReturn func())
	BuildMarkdown        func(pluginID, surfaceID string, opts MarkdownOptions)
	BuildListRow         func(spec pluginsurface.ListRowSpec)
	FontSize             func() float32
	PermissionMode       func() string
	Projects             func() []HostProjectInfo
	OpenSessionLink      func(sessionID string)
	OpenMarkdownImage    func(url, alt string)
}

// TerminalBridge 封装壳层向外部 TSX 视图注入的通用流式原生终端渲染、字号与配色热更新及脱敏截尾回调。
type TerminalBridge struct {
	Build       func(pluginID, surfaceID, streamID string, fontSize float32)
	SetFont     func(pluginID, streamID string, fontSize float32)
	SetTheme    func(pluginID, streamID, themeJSON string)
	CaptureTail func(pluginID, streamID string, maxLines int) (string, error)
}

// AdapterDeps 描述上层插件 UI 适配器创建 tsxhost.Controller 所需的窄回调集合。
type AdapterDeps struct {
	// BaseCtx 返回宿主级生命周期取消上下文，未注入时回退 context.Background()。
	BaseCtx               func() context.Context
	StagedUIAssets        func(pluginID string) (dir, generation string, assets []pluginapi.AssetDigest, ok bool)
	AllocateMountSeq      func() uint64
	MountUI               func(ctx context.Context, pluginID string, req pluginapi.UIMountRequest) (json.RawMessage, string, error)
	UnmountUI             func(ctx context.Context, pluginID, instanceGeneration string, body pluginapi.UIUnmountBody) error
	InvokeUIRPC           func(ctx context.Context, pluginID, instanceGeneration string, mountSeq uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error)
	IssueGesture          func(pluginID, instanceGeneration, surfaceID, actionID, targetID string) (string, error)
	IssueTSXGesture       func(pluginID, instanceGeneration, surfaceID string, mountSeq uint64, actionID, targetID string) (string, error)
	ClearSurfaceGestures  func(surfaceID string)
	SetSurfaceOverlayOpen func(surfaceID string, open bool)
	SetSurfaceModalOpen   func(surfaceID string, open bool)
	ResolveRequest        ResolveRequestFunc
	OpenLink              func(rawURL, sessionID string, forceExternal bool) (bool, error)
	OpenExternal          func(ctx context.Context, rawURL, sessionID string) error
	CloseModal            func(pluginID, slotID string)
	OnModalStyleChanged   func(surfaceID string)
	HostAction            func(ctx context.Context, pluginID string, act uischema.HostAction) (json.RawMessage, error)
	OnErrorToast          func(message string)
	Locale                func() string
	OnConsole             func(pluginID, level, message string)
	OnError               func(pluginID string, err error)
	Media                 func() MediaBridge
	Interaction           func() InteractionBridge
	ChatPane              func() ChatPaneBridge
	Terminal              func() TerminalBridge
	EditorTheme           func(theme.Palette) *editor.Theme
	UnavailableErr        error
}

// NewControllerFromAdapter 将壳层适配器窄回调装配为标准 tsxhost.Controller，统一兜底空回调与通知/媒体转换。
func NewControllerFromAdapter(deps AdapterDeps) *Controller {
	unavailableErr := deps.UnavailableErr
	if unavailableErr == nil {
		unavailableErr = ErrHostUnavailable
	}
	readMedia := func() MediaBridge {
		if deps.Media == nil {
			return MediaBridge{}
		}
		return deps.Media()
	}
	readInteraction := func() InteractionBridge {
		if deps.Interaction == nil {
			return InteractionBridge{}
		}
		return deps.Interaction()
	}
	readChatPane := func() ChatPaneBridge {
		if deps.ChatPane == nil {
			return ChatPaneBridge{}
		}
		return deps.ChatPane()
	}
	readTerminal := func() TerminalBridge {
		if deps.Terminal == nil {
			return TerminalBridge{}
		}
		return deps.Terminal()
	}
	host := Host{
		Lifecycle:   buildAdapterLifecycleHost(deps, unavailableErr, readInteraction),
		Interaction: buildAdapterInteractionHost(deps, unavailableErr, readInteraction, readChatPane),
		Media:       buildAdapterMediaHost(readMedia, readInteraction),
		Chat:        buildAdapterChatEmbedHost(readChatPane),
		Terminal:    buildAdapterTerminalHost(readTerminal),
	}
	return New(host)
}

func buildAdapterLifecycleHost(
	deps AdapterDeps,
	unavailableErr error,
	readInteraction func() InteractionBridge,
) SurfaceLifecycleHost {
	return SurfaceLifecycleHost{
		StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
			if deps.StagedUIAssets == nil {
				return "", "", nil, false
			}
			return deps.StagedUIAssets(pluginID)
		},
		AllocateMountSeq: func() uint64 {
			if deps.AllocateMountSeq == nil {
				return 1
			}
			return deps.AllocateMountSeq()
		},
		MountUI: func(ctx context.Context, pluginID string, req pluginapi.UIMountRequest) (json.RawMessage, string, error) {
			if deps.MountUI == nil {
				return nil, "", unavailableErr
			}
			return deps.MountUI(ctx, pluginID, req)
		},
		UnmountUI: func(ctx context.Context, pluginID, instanceGeneration string, body pluginapi.UIUnmountBody) error {
			if deps.UnmountUI == nil {
				return nil
			}
			return deps.UnmountUI(ctx, pluginID, instanceGeneration, body)
		},
		InvokeUIRPC: func(ctx context.Context, pluginID, instanceGeneration string, mountSeq uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
			if deps.InvokeUIRPC == nil {
				return pluginapi.UIRPCResponse{}, unavailableErr
			}
			return deps.InvokeUIRPC(ctx, pluginID, instanceGeneration, mountSeq, req)
		},
		IssueGesture: func(pluginID, instanceGeneration, surfaceID, actionID, targetID string) string {
			if deps.IssueGesture == nil {
				return ""
			}
			tok, err := deps.IssueGesture(pluginID, instanceGeneration, surfaceID, actionID, targetID)
			if err != nil {
				return ""
			}
			return tok
		},
		IssueTSXGesture:       deps.IssueTSXGesture,
		ClearSurfaceGestures:  deps.ClearSurfaceGestures,
		SetSurfaceOverlayOpen: deps.SetSurfaceOverlayOpen,
		SetSurfaceModalOpen:   deps.SetSurfaceModalOpen,
		CloseModal:            deps.CloseModal,
		OnModalStyleChanged:   deps.OnModalStyleChanged,
		CloseSidebarDrawer: func() {
			if inter := readInteraction(); inter.CloseSidebarDrawer != nil {
				inter.CloseSidebarDrawer()
			}
		},
		SetPanelScope: func(pluginID, pageID, surfaceID string, scope *PanelScopeSpec) {
			if inter := readInteraction(); inter.SetPanelScope != nil {
				inter.SetPanelScope(pluginID, pageID, surfaceID, scope)
			}
		},
		Locale:  deps.Locale,
		BaseCtx: deps.BaseCtx,
		Notify: func(pluginID, message, tone string) {
			if deps.HostAction != nil {
				parent := resolveBaseCtx(deps.BaseCtx)
				go func() {
					ctx, cancel := context.WithTimeout(parent, tsxNotifyTimeout)
					defer cancel()
					_, _ = deps.HostAction(ctx, pluginID, uischema.HostAction{ // 通知展示失败不阻断界面交互
						Kind:    uischema.HostActionNotify,
						Payload: map[string]any{"message": message, "type": tone},
					})
				}()
				return
			}
			if deps.OnErrorToast != nil {
				deps.OnErrorToast(message)
			}
		},
		OnConsole: deps.OnConsole,
		OnError:   deps.OnError,
	}
}

func buildAdapterInteractionHost(
	deps AdapterDeps,
	unavailableErr error,
	readInteraction func() InteractionBridge,
	readChatPane func() ChatPaneBridge,
) InteractionHost {
	return InteractionHost{
		ResolveRequest: deps.ResolveRequest,
		OpenURL: func(ctx context.Context, _ string, _, _ string, _ uint64, rawURL, sessionID string, forceExternal bool) error {
			// 非强制外链（如 PlumeMarkdown 链接点击）优先走宿主 link_opener（内置浏览器），
			// 未接管或显式 openExternal 时直走已完成进程内手势校验的受控外链通道，避免经跨进程 HostAction 壳触发无消费手势校验冲突。
			if !forceExternal && deps.OpenLink != nil {
				if handled, err := deps.OpenLink(rawURL, sessionID, false); handled {
					return err
				}
			}
			if deps.OpenExternal == nil {
				return unavailableErr
			}
			return deps.OpenExternal(ctx, rawURL, sessionID)
		},
		CopyText: func(ctx context.Context, pluginID, text string) error {
			inter := readInteraction()
			if inter.CopyText == nil {
				return errors.New("clipboard writer unavailable")
			}
			return inter.CopyText(ctx, pluginID, text)
		},
		OpenSessionLink: func(sessionID string) {
			if cp := readChatPane(); cp.OpenSessionLink != nil {
				cp.OpenSessionLink(sessionID)
			}
		},
		OpenMarkdownImage: func(url, alt string) {
			if cp := readChatPane(); cp.OpenMarkdownImage != nil {
				cp.OpenMarkdownImage(url, alt)
			}
		},
		FontSize: func() float32 {
			if cp := readChatPane(); cp.FontSize != nil {
				return cp.FontSize()
			}
			return 14
		},
		PermissionMode: func() string {
			if cp := readChatPane(); cp.PermissionMode != nil {
				return cp.PermissionMode()
			}
			return ""
		},
		Projects: func() []HostProjectInfo {
			if cp := readChatPane(); cp.Projects != nil {
				return cp.Projects()
			}
			return nil
		},
		EditorTheme: deps.EditorTheme,
		BuildListRow: func(spec pluginsurface.ListRowSpec) {
			if cp := readChatPane(); cp.BuildListRow != nil {
				cp.BuildListRow(spec)
			}
		},
	}
}

func buildAdapterMediaHost(
	readMedia func() MediaBridge,
	readInteraction func() InteractionBridge,
) MediaHost {
	return MediaHost{
		ImportImage: func(pluginID, generation, surfaceID string, droppedPaths []string, deliver func(FileImportResult)) {
			if deliver == nil {
				return
			}
			media := readMedia()
			if media.ImportImage == nil {
				deliver(FileImportResult{Status: "error", Error: "image import unavailable"})
				return
			}
			media.ImportImage(pluginID, generation, surfaceID, droppedPaths, func(status, imageRef, fileName, errMsg string) {
				deliver(FileImportResult{
					Status:   status,
					ImageRef: imageRef,
					FileName: fileName,
					Error:    errMsg,
				})
			})
		},
		ResolveImageRef: func(pluginID, imageRef string, maxSide int) (*ui.Bitmap, bool) {
			media := readMedia()
			if media.ResolveImageRef == nil {
				return nil, false
			}
			return media.ResolveImageRef(pluginID, imageRef, maxSide)
		},
		ImageReadyRev: func() uint64 {
			media := readMedia()
			if media.ImageReadyRev == nil {
				return 0
			}
			return media.ImageReadyRev()
		},
		AnnotateMedia: func(pluginID, generation, surfaceID, sessionID, mediaRef string, deliver func(MediaAnnotateResult)) {
			if deliver == nil {
				return
			}
			media := readMedia()
			if media.AnnotateMedia == nil {
				deliver(MediaAnnotateResult{Status: "error", Error: "media annotation unavailable"})
				return
			}
			media.AnnotateMedia(pluginID, generation, surfaceID, sessionID, mediaRef, deliver)
		},
		PickPaths: func(pluginID, generation, surfaceID string, opts PathPickOptions, deliver func(PathPickResult)) {
			if deliver == nil {
				return
			}
			inter := readInteraction()
			if inter.PickPaths == nil {
				deliver(PathPickResult{Status: "error", Error: "path picker unavailable"})
				return
			}
			inter.PickPaths(pluginID, generation, surfaceID, opts, deliver)
		},
		AuthorizeDroppedFiles: func(pluginID, generation, surfaceID string, paths []string, deliver func(PathPickResult)) {
			if deliver == nil {
				return
			}
			inter := readInteraction()
			if inter.AuthorizeDroppedFiles == nil {
				deliver(PathPickResult{Status: "error", Error: "file drop authorization unavailable"})
				return
			}
			inter.AuthorizeDroppedFiles(pluginID, generation, surfaceID, paths, deliver)
		},
	}
}

func hostModelsFromCatalog(cat ModelCatalogSnapshot) []HostModelInfo {
	out := make([]HostModelInfo, 0, len(cat.Models))
	for _, m := range cat.Models {
		if id := strings.TrimSpace(m.ID); id != "" {
			out = append(out, HostModelInfo{
				ID:       id,
				ModelID:  strings.TrimSpace(m.ModelID),
				Name:     strings.TrimSpace(m.Name),
				Provider: strings.TrimSpace(m.Provider),
				Window:   strings.TrimSpace(m.Window),
				Engine:   m.IsExternalEngine,
			})
		}
	}
	return out
}

func buildAdapterChatEmbedHost(readChatPane func() ChatPaneBridge) ChatEmbedHost {
	return ChatEmbedHost{
		BuildChatPane: func(pluginID, surfaceID string, opts ChatPaneOptions) {
			if cp := readChatPane(); cp.Build != nil {
				cp.Build(pluginID, surfaceID, opts)
			}
		},
		SendChatPanePrompt: func(pluginID, surfaceID, sessionID, text string) bool {
			if cp := readChatPane(); cp.SendPrompt != nil {
				return cp.SendPrompt(pluginID, surfaceID, sessionID, text)
			}
			return false
		},
		DraftChatPanePrompt: func(pluginID, surfaceID, sessionID, text string) bool {
			if cp := readChatPane(); cp.DraftPrompt != nil {
				return cp.DraftPrompt(pluginID, surfaceID, sessionID, text)
			}
			return false
		},
		ReleaseChatPane: func(pluginID, surfaceID, paneID string) {
			if cp := readChatPane(); cp.ReleasePane != nil {
				cp.ReleasePane(pluginID, surfaceID, paneID)
			}
		},
		ReleaseChatSurface: func(pluginID, surfaceID string) {
			if cp := readChatPane(); cp.ReleaseSurface != nil {
				cp.ReleaseSurface(pluginID, surfaceID)
			}
		},
		BuildRequests: func(pluginID, surfaceID string, opts RequestsOptions) {
			if cp := readChatPane(); cp.BuildRequests != nil {
				cp.BuildRequests(pluginID, surfaceID, opts)
			}
		},
		BuildTurnTools: func(pluginID, surfaceID string, opts TurnToolsOptions) {
			if cp := readChatPane(); cp.BuildTurnTools != nil {
				cp.BuildTurnTools(pluginID, surfaceID, opts)
			}
		},
		ModelCatalog: func() ModelCatalogSnapshot {
			if cp := readChatPane(); cp.ModelCatalog != nil {
				return cp.ModelCatalog()
			}
			return ModelCatalogSnapshot{}
		},
		BuildAttachmentStrip: func(pluginID, surfaceID, key string, paths func() []string, onRemove func(string)) bool {
			if cp := readChatPane(); cp.BuildAttachmentStrip != nil {
				cp.BuildAttachmentStrip(pluginID, surfaceID, key, paths, onRemove)
				return true
			}
			return false
		},
		BuildSentAttachments: func(pluginID, surfaceID, key, sessionID string, paths []string) bool {
			if cp := readChatPane(); cp.BuildSentAttachments != nil {
				cp.BuildSentAttachments(pluginID, surfaceID, key, sessionID, paths)
				return true
			}
			return false
		},
		BuildBackToBottom: func(key string, scroll *ui.ScrollState, unread func() bool, onReturn func()) bool {
			if cp := readChatPane(); cp.BuildBackToBottom != nil {
				cp.BuildBackToBottom(key, scroll, unread, onReturn)
				return true
			}
			return false
		},
		BuildMarkdown: func(pluginID, surfaceID string, opts MarkdownOptions) bool {
			if cp := readChatPane(); cp.BuildMarkdown != nil {
				cp.BuildMarkdown(pluginID, surfaceID, opts)
				return true
			}
			return false
		},
	}
}

func buildAdapterTerminalHost(readTerminal func() TerminalBridge) TerminalHost {
	return TerminalHost{
		BuildTerminal: func(pluginID, surfaceID, streamID string, fontSize float32) {
			if tb := readTerminal(); tb.Build != nil {
				tb.Build(pluginID, surfaceID, streamID, fontSize)
			}
		},
		SetTerminalFont: func(pluginID, streamID string, fontSize float32) {
			if tb := readTerminal(); tb.SetFont != nil {
				tb.SetFont(pluginID, streamID, fontSize)
			}
		},
		SetTerminalTheme: func(pluginID, streamID, themeJSON string) {
			if tb := readTerminal(); tb.SetTheme != nil {
				tb.SetTheme(pluginID, streamID, themeJSON)
			}
		},
		CaptureTerminalTail: func(pluginID, streamID string, maxLines int) (string, error) {
			tb := readTerminal()
			if tb.CaptureTail == nil {
				return "", errors.New("host terminal capture unavailable")
			}
			return tb.CaptureTail(pluginID, streamID, maxLines)
		},
	}
}
