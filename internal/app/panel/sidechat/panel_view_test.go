package sidechat

import (
	"errors"
	"slices"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statewf "plume/internal/app/state/workflow"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func newPaneTestPalette(dark bool) theme.Palette {
	p := theme.Compute(dark, theme.AccentBlue, 0.5)
	p.Reduced = true
	return p
}

func assertPaneClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Errorf("unexpected untracked reads: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Errorf("unexpected owned writes: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Errorf("unexpected static effects: %v", got)
	}
}

func TestSideChatPaneUnboundPendingComposerAndBindChild(t *testing.T) {
	pendingMounted := false
	childMounts := 0
	var deliveredQuotes []string
	var refilledDrafts []string
	var lastAction collabdata.SideChatDispatchActionRequest
	var watchRefresh func()

	liveSnap := collabdata.SideChatPanelSnapshot{
		ParentSessionID: "parent-1",
		Dispatches: []collabdata.SideChatDispatchItem{
			{
				TaskID:          "t-q1",
				ParentSessionID: "parent-1",
				ChildSessionID:  "child-1",
				Title:           "Refactor login",
				Instruction:     "Clean up auth middleware",
				Status:          collabdata.DispatchQueued,
			},
		},
	}

	host := &Host{
		Deps: Deps{
			WatchLocal: func(_ *ui.Context, fn func()) func() {
				watchRefresh = fn
				return func() { watchRefresh = nil }
			},
			Snapshot: func(_ int, _, childID string) collabdata.SideChatPanelSnapshot {
				cp := liveSnap
				cp.ChildSessionID = childID
				return cp
			},
			BuildPendingComposer: func() {
				pendingMounted = true
				ui.OnCleanup(func() { pendingMounted = false })
				ui.Text("PENDING_COMPOSER_ZERO_FOCUS")
			},
			BuildChild: func(_ statewf.PanelTabRef, childID string, aboveComposer func()) bool {
				childMounts++
				ui.Column().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
					ui.Text("CHILD_PANE:" + childID)
					if aboveComposer != nil {
						aboveComposer()
					}
				})
				return true
			},
			AddChildQuote: func(_ int, childID, quote, role string) bool {
				deliveredQuotes = append(deliveredQuotes, childID+"|"+role+"|"+quote)
				return true
			},
			RefillChildDraft: func(_ int, childID, draft string) bool {
				refilledDrafts = append(refilledDrafts, childID+"|"+draft)
				return true
			},
			DispatchAction: func(req collabdata.SideChatDispatchActionRequest, done func(collabdata.SideChatDispatchActionResult, error)) {
				lastAction = req
				liveSnap.Dispatches = nil
				done(collabdata.SideChatDispatchActionResult{Draft: req.Instruction}, nil)
			},
		},
	}

	ref := makeSideChatRef(10, "parent-1")
	palSig := ui.NewSignal(newPaneTestPalette(false))
	shownSig := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildSideChatPane(nil, host, ref, PaneOptions{Shown: shownSig})
		})
	}, 520, 620)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// Unbound state mounts centered empty state + zero-focus BuildPendingComposer.
	if !pendingMounted || !slices.Contains(tt.Texts(), "PENDING_COMPOSER_ZERO_FOCUS") {
		t.Fatalf("expected BuildPendingComposer mounted while unbound, mounted=%v texts=%q", pendingMounted, tt.Texts())
	}
	if childMounts != 0 {
		t.Fatalf("BuildChild must not mount before child session is bound")
	}

	// Bind child session -> unmounts pending composer, mounts BuildChild once, shows TaskStrip.
	BindChildSession(host, 10, "child-1", "Side Tab")
	tt.Frame()
	if pendingMounted || childMounts != 1 {
		t.Fatalf("expected BuildChild mounted once after bind: pending=%v childMounts=%d", pendingMounted, childMounts)
	}
	if !slices.Contains(tt.Texts(), "CHILD_PANE:child-1") || !slices.Contains(tt.Texts(), "Refactor login") {
		t.Fatalf("expected child pane and TaskStrip item visible, texts=%q", tt.Texts())
	}

	// Deliver structured quote -> asynchronously handed to AddChildQuote via Post with zero OwnedWrites.
	DeliverQuote(host, 10, collabdata.SideChatQuote{
		QuoteID:  "q-1",
		Text:     "selected line from main chat",
		FromRole: "assistant",
	})
	tt.Frame()
	tt.Frame()
	if len(deliveredQuotes) != 1 || deliveredQuotes[0] != "child-1|assistant|selected line from main chat" {
		t.Fatalf("expected structured quote delivered to host AddChildQuote, got %v", deliveredQuotes)
	}

	// Updating TaskStrip dispatches must NOT rebuild BuildChild.
	liveSnap.Dispatches = append(liveSnap.Dispatches, collabdata.SideChatDispatchItem{
		TaskID: "t-done", ChildSessionID: "child-1", Title: "Finished task", Status: collabdata.DispatchDone,
	})
	if watchRefresh != nil {
		watchRefresh()
	}
	tt.Frame()
	if childMounts != 1 {
		t.Fatalf("TaskStrip update must not rebuild BuildChild, mounts=%d", childMounts)
	}

	// Clicking withdraw on queued TaskStrip row dispatches action and refills child draft.
	zh := locales.In("zh-Hans")
	if err := tt.Click(zh.SideChatTaskWithdrawTip()); err != nil {
		t.Fatalf("click withdraw action: %v", err)
	}
	tt.Frame()
	if lastAction.Action != "withdraw" || lastAction.TaskID != "t-q1" {
		t.Fatalf("unexpected withdraw action: %+v", lastAction)
	}
	if len(refilledDrafts) != 1 || refilledDrafts[0] != "child-1|Clean up auth middleware" {
		t.Fatalf("expected child draft refilled on withdraw, got %v", refilledDrafts)
	}

	// Locale + theme hot-switch without reactive errors.
	tt.SetLocale("en")
	palSig.Set(newPaneTestPalette(true))
	tt.Frame()
	assertPaneClean(t, tt)
}

