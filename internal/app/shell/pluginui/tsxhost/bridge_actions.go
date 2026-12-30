// bridge_actions.go 实现 PlumeHost 面向外部 TSX 插件的上下文查询、初始状态读取、受控外链、
// 请求卡裁决、模态窗尺寸/关闭与受控图片选择桥接，以及参数规范化辅助函数。
package tsxhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/pluginui/tsxhost/embedded"
	"plume/internal/core/session"
)

const (
	// 视图内存快照缓存硬上限：对齐内置 ViewCache 语义，仅作切页零冷启 SWR 瞬态内存缓存，
	// 严禁无界增长，插件进程退出、停用、代际切换或宿主关闭时立即清空。
	maxTSXViewCacheEntryBytes   = 256 * 1024
	maxTSXViewCacheKeyLen       = 128
	maxTSXViewCachePerPlugin    = 32
	maxTSXViewCacheTotalEntries = 256
	initStateCachePrefix        = "__init__:"
	maxChatPanePromptBytes      = 64 * 1024
)

type tsxViewCacheKey struct {
	pluginID   string
	generation string
	slotKey    string
}

func (c *Controller) loadViewCache(pluginID, generation, slotKey string) []byte {
	if c == nil {
		return nil
	}
	pid := strings.TrimSpace(pluginID)
	sk := strings.TrimSpace(slotKey)
	if pid == "" || sk == "" {
		return nil
	}
	gen := strings.TrimSpace(generation)
	if gen == "" {
		gen = "gen0"
	}
	snap := c.viewCache.Load()
	if snap == nil {
		return nil
	}
	raw, ok := (*snap)[tsxViewCacheKey{pluginID: pid, generation: gen, slotKey: sk}]
	if !ok || len(raw) == 0 {
		return nil
	}
	return bytes.Clone(raw)
}

func (c *Controller) saveViewCache(pluginID, generation, slotKey string, raw []byte) bool {
	if c == nil {
		return false
	}
	pid := strings.TrimSpace(pluginID)
	sk := strings.TrimSpace(slotKey)
	if pid == "" || sk == "" || len(sk) > maxTSXViewCacheKeyLen || len(raw) > maxTSXViewCacheEntryBytes {
		return false
	}
	gen := strings.TrimSpace(generation)
	if gen == "" {
		gen = "gen0"
	}
	ck := tsxViewCacheKey{pluginID: pid, generation: gen, slotKey: sk}
	trimmed := bytes.TrimSpace(raw)
	deleting := len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
	for {
		oldPtr := c.viewCache.Load()
		var oldMap map[tsxViewCacheKey][]byte
		if oldPtr != nil {
			oldMap = *oldPtr
		}
		if deleting {
			if _, exists := oldMap[ck]; !exists {
				return true
			}
			next := make(map[tsxViewCacheKey][]byte, max(0, len(oldMap)-1))
			for k, v := range oldMap {
				if k != ck {
					next[k] = v
				}
			}
			if c.viewCache.CompareAndSwap(oldPtr, &next) {
				return true
			}
			continue
		}
		if _, exists := oldMap[ck]; !exists {
			if len(oldMap) >= maxTSXViewCacheTotalEntries {
				return false
			}
			pluginCount := 0
			for k := range oldMap {
				if k.pluginID == pid {
					pluginCount++
				}
			}
			if pluginCount >= maxTSXViewCachePerPlugin {
				return false
			}
		}
		next := make(map[tsxViewCacheKey][]byte, len(oldMap)+1)
		maps.Copy(next, oldMap)
		next[ck] = bytes.Clone(trimmed)
		if c.viewCache.CompareAndSwap(oldPtr, &next) {
			return true
		}
	}
}

