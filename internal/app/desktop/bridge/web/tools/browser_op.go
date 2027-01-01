// browser_op.go 描述一次浏览器操作由谁发起、用谁的审批上下文；内置工具和外部插件都带着它走同一套站点审批、
// 动作风险判断和标签操作锁。外部插件的入口是 OpenForPlugin、ActForPlugin 与 ScreenshotForPlugin。
package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/kit/browserdata"
	"plume/internal/core/agent"
)

// ErrBrowserDenied 表示浏览器操作没有得到批准，或当前会话不允许操作网页。
var ErrBrowserDenied = errors.New("browser: not approved")

// PluginCall 描述一次由外部插件发起的浏览器操作，字段都由宿主填写，不采信插件上报。
type PluginCall struct {
	SessionID string
	CWD       string
	DataDir   string
	Lease     webpage.Lease
	SurfaceID string
	// ToolCtx 是插件所在工具调用的审批上下文；插件在后台或界面里调用时为空，要问人的操作一律拒绝。
	ToolCtx *agent.ToolContext
	// ReadOnly 与 Permission 是没有 ToolCtx 时会话此刻的只读状态和权限档位；有 ToolCtx 时以它为准。
	ReadOnly   bool
	Permission agent.PermissionMode
	// GrantNamespace 是永久授权的命名空间，按插件隔离，不与内置工具或其他插件共用。
	GrantNamespace string
	// OnceOnly 为真时审批只对这一次有效，不提供“总是允许”。
	OnceOnly bool
}

// PluginOpen 是外部插件打开网页的参数；ForUser 为真时打开后切成用户正在看的标签页。
type PluginOpen struct {
	URL        string
	NewTab     bool
	ForUser    bool
	Viewport   *deskweb.ViewportSpec
	AgentID    string
	AgentLabel string
}

// PluginAct 是外部插件执行单步或批量动作的参数；UserInitiated 只影响没写标签编号时取哪个标签页，不放宽审批。
type PluginAct struct {
	TabID         string
	AgentID       string
	AgentLabel    string
	UserInitiated bool
	Step          deskweb.ActRequest
	Steps         []deskweb.ActRequest
	Read          bool
	Offset        int
	MaxChars      int
}

// BrowserResult 是一次浏览器操作的结构化结果，与内置工具写给模型的内容同源。
type BrowserResult struct {
	Tab            deskweb.TabInfo
	Page           *deskweb.PageSnapshot
	Wall           browserdata.WallResult
	Outcome        deskweb.ActOutcome
	Dialogs        []deskweb.DialogRecord
	CompletedSteps int
	TotalSteps     int
	// Denied 表示动作做到一半跳去了没批准的站点，后面的步骤没有执行。
	Denied bool
}

// browserOp 贯穿一次浏览器操作：tc 与 plugin 说明由谁发起，permits 是这次用掉的「允许一次」，result 与 err 供插件入口取用。
type browserOp struct {
	tc       *agent.ToolContext
	plugin   *PluginCall
	permits  []permitTarget
	userView bool
	result   BrowserResult
	err      error
}

func (op *browserOp) readOnly() bool {
	if op.tc != nil {
		return op.tc.EffectiveReadOnly
	}
	return op.plugin != nil && op.plugin.ReadOnly
}

func (op *browserOp) permission() agent.PermissionMode {
	switch {
	case op.tc != nil:
		return op.tc.Permission
	case op.plugin != nil:
		return op.plugin.Permission
	default:
		return ""
	}
}

func (op *browserOp) grantNamespace() string {
	if op.plugin != nil {
		return op.plugin.GrantNamespace
	}
	return webpage.BrowserPluginID
}

func (op *browserOp) allowAlways(allowed bool) bool {
	return allowed && (op.plugin == nil || !op.plugin.OnceOnly)
}

// fail 记下原始错误并生成给模型看的失败输出，插件入口据此返回可判别的错误。
func (op *browserOp) fail(err error) agent.ToolOutput {
	op.err = err
	return agent.ToolOutput{Content: err.Error(), IsError: true}
}

// finish 把流水线输出收成插件要的结果：没批准就返回 ErrBrowserDenied，动作已开始执行的失败留在结果里说明停在哪一步。
func (op *browserOp) finish(out agent.ToolOutput) (BrowserResult, error) {
	switch {
	case op.err != nil:
		return BrowserResult{}, op.err
	case !out.IsError || op.result.TotalSteps > 0:
		return op.result, nil
	default:
		return BrowserResult{}, fmt.Errorf("%w: %s", ErrBrowserDenied, strings.TrimSpace(out.Content))
	}
}

// tripShortCircuit 记录失败原因，让模型在同一条回复里不再接着操作网页；插件的失败不影响模型。
func (t *Toolkit) tripShortCircuit(op *browserOp, poolSID, reason string) {
	if op.plugin == nil {
		t.recordShortCircuit(poolSID, reason)
	}
}

func (t *Toolkit) opSessionID(ctx context.Context, op *browserOp) string {
	if op.plugin != nil {
		return op.plugin.SessionID
	}
	return t.resolveSessionID(ctx, op.tc)
}

