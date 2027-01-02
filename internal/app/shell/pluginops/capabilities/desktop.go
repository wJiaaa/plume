// desktop.go 实现叠加在纯后端 Backend 之上的桌面 UI 能力宿主 Desktop，
// 通过结构体嵌入直接复用 Backend 全部纯后端方法，仅覆盖需要受控 UI 调度的会话、模型、变更与计划操作。
package capabilities

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/llm/images"
	"plume/internal/infra/redact"
	"plume/internal/plugin/runtime/capext"
	"plume/internal/plugin/runtime/capext/media"
)

// UIDispatchErr 在受控 UI 调度器不可用或调用上下文已取消时返回统一错误。
// 若 ctx 已经取消或超时，优先返回 ctx.Err() 以便上层区分取消与调度不可用。
func UIDispatchErr(ctx context.Context) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.New("ui dispatch unavailable")
}

// DesktopDeps 汇集 Desktop 在纯后端能力之上所需的桌面应用状态与窄业务域回调（零垂直业务域直接导入）。
type DesktopDeps struct {
	App                  *state.App
	SessionManage        *SessionManageHost
	EffectivePermission  func(sessionID string) (mode agent.PermissionMode, tightened bool, warnings []string)
	ActiveTurnID         func(sessionID string) string
	EnsureSessionLoaded  func(ctx context.Context, sessionID string) error
	SendToSession        func(sessionID, text string, deliver commands.Delivery) (string, error)
	ApplyComposerDraft   func(sessionID, text string, appendText bool, attachPaths []string)
	StopSession          func(sessionID string)
	CompactSession       func(sessionID, instructions string)
	ReloadSessions       func()
	OpenPlanPanel        func(sessionID, reqID, title, filePath, markdown string)
	FormatModels         func([]pane.ComposerModel) []map[string]any
	ListImageModels      func() []pane.ComposerModel
	GetDefaultImageModel func() string
	ResolveTurnModel     func(want string) (agent.Model, string)
	RunTextCompletion    func(
		ctx context.Context,
		model agent.Model,
		system string,
		msgs []llm.Message,
		maxTokens int,
		responseFormat *llm.ResponseFormat,
	) (text string, inTok, outTok int, err error)
	ResolveImageEndpoint func(want string) (baseURL, apiKey, modelID string, tokenSource func(context.Context) (string, error))
	GetDefaultModel      func() string
	SetDefaultModel      func(fullID string) error
	ExternalWeb          ExternalWebOps
	IsSessionReadOnly    func(sessionID string) bool
	WriteClipboardPNG    func(pngBytes []byte) error
}

// Desktop 在纯后端 *Backend 之上叠加需经 Runtime.CallUI 切回主线程的桌面会话、模型与计划面板能力。
// 嵌入 *Backend 使所有纯后端方法（Jobs/Wakeups/Scratch/Wait/Report/List/Include）零转发直达。
type Desktop struct {
	*Backend
	app  *state.App
	deps DesktopDeps
}

var (
	_ capext.SessionOps           = (*Desktop)(nil)
	_ capext.PeerOps              = (*Desktop)(nil)
	_ capext.ModelOps             = (*Desktop)(nil)
	_ capext.DefaultModelOps      = (*Desktop)(nil)
	_ capext.ImageModelCatalogOps = (*Desktop)(nil)
	_ capext.ChangesOps           = (*Desktop)(nil)
)

// NewDesktop 基于既有 *Backend 构造桌面能力宿主。若 backend 为 nil，将自动基于 deps.App 构造最小纯后端实例以防空指针解引用。
func NewDesktop(backend *Backend, deps DesktopDeps) *Desktop {
	if backend == nil {
		var rt *state.Runtime
		dataDir := ""
		if deps.App != nil {
			rt = deps.App.RT
			dataDir = ResolveAppDataDir(deps.App)
		}
		backend = NewBackend(BackendDeps{RT: rt, DataDir: dataDir})
	}
	return &Desktop{
		Backend: backend,
		app:     deps.App,
		deps:    deps,
	}
}