func (c *Controller) clearViewCachePlugin(pluginID string) {
	if c == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return
	}
	for {
		oldPtr := c.viewCache.Load()
		if oldPtr == nil || len(*oldPtr) == 0 {
			return
		}
		oldMap := *oldPtr
		hasAny := false
		for k := range oldMap {
			if k.pluginID == pid {
				hasAny = true
				break
			}
		}
		if !hasAny {
			return
		}
		next := make(map[tsxViewCacheKey][]byte, len(oldMap))
		for k, v := range oldMap {
			if k.pluginID != pid {
				next[k] = v
			}
		}
		if c.viewCache.CompareAndSwap(oldPtr, &next) {
			return
		}
	}
}

// Context 返回宿主注入到当前 TSX 表面的最新上下文载荷（如工具卡参数/输出、代码块源码、面板 cwd 或请求载荷）。
func (b *pluginHostBridge) Context() any {
	if b == nil || b.rec == nil {
		return nil
	}
	return decodeJSONAny(b.rec.currentContextRaw())
}

// InitialState 返回后端 MountUI 首次挂载返回的初始状态载荷（未就绪或空载荷时返回 nil）。
func (b *pluginHostBridge) InitialState() any {
	if b == nil || b.rec == nil {
		return nil
	}
	return decodeJSONAny(b.rec.currentInitialStateRaw())
}

// LoadViewCache 同步读取当前插件同代际下暂存于宿主内存的只读视图快照（对齐内置 ViewCache，用于切页第 0 帧零冷启水合）。
func (b *pluginHostBridge) LoadViewCache(key string) any {
	if b == nil || b.rec == nil || b.ctrl == nil || b.rec.closed.Load() {
		return nil
	}
	sk := strings.TrimSpace(key)
	if sk == "" || strings.HasPrefix(sk, "__") || len(sk) > maxTSXViewCacheKeyLen {
		return nil
	}
	return decodeJSONAny(b.ctrl.loadViewCache(b.rec.spec.PluginID, b.rec.spec.Generation, sk))
}

// SaveViewCache 将当前插件的非敏感视图快照写入宿主受限内存缓存（传 null 删除；单条上限 256 KiB，进程停止或停用时自动清空）。
func (b *pluginHostBridge) SaveViewCache(key string, value any) bool {
	if b == nil || b.rec == nil || b.ctrl == nil || b.rec.closed.Load() {
		return false
	}
	sk := strings.TrimSpace(key)
	if sk == "" || strings.HasPrefix(sk, "__") || len(sk) > maxTSXViewCacheKeyLen {
		return false
	}
	if value == nil {
		return b.ctrl.saveViewCache(b.rec.spec.PluginID, b.rec.spec.Generation, sk, nil)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return false
	}
	return b.ctrl.saveViewCache(b.rec.spec.PluginID, b.rec.spec.Generation, sk, raw)
}

// OpenExternal 校验近期受信任用户交互与 http/https 安全协议后，经宿主受控外链路由打开目标地址。
func (b *pluginHostBridge) OpenExternal(ctx context.Context, rawURL string) error {
	if b == nil || b.rec == nil || b.rec.closed.Load() {
		return errors.New("tsx surface closed")
	}
	cleanURL, err := validateSafeExternalURL(rawURL)
	if err != nil {
		return err
	}
	if !b.rec.consumeTrustedInput() {
		return errors.New("user gesture required: call openExternal inside a direct user interaction")
	}
	if b.host == nil || b.host.Interaction.OpenURL == nil {
		return errors.New("host external url opener unavailable")
	}
	instGen := b.rec.spec.Generation
	mountSeq := b.rec.currentMountSeq()
	if id := b.rec.identity.Load(); id != nil {
		instGen = id.instanceGen
		if id.mountSeq > 0 {
			mountSeq = id.mountSeq
		}
	}
	if err := b.host.Interaction.OpenURL(ctx, b.rec.spec.PluginID, instGen, b.rec.spec.SurfaceID, mountSeq, cleanURL, b.rec.currentSessionID(), true); err != nil {
		b.reportError(err)
		return err
	}
	return nil
}

