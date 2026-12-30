// plugin_tsx_primitives_test.go 验证外部 TSX 窗格/请求卡/工具流的跨插件归属隔离、单 paneID 卸载与零 OwnedWrites、
// 模型目录与 Markdown/session:// 链接分流，以及 SQLite 在途查库去重与瞬态缺失重试。
package shell

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/pluginui"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

func bindTestShellTheme() {
	pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
	theme.Bind(
		pal,
		theme.AttachPointerCursor(ui.NewSignal(true)),
		markdownstyle.Attach(markdownstyle.StaticReader(markdownstyle.DefaultProfile())),
	)
}

func TestTSXChatPaneTurnToolsAndRequestsRejectForeignSessions(t *testing.T) {
	const (
		pluginID   = "com.plumeai.orch"
		otherID    = "com.plumeai.other"
		surfaceID  = "ext:com.plumeai.orch:page"
		ownSID     = "sess-own-1"
		userSID    = "sess-user-1"
		otherSID   = "sess-other-1"
		archivedID = "sess-arch-1"
	)
	a := newApp(t.TempDir(), nil, prefs.DefaultPreferences(), func(fn func()) { fn() })
	t.Cleanup(a.close)

	a.InsertSessionSummary(session.Summary{ID: ownSID, Title: "Own", Owner: pluginID}, len(a.Sessions))
	a.InsertSessionSummary(session.Summary{ID: userSID, Title: "User", Owner: ""}, len(a.Sessions))
	a.InsertSessionSummary(session.Summary{ID: otherSID, Title: "Other", Owner: otherID}, len(a.Sessions))
	a.InsertSessionSummary(session.Summary{ID: archivedID, Title: "Archived", Owner: pluginID, Archived: true}, len(a.Sessions))

	// 为全部 4 个会话准备工具调用与待审批记录，验证越权会话完全不可绑定/不可展示/不可认领。
	now := time.Now()
	nowMs := now.UnixMilli()
	for _, sid := range []string{ownSID, userSID, otherSID, archivedID} {
		v, _ := a.EnsureSessionView(sid)
		v.Messages = append(v.Messages, &statetranscript.ChatMessage{
			Id:        1,
			Done:      true,
			CreatedAt: now,
			ToolCalls: []*statetranscript.ToolCallEntry{{
				Id:    "call-" + sid,
				Name:  "read_file",
				Input: json.RawMessage(`{"path":"` + sid + `.go"}`),
				Done:  true,
			}},
		})
		a.AgentRuntime.Approvals = append(a.AgentRuntime.Approvals, &state.PendingApproval{
			Kind: statewf.RequestKindApproval,
			Req: agent.ApprovalRequest{
				ID:        "ap-" + sid,
				SessionID: sid,
				Title:     "Run " + sid,
				ToolName:  "bash",
			},
			RespCh:    make(chan agent.ApprovalDecision, 1),
			ExpiresAt: now.Add(time.Hour),
		})
	}
	a.BumpApprovals()

	extUI := pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{})
	hooks := a.bindTSXChatPane(extUI, func(fn func()) { t.Cleanup(fn) })

	// 1. DraftPrompt / SendPrompt 严禁写入他人、普通用户或已归档会话。
	for _, forbidden := range []string{userSID, otherSID, archivedID, "missing-404"} {
		if hooks.DraftPrompt(pluginID, surfaceID, forbidden, "inject") {
			t.Fatalf("DraftPrompt must reject unauthorized session %q", forbidden)
		}
		if hooks.SendPrompt(pluginID, surfaceID, forbidden, "inject") {
			t.Fatalf("SendPrompt must reject unauthorized session %q", forbidden)
		}
	}

	// 2. PlumeChatPane、PlumeTurnTools、PlumeRequests 对越权/归档会话全部 fail-closed。
	reqVisible := ui.NewSignal(true)
	reqTargets := ui.NewSignalFunc([]string{userSID, otherSID, archivedID}, slices.Equal)
	paneTarget := ui.NewSignal(userSID)
	toolTarget := ui.NewSignal(otherSID)

	tt := ui.NewTester(func() {
		bindTestShellTheme()
		ui.Column().Children(func() {
			ui.DynamicOn(paneTarget.Get, func(sid string) {
				hooks.Build(pluginID, surfaceID, pluginui.TSXChatPaneOptions{
					PaneID:         "sec-pane",
					SessionID:      sid,
					ClaimApprovals: false,
				})
			})
			ui.DynamicOn(toolTarget.Get, func(sid string) {
				hooks.BuildTurnTools(pluginID, surfaceID, pluginui.TSXTurnToolsOptions{
					Key:       "sec-tools",
					SessionID: sid,
					FromMs:    nowMs - 1000,
					ToMs:      nowMs + 1000,
				})
			})
			hooks.BuildRequests(pluginID, surfaceID, pluginui.TSXRequestsOptions{
				Key:        "sec-reqs",
				SessionIDs: reqTargets.Get,
				Visible:    reqVisible.Get,
			})
		})
	}, 640, 480)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	claims := a.RT.Collab.ApprovalClaims
	if len(a.Composer.VisibleChildPanes) != 0 {
		t.Fatalf("foreign user session must not mount child pane, got %d", len(a.Composer.VisibleChildPanes))
	}
	for _, forbidden := range []string{userSID, otherSID, archivedID} {
		if claims.IsClaimed(forbidden) {
			t.Fatalf("PlumeRequests must fail-closed on unauthorized session %q", forbidden)
		}
	}
	if tt.HasText(otherSID + ".go") {
		t.Fatalf("PlumeTurnTools must fail-closed on unauthorized session, texts=%v", tt.Texts())
	}

	// 切换至归属会话 ownSID：PlumeChatPane 正常绑定，PlumeRequests 认领并抑制主舞台，隐藏态切回后主舞台恢复承接。
	paneTarget.Set(ownSID)
	toolTarget.Set(ownSID)
	reqTargets.Set([]string{ownSID, otherSID, userSID, archivedID})
	tt.Frame()
	tt.Frame()

	if len(a.Composer.VisibleChildPanes) != 1 || a.Composer.VisibleChildPanes[0].SessionID != ownSID {
		t.Fatalf("expected own session pane mounted, got %+v", a.Composer.VisibleChildPanes)
	}
	if !claims.IsClaimed(ownSID) {
		t.Fatal("expected PlumeRequests to claim own session approval and suppress main stage")
	}
	if claims.IsClaimed(otherSID) || claims.IsClaimed(userSID) || claims.IsClaimed(archivedID) {
		t.Fatal("PlumeRequests must only claim owned non-archived session IDs from mixed list")
	}

	// PageKeepAlive 隐藏态（Visible=false）自动释放认领，主舞台重新恢复承接。
	reqVisible.Set(false)
	tt.Frame()
	tt.Frame()
	if claims.IsClaimed(ownSID) {
		t.Fatal("expected PlumeRequests to release approval claim when Visible=false")
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("unexpected OwnedWrites in security isolation test: %v", ow)
	}
}