func (d *Desktop) ui(ctx context.Context, fn func() error) (err error) {
	if d == nil || d.Backend == nil || d.rt == nil || d.app == nil {
		return ErrUIControllerUnavailable
	}
	if !d.rt.CallUI(ctx, func() { err = fn() }) {
		return UIDispatchErr(ctx)
	}
	return err
}

func (d *Desktop) runUI(ctx context.Context, fn func()) error {
	return d.ui(ctx, func() error {
		fn()
		return nil
	})
}

// Revert 在主线程采集除当前会话外正在运行的全部工作目录后，委托纯后端执行带运行锁保护的文件撤销。
func (d *Desktop) Revert(ctx context.Context, sid, path string) error {
	var running []string
	if err := d.runUI(ctx, func() { running = turnhost.RunningCWDs(d.app, sid) }); err != nil {
		return err
	}
	return d.Backend.revertWithRunningCWDs(ctx, sid, path, running)
}

// OnLetterSent 在同伴来信成功发出后经受控调度器通知主线程刷新关联会话的消息与横幅信号。
func (d *Desktop) OnLetterSent(letter delivery.PeerLetter, _ delivery.LetterReceipt) {
	if d == nil || d.Backend == nil || d.rt == nil || d.app == nil {
		return
	}
	app := d.app
	fromSID := strings.TrimSpace(letter.FromSessionID)
	toSID := strings.TrimSpace(letter.ToSessionID)
	d.rt.Dispatch(func() {
		if sig := app.SessionSignal(fromSID); sig != nil {
			sig.BumpMessages()
		}
		if toSID != "" && toSID != fromSID {
			if sig := app.SessionSignal(toSID); sig != nil {
				sig.BumpMessages()
			}
		}
		app.BumpChatBanner()
	})
}

// LiveStatuses 在主线程汇总目标会话的运行态、工作树分支与待审批状态；主线程不可达时回落纯后端运行态查询。
func (d *Desktop) LiveStatuses(ctx context.Context, sessionIDs []string) map[string]capext.PeerLiveInfo {
	if len(sessionIDs) == 0 {
		return map[string]capext.PeerLiveInfo{}
	}
	if d == nil || d.Backend == nil {
		return map[string]capext.PeerLiveInfo{}
	}
	if d.rt == nil || d.app == nil {
		return d.Backend.LiveStatuses(ctx, sessionIDs)
	}
	out := make(map[string]capext.PeerLiveInfo, len(sessionIDs))
	wantIDs := make(map[string]struct{}, len(sessionIDs))
	for _, sid := range sessionIDs {
		wantIDs[sid] = struct{}{}
	}
	if err := d.runUI(ctx, func() {
		for _, sid := range sessionIDs {
			v := d.app.Views[sid]
			var effMode agent.PermissionMode
			if d.deps.EffectivePermission != nil {
				effMode, _, _ = d.deps.EffectivePermission(sid)
			} else {
				effMode = sessionops.ResolveSessionPermission(d.app, sid).Mode
			}
			sessPolicy := ""
			if sum, ok := d.app.FindSession(sid); ok {
				sessPolicy = sum.PeerInbound
			}
			effPolicy := delivery.NormalizeInboundPolicy(sessPolicy)
			running := v != nil && (v.Cancel != nil || v.Loading)
			activeTurnID := ""
			if running && d.deps.ActiveTurnID != nil {
				activeTurnID = strings.TrimSpace(d.deps.ActiveTurnID(sid))
			}
			info := capext.PeerLiveInfo{
				Running:       running,
				ActiveTurnID:  activeTurnID,
				Permission:    string(effMode),
				InboundPolicy: effPolicy,
			}
			cwd := strings.TrimSpace(d.app.SessionCWD(sid))
			if st, ok := d.app.GitStatusFor(cwd); ok && st.IsRepo {
				info.WorktreeBranch = strings.TrimSpace(st.Branch)
			}
			out[sid] = info
		}
		approvals := d.app.AgentRuntime.Approvals()
		approvalSIDs := make(map[string]bool, len(approvals))
		for _, pa := range approvals {
			if pa == nil {
				continue
			}
			sid := strings.TrimSpace(pa.Req.SessionID)
			// 另开会话的询问不占回合：会话正在跑就不算在等人，停下来以后才算。
			if sid == "" || (!pa.BlocksTurn() && out[sid].Running) {
				continue
			}
			approvalSIDs[sid] = true
			if _, wanted := wantIDs[sid]; wanted {
				info := out[sid]
				info.WaitingApproval = true
				info.WaitingReason = cmp.Or(
					info.WaitingReason,
					strings.TrimSpace(pa.Req.Title),
					strings.TrimSpace(pa.Req.Summary),
					strings.TrimSpace(pa.Req.ToolName),
				)
				out[sid] = info
			}
		}
		for _, item := range d.app.Sessions {
			parent := strings.TrimSpace(item.ParentSessionID)
			if parent == "" {
				continue
			}
			if _, wanted := wantIDs[parent]; !wanted {
				continue
			}
			cv := d.app.Views[item.ID]
			if cv != nil && (cv.Cancel != nil || cv.Loading) {
				info := out[parent]
				info.SubsessionsBusy = true
				out[parent] = info
			}
			if approvalSIDs[item.ID] {
				info := out[parent]
				info.WaitingApproval = true
				out[parent] = info
			}
		}
	}); err != nil {
		return d.Backend.LiveStatuses(ctx, sessionIDs)
	}
	return out
}

