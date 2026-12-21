// app.go 提供声明式 UI 自动生命周期管理器 App、渲染期动作闭包绑定上下文 RenderCtx 与动作载荷解码辅助 ActionCtx。
package uibuild

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/uischema"
)

// ActionCtx 封装单次声明式 UI 动作回调的上下文、宿主客户端、原始请求与已解码的 ActionEvent。
type ActionCtx struct {
	Ctx     context.Context
	Host    *pluginsdk.Host
	Request pluginapi.UIActionRequest
	Event   uischema.ActionEvent
}

// String 从 ActionEvent.Values 读取指定控件或载荷键的字符串值，缺失或类型不匹配时返回空串。
func (a ActionCtx) String(key string) string {
	raw, ok := a.Event.Values[key]
	if !ok {
		return ""
	}
	var out string
	if err := json.Unmarshal(raw, &out); err != nil {
		return ""
	}
	return out
}

// Bool 从 ActionEvent.Values 读取指定开关控件的布尔值，缺失或类型不匹配时返回 false。
func (a ActionCtx) Bool(key string) bool {
	raw, ok := a.Event.Values[key]
	if !ok {
		return false
	}
	var out bool
	if err := json.Unmarshal(raw, &out); err != nil {
		return false
	}
	return out
}

// Int 从 ActionEvent.Values 读取以字符串传输的正整数值（如 diff_view 行号）。
func (a ActionCtx) Int(key string) int {
	n, err := strconv.Atoi(a.String(key))
	if err != nil {
		return 0
	}
	return n
}

// SubmittedText 返回 rich_input 节点提交的输入正文（对应 uischema.RichInputFieldText）。
func (a ActionCtx) SubmittedText() string {
	return a.String(uischema.RichInputFieldText)
}

// DiffCommentPayload 表示 diff_view 行级批注动作解出的强类型评论载荷。
type DiffCommentPayload struct {
	File    string
	Side    string
	Line    int
	Comment string
}

// DiffComment 从 diff_view 行级批注事件解出文件、侧别、行号与评论正文。
func (a ActionCtx) DiffComment() DiffCommentPayload {
	return DiffCommentPayload{
		File:    a.String(uischema.DiffFieldFile),
		Side:    a.String(uischema.DiffFieldSide),
		Line:    a.Int(uischema.DiffFieldLine),
		Comment: a.String(uischema.DiffFieldComment),
	}
}

// ActionHandler 处理单个声明式 UI 动作回调；返回 nil 后 App 会自动重新渲染并递增 Revision 发布最新文档。
type ActionHandler func(ActionCtx) error

// RenderFunc 在挂载或状态变化后构造目标槽位的声明式 UI 文档，并通过 RenderCtx 注册动作闭包。
type RenderFunc func(rc *RenderCtx) uischema.Document

// RenderCtx 在单次渲染期内收集控件动作闭包并提供带自动绑定的便捷节点构造函数。
type RenderCtx struct {
	SurfaceID string
	SlotID    string
	Kind      pluginapi.UISlotKind
	SessionID string
	Context   json.RawMessage

	handlers map[string]ActionHandler
}

// On 为指定 actionID 注册本次渲染期有效的动作闭包，并返回同一 actionID 便于链式传入节点构造器。
func (rc *RenderCtx) On(actionID string, fn ActionHandler) string {
	if rc != nil && actionID != "" && fn != nil {
		if rc.handlers == nil {
			rc.handlers = make(map[string]ActionHandler)
		}
		rc.handlers[actionID] = fn
	}
	return actionID
}

// Button 构造按钮节点并自动将点击闭包绑定到 id。
func (rc *RenderCtx) Button(id, label string, style uischema.ActionStyle, fn ActionHandler) uischema.Node {
	return Button(rc.On(id, fn), label, style)
}

// TableRow 构造带行点击闭包的表格数据行（自动生成 actionID "row_" + id）。
func (rc *RenderCtx) TableRow(id string, cells []string, fn ActionHandler) uischema.TableRow {
	row := uischema.TableRow{ID: id, Cells: cells}
	if fn != nil {
		row.ActionID = rc.On("row_"+id, fn)
	}
	return row
}

// RichInput 构造宿主内置富文本输入框并自动绑定提交回调（自动生成 submitActionId "submit_" + id）。
func (rc *RenderCtx) RichInput(id, label, placeholder string, onSubmit func(ActionCtx, string) error) uischema.Node {
	submitID := "submit_" + id
	if onSubmit != nil {
		rc.On(submitID, func(ac ActionCtx) error {
			return onSubmit(ac, ac.SubmittedText())
		})
	}
	return RichInput(id, label, placeholder, submitID)
}

// DiffView 构造宿主内置差异对比器并可选自动绑定行级批注提交闭包。
func (rc *RenderCtx) DiffView(mode string, onComment func(ActionCtx, DiffCommentPayload) error, files ...uischema.DiffFileSpec) uischema.Node {
	lineActID := ""
	if onComment != nil {
		lineActID = rc.On("diff_line_comment", func(ac ActionCtx) error {
			return onComment(ac, ac.DiffComment())
		})
	}
	return DiffView(mode, lineActID, files...)
}

