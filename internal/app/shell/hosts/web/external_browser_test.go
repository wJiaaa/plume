// external_browser_test.go 验证外部插件打开网页、执行动作、截图与读写预览时，和内置工具守同一套审批与会话边界。
package webbridge

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	"plume/internal/app/shell/pluginops/capabilities"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	"plume/internal/core/agent"
	"plume/internal/core/workspace/approval"
	"plume/internal/plugin/runtime/capext/webhost"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	pluginTestSite = "https://docs.example.com/guide"
	pluginTestText = "正文第一段。正文第二段。"
)

// pluginTestPage 记录动作与读取参数；未知动作的回应与页面脚本一致。
type pluginTestPage struct {
	*stubBridgeBrowserPage
	mu     sync.Mutex
	target webpage.ResolvedTarget
	acts   []string
	reads  []deskweb.PageReadRequest
}

// 标签页元信息由后台协程落盘，地址和标题要能并发读写。
func (p *pluginTestPage) Load(_ context.Context, target webpage.ResolvedTarget) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.target = target
	return nil
}

func (p *pluginTestPage) URL() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.target.URL
}

func (p *pluginTestPage) Title() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.target.DisplayLabel
}

func (p *pluginTestPage) Act(_ context.Context, req deskweb.ActRequest) (deskweb.ActOutcome, error) {
	if req.Action == "read" {
		return deskweb.ActOutcome{Message: "unsupported action: read"}, nil
	}
	p.mu.Lock()
	p.acts = append(p.acts, req.Action)
	p.mu.Unlock()
	if req.Selector == "#missing" {
		return deskweb.ActOutcome{Message: "element not found"}, nil
	}
	return deskweb.ActOutcome{OK: true, Message: "ok"}, nil
}

func (p *pluginTestPage) ReadSnapshot(_ context.Context, req deskweb.PageReadRequest) (deskweb.PageSnapshot, error) {
	p.mu.Lock()
	p.reads = append(p.reads, req)
	p.mu.Unlock()
	return deskweb.PageSnapshot{
		URL: p.URL(), Title: p.Title(), Text: pluginTestText, TotalChars: 12, Offset: req.Offset,
		Elements: []deskweb.InteractiveElement{
			{Index: 1, Ref: "e1", Tag: "a", Selector: "a.next", Text: "下一页"},
			{Index: 2, Tag: "button"},
		},
	}, nil
}

func (p *pluginTestPage) recorded() ([]string, []deskweb.PageReadRequest) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.acts), slices.Clone(p.reads)
}

type pluginTestDriver struct {
	*stubBridgeWebDriver
	mu    sync.Mutex
	pages []*pluginTestPage
}

func (d *pluginTestDriver) NewBrowserPage(ctx context.Context, req deskweb.BrowserPageCreateRequest) (deskweb.BrowserPageHandle, error) {
	if _, err := d.stubBridgeWebDriver.NewBrowserPage(ctx, req); err != nil {
		return nil, err
	}
	page := &pluginTestPage{stubBridgeBrowserPage: d.lastBrowser.Load(), target: req.Target}
	d.mu.Lock()
	d.pages = append(d.pages, page)
	d.mu.Unlock()
	return page, nil
}

func (d *pluginTestDriver) opened() []*pluginTestPage {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.pages)
}

type pluginWebFixture struct {
	bridge  *Bridge
	svc     *deskweb.Service
	drv     *pluginTestDriver
	lease   webhost.WebLease
	session string
	other   string
}