func (t *Toolkit) opPolicy(op *browserOp, poolSID string) webpage.PolicyOptions {
	if op.plugin != nil {
		return webpage.PolicyOptions{CWD: op.plugin.CWD, DataDir: op.plugin.DataDir}
	}
	return webpage.PolicyOptions{CWD: t.resolveCWD(op.tc, poolSID), DataDir: t.resolveDataDir(op.tc)}
}

// opLease 返回新开标签页归谁所有；插件用自己的租约，停用时一并回收。已有的标签页仍归浏览器面板，不因插件操作而转手。
func (t *Toolkit) opLease(op *browserOp, poolSID string) (webpage.Lease, string) {
	if op.plugin != nil {
		return op.plugin.Lease, op.plugin.SurfaceID
	}
	return t.browserLease(), t.resolveSurfaceID(poolSID)
}

// currentTab 用页面此刻的地址和标题更新标签信息：动作做完或打开后跳转过的，原来记下的已经过时。
func currentTab(info deskweb.TabInfo, handle deskweb.BrowserPageHandle) deskweb.TabInfo {
	info.URL = cmp.Or(strings.TrimSpace(handle.URL()), info.URL)
	info.Title = cmp.Or(strings.TrimSpace(handle.Title()), info.Title)
	return info
}

func (t *Toolkit) beginPluginOp(call PluginCall) (*browserOp, *deskweb.BrowserManager, error) {
	if !t.BrowserEnabled() {
		return nil, nil, fmt.Errorf("built-in browser is turned off: %w", errors.ErrUnsupported)
	}
	svc := t.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return nil, nil, webpage.ErrDriverUnavailable
	}
	return &browserOp{tc: call.ToolCtx, plugin: &call}, svc.BrowserManager(), nil
}

// OpenForPlugin 替外部插件打开网页，站点审批、跳转复核和标签操作锁与 browser_open 相同。
func (t *Toolkit) OpenForPlugin(ctx context.Context, call PluginCall, req PluginOpen) (BrowserResult, error) {
	op, mgr, err := t.beginPluginOp(call)
	if err != nil {
		return BrowserResult{}, err
	}
	in := openToolInput{URL: req.URL, NewTab: req.NewTab, AgentID: req.AgentID, AgentLabel: req.AgentLabel}
	if vp := req.Viewport; vp != nil {
		in.Viewport, in.zoom = string(vp.Preset), vp.Zoom
		in.Width, in.Height = vp.Width, vp.Height
	}
	res, err := op.finish(t.runOpen(ctx, op, in))
	if err != nil || !req.ForUser {
		return res, err
	}
	poolSID, actor := t.resolveActor(call.SessionID, req.AgentID, req.AgentLabel)
	tab, err := mgr.SwitchTabForActor(poolSID, actor, res.Tab.ID, false)
	if err != nil {
		return BrowserResult{}, err
	}
	res.Tab = tab
	return res, nil
}

// ActForPlugin 替外部插件读取或操作网页，风险判断、脚本审批、批量流水线和标签操作锁与 browser_act 相同。
func (t *Toolkit) ActForPlugin(ctx context.Context, call PluginCall, req PluginAct) (BrowserResult, error) {
	op, mgr, err := t.beginPluginOp(call)
	if err != nil {
		return BrowserResult{}, err
	}
	if err := t.requirePluginTab(mgr, call.SessionID, req.TabID); err != nil {
		return BrowserResult{}, err
	}
	op.userView = req.UserInitiated
	return op.finish(t.runAct(ctx, op, actToolInput{
		TabID: req.TabID, AgentID: req.AgentID, AgentLabel: req.AgentLabel,
		ActRequest: req.Step, Steps: req.Steps, Read: req.Read, Offset: req.Offset, MaxChars: req.MaxChars,
	}))
}

// ScreenshotForPlugin 替外部插件截取标签页，页面所在站点必须已获批准。
func (t *Toolkit) ScreenshotForPlugin(ctx context.Context, call PluginCall, tabID, agentID, agentLabel string) (deskweb.TabInfo, deskweb.ScreenshotResult, error) {
	op, mgr, err := t.beginPluginOp(call)
	if err != nil {
		return deskweb.TabInfo{}, deskweb.ScreenshotResult{}, err
	}
	if err := t.requirePluginTab(mgr, call.SessionID, tabID); err != nil {
		return deskweb.TabInfo{}, deskweb.ScreenshotResult{}, err
	}
	tab, out := t.resolveApprovedScreenshotTab(ctx, op, screenshotToolInput{TabID: tabID, AgentID: agentID, AgentLabel: agentLabel})
	if out != nil {
		_, err := op.finish(*out)
		return deskweb.TabInfo{}, deskweb.ScreenshotResult{}, err
	}
	shot, err := captureTabPNG(ctx, mgr, tab)
	return tab.info, shot, err
}

// requirePluginTab 要求插件写的标签编号就在它所在的会话里；内置工具能按编号找到其他会话的标签页，编号失效时还会退到最近的一个，
// 插件都不能：编号是递增的，猜得到。
func (t *Toolkit) requirePluginTab(mgr *deskweb.BrowserManager, sessionID, tabID string) error {
	tid := strings.TrimSpace(tabID)
	if tid == "" {
		return nil
	}
	if _, ok := mgr.TabInfoByID(t.resolvePoolSID(sessionID), tid); !ok {
		return deskweb.ErrTabNotFound
	}
	return nil
}
