// adapter_terminal.go 实现 ExternalUIAdapter 的终端接管槽位（terminal_opener/terminal_runner）、
// v2 视图主动卸载（request_card/document_viewer）、轻槽位存在性判定与视口卡片 SurfaceID 统一计算。
package pluginui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	stateplugins "plume/internal/app/state/extensions/plugins"
)

const terminalRPCTimeout = 500 * time.Millisecond

// OpenTerminal 将「新建终端」请求依次路由给声明了 terminal_opener 槽位的已启用外部插件（ui.rpc "terminal.open"）。
// 仅当插件明确返回 handled=true 时短路接管；超时、错误或 handled=false 自动回退至下一个或内置终端面板。
func (a *ExternalUIAdapter) OpenTerminal(req stateplugins.TerminalOpenReq) (bool, error) {
	if a == nil || a.cfg.Manager == nil || !a.cfg.Manager.HasRuntime() {
		return false, nil
	}
	entries := a.slotsByKind(pluginapi.UISlotTerminalOpener, "")
	if len(entries) == 0 {
		return false, nil
	}
	args, err := marshalRaw(map[string]any{
		"sessionId": req.SessionID,
		"cwd":       req.CWD,
		"title":     req.Title,
	})
	if err != nil {
		return false, nil
	}
	return a.invokeTerminalRPC(entries, "terminal.open", req.SessionID, args)
}

// RunInTerminal 将「在终端中运行命令」请求依次路由给声明了 terminal_runner 槽位的已启用外部插件（ui.rpc "terminal.run"）。
// 仅当插件明确返回 handled=true 时短路接管；超时、错误或 handled=false 自动回退至内置 PTY 终端。
func (a *ExternalUIAdapter) RunInTerminal(req stateplugins.TerminalRunReq) (bool, error) {
	if a == nil || a.cfg.Manager == nil || !a.cfg.Manager.HasRuntime() {
		return false, nil
	}
	entries := a.slotsByKind(pluginapi.UISlotTerminalRunner, "")
	if len(entries) == 0 {
		return false, nil
	}
	args, err := marshalRaw(map[string]any{
		"sessionId": req.SessionID,
		"cwd":       req.CWD,
		"command":   req.Command,
	})
	if err != nil {
		return false, nil
	}
	return a.invokeTerminalRPC(entries, "terminal.run", req.SessionID, args)
}

func (a *ExternalUIAdapter) invokeTerminalRPC(entries []ExternalSlotEntry, method, sessionID string, args json.RawMessage) (bool, error) {
	for _, e := range entries {
		ctx, cancel := context.WithTimeout(context.Background(), terminalRPCTimeout)
		resp, rpcErr := a.cfg.Manager.InvokeUIRPCSync(ctx, e.PluginID, pluginapi.UIRPCRequest{
			SurfaceID: e.Slot.ID,
			Method:    method,
			SessionID: sessionID,
			Args:      args,
		})
		cancel()
		var res struct {
			Handled bool   `json:"handled"`
			Error   string `json:"error"`
		}
		if rpcErr == nil && len(bytes.TrimSpace(resp.Result)) > 0 && json.Unmarshal(resp.Result, &res) == nil && res.Handled {
			if msg := strings.TrimSpace(res.Error); msg != "" {
				return true, errors.New(msg)
			}
			return true, nil
		}
	}
	return false, nil
}

// CleanupRequestCard 在审批、提问或计划请求结算/取消后立即卸载关联的 request_card 视图。
func (a *ExternalUIAdapter) CleanupRequestCard(requestID string) {
	if a == nil || a.cfg.Manager == nil || strings.TrimSpace(requestID) == "" {
		return
	}
	suffix := ":" + sanitizeSurfaceSegment(requestID)
	a.cfg.Manager.UnmountMatching(func(d SurfaceDescriptor) bool {
		return d.Slot == uischema.SlotRequestCard && strings.HasSuffix(d.SurfaceID, suffix)
	}, "request_settled")
}

// CleanupDocumentViewer 在关闭预览页签、切换源码或切走文件时立即卸载关联的 document_viewer 视图。
func (a *ExternalUIAdapter) CleanupDocumentViewer(viewerID string) {
	if a == nil || a.cfg.Manager == nil || strings.TrimSpace(viewerID) == "" {
		return
	}
	suffix := ":" + sanitizeSurfaceSegment(viewerID)
	a.cfg.Manager.UnmountMatching(func(d SurfaceDescriptor) bool {
		return d.Slot == uischema.SlotDocumentViewer && strings.HasSuffix(d.SurfaceID, suffix)
	}, "viewer_closed")
}

// HasComposerHint 报告当前是否存在已投影的 composer_hint 原生轻槽位快照。
func (a *ExternalUIAdapter) HasComposerHint(_ string) bool {
	return a != nil && a.cfg.Surfaces != nil && a.cfg.Surfaces.HasSlot(uischema.SlotComposerHint)
}

// HasTurnFooter 报告当前是否存在已投影的 turn_footer 原生轻槽位快照。
func (a *ExternalUIAdapter) HasTurnFooter(_ string) bool {
	return a != nil && a.cfg.Surfaces != nil && a.cfg.Surfaces.HasSlot(uischema.SlotTurnFooter)
}

// CollectVisibleCardSurfaceIDs 按与 BuildToolCard/BuildDeliveryRow/BuildConversationCard/BuildCodeBlock 严格一致的规则
// 生成当前帧可见的卡片视图 SurfaceID 集合，作为对话流视口离屏回收的单一事实源。
func CollectVisibleCardSurfaceIDs(
	pluginID string,
	slots []pluginapi.UISlotDecl,
	sessionID string,
	callIDs map[string]struct{},
	deliverySeqs map[int]struct{},
	conversationCardIDs map[string]struct{},
	codeBlockIDs map[string]struct{},
	dst map[string]struct{},
) {
	for _, slot := range slots {
		prefix := externalSlotKey(pluginID, slot.ID)
		switch uischema.SlotKind(slot.Kind) {
		case uischema.SlotToolCard:
			for cid := range callIDs {
				dst[fmt.Sprintf("%s:%s", prefix, cid)] = struct{}{}
			}
		case uischema.SlotAgentDelivery:
			if sessionID != "" {
				for seq := range deliverySeqs {
					dst[fmt.Sprintf("%s:%s:%d", prefix, sessionID, seq)] = struct{}{}
				}
			}
		case uischema.SlotConversationCard:
			for cardID := range conversationCardIDs {
				dst[fmt.Sprintf("%s:%s", prefix, sanitizeSurfaceSegment(firstNonEmptyStr(cardID, "card")))] = struct{}{}
			}
		case uischema.SlotCodeBlock:
			for blockID := range codeBlockIDs {
				dst[fmt.Sprintf("%s:%s", prefix, sanitizeSurfaceSegment(firstNonEmptyStr(blockID, "code")))] = struct{}{}
			}
		}
	}
}
