// adapter_bridge.go 提供供上层壳适配器（pluginui）接入 tsxhost.Controller 的窄桥接装配，
// 统一收敛受控图片导入转换、宿主通知异步派发与错误上报包装，避免壳层在缓存文件中平铺 TSX 胶水代码。
package tsxhost

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

const tsxNotifyTimeout = 2 * time.Second

// ErrHostUnavailable 表示底层插件运行时宿主已关闭或未装配。
var ErrHostUnavailable = errors.New("plugin host unavailable")

// MediaBridge 封装壳层向外部 TSX 视图注入的受控图片缩略图查询与异步选图/拖放导入回调（零反向依赖）。
type MediaBridge struct {
	ResolveImageRef func(pluginID, imageRef string) (*ui.Bitmap, bool)
	ImageReadyRev   func() uint64
	ImportImage     func(owner, generation, surfaceID string, droppedPaths []string, deliver func(status, imageRef, fileName, errMsg string))
}

// AdapterDeps 描述上层插件 UI 适配器创建 tsxhost.Controller 所需的窄回调集合。
type AdapterDeps struct {
	StagedUIAssets       func(pluginID string) (dir, generation string, assets []pluginapi.AssetDigest, ok bool)
	AllocateMountSeq     func() uint64
	MountUI              func(ctx context.Context, pluginID string, req pluginapi.UIMountRequest) (json.RawMessage, string, error)
	UnmountUI            func(ctx context.Context, pluginID, instanceGeneration string, body pluginapi.UIUnmountBody) error
	InvokeUIRPC          func(ctx context.Context, pluginID, instanceGeneration string, mountSeq uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error)
	IssueGesture         func(pluginID, instanceGeneration, surfaceID, actionID, targetID string) (string, error)
	IssueTSXGesture      func(pluginID, instanceGeneration, surfaceID string, mountSeq uint64, actionID, targetID string) (string, error)
	ClearSurfaceGestures func(surfaceID string)
	ResolveRequest       ResolveRequestFunc
	CloseModal           func(pluginID, slotID string)
	OnModalStyleChanged  func(surfaceID string)
	HostAction           func(ctx context.Context, pluginID string, act uischema.HostAction) (json.RawMessage, error)
	OnErrorToast         func(message string)
	Locale               func() string
	OnConsole            func(pluginID, level, message string)
	OnError              func(pluginID string, err error)
	Media                func() MediaBridge
	UnavailableErr       error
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
	return New(Host{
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
		IssueTSXGesture:      deps.IssueTSXGesture,
		ClearSurfaceGestures: deps.ClearSurfaceGestures,
		ResolveRequest:       deps.ResolveRequest,
		OpenURL: func(ctx context.Context, pluginID, instanceGeneration, surfaceID string, mountSeq uint64, rawURL, sessionID string) error {
			if deps.HostAction == nil {
				return unavailableErr
			}
			tok := ""
			if deps.IssueTSXGesture != nil {
				var gErr error
				tok, gErr = deps.IssueTSXGesture(pluginID, instanceGeneration, surfaceID, mountSeq, string(uischema.HostActionOpenExternal), rawURL)
				if gErr != nil {
					return gErr
				}
			} else if deps.IssueGesture != nil {
				var gErr error
				tok, gErr = deps.IssueGesture(pluginID, instanceGeneration, surfaceID, string(uischema.HostActionOpenExternal), rawURL)
				if gErr != nil {
					return gErr
				}
			}
			_, err := deps.HostAction(ctx, pluginID, uischema.HostAction{
				Kind:         uischema.HostActionOpenExternal,
				Target:       rawURL,
				Payload:      map[string]any{"url": rawURL, "sessionId": sessionID},
				GestureToken: tok,
			})
			return err
		},
		CloseModal: deps.CloseModal,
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
		ResolveImageRef: func(pluginID, imageRef string) (*ui.Bitmap, bool) {
			media := readMedia()
			if media.ResolveImageRef == nil {
				return nil, false
			}
			return media.ResolveImageRef(pluginID, imageRef)
		},
		ImageReadyRev: func() uint64 {
			media := readMedia()
			if media.ImageReadyRev == nil {
				return 0
			}
			return media.ImageReadyRev()
		},
		OnModalStyleChanged: deps.OnModalStyleChanged,
		Notify: func(pluginID, message, tone string) {
			if deps.HostAction != nil {
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), tsxNotifyTimeout)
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
		Locale:    deps.Locale,
		OnConsole: deps.OnConsole,
		OnError:   deps.OnError,
	})
}
