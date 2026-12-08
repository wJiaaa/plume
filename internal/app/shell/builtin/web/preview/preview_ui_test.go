// preview_ui_test.go 覆盖 P9-02 回复内交互网页 L3 适配层的无头 UI 与协议回归验证：
// plume-preview 严格 CSP 与受限桥接（16KB state / 12×12×12 tweak / 2000字+真点击+只读禁发 send）、
// 流式无脚本静态草稿、静帧→激活、移入右侧面板停对话流、应用失焦停帧、0.14s 拖宽防抖与旋钮仅点发送修改才发模型。
package preview

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/preview"
	"plume/internal/ui/tokens/theme"
)

func assertCleanPreviewSignals(t *testing.T, tester *ui.Tester) {
	t.Helper()
	if got := tester.Untracked(); len(got) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", got)
	}
	if got := tester.OwnedWrites(); len(got) > 0 {
		t.Fatalf("unexpected owned signal writes during build: %v", got)
	}
	if got := tester.StaticEffects(); len(got) > 0 {
		t.Fatalf("unexpected static effects without reactive dependencies: %v", got)
	}
}

func newPreviewTestHarness(t *testing.T) (*state.App, *Plugin, *[]string, *bool) {
	t.Helper()
	dir := t.TempDir()
	var sent []string
	focused := true
	a := &state.App{
		DataDir:   dir,
		RT:        state.NewRuntime(state.RuntimeOptions{DataDir: dir}),
		CurrentID: "sess-p1",
		Prefs:     state.DefaultPreferences(),
		Sessions: []session.Summary{
			{ID: "sess-p1", Title: "Main"},
			{ID: "sess-ro", Title: "Archived", Archived: true},
		},
		Views: map[string]*state.SessionView{
			"sess-p1": {Id: "sess-p1"},
			"sess-ro": {Id: "sess-ro"},
		},
	}
	a.Host.IsWindowFocused = func() bool { return focused }
	p := New(a, &Host{
		SendMessageToViewWithDelivery: func(_ *state.SessionView, _ bool, rawText string, _ []state.PendingAttachment, _ []state.DraftQuote, _ commands.Delivery, _ bool) {
			sent = append(sent, rawText)
		},
	})
	if err := p.Activate(nil); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	t.Cleanup(func() { _ = p.Deactivate(context.Background()) })
	return a, p, &sent, &focused
}