// ResolveRequest 供 request_card 槽位在受信任用户交互后提交审批/人工提问裁决（answer / decline / allowAuto）。
func (b *pluginHostBridge) ResolveRequest(ctx context.Context, requestID, decision string, value any) (any, error) {
	if b == nil || b.rec == nil || b.rec.closed.Load() {
		return nil, errors.New("tsx surface closed")
	}
	if b.rec.spec.SlotKind != pluginapi.UISlotRequestCard {
		return nil, errors.New("resolveRequest is only allowed from request_card slots")
	}
	reqID := strings.TrimSpace(requestID)
	if reqID == "" {
		return nil, errors.New("requestId must not be empty")
	}
	dec := strings.TrimSpace(decision)
	if dec != "answer" && dec != "decline" && dec != "allowAuto" {
		return nil, errors.New("unsupported request decision")
	}
	boundReqID := boundRequestIDFromRaw(b.rec.currentContextRaw())
	if boundReqID != "" && boundReqID != reqID {
		return nil, errors.New("requestId does not match bound request_card surface")
	}
	if !b.rec.consumeTrustedInput() {
		return nil, errors.New("user gesture required: call resolveRequest inside a direct user interaction")
	}
	if b.host == nil || b.host.Interaction.ResolveRequest == nil {
		return nil, errors.New("host human request resolver unavailable")
	}
	var payload json.RawMessage
	if value != nil {
		raw, merr := json.Marshal(value)
		if merr != nil {
			return nil, fmt.Errorf("marshal request decision value: %w", merr)
		}
		if trimmed := bytes.TrimSpace(raw); len(trimmed) > 0 && string(trimmed) != "null" {
			payload = trimmed
		}
	}
	instGen := b.rec.spec.Generation
	mountSeq := b.rec.currentMountSeq()
	if id := b.rec.identity.Load(); id != nil {
		instGen = id.instanceGen
		if id.mountSeq > 0 {
			mountSeq = id.mountSeq
		}
	}
	resRaw, err := b.host.Interaction.ResolveRequest(ctx, b.rec.spec.PluginID, instGen, b.rec.spec.SurfaceID, mountSeq, boundReqID, reqID, dec, payload)
	if err != nil {
		b.reportError(err)
		return nil, err
	}
	if out := decodeJSONAny(resRaw); out != nil {
		return out, nil
	}
	return map[string]any{"ok": true}, nil
}

// CloseModal 请求宿主关闭当前 TSX 表面所属的原生模态窗。
func (b *pluginHostBridge) CloseModal() {
	if b.rec == nil || b.rec.closed.Load() || b.host == nil || b.host.Lifecycle.CloseModal == nil {
		return
	}
	b.host.Lifecycle.CloseModal(b.rec.spec.PluginID, b.rec.spec.SlotID)
}

// SetModalStyle 更新当前 TSX 模态窗向宿主声明的尺寸上限与暗幕透明度偏好，并通知宿主刷新弹窗外观。
func (b *pluginHostBridge) SetModalStyle(opts ModalStyle) {
	if b.rec == nil || b.rec.closed.Load() {
		return
	}
	norm := normalizeModalStyle(opts)
	prev := b.rec.modalStyle.Load()
	if prev != nil && *prev == norm {
		return
	}
	b.rec.modalStyle.Store(&norm)
	if b.host != nil && b.host.Lifecycle.OnModalStyleChanged != nil {
		b.host.Lifecycle.OnModalStyleChanged(b.rec.spec.SurfaceID)
	}
}

// PickImage 在受信任用户交互后拉起宿主受控图片选择对话框并异步返回不透明 ImageRef（绝不暴露本地绝对路径）。
func (b *pluginHostBridge) PickImage(ctx context.Context) (FileImportResult, error) {
	if b.rec == nil || b.rec.closed.Load() {
		return FileImportResult{Status: "error", Error: "tsx surface closed"}, errors.New("tsx surface closed")
	}
	if !b.rec.consumeTrustedInput() {
		return FileImportResult{Status: "error", Error: "user gesture required"}, errors.New("user gesture required to pick image")
	}
	if b.host == nil || b.host.Media.ImportImage == nil {
		return FileImportResult{Status: "error", Error: "image import unavailable"}, errors.New("host image import unavailable")
	}
	ch := make(chan FileImportResult, 1)
	b.rec.importImage(b.host, nil, func(res FileImportResult) {
		select {
		case ch <- res:
		default:
		}
	})
	select {
	case res := <-ch:
		return res, nil
	case <-ctx.Done():
		return FileImportResult{Status: "canceled"}, ctx.Err()
	}
}

