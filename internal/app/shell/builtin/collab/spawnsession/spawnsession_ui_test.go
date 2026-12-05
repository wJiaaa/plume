// spawnsession_ui_test.go 使用 ui.NewTester 无头真渲染验证 SpawnCard（含 inherited 禁点与 Worktree 开关）、
// HandOffCard、OfferBar、HandedOffStrip、环境卡片「关联会话」、offers 设置持久化、热停用退场与明暗双主题。
package spawnsession

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/spawnsession"
	"plume/internal/ui/tokens/theme"
)

type memPrefStore struct {
	mu  sync.Mutex
	raw []byte
}

func (m *memPrefStore) Load(dst any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.raw) == 0 {
		return nil
	}
	return json.Unmarshal(m.raw, dst)
}

func (m *memPrefStore) Save(src any) error {
	b, err := json.Marshal(src)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.raw = b
	m.mu.Unlock()
	return nil
}

type stubHostCtx struct {
	mu        sync.Mutex
	prefs     *memPrefStore
	opened    []string
	toasts    []string
	repaint   int
	repaintCh chan struct{}
}

func (h *stubHostCtx) Context() context.Context            { return context.Background() }
func (h *stubHostCtx) PluginID() string                    { return domain.PluginID }
func (h *stubHostCtx) Prefs() stateplugins.PluginPrefStore { return h.prefs }
func (h *stubHostCtx) DataDir() string                     { return "" }
func (h *stubHostCtx) IsPluginEnabled(string) bool         { return true }
func (h *stubHostCtx) EmitEvent(stateplugins.SessionEvent) {}
func (h *stubHostCtx) RegisterAgentTool(agent.Tool)        {}
func (h *stubHostCtx) RegisterAgentHook(agent.Hook)        {}
func (h *stubHostCtx) RequestRepaint() {
	h.mu.Lock()
	h.repaint++
	ch := h.repaintCh
	h.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
func (h *stubHostCtx) NotifyToast(text string, _ bool) {
	h.mu.Lock()
	h.toasts = append(h.toasts, text)
	h.mu.Unlock()
}
func (h *stubHostCtx) OpenSession(sessionID string, _ stateplugins.OpenSessionOptions) {
	h.mu.Lock()
	h.opened = append(h.opened, sessionID)
	h.mu.Unlock()
}
func (h *stubHostCtx) openedCopy() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.opened...)
}

type uiTestHarness struct {
	app           *state.App
	reg           *stateplugins.Registry
	plugin        *Plugin
	hostCtx       *stubHostCtx
	origin        session.Summary
	startedTurns  []string
	startedModels []string
	wtInits       int
	archivedIDs   []string
	mu            sync.Mutex
}

func newUITestHarness(t *testing.T, cwd string) *uiTestHarness {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if cwd == "" {
		cwd = t.TempDir()
	}
	origin, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-ui", CWD: cwd, Title: "Main Chat", Model: "p/alpha", ThinkingEffort: "medium",
	})
	if err != nil {
		t.Fatal(err)
	}
	reg := stateplugins.NewRegistry()
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dir, Store: store})
	rt.Plugins = reg
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{
		RT:        rt,
		DataDir:   dir,
		CurrentID: origin.ID,
		Models: []state.ComposerModel{
			{Id: "p/alpha", ProviderID: "p", ModelID: "alpha", Name: "Model Alpha"},
			{Id: "p/beta", ProviderID: "p", ModelID: "beta", Name: "Model Beta"},
		},
		ModelIdx: 0,
		Sessions: []session.Summary{origin},
		Views: map[string]*state.SessionView{
			origin.ID: {Id: origin.ID, GroupExpanded: map[string]bool{}},
		},
	}
	a.Prefs.ReduceMotion = "on"

	h := &uiTestHarness{
		app:     a,
		reg:     reg,
		hostCtx: &stubHostCtx{prefs: &memPrefStore{}, repaintCh: make(chan struct{}, 32)},
		origin:  origin,
	}
	plg := New(a, &Host{
		StartTurn: func(view *state.SessionView, _ string, _ []llm.Content, _ bool, model state.ComposerModel, _ ...llm.FileAttachment) {
			h.mu.Lock()
			h.startedTurns = append(h.startedTurns, view.Id)
			h.startedModels = append(h.startedModels, model.Id)
			h.mu.Unlock()
		},
		RunWorktreeInit: func(_ context.Context, _ corescripts.WorktreeInitRequest) (corescripts.WorktreeInitOutcome, error) {
			h.mu.Lock()
			h.wtInits++
			h.mu.Unlock()
			return corescripts.WorktreeInitOutcome{Started: true}, nil
		},
		SetSessionArchived: func(id string, archived bool) {
			if archived {
				_, _ = store.SetArchived(context.Background(), id, true)
				h.mu.Lock()
				h.archivedIDs = append(h.archivedIDs, id)
				h.mu.Unlock()
			}
		},
	})
	fixedNow := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	plg.SetClock(func() time.Time { return fixedNow })
	h.plugin = plg

	if err := reg.Register(plg); err != nil {
		t.Fatal(err)
	}
	if err := reg.ActivateAll(func(string) stateplugins.HostContext { return h.hostCtx }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reg.ShutdownAll(context.Background()) })
	return h
}