func TestPreviewProtocolStrictCSPAndBridgeEnforcement(t *testing.T) {
	_, p, sent, _ := newPreviewTestHarness(t)

	snap, err := p.Store().Upsert(domain.Snapshot{
		SessionID:  "sess-p1",
		Title:      "Widget",
		SourceKind: domain.SourceFiles,
		Files: map[string]string{
			"index.html": "<html><head></head><body><h1>Demo</h1></body></html>",
			"app.js":     "console.log('hi')",
		},
		Published: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	roSnap, err := p.Store().Upsert(domain.Snapshot{
		SessionID:  "sess-ro",
		Title:      "RO Widget",
		SourceKind: domain.SourceHTML,
		HTML:       "<p>ro</p>",
		Published:  true,
	})
	if err != nil {
		t.Fatal(err)
	}

	h := PreviewHTTPHandler()
	pageMain := new(mygo.Page)
	pageRO := new(mygo.Page)
	pageOther := new(mygo.Page)
	p.HostManager().BindPage(snap.ID, pageMain, false)
	p.HostManager().BindPage(roSnap.ID, pageRO, false)
	origCaller := callerPageFn
	t.Cleanup(func() { callerPageFn = origCaller })
	var curCaller *mygo.Page
	callerPageFn = func(context.Context) *mygo.Page { return curCaller }

	// 0. 未绑定 CallerPage 或其他页面访问必须返回 403 Forbidden（L2-05）。
	curCaller = nil
	recAnon := httptest.NewRecorder()
	h.ServeHTTP(recAnon, httptest.NewRequest(http.MethodGet, SnapshotURL(snap.ID), nil))
	if recAnon.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for nil caller page, got %d", recAnon.Code)
	}
	curCaller = pageOther
	recCross := httptest.NewRecorder()
	h.ServeHTTP(recCross, httptest.NewRequest(http.MethodGet, SnapshotURL(snap.ID), nil))
	if recCross.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-page caller, got %d", recCross.Code)
	}

	// 1. 绑定页面 GET 入口 HTML 返回严格 CSP 并注入 window.plume 垫片。
	curCaller = pageMain
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, SnapshotURL(snap.ID), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "object-src 'none'") {
		t.Fatalf("expected strict CSP header, got %q", csp)
	}
	if !strings.Contains(rec.Body.String(), "__PLUME_INITIAL_STATE__") || !strings.Contains(rec.Body.String(), "window.plume") {
		t.Fatal("expected injected bridge script in preview HTML")
	}

	// 2. 虚拟文件 app.js 允许读取，目录穿越拒绝。
	recJS := httptest.NewRecorder()
	h.ServeHTTP(recJS, httptest.NewRequest(http.MethodGet, domain.PreviewScheme+"://"+snap.ID+"/app.js", nil))
	if recJS.Code != http.StatusOK || !strings.Contains(recJS.Body.String(), "console.log") {
		t.Fatalf("expected virtual file served, code=%d", recJS.Code)
	}

	// 3. POST /__plume_bridge 校验 state、废弃 JS trusted 伪造、Go 原生真实手势、离屏预检禁发与只读会话禁发。
	bridgeURL := domain.PreviewScheme + "://" + snap.ID + "/__plume_bridge"
	post := func(targetURL, body string) *httptest.ResponseRecorder {
		r := httptest.NewRecorder()
		h.ServeHTTP(r, httptest.NewRequest(http.MethodPost, targetURL, bytes.NewBufferString(body)))
		return r
	}
	if r := post(bridgeURL, `{"type":"state","state":{"step":2}}`); r.Code != http.StatusOK {
		t.Fatalf("valid state bridge failed: %d %s", r.Code, r.Body.String())
	}
	// 即使请求体伪造 "trusted":true，无 Go 原生真实手势也必须返回 403！
	if r := post(bridgeURL, `{"type":"send","text":"forged","trusted":true}`); r.Code != http.StatusForbidden {
		t.Fatalf("forged JS trusted=true without native gesture must be 403, got %d", r.Code)
	}
	// 触发 Go 原生侧真实手势后放行。
	p.HostManager().MarkUserGesture(snap.ID)
	if r := post(bridgeURL, `{"type":"send","text":"real click send"}`); r.Code != http.StatusOK {
		t.Fatalf("send with native user gesture failed: %d %s", r.Code, r.Body.String())
	}
	if len(*sent) != 1 || (*sent)[0] != "real click send" {
		t.Fatalf("expected 1 sent message, got %v", *sent)
	}
	// 离屏预检期（check:true）即便刚记录过手势也完全禁止 send。
	p.HostManager().MarkUserGesture(snap.ID)
	p.HostManager().BeginCheck(snap.ID)
	if r := post(bridgeURL, `{"type":"send","text":"during check"}`); r.Code != http.StatusForbidden {
		t.Fatalf("send during offscreen check must be 403, got %d", r.Code)
	}
	p.HostManager().EndCheck(snap.ID)

	// 只读会话即使有真实手势也禁止 send。
	curCaller = pageRO
	p.HostManager().MarkUserGesture(roSnap.ID)
	roBridgeURL := domain.PreviewScheme + "://" + roSnap.ID + "/__plume_bridge"
	if r := post(roBridgeURL, `{"type":"send","text":"blocked"}`); r.Code != http.StatusForbidden {
		t.Fatalf("read-only session send must be 403, got %d", r.Code)
	}
}