func TestTSXChatPanePerPaneUnmountIsolationAndZeroOwnedWrites(t *testing.T) {
	const (
		pluginID  = "com.plumeai.multi"
		surfaceID = "ext:com.plumeai.multi:page"
		sessA     = "sess-a"
		sessB     = "sess-b"
		foreignID = "sess-foreign"
	)
	a := newApp(t.TempDir(), nil, prefs.DefaultPreferences(), func(fn func()) { fn() })
	t.Cleanup(a.close)

	a.InsertSessionSummary(session.Summary{ID: sessA, Title: "Agent A", Owner: pluginID}, len(a.Sessions))
	a.InsertSessionSummary(session.Summary{ID: sessB, Title: "Agent B", Owner: pluginID}, len(a.Sessions))
	a.InsertSessionSummary(session.Summary{ID: foreignID, Title: "Foreign", Owner: ""}, len(a.Sessions))

	extUI := pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{})
	hooks := a.bindTSXChatPane(extUI, func(fn func()) { t.Cleanup(fn) })

	showA := ui.NewSignal(true)
	showB := ui.NewSignal(true)
	paneASID := ui.NewSignal(foreignID)

	tt := ui.NewTester(func() {
		bindTestShellTheme()
		ui.Column().Children(func() {
			ui.Show(showA.Get, func() {
				ui.OnCleanup(func() { hooks.ReleasePane(pluginID, surfaceID, "pane-A") })
				ui.DynamicOn(paneASID.Get, func(sid string) {
					hooks.Build(pluginID, surfaceID, pluginui.TSXChatPaneOptions{
						PaneID:         "pane-A",
						SessionID:      sid,
						ClaimApprovals: true,
					})
				})
			})
			ui.Show(showB.Get, func() {
				ui.OnCleanup(func() { hooks.ReleasePane(pluginID, surfaceID, "pane-B") })
				hooks.Build(pluginID, surfaceID, pluginui.TSXChatPaneOptions{
					PaneID:         "pane-B",
					SessionID:      sessB,
					ClaimApprovals: true,
				})
			})
		})
	}, 640, 480)
	defer tt.Close()

	// 先对 pane-A 传入非法会话排队延迟释放，在 Post 执行前立即改绑至归属会话 sessA：不得误杀新绑定的 sessA。
	tt.Frame()
	paneASID.Set(sessA)
	tt.Frame()
	tt.Frame()

	claims := a.RT.Collab.ApprovalClaims
	if len(a.Composer.VisibleChildPanes) != 2 {
		t.Fatalf("expected 2 sibling panes active after pane-A rebind to sessA, got %d", len(a.Composer.VisibleChildPanes))
	}
	if !claims.IsClaimed(sessA) || !claims.IsClaimed(sessB) {
		t.Fatal("expected both sibling panes claiming approvals for their own sessions")
	}

	// 卸载 pane-A 时仅释放 pane-A，绝不互杀同表面兄弟窗格 pane-B。
	showA.Set(false)
	tt.Frame()
	tt.Frame()
	if len(a.Composer.VisibleChildPanes) != 1 || a.Composer.VisibleChildPanes[0].SessionID != sessB {
		t.Fatalf("unmounting pane-A must keep sibling pane-B intact, got %+v", a.Composer.VisibleChildPanes)
	}
	if claims.IsClaimed(sessA) {
		t.Fatal("expected unmounted pane-A approval claim released")
	}
	if !claims.IsClaimed(sessB) {
		t.Fatal("expected sibling pane-B approval claim preserved after pane-A unmount")
	}

	// 表面关闭时统一释放剩余窗格。
	showB.Set(false)
	tt.Frame()
	hooks.ReleaseSurface(pluginID, surfaceID)
	if len(a.Composer.VisibleChildPanes) != 0 {
		t.Fatalf("expected 0 child panes after ReleaseSurface, got %d", len(a.Composer.VisibleChildPanes))
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("expected zero OwnedWrites across sibling lifecycle, got %v", ow)
	}
}