func TestSpawnCardPendingWorktreeInheritedAndHandOffCard(t *testing.T) {
	repoDir := initTempGitRepoUI(t)
	h := newUITestHarness(t, repoDir)
	m := locales.In("zh-Hans")

	pendingDet, _ := json.Marshal(domain.SpawnToolDetails{
		ProposalID: "call-prop-1", Initiation: domain.InitiationOwnInitiative,
		Title: "拆出日志重构", Summary: "在独立 worktree 里完成日志清理",
		Prompt: "refactor logger", OriginSessionID: h.origin.ID,
		CreatedAt: h.plugin.Service().Now().UnixMilli(), Status: string(domain.ProposalPending),
	})
	pendingReq := stateplugins.ToolCardReq{
		SessionID: h.origin.ID, CallID: "call-prop-1", ToolName: domain.ToolSpawnSession,
		Input:   json.RawMessage(`{"initiation":"own_initiative","title":"拆出日志重构","prompt":"refactor logger"}`),
		Details: pendingDet, Done: true,
	}

	// 1. 构造一条从原会话继承来的旧建议卡（OriginSessionID != current）。
	forked, err := h.app.RT.Store.CreateWithOptions(context.Background(), session.CreateOptions{
		CWD: repoDir, ForkedFrom: h.origin.ID, Title: "Forked Child",
	})
	if err != nil {
		t.Fatal(err)
	}
	h.app.Sessions = append(h.app.Sessions, forked)
	inheritedReq := stateplugins.ToolCardReq{
		SessionID: forked.ID, CallID: "call-inherited", ToolName: domain.ToolSpawnSession,
		Input:   json.RawMessage(`{"initiation":"own_initiative","title":"旧对话里的提议"}`),
		Details: pendingDet, Done: true,
	}

	// 2. 构造 HandOffCard 指向一个在跑的移交会话。
	handedChild, err := h.app.RT.Store.CreateWithOptions(context.Background(), session.CreateOptions{
		CWD: repoDir, Title: "移交执行会话",
		SpawnedFrom: &session.SpawnedFromInfo{SessionID: h.origin.ID, ToolCallID: "call-ho-1", ReportBack: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.app.Sessions = append(h.app.Sessions, handedChild)
	h.app.Views[handedChild.ID] = &state.SessionView{Id: handedChild.ID, Cancel: func() {}}
	hoDet, _ := json.Marshal(domain.HandOffToolDetails{
		Title: handedChild.Title, OriginSessionID: h.origin.ID, StartedSessionID: handedChild.ID,
	})
	hoReq := stateplugins.ToolCardReq{
		SessionID: h.origin.ID, CallID: "call-ho-1", ToolName: domain.ToolHandOffToSession,
		Details: hoDet, Done: true,
	}

	dark := false
	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(dark, ui.Hex("#339cff"), 0.6)
		p.Reduced = true
		ui.Column(c.Key("cards-root")).Fill().Padding(12).Gap(10).Background(p.Shell).Children(func() {
			h.plugin.BuildToolCard(c, p, m, pendingReq)
			h.plugin.BuildToolCard(c, p, m, inheritedReq)
			h.plugin.BuildToolCard(c, p, m, hoReq)
		})
	}, 720, 620)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	for _, want := range []string{"拆出日志重构", "Git Worktree 隔离", "在原对话里提的", "已移交至新会话", "移交执行会话", "运行中"} {
		if !tester.HasText(want) {
			t.Fatalf("expected text %q in %q", want, tester.Texts())
		}
	}

	// 切换 Git Worktree 开关 + 选择 Model Beta + 点击「开始」，应创建隔离 worktree 并切为紧凑已开启行。
	if err := tester.Click("Git Worktree 隔离"); err != nil {
		t.Fatalf("click worktree switch failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("模型"); err != nil {
		t.Fatalf("click model select failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("Model Beta"); err != nil {
		t.Fatalf("click Model Beta failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("开始"); err != nil {
		t.Fatalf("click Start failed: %v", err)
	}
	tester.Frame()

	h.mu.Lock()
	wtCalls, models := h.wtInits, append([]string(nil), h.startedModels...)
	h.mu.Unlock()
	if wtCalls != 1 || len(models) != 1 || models[0] != "p/beta" {
		t.Fatalf("expected worktree init + Model Beta launch, got wtInits=%d models=%v", wtCalls, models)
	}
	if !tester.HasText("已开启新会话") {
		t.Fatalf("started card should switch to compact opened row, texts=%q", tester.Texts())
	}

	// 点击 HandOffCard 应调用 OpenSession(handedChild.ID)。
	if err := tester.Click("移交执行会话"); err != nil {
		t.Fatalf("click HandOffCard failed: %v", err)
	}
	tester.Frame()
	opened := h.hostCtx.openedCopy()
	if len(opened) == 0 || opened[len(opened)-1] != handedChild.ID {
		t.Fatalf("clicking HandOffCard must open %s, got %v", handedChild.ID, opened)
	}

	// 明暗双主题切换渲染零 panic 且像素变化。
	lightPx := tester.Image().RGBAAt(4, 4)
	dark = true
	tester.Frame()
	darkPx := tester.Image().RGBAAt(4, 4)
	if lightPx == darkPx {
		t.Fatalf("expected light and dark background colors to differ: %v == %v", lightPx, darkPx)
	}
}

func TestOfferBarHandedOffStripEnvSectionSettingsAndDeactivate(t *testing.T) {
	h := newUITestHarness(t, "")
	m := locales.In("zh-Hans")
	now := h.plugin.Service().Now()

	// 1. 构造 2 个派生顶层会话：一个在跑，一个等审批（用于 HandedOffStrip 与环境卡片「关联会话」）。
	runChild, err := h.app.RT.Store.CreateWithOptions(context.Background(), session.CreateOptions{
		CWD: h.origin.CWD, Title: "跑单测会话",
		SpawnedFrom: &session.SpawnedFromInfo{SessionID: h.origin.ID, ToolCallID: "c-run", Name: "tester", ReportBack: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	runChild.CreatedAt = now.Add(-45 * time.Second).UnixMilli()
	waitChild, err := h.app.RT.Store.CreateWithOptions(context.Background(), session.CreateOptions{
		CWD: h.origin.CWD, Title: "数据库迁移",
		SpawnedFrom: &session.SpawnedFromInfo{SessionID: h.origin.ID, ToolCallID: "c-wait", Name: "migrator", ReportBack: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	waitChild.CreatedAt = now.Add(-3 * time.Minute).UnixMilli()
	h.app.Sessions = append(h.app.Sessions, runChild, waitChild)
	h.app.Views[runChild.ID] = &state.SessionView{Id: runChild.ID, Cancel: func() {}, LastToolSummary: "go test"}
	h.app.Views[waitChild.ID] = &state.SessionView{Id: waitChild.ID}
	h.app.Overlays.Approvals = append(h.app.Overlays.Approvals, &state.PendingApproval{
		Req: agent.ApprovalRequest{ID: "apr-1", SessionID: waitChild.ID, Title: "允许执行迁移"},
	})

	// 2. 挂起一个 initiation="offer" 请求。
	offerDone := make(chan domain.OfferDecision, 1)
	go func() {
		dec, _ := h.plugin.Service().AwaitOffer(context.Background(), domain.PendingOffer{
			ID: "offer-ui-1", SessionID: h.origin.ID, Title: "独立修样式", Summary: "另开会话专注调整样式",
		})
		offerDone <- dec
	}()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		if _, ok := h.plugin.Service().PendingOfferFor(h.origin.ID); ok {
			break
		}
		select {
		case <-h.hostCtx.repaintCh:
		case <-timer.C:
			t.Fatal("timed out waiting for pending offer")
		}
	}

	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(false, ui.Hex("#339cff"), 0.6)
		p.Reduced = true
		ui.Column(c.Key("strips-env-root")).Fill().Padding(12).Gap(10).Background(p.Shell).Children(func() {
			h.plugin.BuildComposerAbove(c, p, m, stateplugins.ComposerAboveReq{
				PaneID: "primary", SessionID: h.origin.ID, Width: 680, Focused: true,
			})
			secs := h.plugin.EnvironmentSections(stateplugins.EnvironmentSectionReq{
				SessionID: h.origin.ID, CWD: h.origin.CWD,
			}, m)
			for _, sec := range secs {
				ui.Text(c, sec.Label).FontSize(12).TextColor(p.Ink)
				if sec.Render != nil {
					sec.Render(c, p)
				}
			}
			h.plugin.BuildSettingsBody(c, p, m)
		})
	}, 720, 720)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	for _, want := range []string{"要另开一个会话吗？", "以后不再问", "就在这里做", "开新会话", "跑单测会话", "数据库迁移", "关联会话", "另开会话前先问我"} {
		if !tester.HasText(want) {
			t.Fatalf("expected %q in rendered UI, got %q", want, tester.Texts())
		}
	}

	// 验证环境分区元数据（ID=started-sessions, Order=40, Attention 非空）。
	secs := h.plugin.EnvironmentSections(stateplugins.EnvironmentSectionReq{SessionID: h.origin.ID}, m)
	if len(secs) != 1 || secs[0].ID != SectionStartedSessions || secs[0].Order != 40 || secs[0].Attention == "" {
		t.Fatalf("unexpected EnvironmentSections: %+v", secs)
	}

	// 选思考档位「高」并点击 OfferBar「开新会话」。
	if err := tester.Click("思考档位"); err != nil {
		t.Fatalf("click effort select failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("高"); err != nil {
		t.Fatalf("click high effort failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("开新会话"); err != nil {
		t.Fatalf("click Open new session failed: %v", err)
	}
	tester.Frame()
	select {
	case dec := <-offerDone:
		if dec.Action != domain.OfferAccept || dec.ThinkingEffort != "high" {
			t.Fatalf("expected OfferAccept with high effort, got %+v", dec)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("offer decision not delivered")
	}

	// 点击设置页「另开会话前先问我」开关并验证持久化到 Prefs。
	if !h.plugin.OffersEnabled() {
		t.Fatal("offers should default to true")
	}
	if err := tester.Click("开关：另开会话前先问我"); err != nil {
		t.Fatalf("click offers switch failed: %v", err)
	}
	tester.Frame()
	if h.plugin.OffersEnabled() {
		t.Fatal("toggling settings switch must disable offers")
	}
	// 用同一 PrefStore 重新激活新插件实例，验证持久化生效。
	reloaded := New(h.app, nil)
	if err := reloaded.Activate(h.hostCtx); err != nil {
		t.Fatal(err)
	}
	if reloaded.OffersEnabled() {
		t.Fatal("reloaded plugin must restore persisted offers=false")
	}

	// 验证 Cmd+K 条目与跳转。
	entries := h.plugin.CmdKEntries(h.origin.ID, m)
	if len(entries) < 3 {
		t.Fatalf("expected view-linked + 2 session entries in CmdK, got %d", len(entries))
	}
	entries[0].Run(nil)
	opened := h.hostCtx.openedCopy()
	if len(opened) == 0 || opened[len(opened)-1] != waitChild.ID {
		t.Fatalf("CmdK view-linked should prioritize waiting session %s, got %v", waitChild.ID, opened)
	}

	// 验证 SessionEventSubscriber：turn.finished 触发 400 字自动汇报入 CollabHub 以及延迟归档。
	wakeCh := make(chan string, 4)
	h.app.RT.CollabHub.Close()
	h.app.RT.CollabHub = delivery.NewCollabHub(delivery.CollabHubOptions{
		Window: 5 * time.Millisecond,
		OnWake: func(sid string, _ delivery.ReadyKind) {
			select {
			case wakeCh <- sid:
			default:
			}
		},
	})
	t.Cleanup(func() { h.app.RT.CollabHub.Close() })
	_ = h.app.RT.Store.Append(context.Background(), h.origin.ID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "tool_use", ID: "c-run", Name: domain.ToolSpawnSession}},
	})
	_ = h.app.RT.Store.Append(context.Background(), runChild.ID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "text", Text: strings.Repeat("报", 450)}},
	})
	h.app.RT.TurnCauses.SetCause(runChild.ID, delivery.TurnCause{By: delivery.CauseLaunch, SourceID: h.origin.ID})
	h.plugin.OnSessionEvent(stateplugins.SessionEvent{Kind: stateplugins.EventTurnStarted, SessionID: runChild.ID})
	h.plugin.Service().MarkPendingArchive(runChild.ID)
	h.plugin.OnSessionEvent(stateplugins.SessionEvent{
		Kind: stateplugins.EventTurnFinished, SessionID: runChild.ID, Outcome: "completed",
	})
	select {
	case woke := <-wakeCh:
		if woke != h.origin.ID {
			t.Fatalf("expected wake for %s, got %s", h.origin.ID, woke)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for 400-char spawned report wake")
	}
	batch, ok := h.app.RT.CollabHub.ConsumeBoundary(h.origin.ID, false, nil, false)
	if !ok || len(batch.Items) == 0 || batch.Items[0].Spawned == nil || len([]rune(batch.Items[0].Spawned.Body)) != delivery.ReportMaxChars {
		t.Fatalf("expected 400-char spawned report on turn.finished, got ok=%v batch=%+v", ok, batch)
	}
	h.mu.Lock()
	arch := append([]string(nil), h.archivedIDs...)
	h.mu.Unlock()
	if len(arch) != 1 || arch[0] != runChild.ID {
		t.Fatalf("expected delayed archive on turn.finished, got %v", arch)
	}

	// 验证热停用退场：全部槽位立即清空。
	if err := h.reg.SetEnabled(domain.PluginID, false, func(string) stateplugins.HostContext { return h.hostCtx }); err != nil {
		t.Fatal(err)
	}
	if h.plugin.MatchToolCard(stateplugins.ToolCardReq{ToolName: domain.ToolSpawnSession}) {
		t.Fatal("disabled plugin must not match tool cards")
	}
	if len(h.plugin.EnvironmentSections(stateplugins.EnvironmentSectionReq{SessionID: h.origin.ID}, m)) != 0 {
		t.Fatal("disabled plugin must return no EnvironmentSections")
	}
	if len(h.plugin.CmdKEntries(h.origin.ID, m)) != 0 || len(h.plugin.AgentTools()) != 0 {
		t.Fatal("disabled plugin must expose no CmdK entries or AgentTools")
	}
	tester.Frame()
	if tester.HasText("关联会话") || tester.HasText("跑单测会话") {
		t.Fatalf("disabled plugin should withdraw strips & env section, got %q", tester.Texts())
	}
}

func TestSpawnCardCollapseExpandAndStartedShimmerFailedStates(t *testing.T) {
	h := newUITestHarness(t, "")
	m := locales.In("zh-Hans")

	pendingDet, _ := json.Marshal(domain.SpawnToolDetails{
		ProposalID: "call-collapse-1", Initiation: domain.InitiationOwnInitiative,
		Title: "独立排查内存泄漏", Summary: "拉起独立会话定位内存曲线异常",
		Prompt: "profile memory", OriginSessionID: h.origin.ID,
		CreatedAt: h.plugin.Service().Now().UnixMilli(), Status: string(domain.ProposalPending),
	})
	pendingReq := stateplugins.ToolCardReq{
		SessionID: h.origin.ID, CallID: "call-collapse-1", ToolName: domain.ToolSpawnSession,
		Input:   json.RawMessage(`{"initiation":"own_initiative","title":"独立排查内存泄漏","prompt":"profile memory"}`),
		Details: pendingDet, Done: true,
	}

	// 已开启会话：先后测试运行中扫光态与失败标红态。
	startedChild, err := h.app.RT.Store.CreateWithOptions(context.Background(), session.CreateOptions{
		CWD: h.origin.CWD, Title: "已启动排查会话",
		SpawnedFrom: &session.SpawnedFromInfo{SessionID: h.origin.ID, ToolCallID: "call-started-1", ReportBack: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.app.Sessions = append(h.app.Sessions, startedChild)
	h.app.Views[startedChild.ID] = &state.SessionView{Id: startedChild.ID, Cancel: func() {}}
	startedDet, _ := json.Marshal(domain.SpawnToolDetails{
		ProposalID: "call-started-1", Initiation: domain.InitiationOwnInitiative,
		Title: startedChild.Title, Prompt: "check leak", OriginSessionID: h.origin.ID,
		StartedSessionID: startedChild.ID, Status: string(domain.ProposalStarted),
	})
	startedReq := stateplugins.ToolCardReq{
		SessionID: h.origin.ID, CallID: "call-started-1", ToolName: domain.ToolSpawnSession,
		Details: startedDet, Done: true,
	}

	reduced := false
	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(false, ui.Hex("#339cff"), 0.6)
		p.Reduced = reduced
		ui.Column(c.Key("collapse-root")).Fill().Padding(12).Gap(10).Background(p.Shell).Children(func() {
			h.plugin.BuildToolCard(c, p, m, pendingReq)
			h.plugin.BuildToolCard(c, p, m, startedReq)
		})
	}, 640, 420)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 1. 建议卡初始展开包含摘要与「收起」按钮，点击「收起」仅保留标题行与「展开」（且未触发忽略）。
	if !tester.HasText("拉起独立会话定位内存曲线异常") || !tester.HasText("收起") {
		t.Fatalf("expected expanded pending card with collapse button, texts=%q", tester.Texts())
	}
	if err := tester.Click("收起"); err != nil {
		t.Fatalf("click collapse button failed: %v", err)
	}
	tester.Frame()
	if tester.HasText("拉起独立会话定位内存曲线异常") || !tester.HasText("独立排查内存泄漏") || !tester.HasText("展开") {
		t.Fatalf("collapsed card must keep title & expand button while hiding body, texts=%q", tester.Texts())
	}
	if h.plugin.Service().Dismissed().Has("call-collapse-1") {
		t.Fatal("local collapse must NOT dismiss the proposal")
	}
	if err := tester.Click("展开"); err != nil {
		t.Fatalf("click expand button failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("拉起独立会话定位内存曲线异常") {
		t.Fatalf("expanded card should restore summary body, texts=%q", tester.Texts())
	}

	// 2. 已开启单行：运行中（含非减弱动效扫光路径）展示「运行中」；失败态标红并展示「失败」。
	if !tester.HasText("运行中") {
		t.Fatalf("running started row should display running status, texts=%q", tester.Texts())
	}
	reduced = true
	h.app.Views[startedChild.ID].Cancel = nil
	h.app.Views[startedChild.ID].Messages = append(h.app.Views[startedChild.ID].Messages, &state.ChatMessage{Failed: "连接断开"})
	tester.Frame()
	if !tester.HasText("失败") {
		t.Fatalf("failed started row should display failed badge, texts=%q", tester.Texts())
	}
}

func initTempGitRepoUI(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	run("init")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# ui test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "README.md")
	run("commit", "-m", "init")
	return dir
}
