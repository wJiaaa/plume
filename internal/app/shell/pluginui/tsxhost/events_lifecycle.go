// events_lifecycle.go 提供 tsxhost 的单飞挂载去重、后端 ui.publish 事件推送、子进程重启代际重置、受信任手势 RPC、弹窗控制与受控选图桥接。
package tsxhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	// trustedGestureWindow 限定用户直接点击/按键/拖放交互后允许签发高权限手势令牌的有效时间窗口。
	trustedGestureWindow = 2 * time.Second
	// singleFlightMountTimeout 防止单次底层插件冷启动卡死导致并发调用方永久等待。
	singleFlightMountTimeout = 10 * time.Second
)

type mountFlight struct {
	done chan struct{}
	id   *mountedIdentity
	err  error
}

func (rec *surfaceRecord) markTrustedInput() {
	if rec == nil {
		return
	}
	rec.lastTrustedInputNano.Store(time.Now().UnixNano())
}

func (rec *surfaceRecord) hasRecentTrustedInput() bool {
	if rec == nil {
		return false
	}
	ts := rec.lastTrustedInputNano.Load()
	if ts <= 0 {
		return false
	}
	elapsed := time.Since(time.Unix(0, ts))
	return elapsed >= 0 && elapsed <= trustedGestureWindow
}

// importImage 统一经宿主受控通道发起异步选图或拖放导入；仅当宿主回传成功且表面未关闭时刷新瞬态用户激活，
// 避免用户在系统文件框中浏览超过 trustedGestureWindow 导致回调内的 rpcWithGesture 被误拒。
func (rec *surfaceRecord) importImage(host *Host, paths []string, deliver func(FileImportResult)) {
	if rec != nil && rec.closed.Load() {
		if deliver != nil {
			deliver(FileImportResult{Status: "error", Error: "tsx surface closed"})
		}
		return
	}
	if host == nil || host.ImportImage == nil {
		if deliver != nil {
			deliver(FileImportResult{Status: "error", Error: "image import unavailable"})
		}
		return
	}
	pluginID, gen, surfID := "", "", ""
	if rec != nil {
		pluginID = rec.spec.PluginID
		gen = rec.spec.Generation
		surfID = rec.spec.SurfaceID
	}
	host.ImportImage(pluginID, gen, surfID, paths, func(res FileImportResult) {
		if rec != nil {
			if rec.closed.Load() {
				return
			}
			// 因为系统文件框选图或拖放确认本身属于宿主已核验的真实用户交互（且浏览耗时无上界），
			// 所以仅在导入成功且持有有效 ImageRef 时授予一次新的瞬态激活，取消或失败绝不刷新手势窗口。
			if res.Status == "ok" && strings.TrimSpace(res.ImageRef) != "" {
				rec.markTrustedInput()
			}
		}
		if deliver != nil {
			deliver(res)
		}
	})
}

// Rpc 异步经由宿主 MountUI + InvokeUIRPC 转发至插件 Go 子进程后端并返回解码后的 JSON 值。
func (b *pluginHostBridge) Rpc(ctx context.Context, method string, args any) (any, error) {
	if b.rec.closed.Load() {
		return nil, errors.New("tsx surface closed")
	}
	if b.host == nil || b.host.InvokeUIRPC == nil {
		return nil, errors.New("plugin runtime rpc unavailable")
	}
	method = strings.TrimSpace(method)
	if method == "" {
		return nil, errors.New("rpc method must not be empty")
	}
	id, err := b.ensureMounted(ctx)
	if err != nil {
		b.reportError(err)
		return nil, err
	}
	return b.invokeRPCWithIdentity(ctx, id, method, args)
}

// RpcWithGesture 校验近期真实用户交互窗口后签发一次性宿主手势令牌并注入 RPC 参数，供需强用户手势的宿主写能力（如换肤、系统主题切换）使用。
func (b *pluginHostBridge) RpcWithGesture(ctx context.Context, method string, args any) (any, error) {
	if b.rec.closed.Load() {
		return nil, errors.New("tsx surface closed")
	}
	if b.host == nil || b.host.InvokeUIRPC == nil {
		return nil, errors.New("plugin runtime rpc unavailable")
	}
	method = strings.TrimSpace(method)
	if method == "" {
		return nil, errors.New("rpc method must not be empty")
	}
	if !b.rec.hasRecentTrustedInput() {
		return nil, errors.New("user gesture required: call rpcWithGesture inside a direct user interaction")
	}
	if b.host.IssueGesture == nil {
		return nil, errors.New("host gesture minting unavailable")
	}
	id, err := b.ensureMounted(ctx)
	if err != nil {
		b.reportError(err)
		return nil, err
	}
	token := strings.TrimSpace(b.host.IssueGesture(
		b.rec.spec.PluginID,
		id.instanceGen,
		b.rec.spec.SurfaceID,
		method,
		"",
	))
	if token == "" {
		return nil, errors.New("failed to mint host gesture token")
	}
	payload, err := mergeGestureArgs(args, b.rec.spec.SurfaceID, token)
	if err != nil {
		return nil, err
	}
	return b.invokeRPCWithIdentity(ctx, id, method, payload)
}