func TestSideChatPaneCloseConfirmModalInteraction(t *testing.T) {
	confirmPref := true
	deleted := ""
	closedTab := 0

	host := &Host{
		Deps: Deps{
			ConfirmCloseEnabled:    func() bool { return confirmPref },
			SetConfirmCloseEnabled: func(on bool) error { confirmPref = on; return nil },
			SideSessionHasMessages: func(string) bool { return true },
			DeleteSideChat: func(cid string, done func(error)) {
				deleted = cid
				done(nil)
			},
			ForceClosePanelTab: func(tid int) { closedTab = tid },
		},
	}
	ref := makeSideChatRef(42, "parent-42")
	palSig := ui.NewSignal(newPaneTestPalette(false))

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildSideChatPane(nil, host, ref)
		})
	}, 560, 620)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	BindChildSession(host, 42, "child-42", "Busy Side Chat")
	tt.Frame()

	if RequestCloseTab(host, 42) {
		t.Fatal("expected RequestCloseTab to open close confirm dialog")
	}
	tt.Frame()

	zh := locales.In("zh-Hans")
	joined := strings.Join(tt.Texts(), " | ")
	if !strings.Contains(joined, zh.SideChatCloseConfirmTitle()) {
		t.Fatalf("expected close confirm modal rendered, texts=%s", joined)
	}

	// Check "不再提醒" and confirm close.
	if err := tt.Click(zh.SideChatCloseConfirmDontAsk()); err != nil {
		t.Fatalf("toggle dont-ask-again: %v", err)
	}
	tt.Frame()
	if err := tt.Click(zh.SideChatCloseConfirmButton()); err != nil {
		t.Fatalf("click confirm close: %v", err)
	}
	tt.Frame()

	if confirmPref || deleted != "child-42" || closedTab != 42 {
		t.Fatalf("close confirm did not persist pref / delete child / force close: pref=%v del=%q tab=%d", confirmPref, deleted, closedTab)
	}
	assertPaneClean(t, tt)
}

func TestSideChatPaneDeleteFailurePreservesTabAndShowsError(t *testing.T) {
	closedTab := 0
	host := &Host{
		Deps: Deps{
			ConfirmCloseEnabled:    func() bool { return true },
			SideSessionHasMessages: func(string) bool { return true },
			DeleteSideChat: func(_ string, done func(error)) {
				done(errors.New("sqlite database locked"))
			},
			ForceClosePanelTab: func(tid int) { closedTab = tid },
		},
	}
	ref := makeSideChatRef(43, "parent-43")
	palSig := ui.NewSignal(newPaneTestPalette(false))

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildSideChatPane(nil, host, ref)
		})
	}, 560, 620)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	BindChildSession(host, 43, "child-43", "Locked Side Chat")
	tt.Frame()

	if RequestCloseTab(host, 43) {
		t.Fatal("expected RequestCloseTab to open close confirm dialog")
	}
	tt.Frame()

	zh := locales.In("zh-Hans")
	if err := tt.Click(zh.SideChatCloseConfirmButton()); err != nil {
		t.Fatalf("click confirm close: %v", err)
	}
	tt.Frame()

	if closedTab != 0 {
		t.Fatalf("ForceClosePanelTab must not be called when DeleteSideChat fails, got closedTab=%d", closedTab)
	}
	if !strings.Contains(strings.Join(tt.Texts(), " | "), "sqlite database locked") {
		t.Fatalf("expected delete error banner visible in pane, texts=%q", tt.Texts())
	}
	assertPaneClean(t, tt)
}

