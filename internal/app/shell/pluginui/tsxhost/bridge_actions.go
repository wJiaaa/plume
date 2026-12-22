// bridge_actions.go 实现 PlumeHost 面向外部 TSX 插件的上下文查询、初始状态读取、受控外链、
// 请求卡裁决、模态窗尺寸/关闭与受控图片选择桥接，以及参数规范化辅助函数。
package tsxhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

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
	if b.host == nil || b.host.OpenURL == nil {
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
	return b.host.OpenURL(ctx, b.rec.spec.PluginID, instGen, b.rec.spec.SurfaceID, mountSeq, cleanURL, b.rec.currentSessionID(), true)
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
	if b.host == nil || b.host.ResolveRequest == nil {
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
	resRaw, err := b.host.ResolveRequest(ctx, b.rec.spec.PluginID, instGen, b.rec.spec.SurfaceID, mountSeq, boundReqID, reqID, dec, payload)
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
	if !b.rec.consumeTrustedInput() {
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