func TestTSXModelCatalogAndMarkdownSessionLinkRouting(t *testing.T) {
	const (
		orchID   = "com.plumeai.orch"
		orchPage = "board"
		plainID  = "com.plumeai.plain"
	)
	a := newApp(t.TempDir(), nil, prefs.DefaultPreferences(), func(fn func()) { fn() })
	t.Cleanup(a.close)

	a.Models = []pane.ComposerModel{
		{
			Id:               "gpt-5",
			ModelID:          "gpt-5",
			Name:             "GPT-5",
			Provider:         "OpenAI",
			SupportsThinking: true,
			ThinkingOptions:  []llm.ThinkingOption{{ID: "low", Label: "Low"}, {ID: "high", Label: "High"}},
		},
		{
			Id:       "claude-code",
			ModelID:  "claude-code",
			Name:     "Claude Code",
			Provider: "Harness",
			AgentID:  "claude-code",
		},
	}
	a.Prefs.SetModel("gpt-5")
	a.Prefs.SetThinkingEffort("high")

	slots := []pluginui.ExternalSlotEntry{
		{
			PluginID: orchID, Generation: "g1", Origin: "local",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotPage, ID: orchPage, Title: "Board",
				Presentation: pluginapi.PresentationTSX, Entry: "ui/Board.tsx",
				HandlesOwnedSessionLinks: true,
			},
		},
		{
			PluginID: plainID, Generation: "g1", Origin: "local",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotPage, ID: "home", Title: "Home",
				Presentation: pluginapi.PresentationTSX, Entry: "ui/Home.tsx",
			},
		},
	}
	a.extUI = pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{
		Manager:   a.pluginUIMgr,
		Surfaces:  a.PluginSurfaces,
		CatalogFn: func() []pluginui.ExternalSlotEntry { return slots },
	})

	wsDir := t.TempDir()
	noteFile := filepath.Join(wsDir, "README.md")
	if err := os.WriteFile(noteFile, []byte("# Hello"), 0o600); err != nil {
		t.Fatalf("write README.md: %v", err)
	}

	topSess := session.Summary{ID: "sess-top", Title: "Top Chat"}
	orchSess := session.Summary{ID: "sess-orch", Title: "Orch Standalone", Owner: orchID, CWD: wsDir}
	plainSess := session.Summary{ID: "sess-plain", Title: "Plain Standalone", Owner: plainID}
	archSess := session.Summary{ID: "sess-arch", Title: "Archived", Archived: true}
	childSess := session.Summary{ID: "sess-child", Title: "Subtask", ParentSessionID: "sess-top"}
	for _, sum := range []session.Summary{topSess, orchSess, plainSess, archSess, childSess} {
		a.InsertSessionSummary(sum, len(a.Sessions))
	}

	hooks := a.bindTSXChatPane(a.extUI, func(fn func()) { t.Cleanup(fn) })

	// 1. ModelCatalog 暴露完整模型选项与默认模型/思考档位。
	cat := hooks.ModelCatalog()
	if cat.DefaultModel != "gpt-5" || cat.DefaultEffort != "high" || len(cat.Models) != 2 {
		t.Fatalf("unexpected ModelCatalog snapshot: %+v", cat)
	}

	// 2. OpenSessionLink 按 SessionKind 精确分流，绝不把独立插件会话强开进主舞台。
	hooks.OpenSessionLink(topSess.ID)
	if a.ActiveSessionID() != topSess.ID {
		t.Fatalf("expected top session opened in main stage, active=%q", a.ActiveSessionID())
	}
	hooks.OpenSessionLink(orchSess.ID)
	wantPage := "ext:" + orchID + ":" + orchPage
	if got := a.actions.ResolveActiveRailPageID(); got != wantPage {
		t.Fatalf("expected standalone session routed to owning rail page %q, got %q", wantPage, got)
	}
	if a.ActiveSessionID() == orchSess.ID {
		t.Fatal("standalone hidden session must never leak into main chat stage Active")
	}
	a.actions.OpenRailPage("")
	for _, refused := range []string{plainSess.ID, archSess.ID, childSess.ID} {
		hooks.OpenSessionLink(refused)
		if a.ActiveSessionID() == refused {
			t.Fatalf("OpenSessionLink must reject session %q from opening in main stage", refused)
		}
	}

	// 3. BuildMarkdown 渲染 session:// 实时标题、安全外链与图片预览回调。
	var openedExternal []string
	var openedImage string
	a.chat.markdown.OpenDocumentMarkdownImageLightbox = func(_, _, imgURL, alt string) {
		openedImage = imgURL + "|" + alt
	}
	hooks.OpenMarkdownImage("https://example.com/pic.png", "Diagram")
	if openedImage != "https://example.com/pic.png|Diagram" {
		t.Fatalf("expected OpenMarkdownImage forwarded to host lightbox, got %q", openedImage)
	}

	mdSrc := "[Placeholder](session://sess-top) [Ext](https://example.com/doc) [Bad](mailto:a@b.com)"
	tt := ui.NewTester(func() {
		bindTestShellTheme()
		hooks.BuildMarkdown(orchID, "surf-md", pluginui.TSXMarkdownOptions{
			Key:       "md-1",
			SessionID: orchSess.ID,
			Source:    func() string { return mdSrc },
			OnLink:    func(dest string) { openedExternal = append(openedExternal, dest) },
		})
	}, 640, 320)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("Top Chat") {
		t.Fatalf("expected session:// link rendered with live title 'Top Chat', texts=%v", tt.Texts())
	}
	if aLink, ok := tt.AccessByRole(ui.RoleLink, "Ext"); ok {
		tt.ClickAt(ui.Point{X: aLink.Bounds.X + aLink.Bounds.W/2, Y: aLink.Bounds.Y + aLink.Bounds.H/2})
		tt.Frame()
	}
	if len(openedExternal) != 1 || openedExternal[0] != "https://example.com/doc" {
		t.Fatalf("expected external https link routed through plugin OnLink guard, got %v", openedExternal)
	}
}

