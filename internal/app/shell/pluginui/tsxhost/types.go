// types.go 定义 tsxhost 原生 TSX 插件宿主的资源上限、窄回调契约、挂载描述与内存只读资产文件系统。
package tsxhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginui/tsxhost/basic"
	"plume/internal/app/shell/pluginui/tsxhost/embedded"
	"plume/internal/app/shell/pluginui/tsxhost/form"
	"plume/internal/app/shell/pluginui/tsxhost/media"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

const (
	// DefaultMemoryLimitBytes 限制单个 TSX 表面运行时的 JS 堆内存上限（32 MiB）。
	DefaultMemoryLimitBytes int64 = 32 * 1024 * 1024
	// MaxStagedTSXTotalBytes 限制单次加载进内存只读 FS 的 TSX/TS 资产总大小（4 MiB）。
	MaxStagedTSXTotalBytes int64 = 4 * 1024 * 1024
	// MaxActiveTSXSurfaces 限制单个宿主控制器内同时存活的外部 TSX 表面实例数上限，防止失控插件无限挂载耗尽内存。
	MaxActiveTSXSurfaces = 64
	// MaxClipboardCopyBytes 限制 PlumeHost.copyText 单次写入系统剪贴板的 UTF-8 字节上限（1 MiB）。
	MaxClipboardCopyBytes = 1 << 20
	// EventHostToolCardUpdated 在外部 TSX tool_card 上下文变化时由宿主推送至目标表面。
	EventHostToolCardUpdated = "host.tool_card.updated"
	// EventHostSessionDeleted 在会话被删除时由宿主推送至归属该会话的外部 TSX tool_card 表面。
	EventHostSessionDeleted = "host.session.deleted"
)

// ModalStyle 描述外部 TSX 模态窗向宿主声明的尺寸上限与暗幕样式偏好（如换肤工坊透明预览暗幕）。
type ModalStyle struct {
	MaxWidth      float32 `json:"maxWidth,omitempty"`
	MaxHeight     float32 `json:"maxHeight,omitempty"`
	BackdropStyle string  `json:"backdropStyle,omitempty"`
}

// FileImportResult 表示宿主受控图片导入完成后的不透明结果（重导出 media.FileImportResult 以维持对外单一事实源）。
type FileImportResult = media.FileImportResult

// MediaAnnotateResult 表示宿主受控图片批注编辑器结束后的不透明结果（仅返回派生 media:// 引用，绝不暴露本地绝对路径）。
type MediaAnnotateResult struct {
	Status   string `json:"status"`
	MediaRef string `json:"mediaRef,omitempty"`
	Error    string `json:"error,omitempty"`
}

// PathPickOptions 描述外部 TSX 视图经宿主系统对话框请求选择本地常规文件或目录的参数。
type PathPickOptions = media.PathPickOptions

// NativeTerminalSpec 重导出嵌入式原生终端装配参数，供主壳窄接线复用。
type NativeTerminalSpec = embedded.NativeTerminalSpec

// BuildTerminalTheme 按当前主题色板与可选 JSON 覆写构造原生终端配色对象。
var BuildTerminalTheme = embedded.BuildTerminalTheme

// BuildNativeTerminalView 在 TSX 容器内挂载或复用常驻原生终端控件。
var BuildNativeTerminalView = embedded.BuildNativeTerminalView

// PathPickResult 表示宿主完成本地文件/目录选择或拖放核验后的结果集合。
type PathPickResult = media.PathPickResult

// ChatPaneOptions 描述外部 TSX 视图嵌入受控专属会话聊天窗格（PlumeChatPane）的配置参数。
type ChatPaneOptions = embedded.ChatPaneOptions

// RequestsOptions 描述外部 TSX 视图就地承接插件自有会话审批/提问/计划确认卡的配置参数。
type RequestsOptions = embedded.RequestsOptions

// TurnToolsOptions 描述外部 TSX 视图按时间窗口复用主对话回合工具卡片流的配置参数。
type TurnToolsOptions = embedded.TurnToolsOptions

// ModelCatalogSnapshot 描述宿主向 <PlumeModelSelect> 提供的响应式模型目录与默认配置快照。
type ModelCatalogSnapshot = form.ModelCatalogSnapshot