func newPluginWebFixture(t *testing.T) *pluginWebFixture {
	t.Helper()
	app, store, _ := newTestBridgeAppWithStore(t)
	startTestUILoop(t, app.RT)
	fx := &pluginWebFixture{
		drv:   &pluginTestDriver{stubBridgeWebDriver: &stubBridgeWebDriver{shotPNG: testPNGBytes(t)}},
		lease: webhost.WebLease{PluginID: "ext.demo", InstanceGen: 1},
	}
	for _, dst := range []*string{&fx.session, &fx.other} {
		sess, err := store.Create(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		*dst = sess.ID
		// 真程序里会话都在列表中；不登记的话会按“权限还没读到”一律先问。
		app.InsertSessionSummary(sess, 0)
	}
	fx.bridge = New(Deps{App: app})
	fx.bridge.WireRuntime()
	t.Cleanup(fx.bridge.Close)
	fx.svc = fx.bridge.EnsureServiceWithDriver(fx.drv)
	if fx.svc == nil {
		t.Fatal("网页服务没有创建")
	}
	fx.svc.RegisterLease(toDeskWebLease(fx.lease))
	return fx
}

func (fx *pluginWebFixture) wctx() capabilities.ExternalWebContext {
	return capabilities.ExternalWebContext{SessionID: fx.session}
}

// approvals 收集弹给用户的审批卡，并按预设的回答结算。
type approvals struct {
	mu     sync.Mutex
	answer agent.ApprovalVerdict
	asked  []agent.ApprovalRequest
}

func (a *approvals) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.asked)
}

func (a *approvals) last() agent.ApprovalRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.asked[len(a.asked)-1]
}

// inToolCall 模拟插件在一次工具调用里发起请求。
func (fx *pluginWebFixture) inToolCall(ctx context.Context, cards *approvals, tune func(*capimpl.ApprovalCall)) context.Context {
	tc := &agent.ToolContext{SessionID: fx.session, Permission: agent.PermissionAuto}
	tc.SetApprover(func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		cards.mu.Lock()
		defer cards.mu.Unlock()
		cards.asked = append(cards.asked, req)
		return agent.ApprovalDecision{Verdict: cards.answer, Source: agent.SourceHuman}, nil
	})
	call := capimpl.ApprovalCall{ToolCtx: tc, SessionID: fx.session, GrantNamespace: "ext.demo"}
	if tune != nil {
		tune(&call)
	}
	return webhost.WithApprovalCall(ctx, call)
}

// openApproved 打开一个用户早先已在本会话批准过的站点。
func (fx *pluginWebFixture) openApproved(t *testing.T) (string, *pluginTestPage) {
	t.Helper()
	fx.svc.BrowserManager().ApproveOrigin(fx.session, pluginTestSite)
	resp, err := fx.bridge.ExternalOps().BrowserOpen(t.Context(), fx.lease, fx.wctx(), pluginapi.WebBrowserOpenRequest{URL: pluginTestSite, FromAgent: true})
	if err != nil {
		t.Fatalf("已批准的站点应能直接打开：%v", err)
	}
	pages := fx.drv.opened()
	return resp.Tab.ID, pages[len(pages)-1]
}

func TestPluginCannotOpenSiteWithoutApproval(t *testing.T) {
	fx := newPluginWebFixture(t)
	ops := fx.bridge.ExternalOps()
	for _, target := range []string{pluginTestSite, "http://192.168.1.1/admin", "http://169.254.169.254/latest/meta-data/"} {
		_, err := ops.BrowserOpen(t.Context(), fx.lease, fx.wctx(), pluginapi.WebBrowserOpenRequest{URL: target, FromAgent: true})
		if !errors.Is(err, webhost.ErrWebPermissionDenied) {
			t.Errorf("%s 没人批准就打开了：%v", target, err)
		}
		if fx.svc.BrowserManager().IsOriginApproved(fx.session, target) {
			t.Errorf("%s 不能由插件自己记成已批准", target)
		}
	}
	if _, err := ops.BrowserTabs(t.Context(), fx.lease, fx.wctx(), pluginapi.WebBrowserTabsRequest{Op: "new", FromAgent: true}); !errors.Is(err, webhost.ErrWebPermissionDenied) {
		t.Errorf("新建标签页同样要先批准站点：%v", err)
	}
	if pages := fx.drv.opened(); len(pages) != 0 {
		t.Errorf("批准之前不能发起任何网络请求，已建 %d 个页面", len(pages))
	}
	// 没有审批卡可弹时，请求留在浏览器面板里等用户处理；云元数据地址要当场确认，不留。
	var waiting []string
	for _, ap := range fx.bridge.Tools().PendingApprovals(fx.session) {
		waiting = append(waiting, ap.Origin)
	}
	if !slices.Contains(waiting, "https://docs.example.com") || slices.Contains(waiting, "http://169.254.169.254") {
		t.Errorf("浏览器面板里的待批准站点不符：%v", waiting)
	}
}