// SteerSession 在主线程以插话（steer）模式向目标会话投递消息。
func (d *Desktop) SteerSession(ctx context.Context, sid, text string) error {
	if d != nil && d.deps.EnsureSessionLoaded != nil && strings.TrimSpace(sid) != "" {
		if err := d.deps.EnsureSessionLoaded(ctx, sid); err != nil {
			return err
		}
	}
	return d.ui(ctx, func() error {
		if d.deps.SendToSession == nil {
			return ErrUIControllerUnavailable
		}
		_, err := d.deps.SendToSession(sid, text, commands.DeliverySteer)
		return err
	})
}

// DraftSession 在主线程更新目标会话输入框草稿（不切换窗口焦点）。
func (d *Desktop) DraftSession(ctx context.Context, sid, text string) error {
	return d.ui(ctx, func() error {
		if d.deps.ApplyComposerDraft == nil {
			return ErrUIControllerUnavailable
		}
		d.deps.ApplyComposerDraft(sid, text, false, nil)
		return nil
	})
}

// SendSession 在主线程以跟进（follow-up）模式向目标会话投递消息并返回轮次标识（拒收已归档会话）。
func (d *Desktop) SendSession(ctx context.Context, sid, text string) (turnID string, err error) {
	cleanSID := strings.TrimSpace(sid)
	if cleanSID != "" && d != nil && d.store != nil {
		sum, getErr := d.store.Get(ctx, cleanSID)
		if getErr != nil {
			return "", getErr
		}
		if sum.Archived {
			return "", fmt.Errorf("session %q is archived: %w", cleanSID, os.ErrPermission)
		}
	}
	if d != nil && d.deps.EnsureSessionLoaded != nil && cleanSID != "" {
		if err := d.deps.EnsureSessionLoaded(ctx, cleanSID); err != nil {
			return "", err
		}
	}
	err = d.ui(ctx, func() error {
		if d.deps.SendToSession == nil {
			return ErrUIControllerUnavailable
		}
		turnID, err = d.deps.SendToSession(cleanSID, text, commands.DeliveryFollowUp)
		return err
	})
	return turnID, err
}

// StopSession 在主线程中止目标会话正在运行的轮次。
func (d *Desktop) StopSession(ctx context.Context, sid string) error {
	return d.ui(ctx, func() error {
		if d.deps.StopSession == nil {
			return ErrUIControllerUnavailable
		}
		d.deps.StopSession(sid)
		return nil
	})
}