// MarkdownOptions 描述 <PlumeMarkdown> 委托宿主渲染安全文件链接、session:// 链接、流式节奏与图片预览的参数。
type MarkdownOptions = basic.MarkdownOptions

// HostModelInfo 是 PlumeHost.models() 返回给外部 TSX 插件的脱敏只读模型目录项（零 API Key/密钥）。
type HostModelInfo struct {
	ID       string `json:"id"`
	ModelID  string `json:"modelId"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Window   string `json:"window,omitempty"`
	Engine   bool   `json:"engine,omitempty"`
}

// HostProjectInfo 是 PlumeHost.projects() 返回给外部 TSX 插件的只读已配置项目摘要。
type HostProjectInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// ResolveRequestFunc 封装 request_card 槽位提交用户裁决时回调宿主的签名。
type ResolveRequestFunc func(
	ctx context.Context,
	pluginID, instanceGeneration, surfaceID string,
	mountSeq uint64,
	boundReqID, reqID, decision string,
	payload json.RawMessage,
) (json.RawMessage, error)

// OpenURLFunc 封装外部 TSX 视图经宿主受控通道打开安全 http/https 链接的回调签名；
// forceExternal 为 false 时允许优先路由至内置浏览器 link_opener，为 true 时直达系统外链打开器。
type OpenURLFunc func(
	ctx context.Context,
	pluginID, instanceGeneration, surfaceID string,
	mountSeq uint64,
	rawURL, sessionID string,
	forceExternal bool,
) error

// SurfaceLifecycleHost 封装外部 TSX 表面生命周期、受控资产暂存、手势签发、浮层/模态态与全局宿主服务回调。
type SurfaceLifecycleHost struct {
	// BaseCtx 返回宿主级生命周期取消上下文，供 TSX 后台挂载/通知/动作协程级联取消；未注入时回退 context.Background()。
	BaseCtx               func() context.Context
	StagedUIAssets        func(pluginID string) (dir, generation string, assets []pluginapi.AssetDigest, ok bool)
	AllocateMountSeq      func() uint64
	MountUI               func(ctx context.Context, pluginID string, req pluginapi.UIMountRequest) (json.RawMessage, string, error)
	UnmountUI             func(ctx context.Context, pluginID, instanceGeneration string, body pluginapi.UIUnmountBody) error
	InvokeUIRPC           func(ctx context.Context, pluginID, instanceGeneration string, mountSeq uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error)
	IssueGesture          func(pluginID, instanceGeneration, surfaceID, actionID, targetID string) string
	IssueTSXGesture       func(pluginID, instanceGeneration, surfaceID string, mountSeq uint64, actionID, targetID string) (string, error)
	ClearSurfaceGestures  func(surfaceID string)
	SetSurfaceOverlayOpen func(surfaceID string, open bool)
	SetSurfaceModalOpen   func(surfaceID string, open bool)
	CloseModal            func(pluginID, slotID string)
	OnModalStyleChanged   func(surfaceID string)
	CloseSidebarDrawer    func()
	SetPanelScope         func(pluginID, pageID, surfaceID string, scope *PanelScopeSpec)
	Locale                func() string
	Notify                func(pluginID, message, tone string)
	OnConsole             func(pluginID, level, message string)
	OnError               func(pluginID string, err error)
}

// InteractionHost 封装外部 TSX 视图的用户交互、外链/会话导航、工作区上下文与通用视图原语回调。
type InteractionHost struct {
	ResolveRequest    ResolveRequestFunc
	OpenURL           OpenURLFunc
	CopyText          func(ctx context.Context, pluginID, text string) error
	OpenSessionLink   func(sessionID string)
	OpenMarkdownImage func(url, alt string)
	FontSize          func() float32
	PermissionMode    func() string
	Projects          func() []HostProjectInfo
	EditorTheme       func(theme.Palette) *editor.Theme
	BuildListRow      func(spec pluginsurface.ListRowSpec)
}

// MediaHost 封装外部 TSX 视图的受控图片导入/解析、媒体批注以及系统文件与拖放路径授权回调。
type MediaHost struct {
	ImportImage           func(pluginID, generation, surfaceID string, droppedPaths []string, deliver func(FileImportResult))
	ResolveImageRef       func(pluginID, imageRef string, maxSide int) (*ui.Bitmap, bool)
	ImageReadyRev         func() uint64
	AnnotateMedia         func(pluginID, generation, surfaceID, sessionID, mediaRef string, deliver func(MediaAnnotateResult))
	PickPaths             func(pluginID, generation, surfaceID string, opts PathPickOptions, deliver func(PathPickResult))
	AuthorizeDroppedFiles func(pluginID, generation, surfaceID string, paths []string, deliver func(PathPickResult))
}

// ChatEmbedHost 封装外部 TSX 视图嵌入受控专属会话聊天窗格、请求卡、回合工具流与 Markdown/附件原语回调。
type ChatEmbedHost struct {
	BuildChatPane        func(pluginID, surfaceID string, opts ChatPaneOptions)
	SendChatPanePrompt   func(pluginID, surfaceID, sessionID, text string) bool
	DraftChatPanePrompt  func(pluginID, surfaceID, sessionID, text string) bool
	ReleaseChatPane      func(pluginID, surfaceID, paneID string)
	ReleaseChatSurface   func(pluginID, surfaceID string)
	BuildRequests        func(pluginID, surfaceID string, opts RequestsOptions)
	BuildTurnTools       func(pluginID, surfaceID string, opts TurnToolsOptions)
	ModelCatalog         func() ModelCatalogSnapshot
	BuildAttachmentStrip func(pluginID, surfaceID, key string, paths func() []string, onRemove func(string)) bool
	BuildSentAttachments func(pluginID, surfaceID, key, sessionID string, paths []string) bool
	BuildBackToBottom    func(key string, scroll *ui.ScrollState, unread func() bool, onReturn func()) bool
	BuildMarkdown        func(pluginID, surfaceID string, opts MarkdownOptions) bool
}

// TerminalHost 封装外部 TSX 视图嵌入受控流式原生终端的挂载、字号/配色热更新与脱敏截尾回调。
type TerminalHost struct {
	BuildTerminal       func(pluginID, surfaceID, streamID string, fontSize float32)
	SetTerminalFont     func(pluginID, streamID string, fontSize float32)
	SetTerminalTheme    func(pluginID, streamID, themeJSON string)
	CaptureTerminalTail func(pluginID, streamID string, maxLines int) (string, error)
}

// Host 封装 tsxhost 依赖的 5 个语义子契约集合（值字段，主 UI 线程装配，零互斥锁、零反向依赖）。
type Host struct {
	Lifecycle   SurfaceLifecycleHost
	Interaction InteractionHost
	Media       MediaHost
	Chat        ChatEmbedHost
	Terminal    TerminalHost
}

// MountSpec 描述一次外部插件 TSX 视图槽位的完整挂载参数。
type MountSpec struct {
	PluginID       string
	DisplayName    string
	Origin         string
	Generation     string
	SurfaceID      string
	SlotID         string
	PageID         string
	SlotKind       pluginapi.UISlotKind
	UISlot         uischema.SlotKind
	Entry          string
	Title          string
	Icon           string
	SessionID      string
	WindowID       string
	Popout         bool
	Width          float32
	InitialContext json.RawMessage
}

// SurfaceInfo 作为 PlumeHost.info() 返回给外部 TSX 插件的只读上下文元信息。
type SurfaceInfo struct {
	PluginID   string `json:"pluginId"`
	SurfaceID  string `json:"surfaceId"`
	SlotID     string `json:"slotId"`
	Slot       string `json:"slot"`
	Locale     string `json:"locale"`
	Generation string `json:"generation"`
	SessionID  string `json:"sessionId,omitempty"`
	Context    any    `json:"context,omitempty"`
}

// stagedMemFS 实现只读内存 fs.FS，仅包含清单 uiAssets 白名单内经 SHA-256 校验暂存的文件。
type stagedMemFS struct {
	files map[string][]byte
}

func (m *stagedMemFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	data, ok := m.files[name]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return &stagedMemFile{
		name: path.Base(name),
		data: data,
		r:    bytes.NewReader(data),
	}, nil
}

type stagedMemFile struct {
	name string
	data []byte
	r    *bytes.Reader
}

func (f *stagedMemFile) Stat() (fs.FileInfo, error) { return f, nil }
func (f *stagedMemFile) Read(p []byte) (int, error) { return f.r.Read(p) }
func (f *stagedMemFile) Close() error               { return nil }
func (f *stagedMemFile) Name() string               { return f.name }
func (f *stagedMemFile) Size() int64                { return int64(len(f.data)) }
func (f *stagedMemFile) Mode() fs.FileMode          { return 0o444 }
func (f *stagedMemFile) ModTime() time.Time         { return time.Time{} }
func (f *stagedMemFile) IsDir() bool                { return false }
func (f *stagedMemFile) Sys() any                   { return nil }

// buildStagedTSXFS 仅将清单 uiAssets 声明的 ui/ 下非软链常规文件载入只读内存 FS，
// 返回根相对于 ui/ 的入口路径（如 "Settings.tsx"）以防止越界导入目录外任何文件。
func buildStagedTSXFS(stagedUIDir string, assets []pluginapi.AssetDigest, entry string) (*stagedMemFS, string, error) {
	cleanRoot := filepath.Clean(strings.TrimSpace(stagedUIDir))
	if cleanRoot == "" || cleanRoot == "." {
		return nil, "", errors.New("staged ui directory unavailable")
	}
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return nil, "", fmt.Errorf("resolve staging root: %w", err)
	}
	cleanEntry := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(strings.TrimSpace(entry), `\`, "/")), "/")
	if !strings.HasPrefix(cleanEntry, "ui/") {
		return nil, "", fmt.Errorf("invalid tsx entry %q", entry)
	}
	relEntry := strings.TrimPrefix(cleanEntry, "ui/")
	if relEntry == "" || !fs.ValidPath(relEntry) {
		return nil, "", fmt.Errorf("invalid tsx relative entry %q", entry)
	}

	files := make(map[string][]byte, len(assets))
	var total int64
	for _, a := range assets {
		p := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(strings.TrimSpace(a.Path), `\`, "/")), "/")
		if !strings.HasPrefix(p, "ui/") {
			continue
		}
		rel := strings.TrimPrefix(p, "ui/")
		if rel == "" || !fs.ValidPath(rel) || !pluginruntime.IsTSXModuleAsset(rel) {
			continue
		}
		full := filepath.Clean(filepath.Join(cleanRoot, filepath.FromSlash(rel)))
		relCheck, relErr := filepath.Rel(cleanRoot, full)
		if relErr != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
			return nil, "", fmt.Errorf("staged asset %q escapes ui root", a.Path)
		}
		info, lerr := os.Lstat(full)
		if lerr != nil {
			return nil, "", fmt.Errorf("stat staged asset %q: %w", a.Path, lerr)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, "", fmt.Errorf("staged asset %q must be a regular non-symlink file", a.Path)
		}
		realParent, perr := filepath.EvalSymlinks(filepath.Dir(full))
		if perr != nil {
			return nil, "", fmt.Errorf("resolve parent for %q: %w", a.Path, perr)
		}
		pRel, prErr := filepath.Rel(filepath.Clean(realRoot), filepath.Clean(realParent))
		if prErr != nil || pRel == ".." || strings.HasPrefix(pRel, ".."+string(filepath.Separator)) {
			return nil, "", fmt.Errorf("staged asset %q parent escapes staging root", a.Path)
		}
		remaining := MaxStagedTSXTotalBytes - total
		if remaining <= 0 || info.Size() > remaining {
			return nil, "", fmt.Errorf("staged tsx assets exceed %d bytes limit", MaxStagedTSXTotalBytes)
		}
		f, oerr := os.Open(full)
		if oerr != nil {
			return nil, "", fmt.Errorf("open staged asset %q: %w", a.Path, oerr)
		}
		raw, rerr := io.ReadAll(io.LimitReader(f, remaining+1))
		_ = f.Close() // 只读快照文件关闭错误不影响已读内容
		if rerr != nil {
			return nil, "", fmt.Errorf("read staged asset %q: %w", a.Path, rerr)
		}
		total += int64(len(raw))
		if total > MaxStagedTSXTotalBytes {
			return nil, "", fmt.Errorf("staged tsx assets exceed %d bytes limit", MaxStagedTSXTotalBytes)
		}
		if verr := pluginruntime.ValidateTSXModuleSource(rel, raw); verr != nil {
			return nil, "", verr
		}
		files[rel] = raw
	}
	if _, ok := files[relEntry]; !ok {
		return nil, "", fmt.Errorf("tsx entry %q missing from staged uiAssets", entry)
	}
	return &stagedMemFS{files: files}, relEntry, nil
}