// CopyText 在受信任用户交互后将不超过 1 MiB 的纯文本写入系统剪贴板。
func (b *pluginHostBridge) CopyText(ctx context.Context, text string) error {
	if b == nil || b.rec == nil || b.rec.closed.Load() {
		return errors.New("tsx surface closed")
	}
	if len(text) > MaxClipboardCopyBytes {
		return fmt.Errorf("clipboard text exceeds %d bytes limit", MaxClipboardCopyBytes)
	}
	if !b.rec.consumeTrustedInput() {
		return errors.New("user gesture required: call copyText inside a direct user interaction")
	}
	if b.host == nil || b.host.Interaction.CopyText == nil {
		return errors.New("host clipboard writer unavailable")
	}
	return b.host.Interaction.CopyText(ctx, b.rec.spec.PluginID, text)
}

// PickFiles 在受信任用户交互后弹出系统文件选择对话框并返回经核验的非软链常规文件路径。
func (b *pluginHostBridge) PickFiles(ctx context.Context, opts PathPickOptions) (PathPickResult, error) {
	opts.Directory = false
	return b.pickPathsWithGesture(ctx, opts, "user gesture required to pick files")
}

// PickDirectory 在受信任用户交互后弹出系统目录选择对话框并返回经核验的非软链目录路径。
func (b *pluginHostBridge) PickDirectory(ctx context.Context, opts PathPickOptions) (PathPickResult, error) {
	opts.Directory = true
	opts.Multiple = false
	return b.pickPathsWithGesture(ctx, opts, "user gesture required to pick directory")
}

func (b *pluginHostBridge) pickPathsWithGesture(ctx context.Context, opts PathPickOptions, gestureErr string) (PathPickResult, error) {
	if b == nil || b.rec == nil || b.rec.closed.Load() {
		return PathPickResult{Status: "error", Error: "tsx surface closed"}, errors.New("tsx surface closed")
	}
	if !b.rec.consumeTrustedInput() {
		return PathPickResult{Status: "error", Error: "user gesture required"}, errors.New(gestureErr)
	}
	if b.host == nil || b.host.Media.PickPaths == nil {
		return PathPickResult{Status: "error", Error: "path picker unavailable"}, errors.New("host path picker unavailable")
	}
	ch := make(chan PathPickResult, 1)
	b.rec.pickPaths(b.host, opts, func(res PathPickResult) {
		select {
		case ch <- res:
		default:
		}
	})
	select {
	case res := <-ch:
		return res, nil
	case <-ctx.Done():
		return PathPickResult{Status: "canceled"}, ctx.Err()
	}
}

// SendToChatPane 在受信任用户交互后向归属当前插件的指定自有会话投递文本（Loading 期间回落写草稿）。
func (b *pluginHostBridge) SendToChatPane(sessionID, text string) (bool, error) {
	var deliver func(pluginID, surfaceID, sessionID, text string) bool
	if b != nil && b.host != nil {
		deliver = b.host.Chat.SendChatPanePrompt
	}
	return b.deliverToChatPane(sessionID, text, "sendToChatPane", deliver)
}

// DraftToChatPane 在受信任用户交互后将文本预填至归属当前插件的指定自有会话输入框草稿并聚焦，绝不自动发送。
func (b *pluginHostBridge) DraftToChatPane(sessionID, text string) (bool, error) {
	var deliver func(pluginID, surfaceID, sessionID, text string) bool
	if b != nil && b.host != nil {
		deliver = b.host.Chat.DraftChatPanePrompt
	}
	return b.deliverToChatPane(sessionID, text, "draftToChatPane", deliver)
}