// CompactSession 在主线程为目标会话触发一次上下文压缩任务。
func (d *Desktop) CompactSession(ctx context.Context, sid, inst string) (any, error) {
	err := d.ui(ctx, func() error {
		if d.deps.CompactSession == nil {
			return ErrUIControllerUnavailable
		}
		d.deps.CompactSession(sid, inst)
		return nil
	})
	return map[string]any{"scheduled": err == nil, "sessionId": sid}, err
}

// GlobalPermission 在主线程读取当前用户配置的规范化全局权限档位（"ask" / "auto" / "bypass"）。
func (d *Desktop) GlobalPermission(ctx context.Context) (mode string, err error) {
	err = d.runUI(ctx, func() {
		mode = string(d.app.Prefs.ResolvedPermissionMode())
	})
	return mode, err
}

// ListProjects 在主线程复制并返回当前已登记的工作区项目列表快照。
func (d *Desktop) ListProjects(ctx context.Context) (out any, err error) {
	err = d.runUI(ctx, func() { out = slices.Clone(d.app.Projects()) })
	return out, err
}

// ActiveSession 在主线程读取当前激活会话、项目、工作目录与活跃模型引擎上下文（sessions.read/active）。
func (d *Desktop) ActiveSession(ctx context.Context) (out pluginapi.ActiveSessionContext, err error) {
	err = d.runUI(ctx, func() {
		sid := strings.TrimSpace(d.app.ActiveSessionID())
		out.SessionID = sid
		if proj := d.app.ProjectForSession(sid); proj != nil {
			out.ProjectID, out.CWD = proj.ID, proj.Path
		} else if sid != "" {
			out.CWD = strings.TrimSpace(d.app.SessionCWD(sid))
		}
		if active, ok := d.app.ActiveModel(); ok {
			out.Model = active.Id
			out.HarnessID = active.EngineMeta().HarnessID()
		}
	})
	return out, err
}

// LaunchSession 在会话库创建新会话记录并通知主线程重载列表；若附带初始提示词则经 StartSession 启动首轮。
func (d *Desktop) LaunchSession(ctx context.Context, params json.RawMessage) (any, error) {
	if d == nil || d.Backend == nil {
		return nil, ErrUIControllerUnavailable
	}
	sum, prompt, err := d.Backend.createSessionRecord(ctx, params)
	if err != nil {
		return nil, err
	}
	if d.rt != nil && d.deps.ReloadSessions != nil {
		d.rt.Dispatch(d.deps.ReloadSessions)
	}
	if prompt != "" {
		_, err = d.StartSession(ctx, sum.ID, prompt)
	}
	return sum, err
}

// StartSession 先核验目标会话存在于存储中，再经 SendSession 启动对话轮次。
func (d *Desktop) StartSession(ctx context.Context, sid, prompt string) (any, error) {
	if d == nil || d.Backend == nil {
		return nil, ErrUIControllerUnavailable
	}
	if d.store != nil {
		if _, err := d.store.Get(ctx, sid); err != nil {
			return nil, err
		}
	}
	turnID, err := d.SendSession(ctx, sid, prompt)
	return map[string]any{"started": err == nil, "sessionId": sid, "turnId": turnID}, err
}

// ListModels 在主线程读取并格式化当前可用的桌面模型目录（含外部引擎元数据）；未注入格式化器时回退纯后端供应商列表。
func (d *Desktop) ListModels(ctx context.Context) (out any, err error) {
	if d == nil || d.deps.FormatModels == nil {
		return d.Backend.ListModels(ctx)
	}
	err = d.runUI(ctx, func() { out = d.deps.FormatModels(d.app.Models()) })
	return out, err
}

// ListImageModels 在主线程读取并格式化当前可用的只读生图模型目录；未注入时回退纯后端供应商列表。
func (d *Desktop) ListImageModels(ctx context.Context) (out any, err error) {
	if d == nil || d.deps.ListImageModels == nil || d.deps.FormatModels == nil {
		return d.Backend.ListImageModels(ctx)
	}
	err = d.runUI(ctx, func() { out = d.deps.FormatModels(d.deps.ListImageModels()) })
	return out, err
}