func TestPanelAllowOnceLetsPluginRetry(t *testing.T) {
	fx := newPluginWebFixture(t)
	open := func() error {
		_, err := fx.bridge.ExternalOps().BrowserOpen(t.Context(), fx.lease, fx.wctx(), pluginapi.WebBrowserOpenRequest{URL: pluginTestSite, NewTab: true, FromAgent: true})
		return err
	}
	if err := open(); !errors.Is(err, webhost.ErrWebPermissionDenied) {
		t.Fatalf("没人批准时应先拒绝：%v", err)
	}
	waiting := fx.bridge.Tools().PendingApprovals(fx.session)
	if len(waiting) != 1 {
		t.Fatalf("请求应留在浏览器面板：%+v", waiting)
	}
	// 走面板按钮的同一条路：「允许一次」。
	fx.bridge.resolveBrowserPanelApproval(fx.session, waiting[0].ApprovalID, true, false)
	if err := open(); err != nil {
		t.Fatalf("点过「允许一次」后，插件重试应成功：%v", err)
	}
	if err := open(); !errors.Is(err, webhost.ErrWebPermissionDenied) {
		t.Fatalf("只放行一次：%v", err)
	}
	// 拒绝不留下任何批准。
	waiting = fx.bridge.Tools().PendingApprovals(fx.session)
	fx.bridge.resolveBrowserPanelApproval(fx.session, waiting[0].ApprovalID, false, false)
	if err := open(); !errors.Is(err, webhost.ErrWebPermissionDenied) {
		t.Fatalf("拒绝后仍应拦下：%v", err)
	}
}

func TestPluginSiteApprovalFollowsBuiltinRules(t *testing.T) {
	fx := newPluginWebFixture(t)
	ops := fx.bridge.ExternalOps()
	cards := &approvals{answer: agent.VerdictAllowOnce}
	ctx := fx.inToolCall(t.Context(), cards, nil)
	open := func(ctx context.Context, target string) (pluginapi.WebBrowserOpenResponse, error) {
		return ops.BrowserOpen(ctx, fx.lease, fx.wctx(), pluginapi.WebBrowserOpenRequest{URL: target, FromAgent: true})
	}

	resp, err := open(ctx, pluginTestSite)
	if err != nil || cards.count() != 1 || resp.Text != pluginTestText || resp.Tab.URL != pluginTestSite {
		t.Fatalf("批准后应打开并带回正文：%+v cards=%d err=%v", resp, cards.count(), err)
	}
	if card := cards.last(); card.Plugin != "ext.demo" || !card.AllowAlways || card.MustAskHuman {
		t.Fatalf("审批卡应归在插件名下：%+v", card)
	}
	if _, err := open(ctx, pluginTestSite+"/next"); err != nil || cards.count() != 1 {
		t.Fatalf("同一站点在本会话里不必再问：cards=%d err=%v", cards.count(), err)
	}

	const metadata = "http://169.254.169.254/latest/"
	for i := range 2 {
		if _, err := open(ctx, metadata); err != nil {
			t.Fatal(err)
		}
		if card := cards.last(); cards.count() != 2+i || !card.MustAskHuman || !card.BypassNonExempt || card.AllowAlways {
			t.Fatalf("云元数据地址每次都要人工确认，且不能记住：cards=%d %+v", cards.count(), card)
		}
	}
	if fx.svc.BrowserManager().IsOriginApproved(fx.session, metadata) {
		t.Fatal("云元数据地址不能进入已批准名单")
	}

	pagesBefore := len(fx.drv.opened())
	cards.answer = agent.VerdictDeny
	if _, err := open(ctx, "https://denied.example.com/"); !errors.Is(err, webhost.ErrWebPermissionDenied) {
		t.Fatalf("用户拒绝后应返回没有权限：%v", err)
	}
	if len(fx.drv.opened()) != pagesBefore {
		t.Fatal("用户拒绝后仍然发起了请求")
	}

	cards.answer = agent.VerdictAllowOnce
	steward := fx.inToolCall(t.Context(), cards, func(call *capimpl.ApprovalCall) { call.OnceOnly = true })
	if _, err := open(steward, "https://once.example.com/"); err != nil || cards.last().AllowAlways {
		t.Fatalf("代管期间不能提供总是允许：%+v err=%v", cards.last(), err)
	}

	asked := cards.count()
	unattended := fx.inToolCall(t.Context(), cards, func(call *capimpl.ApprovalCall) { call.ToolCtx.Attendance = approval.AttendanceUnattended })
	if _, err := open(unattended, "https://night.example.com/"); !errors.Is(err, webhost.ErrWebPermissionDenied) || cards.count() != asked {
		t.Fatalf("无人值守时直接拒绝，不弹卡等人：cards=%d err=%v", cards.count(), err)
	}
}