func (b *pluginHostBridge) deliverToChatPane(
	sessionID, text, methodName string,
	deliver func(pluginID, surfaceID, sessionID, text string) bool,
) (bool, error) {
	if b == nil || b.rec == nil || b.rec.closed.Load() {
		return false, errors.New("tsx surface closed")
	}
	sid := strings.TrimSpace(sessionID)
	if !embedded.IsValidSessionID(sid) {
		return false, fmt.Errorf("invalid sessionId %q", sessionID)
	}
	if strings.TrimSpace(text) == "" {
		return false, errors.New("prompt text must not be empty")
	}
	if len(text) > maxChatPanePromptBytes {
		return false, fmt.Errorf("prompt text exceeds %d bytes limit", maxChatPanePromptBytes)
	}
	if b.host == nil || deliver == nil {
		return false, errors.New("host chat pane unavailable")
	}
	if !b.rec.consumeTrustedInput() {
		return false, fmt.Errorf("user gesture required: call %s inside a direct user interaction", methodName)
	}
	ok := deliver(b.rec.spec.PluginID, b.rec.spec.SurfaceID, sid, text)
	if !ok {
		// 投递未生效时归还本次瞬态点击手势，确保单次点击内可继续执行复制剪贴板或重试兜底。
		b.rec.markTrustedInput()
	}
	return ok, nil
}

// CaptureTerminalTail 读取归属当前插件的活跃逻辑终端末 N 行（钳制 1..500），并经宿主 redact.Text 统一脱敏。
func (b *pluginHostBridge) CaptureTerminalTail(streamID string, maxLines int) (string, error) {
	if b == nil || b.rec == nil || b.rec.closed.Load() {
		return "", errors.New("tsx surface closed")
	}
	sid := strings.TrimSpace(streamID)
	if !pluginapi.IsValidTerminalStreamID(sid) {
		return "", errors.New("invalid terminal streamId")
	}
	if maxLines <= 0 {
		maxLines = 100
	} else if maxLines > pluginapi.MaxTerminalTailLines {
		maxLines = pluginapi.MaxTerminalTailLines
	}
	if b.host == nil || b.host.Terminal.CaptureTerminalTail == nil {
		return "", errors.New("host terminal capture unavailable")
	}
	return b.host.Terminal.CaptureTerminalTail(b.rec.spec.PluginID, sid, maxLines)
}

// CloseSidebarDrawer 在窄屏抽屉态由 page_sidebar 点选条目后收起宿主左侧抽屉。
func (b *pluginHostBridge) CloseSidebarDrawer() {
	if b == nil || b.rec == nil || b.rec.closed.Load() {
		return
	}
	if b.host != nil && b.host.Lifecycle.CloseSidebarDrawer != nil {
		b.host.Lifecycle.CloseSidebarDrawer()
	}
}

// Models 返回宿主当前已配置的模型目录只读脱敏快照（统一从 ModelCatalog 单一真源派生，绝不暴露 API Key 或连接凭据）。
func (b *pluginHostBridge) Models() []HostModelInfo {
	if b == nil || b.rec == nil || b.rec.closed.Load() || b.host == nil || b.host.Chat.ModelCatalog == nil {
		return nil
	}
	return hostModelsFromCatalog(b.host.Chat.ModelCatalog())
}

// DefaultModel 返回宿主当前全局默认模型 ID（统一从 ModelCatalog 单一真源读取，未配置时为空串）。
func (b *pluginHostBridge) DefaultModel() string {
	if b == nil || b.rec == nil || b.rec.closed.Load() || b.host == nil || b.host.Chat.ModelCatalog == nil {
		return ""
	}
	return strings.TrimSpace(b.host.Chat.ModelCatalog().DefaultModel)
}