// DefaultImageModel 在主线程读取当前生效的默认生图模型 ID（项目覆写 > 全局默认 > 首个已启用生图模型）；未注入时回退纯后端解析。
func (d *Desktop) DefaultImageModel(ctx context.Context) (string, error) {
	if d == nil || d.deps.GetDefaultImageModel == nil {
		return d.Backend.DefaultImageModel(ctx)
	}
	var cur string
	err := d.runUI(ctx, func() { cur = strings.TrimSpace(d.deps.GetDefaultImageModel()) })
	return cur, err
}

// PendingApproval 在主线程收集指定会话（或全部会话）当前挂起的审批与人工请求只读摘要。
func (d *Desktop) PendingApproval(ctx context.Context, sid string) (any, error) {
	out := make([]map[string]any, 0)
	err := d.runUI(ctx, func() {
		mgr := d.deps.SessionManage
		if mgr == nil {
			mgr = NewSessionManageHost(SessionManageDeps{App: d.app})
		}
		for _, pa := range d.app.AgentRuntime.Approvals() {
			if pa == nil || pa.Answering || (sid != "" && pa.Req.SessionID != sid) {
				continue
			}
			out = append(out, approvalSummary(pa, mgr.IsProtectedPluginApproval(pa)))
		}
	})
	return out, err
}

func approvalSummary(pa *state.PendingApproval, protected bool) map[string]any {
	req := pa.Req
	out := map[string]any{
		"id": req.ID, "callId": req.CallID, "sessionId": req.SessionID,
		"kind": string(pa.Kind), "toolName": req.ToolName,
		"expiresAt":    pa.ExpiresAt.UTC().Format(time.RFC3339),
		"mustAskHuman": req.MustAskHuman, "isEscalation": req.IsEscalation,
		"allowAlways": req.AllowAlways, "protected": protected,
	}
	preview := func(text string) string {
		if text == "" {
			return ""
		}
		if protected {
			return redact.Placeholder
		}
		// 先脱敏再按 UTF-8 截断，避免截断密钥前缀导致匹配失效。
		clipped, _ := redact.ClipUTF8Bytes(redact.Text(text), 384)
		return clipped
	}
	out["title"] = preview(req.Title)
	out["summary"] = preview(req.Summary)
	if len(req.ToolInput) > 0 {
		// 工具的任意参数值都可能含凭据，预览仅列出已知字段名。
		var fields map[string]json.RawMessage
		names := []string{}
		if !protected && json.Unmarshal(req.ToolInput, &fields) == nil {
			for _, name := range []string{"command", "path", "file_path", "url", "query", "content", "args", "cwd"} {
				if _, ok := fields[name]; ok {
					names = append(names, name)
				}
			}
		}
		out["toolInputPreview"] = cmp.Or(strings.Join(names, ", "), redact.Placeholder)
	}
	if pa.AskPayload != nil && len(pa.AskPayload.Questions) > 0 {
		out["questionPreview"] = preview(pa.AskPayload.Questions[0].Question)
	}
	if pp := pa.PlanPayload; pp != nil {
		out["planPreview"] = preview(cmp.Or(pp.Plan, pp.Goal, pp.Title))
	}
	return out
}

// Complete 在主线程解析可用的直连 API 文本模型，并在后台协程执行无重试纯文本补全。
func (d *Desktop) Complete(ctx context.Context, req capext.ModelCompleteRequest) (capext.ModelCompleteResponse, error) {
	if d == nil || d.deps.ResolveTurnModel == nil || d.deps.RunTextCompletion == nil {
		return capext.ModelCompleteResponse{}, ErrNoModelConfigured
	}
	var (
		model   agent.Model
		modelID string
	)
	if err := d.runUI(ctx, func() {
		model, modelID = d.deps.ResolveTurnModel(req.Model)
	}); err != nil || model == nil {
		return capext.ModelCompleteResponse{}, cmp.Or(err, ErrNoModelConfigured)
	}
	var rf *llm.ResponseFormat
	if req.ResponseFormat != nil {
		rf = &llm.ResponseFormat{
			Type:   strings.TrimSpace(req.ResponseFormat.Type),
			Name:   strings.TrimSpace(req.ResponseFormat.Name),
			Schema: req.ResponseFormat.Schema,
			Strict: req.ResponseFormat.Strict,
		}
	}
	text, inTok, outTok, err := d.deps.RunTextCompletion(ctx, model, req.System, req.Messages, req.MaxTokens, rf)
	return capext.ModelCompleteResponse{
		Text:         text,
		Model:        modelID,
		InputTokens:  inTok,
		OutputTokens: outTok,
	}, err
}