// CloseModal 请求宿主关闭当前 TSX 表面所属的原生模态窗。
func (b *pluginHostBridge) CloseModal() {
	if b.rec == nil || b.rec.closed.Load() || b.host == nil || b.host.CloseModal == nil {
		return
	}
	b.host.CloseModal(b.rec.spec.PluginID, b.rec.spec.SlotID)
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
	if b.host != nil && b.host.OnModalStyleChanged != nil {
		b.host.OnModalStyleChanged(b.rec.spec.SurfaceID)
	}
}

// PickImage 在受信任用户交互后拉起宿主受控图片选择对话框并异步返回不透明 ImageRef（绝不暴露本地绝对路径）。
func (b *pluginHostBridge) PickImage(ctx context.Context) (FileImportResult, error) {
	if b.rec == nil || b.rec.closed.Load() {
		return FileImportResult{Status: "error", Error: "tsx surface closed"}, errors.New("tsx surface closed")
	}
	if !b.rec.hasRecentTrustedInput() {
		return FileImportResult{Status: "error", Error: "user gesture required"}, errors.New("user gesture required to pick image")
	}
	if b.host == nil || b.host.ImportImage == nil {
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

func (b *pluginHostBridge) invokeRPCWithIdentity(ctx context.Context, id *mountedIdentity, method string, args any) (any, error) {
	rawArgs := json.RawMessage(`{}`)
	if args != nil {
		encoded, merr := json.Marshal(args)
		if merr != nil {
			return nil, fmt.Errorf("marshal rpc args: %w", merr)
		}
		if len(bytes.TrimSpace(encoded)) > 0 {
			rawArgs = encoded
		}
	}
	resp, err := b.host.InvokeUIRPC(ctx, b.rec.spec.PluginID, id.instanceGen, id.mountSeq, pluginapi.UIRPCRequest{
		SurfaceID: b.rec.spec.SurfaceID,
		Method:    method,
		SessionID: b.rec.spec.SessionID,
		Args:      rawArgs,
	})
	if err != nil {
		b.reportError(err)
		return nil, err
	}
	trimmed := bytes.TrimSpace(resp.Result)
	if len(trimmed) == 0 {
		return map[string]any{}, nil
	}
	var out any
	if uerr := json.Unmarshal(trimmed, &out); uerr != nil {
		return string(trimmed), nil
	}
	return out, nil
}

func (b *pluginHostBridge) reportError(err error) {
	if err != nil && b.host != nil && b.host.OnError != nil {
		b.host.OnError(b.rec.spec.PluginID, err)
	}
}

func (b *pluginHostBridge) ensureMounted(ctx context.Context) (*mountedIdentity, error) {
	for {
		if b.rec.closed.Load() {
			return nil, errors.New("tsx surface closed")
		}
		if cur := b.rec.identity.Load(); cur != nil {
			return cur, nil
		}
		if inFlight := b.rec.mounting.Load(); inFlight != nil {
			select {
			case <-inFlight.done:
				if cur := b.rec.identity.Load(); cur != nil {
					return cur, nil
				}
				if inFlight.err != nil {
					return nil, inFlight.err
				}
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}

		flight := &mountFlight{done: make(chan struct{})}
		if !b.rec.mounting.CompareAndSwap(nil, flight) {
			continue
		}
		id, err := b.performMount()
		flight.id = id
		flight.err = err
		if err == nil && id != nil {
			if b.rec.closed.Load() {
				b.unmountOrphanAsync(id)
				flight.id = nil
				flight.err = errors.New("tsx surface closed during mount")
			} else {
				b.rec.identity.Store(id)
			}
		}
		b.rec.mounting.CompareAndSwap(flight, nil)
		close(flight.done)
		return flight.id, flight.err
	}
}

func (b *pluginHostBridge) performMount() (*mountedIdentity, error) {
	var seq uint64 = 1
	if b.host.AllocateMountSeq != nil {
		seq = b.host.AllocateMountSeq()
	}
	instGen := b.rec.spec.Generation
	if b.host.MountUI != nil {
		mountCtx, cancel := context.WithTimeout(context.Background(), singleFlightMountTimeout)
		defer cancel()
		_, gen, err := b.host.MountUI(mountCtx, b.rec.spec.PluginID, pluginapi.UIMountRequest{
			SurfaceID: b.rec.spec.SurfaceID,
			SlotID:    b.rec.spec.SlotID,
			Kind:      b.rec.spec.SlotKind,
			SessionID: b.rec.spec.SessionID,
			Context:   b.rec.spec.InitialContext,
			MountSeq:  seq,
		})
		if err != nil {
			return nil, err
		}
		if trimmed := strings.TrimSpace(gen); trimmed != "" {
			instGen = trimmed
		}
	}
	return &mountedIdentity{instanceGen: instGen, mountSeq: seq}, nil
}

func (b *pluginHostBridge) unmountOrphanAsync(id *mountedIdentity) {
	if id == nil || b.host == nil || b.host.UnmountUI == nil {
		return
	}
	unmountFn := b.host.UnmountUI
	pluginID := b.rec.spec.PluginID
	body := pluginapi.UIUnmountBody{
		SurfaceID: b.rec.spec.SurfaceID,
		Reason:    "closed_during_mount",
		MountSeq:  id.mountSeq,
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = unmountFn(ctx, pluginID, id.instanceGen, body) // 挂载竞态收尾清理失败可安全忽略
	}()
}

// DispatchPublishEvent 将插件后端发出的 ui.publish 事件经代际与挂载序号校验后推送至匹配的活跃 TSX 表面。
// 本方法可安全在非 UI 后台协程调用（通过只读不可变快照查找活跃记录，零互斥锁）。
func (c *Controller) DispatchPublishEvent(pluginID, instanceGen string, body pluginapi.UIPublishBody) bool {
	if c == nil {
		return false
	}
	sid := strings.TrimSpace(body.SurfaceID)
	eventName := strings.TrimSpace(body.Event)
	if sid == "" || eventName == "" {
		return false
	}
	snap := c.liveSurfaces.Load()
	if snap == nil {
		return false
	}
	rec, ok := (*snap)[sid]
	if !ok || rec == nil || rec.closed.Load() || rec.app == nil {
		return false
	}
	if pid := strings.TrimSpace(pluginID); pid != "" && rec.spec.PluginID != pid {
		return false
	}
	id := rec.identity.Load()
	if id == nil {
		return false
	}
	if gen := strings.TrimSpace(instanceGen); gen != "" && id.instanceGen != "" && id.instanceGen != gen {
		return false
	}
	if body.MountSeq != 0 && id.mountSeq != 0 && body.MountSeq != id.mountSeq {
		return false
	}
	var payload any = map[string]any{}
	if trimmed := bytes.TrimSpace(body.Payload); len(trimmed) > 0 {
		var decoded any
		if err := json.Unmarshal(trimmed, &decoded); err == nil {
			payload = decoded
		} else {
			payload = string(trimmed)
		}
	}
	rec.app.Emit(eventName, payload)
	return true
}

// ResetInstance 在插件子进程退出或空闲回收后原子清空对应实例代际的挂载缓存，确保后续 PlumeHost.rpc 自动重新挂载新子进程。
// 本方法可安全在后台运行时回调协程调用，零互斥锁。
func (c *Controller) ResetInstance(pluginID string, stoppedGen uint64) {
	if c == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return
	}
	snap := c.liveSurfaces.Load()
	if snap == nil {
		return
	}
	stoppedStr := ""
	if stoppedGen > 0 {
		stoppedStr = strconv.FormatUint(stoppedGen, 10)
	}
	for _, rec := range *snap {
		if rec == nil || rec.spec.PluginID != pid {
			continue
		}
		cur := rec.identity.Load()
		if cur == nil {
			continue
		}
		if stoppedStr != "" && cur.instanceGen != "" && cur.instanceGen != stoppedStr {
			continue
		}
		rec.identity.CompareAndSwap(cur, nil)
	}
}

// ModalStyle 返回指定活跃 TSX 模态窗已声明的尺寸上限与暗幕样式偏好。
func (c *Controller) ModalStyle(surfaceID string) (ModalStyle, bool) {
	if c == nil {
		return ModalStyle{}, false
	}
	snap := c.liveSurfaces.Load()
	if snap == nil {
		return ModalStyle{}, false
	}
	rec, ok := (*snap)[strings.TrimSpace(surfaceID)]
	if !ok || rec == nil || rec.closed.Load() {
		return ModalStyle{}, false
	}
	st := rec.modalStyle.Load()
	if st == nil {
		return ModalStyle{}, false
	}
	return *st, true
}

// IsSurfaceOpen 报告指定插件、代际与表面 ID 当前是否对应一个未关闭的活跃 TSX 表面（供异步图片导入回流核验）。
func (c *Controller) IsSurfaceOpen(pluginID, generation, surfaceID string) bool {
	if c == nil {
		return false
	}
	snap := c.liveSurfaces.Load()
	if snap == nil {
		return false
	}
	rec, ok := (*snap)[strings.TrimSpace(surfaceID)]
	if !ok || rec == nil || rec.closed.Load() {
		return false
	}
	if pid := strings.TrimSpace(pluginID); pid != "" && rec.spec.PluginID != pid {
		return false
	}
	if gen := strings.TrimSpace(generation); gen != "" && rec.spec.Generation != "" && rec.spec.Generation != gen {
		return false
	}
	return true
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