// Projects 返回用户在 Plume 中已配置的项目工作区只读列表。
func (b *pluginHostBridge) Projects() []HostProjectInfo {
	if b == nil || b.rec == nil || b.rec.closed.Load() || b.host == nil || b.host.Interaction.Projects == nil {
		return nil
	}
	return b.host.Interaction.Projects()
}

// openMarkdownLink 强制经 Plume 外链与 session:// 白名单打开 Markdown 链接（优先走内置浏览器 link_opener 或通用会话路由），
// 并立即消费本次点击产生的瞬态手势窗口，避免残留给后台 JS 窃用。
func openMarkdownLink(host *Host, rec *surfaceRecord, dest string) {
	_ = rec.consumeTrustedInput()
	if sid, ok := session.ParseSessionLinkID(dest); ok {
		if host != nil && host.Interaction.OpenSessionLink != nil {
			host.Interaction.OpenSessionLink(sid)
		}
		return
	}
	cleanURL, err := validateSafeExternalURL(dest)
	if err != nil {
		return
	}
	if host == nil || host.Interaction.OpenURL == nil {
		return
	}
	var pluginID, instGen, surfaceID, sessionID string
	var mountSeq uint64
	if rec != nil {
		pluginID = rec.spec.PluginID
		surfaceID = rec.spec.SurfaceID
		sessionID = rec.currentSessionID()
		instGen = rec.spec.Generation
		mountSeq = rec.currentMountSeq()
		if id := rec.identity.Load(); id != nil {
			instGen = id.instanceGen
			if id.mountSeq > 0 {
				mountSeq = id.mountSeq
			}
		}
	}
	openFn := host.Interaction.OpenURL
	onErr := host.Lifecycle.OnError
	parentCtx := surfaceOrHostLifeCtx(rec, host)
	go func() {
		openCtx, cancel := context.WithTimeout(parentCtx, 3*time.Second)
		defer cancel()
		if err := openFn(openCtx, pluginID, instGen, surfaceID, mountSeq, cleanURL, sessionID, false); err != nil && onErr != nil {
			onErr(pluginID, err)
		}
	}()
}

func mergeGestureArgs(args any, surfaceID, token string) (map[string]any, error) {
	out := make(map[string]any, 4)
	if args != nil {
		switch m := args.(type) {
		case map[string]any:
			for k, v := range m {
				out[k] = v
			}
		default:
			raw, err := json.Marshal(args)
			if err != nil {
				return nil, fmt.Errorf("marshal gesture rpc args: %w", err)
			}
			trimmed := bytes.TrimSpace(raw)
			if len(trimmed) > 0 && string(trimmed) != "null" {
				if err := json.Unmarshal(trimmed, &out); err != nil {
					return nil, fmt.Errorf("rpcWithGesture args must be a JSON object: %w", err)
				}
			}
		}
	}
	out["surfaceId"] = surfaceID
	out["gestureToken"] = token
	return out, nil
}

func normalizeModalStyle(in ModalStyle) ModalStyle {
	out := in
	if out.MaxWidth > 0 {
		out.MaxWidth = min(float32(1200), max(float32(320), out.MaxWidth))
	} else {
		out.MaxWidth = 0
	}
	if out.MaxHeight > 0 {
		out.MaxHeight = min(float32(1000), max(float32(240), out.MaxHeight))
	} else {
		out.MaxHeight = 0
	}
	switch strings.ToLower(strings.TrimSpace(out.BackdropStyle)) {
	case "translucent":
		out.BackdropStyle = "translucent"
	case "default":
		out.BackdropStyle = "default"
	default:
		out.BackdropStyle = ""
	}
	return out
}

func normalizeLocale(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "zh-Hans"
	}
	return v
}

func decodeJSONAny(raw []byte) any {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	var out any
	if err := json.Unmarshal(trimmed, &out); err != nil {
		return string(trimmed)
	}
	return out
}

func boundRequestIDFromRaw(raw []byte) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	var obj struct {
		RequestID string `json:"requestId"`
	}
	if json.Unmarshal(trimmed, &obj) != nil {
		return ""
	}
	return strings.TrimSpace(obj.RequestID)
}