// GenerateImage 在主线程解析生效的图像生成端点与 HTTP 客户端，并在后台执行受控参考图校验与落盘生成。
func (d *Desktop) GenerateImage(ctx context.Context, req media.ModelImageRequest) (media.ModelImageResponse, error) {
	if d == nil || d.deps.ResolveImageEndpoint == nil {
		return media.ModelImageResponse{}, ErrNoImageModelConfigured
	}
	var (
		client                   *images.Client
		baseURL, apiKey, modelID string
		tokenSource              func(context.Context) (string, error)
	)
	if err := d.runUI(ctx, func() {
		baseURL, apiKey, modelID, tokenSource = d.deps.ResolveImageEndpoint(req.Model)
		if baseURL != "" && modelID != "" {
			client = images.NewClient(d.app.ProviderHTTPClient)
		}
	}); err != nil || client == nil {
		return media.ModelImageResponse{}, cmp.Or(err, ErrNoImageModelConfigured)
	}
	req.TokenSource = tokenSource
	mediaStore := sessionops.PluginMediaStore{DataDir: d.dataDir, Store: d.store}
	return media.ExecuteImageGeneration(ctx, req, client, baseURL, apiKey, modelID, sessionops.ImageGenMediaSessionID, mediaStore)
}

func (d *Desktop) queryOrOpenPlan(ctx context.Context, _, sid string, open bool) (json.RawMessage, error) {
	var plan *workflow.UnifiedPlan
	if err := d.runUI(ctx, func() {
		if strings.TrimSpace(sid) == "" {
			sid = d.app.ActiveSessionID()
		}
		if d.app.AgentRuntime.Workflow.Plans != nil {
			plan = d.app.AgentRuntime.Workflow.Plans.ActivePlan(sid)
		}
	}); err != nil {
		return nil, err
	}
	if plan == nil && d.store != nil && sid != "" {
		messages, err := d.store.Messages(ctx, sid)
		if err != nil {
			return nil, err
		}
		plan = workflow.LatestUnifiedPlan(messages)
	}
	if open && plan != nil {
		if d.deps.OpenPlanPanel == nil {
			return nil, ErrUIPlanPanelUnavailable
		}
		if err := d.runUI(ctx, func() {
			d.deps.OpenPlanPanel(sid, "", plan.Title, plan.PlanFile, plan.RenderMarkdown())
		}); err != nil {
			return nil, err
		}
	}
	return json.Marshal(map[string]any{
		"sessionId": sid,
		"plan":      plan,
		"opened":    open && plan != nil,
	})
}

// GetDefaultModel 在主线程读取当前全局默认模型引用（provider/model）。
func (d *Desktop) GetDefaultModel(ctx context.Context) (string, error) {
	var cur string
	err := d.ui(ctx, func() error {
		if d.deps.GetDefaultModel == nil {
			return ErrUIControllerUnavailable
		}
		cur = strings.TrimSpace(d.deps.GetDefaultModel())
		return nil
	})
	return cur, err
}

// SetDefaultModel 在主线程校验并切换当前全局默认模型引用。
func (d *Desktop) SetDefaultModel(ctx context.Context, modelID string) error {
	return d.ui(ctx, func() error {
		if d.deps.SetDefaultModel == nil {
			return ErrUIControllerUnavailable
		}
		return d.deps.SetDefaultModel(strings.TrimSpace(modelID))
	})
}