func TestPluginOpenForUserShowsTheTab(t *testing.T) {
	fx := newPluginWebFixture(t)
	fx.openApproved(t)
	resp, err := fx.bridge.ExternalOps().BrowserOpen(t.Context(), fx.lease, fx.wctx(), pluginapi.WebBrowserOpenRequest{
		URL: pluginTestSite + "/b", NewTab: true, Viewport: &pluginapi.BrowserViewportSpec{Preset: "mobile"},
	})
	if err != nil || !resp.Tab.ActiveForUser || resp.Tab.Viewport.Preset != "mobile" {
		t.Fatalf("为用户打开的网页应切到用户眼前，并用上指定视口：%+v err=%v", resp.Tab, err)
	}
}

func TestPluginReadReturnsPageSnapshot(t *testing.T) {
	fx := newPluginWebFixture(t)
	tabID, page := fx.openApproved(t)
	resp, err := fx.bridge.ExternalOps().BrowserAct(t.Context(), fx.lease, fx.wctx(), pluginapi.WebBrowserActRequest{
		TabID: tabID, Action: "read", Selector: "main", Offset: 6, MaxChars: 500,
	})
	if err != nil || !resp.OK || resp.Page == nil || resp.Page.Text != pluginTestText || resp.Page.Tab.ID != tabID {
		t.Fatalf("read 应返回正常快照：%+v err=%v", resp, err)
	}
	if len(resp.Page.Elements) != 1 || resp.Page.Elements[0].Ref != "e1" {
		t.Fatalf("应带上可操作元素，并跳过不合契约的条目：%+v", resp.Page.Elements)
	}
	if err := resp.Validate(); err != nil {
		t.Fatalf("响应不合契约：%v", err)
	}
	_, reads := page.recorded()
	if last := reads[len(reads)-1]; last.Offset != 6 || last.MaxChars != 500 || last.Selector != "main" {
		t.Fatalf("offset、maxChars、selector 没有生效：%+v", last)
	}
}

