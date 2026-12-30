// preview_tool_test.go 验证原生 preview 工具的离屏预检零错误发布门禁、截图回传、
// 按回合一次消费的 <preview-state-changes> 上下文注入、面板移入与热开关控制。
package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"plume/internal/app/state/kit/webpage"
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
	var failDetails webpage.CardDetails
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
	var okCheckDetails webpage.CardDetails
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
	var pubDetails webpage.CardDetails
	if err := json.Unmarshal(pubOut.Details, &pubDetails); err != nil {
		t.Fatalf("decode publish details: %v", err)
	}
	if !pubDetails.Published || !pubDetails.CheckedOK || pubDetails.SnapshotID != failDetails.SnapshotID {
		t.Fatalf("unexpected publish CardDetails: %+v", pubDetails)
	}
}

// 直接展示的网页同样先检查：有毛病就退回问题和截图、不展示；没问题才展示，并留下供复制用的画面。
func TestPreviewPublishesDirectlyOnlyWhenThePageIsSound(t *testing.T) {
	h := newTestHarness(t)
	tc := h.toolCtx("s-direct", agent.PermissionAuto, false, nil)
	tool := h.tool(t, ToolPreview)

	h.drv.SetPreviewMeasureJSON(`{"width":640,"height":480,"viewportWidth":600,"overlaps":["标题 / 按钮"]}`)
	bad := tool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"title": "首页", "html": "<div>宽</div>"}))
	det := webpage.ParseCardDetails(bad.Details)
	if !bad.IsError || len(bad.Images) != 1 || !strings.Contains(bad.Content, "text overlaps: 标题 / 按钮") || det.Published || !det.Check {
		t.Fatalf("坏网页应连同问题和截图退回：isErr=%v imgs=%d details=%+v content=%s", bad.IsError, len(bad.Images), det, bad.Content)
	}
	if _, shown := webpage.PublishedPage(bad.Details); shown {
		t.Fatal("没通过检查的网页不能算已展示")
	}

	h.drv.SetPreviewMeasureJSON(`{"width":640,"height":300}`)
	good := tool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"title": "首页", "html": "<div>好</div>"}))
	page, shown := webpage.PublishedPage(good.Details)
	if good.IsError || !shown || page.Title != "首页" || page.Height != 300 || page.ScreenshotRef == "" || len(good.Images) != 0 {
		t.Fatalf("没问题的网页应直接展示并留下画面：isErr=%v details=%+v content=%s", good.IsError, page, good.Content)
	}

	designs := tool.Execute(context.Background(), tc, mustJSON(t, map[string]any{
		"title": "登录页", "designs": []map[string]any{{"name": "清爽", "html": "<p>甲</p>"}, {"name": "沉稳", "html": "<p>乙</p>"}},
	}))
	if page, shown := webpage.PublishedPage(designs.Details); designs.IsError || !shown {
		t.Fatalf("设计方案应合成一个网页展示：%+v %s", page, designs.Content)
	}
}

func TestPreviewContextDrainOncePerTurnAndHotToggle(t *testing.T) {
	h := newTestHarness(t)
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
	var details webpage.CardDetails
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
