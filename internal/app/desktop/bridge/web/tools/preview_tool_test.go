// preview_tool_test.go 验证原生 preview 工具的离屏预检零错误发布门禁、截图回传、
// 按回合一次消费的 <preview-state-changes> 上下文注入、面板移入与热开关控制。
package tools

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"plume/internal/core/agent"
)

func TestPreviewCheckGateRejectsErrorsAndPublishesCleanSnapshot(t *testing.T) {
	h := newTestHarness(t)
	tc := h.toolCtx("s-prev", agent.PermissionAuto, false, nil)
	prevTool := h.tool(t, ToolPreview)

	// 1. check=true 检出运行时异常与控制台报错：返回 IsError=true、附带截图且禁止凭 ID 发布。
	h.drv.SetPreviewMeasureJSON(`{"width":640,"height":480,"exceptions":["ReferenceError: foo is not defined"],"consoleErrors":["failed to render"]}`)
	failOut := prevTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{
		"title": "Broken Chart",
		"html":  "<div id='app'>broken</div>",
		"check": true,
	}))
	if !failOut.IsError || len(failOut.Images) != 1 {
		t.Fatalf("failed check should return IsError=true with screenshot image: isErr=%v imgs=%d content=%s",
			failOut.IsError, len(failOut.Images), failOut.Content)
	}
	var failDetails CardDetails
	if err := json.Unmarshal(failOut.Details, &failDetails); err != nil {
		t.Fatalf("decode failed check details: %v", err)
	}
	if failDetails.SnapshotID == "" || failDetails.CheckedOK || failDetails.Published || len(failDetails.Exceptions) != 1 {
		t.Fatalf("unexpected failed check CardDetails: %+v", failDetails)
	}

	// 试图凭未通过预检的 ID 直接发布必须被拦截。
	blockedPub := prevTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{
		"id": failDetails.SnapshotID,
	}))
	if !blockedPub.IsError {
		t.Fatalf("publishing snapshot with failed check should be blocked, got %s", blockedPub.Content)
	}

	// 2. 修复后重跑 check=true：零错误通过，返回多模态截图与 CheckedOK=true。
	h.drv.SetPreviewMeasureJSON(`{"width":720,"height":460,"exceptions":[],"consoleErrors":[]}`)
	okCheck := prevTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{
		"id":    failDetails.SnapshotID,
		"title": "Fixed Chart",
		"html":  "<div id='app'>fixed</div>",
		"check": true,
	}))
	if okCheck.IsError || len(okCheck.Images) != 1 {
		t.Fatalf("clean check failed: isErr=%v imgs=%d content=%s", okCheck.IsError, len(okCheck.Images), okCheck.Content)
	}
	var okCheckDetails CardDetails
	if err := json.Unmarshal(okCheck.Details, &okCheckDetails); err != nil {
		t.Fatalf("decode ok check details: %v", err)
	}
	if !okCheckDetails.CheckedOK || okCheckDetails.Published || okCheckDetails.Height != 460 {
		t.Fatalf("unexpected ok check CardDetails: %+v", okCheckDetails)
	}

	// 3. 凭同一 ID 零错误发布。
	pubOut := prevTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{
		"id": failDetails.SnapshotID,
	}))
	if pubOut.IsError {
		t.Fatalf("publish by clean id failed: %s", pubOut.Content)
	}
	var pubDetails CardDetails
	if err := json.Unmarshal(pubOut.Details, &pubDetails); err != nil {
		t.Fatalf("decode publish details: %v", err)
	}
	if !pubDetails.Published || !pubDetails.CheckedOK || pubDetails.SnapshotID != failDetails.SnapshotID {
		t.Fatalf("unexpected publish CardDetails: %+v", pubDetails)
	}
}

func TestPreviewContextDrainOncePerTurnAndPanelActions(t *testing.T) {
	var openedPanel atomic.Int32
	h := newTestHarness(t, func(opts *Options) {
		opts.OnOpenPreviewPanel = func(_, _ string) { openedPanel.Add(1) }
	})
	tc := h.toolCtx("s-prev-ctx", agent.PermissionAuto, false, nil)
	prevTool := h.tool(t, ToolPreview)

	// 创建并直接发布简单预览快照。
	pubOut := prevTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{
		"title": "Calculator",
		"html":  "<div>calc</div>",
	}))
	if pubOut.IsError {
		t.Fatalf("create preview failed: %s", pubOut.Content)
	}
	var details CardDetails
	if err := json.Unmarshal(pubOut.Details, &details); err != nil {
		t.Fatalf("decode details: %v", err)
	}

	// 模拟页面交互修改 plume.state -> 按 (sessionID, turnID) 每回合仅消费一次。
	if _, err := h.svc.PreviewStore().UpdateState(details.SnapshotID, json.RawMessage(`{"rate":4.5}`), true); err != nil {
		t.Fatalf("UpdateState failed: %v", err)
	}
	ctxBlock := h.tk.DrainPreviewContextForTurn("s-prev-ctx", "turn-1")
	if !strings.Contains(ctxBlock, "<preview-state-changes>") || !strings.Contains(ctxBlock, `"rate":4.5`) {
		t.Fatalf("unexpected preview context block: %q", ctxBlock)
	}
	// 同回合二次调用必须返回空串。
	if _, err := h.svc.PreviewStore().UpdateState(details.SnapshotID, json.RawMessage(`{"rate":5.0}`), true); err != nil {
		t.Fatalf("second UpdateState failed: %v", err)
	}
	if dup := h.tk.DrainPreviewContextForTurn("s-prev-ctx", "turn-1"); dup != "" {
		t.Fatalf("same turn must not drain twice, got %q", dup)
	}
	// 下一回合正常消费新状态。
	nextBlock := h.tk.DrainPreviewContextForTurn("s-prev-ctx", "turn-2")
	if !strings.Contains(nextBlock, `"rate":5.0`) {
		t.Fatalf("next turn should drain updated state, got %q", nextBlock)
	}

	// 移入面板与抓取整页 PNG。
	if err := h.tk.MovePreviewToPanel(context.Background(), "s-prev-ctx", "web-preview:1", details.SnapshotID); err != nil {
		t.Fatalf("MovePreviewToPanel failed: %v", err)
	}
	if openedPanel.Load() != 1 || !h.svc.PreviewHost().IsMovedToPanel(details.SnapshotID) {
		t.Fatalf("MovePreviewToPanel did not mark moved or notify panel")
	}
	pngBytes, err := h.tk.CapturePreviewPNG(context.Background(), details.SnapshotID)
	if err != nil || len(pngBytes) == 0 {
		t.Fatalf("CapturePreviewPNG failed: err=%v len=%d", err, len(pngBytes))
	}

	// 热关闭预览模块后工具与上下文消费均停用。
	h.tk.SetPreviewEnabled(false)
	if out := prevTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"html": "<div>x</div>"})); !out.IsError {
		t.Fatalf("disabled preview tool should fail")
	}
	if _, err := h.svc.PreviewStore().UpdateState(details.SnapshotID, json.RawMessage(`{"rate":6.0}`), true); err != nil {
		t.Fatalf("third UpdateState failed: %v", err)
	}
	if disabledCtx := h.tk.DrainPreviewContextForTurn("s-prev-ctx", "turn-3"); disabledCtx != "" {
		t.Fatalf("disabled preview module should not drain context, got %q", disabledCtx)
	}
}