func TestPluginStepsRunInOrder(t *testing.T) {
	fx := newPluginWebFixture(t)
	tabID, page := fx.openApproved(t)
	ops := fx.bridge.ExternalOps()
	cards := &approvals{answer: agent.VerdictDeny}
	ctx := fx.inToolCall(t.Context(), cards, nil)
	resp, err := ops.BrowserAct(ctx, fx.lease, fx.wctx(), pluginapi.WebBrowserActRequest{
		TabID: tabID, MaxChars: 800,
		Steps: []pluginapi.WebBrowserActRequest{{Action: "hover", Selector: "#menu"}, {Action: "click", Selector: "#open"}, {Action: "read"}},
	})
	if err != nil || !resp.OK || resp.CompletedSteps != 3 || resp.TotalSteps != 3 {
		t.Fatalf("批量步骤没有全部执行：%+v err=%v", resp, err)
	}
	if resp.Page == nil || resp.Page.Text != pluginTestText {
		t.Fatalf("步骤里的 read 应带回页面快照：%+v", resp.Page)
	}
	acts, reads := page.recorded()
	if !slices.Equal(acts, []string{"hover", "click"}) || reads[len(reads)-1].MaxChars != 800 {
		t.Fatalf("执行顺序或读取参数不符：%v %+v", acts, reads)
	}

	resp, err = ops.BrowserAct(ctx, fx.lease, fx.wctx(), pluginapi.WebBrowserActRequest{
		TabID: tabID, Steps: []pluginapi.WebBrowserActRequest{{Action: "hover", Selector: "#menu"}, {Action: "click", Selector: "#missing"}, {Action: "hover", Selector: "#late"}},
	})
	if err != nil || resp.OK || resp.CompletedSteps != 1 || resp.TotalSteps != 3 || !strings.Contains(resp.Message, "element not found") {
		t.Fatalf("某一步失败后应停下并说明停在哪：%+v err=%v", resp, err)
	}
	if cards.count() != 0 {
		t.Fatalf("自动档位下，已批准站点上的普通动作不必再问：%+v", cards.last())
	}
}

func TestPluginActWaitsForTabLock(t *testing.T) {
	fx := newPluginWebFixture(t)
	tabID, page := fx.openApproved(t)
	release, err := fx.svc.BrowserManager().AcquireTabOp(t.Context(), fx.session, tabID, deskweb.AgentActor{ID: "model"}, "click", 1, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(fx.inToolCall(t.Context(), &approvals{}, nil), 60*time.Millisecond)
	defer cancel()
	act := pluginapi.WebBrowserActRequest{TabID: tabID, Action: "click", Selector: "#open"}
	if _, err := fx.bridge.ExternalOps().BrowserAct(ctx, fx.lease, fx.wctx(), act); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("别人正在操作这个标签页时应排队：%v", err)
	}
	if acts, _ := page.recorded(); len(acts) != 0 {
		t.Fatalf("没拿到操作锁就动了页面：%v", acts)
	}
	release()
	if resp, err := fx.bridge.ExternalOps().BrowserAct(fx.inToolCall(t.Context(), &approvals{}, nil), fx.lease, fx.wctx(), act); err != nil || !resp.OK {
		t.Fatalf("放开后应能执行：%+v err=%v", resp, err)
	}
}

func TestPluginEvalAndSensitiveActionsNeedHuman(t *testing.T) {
	fx := newPluginWebFixture(t)
	tabID, page := fx.openApproved(t)
	for _, req := range []pluginapi.WebBrowserActRequest{
		{TabID: tabID, Action: "eval", Script: "document.cookie"},
		{TabID: tabID, Action: "click", Selector: "#delete_account"},
		{TabID: tabID, Steps: []pluginapi.WebBrowserActRequest{{Action: "click", Selector: "#open"}, {Action: "eval", Script: "1"}}},
	} {
		if _, err := fx.bridge.ExternalOps().BrowserAct(t.Context(), fx.lease, fx.wctx(), req); !errors.Is(err, webhost.ErrWebPermissionDenied) {
			t.Errorf("没有地方可以问人时必须拒绝：%+v err=%v", req, err)
		}
	}
	if acts, _ := page.recorded(); len(acts) != 0 {
		t.Errorf("拒绝之前不能先执行任何一步：%v", acts)
	}

	cards := &approvals{answer: agent.VerdictAllowOnce}
	ctx := fx.inToolCall(t.Context(), cards, nil)
	resp, err := fx.bridge.ExternalOps().BrowserAct(ctx, fx.lease, fx.wctx(), pluginapi.WebBrowserActRequest{TabID: tabID, Action: "eval", Script: "1+1"})
	if err != nil || !resp.OK || cards.count() != 1 || !cards.last().MustAskHuman || cards.last().AllowAlways {
		t.Errorf("执行脚本要当场确认，且不能记住：%+v cards=%d err=%v", resp, cards.count(), err)
	}
	ask := fx.inToolCall(t.Context(), cards, func(call *capimpl.ApprovalCall) { call.ToolCtx.Permission = agent.PermissionAsk })
	if _, err := fx.bridge.ExternalOps().BrowserAct(ask, fx.lease, fx.wctx(), pluginapi.WebBrowserActRequest{TabID: tabID, Action: "click", Selector: "#open"}); err != nil || cards.count() != 2 {
		t.Errorf("逐步询问档位下，普通点击也要问：cards=%d err=%v", cards.count(), err)
	}
}