func TestTSXSessionStoreLookupRetriesAfterTransientMiss(t *testing.T) {
	const (
		pluginID  = "com.plumeai.retry"
		surfaceID = "ext:com.plumeai.retry:page"
		paneID    = "pane-retry"
	)
	store, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	uiQueue := make(chan func(), 64)
	drainUI := func() {
		for {
			select {
			case fn := <-uiQueue:
				fn()
			default:
				return
			}
		}
	}
	a := newApp(t.TempDir(), store, prefs.DefaultPreferences(), func(fn func()) {
		uiQueue <- fn
	})
	t.Cleanup(func() {
		drainUI()
		a.close()
	})

	extUI := pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{})
	hooks := a.bindTSXChatPane(extUI, func(fn func()) { t.Cleanup(fn) })

	// 先查询一个尚未存在的 ID，再将真实 ID 写入并在触发重试后成功补载。
	targetSID := ui.NewSignal("sess-not-yet-created")
	tt := ui.NewTester(func() {
		bindTestShellTheme()
		ui.DynamicOn(targetSID.Get, func(sid string) {
			hooks.Build(pluginID, surfaceID, pluginui.TSXChatPaneOptions{
				PaneID:    paneID,
				SessionID: sid,
			})
		})
	}, 520, 320)
	defer tt.Close()

	// 首次查库未命中：纯在途去重在查库结束后必须释放 key，不能永久负缓存锁死。
	tt.Frame()
	drainUI()
	tt.Frame()
	time.Sleep(40 * time.Millisecond)
	drainUI()

	created, err := store.CreateWithOptions(context.Background(), session.CreateOptions{
		Title: "Delayed Created",
		Owner: pluginID,
	})
	if err != nil {
		t.Fatalf("create session in store: %v", err)
	}

	// 切换到刚落盘但尚未进入内存 a.Sessions 的真实 ID，验证从 SQLite 补载并绑定成功。
	targetSID.Set(created.ID)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		drainUI()
		tt.Frame()
		if len(a.Composer.VisibleChildPanes) == 1 && a.Composer.VisibleChildPanes[0].SessionID == created.ID {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if len(a.Composer.VisibleChildPanes) != 1 || a.Composer.VisibleChildPanes[0].SessionID != created.ID {
		t.Fatalf("expected session hydrated from store and bound, panes=%+v", a.Composer.VisibleChildPanes)
	}

	// 模拟删除内存缓存、再切走切回同一 ID，确认可再次从 SQLite 查回不受负缓存锁死。
	a.Sessions = nil
	delete(a.Views, created.ID)
	a.SidebarSignals().BumpSessions()
	targetSID.Set("sess-not-yet-created")
	drainUI()
	tt.Frame()
	targetSID.Set(created.ID)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		drainUI()
		tt.Frame()
		if _, ok := a.FindSession(created.ID); ok {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if _, ok := a.FindSession(created.ID); !ok {
		t.Fatalf("expected repeated lookup of %q to succeed without permanent negative cache lockup", created.ID)
	}
}