type surfaceEntry struct {
	surfaceID string
	slotID    string
	kind      pluginapi.UISlotKind
	sessionID string
	mountSeq  uint64
	mountCtx  json.RawMessage
	revision  uint64
	handlers  map[string]ActionHandler
}

// App 管理插件声明式 UI 槽位渲染器、表面挂载生命周期、单调递增 Revision 与动作闭包路由。
// 所有方法并发安全，可直接挂载至 pluginsdk.Server。
type App struct {
	mu        sync.Mutex
	renderers map[string]RenderFunc
	surfaces  map[string]*surfaceEntry
}

// NewApp 创建声明式 UI 应用路由器。
func NewApp() *App {
	return &App{
		renderers: make(map[string]RenderFunc),
		surfaces:  make(map[string]*surfaceEntry),
	}
}

// Handle 按清单 uiSlot.id 注册目标声明式槽位的渲染函数。
func (a *App) Handle(slotID string, render RenderFunc) {
	if a == nil || slotID == "" || render == nil {
		return
	}
	a.mu.Lock()
	a.renderers[slotID] = render
	a.mu.Unlock()
}

// Attach 将 App 的挂载、交互动作与卸载处理函数一次性接入 pluginsdk.Server。
func (a *App) Attach(srv *pluginsdk.Server) error {
	if a == nil || srv == nil {
		return fmt.Errorf("uibuild.App and pluginsdk.Server must not be nil")
	}
	if err := srv.OnUIMount(a.handleMount); err != nil {
		return err
	}
	if err := srv.OnUIAction(a.handleAction); err != nil {
		return err
	}
	return srv.OnUIUnmount(a.handleUnmount)
}

// Refresh 主动重绘指定活跃表面并向宿主发布新修订快照（适合后台任务或订阅事件触发刷新）。
func (a *App) Refresh(ctx context.Context, host *pluginsdk.Host, surfaceID string) error {
	if a == nil || host == nil || surfaceID == "" {
		return nil
	}
	a.mu.Lock()
	ent, ok := a.surfaces[surfaceID]
	if !ok {
		a.mu.Unlock()
		return nil
	}
	render := a.renderers[ent.slotID]
	if render == nil {
		a.mu.Unlock()
		return nil
	}
	rc := &RenderCtx{
		SurfaceID: ent.surfaceID,
		SlotID:    ent.slotID,
		Kind:      ent.kind,
		SessionID: ent.sessionID,
		Context:   append(json.RawMessage(nil), ent.mountCtx...),
		handlers:  make(map[string]ActionHandler),
	}
	a.mu.Unlock()

	doc := render(rc)
	if doc.SchemaVersion == 0 {
		doc.SchemaVersion = uischema.SchemaVersion
	}
	if doc.ID == "" {
		doc.ID = ent.slotID
	}
	if err := doc.Validate(); err != nil {
		return err
	}
	rawDoc, err := json.Marshal(doc)
	if err != nil {
		return err
	}

	a.mu.Lock()
	cur, alive := a.surfaces[surfaceID]
	if !alive || cur != ent {
		a.mu.Unlock()
		return nil
	}
	cur.revision++
	rev := cur.revision
	cur.handlers = rc.handlers
	body := pluginapi.UIPublishBody{
		SurfaceID: cur.surfaceID,
		SlotID:    cur.slotID,
		Revision:  rev,
		MountSeq:  cur.mountSeq,
		Document:  rawDoc,
	}
	a.mu.Unlock()

	return host.PublishUI(ctx, body)
}

func (a *App) handleMount(ctx context.Context, req pluginapi.UIMountRequest, host *pluginsdk.Host) error {
	a.mu.Lock()
	_, has := a.renderers[req.SlotID]
	if !has {
		a.mu.Unlock()
		return nil
	}
	a.surfaces[req.SurfaceID] = &surfaceEntry{
		surfaceID: req.SurfaceID,
		slotID:    req.SlotID,
		kind:      req.Kind,
		sessionID: req.SessionID,
		mountSeq:  req.MountSeq,
		mountCtx:  append(json.RawMessage(nil), req.Context...),
		handlers:  make(map[string]ActionHandler),
	}
	a.mu.Unlock()
	return a.Refresh(ctx, host, req.SurfaceID)
}

func (a *App) handleAction(ctx context.Context, req pluginapi.UIActionRequest, host *pluginsdk.Host) error {
	a.mu.Lock()
	ent, ok := a.surfaces[req.SurfaceID]
	var handler ActionHandler
	if ok && ent != nil {
		handler = ent.handlers[req.ActionID]
	}
	a.mu.Unlock()
	if handler == nil {
		return nil
	}

	var ev uischema.ActionEvent
	if len(req.Payload) > 0 {
		decoded, err := pluginsdk.DecodeUIActionEvent(req)
		if err != nil {
			return err
		}
		ev = decoded
	}
	if err := handler(ActionCtx{
		Ctx:     ctx,
		Host:    host,
		Request: req,
		Event:   ev,
	}); err != nil {
		return err
	}
	return a.Refresh(ctx, host, req.SurfaceID)
}

func (a *App) handleUnmount(_ context.Context, body pluginapi.UIUnmountBody, _ *pluginsdk.Host) error {
	a.mu.Lock()
	delete(a.surfaces, body.SurfaceID)
	a.mu.Unlock()
	return nil
}