func TestPluginOutsideToolCallFollowsSessionPermission(t *testing.T) {
	fx := newPluginWebFixture(t)
	app := fx.bridge.deps.App
	app.RT.BindDispatch(func(fn func()) { fn() })
	fx.bridge.deps.Turns = turnctl.New(app, sessionctl.New(app))
	tabID, _ := fx.openApproved(t)
	click := pluginapi.WebBrowserActRequest{TabID: tabID, Action: "click", Selector: "#open"}
	for mode, want := range map[agent.PermissionMode]bool{agent.PermissionAuto: true, agent.PermissionAsk: false} {
		app.Prefs.SetPermissionMode(string(mode))
		_, err := fx.bridge.ExternalOps().BrowserAct(t.Context(), fx.lease, fx.wctx(), click)
		if (err == nil) != want || (!want && !errors.Is(err, webhost.ErrWebPermissionDenied)) {
			t.Errorf("%s 档位下没有审批卡可弹时点击已批准站点：得到 %v，期望放行=%v", mode, err, want)
		}
	}
	app.Prefs.SetPermissionMode(string(agent.PermissionBypass))
	eval := pluginapi.WebBrowserActRequest{TabID: tabID, Action: "eval", Script: "1"}
	if _, err := fx.bridge.ExternalOps().BrowserAct(t.Context(), fx.lease, fx.wctx(), eval); !errors.Is(err, webhost.ErrWebPermissionDenied) {
		t.Errorf("不在工具调用里时任何档位都不能执行脚本：%v", err)
	}
}