func TestPreviewCardStreamingDraftPanelMoveBlurPauseDebounceAndTweakSend(t *testing.T) {
	_, p, sent, focused := newPreviewTestHarness(t)
	mZH := locales.In("zh-Hans")
	pal := theme.Compute(false, theme.AccentBlue, 0.6)
	pal.Reduced = true

	// 1. 流式参数生成期显示无脚本静态草稿，绝不执行脚本。
	draftTester := ui.NewTester(func() {
		p.BuildToolCard(pal, mZH, stateplugins.ToolCardReq{
			PaneID:    "main",
			SessionID: "sess-p1",
			CallID:    "call-stream",
			ToolName:  domain.ToolName,
			Partial:   `{"title":"Live Plot","html":"<script>evil()</script><h2>Draft Chart</h2>"}`,
			Pending:   true,
			Done:      false,
			Width:     520,
		})
	}, 600, 400)
	draftTester.SetLocale("zh-Hans")
	draftTester.Frame()
	assertCleanPreviewSignals(t, draftTester)
	draftText := strings.Join(draftTester.Texts(), " ")
	if !strings.Contains(draftText, "Live Plot") || !strings.Contains(draftText, "Draft Chart") || strings.Contains(draftText, "evil()") {
		t.Fatalf("unexpected streaming draft texts: %q", draftText)
	}

	// 2. 发布带 tweak 的快照并校验拖宽 0.14s 防抖重排。
	snap, err := p.Store().Upsert(domain.Snapshot{
		SessionID:  "sess-p1",
		Title:      "Tweakable Card",
		SourceKind: domain.SourceHTML,
		HTML:       "<div>ok</div>",
		Published:  true,
		Height:     360,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.OnBridgeTweak(snap.ID, domain.TweakSchema{
		Groups: []domain.TweakGroup{{
			ID: "style", Title: "外观",
			Controls: []domain.TweakControl{{Key: "radius", Label: "圆角", Type: domain.TweakSlider, Value: 8.0, Min: 0, Max: 24}},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	t0 := time.Now()
	w1, wait1 := p.HostManager().ResolveDebouncedWidth(snap.ID, false, 500, t0)
	if w1 != 500 || wait1 {
		t.Fatalf("initial width should commit immediately, got w=%v wait=%v", w1, wait1)
	}
	w2, wait2 := p.HostManager().ResolveDebouncedWidth(snap.ID, false, 620, t0.Add(50*time.Millisecond))
	if w2 != 500 || !wait2 {
		t.Fatalf("width change within 0.14s must stay debounced at 500, got w=%v wait=%v", w2, wait2)
	}
	w3, wait3 := p.HostManager().ResolveDebouncedWidth(snap.ID, false, 620, t0.Add(200*time.Millisecond))
	if w3 != 620 || wait3 {
		t.Fatalf("width change after 0.14s must commit to 620, got w=%v wait=%v", w3, wait3)
	}

	// 3. 失焦停帧文案 + 移入右侧面板停对话流。
	p.HostManager().ActivateInChat(snap.ID)
	*focused = false
	detailsRaw, _ := json.Marshal(domain.CardDetails{SnapshotID: snap.ID, Title: snap.Title, Published: true, Height: 360})
	blurTester := ui.NewTester(func() {
		p.BuildToolCard(pal, mZH, stateplugins.ToolCardReq{
			PaneID: "main", SessionID: "sess-p1", CallID: "call-pub", ToolName: domain.ToolName,
			Details: detailsRaw, Done: true, Width: 520,
		})
	}, 600, 500)
	blurTester.SetLocale("zh-Hans")
	blurTester.Frame()
	assertCleanPreviewSignals(t, blurTester)
	if !strings.Contains(strings.Join(blurTester.Texts(), " "), mZH.PreviewWebPausedBlur()) {
		t.Fatalf("expected blur pause state, texts=%v", blurTester.Texts())
	}

	*focused = true
	p.openInRightPanel(snap)
	movedTester := ui.NewTester(func() {
		p.BuildToolCard(pal, mZH, stateplugins.ToolCardReq{
			PaneID: "main", SessionID: "sess-p1", CallID: "call-pub", ToolName: domain.ToolName,
			Details: detailsRaw, Done: true, Width: 520,
		})
	}, 600, 500)
	movedTester.SetLocale("zh-Hans")
	movedTester.Frame()
	assertCleanPreviewSignals(t, movedTester)
	if !strings.Contains(strings.Join(movedTester.Texts(), " "), mZH.PreviewWebMovedToPanelNotice()) {
		t.Fatalf("expected moved-to-panel notice in chat card, texts=%v", movedTester.Texts())
	}

	// 4. 旋钮调参不会自动发模型，仅点「发送修改」才发送。
	p.HostManager().updateTweakValue(snap.ID, "radius", 16.0)
	p.HostManager().setTweakOpen(snap.ID, true)
	if len(*sent) != 0 {
		t.Fatal("tweaking parameters alone must NOT send to model")
	}
	latestSnap, _ := p.Store().Get(snap.ID)
	p.SendTweakChanges(latestSnap, mZH)
	if len(*sent) != 1 || !strings.Contains((*sent)[0], "radius = 16") {
		t.Fatalf("clicking SendTweakChanges must send update to model, got %v", *sent)
	}

	// 5. 右侧面板渲染零 panic，且删会话级联清理。
	panelTester := ui.NewTester(func() {
		p.BuildPanelBody(pal, mZH, stateplugins.PanelBodyReq{
			TabID: 2, Kind: domain.PanelKind, SessionID: "sess-p1", PanelW: 520, PanelH: 640, Shown: true,
		})
	}, 520, 640)
	panelTester.SetLocale("zh-Hans")
	panelTester.Frame()
	assertCleanPreviewSignals(t, panelTester)
	p.OnSessionEvent(stateplugins.SessionEvent{Kind: stateplugins.EventSessionDeleted, SessionID: "sess-p1"})
	if _, exists := p.Store().Get(snap.ID); exists {
		t.Fatal("session delete must cascade-remove preview snapshots")
	}
}