func TestSideChatPaneUnavailableChildFallsBackToStartAction(t *testing.T) {
	created := 0
	host := &Host{
		Deps: Deps{
			BuildChild: func(_ statewf.PanelTabRef, childID string, _ func()) bool {
				if childID == "deleted-child" {
					return false
				}
				ui.Text("CHILD_PANE:" + childID)
				return true
			},
			CreateSideChat: func(_ string, _ string, done func(string, error)) {
				created++
				done("fresh-child-1", nil)
			},
		},
	}
	ref := makeSideChatRef(44, "parent-44")
	// 先建立 TabState 后再绑定失效子会话 ID，模拟持久化恢复了已被删库的历史侧聊。
	host.ensureTab(ref)
	BindChildSession(host, 44, "deleted-child", "")

	palSig := ui.NewSignal(newPaneTestPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildSideChatPane(nil, host, ref)
		})
	}, 560, 620)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	zh := locales.In("zh-Hans")
	if !slices.Contains(tt.Texts(), zh.SideChatEmptySubtitle()) || !slices.Contains(tt.Texts(), zh.SideChatStartButton()) {
		t.Fatalf("失效子会话不得白屏，应展示空态与新建按钮；texts=%q", tt.Texts())
	}
	if err := tt.Click(zh.SideChatStartButton()); err != nil {
		t.Fatalf("点击新建侧聊按钮失败：%v", err)
	}
	tt.Frame()
	if created != 1 || !slices.Contains(tt.Texts(), "CHILD_PANE:fresh-child-1") {
		t.Fatalf("点击新建按钮后应重绑真实子会话：created=%d texts=%q", created, tt.Texts())
	}
	assertPaneClean(t, tt)
}

func TestSideChatPaneOverlappingMountCleanupPreservesNewViewSync(t *testing.T) {
	host := &Host{
		Deps: Deps{
			BuildChild: func(_ statewf.PanelTabRef, childID string, _ func()) bool {
				ui.Text("CHILD_PANE:" + childID)
				return true
			},
		},
	}
	ref := makeSideChatRef(55, "parent-55")
	palSig := ui.NewSignal(newPaneTestPalette(false))
	showOld := ui.NewSignal(true)
	showNew := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Show(showOld.Get, func() {
				ui.Box().Key("old-sidechat-slot").Children(func() {
					BuildSideChatPane(nil, host, ref)
				})
			})
			ui.Show(showNew.Get, func() {
				ui.Box().Key("new-sidechat-slot").Children(func() {
					BuildSideChatPane(nil, host, ref)
				})
			})
		})
	}, 520, 620)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	tab := host.tab(ref.ID)
	if tab == nil || tab.onStateOwner != 1 || tab.onStateChange == nil {
		t.Fatalf("首个视图挂载后应登记归属代际 1：tab=%+v", tab)
	}

	// 新视图先挂载，随后旧视图卸载清理：旧视图 OnCleanup 不得清空新视图的 onStateChange。
	showNew.Set(true)
	tt.Frame()
	if tab.onStateOwner != 2 || tab.onStateChange == nil {
		t.Fatalf("新视图挂载后应推进归属代际至 2：owner=%d hasCB=%v", tab.onStateOwner, tab.onStateChange != nil)
	}
	showOld.Set(false)
	tt.Frame()
	if tab.onStateChange == nil || tab.onStateOwner != 2 {
		t.Fatalf("旧视图清理不得误清已接管的新视图回调：owner=%d hasCB=%v", tab.onStateOwner, tab.onStateChange != nil)
	}

	// 绑定子会话应继续唤醒仍存活的新视图。
	BindChildSession(host, ref.ID, "child-handover-ok", "")
	tt.Frame()
	if !slices.Contains(tt.Texts(), "CHILD_PANE:child-handover-ok") {
		t.Fatalf("新视图应在旧视图卸载后保持状态同步，texts=%q", tt.Texts())
	}

	// Leaf.Dispose 必须同步清零 onStateOwner 与 onStateChange。
	NewLeaf(nil, host).Dispose(ref.ID)
	if tab.onStateOwner != 0 || tab.onStateChange != nil {
		t.Fatalf("Dispose 后应清零 onStateOwner 与 onStateChange：owner=%d hasCB=%v", tab.onStateOwner, tab.onStateChange != nil)
	}
	assertPaneClean(t, tt)
}