func TestPluginCannotSeeUnapprovedUserTab(t *testing.T) {
	fx := newPluginWebFixture(t)
	target, err := webpage.ResolveTarget("https://bank.example.com/account", webpage.PolicyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tab, _, err := fx.svc.BrowserManager().OpenTabWithLease(t.Context(), fx.bridge.PanelCtrl().BrowserLease(), fx.session, "browser:1", target, true, false)
	if err != nil {
		t.Fatal(err)
	}
	ops := fx.bridge.ExternalOps()
	if _, err := ops.BrowserScreenshotPNG(t.Context(), fx.lease, fx.wctx(), pluginapi.WebBrowserScreenshotRequest{TabID: tab.ID}); !errors.Is(err, webhost.ErrWebPermissionDenied) {
		t.Errorf("用户自己打开的页面没有批准给插件，不能截图：%v", err)
	}
	if _, err := ops.BrowserAct(t.Context(), fx.lease, fx.wctx(), pluginapi.WebBrowserActRequest{TabID: tab.ID, Action: "click", Selector: "#pay"}); !errors.Is(err, webhost.ErrWebPermissionDenied) {
		t.Errorf("用户自己打开的页面没有批准给插件，不能操作：%v", err)
	}
	if _, err := ops.BrowserAct(t.Context(), fx.lease, fx.wctx(), pluginapi.WebBrowserActRequest{TabID: "tab-404", Action: "read"}); !errors.Is(err, webhost.ErrWebNotFound) {
		t.Errorf("标签编号不存在时应返回找不到，不能换成别的标签：%v", err)
	}
}

func TestPluginCannotReachTabOfAnotherSession(t *testing.T) {
	fx := newPluginWebFixture(t)
	mgr := fx.svc.BrowserManager()
	mgr.ApproveOrigin(fx.other, pluginTestSite)
	mgr.ApproveOrigin(fx.session, pluginTestSite)
	ops := fx.bridge.ExternalOps()
	other := capabilities.ExternalWebContext{SessionID: fx.other}
	opened, err := ops.BrowserOpen(t.Context(), fx.lease, other, pluginapi.WebBrowserOpenRequest{URL: pluginTestSite, FromAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	// 站点在两边都批准过也不行：标签编号是递增的，猜得到。
	read := pluginapi.WebBrowserActRequest{TabID: opened.Tab.ID, Action: "read"}
	if _, err := ops.BrowserAct(t.Context(), fx.lease, fx.wctx(), read); !errors.Is(err, webhost.ErrWebNotFound) {
		t.Errorf("读别的会话的标签页应返回找不到，得到 %v", err)
	}
	if _, err := ops.BrowserScreenshotPNG(t.Context(), fx.lease, fx.wctx(), pluginapi.WebBrowserScreenshotRequest{TabID: opened.Tab.ID}); !errors.Is(err, webhost.ErrWebNotFound) {
		t.Errorf("截别的会话的标签页应返回找不到，得到 %v", err)
	}
	if _, err := ops.BrowserAct(t.Context(), fx.lease, other, read); err != nil {
		t.Errorf("本会话的标签页应照常可读：%v", err)
	}
}

func TestPluginPreviewStaysInItsSession(t *testing.T) {
	fx := newPluginWebFixture(t)
	ctx := t.Context()
	snap, _, err := fx.svc.PreviewHost().CreateOrUpdate(ctx, toDeskWebLease(fx.lease), webprev.PreviewCreateRequest{
		ID: "snap-other", SessionID: fx.other, Title: "Other", HTML: "<html><body>private</body></html>",
	})
	if err != nil {
		t.Fatal(err)
	}
	ops := fx.bridge.ExternalOps()
	calls := map[string]func() error{
		"读取": func() error {
			_, err := ops.PreviewGet(ctx, fx.lease, fx.wctx(), pluginapi.WebPreviewGetRequest{SnapshotID: snap.ID})
			return err
		},
		"调参": func() error {
			_, err := ops.PreviewSetTweaks(ctx, fx.lease, fx.wctx(), pluginapi.WebPreviewSetTweaksRequest{SnapshotID: snap.ID, Values: map[string]any{"speed": 9}})
			return err
		},
		"截图": func() error {
			_, _, err := ops.PreviewCapturePNG(ctx, fx.lease, fx.wctx(), pluginapi.WebPreviewCaptureRequest{SnapshotID: snap.ID})
			return err
		},
		"控制": func() error {
			_, err := ops.PreviewControl(ctx, fx.lease, fx.wctx(), pluginapi.WebPreviewControlRequest{SnapshotID: snap.ID, Op: "close"})
			return err
		},
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, webhost.ErrWebNotFound) {
			t.Errorf("%s别的会话的预览应返回找不到，得到 %v", name, err)
		}
	}
	if fx.svc.PreviewHost().TweakDirty(snap.ID) {
		t.Error("别的会话的预览被改了参数")
	}
	own := capabilities.ExternalWebContext{SessionID: fx.other}
	if got, err := ops.PreviewGet(ctx, fx.lease, own, pluginapi.WebPreviewGetRequest{SnapshotID: snap.ID}); err != nil || got.SnapshotID != snap.ID {
		t.Errorf("本会话的预览应照常读到：%+v err=%v", got, err)
	}
}
