#!/usr/bin/env python3
"""独立单责正反例夹具自测矩阵：验证 scripts/ci/check-app-concurrency.sh 的全部 8 条 Go AST 红线、参数校验与空扫描守卫精确生效且零误报。"""

from __future__ import annotations

import os
import shutil
import subprocess
import sys
import tempfile
import time
import unittest


def write_file(root: str, rel: str, content: str) -> None:
    full = os.path.join(root, rel)
    os.makedirs(os.path.dirname(full), exist_ok=True)
    with open(full, "w", encoding="utf-8") as f:
        f.write(content)


def make_clean_fixture(root: str, app_file: str = "internal/app/state/app.go") -> None:
    """构造最小合法仓库骨架（覆盖全部 8 条 AST 红线、跨包 session.Summary 与复杂合法惯用法的正例基线）。"""
    write_file(
        root,
        "internal/core/session/summary.go",
        """package session

type TurnStop struct {
	Reason string
}

type SpawnedFromInfo struct {
	SessionID string
}

type Summary struct {
	ID              string
	Title           string
	TitleEdited     bool
	ProjectID       string
	CWD             string
	ParentSessionID string
	Owner           string
	ForkedFrom      string
	SpawnedFromMeta *SpawnedFromInfo
	Steward         string
	PinModel        bool
	Pinned          bool
	Archived        bool
	Unread          bool
	Model           string
	ThinkingEffort  string
	HarnessID       string
	Stop            *TurnStop
	MessageCount    int
	CreatedAt       int64
	UpdatedAt       int64
}

func (s Summary) IsChild() bool                                                  { return s.ParentSessionID != "" && s.Owner != "" }
func (s Summary) SessionKind() string                                            { return "top" }
func (s Summary) SpawnOriginID() string                                          { return "" }
func (s Summary) ParentID() string                                               { return s.ParentSessionID }
func (s Summary) TopLevelAncestor(lookup func(string) (Summary, bool)) (Summary, bool) { return Summary{}, false }
func (s Summary) IsSubsession() bool                                             { return s.IsChild() }
func (s *Summary) UnmarshalJSON(data []byte) error                               { return nil }
""",
    )
    write_file(
        root,
        app_file,
        """package state

import "plume/internal/core/session"

type Preferences struct{ Theme string }
func (p Preferences) Mode() string { return p.Theme }

type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type CmdKUIState struct{ Open bool }
type ModelMenuUIState struct{}
func (m *ModelMenuUIState) SetOpen(bool) {}
type PopoutWindow interface{ Update(func()) }
type SessionPopoutWindow struct{ SessionID string }
type WindowScope struct {
	CmdK CmdKUIState
	Win  PopoutWindow
}
func (w *WindowScope) CloseTransientPopovers()          {}
func (w *WindowScope) EnsurePane(id string) *PaneScope { return nil }
type PaneScope struct {
	ModelMenu ModelMenuUIState
	PermOpen  bool
}
func (p *PaneScope) SyncSignals() {}
type AcItemsCacheKey struct{ CurrentID string }

type SessionView struct {
	Id       string
	Loading  bool
	Disposed bool
}

func (v *SessionView) SetGroupOpen(key string, open bool) {}

type App struct {
	RT             *Runtime
	Prefs          Preferences
	Host           HostBridgeState
	Workspace      WorkspaceUIState
	SessionWindows map[string]*SessionPopoutWindow
	Settings       SettingsUIState
	Composer       ComposerUIState
	Sessions       []session.Summary
	draft          *SessionView
	history        []string
	historyIdx     int
	Views          map[string]*SessionView
	CurrentID      string
	PendingToasts  []string
	DataDir        string
}

func (a *App) FindSession(id string) (string, bool) { return "", false }
func (a *App) PushToast(msg string)                 {}
func (a *App) CurrentView() *SessionView            { return a.draft }
func (a *App) DraftView() *SessionView              { return a.draft }
func (a *App) HistorySnapshot() ([]string, int)     { return append([]string(nil), a.history...), a.historyIdx }
func (a *App) SavePreferences()                     {}
func (a *App) CommitActiveSession(id string)        { a.CurrentID = id }
func (a *App) MainWindow() *WindowScope             { return nil }
func (a *App) PaneScopeFor(id string) *PaneScope    { return nil }
""",
    )
    write_file(
        root,
        "internal/app/state/session_collections.go",
        """package state

import "plume/internal/core/session"

func (a *App) CreateDraftView() *SessionView {
	a.draft = &SessionView{}
	return a.draft
}
func (a *App) DetachDraftView(expected *SessionView) bool {
	if a.draft != expected { return false }
	a.draft = nil
	return true
}
func (a *App) PushHistory(id string) {
	a.history = append(a.history, id)
	a.historyIdx = len(a.history)-1
}
func (a *App) ReplaceCurrentHistory(expected, id string) {
	if a.history[a.historyIdx] == expected { a.history[a.historyIdx] = id }
}

func (a *App) ReplaceSessionList(list []session.Summary) {
	a.Sessions = list
}

func (a *App) InsertSessionSummary(sum session.Summary, index int) bool {
	if sum.ID == "" || index < 0 || index > len(a.Sessions) {
		return false
	}
	a.Sessions = append(a.Sessions, session.Summary{})
	copy(a.Sessions[index+1:], a.Sessions[index:])
	a.Sessions[index] = sum
	return true
}

func (a *App) PatchSessionSummary(id string, change func(*session.Summary)) bool {
	if id == "" || change == nil {
		return false
	}
	for i := range a.Sessions {
		if a.Sessions[i].ID == id {
			cp := a.Sessions[i]
			change(&cp)
			if cp.ID != id {
				return false
			}
			a.Sessions[i] = cp
			return true
		}
	}
	return false
}

func (a *App) RemoveSessionSummaries(removed map[string]bool) {
	if len(removed) == 0 || len(a.Sessions) == 0 {
		return
	}
	w := 0
	for _, s := range a.Sessions {
		if removed[s.ID] {
			continue
		}
		a.Sessions[w] = s
		w++
	}
	clear(a.Sessions[w:])
	a.Sessions = a.Sessions[:w]
}

func (a *App) AttachSessionView(id string, view *SessionView) bool {
	if id == "" || view == nil || view.Disposed {
		return false
	}
	if a.Views == nil {
		a.Views = map[string]*SessionView{}
	}
	if existing := a.Views[id]; existing != nil {
		return existing == view
	}
	view.Id = id
	a.Views[id] = view
	return true
}

func (a *App) EnsureSessionView(id string) (*SessionView, bool) {
	if id == "" {
		return nil, false
	}
	if v := a.Views[id]; v != nil {
		if v.Disposed {
			return nil, false
		}
		return v, false
	}
	v := &SessionView{Id: id}
	if !a.AttachSessionView(id, v) {
		return nil, false
	}
	return v, true
}

func (a *App) DetachSessionView(id string, expected *SessionView) bool {
	if id == "" || expected == nil || a.Views == nil || a.Views[id] != expected {
		return false
	}
	delete(a.Views, id)
	return true
}
""",
    )
    write_file(
        root,
        "internal/app/panel/frame/controller.go",
        """package frame

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
)

type Host struct {
	Ctrl *Controller
}

func (h *Host) Controller(a *state.App) *Controller { return h.Ctrl }

type Controller struct {
	rt          *state.Runtime
	addMenuOpen bool
}

func NewController(a *state.App, h *Host) *Controller { return &Controller{rt: a.RT} }
func (c *Controller) Open(kind string)                {}
func (c *Controller) Close(tabID int, force bool)     {}
func (c *Controller) Select(tabID int)                {}

// 正例：受控 UI 调度器（RT.Dispatch / Window.Update / c.Post）内访问 *frame.Controller 合法放行
func (c *Controller) goodControllerDispatch(nativeWin *mygo.Window, uiCtx *ui.Context) {
	rt := c.rt
	cur := ui.Current()
	rt.Spawn(func() {
		rt.Dispatch(func() {
			c.addMenuOpen = false
			c.Open("files")
		})
		nativeWin.Update(func() {
			c.Select(1)
		})
		uiCtx.Post(func() {
			c.Close(1, true)
		})
		cur.Post(func() {
			c.addMenuOpen = true
		})
	})
}

func (c *Controller) goodControllerDispatchFn() {
	dispatch := c.rt.DispatchFn()
	if dispatch == nil {
		return
	}
	go func() {
		dispatch(func() {
			c.Open("git")
		})
	}()
}
""",
    )
    write_file(
        root,
        "internal/app/state/workflow/session_actions.go",
        """package workflow

type SessionActions interface {
	OpenSession(sessionID string)
	ShowSession(sessionID string)
	SessionTitleByID(id string) string
	ReloadSessions()
	DiscardDraft() bool
}
""",
    )
    write_file(
        root,
        "internal/app/state/workflow/workspace_actions.go",
        """package workflow

type WorkspaceNavigator interface {
	OpenFilePreview(filePath string)
	OpenPlanPanel(sessionID, reqID, title, filePath, md string)
	OpenURL(rawURL, sessionID string, forceExternal bool) error
}

type OverlayStateReader interface {
	HasModalBackdropOpen() bool
	WatchModalBackdropOpen() bool
	WatchAnyOverlayOpen() bool
}
""",
    )
    write_file(
        root,
        "internal/app/state/agent_runtime.go",
        """package state

import (
	"context"
	"sync"
)

type Runtime struct {
	dispatchMu sync.Mutex
}

func (r *Runtime) HasDispatch() bool                        { return false }
func (r *Runtime) Dispatch(fn func())                       {}
func (r *Runtime) PostUI(fn func())                         {}
func (r *Runtime) CallUI(ctx context.Context, fn func()) bool { return true }
func (r *Runtime) DispatchFn() func(func())                 { return r.Dispatch }
func (r *Runtime) Spawn(fn func())                          { go fn() }
""",
    )
    write_file(
        root,
        "internal/app/shell/app.go",
        """package shell

import "plume/internal/app/state"

type app struct {
	state.App
	ok bool
}

func newApp() *app {
	return &app{App: state.App{
		Views: map[string]*state.SessionView{},
	}}
}
""",
    )
    write_file(
        root,
        "internal/app/shell/run.go",
        """package shell

import "plume/internal/core/session"

func Run() {
	a := newApp()
	a.ReplaceSessionList([]session.Summary{})
}
""",
    )
    write_file(
        root,
        "internal/app/shell/sessionctl/session_nav.go",
        """package sessionctl

import (
	"plume/internal/app/state"
	"plume/internal/core/session"
)

type Controller struct {
	App *state.App
}

func (s *Controller) ReloadSessions() {
	a := s.App
	a.RT.Dispatch(func() {
		a.ReplaceSessionList([]session.Summary{})
	})
}
""",
    )
    write_file(
        root,
        "internal/app/shell/good_test.go",
        """package shell

import "testing"

func TestGood(t *testing.T) {
	host := &app{ok: true}
	host.CurrentID = "fixture"
}
""",
    )
    write_file(
        root,
        "internal/app/shell/viewhost/valid.go",
        """package viewhost

import "plume/internal/app/state"

// 正例：internal/app/shell/** 允许嵌入 *state.App，且嵌入所有权传播继续生效
type View struct{ *state.App }

func goodShellShadowedCurrentID(host *state.App) {
	key := state.AcItemsCacheKey{CurrentID: host.CurrentID}
	view := struct { *state.App; CurrentID string }{App: host}
	view.CurrentID = key.CurrentID
	host.CommitActiveSession(key.CurrentID)
}
""",
    )
    write_file(
        root,
        "internal/app/sidebar/projects/valid.go",
        """package projects

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
)

// 正例：五大业务域使用显式窄子状态与 *state.WindowScope / *state.PaneScope，零 state.App 结构体持有
type View struct {
	rt  *state.Runtime
	win *state.WindowScope
	ps  *state.PaneScope
}

func (v *View) goodScopeDispatch() {
	v.rt.Spawn(func() {
		v.rt.Dispatch(func() {
			v.win.CmdK.Open = true
			v.win.CloseTransientPopovers()
			v.ps.PermOpen = true
			v.ps.SyncSignals()
		})
	})
}

func (v *View) goodScopeContextPost(c *ui.Context) {
	cur := ui.Current()
	v.rt.Spawn(func() {
		c.Post(func() {
			v.win.CmdK.Open = true
		})
		cur.Post(func() {
			v.ps.PermOpen = true
		})
	})
}

func (v *View) goodScopeWindowUpdate(nativeWin *mygo.Window, popWin state.PopoutWindow) {
	capturedWin := v.win.Win
	v.rt.Spawn(func() {
		nativeWin.Update(func() {
			v.win.CmdK.Open = true
		})
		popWin.Update(func() {
			v.ps.PermOpen = true
		})
		capturedWin.Update(func() {
			v.win.CloseTransientPopovers()
		})
	})
}

// 正例：包级函数值内的局部 map 不是包级外挂状态，不得误报
var helperFn = func() {
	local := map[*state.SessionView]int{}
	_ = local
}

type deps struct {
	Update func(func())
}

func goodCurrentID(host *state.App) {
	key := state.AcItemsCacheKey{CurrentID: host.CurrentID}
	key.CurrentID = host.CurrentID
	_ = &key.CurrentID
	host.CommitActiveSession(key.CurrentID)
}

func goodAsync(a *state.App) {
	rt := a.RT
	rt.Spawn(func() {
		res := "ok"
		rt.Dispatch(func() {
			a.DataDir = res
		})
	})
}

func goodWrappedRunTrue(a *state.App) {
	rt := a.RT
	run := func(async bool) {
		res := "ok"
		apply := func() {
			a.DataDir = res
		}
		if async {
			rt.Dispatch(apply)
			return
		}
		apply()
	}
	if !rt.HasDispatch() {
		run(false)
		return
	}
	rt.Spawn(func() { run(true) })
}

func goodWrappedRunUIHelper(a *state.App) {
	rt := a.RT
	run := func(async bool) {
		runUI := func(fn func()) {
			if async {
				rt.Dispatch(fn)
				return
			}
			fn()
		}
		runUI(func() {
			a.DataDir = "ok"
		})
	}
	if !rt.HasDispatch() {
		run(false)
		return
	}
	rt.Spawn(func() { run(true) })
}

func goodPreGuardedElseInClosure(a *state.App) {
	update := a.RT.DispatchFn()
	run := func() {
		apply := func() { a.DataDir = "ok" }
		if update != nil {
			update(apply)
		} else {
			apply()
		}
	}
	if update == nil {
		run()
		return
	}
	go func() {
		run()
	}()
}

func goodLogOnlyElseBranch(a *state.App) {
	update := a.RT.DispatchFn()
	rt := a.RT
	go func() {
		apply := func() { a.DataDir = "ok" }
		if update != nil {
			update(apply)
		} else {
			log.Println("headless")
			return
		}
		if rt.HasDispatch() {
			rt.Dispatch(apply)
		} else {
			log.Println("closed")
			return
		}
	}()
}

func goodCompoundOrGuard(a *state.App, ready bool) {
	update := a.RT.DispatchFn()
	go func() {
		if !ready || update == nil {
			return
		}
		update(func() { a.DataDir = "ok" })
	}()
}

func goodPreAssignedDispatchVar(a *state.App) {
	var update func(func())
	update = a.RT.DispatchFn()
	if update == nil {
		return
	}
	go func() {
		update(func() { a.DataDir = "ok" })
	}()
}

func goodSiblingShadowedUpdates(a *state.App, flag bool) {
	if flag {
		update := a.RT.DispatchFn()
		go func() {
			if update != nil {
				update(func() { a.DataDir = "a" })
			}
		}()
		return
	}
	update := a.RT.DispatchFn()
	if update == nil {
		return
	}
	go func() {
		update(func() { a.DataDir = "b" })
	}()
}

func goodPassAndStoreDispatchFn(a *state.App) (deps, func(func())) {
	fn := a.RT.DispatchFn()
	return deps{Update: a.RT.DispatchFn()}, fn
}
""",
    )
    write_file(
        root,
        "internal/app/shell/turnhost/prefs_helper.go",
        """package turnhost

import (
	"plume/internal/app/state"
)

type prefStore interface {
	Save(any) error
	Load(any) error
}

type hostCtx interface {
	Prefs() prefStore
}

type PrefsHost struct {
	app *state.App
}

func (p *PrefsHost) dispatchUI(fn func()) {
	if fn == nil {
		return
	}
	if p.app != nil {
		p.app.RT.PostUI(fn)
		return
	}
	fn()
}

func (p *PrefsHost) safeSavePrefsFromBg(h hostCtx) {
	p.app.RT.Spawn(func() {
		p.dispatchUI(func() {
			_ = h.Prefs().Save("ok")
		})
	})
}
""",
    )


def run_gate(
    repo_root: str,
    check_root: str | None = None,
    args: list[str] | None = None,
    extra_env: dict[str, str | None] | None = None,
) -> tuple[int, str, str]:
    env = os.environ.copy()
    if check_root is not None:
        env["PLUME_CHECK_ROOT"] = check_root
    if extra_env:
        for k, v in extra_env.items():
            if v is None:
                env.pop(k, None)
            else:
                env[k] = v
    cmd = ["bash", os.path.join(repo_root, "scripts/ci/check-app-concurrency.sh")]
    if args:
        cmd.extend(args)
    proc = subprocess.run(
        cmd,
        cwd=repo_root,
        env=env,
        capture_output=True,
        text=True,
    )
    return proc.returncode, proc.stdout, proc.stderr


def main(repo_root: str | None = None) -> int:
    t0 = time.monotonic()
    if repo_root is None:
        repo_root = sys.argv[1] if len(sys.argv) > 1 else os.getcwd()
    failures: list[str] = []
    passed = 0

    def record_pass(label: str, detail: str) -> None:
        nonlocal passed
        passed += 1
        print(f"PASS [{label}]: {detail}")

    # --- A. 正例夹具 ---
    pos_cases: list[tuple[str, str, dict[str, str]]] = [
        ("POS-baseline", "internal/app/state/app.go", {}),
        ("POS-state-app-nonstandard-filename", "internal/app/state/app_types.go", {}),
        (
            "POS-struct-mutex-pluginui-manager",
            "internal/app/state/app.go",
            {
                "internal/app/shell/pluginui/htmlhost/manager.go": """package htmlhost
import "sync"
type Manager struct {
	mu sync.RWMutex
}
func New() *Manager { return &Manager{} }
func (m *Manager) Snapshot() {
	m.mu.RLock()
	defer m.mu.RUnlock()
}
""",
            },
        ),
        (
            "POS-struct-mutex-screenhost-service",
            "internal/app/state/app.go",
            {
                "internal/app/shell/screenhost/service.go": """package screenhost
import "sync"
type Service struct {
	shortcutMu sync.RWMutex
	exportMu   sync.Mutex
}
func New() *Service { return &Service{} }
func (s *Service) Export() {
	s.exportMu.Lock()
	defer s.exportMu.Unlock()
}
""",
            },
        ),
        (
            "POS-shell-and-domain-test-state-app-allowed",
            "internal/app/state/app.go",
            {
                "internal/app/shell/extra_host.go": """package shell
import "plume/internal/app/state"
type hostHolder struct {
	*state.App
	raw state.App
}
""",
                "internal/app/chat/composer/fixture_test.go": """package composer
import (
	"testing"
	"plume/internal/app/state"
)
type testHarness struct {
	*state.App
	host *state.App
}
func TestHarness(t *testing.T) {
	_ = testHarness{}
}
""",
                "internal/app/panel/files/good_param.go": """package files
import "plume/internal/app/state"
type callbacks struct {
	OnApp func(*state.App)
}
func wire(a *state.App) callbacks {
	return callbacks{OnApp: func(*state.App) {}}
}
""",
            },
        ),
        (
            "POS-frame-controller-cross-pkg-controlled-dispatch",
            "internal/app/state/app.go",
            {
                "internal/app/shell/good_panel_ctrl.go": """package shell
import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	panelframe "plume/internal/app/panel/frame"
	"plume/internal/app/state"
)
type panelShellHolder struct {
	rt   *state.Runtime
	ctrl *panelframe.Controller
	host panelframe.Host
}
func (h *panelShellHolder) goodCrossPkgDispatch(nativeWin *mygo.Window, uiCtx *ui.Context) {
	h.rt.Spawn(func() {
		h.rt.Dispatch(func() {
			h.ctrl.Open("files")
			h.host.Ctrl.Select(1)
		})
		nativeWin.Update(func() {
			h.ctrl.Close(1, true)
		})
		uiCtx.Post(func() {
			h.host.Ctrl.Open("terminal")
		})
	})
}
""",
            },
        ),
        (
            "POS-R5-reads-value-methods-iter-cmp-len",
            "internal/app/state/app.go",
            {
                "internal/app/sidebar/projects/good_r5_reads.go": """package projects
import (
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func goodReadsAndValueMethods(a *state.App, id string, target *state.SessionView) bool {
	if len(a.Sessions) == 0 || len(a.Views) == 0 {
		return false
	}
	for _, s := range a.Sessions {
		_ = s.IsChild()
		_ = s.SessionKind()
		_ = s.SpawnOriginID()
		_ = s.ParentID()
		_, _ = s.TopLevelAncestor(func(string) (session.Summary, bool) { return session.Summary{}, false })
		_ = s.IsSubsession()
		s.Pinned = true
	}
	cp := a.Sessions[0]
	cp.Title = "local-value-copy"
	for k, v := range a.Views {
		if k == id && v == target {
			return a.Sessions[0].IsChild()
		}
	}
	return a.Views[id] == target && a.CurrentID == id
}
""",
            },
        ),
        (
            "POS-R5-independent-same-name-struct-and-external-fields",
            "internal/app/state/app.go",
            {
                "internal/app/pluginviews/ops/image/good_independent.go": """package image
import (
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/app/state"
	"plume/internal/core/session"
)
type imagePublishEvent struct {
	Sessions *[]pluginapi.BrowserTabView
}
type independentBox struct {
	CurrentID string
	Sessions  []session.Summary
	Views     map[string]*state.SessionView
}
func (b *independentBox) ReplaceSessionList(list []session.Summary) { b.Sessions = list }
func goodIndependent(ev imagePublishEvent, resp pluginapi.WebSurfaceStateResponse) {
	if ev.Sessions != nil {
		_ = *ev.Sessions
	}
	ev.Sessions = nil
	resp.Tabs = nil
	box := &independentBox{
		CurrentID: "ok",
		Sessions:  []session.Summary{{ID: "s1"}},
		Views:     map[string]*state.SessionView{"s1": {}},
	}
	box.CurrentID = "next"
	box.Sessions[0].Pinned = true
	box.Views["s2"] = &state.SessionView{}
	delete(box.Views, "s1")
	box.ReplaceSessionList(nil)
}
""",
            },
        ),
        (
            "POS-R5-shadowing-and-local-rebind",
            "internal/app/state/app.go",
            {
                "internal/app/sidebar/projects/good_r5_shadow_rebind.go": """package projects
import (
	"slices"
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func goodShadowAndRebind(a *state.App, flag bool) {
	list := a.Sessions
	{
		list := make([]session.Summary, 1)
		list[0].Pinned = true
	}
	_ = len(list)

	rebound := a.Sessions
	rebound = make([]session.Summary, 1)
	rebound[0].Pinned = true

	branchRebound := a.Sessions
	if flag {
		branchRebound = slices.Clone(a.Sessions)
	} else {
		branchRebound = make([]session.Summary, 1)
	}
	branchRebound[0].Title = "safe"

	views := a.Views
	views = map[string]*state.SessionView{}
	views["k"] = &state.SessionView{}
	delete(views, "k")
}
""",
            },
        ),
        (
            "POS-R5-independent-copy-sort-and-sources",
            "internal/app/state/app.go",
            {
                "internal/app/sidebar/projects/good_r5_copies.go": """package projects
import (
	"maps"
	"slices"
	"sort"
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func goodCopiesAndSources(a *state.App) {
	past, idx := a.HistorySnapshot()
	slices.Sort(past)
	_ = idx
	if dv := a.DraftView(); dv != nil { dv.Loading = false }
	local := struct{ Draft, HistoryIdx int; History []string }{History: []string{"local"}}
	local.Draft++
	local.History[local.HistoryIdx] = "edited"
	x, y := make([]session.Summary, 1), a.Sessions
	x, y = y, x
	y[0].Title = "local"
	rows := a.Sessions
	edit := func() { rows[0].Pinned = true }
	rows = slices.Clone(rows)
	edit()

	cloned := slices.Clone(a.Sessions)
	sort.Slice(cloned, func(i, j int) bool { return cloned[i].UpdatedAt > cloned[j].UpdatedAt })
	slices.SortFunc(cloned, func(x, y session.Summary) int { return 0 })

	spread := append([]session.Summary(nil), a.Sessions...)
	sort.SliceStable(spread, func(i, j int) bool { return spread[i].ID < spread[j].ID })

	buf := make([]session.Summary, len(a.Sessions))
	copy(buf, a.Sessions)
	buf[0].Pinned = true

	var grouped []session.Summary
	for _, s := range a.Sessions {
		if s.Pinned {
			grouped = append(grouped, s)
		}
	}
	sort.SliceStable(grouped, func(i, j int) bool { return grouped[i].UpdatedAt > grouped[j].UpdatedAt })

	vClone := maps.Clone(a.Views)
	delete(vClone, "id")
	dst := map[string]*state.SessionView{}
	maps.Copy(dst, a.Views)
	delete(dst, "id")
}
""",
            },
        ),
        (
            "POS-R5-view-internal-fields-and-plugin-private",
            "internal/app/state/app.go",
            {
                "internal/app/shell/good_r5_view_fields.go": """package shell
import "plume/internal/app/state"
type pluginPrivateState struct {
	sessions []string
	views    map[string]int
}
func goodViewInternalAndPluginPrivate(a *state.App, id string) {
	if v := a.Views[id]; v != nil {
		v.Loading = true
		v.SetGroupOpen("k", true)
	}
	if a.Views[id] != nil {
		a.Views[id].Loading = false
	}
	ps := &pluginPrivateState{
		sessions: []string{"a"},
		views:    map[string]int{"a": 1},
	}
	ps.sessions[0] = "b"
	ps.views["b"] = 2
	delete(ps.views, "a")
}
""",
            },
        ),
        (
            "POS-R5-readonly-helpers-and-callbacks",
            "internal/app/state/app.go",
            {
                "internal/app/settings/dialog/good_r5_helpers.go": """package dialog
import (
	"plume/internal/app/state"
	"plume/internal/core/session"
)
type dialogView struct {
	sessions func() []session.Summary
	views    func() map[string]*state.SessionView
}
func newDialogView(a *state.App) *dialogView {
	return &dialogView{
		sessions: func() []session.Summary { return a.Sessions },
		views:    func() map[string]*state.SessionView { return a.Views },
	}
}
func signatureReadOnlyHelper(sessions []session.Summary) int {
	total := 0
	for i := range sessions {
		item := &sessions[i]
		if item.Archived {
			continue
		}
		if item.SpawnOriginID() != "" || item.ID != "" {
			total++
		}
	}
	return total
}
func countViewsHelper(views map[string]*state.SessionView) int {
	n := 0
	for _, v := range views {
		if v != nil && v.Loading {
			n++
		}
	}
	return n
}
func (d *dialogView) goodReadCallbacks() int {
	return signatureReadOnlyHelper(d.sessions()) + countViewsHelper(d.views())
}
""",
            },
        ),
        (
            "POS-R4-domain-view-state-app-main-thread",
            "internal/app/state/app.go",
            {
                "internal/app/chat/composer/good_view_state_app.go": """package composer
import "plume/internal/app/state"
type view struct {
	a *state.App
}
func (v *view) saveOnMainThread() {
	v.a.SavePreferences()
}
""",
            },
        ),
        (
            "POS-R4-session-actions-main-dispatch-and-unrelated-fields",
            "internal/app/state/app.go",
            {
                "internal/app/chat/otherwf/other.go": """package otherwf
type SessionActions interface {
	OpenSession(sessionID string)
}
""",
                "internal/app/chat/composer/good_session_actions.go": """package composer
import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"plume/internal/app/chat/otherwf"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
)

type SessionSyncHost struct {
	SessionActions statewf.SessionActions
	SyncTag        string
	OnSyncDone     func()
}

type Host struct {
	SessionSyncHost
	UnrelatedFn func()
	Label       string
}

type ShadowedHost struct {
	SessionSyncHost
	SessionActions string
}

type EmbeddedDirectActionsHost struct {
	statewf.SessionActions
	OtherFn func()
}

func safeNoop() {}

func goodSessionActionsMainThread(h *Host, direct *EmbeddedDirectActionsHost) {
	h.SessionActions.OpenSession("s1")
	h.SessionActions.ShowSession("s1")
	_ = h.SessionActions.SessionTitleByID("s1")
	h.SessionActions.ReloadSessions()
	_ = h.SessionActions.DiscardDraft()

	fn := h.SessionActions.OpenSession
	fn("s2")
	direct.SessionActions.ReloadSessions()
}

func goodSessionActionsInDispatch(
	rt *state.Runtime,
	nativeWin *mygo.Window,
	uiCtx *ui.Context,
	h *Host,
) {
	cur := ui.Current()
	fn := h.SessionActions.ReloadSessions
	rt.Spawn(func() {
		if h.SessionActions != nil {
			rt.Dispatch(func() {
				h.SessionActions.OpenSession("s1")
			})
			rt.Dispatch(h.SessionActions.ReloadSessions)
			rt.Dispatch(fn)
		}
		nativeWin.Update(func() {
			h.SessionActions.ShowSession("s1")
		})
		uiCtx.Post(func() {
			_ = h.SessionActions.DiscardDraft()
		})
		cur.Post(func() {
			_ = h.SessionActions.SessionTitleByID("s1")
		})
	})
	time.AfterFunc(time.Second, func() {
		localFn := h.SessionActions.ReloadSessions
		rt.Dispatch(localFn)
	})
}

func goodUnrelatedFieldsAndNonWorkflowIface(
	rt *state.Runtime,
	h *Host,
	shadow *ShadowedHost,
	direct *EmbeddedDirectActionsHost,
	other otherwf.SessionActions,
) {
	go func() {
		_ = h.Label
		_ = h.SyncTag
		h.UnrelatedFn()
		h.OnSyncDone()
		_ = shadow.SessionActions
		direct.OtherFn()
		other.OpenSession("not-state-workflow")
	}()
	go h.UnrelatedFn()
	rt.Spawn(h.OnSyncDone)
	time.AfterFunc(time.Second, direct.OtherFn)

	reassigned := h.SessionActions.ReloadSessions
	reassigned = safeNoop
	go reassigned()
	rt.Spawn(reassigned)
}
""",
            },
        ),
        (
            "POS-R4-workspace-nav-and-overlay-reader-dispatch-and-unrelated",
            "internal/app/state/app.go",
            {
                "internal/app/panel/preview/good_nav_overlay.go": """package preview
import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
)

type SubHost struct {
	WorkspaceNav statewf.WorkspaceNavigator
	OverlayState statewf.OverlayStateReader
	SafeTag      string
}

type Host struct {
	SubHost
	UnrelatedFn func()
}

func goodNavOverlayMainThread(h *Host) {
	h.WorkspaceNav.OpenFilePreview("README.md")
	h.WorkspaceNav.OpenPlanPanel("s1", "r1", "Plan", "", "# md")
	_ = h.WorkspaceNav.OpenURL("https://example.com", "s1", false)
	_ = h.OverlayState.HasModalBackdropOpen()
	_ = h.OverlayState.WatchModalBackdropOpen()
	_ = h.OverlayState.WatchAnyOverlayOpen()
}

func goodNavOverlayDispatchedAndUnrelated(
	rt *state.Runtime,
	nativeWin *mygo.Window,
	uiCtx *ui.Context,
	h *Host,
) {
	rt.Spawn(func() {
		_ = h.SafeTag
		h.UnrelatedFn()
		rt.Dispatch(func() {
			h.WorkspaceNav.OpenFilePreview("README.md")
			_ = h.OverlayState.HasModalBackdropOpen()
		})
		nativeWin.Update(func() {
			_ = h.OverlayState.WatchModalBackdropOpen()
		})
		uiCtx.Post(func() {
			_ = h.OverlayState.WatchAnyOverlayOpen()
		})
	})
	time.AfterFunc(time.Second, func() {
		fn := h.WorkspaceNav.OpenFilePreview
		rt.Dispatch(func() { fn("README.md") })
	})
}
""",
            },
        ),
        (
            "POS-R4-reactive-atomic-dispatch-and-rule1-exempt",
            "internal/app/state/app.go",
            {
                "internal/app/shell/otherstore/store.go": """package otherstore
type Store struct{ Count int }
func (s *Store) Load() int { return s.Count }
""",
                "internal/app/shell/good_reactive_backdrop.go": """package shell

import (
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"plume/internal/app/shell/otherstore"
	"plume/internal/app/state"
)

type embeddedSignals struct {
	memo     *ui.Memo[string]
	selector ui.Selector[string]
	reader   ui.Reader[int]
	set      *ui.Set[string]
	async    *ui.Async[string]
	animated *ui.Animated
}

type backdropRuntime struct {
	embeddedSignals
	gen           atomic.Uint64
	thumbReadyRev *ui.Signal[uint64]
	store         *ui.Store[int]
	nonReactive   *otherstore.Store
	elem          ui.Element
}

func (rt *backdropRuntime) notifyThumbReady() {
	if rt != nil && rt.thumbReadyRev != nil {
		rt.thumbReadyRev.Set(rt.thumbReadyRev.Peek() + 1)
	}
}

type reactiveHost struct {
	PostUI func(func())
	rt     *backdropRuntime
}

// 正例：kindReactiveHandle 严禁加入 Rule 1，包级 map 以响应式句柄或其宿主结构体为键不得误报。
var reactiveHandleMap = map[*ui.Signal[uint64]]bool{}
var reactiveHostMap = map[*backdropRuntime]bool{}

func goodBackdropAndAllReactiveInDispatch(
	a *state.App,
	rt *backdropRuntime,
	host *reactiveHost,
	nativeWin *mygo.Window,
	uiCtx *ui.Context,
) {
	postUI := host.PostUI
	go func() {
		// 宿主结构体含响应式信号字段时，绝不标外层宿主或设 embedsUISubstate；合法跨线程 atomic 与非 mygo/ui Store 必须 0 误报。
		_ = rt.gen.Load()
		rt.gen.Add(1)
		_ = rt.nonReactive.Load()
		if rt.thumbReadyRev != nil {
			a.RT.Dispatch(func() {
				rt.notifyThumbReady()
				_ = rt.store.Peek()
				_ = rt.memo.Get()
				_ = rt.selector.Peek()
				_ = rt.reader.Get()
				_ = rt.set.Has("a")
				_ = rt.async.Peek()
				rt.animated.Set(1)
			})
		}
		nativeWin.Update(func() {
			rt.thumbReadyRev.Notify()
		})
		uiCtx.Post(func() {
			rt.store.Set(2)
		})
		if postUI != nil {
			postUI(func() {
				rt.notifyThumbReady()
			})
		}
	}()
	// 仅在受控调度器中传递方法值合法放行。
	a.RT.Spawn(func() {
		a.RT.Dispatch(rt.thumbReadyRev.Notify)
	})
}
""",
            },
        ),
        (
            "POS-R5a-R5d-route-b-locked-and-shortlived-memo",
            "internal/app/state/app.go",
            {
                "internal/app/state/app.go": """package state

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/core/session"
)

type Preferences struct{ Theme string }
func (p Preferences) Mode() string { return p.Theme }

type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type DemoReactiveSignals struct {
	Open *ui.Signal[bool]
}
type SettingsUIState struct {
	Reactive *DemoReactiveSignals
}
type ComposerUIState struct{}
type CmdKUIState struct{ Open bool }
type ModelMenuUIState struct{}
func (m *ModelMenuUIState) SetOpen(bool) {}
type PopoutWindow interface{ Update(func()) }
type SessionPopoutWindow struct{ SessionID string }
type WindowScope struct {
	CmdK CmdKUIState
	Win  PopoutWindow
}
func (w *WindowScope) CloseTransientPopovers()          {}
func (w *WindowScope) EnsurePane(id string) *PaneScope { return nil }
type PaneScope struct {
	ModelMenu ModelMenuUIState
	PermOpen  bool
}
func (p *PaneScope) SyncSignals() {}
type AcItemsCacheKey struct{ CurrentID string }

type SessionView struct {
	Id       string
	Loading  bool
	Disposed bool
}
func (v *SessionView) SetGroupOpen(key string, open bool) {}

type App struct {
	RT               *Runtime
	Prefs            Preferences
	Host             HostBridgeState
	Workspace        WorkspaceUIState
	SessionWindows   map[string]*SessionPopoutWindow
	Settings         SettingsUIState
	Composer         ComposerUIState
	Sessions         []session.Summary
	draft            *SessionView
	history          []string
	historyIdx       int
	Views            map[string]*SessionView
	CurrentID        string
	Appearance       *ui.Signal[int]
	PendingToasts    []string
	DataDir          string
}

func (a *App) FindSession(id string) (string, bool) { return "", false }
func (a *App) PushToast(msg string)                 {}
func (a *App) CurrentView() *SessionView            { return a.draft }
func (a *App) DraftView() *SessionView              { return a.draft }
func (a *App) SavePreferences()                     {}
func (a *App) MainWindow() *WindowScope             { return nil }
func (a *App) PaneScopeFor(id string) *PaneScope    { return nil }
func (a *App) CommitActiveSession(id string)        { a.CurrentID = id }
""",
                "internal/app/state/session_collections.go": """package state

import "plume/internal/core/session"

func (a *App) CreateDraftView() *SessionView {
	a.draft = &SessionView{}
	return a.draft
}
func (a *App) DetachDraftView(expected *SessionView) bool {
	if a.draft != expected {
		return false
	}
	a.draft = nil
	return true
}
func (a *App) PushHistory(id string) {
	a.history = append(a.history, id)
	a.historyIdx = len(a.history) - 1
}
func (a *App) ReplaceCurrentHistory(expected, id string) {
	if a.history[a.historyIdx] == expected {
		a.history[a.historyIdx] = id
	}
}
func (a *App) ReplaceSessionList(list []session.Summary) {
	a.Sessions = list
}
func (a *App) AttachSessionView(id string, view *SessionView) bool {
	if a.Views == nil {
		a.Views = map[string]*SessionView{}
	}
	a.Views[id] = view
	return true
}
func (a *App) DetachSessionView(id string, expected *SessionView) bool {
	if a.Views[id] == expected {
		delete(a.Views, id)
		return true
	}
	return false
}
""",
                "internal/app/shell/app.go": """package shell

import "plume/internal/app/state"

type app struct {
	state.App
	ok bool
}

func newApp() *app {
	return &app{App: state.App{Views: map[string]*state.SessionView{}}}
}
""",
                "internal/app/shell/good_signal_reads_and_unprotected_writes.go": """package shell

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
)

// 短生命周期视图渲染上下文持有 *ui.Memo 合法放行（不可达自 App/WindowScope/PaneScope/SessionView/TabState）。
type pickerRenderCtx struct {
	layoutMemo *ui.Memo[string]
}

func goodReadsAndNonProtectedSignals(a *state.App, rc *pickerRenderCtx) string {
	_ = a.CurrentID
	_ = a.DraftView()
	_ = len(a.Sessions)
	_ = len(a.Views)
	if rc != nil && rc.layoutMemo != nil {
		_ = rc.layoutMemo.Get()
	}

	// 非 6 个受保护槽位的白名单内其余导出信号完全放行。
	a.Appearance.Set(1)
	a.Appearance.Update(func(v int) int { return v + 1 })
	a.Appearance.Notify()
	a.Settings.Reactive.Open.Set(true)
	a.Settings.Reactive.Open.Update(func(v bool) bool { return !v })
	a.Settings.Reactive.Open.Notify()
	return a.CurrentID
}
""",
                "internal/app/shell/viewhost/valid.go": """package viewhost

import "plume/internal/app/state"

type View struct{ *state.App }

func goodShellRead(host *state.App) string {
	host.CommitActiveSession("s1")
	return host.CurrentID
}
""",
                "internal/app/sidebar/projects/valid.go": """package projects

import "plume/internal/app/state"

func goodRead(a *state.App) string {
	return a.CurrentID
}
""",
            },
        ),
        (
            "POS-R4-w41-pane-interaction-and-domain-host-safe",
            "internal/app/state/app.go",
            {
                "internal/app/state/kit/pane/composer_state.go": """package pane
type ComposerModel struct{ ID string }
type ComposerAutocompleteState struct {
	Open bool
}
func (ac *ComposerAutocompleteState) Clear() { ac.Open = false }
type ComposerDraftState struct {
	Input string
}
""",
                "internal/app/state/interaction/transcript/transcript.go": """package transcript
type ChatMessage struct{ Text string }
type ToolCallEntry struct{ Done bool }
type TranscriptViewport struct{ Offset float32 }
func (vp *TranscriptViewport) ScrollToBottom() { vp.Offset = 0 }
type TranscriptItem struct{ Key string }
type StreamSignals struct{ Active bool }
type ReplyRevealGate struct{ Pending bool }
type SelectionQuoteState struct{ Active bool }
type TurnFooterStats struct{ Tokens int }
""",
                "internal/app/state/interaction/overlay/overlay.go": """package overlay
type RevertModalState struct{ Open bool }
type ConfirmDialogState struct{ Open bool }
func (d *ConfirmDialogState) Close() { d.Open = false }
""",
                "internal/app/state/interaction/navigation/navigation.go": """package navigation
type ProjectMenuState struct{ ProjectID string }
type StageNavSnapshot struct{ ActiveID string }
""",
                "internal/app/state/interaction/diagnostics/diagnostics.go": """package diagnostics
type SubagentTaskState string
type SetupBarState struct{ Active bool }
type ContextInventoryState struct{ Expanded bool }
""",
                "internal/app/state/interaction/update/update.go": """package update
type UpdateState struct{ DialogOpen bool }
type UpdateProgress struct{ Downloaded int64 }
""",
                "internal/app/state/interaction/welcome/welcome.go": """package welcome
type FoxIntroUIState struct{ Playing bool }
""",
                "internal/app/settings/providers/valid_host.go": """package providers

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	statediag "plume/internal/app/state/interaction/diagnostics"
	statenav "plume/internal/app/state/interaction/navigation"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	statetr "plume/internal/app/state/interaction/transcript"
	stateupd "plume/internal/app/state/interaction/update"
	statewelcome "plume/internal/app/state/interaction/welcome"
	"plume/internal/app/state/kit/pane"
)

type SettingsModelsState struct {
	Editing bool
	Dirty   bool
	rev     *ui.Signal[uint64]
}

func (s *SettingsModelsState) SetOpen(open bool) { s.Editing = open }

type ScriptsSettingsState struct {
	Open  bool
	Dirty bool
	store *ui.Store[int]
}

func (s *ScriptsSettingsState) SetOpen(open bool) { s.Open = open }
func (s *ScriptsSettingsState) Reset()            { s.Open = false; s.Dirty = false }

type Deps struct {
	OnSaved func()
	Tag     string
}

type Host struct {
	Deps

	Models  *SettingsModelsState
	Scripts ScriptsSettingsState
	elemBox *elemCacheState
}

type elemCacheState struct {
	anchor ui.Element
	query  string
}

func goodMainThreadAndControlledDispatch(
	a *state.App,
	h *Host,
	ac *pane.ComposerAutocompleteState,
	draft *pane.ComposerDraftState,
	msg *statetr.ChatMessage,
	tc *statetr.ToolCallEntry,
	vp *statetr.TranscriptViewport,
	item *statetr.TranscriptItem,
	ss *statetr.StreamSignals,
	gate *statetr.ReplyRevealGate,
	sq *statetr.SelectionQuoteState,
	rev *stateoverlay.RevertModalState,
	dlg *stateoverlay.ConfirmDialogState,
	pm *statenav.ProjectMenuState,
	bar *statediag.SetupBarState,
	inv *statediag.ContextInventoryState,
	upd *stateupd.UpdateState,
	fox *statewelcome.FoxIntroUIState,
	model pane.ComposerModel,
	stats statetr.TurnFooterStats,
	navSnap statenav.StageNavSnapshot,
	prog stateupd.UpdateProgress,
	taskState statediag.SubagentTaskState,
	nativeWin *mygo.Window,
	uiCtx *ui.Context,
) {
	// 1. 主线程直接读写全部合法放行。
	ac.Open = true
	draft.Input = "hello"
	msg.Text = "ok"
	tc.Done = true
	vp.ScrollToBottom()
	item.Key = "k1"
	ss.Active = true
	gate.Pending = false
	sq.Active = true
	rev.Open = false
	dlg.Close()
	pm.ProjectID = "p1"
	bar.Active = true
	inv.Expanded = true
	upd.DialogOpen = true
	fox.Playing = true
	h.Models.Editing = true
	h.Scripts.SetOpen(true)

	// 主线程先拷贝标量快照后供后台只读，以及受控调度方法值传递均合法放行。
	wasEditing := h.Models.Editing
	resetFn := h.Scripts.Reset
	cur := ui.Current()

	a.RT.Spawn(func() {
		// 2. 后台协程访问 Host 上无关普通回调、只读标量字段、nil 判空与纯值 DTO 均合法放行。
		if h.OnSaved != nil {
			h.OnSaved()
		}
		_ = h.Tag
		_ = wasEditing
		_ = model.ID
		_ = stats.Tokens
		_ = navSnap.ActiveID
		_ = prog.Downloaded
		_ = taskState
		if h.Models != nil {
			// 3. 经 RT.Dispatch 回到主线程修改全部 UI 状态合法放行。
			a.RT.Dispatch(func() {
				ac.Clear()
				draft.Input = ""
				msg.Text = "done"
				tc.Done = true
				vp.ScrollToBottom()
				rev.Open = true
				pm.ProjectID = "p2"
				bar.Active = false
				inv.Expanded = false
				upd.DialogOpen = false
				fox.Playing = false
				h.Models.Editing = false
				h.Scripts.SetOpen(false)
				if h.elemBox != nil {
					h.elemBox.query = "ok"
				}
			})
		}
		a.RT.Dispatch(resetFn)
		// 4. 经 Window.Update / uiCtx.Post / ui.Current().Post 回到主线程均合法放行。
		nativeWin.Update(func() {
			dlg.Close()
			h.Models.Dirty = false
		})
		uiCtx.Post(func() {
			ac.Open = false
			h.Scripts.Dirty = false
		})
		cur.Post(func() {
			vp.Offset = 12
		})
	})
}
""",
            },
        ),
        (
            "POS-R5f-state-no-reexport-valid-decls-and-tests",
            "internal/app/state/app.go",
            {
                "internal/app/state/kit/pane/pane.go": """package pane
type Foo struct{ ID string }
func NewFoo() *Foo { return &Foo{} }
""",
                "internal/app/state/valid_decls.go": """package state

import (
	"time"
	"plume/internal/app/state/kit/pane"
)

type CustomBox struct {
	Item pane.Foo
}
type LocalID string
func (id LocalID) String() string { return string(id) }
type samePkgAlias = LocalID

var ExportedCount = 1
var ExportedStdDuration = time.Second
var localMethodRef = LocalID.String
var localFnRef = pane.NewFoo
""",
                "internal/app/state/valid_alias_test.go": """package state
import "plume/internal/app/state/kit/pane"
type TestFoo = pane.Foo
var TestNewFoo = pane.NewFoo
""",
                "internal/app/state/kit/valid_alias_test.go": """package kit
import "plume/internal/app/state/kit/pane"
type TestKitFoo = pane.Foo
var TestKitNewFoo = pane.NewFoo
""",
            },
        ),
        (
            "POS-r6-buildpanellive-and-string-literal",
            "internal/app/state/app.go",
            {
                "internal/app/panel/frame/valid_live.go": """package frame
func BuildPanelLive() {}
""",
                "internal/app/desktop/stage/valid_literal_test.go": """package stage
import "testing"
func TestNoChatSplitRatioLiteral(t *testing.T) {
	const key = "chatSplitRatio"
	_ = key
}
""",
            },
        ),
    ]
    for name, app_file, extra_files in pos_cases:
        tmp = tempfile.mkdtemp(prefix=f"plume-ast-{name}-")
        try:
            make_clean_fixture(tmp, app_file=app_file)
            for rel, content in extra_files.items():
                write_file(tmp, rel, content)
            rc, out, err = run_gate(repo_root, tmp)
            if rc != 0:
                failures.append(f"[{name}] 期望通过却失败: rc={rc}\nstdout={out}\nstderr={err}")
            else:
                record_pass(name, out.strip())
        finally:
            shutil.rmtree(tmp, ignore_errors=True)

    # --- B. CLI 参数严格校验 ---
    cli_cases: list[tuple[str, list[str], str]] = [
        ("CLI-unknown-flag", ["--unknown-flag"], "未知参数"),
        ("CLI-extra-arg", ["--self-test", "extra"], "参数过多"),
    ]
    for name, cli_args, expect_substr in cli_cases:
        rc, out, err = run_gate(repo_root, None, cli_args)
        if rc == 0:
            failures.append(f"[{name}] 期望拒绝未知参数却返回 0: stdout={out}")
        elif expect_substr not in err:
            failures.append(f"[{name}] 未命中预期提示 {expect_substr!r}; stderr={err}")
        else:
            record_pass(name, f"精确拒绝 ({expect_substr}, rc={rc})")

    # --- B2. 不安全缓存目录（0777 权限）安全回退至 mktemp -d 校验 ---
    sec_tmp = tempfile.mkdtemp(prefix="plume-ast-sec-")
    sec_cache = tempfile.mkdtemp(prefix="plume-ast-badcache-")
    try:
        make_clean_fixture(sec_tmp)
        unsafe_dir = os.path.join(sec_cache, "plume-ci-ast")
        os.makedirs(unsafe_dir, exist_ok=True)
        os.chmod(unsafe_dir, 0o777)
        env = os.environ.copy()
        env["PLUME_CHECK_ROOT"] = sec_tmp
        env["XDG_CACHE_HOME"] = sec_cache
        proc = subprocess.run(
            ["bash", os.path.join(repo_root, "scripts/ci/check-app-concurrency.sh")],
            cwd=repo_root,
            env=env,
            capture_output=True,
            text=True,
        )
        if proc.returncode != 0:
            failures.append(f"[SEC-unsafe-cache-fallback] 安全回退失败: rc={proc.returncode}\nstderr={proc.stderr}")
        elif os.listdir(unsafe_dir):
            failures.append(f"[SEC-unsafe-cache-fallback] 不应向非 0700 缓存目录写入产物: {os.listdir(unsafe_dir)}")
        else:
            record_pass("SEC-unsafe-cache-fallback", "拒绝 0777 缓存目录并安全回退 mktemp -d 通过")
    finally:
        shutil.rmtree(sec_tmp, ignore_errors=True)
        shutil.rmtree(sec_cache, ignore_errors=True)

    # --- C. 空扫描与关键结构缺失防误绿守卫 ---
    guard_cases: list[tuple[str, dict[str, str], str]] = [
        ("GUARD-empty-internal-app", {}, "internal/app 下未扫描到任何生产 Go 文件"),
        (
            "GUARD-missing-state-pkg",
            {"internal/app/shell/app.go": "package shell\n"},
            "缺少必需的关键包 internal/app/state",
        ),
        (
            "GUARD-missing-state-app-struct",
            {
                "internal/app/state/agent_runtime.go": "package state\ntype Runtime struct{}\n",
                "internal/app/shell/app.go": "package shell\n",
            },
            "未找到 type App struct 定义",
        ),
    ]
    fields = [
        ("CurrentID", "CurrentID", "string"),
        ("Sessions", "Sessions", "[]string"),
        ("Views", "Views", "map[string]*SessionView"),
        ("Draft", "draft", "*SessionView"),
        ("History", "history", "[]string"),
        ("HistoryIdx", "historyIdx", "int"),
    ]
    for slot, fname, _ in fields:
        members = "\n".join(f"{k} {typ}" for s, k, typ in fields if s != slot)
        guard_cases.append((
            f"GUARD-missing-state-{slot.lower()}",
            {
                "internal/app/state/agent_runtime.go": "package state\ntype Runtime struct{}\n",
                "internal/app/state/app.go": (
                    "package state\ntype SessionView struct{}\n"
                    f"type App struct {{\nRT *Runtime\n{members}\n}}\n"
                ),
                "internal/app/shell/app.go": "package shell\n",
            },
            f"state.App 缺少必需的受保护核心字段 {slot}",
        ))

    for name, files, expect_substr in guard_cases:
        tmp = tempfile.mkdtemp(prefix=f"plume-ast-{name}-")
        try:
            os.makedirs(os.path.join(tmp, "internal", "app"), exist_ok=True)
            for rel, content in files.items():
                write_file(tmp, rel, content)
            rc, out, err = run_gate(repo_root, tmp)
            if rc == 0:
                failures.append(f"[{name}] 期望防空扫描报错却误绿放行! stdout={out}")
            elif expect_substr not in err:
                failures.append(f"[{name}] 未命中预期提示 {expect_substr!r}; stderr:\n{err}")
            else:
                record_pass(name, f"防误绿命中 ({expect_substr})")
        finally:
            shutil.rmtree(tmp, ignore_errors=True)

    # --- D. 独立单责反例矩阵（每条验证预期提示与精确 文件:行）---
    # 元组：(用例名, 目标文件路径, 文件内容, 预期错误信息子串, 预期精确位置子串, 是否删去默认 state/app.go)
    neg_cases: list[tuple[str, str, str, str, str, bool]] = [
        # Rule 1: UI 指针外挂 Map
        (
            "R1a-var-block-ui-ptr-map",
            "internal/app/panel/git/bad_map.go",
            """package git
import "plume/internal/app/state"
var (
	other = 1
	leak  = map[*state.SessionView]int{}
)
""",
            "禁止声明包级 UI 指针外挂表",
            "internal/app/panel/git/bad_map.go:5:",
            False,
        ),
        (
            "R1b-import-alias-ui-ptr-map",
            "internal/app/panel/git/bad_alias_map.go",
            """package git
import st "plume/internal/app/state"
var leak = map[*st.SessionView]int{}
""",
            "禁止声明包级 UI 指针外挂表",
            "internal/app/panel/git/bad_alias_map.go:3:",
            False,
        ),
        (
            "R1c-named-map-type-ui-ptr",
            "internal/app/panel/git/bad_named_map.go",
            """package git
import st "plume/internal/app/state"
type viewIndex map[*st.SessionView]int
var globalIndex viewIndex
""",
            "禁止声明包级 UI 指针外挂表",
            "internal/app/panel/git/bad_named_map.go:4:",
            False,
        ),
        (
            "R1d-nested-struct-wrapped-ui-ptr-key",
            "internal/app/panel/git/bad_nested_struct_key.go",
            """package git
import st "plume/internal/app/state"
type inner struct {
	view *st.SessionView
}
type outer struct {
	in inner
	id string
}
var cache = map[outer]bool{}
""",
            "含 UI 指针字段的结构体键",
            "internal/app/panel/git/bad_nested_struct_key.go:10:",
            False,
        ),
        (
            "R1e-local-host-ptr-map-alias",
            "internal/app/panel/git/bad_local_map.go",
            """package git
import st "plume/internal/app/state"
func f() {
	_ = map[*st.App]bool{}
}
""",
            "禁止以顶层 UI 宿主指针为键",
            "internal/app/panel/git/bad_local_map.go:4:",
            False,
        ),
        (
            "R1f-pkg-map-windowscope",
            "internal/app/desktop/overlays/bad_win_map.go",
            """package overlays
import "plume/internal/app/state"
var leak = map[*state.WindowScope]int{}
""",
            "禁止声明包级 UI 指针外挂表 map[*state.WindowScope]...",
            "internal/app/desktop/overlays/bad_win_map.go:3:",
            False,
        ),
        (
            "R1g-pkg-map-panescope",
            "internal/app/chat/composer/bad_pane_map.go",
            """package composer
import st "plume/internal/app/state"
var leak = map[*st.PaneScope]int{}
""",
            "禁止声明包级 UI 指针外挂表 map[*state.PaneScope]...",
            "internal/app/chat/composer/bad_pane_map.go:3:",
            False,
        ),
        (
            "R1h-pkg-map-frame-controller",
            "internal/app/shell/bad_ctrl_pkg_map.go",
            """package shell
import "plume/internal/app/panel/frame"
var leak = map[*frame.Controller]int{}
""",
            "禁止声明包级 UI 指针外挂表 map[*frame.Controller]...",
            "internal/app/shell/bad_ctrl_pkg_map.go:3:",
            False,
        ),
        (
            "R1i-pkg-map-frame-controller-alias-nested",
            "internal/app/shell/bad_ctrl_nested_pkg_map.go",
            """package shell
import pf "plume/internal/app/panel/frame"
type inner struct {
	ctrl *pf.Controller
}
type outer struct {
	in inner
	id string
}
var leak = map[outer]bool{}
""",
            "含 UI 指针字段的结构体键",
            "internal/app/shell/bad_ctrl_nested_pkg_map.go:10:",
            False,
        ),
        (
            "R1j-local-map-frame-controller-alias",
            "internal/app/shell/bad_ctrl_local_map.go",
            """package shell
import pf "plume/internal/app/panel/frame"
func bad() {
	_ = map[*pf.Controller]bool{}
}
""",
            "禁止以顶层 UI 宿主指针为键的 map[*frame.Controller]...",
            "internal/app/shell/bad_ctrl_local_map.go:4:",
            False,
        ),
        (
            "R1k-local-map-frame-controller-type-alias",
            "internal/app/shell/bad_ctrl_type_alias_map.go",
            """package shell
import "plume/internal/app/panel/frame"
type ctrlPtr = *frame.Controller
func bad() {
	_ = map[ctrlPtr]bool{}
}
""",
            "禁止以顶层 UI 宿主指针为键的 map[*frame.Controller]...",
            "internal/app/shell/bad_ctrl_type_alias_map.go:5:",
            False,
        ),
        (
            "R1l-local-map-frame-controller-nested-struct",
            "internal/app/shell/bad_ctrl_local_nested.go",
            """package shell
import pf "plume/internal/app/panel/frame"
type inner struct {
	ctrl *pf.Controller
}
type outer struct {
	in inner
}
func bad() {
	_ = map[outer]bool{}
}
""",
            "含顶层 UI 宿主指针字段的结构体键",
            "internal/app/shell/bad_ctrl_local_nested.go:10:",
            False,
        ),
        (
            "R1m-same-pkg-map-frame-controller",
            "internal/app/panel/frame/bad_same_pkg_map.go",
            """package frame
func bad() {
	_ = map[*Controller]int{}
}
""",
            "禁止以顶层 UI 宿主指针为键的 map[*frame.Controller]...",
            "internal/app/panel/frame/bad_same_pkg_map.go:3:",
            False,
        ),
        # Rule 2: 互斥锁白名单、多字段配额、类型别名、new 分配与包级锁禁令
        (
            "R2a-non-allowlist-ui-mutex",
            "internal/app/settings/dialog/bad_lock.go",
            """package dialog
import "sync"
type S struct {
	mu sync.Mutex
}
""",
            "禁止引入 sync.Mutex/RWMutex",
            "internal/app/settings/dialog/bad_lock.go:4:",
            False,
        ),
        (
            "R2b-state-subdir-mutex",
            "internal/app/state/interaction/diagnostics/bad_lock.go",
            """package diagnostics
import "sync"
type S struct {
	mu sync.RWMutex
}
""",
            "禁止引入 sync.Mutex/RWMutex",
            "internal/app/state/interaction/diagnostics/bad_lock.go:4:",
            False,
        ),
        (
            "R2c-shell-non-allowlist-mutex",
            "internal/app/shell/turnhost/bad_lock.go",
            """package turnhost
import "sync"
type P struct {
	mu sync.RWMutex
}
""",
            "禁止引入 sync.Mutex/RWMutex",
            "internal/app/shell/turnhost/bad_lock.go:4:",
            False,
        ),
        (
            "R2c2-retired-plugins-registry-mutex",
            "internal/app/state/extensions/plugins/registry.go",
            """package plugins
import "sync"
type Registry struct {
	mu sync.Mutex
}
""",
            "禁止引入 sync.Mutex/RWMutex",
            "internal/app/state/extensions/plugins/registry.go:4:",
            False,
        ),
        (
            "R2d-forbidden-uiMu-name",
            "internal/app/desktop/bridge/desktop.go",
            """package bridge
import "sync"
type Plugin struct {
	uiMu sync.Mutex
}
""",
            "禁止回添已拆除的纯 UI/偏好互斥锁 uiMu",
            "internal/app/desktop/bridge/desktop.go:4:",
            False,
        ),
        (
            "R2e-multi-field-same-decl-overflow",
            "internal/app/desktop/bridge/desktop.go",
            """package bridge
import "sync"
type Plugin struct {
	a, b sync.Mutex
}
""",
            "白名单文件互斥锁数量超过上限（got=2 max=1）",
            "internal/app/desktop/bridge/desktop.go:4:",
            False,
        ),
        (
            "R2f-type-alias-mutex",
            "internal/app/panel/git/bad_alias_lock.go",
            """package git
import sy "sync"
type hiddenLock = sy.Mutex
type S struct {
	mu hiddenLock
}
""",
            "禁止引入 sync.Mutex/RWMutex",
            "internal/app/panel/git/bad_alias_lock.go:5:",
            False,
        ),
        (
            "R2g-new-mutex-alloc",
            "internal/app/panel/git/bad_new_lock.go",
            """package git
import "sync"
func f() {
	_ = new(sync.Mutex)
}
""",
            "禁止引入 sync.Mutex/RWMutex",
            "internal/app/panel/git/bad_new_lock.go:4:",
            False,
        ),
        (
            "R2h-new-pkg-level-mutex-in-allowlist",
            "internal/app/desktop/bridge/desktop.go",
            """package bridge
import "sync"
var pkgMu sync.Mutex
""",
            "禁止新增包级互斥锁（got=1 maxPkg=0）",
            "internal/app/desktop/bridge/desktop.go:3:",
            False,
        ),
        (
            "R2i-struct-allowlist-sibling-file",
            "internal/app/shell/pluginui/htmlhost/lifecycle.go",
            """package htmlhost
import "sync"
type Manager struct {
	mu sync.RWMutex
}
""",
            "禁止引入 sync.Mutex/RWMutex",
            "internal/app/shell/pluginui/htmlhost/lifecycle.go:4:",
            False,
        ),
        (
            "R2j-struct-allowlist-other-struct",
            "internal/app/shell/pluginui/htmlhost/manager.go",
            """package htmlhost
import "sync"
type Manager struct {
	mu sync.RWMutex
}
type Helper struct {
	mu sync.RWMutex
}
""",
            "结构体 Helper 不在精确锁字段白名单内",
            "internal/app/shell/pluginui/htmlhost/manager.go:7:",
            False,
        ),
        (
            "R2k-struct-allowlist-exported-field",
            "internal/app/shell/pluginui/htmlhost/manager.go",
            """package htmlhost
import "sync"
type Manager struct {
	Mu sync.RWMutex
}
""",
            "结构体 Manager.Mu 为导出字段",
            "internal/app/shell/pluginui/htmlhost/manager.go:4:",
            False,
        ),
        (
            "R2l-struct-allowlist-wrong-type-rwmutex",
            "internal/app/shell/pluginui/htmlhost/manager.go",
            """package htmlhost
import "sync"
type Manager struct {
	mu sync.Mutex
}
""",
            "结构体 Manager.mu 锁类型不匹配（got=sync.Mutex want=sync.RWMutex）",
            "internal/app/shell/pluginui/htmlhost/manager.go:4:",
            False,
        ),
        (
            "R2m-struct-allowlist-wrong-type-mutex",
            "internal/app/shell/screenhost/service.go",
            """package screenhost
import "sync"
type Service struct {
	shortcutMu sync.RWMutex
	exportMu   sync.RWMutex
}
""",
            "结构体 Service.exportMu 锁类型不匹配（got=sync.RWMutex want=sync.Mutex）",
            "internal/app/shell/screenhost/service.go:5:",
            False,
        ),
        (
            "R2n-struct-allowlist-pkg-level-mutex",
            "internal/app/shell/pluginui/htmlhost/manager.go",
            """package htmlhost
import "sync"
var pkgMu sync.RWMutex
""",
            "禁止声明包级互斥锁",
            "internal/app/shell/pluginui/htmlhost/manager.go:3:",
            False,
        ),
        (
            "R2o-struct-allowlist-embedded-mutex",
            "internal/app/shell/pluginui/htmlhost/manager.go",
            """package htmlhost
import "sync"
type Manager struct {
	sync.RWMutex
}
""",
            "结构体 Manager 禁止匿名嵌入互斥锁",
            "internal/app/shell/pluginui/htmlhost/manager.go:4:",
            False,
        ),
        (
            "R2p-struct-allowlist-local-mutex",
            "internal/app/shell/screenhost/service.go",
            """package screenhost
import "sync"
func bad() {
	var localMu sync.Mutex
	_ = localMu
}
""",
            "禁止声明局部互斥锁",
            "internal/app/shell/screenhost/service.go:4:",
            False,
        ),
        (
            "R2q-struct-allowlist-unlisted-field",
            "internal/app/shell/screenhost/service.go",
            """package screenhost
import "sync"
type Service struct {
	shortcutMu sync.RWMutex
	exportMu   sync.Mutex
	extraMu    sync.Mutex
}
""",
            "结构体 Service.extraMu 不在精确锁字段白名单内",
            "internal/app/shell/screenhost/service.go:6:",
            False,
        ),
        # Rule 3: 独立拆分 sync.Cond 声明与 sync.NewCond 调用
        (
            "R3a-sync-cond-decl-only",
            "internal/app/panel/git/bad_cond_decl.go",
            """package git
import "sync"
type S struct {
	cond *sync.Cond
}
""",
            "严禁使用 sync.Cond",
            "internal/app/panel/git/bad_cond_decl.go:4:",
            False,
        ),
        (
            "R3b-sync-newcond-call-only",
            "internal/app/panel/git/bad_newcond.go",
            """package git
import sy "sync"
func f() {
	_ = sy.NewCond(nil)
}
""",
            "严禁调用 sync.NewCond",
            "internal/app/panel/git/bad_newcond.go:4:",
            False,
        ),
        # Rule 4: 后台协程、包装闭包、接收者遍历、扩展字段、假 UI 调度器与 builtin Prefs
        (
            "R4a-goroutine-direct-ui-field-write",
            "internal/app/sidebar/projects/bad_goroutine.go",
            """package projects
import "plume/internal/app/state"
func bad(a *state.App) {
	go func() {
		a.DataDir = "race"
	}()
}
""",
            "直接读写主线程 UI 字段 .DataDir",
            "internal/app/sidebar/projects/bad_goroutine.go:5:",
            False,
        ),
        (
            "R4b-goroutine-method-receiver-prefs",
            "internal/app/sidebar/projects/bad_receiver.go",
            """package projects
import "plume/internal/app/state"
func bad(a *state.App) {
	go func() {
		_ = a.Prefs.Mode()
	}()
}
""",
            "直接读写主线程 UI 字段 .Prefs",
            "internal/app/sidebar/projects/bad_receiver.go:5:",
            False,
        ),
        (
            "R4c1-goroutine-pending-toasts",
            "internal/app/sidebar/projects/bad_pending_toasts.go",
            """package projects
import "plume/internal/app/state"
func bad(a *state.App) {
	go func() {
		a.PendingToasts = nil
	}()
}
""",
            "直接读写主线程 UI 字段 .PendingToasts",
            "internal/app/sidebar/projects/bad_pending_toasts.go:5:",
            False,
        ),
        (
            "R4c2-goroutine-draft-method",
            "internal/app/state/bad_draft.go",
            """package state
func bad(a *App) {
	go func() {
		a.draft.SetGroupOpen("k", true)
	}()
}
""",
            "调用主线程 SessionView 方法 .SetGroupOpen()",
            "internal/app/state/bad_draft.go:4:",
            False,
        ),
        (
            "R4c3-goroutine-host-field-call",
            "internal/app/sidebar/projects/bad_host.go",
            """package projects
import "plume/internal/app/state"
func bad(a *state.App) {
	go func() {
		a.Host.Focus()
	}()
}
""",
            "直接读写主线程 UI 字段 .Host",
            "internal/app/sidebar/projects/bad_host.go:5:",
            False,
        ),
        (
            "R4c4-goroutine-sessionview-field",
            "internal/app/sidebar/projects/bad_sessionview.go",
            """package projects
import "plume/internal/app/state"
func bad(v *state.SessionView) {
	go func() {
		v.Loading = false
	}()
}
""",
            "直接读写主线程 SessionView 字段 .Loading",
            "internal/app/sidebar/projects/bad_sessionview.go:5:",
            False,
        ),
        (
            "R4d-spawn-wrapped-closure-call",
            "internal/app/sidebar/projects/bad_spawn_wrap.go",
            """package projects
import "plume/internal/app/state"
func bad(a *state.App) {
	rt := a.RT
	run := func(async bool) {
		a.DataDir = "before-dispatch"
		if async {
			rt.Dispatch(func() {})
			return
		}
	}
	rt.Spawn(func() { run(true) })
}
""",
            "直接读写主线程 UI 字段 .DataDir",
            "internal/app/sidebar/projects/bad_spawn_wrap.go:6:",
            False,
        ),
        (
            "R4e-spawn-wrapped-closure-missing-return",
            "internal/app/sidebar/projects/bad_spawn_fallthrough.go",
            """package projects
import "plume/internal/app/state"
func bad(a *state.App) {
	rt := a.RT
	run := func(async bool) {
		apply := func() {
			a.DataDir = "fallthrough"
		}
		if async {
			rt.Dispatch(apply)
		}
		apply()
	}
	rt.Spawn(func() { run(true) })
}
""",
            "直接读写主线程 UI 字段 .DataDir",
            "internal/app/sidebar/projects/bad_spawn_fallthrough.go:7:",
            False,
        ),
        (
            "R4f-fake-local-runOnUI-not-verified",
            "internal/app/sidebar/projects/bad_fake_local.go",
            """package projects
import "plume/internal/app/state"
func bad(a *state.App) {
	runOnUI := func(fn func()) { fn() }
	go func() {
		runOnUI(func() {
			a.DataDir = "fake-runOnUI"
		})
	}()
}
""",
            "直接读写主线程 UI 字段 .DataDir",
            "internal/app/sidebar/projects/bad_fake_local.go:7:",
            False,
        ),
        (
            "R4g-fake-pkg-dispatchUI-not-verified",
            "internal/app/sidebar/projects/bad_fake_pkg.go",
            """package projects
import "plume/internal/app/state"
func dispatchUI(fn func()) { fn() }
func bad(a *state.App) {
	go func() {
		dispatchUI(func() {
			a.DataDir = "fake-dispatchUI"
		})
	}()
}
""",
            "直接读写主线程 UI 字段 .DataDir",
            "internal/app/sidebar/projects/bad_fake_pkg.go:7:",
            False,
        ),
        (
            "R4h-unverified-opaque-param-runOnUI",
            "internal/app/sidebar/projects/bad_opaque_param.go",
            """package projects
import "plume/internal/app/state"
func bad(a *state.App, runOnUI func(func())) {
	go func() {
		runOnUI(func() {
			a.DataDir = "opaque"
		})
	}()
}
""",
            "直接读写主线程 UI 字段 .DataDir",
            "internal/app/sidebar/projects/bad_opaque_param.go:6:",
            False,
        ),
        (
            "R4i-goroutine-else-writes-ui",
            "internal/app/sidebar/projects/bad_else.go",
            """package projects
import "plume/internal/app/state"
func bad(a *state.App) {
	update := a.RT.DispatchFn()
	go func() {
		apply := func() {
			a.DataDir = "else-race"
		}
		if update != nil {
			update(apply)
		} else {
			apply()
		}
	}()
}
""",
            "通过 else 回退分支直接读写主线程 UI 字段 .DataDir",
            "internal/app/sidebar/projects/bad_else.go:7:",
            False,
        ),
        (
            "R4j-shell-goroutine-prefs-save",
            "internal/app/shell/turnhost/bad_prefs.go",
            """package turnhost
func bad(h hostCtx) {
	go func() {
		_ = h.Prefs().Save("x")
	}()
}
""",
            "直接调用 .Prefs().Load/Save",
            "internal/app/shell/turnhost/bad_prefs.go:4:",
            False,
        ),
        (
            "R4k-shell-goroutine-prefs-load-via-var",
            "internal/app/shell/turnhost/bad_prefs_var.go",
            """package turnhost
func bad(h hostCtx) {
	prefs := h.Prefs()
	go func() {
		var x string
		_ = prefs.Load(&x)
	}()
}
""",
            "直接调用 .Prefs().Load/Save",
            "internal/app/shell/turnhost/bad_prefs_var.go:6:",
            False,
        ),
        (
            "R4l-goroutine-frame-controller-param-method",
            "internal/app/shell/bad_ctrl_param_method.go",
            """package shell
import pf "plume/internal/app/panel/frame"
func bad(ctrl *pf.Controller) {
	go func() {
		ctrl.Open("files")
	}()
}
""",
            "调用主线程 UI 状态方法 .Open()",
            "internal/app/shell/bad_ctrl_param_method.go:5:",
            False,
        ),
        (
            "R4m-goroutine-frame-controller-same-pkg-field",
            "internal/app/panel/frame/bad_ctrl_field.go",
            """package frame
func (c *Controller) badField() {
	go func() {
		c.addMenuOpen = true
	}()
}
""",
            "直接读写主线程 UI 状态字段 .addMenuOpen",
            "internal/app/panel/frame/bad_ctrl_field.go:4:",
            False,
        ),
        (
            "R4m2-goroutine-frame-controller-same-pkg-method",
            "internal/app/panel/frame/bad_ctrl_method.go",
            """package frame
func (c *Controller) badMethod() {
	go func() {
		c.Close(1, true)
	}()
}
""",
            "调用主线程 UI 状态方法 .Close()",
            "internal/app/panel/frame/bad_ctrl_method.go:4:",
            False,
        ),
        (
            "R4m3-spawn-wrapper-struct-frame-controller",
            "internal/app/shell/bad_ctrl_wrapper.go",
            """package shell
import (
	pf "plume/internal/app/panel/frame"
	"plume/internal/app/state"
)
type ctrlHolder struct {
	rt   *state.Runtime
	ctrl *pf.Controller
}
func (h *ctrlHolder) bad() {
	h.rt.Spawn(func() {
		h.ctrl.Select(1)
	})
}
""",
            "调用主线程 UI 状态方法 .Select()",
            "internal/app/shell/bad_ctrl_wrapper.go:12:",
            False,
        ),
        (
            "R4m4-afterfunc-frame-controller",
            "internal/app/shell/bad_ctrl_afterfunc.go",
            """package shell
import (
	"time"
	"plume/internal/app/panel/frame"
)
func bad(ctrl *frame.Controller) {
	time.AfterFunc(time.Second, func() {
		ctrl.Open("git")
	})
}
""",
            "调用主线程 UI 状态方法 .Open()",
            "internal/app/shell/bad_ctrl_afterfunc.go:8:",
            False,
        ),
        (
            "R4m5-goroutine-embedded-wrapper-frame-controller",
            "internal/app/shell/bad_ctrl_embed_wrapper.go",
            """package shell
import "plume/internal/app/panel/frame"
type embeddedCtrl struct {
	*frame.Controller
}
func (w *embeddedCtrl) bad() {
	go func() {
		w.Close(1, true)
	}()
}
""",
            "调用主线程 UI 状态方法 .Close()",
            "internal/app/shell/bad_ctrl_embed_wrapper.go:8:",
            False,
        ),
        (
            "R4m6-goroutine-host-ctrl-cross-pkg",
            "internal/app/shell/bad_ctrl_host_field.go",
            """package shell
import (
	pf "plume/internal/app/panel/frame"
	"plume/internal/app/state"
)
type shellHost struct {
	rt   *state.Runtime
	host pf.Host
}
func (h *shellHost) bad() {
	h.rt.Spawn(func() {
		h.host.Ctrl.Open("terminal")
	})
}
""",
            "调用主线程 UI 状态方法 .Open()",
            "internal/app/shell/bad_ctrl_host_field.go:12:",
            False,
        ),
        (
            "R4m7-goroutine-newcontroller-var",
            "internal/app/shell/bad_new_ctrl.go",
            """package shell
import (
	"plume/internal/app/panel/frame"
	"plume/internal/app/state"
)
func bad(a *state.App, h *frame.Host) {
	ctrl := frame.NewController(a, h)
	go func() {
		ctrl.Select(2)
	}()
}
""",
            "调用主线程 UI 状态方法 .Select()",
            "internal/app/shell/bad_new_ctrl.go:9:",
            False,
        ),
        (
            "R4n-goroutine-windowscope-param-write",
            "internal/app/desktop/overlays/bad_win_param_write.go",
            """package overlays
import "plume/internal/app/state"
func bad(win *state.WindowScope) {
	go func() {
		win.CmdK.Open = true
	}()
}
""",
            "直接读写主线程 UI 状态字段 .CmdK",
            "internal/app/desktop/overlays/bad_win_param_write.go:5:",
            False,
        ),
        (
            "R4o-goroutine-windowscope-param-method",
            "internal/app/desktop/overlays/bad_win_param_method.go",
            """package overlays
import "plume/internal/app/state"
func bad(win *state.WindowScope) {
	go func() {
		win.CloseTransientPopovers()
	}()
}
""",
            "调用主线程 UI 状态方法 .CloseTransientPopovers()",
            "internal/app/desktop/overlays/bad_win_param_method.go:5:",
            False,
        ),
        (
            "R4p-goroutine-panescope-param-write",
            "internal/app/chat/composer/bad_pane_param_write.go",
            """package composer
import "plume/internal/app/state"
func bad(ps *state.PaneScope) {
	go func() {
		ps.PermOpen = true
	}()
}
""",
            "直接读写主线程 UI 状态字段 .PermOpen",
            "internal/app/chat/composer/bad_pane_param_write.go:5:",
            False,
        ),
        (
            "R4q-goroutine-panescope-param-method",
            "internal/app/chat/composer/bad_pane_param_method.go",
            """package composer
import "plume/internal/app/state"
func bad(ps *state.PaneScope) {
	go func() {
		ps.SyncSignals()
	}()
}
""",
            "调用主线程 UI 状态方法 .SyncSignals()",
            "internal/app/chat/composer/bad_pane_param_method.go:5:",
            False,
        ),
        (
            "R4r-goroutine-narrow-view-win-field",
            "internal/app/sidebar/projects/bad_narrow_win_write.go",
            """package projects
func (v *View) badWinWrite() {
	v.rt.Spawn(func() {
		v.win.CmdK.Open = true
	})
}
""",
            "直接读写主线程 UI 状态字段 .CmdK",
            "internal/app/sidebar/projects/bad_narrow_win_write.go:4:",
            False,
        ),
        (
            "R4s-goroutine-narrow-view-ps-field",
            "internal/app/sidebar/projects/bad_narrow_ps_write.go",
            """package projects
func (v *View) badPaneWrite() {
	v.rt.Spawn(func() {
		v.ps.PermOpen = true
	})
}
""",
            "直接读写主线程 UI 状态字段 .PermOpen",
            "internal/app/sidebar/projects/bad_narrow_ps_write.go:4:",
            False,
        ),
        (
            "R4t-goroutine-narrow-view-win-method",
            "internal/app/sidebar/projects/bad_narrow_win_method.go",
            """package projects
func (v *View) badWinMethod() {
	v.rt.Spawn(func() {
		v.win.CloseTransientPopovers()
	})
}
""",
            "调用主线程 UI 状态方法 .CloseTransientPopovers()",
            "internal/app/sidebar/projects/bad_narrow_win_method.go:4:",
            False,
        ),
        (
            "R4u-goroutine-narrow-view-ps-method",
            "internal/app/sidebar/projects/bad_narrow_ps_method.go",
            """package projects
func (v *View) badPaneMethod() {
	v.rt.Spawn(func() {
		v.ps.SyncSignals()
	})
}
""",
            "调用主线程 UI 状态方法 .SyncSignals()",
            "internal/app/sidebar/projects/bad_narrow_ps_method.go:4:",
            False,
        ),
        (
            "R4v-goroutine-mainwindow-var-write",
            "internal/app/desktop/overlays/bad_mainwin_var.go",
            """package overlays
import "plume/internal/app/state"
func bad(a *state.App) {
	win := a.MainWindow()
	go func() {
		win.CmdK.Open = true
	}()
}
""",
            "直接读写主线程 UI 状态字段 .CmdK",
            "internal/app/desktop/overlays/bad_mainwin_var.go:6:",
            False,
        ),
        (
            "R4w-goroutine-domain-view-state-app-method",
            "internal/app/chat/composer/bad_view_state_app.go",
            """package composer
import "plume/internal/app/state"
type view struct {
	a *state.App
}
func (v *view) badSaveFromGoroutine() {
	go func() {
		v.a.SavePreferences()
	}()
}
""",
            "调用主线程方法 .SavePreferences()",
            "internal/app/chat/composer/bad_view_state_app.go:8:",
            False,
        ),
        (
            "R4x-goroutine-domain-view-indirect-method",
            "internal/app/chat/composer/bad_view_indirect_method.go",
            """package composer
import "plume/internal/app/state"
type view struct {
	app *state.App
}
func (v *view) helper() {
	v.app.SavePreferences()
}
func (v *view) badIndirectFromGoroutine() {
	go func() {
		v.helper()
	}()
}
""",
            "调用主线程方法 .SavePreferences()",
            "internal/app/chat/composer/bad_view_indirect_method.go:7:",
            False,
        ),
        (
            "R4y-goroutine-newview-call-state-app",
            "internal/app/chat/composer/bad_newview_call.go",
            """package composer
import "plume/internal/app/state"
type view struct {
	app *state.App
}
func newView(a *state.App) *view {
	return &view{app: a}
}
func BadEntryFromNewView(a *state.App) {
	v := newView(a)
	go func() {
		v.app.SavePreferences()
	}()
}
""",
            "调用主线程方法 .SavePreferences()",
            "internal/app/chat/composer/bad_newview_call.go:12:",
            False,
        ),
        (
            "R4z-goroutine-composite-lit-view-method",
            "internal/app/chat/composer/bad_complit_view_method.go",
            """package composer
import "plume/internal/app/state"
type view struct {
	app *state.App
}
func (v *view) helper() {
	v.app.SavePreferences()
}
func BadEntryFromCompLit(a *state.App) {
	v := &view{app: a}
	go v.helper()
}
""",
            "调用主线程方法 .SavePreferences()",
            "internal/app/chat/composer/bad_complit_view_method.go:7:",
            False,
        ),
        (
            "R4aa-goroutine-stage-controller-direct",
            "internal/app/shell/bad_stage_ctrl.go",
            """package shell
import "plume/internal/app/desktop/stage"
func badStageInGoroutine(c *stage.Controller) {
	go func() {
		c.SyncFocus()
	}()
}
""",
            "调用主线程 UI 状态方法 .SyncFocus()",
            "internal/app/shell/bad_stage_ctrl.go:5:",
            False,
        ),
        (
            "R4ab-goroutine-session-actions-closure",
            "internal/app/sidebar/projects/bad_sa_go_closure.go",
            """package projects
import statewf "plume/internal/app/state/workflow"
type Host struct {
	SessionActions statewf.SessionActions
}
func bad(h *Host) {
	go func() {
		h.SessionActions.OpenSession("s1")
	}()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .OpenSession()",
            "internal/app/sidebar/projects/bad_sa_go_closure.go:8:",
            False,
        ),
        (
            "R4ac-spawn-session-actions-closure",
            "internal/app/sidebar/projects/bad_sa_spawn_closure.go",
            """package projects
import (
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
)
type Host struct {
	SessionActions statewf.SessionActions
}
func bad(rt *state.Runtime, h *Host) {
	rt.Spawn(func() {
		h.SessionActions.ReloadSessions()
	})
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .ReloadSessions()",
            "internal/app/sidebar/projects/bad_sa_spawn_closure.go:11:",
            False,
        ),
        (
            "R4ad-afterfunc-session-actions-closure",
            "internal/app/sidebar/projects/bad_sa_afterfunc_closure.go",
            """package projects
import (
	"time"
	statewf "plume/internal/app/state/workflow"
)
type Host struct {
	SessionActions statewf.SessionActions
}
func bad(h *Host) {
	time.AfterFunc(time.Second, func() {
		_ = h.SessionActions.SessionTitleByID("s1")
	})
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .SessionTitleByID()",
            "internal/app/sidebar/projects/bad_sa_afterfunc_closure.go:11:",
            False,
        ),
        (
            "R4ae-session-actions-github-import-path",
            "internal/app/desktop/stage/bad_sa_github_import.go",
            """package stage
import wf "github.com/wJiaaa/plume/internal/app/state/workflow"
type Host struct {
	SessionActions wf.SessionActions
}
func bad(h *Host) {
	go func() {
		h.SessionActions.ShowSession("s1")
	}()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .ShowSession()",
            "internal/app/desktop/stage/bad_sa_github_import.go:8:",
            False,
        ),
        (
            "R4ae2-goroutine-workspace-nav-closure",
            "internal/app/chat/tools/bad_wn_go_closure.go",
            """package tools
import statewf "plume/internal/app/state/workflow"
type Host struct {
	WorkspaceNav statewf.WorkspaceNavigator
}
func bad(h *Host) {
	go func() {
		h.WorkspaceNav.OpenFilePreview("README.md")
	}()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .OpenFilePreview()",
            "internal/app/chat/tools/bad_wn_go_closure.go:8:",
            False,
        ),
        (
            "R4ae3-direct-go-workspace-nav-plan",
            "internal/app/desktop/overlays/bad_wn_direct_go.go",
            """package overlays
import statewf "plume/internal/app/state/workflow"
type OverlayCoreHost struct {
	WorkspaceNav statewf.WorkspaceNavigator
}
type Host struct {
	OverlayCoreHost
}
func bad(h *Host) {
	go h.WorkspaceNav.OpenPlanPanel("s1", "r1", "Plan", "", "# md")
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .OpenPlanPanel()",
            "internal/app/desktop/overlays/bad_wn_direct_go.go:10:",
            False,
        ),
        (
            "R4ae4-goroutine-overlay-state-reader-closure",
            "internal/app/panel/preview/bad_osr_go_closure.go",
            """package preview
import statewf "plume/internal/app/state/workflow"
type Host struct {
	OverlayState statewf.OverlayStateReader
}
func bad(h *Host) {
	go func() {
		_ = h.OverlayState.HasModalBackdropOpen()
	}()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .HasModalBackdropOpen()",
            "internal/app/panel/preview/bad_osr_go_closure.go:8:",
            False,
        ),
        (
            "R4ae5-method-value-overlay-state-reader-go",
            "internal/app/chat/transcript/bad_osr_method_value.go",
            """package transcript
import statewf "plume/internal/app/state/workflow"
type Host struct {
	OverlayState statewf.OverlayStateReader
}
func bad(h *Host) {
	fn := h.OverlayState.WatchAnyOverlayOpen
	go fn()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .WatchAnyOverlayOpen()",
            "internal/app/chat/transcript/bad_osr_method_value.go:8:",
            False,
        ),
        (
            "R4af-session-actions-else-fallback",
            "internal/app/sidebar/projects/bad_sa_else_fallback.go",
            """package projects
import (
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
)
func bad(a *state.App, sa statewf.SessionActions) {
	update := a.RT.DispatchFn()
	go func() {
		if update != nil {
			update(func() { sa.OpenSession("s1") })
		} else {
			sa.OpenSession("s1")
		}
	}()
}
""",
            "通过 else 回退分支调用主线程 UI 动作接口方法 .OpenSession()",
            "internal/app/sidebar/projects/bad_sa_else_fallback.go:12:",
            False,
        ),
        (
            "R4ag-go-direct-session-actions-call",
            "internal/app/sidebar/projects/bad_sa_go_direct.go",
            """package projects
import statewf "plume/internal/app/state/workflow"
type Host struct {
	SessionActions statewf.SessionActions
}
func bad(h *Host) {
	go h.SessionActions.OpenSession("s1")
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .OpenSession()",
            "internal/app/sidebar/projects/bad_sa_go_direct.go:7:",
            False,
        ),
        (
            "R4ah-spawn-direct-session-actions-method",
            "internal/app/sidebar/projects/bad_sa_spawn_direct.go",
            """package projects
import (
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
)
type Host struct {
	SessionActions statewf.SessionActions
}
func bad(rt *state.Runtime, h *Host) {
	rt.Spawn(h.SessionActions.ReloadSessions)
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .ReloadSessions()",
            "internal/app/sidebar/projects/bad_sa_spawn_direct.go:10:",
            False,
        ),
        (
            "R4ai-afterfunc-direct-session-actions-method",
            "internal/app/sidebar/projects/bad_sa_afterfunc_direct.go",
            """package projects
import (
	"time"
	statewf "plume/internal/app/state/workflow"
)
type Host struct {
	SessionActions statewf.SessionActions
}
func bad(h *Host) {
	time.AfterFunc(time.Second, h.SessionActions.ReloadSessions)
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .ReloadSessions()",
            "internal/app/sidebar/projects/bad_sa_afterfunc_direct.go:10:",
            False,
        ),
        (
            "R4aj-go-session-actions-method-value",
            "internal/app/chat/tools/bad_sa_go_method_val.go",
            """package tools
import statewf "plume/internal/app/state/workflow"
type Host struct {
	SessionActions statewf.SessionActions
}
func bad(h *Host) {
	fn := h.SessionActions.OpenSession
	go fn("s1")
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .OpenSession()",
            "internal/app/chat/tools/bad_sa_go_method_val.go:8:",
            False,
        ),
        (
            "R4ak-spawn-session-actions-method-value",
            "internal/app/chat/tools/bad_sa_spawn_method_val.go",
            """package tools
import (
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
)
type Host struct {
	SessionActions statewf.SessionActions
}
func bad(rt *state.Runtime, h *Host) {
	fn := h.SessionActions.ReloadSessions
	rt.Spawn(fn)
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .ReloadSessions()",
            "internal/app/chat/tools/bad_sa_spawn_method_val.go:11:",
            False,
        ),
        (
            "R4al-afterfunc-session-actions-method-value",
            "internal/app/chat/tools/bad_sa_afterfunc_method_val.go",
            """package tools
import (
	"time"
	statewf "plume/internal/app/state/workflow"
)
type Host struct {
	SessionActions statewf.SessionActions
}
func bad(h *Host) {
	var fn func()
	fn = h.SessionActions.ReloadSessions
	time.AfterFunc(time.Second, fn)
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .ReloadSessions()",
            "internal/app/chat/tools/bad_sa_afterfunc_method_val.go:12:",
            False,
        ),
        (
            "R4am-closure-and-alias-session-actions-method-value",
            "internal/app/chat/tools/bad_sa_closure_method_val.go",
            """package tools
import statewf "plume/internal/app/state/workflow"
type Host struct {
	SessionActions statewf.SessionActions
}
func bad(h *Host) {
	fn := h.SessionActions.OpenSession
	fn2 := fn
	go func() {
		fn2("s1")
	}()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .OpenSession()",
            "internal/app/chat/tools/bad_sa_closure_method_val.go:10:",
            False,
        ),
        (
            "R4an-helper-arg-session-actions-method-value",
            "internal/app/chat/tools/bad_sa_helper_arg_method_val.go",
            """package tools
import statewf "plume/internal/app/state/workflow"
type Host struct {
	SessionActions statewf.SessionActions
}
func runTask(fn func()) {
	fn()
}
func bad(h *Host) {
	go runTask(h.SessionActions.ReloadSessions)
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .ReloadSessions()",
            "internal/app/chat/tools/bad_sa_helper_arg_method_val.go:7:",
            False,
        ),
        (
            "R4ao-embedded-subhost-closure-session-actions",
            "internal/app/chat/composer/bad_sa_embed_closure.go",
            """package composer
import statewf "plume/internal/app/state/workflow"
type SessionSyncHost struct {
	SessionActions statewf.SessionActions
}
type Host struct {
	SessionSyncHost
}
func bad(h *Host) {
	go func() {
		h.SessionActions.OpenSession("s1")
	}()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .OpenSession()",
            "internal/app/chat/composer/bad_sa_embed_closure.go:11:",
            False,
        ),
        (
            "R4ap-embedded-subhost-direct-go-and-multilevel",
            "internal/app/desktop/windows/bad_sa_embed_direct.go",
            """package windows
import statewf "plume/internal/app/state/workflow"
type SessionPopoutHost struct {
	SessionActions statewf.SessionActions
}
type Host struct {
	SessionPopoutHost
}
type OuterHost struct {
	*Host
}
func bad(o *OuterHost) {
	go o.SessionActions.OpenSession("s1")
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .OpenSession()",
            "internal/app/desktop/windows/bad_sa_embed_direct.go:13:",
            False,
        ),
        (
            "R4aq-embedded-subhost-method-value-spawn",
            "internal/app/chat/composer/bad_sa_embed_method_val.go",
            """package composer
import (
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
)
type SessionSyncHost struct {
	SessionActions statewf.SessionActions
}
type Host struct {
	SessionSyncHost
}
func bad(rt *state.Runtime, h *Host) {
	fn := h.SessionActions.ReloadSessions
	rt.Spawn(fn)
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .ReloadSessions()",
            "internal/app/chat/composer/bad_sa_embed_method_val.go:14:",
            False,
        ),
        (
            "R4ar-bg-opaque-call-session-actions-method-value",
            "internal/app/chat/composer/bad_sa_bg_opaque.go",
            """package composer
import statewf "plume/internal/app/state/workflow"
type Host struct {
	SessionActions statewf.SessionActions
}
func bad(h *Host, runOnUI func(func())) {
	go func() {
		runOnUI(h.SessionActions.ReloadSessions)
	}()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程 UI 动作接口方法 .ReloadSessions()",
            "internal/app/chat/composer/bad_sa_bg_opaque.go:8:",
            False,
        ),
        # Rule 4 (W4-00): 后台 goroutine 禁碰 8 个 MyGo 响应式原语（泛型剥离、逐字段传播、无条件选择器拦截、跨包别名穿透与跨包方法返回）
        (
            "R4as-reactive-signal-generic-bg-set",
            "internal/app/shell/bad_reactive_signal.go",
            """package shell
import "github.com/egoist/mygo/ui"
func bad(sig *ui.Signal[uint64]) {
	go func() {
		sig.Set(1)
	}()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程响应式句柄方法 .Set()",
            "internal/app/shell/bad_reactive_signal.go:5:",
            False,
        ),
        (
            "R4at1-reactive-memo-bg-get",
            "internal/app/shell/bad_reactive_memo.go",
            """package shell
import "github.com/egoist/mygo/ui"
func bad(m *ui.Memo[string]) {
	go func() {
		_ = m.Get()
	}()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程响应式句柄方法 .Get()",
            "internal/app/shell/bad_reactive_memo.go:5:",
            False,
        ),
        (
            "R4at2-reactive-store-bg-update",
            "internal/app/shell/bad_reactive_store.go",
            """package shell
import "github.com/egoist/mygo/ui"
func bad(st *ui.Store[int]) {
	go func() {
		st.Update(func(v int) int { return v + 1 })
	}()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程响应式句柄方法 .Update()",
            "internal/app/shell/bad_reactive_store.go:5:",
            False,
        ),
        (
            "R4at3-reactive-selector-value-bg-peek",
            "internal/app/shell/bad_reactive_selector.go",
            """package shell
import "github.com/egoist/mygo/ui"
func bad(sel ui.Selector[string]) {
	go func() {
		_ = sel.Peek()
	}()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程响应式句柄方法 .Peek()",
            "internal/app/shell/bad_reactive_selector.go:5:",
            False,
        ),
        (
            "R4at4-reactive-reader-value-bg-get",
            "internal/app/shell/bad_reactive_reader.go",
            """package shell
import "github.com/egoist/mygo/ui"
func bad(r ui.Reader[int]) {
	go func() {
		_ = r.Get()
	}()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程响应式句柄方法 .Get()",
            "internal/app/shell/bad_reactive_reader.go:5:",
            False,
        ),
        (
            "R4at5-reactive-set-unconditional-method",
            "internal/app/shell/bad_reactive_set.go",
            """package shell
import "github.com/egoist/mygo/ui"
func bad(s *ui.Set[string]) {
	go func() {
		_ = s.Has("k")
	}()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程响应式句柄方法 .Has()",
            "internal/app/shell/bad_reactive_set.go:5:",
            False,
        ),
        (
            "R4at6-reactive-async-unconditional-selector",
            "internal/app/shell/bad_reactive_async.go",
            """package shell
import "github.com/egoist/mygo/ui"
func bad(a *ui.Async[string]) {
	go func() {
		_ = a.CustomFutureField
	}()
}
""",
            "后台协程严禁在 Dispatch 外直接读写主线程响应式句柄字段 .CustomFutureField",
            "internal/app/shell/bad_reactive_async.go:5:",
            False,
        ),
        (
            "R4at7-reactive-animated-bg-set",
            "internal/app/shell/bad_reactive_animated.go",
            """package shell
import "github.com/egoist/mygo/ui"
func bad(anim *ui.Animated) {
	go func() {
		anim.Set(1)
	}()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程响应式句柄方法 .Set()",
            "internal/app/shell/bad_reactive_animated.go:5:",
            False,
        ),
        (
            "R4au-reactive-host-struct-field-propagation",
            "internal/app/shell/bad_reactive_host_field.go",
            """package shell
import (
	"sync/atomic"
	"github.com/egoist/mygo/ui"
)
type innerSignals struct {
	thumbReadyRev *ui.Signal[uint64]
}
type backdropHost struct {
	innerSignals
	gen atomic.Uint64
}
func (rt *backdropHost) notifyThumbReady() {
	rt.thumbReadyRev.Set(1)
}
func bad(rt *backdropHost) {
	go func() {
		_ = rt.gen.Load()
		rt.notifyThumbReady()
	}()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程响应式句柄方法 .Set()",
            "internal/app/shell/bad_reactive_host_field.go:14:",
            False,
        ),
        (
            "R4av-reactive-go-direct-and-method-value",
            "internal/app/shell/bad_reactive_method_val.go",
            """package shell
import "github.com/egoist/mygo/ui"
func bad(sig *ui.Signal[int]) {
	fn := sig.Notify
	go fn()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程响应式句柄方法 .Notify()",
            "internal/app/shell/bad_reactive_method_val.go:5:",
            False,
        ),
        (
            "R4aw-reactive-constructor-local-var",
            "internal/app/shell/bad_reactive_ctor.go",
            """package shell
import "github.com/egoist/mygo/ui"
func bad() {
	sig := ui.NewSignal[uint64](0)
	go func() {
		sig.Notify()
	}()
}
""",
            "后台协程严禁在 Dispatch 外调用主线程响应式句柄方法 .Notify()",
            "internal/app/shell/bad_reactive_ctor.go:6:",
            False,
        ),
        # Rule 5: state.App 非 app.go 匿名嵌入、总线回流与 CurrentID 单写入口
        (
            "R5a-state-app-anonymous-embed-any-file",
            "internal/app/state/app_types.go",
            """package state
type HostBridgeState struct{}
type App struct {
	HostBridgeState
}
""",
            "state.App 禁止匿名嵌入子域结构体",
            "internal/app/state/app_types.go:4:",
            True,
        ),
        (
            "R5b-bus-file-resurrection-only",
            "internal/app/state/bus.go",
            """package state
var unrelated = 1
""",
            "禁止回添已拆除的总线文件: internal/app/state/bus.go",
            "internal/app/state/bus.go",
            False,
        ),
        (
            "R5c-bus-type-resurrection-only",
            "internal/app/state/other_bus.go",
            """package state
type Bus struct{}
""",
            "internal/app/state 禁止重新声明全局总线 type Bus",
            "internal/app/state/other_bus.go:2:",
            False,
        ),
        (
            "R5d-current-id-state-receiver",
            "internal/app/state/bad_current.go",
            """package state
func (host *App) bad() { host.CurrentID = "id" }
""",
            "state.App.CurrentID 只能在 (*App).CommitActiveSession 中写入",
            "internal/app/state/bad_current.go:2:",
            False,
        ),
        (
            "R5e-current-id-imported-view",
            "internal/app/shell/bad_view.go",
            """package shell
import "plume/internal/app/shell/viewhost"
func bad(view *viewhost.View) { view.CurrentID = "id" }
""",
            "state.App.CurrentID 只能在 (*App).CommitActiveSession 中写入",
            "internal/app/shell/bad_view.go:3:",
            False,
        ),
        *[
            (
                f"R5f-current-id-{case}",
                "internal/app/shell/bad_current.go",
                f"""package shell
import st "plume/internal/app/state"
type plugin struct {{ host *st.App }}
type appAlias = st.App
{declaration}
""",
                "state.App.CurrentID 只能在 (*App).CommitActiveSession 中写入",
                "internal/app/shell/bad_current.go:5:",
                False,
            )
            for case, declaration in [
                ("embedded", 'func (host *app) bad() { host.CurrentID = "id" }'),
                ("explicit", 'func bad(host *app) { host.App.CurrentID = "id" }'),
                ("alias", 'func bad(host *st.App) { local := host; local.CurrentID = "id" }'),
                ("dereference", 'func bad(host *appAlias) { (*host).CurrentID += "id" }'),
                ("multi", 'func bad(p *plugin) { _, p.host.CurrentID = 0, "id" }'),
                ("range", 'func bad(host *st.App) { for _, host.CurrentID = range []string{} {} }'),
                ("address", 'func bad(host *st.App) { _ = &(host.CurrentID) }'),
                ("literal", 'var bad = &st.App{CurrentID: "id"}'),
                ("new-local", 'func bad() { local := &st.App{}; local.CurrentID = "id" }'),
                ("wrong-owner", 'func (host *app) CommitActiveSession(id string) { host.CurrentID = id }'),
            ]
        ],
        (
            "R5g-current-id-unresolved",
            "internal/app/shell/bad_target.go",
            """package shell
func bad() { unknownHost().CurrentID = "id" }
""",
            "无法确认 CurrentID 写入目标",
            "internal/app/shell/bad_target.go:2:",
            False,
        ),
        (
            "R5h-current-id-domain-view-app-field",
            "internal/app/chat/composer/bad_view_current_id.go",
            """package composer
import "plume/internal/app/state"
type view struct {
	app *state.App
}
func (v *view) bad() {
	v.app.CurrentID = "x"
}
""",
            "state.App.CurrentID 只能在 (*App).CommitActiveSession 中写入",
            "internal/app/chat/composer/bad_view_current_id.go:7:",
            False,
        ),
        # Rule 6: 旧符号拆分单责
        (
            "R6a-legacy-EnsureCollabRuntime",
            "internal/app/shell/bad_collab.go",
            """package shell
func EnsureCollabRuntime() {}
""",
            "禁止回添已拆除的旧符号 EnsureCollabRuntime",
            "internal/app/shell/bad_collab.go:2:",
            False,
        ),
        (
            "R6b-legacy-ensureBus",
            "internal/app/shell/bad_ensure_bus.go",
            """package shell
func ensureBus() {}
""",
            "禁止回添已拆除的旧符号 ensureBus",
            "internal/app/shell/bad_ensure_bus.go:2:",
            False,
        ),
        (
            "R6c-legacy-RenderPopout",
            "internal/app/desktop/overlays/bad_popout.go",
            """package overlays
func f() {
	var RenderPopout bool
	_ = RenderPopout
}
""",
            "禁止回添已拆除的旧符号 RenderPopout",
            "internal/app/desktop/overlays/bad_popout.go:3:",
            False,
        ),
        (
            "R6d-legacy-PreserveRuntimeStateFrom",
            "internal/app/chat/markdown/bad_preserve.go",
            """package markdown
type Host struct{}
func (h *Host) PreserveRuntimeStateFrom(prev Host) {}
""",
            "禁止回添已拆除的旧符号 PreserveRuntimeStateFrom",
            "internal/app/chat/markdown/bad_preserve.go:3:",
            False,
        ),
        (
            "R6e-legacy-MygoUpdaterAdapter",
            "internal/app/desktop/updater/bad_updater.go",
            """package updater
type MygoUpdaterAdapter struct{}
""",
            "禁止回添已拆除的旧符号 MygoUpdaterAdapter",
            "internal/app/desktop/updater/bad_updater.go:2:",
            False,
        ),
        (
            "R6f-legacy-ChatSplitRatio",
            "internal/app/state/prefs/bad_split.go",
            """package prefs
func ChatSplitRatio() float32 { return 0.5 }
""",
            "禁止回添已拆除的旧符号 ChatSplitRatio",
            "internal/app/state/prefs/bad_split.go:2:",
            False,
        ),
        (
            "R6g-legacy-WatchSideChatModel",
            "internal/app/state/bad_sidechat.go",
            """package state
func WatchSideChatModel() {}
""",
            "禁止回添已拆除的旧符号 WatchSideChatModel",
            "internal/app/state/bad_sidechat.go:2:",
            False,
        ),
        (
            "R6h-legacy-BuildPanel-exact",
            "internal/app/panel/frame/bad_build_panel.go",
            """package frame
func BuildPanel() {}
""",
            "禁止回添已拆除的旧符号 BuildPanel",
            "internal/app/panel/frame/bad_build_panel.go:2:",
            False,
        ),
        (
            "R6i-legacy-EnsureLocalExtensionsLoaded",
            "internal/app/chat/composer/bad_ext.go",
            """package composer
func EnsureLocalExtensionsLoaded() {}
""",
            "禁止回添已拆除的旧符号 EnsureLocalExtensionsLoaded",
            "internal/app/chat/composer/bad_ext.go:2:",
            False,
        ),
        (
            "R6j-legacy-ActiveCommandArgHint",
            "internal/app/chat/composer/bad_hint.go",
            """package composer
func ActiveCommandArgHint() string { return "" }
""",
            "禁止回添已拆除的旧符号 ActiveCommandArgHint",
            "internal/app/chat/composer/bad_hint.go:2:",
            False,
        ),
        # Rule 7: 兼容测试文件与零值 &app{}
        (
            "R7a-compat-star-test-file",
            "internal/app/shell/compat_legacy_test.go",
            """package shell
""",
            "禁止回添测试兼容层文件: internal/app/shell/compat_legacy_test.go",
            "internal/app/shell/compat_legacy_test.go",
            False,
        ),
        (
            "R7b-shell-zero-value-app-test",
            "internal/app/shell/bad_zero_test.go",
            """package shell
import "testing"
func TestBad(t *testing.T) {
	_ = &app{}
}
""",
            "shell 测试禁止构造零值 &app{}",
            "internal/app/shell/bad_zero_test.go:4:",
            False,
        ),
        # Rule 8: DispatchFn() 逐调用点精确判空
        (
            "R8a-direct-call-DispatchFn",
            "internal/app/panel/git/bad_direct_dispatch.go",
            """package git
import "plume/internal/app/state"
func bad(a *state.App) {
	a.RT.DispatchFn()(func() {})
}
""",
            "禁止直接调用 DispatchFn() 返回值而不判空",
            "internal/app/panel/git/bad_direct_dispatch.go:4:",
            False,
        ),
        (
            "R8b-unchecked-var-call",
            "internal/app/panel/git/bad_dispatch_fn.go",
            """package git
import "plume/internal/app/state"
func bad(a *state.App) {
	update := a.RT.DispatchFn()
	go func() {
		update(func() { a.DataDir = "boom" })
	}()
}
""",
            "变量 update 接收 DispatchFn() 后在当前调用点未做 nil 校验",
            "internal/app/panel/git/bad_dispatch_fn.go:6:",
            False,
        ),
        (
            "R8c-hasdispatch-cannot-exempt",
            "internal/app/panel/git/bad_hasdispatch_bypass.go",
            """package git
import "plume/internal/app/state"
func bad(a *state.App) {
	if a.RT.HasDispatch() {
		update := a.RT.DispatchFn()
		update(func() {})
	}
}
""",
            "变量 update 接收 DispatchFn() 后在当前调用点未做 nil 校验",
            "internal/app/panel/git/bad_hasdispatch_bypass.go:6:",
            False,
        ),
        (
            "R8d-shadowed-update-adoptdraft",
            "internal/app/panel/git/bad_shadow_update.go",
            """package git
import "plume/internal/app/state"
func bad(a *state.App, flag bool) {
	if flag {
		update := a.RT.DispatchFn()
		if update != nil {
			update(func() {})
		}
		return
	}
	update := a.RT.DispatchFn()
	update(func() {})
}
""",
            "变量 update 接收 DispatchFn() 后在当前调用点未做 nil 校验",
            "internal/app/panel/git/bad_shadow_update.go:12:",
            False,
        ),
        (
            "R8e-post-if-unchecked-call",
            "internal/app/panel/git/bad_post_if.go",
            """package git
import "plume/internal/app/state"
func bad(a *state.App) {
	update := a.RT.DispatchFn()
	if update != nil {
		update(func() {})
	}
	update(func() {})
}
""",
            "变量 update 接收 DispatchFn() 后在当前调用点未做 nil 校验",
            "internal/app/panel/git/bad_post_if.go:8:",
            False,
        ),
        (
            "R8f-reassigned-update-unchecked",
            "internal/app/panel/git/bad_reassigned.go",
            """package git
import "plume/internal/app/state"
func bad(a *state.App) {
	update := a.RT.DispatchFn()
	if update == nil {
		return
	}
	update = a.RT.DispatchFn()
	update(func() {})
}
""",
            "变量 update 接收 DispatchFn() 后在当前调用点未做 nil 校验",
            "internal/app/panel/git/bad_reassigned.go:9:",
            False,
        ),
        # Rule 5 扩展：R5 会话列表（单责反例）
        (
            "R5p01-sessions-whole-assign",
            "internal/app/shell/bad_sess_assign.go",
            """package shell
import (
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func bad(a *state.App, list []session.Summary) {
	a.Sessions = list
}
""",
            "state.App.Sessions 禁止直接整表赋值",
            "internal/app/shell/bad_sess_assign.go:7:",
            False,
        ),
        (
            "R5p02-sessions-literal-init",
            "internal/app/shell/bad_sess_lit.go",
            """package shell
import (
	"plume/internal/app/state"
	"plume/internal/core/session"
)
var bad = &state.App{Sessions: []session.Summary{}}
""",
            "state.App.Sessions 禁止直接字面量初始化",
            "internal/app/shell/bad_sess_lit.go:6:",
            False,
        ),
        (
            "R5p03-sessions-elem-replace",
            "internal/app/shell/bad_sess_elem.go",
            """package shell
import (
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func bad(a *state.App, sum session.Summary) {
	a.Sessions[0] = sum
}
""",
            "state.App.Sessions 禁止直接索引元素赋值",
            "internal/app/shell/bad_sess_elem.go:7:",
            False,
        ),
        (
            "R5p04-sessions-field-pinned",
            "internal/app/shell/bad_sess_pinned.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	a.Sessions[0].Pinned = true
}
""",
            "state.App.Sessions 禁止直接元素字段 .Pinned 赋值",
            "internal/app/shell/bad_sess_pinned.go:4:",
            False,
        ),
        (
            "R5p05-sessions-elem-ptr-method",
            "internal/app/shell/bad_sess_ptr_method.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	_ = a.Sessions[0].UnmarshalJSON(nil)
}
""",
            "state.App.Sessions 禁止直接对受保护元素调用指针接收者方法 .UnmarshalJSON()",
            "internal/app/shell/bad_sess_ptr_method.go:4:",
            False,
        ),
        (
            "R5p06-sessions-addr-whole",
            "internal/app/shell/bad_sess_addr.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	_ = &a.Sessions
}
""",
            "state.App.Sessions 禁止直接取址",
            "internal/app/shell/bad_sess_addr.go:4:",
            False,
        ),
        (
            "R5p07-sessions-addr-elem",
            "internal/app/shell/bad_sess_addr_elem.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	_ = &a.Sessions[0]
}
""",
            "state.App.Sessions 禁止直接元素取址",
            "internal/app/shell/bad_sess_addr_elem.go:4:",
            False,
        ),
        (
            "R5p08-sessions-addr-elem-field",
            "internal/app/shell/bad_sess_addr_field.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	_ = &a.Sessions[0].Title
}
""",
            "state.App.Sessions 禁止直接元素字段 .Title 取址",
            "internal/app/shell/bad_sess_addr_field.go:4:",
            False,
        ),
        (
            "R5p09-sessions-incdec",
            "internal/app/shell/bad_sess_inc.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	a.Sessions[0].MessageCount++
}
""",
            "state.App.Sessions 禁止直接元素字段 .MessageCount 自增/自减(++)",
            "internal/app/shell/bad_sess_inc.go:4:",
            False,
        ),
        (
            "R5p10-sessions-compound-assign",
            "internal/app/shell/bad_sess_compound.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	a.Sessions[0].Title += "!"
}
""",
            "state.App.Sessions 禁止直接元素字段 .Title 复合赋值(+=)",
            "internal/app/shell/bad_sess_compound.go:4:",
            False,
        ),
        (
            "R5p11-sessions-range-lhs",
            "internal/app/shell/bad_sess_range.go",
            """package shell
import (
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func bad(a *state.App, xs []session.Summary) {
	for _, a.Sessions[0] = range xs {
	}
}
""",
            "state.App.Sessions 禁止直接索引元素 range 赋值",
            "internal/app/shell/bad_sess_range.go:7:",
            False,
        ),
        (
            "R5p12-sessions-multi-assign",
            "internal/app/shell/bad_sess_multi.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	_, a.Sessions[0].Title = 0, "x"
}
""",
            "state.App.Sessions 禁止直接元素字段 .Title 赋值",
            "internal/app/shell/bad_sess_multi.go:4:",
            False,
        ),
        (
            "R5p13-sessions-append",
            "internal/app/shell/bad_sess_append.go",
            """package shell
import (
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func bad(a *state.App, sum session.Summary) {
	_ = append(a.Sessions, sum)
}
""",
            "state.App.Sessions 禁止直接 append 追加",
            "internal/app/shell/bad_sess_append.go:7:",
            False,
        ),
        (
            "R5p14-sessions-copy-dest",
            "internal/app/shell/bad_sess_copy.go",
            """package shell
import (
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func bad(a *state.App, src []session.Summary) {
	copy(a.Sessions, src)
}
""",
            "state.App.Sessions 禁止直接 copy 覆盖目的",
            "internal/app/shell/bad_sess_copy.go:7:",
            False,
        ),
        (
            "R5p15-sessions-clear",
            "internal/app/shell/bad_sess_clear.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	clear(a.Sessions)
}
""",
            "state.App.Sessions 禁止直接 clear 清空",
            "internal/app/shell/bad_sess_clear.go:4:",
            False,
        ),
        (
            "R5p16-sessions-subslice-sort",
            "internal/app/shell/bad_sess_subslice_sort.go",
            """package shell
import (
	"sort"
	"plume/internal/app/state"
)
func bad(a *state.App) {
	sub := a.Sessions[1:]
	sort.Slice(sub, func(i, j int) bool { return false })
}
""",
            "state.App.Sessions 禁止直接调用 sort.Slice 原地排序",
            "internal/app/shell/bad_sess_subslice_sort.go:8:",
            False,
        ),
        (
            "R5p17-sessions-slices-deletefunc",
            "internal/app/shell/bad_sess_slices_del.go",
            """package shell
import (
	"slices"
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func bad(a *state.App) {
	_ = slices.DeleteFunc(a.Sessions, func(s session.Summary) bool { return s.ID == "x" })
}
""",
            "state.App.Sessions 禁止直接调用 slices.DeleteFunc 原地修改",
            "internal/app/shell/bad_sess_slices_del.go:8:",
            False,
        ),
        (
            "R5p18-sessions-slices-insert",
            "internal/app/shell/bad_sess_slices_ins.go",
            """package shell
import (
	"slices"
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func bad(a *state.App, sum session.Summary) {
	_ = slices.Insert(a.Sessions, 0, sum)
}
""",
            "state.App.Sessions 禁止直接调用 slices.Insert 原地修改",
            "internal/app/shell/bad_sess_slices_ins.go:8:",
            False,
        ),
        (
            "R5p19-sessions-slices-reverse",
            "internal/app/shell/bad_sess_slices_rev.go",
            """package shell
import (
	"slices"
	"plume/internal/app/state"
)
func bad(a *state.App) {
	slices.Reverse(a.Sessions)
}
""",
            "state.App.Sessions 禁止直接调用 slices.Reverse 原地修改",
            "internal/app/shell/bad_sess_slices_rev.go:7:",
            False,
        ),
        (
            "R5p20-sessions-stdlib-renamed-import",
            "internal/app/shell/bad_sess_renamed_stdlib.go",
            """package shell
import (
	sl "slices"
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func bad(a *state.App) {
	sl.SortFunc(a.Sessions, func(x, y session.Summary) int { return 0 })
}
""",
            "state.App.Sessions 禁止直接调用 slices.SortFunc 原地修改",
            "internal/app/shell/bad_sess_renamed_stdlib.go:8:",
            False,
        ),
        (
            "R5p21-sessions-underlying-conversion",
            "internal/app/shell/bad_sess_conv.go",
            """package shell
import (
	"plume/internal/app/state"
	"plume/internal/core/session"
)
type namedSessions []session.Summary
func bad(a *state.App) {
	s := namedSessions(a.Sessions)
	s[0].Pinned = true
}
""",
            "state.App.Sessions 禁止直接元素字段 .Pinned 赋值",
            "internal/app/shell/bad_sess_conv.go:9:",
            False,
        ),
        (
            "R5p23-sessions-slices-replace",
            "internal/app/shell/bad_sess_slices_replace.go",
            """package shell
import (
	"slices"
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func bad(a *state.App, sum session.Summary) {
	_ = slices.Replace(a.Sessions, 0, 1, sum)
}
""",
            "state.App.Sessions 禁止直接调用 slices.Replace 原地修改",
            "internal/app/shell/bad_sess_slices_replace.go:8:",
            False,
        ),
        (
            "R5p24-sessions-slices-compact",
            "internal/app/shell/bad_sess_slices_compact.go",
            """package shell
import (
	"slices"
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func bad(a *state.App) {
	_ = slices.CompactFunc(a.Sessions, func(x, y session.Summary) bool { return x.ID == y.ID })
}
""",
            "state.App.Sessions 禁止直接调用 slices.CompactFunc 原地修改",
            "internal/app/shell/bad_sess_slices_compact.go:8:",
            False,
        ),
        # Rule 5 扩展：R5 视图表（单责反例）
        (
            "R5q01-views-empty-init-outside-newapp",
            "internal/app/shell/bad_views_init.go",
            """package shell
import "plume/internal/app/state"
func bad() {
	_ = &state.App{Views: map[string]*state.SessionView{}}
}
""",
            "state.App.Views 禁止直接字面量初始化",
            "internal/app/shell/bad_views_init.go:4:",
            False,
        ),
        (
            "R5q02-views-rebind",
            "internal/app/shell/bad_views_rebind.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	a.Views = map[string]*state.SessionView{}
}
""",
            "state.App.Views 禁止直接整表赋值",
            "internal/app/shell/bad_views_rebind.go:4:",
            False,
        ),
        (
            "R5q03-views-key-insert",
            "internal/app/shell/bad_views_insert.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App, v *state.SessionView) {
	a.Views["s1"] = v
}
""",
            "state.App.Views 禁止直接按键赋值",
            "internal/app/shell/bad_views_insert.go:4:",
            False,
        ),
        (
            "R5q04-views-key-overwrite",
            "internal/app/shell/bad_views_overwrite.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App, id string) {
	a.Views[id] = nil
}
""",
            "state.App.Views 禁止直接按键赋值",
            "internal/app/shell/bad_views_overwrite.go:4:",
            False,
        ),
        (
            "R5q05-views-delete",
            "internal/app/shell/bad_views_delete.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App, id string) {
	delete(a.Views, id)
}
""",
            "state.App.Views 禁止直接 delete，请通过 DetachSessionView / DiscardNewSessionView 按实例摘除，正式删除由 CleanupDeletedSessions 编排",
            "internal/app/shell/bad_views_delete.go:4:",
            False,
        ),
        (
            "R5q06-views-clear",
            "internal/app/shell/bad_views_clear.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	clear(a.Views)
}
""",
            "state.App.Views 禁止直接 clear 清空",
            "internal/app/shell/bad_views_clear.go:4:",
            False,
        ),
        (
            "R5q07-views-maps-copy-dest",
            "internal/app/shell/bad_views_maps_copy.go",
            """package shell
import (
	"maps"
	"plume/internal/app/state"
)
func bad(a *state.App, src map[string]*state.SessionView) {
	maps.Copy(a.Views, src)
}
""",
            "state.App.Views 禁止直接调用 maps.Copy 原地修改",
            "internal/app/shell/bad_views_maps_copy.go:7:",
            False,
        ),
        (
            "R5q08-views-maps-deletefunc-renamed",
            "internal/app/shell/bad_views_maps_del.go",
            """package shell
import (
	mp "maps"
	"plume/internal/app/state"
)
func bad(a *state.App) {
	mp.DeleteFunc(a.Views, func(k string, v *state.SessionView) bool { return true })
}
""",
            "state.App.Views 禁止直接调用 maps.DeleteFunc 原地修改",
            "internal/app/shell/bad_views_maps_del.go:7:",
            False,
        ),
        (
            "R5q09-views-local-alias",
            "internal/app/shell/bad_views_alias.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App, v *state.SessionView) {
	m := a.Views
	m["s1"] = v
}
""",
            "state.App.Views 禁止直接按键赋值",
            "internal/app/shell/bad_views_alias.go:5:",
            False,
        ),
        (
            "R5q10-views-closure-captured-alias",
            "internal/app/shell/bad_views_closure.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	m := a.Views
	cb := func() {
		delete(m, "s1")
	}
	_ = cb
}
""",
            "state.App.Views 禁止直接 delete",
            "internal/app/shell/bad_views_closure.go:6:",
            False,
        ),
        (
            "R5q11-views-addr-of",
            "internal/app/shell/bad_views_addr.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	_ = &a.Views
}
""",
            "state.App.Views 禁止直接取址",
            "internal/app/shell/bad_views_addr.go:4:",
            False,
        ),
        (
            "R5q14-views-domain-view-app-field",
            "internal/app/chat/composer/bad_view_views_write.go",
            """package composer
import "plume/internal/app/state"
type view struct {
	app *state.App
}
func (v *view) bad() {
	v.app.Views["x"] = nil
}
""",
            "state.App.Views 禁止直接按键赋值",
            "internal/app/chat/composer/bad_view_views_write.go:7:",
            False,
        ),
        # Rule 5 扩展：R5 来源、别名、授权伪造与 ReplaceSessionList 调用点（单责反例）
        (
            "R5r01-origin-embedded-promotion",
            "internal/app/shell/bad_orig_embed.go",
            """package shell
func (h *app) bad() {
	h.Sessions[0].Pinned = true
}
""",
            "state.App.Sessions 禁止直接元素字段 .Pinned 赋值",
            "internal/app/shell/bad_orig_embed.go:3:",
            False,
        ),
        (
            "R5r02-origin-explicit-dot-app",
            "internal/app/shell/bad_orig_dotapp.go",
            """package shell
func bad(h *app) {
	h.App.Views["s1"] = nil
}
""",
            "state.App.Views 禁止直接按键赋值",
            "internal/app/shell/bad_orig_dotapp.go:3:",
            False,
        ),
        (
            "R5r03-origin-receiver-alias",
            "internal/app/state/bad_orig_recv_alias.go",
            """package state
func (a *App) bad() {
	alias := a
	alias.Sessions[0].Pinned = true
}
""",
            "state.App.Sessions 禁止直接元素字段 .Pinned 赋值",
            "internal/app/state/bad_orig_recv_alias.go:4:",
            False,
        ),
        (
            "R5r04-origin-chained-local-alias",
            "internal/app/shell/bad_orig_chain.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	s1 := a.Sessions
	s2 := s1[1:]
	s3 := s2
	s3[0].Title = "mut"
}
""",
            "state.App.Sessions 禁止直接元素字段 .Title 赋值",
            "internal/app/shell/bad_orig_chain.go:7:",
            False,
        ),
        (
            "R5r05-origin-branch-merge",
            "internal/app/shell/bad_orig_branch.go",
            """package shell
import (
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func bad(a *state.App, flag bool) {
	var list []session.Summary
	if flag {
		list = a.Sessions
	} else {
		list = make([]session.Summary, 1)
	}
	list[0].Pinned = true
}
""",
            "state.App.Sessions 禁止直接元素字段 .Pinned 赋值",
            "internal/app/shell/bad_orig_branch.go:13:",
            False,
        ),
        (
            "R5r06-origin-borrowed-read-callback-sessions",
            "internal/app/sidebar/projects/bad_orig_cb_sess.go",
            """package projects
import (
	"plume/internal/app/state"
	"plume/internal/core/session"
)
type sessReader struct {
	sessions func() []session.Summary
}
func newSessReader(a *state.App) *sessReader {
	return &sessReader{sessions: func() []session.Summary { return a.Sessions }}
}
func (r *sessReader) bad() {
	r.sessions()[0].Pinned = true
}
""",
            "state.App.Sessions 禁止直接元素字段 .Pinned 赋值",
            "internal/app/sidebar/projects/bad_orig_cb_sess.go:13:",
            False,
        ),
        (
            "R5r07-origin-borrowed-read-callback-views",
            "internal/app/sidebar/projects/bad_orig_cb_views.go",
            """package projects
import "plume/internal/app/state"
type viewReader struct {
	views func() map[string]*state.SessionView
}
func newViewReader(a *state.App) *viewReader {
	return &viewReader{views: func() map[string]*state.SessionView { return a.Views }}
}
func (r *viewReader) bad() {
	delete(r.views(), "s1")
}
""",
            "state.App.Views 禁止直接 delete",
            "internal/app/sidebar/projects/bad_orig_cb_views.go:10:",
            False,
        ),
        (
            "R5r08-origin-borrowed-struct-field",
            "internal/app/desktop/media/bad_orig_borrowed_field.go",
            """package media
import "plume/internal/app/state"
type mediaView struct {
	views map[string]*state.SessionView
}
func newMediaView(a *state.App) *mediaView {
	return &mediaView{views: a.Views}
}
func (m *mediaView) bad() {
	m.views["s1"] = nil
}
""",
            "state.App.Views 禁止直接按键赋值",
            "internal/app/desktop/media/bad_orig_borrowed_field.go:10:",
            False,
        ),
        (
            "R5r09-origin-same-pkg-write-helper",
            "internal/app/shell/bad_orig_helper.go",
            """package shell
import (
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func mutateSessions(list []session.Summary) {
	list[0].Pinned = true
}
func bad(a *state.App) {
	mutateSessions(a.Sessions)
}
""",
            "state.App.Sessions 禁止直接元素字段 .Pinned 赋值",
            "internal/app/shell/bad_orig_helper.go:7:",
            False,
        ),
        (
            "R5r10-origin-same-pkg-helper-ptr-escape",
            "internal/app/shell/bad_orig_helper_leak.go",
            """package shell
import (
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func leakElem(list []session.Summary) *session.Summary {
	return &list[0]
}
func bad(a *state.App) {
	_ = leakElem(a.Sessions)
}
""",
            "state.App.Sessions 禁止直接元素取址",
            "internal/app/shell/bad_orig_helper_leak.go:7:",
            False,
        ),
        (
            "R5r11-origin-same-pkg-helper-elem-ptr-write",
            "internal/app/shell/bad_orig_helper_ptr_write.go",
            """package shell
import (
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func mutateElemPtr(list []session.Summary) {
	p := &list[0]
	p.Pinned = true
}
func bad(a *state.App) {
	mutateElemPtr(a.Sessions)
}
""",
            "state.App.Sessions 禁止直接元素字段 .Pinned 赋值",
            "internal/app/shell/bad_orig_helper_ptr_write.go:8:",
            False,
        ),
        (
            "R5r12-origin-forged-plain-func",
            "internal/app/state/bad_forged_func.go",
            """package state
import "plume/internal/core/session"
func InsertSessionSummary(a *App, list []session.Summary) {
	a.Sessions = list
}
""",
            "state.App.Sessions 禁止直接整表赋值",
            "internal/app/state/bad_forged_func.go:4:",
            False,
        ),
        (
            "R5r13-origin-forged-same-name-method-other-pkg",
            "internal/app/shell/bad_forged_method.go",
            """package shell
import "plume/internal/app/state"
func (h *app) AttachSessionView(id string, v *state.SessionView) bool {
	h.Views[id] = v
	return true
}
""",
            "state.App.Views 禁止直接按键赋值",
            "internal/app/shell/bad_forged_method.go:4:",
            False,
        ),
        (
            "R5r14-origin-replace-list-unauthorized-call",
            "internal/app/sidebar/projects/bad_replace_call.go",
            """package projects
import (
	"plume/internal/app/state"
	"plume/internal/core/session"
)
func bad(a *state.App, list []session.Summary) {
	a.ReplaceSessionList(list)
}
""",
            "(*state.App).ReplaceSessionList 仅允许在 internal/app/shell.Run 与 internal/app/shell/sessionctl.(*Controller).ReloadSessions 中直接调用",
            "internal/app/sidebar/projects/bad_replace_call.go:7:",
            False,
        ),
        (
            "R5r15-origin-replace-list-method-value",
            "internal/app/shell/bad_replace_methodval.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	fn := a.ReplaceSessionList
	_ = fn
}
""",
            "(*state.App).ReplaceSessionList 禁止作为方法值或方法表达式传递/缓存",
            "internal/app/shell/bad_replace_methodval.go:4:",
            False,
        ),
        (
            "R5r16-origin-unresolved-sessions-write",
            "internal/app/shell/bad_unresolved_sess.go",
            """package shell
func bad() {
	unknownHost().Sessions = nil
}
""",
            "无法确认 Sessions 写入目标",
            "internal/app/shell/bad_unresolved_sess.go:3:",
            False,
        ),
        (
            "R5r17-origin-unresolved-views-delete",
            "internal/app/shell/bad_unresolved_views.go",
            """package shell
func bad() {
	delete(unknownHost().Views, "s1")
}
""",
            "无法确认 Views 写入目标",
            "internal/app/shell/bad_unresolved_views.go:3:",
            False,
        ),
        (
            "R5r21-origin-deref-type-alias-sessions",
            "internal/app/shell/bad_orig_deref_sess.go",
            """package shell
import st "plume/internal/app/state"
type appAlias = st.App
func bad(host *appAlias) {
	(*host).Sessions[0].Pinned = true
}
""",
            "state.App.Sessions 禁止直接元素字段 .Pinned 赋值",
            "internal/app/shell/bad_orig_deref_sess.go:5:",
            False,
        ),
        (
            "R5r22-swap-sessions",
            "internal/app/shell/bad_swap_sessions.go",
            """package shell
import "plume/internal/app/state"
import "plume/internal/core/session"
func bad(a *state.App) {
	x, y := a.Sessions, make([]session.Summary, 1)
	x, y = y, x
	y[0].Title = "bad"
}
""",
            "state.App.Sessions 禁止直接元素字段 .Title 赋值",
            "internal/app/shell/bad_swap_sessions.go:7:",
            False,
        ),
        (
            "R5r23-swap-views",
            "internal/app/shell/bad_swap_views.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	x, y := a.Views, make(map[string]*state.SessionView)
	x, y = y, x
	clear(y)
}
""",
            "state.App.Views 禁止直接 clear 清空",
            "internal/app/shell/bad_swap_views.go:6:",
            False,
        ),
        (
            "R5r24-named-result",
            "internal/app/shell/bad_named_result.go",
            """package shell
import "plume/internal/app/state"
import "plume/internal/core/session"
func rows(a *state.App) (out []session.Summary) {
	out = a.Sessions
	return
}
func bad(a *state.App) {
	rows(a)[0].Title = "bad"
}
""",
            "state.App.Sessions 禁止直接元素字段 .Title 赋值",
            "internal/app/shell/bad_named_result.go:9:",
            False,
        ),
        (
            "R5r25-getter-alias",
            "internal/app/shell/bad_getter_alias.go",
            """package shell
import "plume/internal/app/state"
import "plume/internal/core/session"
func rows(a *state.App) []session.Summary { return a.Sessions }
func bad(a *state.App) {
	f := rows
	f(a)[0].Title = "bad"
}
""",
            "state.App.Sessions 禁止直接元素字段 .Title 赋值",
            "internal/app/shell/bad_getter_alias.go:7:",
            False,
        ),
        (
            "R5r26-reverse-alias",
            "internal/app/shell/bad_reverse_alias.go",
            """package shell
import "plume/internal/app/state"
import "slices"
import "plume/internal/core/session"
func bad(a *state.App) {
	reverse := slices.Reverse[[]session.Summary]
	reverse(a.Sessions)
}
""",
            "state.App.Sessions 禁止直接调用 slices.Reverse 原地修改",
            "internal/app/shell/bad_reverse_alias.go:7:",
            False,
        ),
        (
            "R5r27-app-overwrite",
            "internal/app/shell/bad_app_overwrite.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	*a = state.App{}
}
""",
            "state.App 禁止整体覆盖",
            "internal/app/shell/bad_app_overwrite.go:4:",
            False,
        ),
        (
            "R5r28-captured-rebound",
            "internal/app/shell/bad_captured_rebound.go",
            """package shell
import "plume/internal/app/state"
import "plume/internal/core/session"
func bad(a *state.App) {
	var rows []session.Summary
	f := func() { rows[0].Title = "bad" }
	rows = a.Sessions
	f()
}
""",
            "state.App.Sessions 禁止直接元素字段 .Title 赋值",
            "internal/app/shell/bad_captured_rebound.go:6:",
            False,
        ),
        (
            "R5s01-draft-write",
            "internal/app/state/bad_draft_write.go",
            """package state
func bad(a *App) {
	a.draft = &SessionView{}
}
""",
            "state.App.Draft 禁止直接",
            "internal/app/state/bad_draft_write.go:3:",
            False,
        ),
        (
            "R5s02-draft-address",
            "internal/app/state/bad_draft_address.go",
            """package state
func bad(a *App) {
	_ = &a.draft
}
""",
            "state.App.Draft 禁止直接",
            "internal/app/state/bad_draft_address.go:3:",
            False,
        ),
        (
            "R5s03-history-index",
            "internal/app/state/bad_history_index.go",
            """package state
func bad(a *App) {
	a.historyIdx++
}
""",
            "state.App.HistoryIdx 禁止直接",
            "internal/app/state/bad_history_index.go:3:",
            False,
        ),
        (
            "R5s04-history-overwrite",
            "internal/app/state/bad_history_overwrite.go",
            """package state
func bad(a *App) {
	a.history = nil
}
""",
            "state.App.History 禁止直接",
            "internal/app/state/bad_history_overwrite.go:3:",
            False,
        ),
        (
            "R5s05-history-alias",
            "internal/app/state/bad_history_alias.go",
            """package state
func bad(a *App) {
	entries := a.history[1:]
	entries[0] = "bad"
}
""",
            "state.App.History 禁止直接",
            "internal/app/state/bad_history_alias.go:4:",
            False,
        ),
        (
            "R5s06-history-copy",
            "internal/app/state/bad_history_copy.go",
            """package state
func bad(a *App) {
	copy(a.history, []string{"bad"})
}
""",
            "state.App.History 禁止直接",
            "internal/app/state/bad_history_copy.go:3:",
            False,
        ),
        (
            "R5s07-history-append",
            "internal/app/state/bad_history_append.go",
            """package state
func bad(a *App) {
	_ = append(a.history, "bad")
}
""",
            "state.App.History 禁止直接",
            "internal/app/state/bad_history_append.go:3:",
            False,
        ),
        (
            "R5s08-history-sort",
            "internal/app/state/bad_history_sort.go",
            """package state
import "slices"
func bad(a *App) {
	slices.Sort(a.history)
}
""",
            "state.App.History 禁止直接",
            "internal/app/state/bad_history_sort.go:4:",
            False,
        ),
        (
            "R5s09-history-closure",
            "internal/app/state/bad_history_closure.go",
            """package state
func bad(a *App) {
	h := a.history
	run := func() { clear(h) }
	run()
}
""",
            "state.App.History 禁止直接",
            "internal/app/state/bad_history_closure.go:4:",
            False,
        ),
        (
            "R5s10-history-elem-ref",
            "internal/app/state/bad_history_elem_ref.go",
            """package state
func bad(a *App) {
	_ = &a.history[0]
}
""",
            "state.App.History 禁止直接",
            "internal/app/state/bad_history_elem_ref.go:3:",
            False,
        ),
        (
            "R5s11-history-helper",
            "internal/app/state/bad_history_helper.go",
            """package state
func mutate(h []string) { h[0] = "bad" }
func bad(a *App) {
	mutate(a.history)
}
""",
            "state.App.History 禁止直接",
            "internal/app/state/bad_history_helper.go:2:",
            False,
        ),
    ]

    for name, rel, content, expect_msg, expect_loc, replace_app in neg_cases:
        tmp = tempfile.mkdtemp(prefix=f"plume-ast-{name}-")
        try:
            make_clean_fixture(tmp)
            if replace_app:
                os.remove(os.path.join(tmp, "internal/app/state/app.go"))
            write_file(tmp, rel, content)
            rc, out, err = run_gate(repo_root, tmp)
            if rc == 0:
                failures.append(f"[NEG {name}] 期望拦截失败却放行! stdout={out}")
            elif expect_msg not in err or expect_loc not in err:
                failures.append(
                    f"[NEG {name}] 未同时命中预期提示 {expect_msg!r} 与位置 {expect_loc!r}；实际 stderr:\n{err}"
                )
            else:
                record_pass(f"NEG {name}", f"精确拦截 ({expect_loc} {expect_msg})")
        finally:
            shutil.rmtree(tmp, ignore_errors=True)

    # --- D2. 需覆写夹具基线文件的 Rule 5 单责反例 ---
    r5_override_neg_cases: list[tuple[str, dict[str, str], str, str]] = [
        (
            "R5p22-sessions-dynamic-new-summary-field",
            {
                "internal/core/session/summary.go": """package session
type Summary struct {
	ID          string
	CustomBadge string
}
func (s Summary) IsChild() bool { return false }
func (s *Summary) UnmarshalJSON(data []byte) error { return nil }
""",
                "internal/app/shell/bad_new_field.go": """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	a.Sessions[0].CustomBadge = "vip"
}
""",
            },
            "state.App.Sessions 禁止直接元素字段 .CustomBadge 赋值",
            "internal/app/shell/bad_new_field.go:4:",
        ),
        (
            "R5q12-views-nonempty-init-in-newapp",
            {
                "internal/app/shell/app.go": """package shell
import "plume/internal/app/state"
type app struct {
	state.App
	ok bool
}
func newApp() *app {
	return &app{App: state.App{
		Views: map[string]*state.SessionView{"s1": nil},
	}}
}
""",
            },
            "state.App.Views 禁止直接字面量初始化",
            "internal/app/shell/app.go:9:",
        ),
        (
            "R5q13-views-ensure-direct-write",
            {
                "internal/app/state/session_collections.go": """package state
import "plume/internal/core/session"
func (a *App) ReplaceSessionList(list []session.Summary) { a.Sessions = list }
func (a *App) EnsureSessionView(id string) (*SessionView, bool) {
	v := &SessionView{Id: id}
	a.Views[id] = v
	return v, true
}
""",
            },
            "state.App.Views 禁止直接按键赋值",
            "internal/app/state/session_collections.go:6:",
        ),
        (
            "R5r18-origin-nested-closure-in-authorized",
            {
                "internal/app/state/session_collections.go": """package state
import "plume/internal/core/session"
func (a *App) ReplaceSessionList(list []session.Summary) {
	func() {
		a.Sessions = list
	}()
}
""",
            },
            "state.App.Sessions 禁止直接整表赋值",
            "internal/app/state/session_collections.go:5:",
        ),
        (
            "R5r19-origin-other-receiver-in-authorized",
            {
                "internal/app/state/session_collections.go": """package state
import "plume/internal/core/session"
func (a *App) ReplaceSessionList(other *App, list []session.Summary) {
	other.Sessions = list
}
""",
            },
            "state.App.Sessions 禁止直接整表赋值",
            "internal/app/state/session_collections.go:4:",
        ),
        (
            "R5r20-origin-forged-value-recv-commit",
            {
                "internal/app/state/bad_val_recv.go": """package state
func (a App) CommitActiveSession(id string) {
	a.CurrentID = id
}
""",
            },
            "state.App.CurrentID 只能在 (*App).CommitActiveSession 中写入",
            "internal/app/state/bad_val_recv.go:3:",
        ),
        # Rule 4 (W4-00): 跨包别名穿透 + 跨包接收者方法返回类型 + kindApp 限定 structName 传播
        (
            "R4ax-cross-pkg-alias-and-method-return-reactive",
            {
                "internal/app/state/prefs/store.go": """package prefs
import "github.com/egoist/mygo/ui"
type Store struct {
	theme *ui.Signal[string]
}
func (s *Store) ThemeSig() *ui.Signal[string] { return s.theme }
""",
                "internal/app/state/prefs_alias.go": """package state
import stateprefs "plume/internal/app/state/prefs"
type PrefsStore = stateprefs.Store
type PairSig[K comparable, V any] = *ui.Signal[K]
""",
                "internal/app/shell/bad_cross_pkg_method.go": """package shell
import "plume/internal/app/state"
func bad(p *state.PrefsStore) {
	go func() {
		_ = p.ThemeSig().Peek()
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外调用主线程响应式句柄方法 .Peek()",
            "internal/app/shell/bad_cross_pkg_method.go:5:",
        ),
        (
            "R4ay-cross-pkg-multi-type-param-generic-alias",
            {
                "internal/app/state/sig_alias.go": """package state
import "github.com/egoist/mygo/ui"
type PairSig[K comparable, V any] = *ui.Signal[K]
""",
                "internal/app/shell/bad_generic_alias.go": """package shell
import "plume/internal/app/state"
func bad(s state.PairSig[string, int]) {
	go func() {
		s.Set("x")
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外调用主线程响应式句柄方法 .Set()",
            "internal/app/shell/bad_generic_alias.go:5:",
        ),
        (
            "R4az-kindapp-structname-cross-pkg-signal-extract",
            {
                "internal/app/state/settings_sig.go": """package state
import "github.com/egoist/mygo/ui"
type SettingsReactive struct {
	Open *ui.Signal[bool]
}
func (a *App) SettingsSignals() *SettingsReactive { return nil }
""",
                "internal/app/shell/bad_app_method_sig.go": """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	sig := a.SettingsSignals().Open
	go func() {
		sig.Set(true)
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外调用主线程响应式句柄方法 .Set()",
            "internal/app/shell/bad_app_method_sig.go:6:",
        ),
        # Rule 4 (Wave 4.1): kit/pane、interaction/* 真实包路径与垂直业务域 Host 可变 UI 子状态字段追踪
        (
            "R4ba-pane-autocomplete-bg-write",
            {
                "internal/app/state/kit/pane/composer_state.go": """package pane
type ComposerAutocompleteState struct {
	Open bool
}
""",
                "internal/app/chat/composer/bad_pane_ac.go": """package composer
import "plume/internal/app/state/kit/pane"
func bad(ac *pane.ComposerAutocompleteState) {
	go func() {
		ac.Open = true
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .Open",
            "internal/app/chat/composer/bad_pane_ac.go:5:",
        ),
        (
            "R4bb-pane-draft-state-spawn-write",
            {
                "internal/app/state/kit/pane/composer_state.go": """package pane
type ComposerDraftState struct {
	Input string
}
""",
                "internal/app/chat/composer/bad_pane_draft.go": """package composer
import (
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
)
func bad(rt *state.Runtime, d *pane.ComposerDraftState) {
	rt.Spawn(func() {
		d.Input = "bg"
	})
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .Input",
            "internal/app/chat/composer/bad_pane_draft.go:8:",
        ),
        (
            "R4bc-interaction-transcript-chatmessage-bg-write",
            {
                "internal/app/state/interaction/transcript/transcript.go": """package transcript
type ChatMessage struct {
	Text string
}
""",
                "internal/app/chat/transcript/bad_msg.go": """package transcript
import statetr "plume/internal/app/state/interaction/transcript"
func bad(m *statetr.ChatMessage) {
	go func() {
		m.Text = "race"
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .Text",
            "internal/app/chat/transcript/bad_msg.go:5:",
        ),
        (
            "R4bd-interaction-transcript-toolcall-bg-write",
            {
                "internal/app/state/interaction/transcript/transcript.go": """package transcript
type ToolCallEntry struct {
	Done bool
}
""",
                "internal/app/chat/tools/bad_toolcall.go": """package tools
import statetr "plume/internal/app/state/interaction/transcript"
func bad(tc *statetr.ToolCallEntry) {
	go func() {
		tc.Done = true
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .Done",
            "internal/app/chat/tools/bad_toolcall.go:5:",
        ),
        (
            "R4be-interaction-transcript-viewport-bg-method",
            {
                "internal/app/state/interaction/transcript/transcript.go": """package transcript
type TranscriptViewport struct {
	Offset float32
}
func (vp *TranscriptViewport) ScrollToBottom() { vp.Offset = 0 }
""",
                "internal/app/chat/transcript/bad_viewport.go": """package transcript
import (
	"plume/internal/app/state"
	statetr "plume/internal/app/state/interaction/transcript"
)
func bad(rt *state.Runtime, vp *statetr.TranscriptViewport) {
	rt.Spawn(func() {
		vp.ScrollToBottom()
	})
}
""",
            },
            "后台协程严禁在 Dispatch 外调用主线程 UI 状态方法 .ScrollToBottom()",
            "internal/app/chat/transcript/bad_viewport.go:8:",
        ),
        (
            "R4bf-interaction-transcript-item-and-gate-bg",
            {
                "internal/app/state/interaction/transcript/transcript.go": """package transcript
type TranscriptItem struct{ Key string }
type ReplyRevealGate struct{ Pending bool }
""",
                "internal/app/chat/transcript/bad_item.go": """package transcript
import statetr "plume/internal/app/state/interaction/transcript"
func bad(item *statetr.TranscriptItem) {
	go func() {
		item.Key = "mutated"
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .Key",
            "internal/app/chat/transcript/bad_item.go:5:",
        ),
        (
            "R4bg-interaction-overlay-revert-modal-bg-write",
            {
                "internal/app/state/interaction/overlay/overlay.go": """package overlay
type RevertModalState struct {
	Open bool
}
""",
                "internal/app/desktop/overlays/bad_revert.go": """package overlays
import stateoverlay "plume/internal/app/state/interaction/overlay"
func bad(m *stateoverlay.RevertModalState) {
	go func() {
		m.Open = true
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .Open",
            "internal/app/desktop/overlays/bad_revert.go:5:",
        ),
        (
            "R4bh-interaction-overlay-confirm-dialog-bg-method",
            {
                "internal/app/state/interaction/overlay/overlay.go": """package overlay
type ConfirmDialogState struct {
	Open bool
}
func (d *ConfirmDialogState) Close() { d.Open = false }
""",
                "internal/app/desktop/overlays/bad_confirm.go": """package overlays
import (
	"plume/internal/app/state"
	stateoverlay "plume/internal/app/state/interaction/overlay"
)
func bad(rt *state.Runtime, d *stateoverlay.ConfirmDialogState) {
	rt.Spawn(func() {
		d.Close()
	})
}
""",
            },
            "后台协程严禁在 Dispatch 外调用主线程 UI 状态方法 .Close()",
            "internal/app/desktop/overlays/bad_confirm.go:8:",
        ),
        (
            "R4bi-interaction-navigation-project-menu-bg-write",
            {
                "internal/app/state/interaction/navigation/nav.go": """package navigation
type ProjectMenuState struct {
	ProjectID string
}
""",
                "internal/app/sidebar/projects/bad_proj_menu.go": """package projects
import statenav "plume/internal/app/state/interaction/navigation"
func bad(menu *statenav.ProjectMenuState) {
	go func() {
		menu.ProjectID = "p2"
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .ProjectID",
            "internal/app/sidebar/projects/bad_proj_menu.go:5:",
        ),
        (
            "R4bj-interaction-diagnostics-setupbar-bg-write",
            {
                "internal/app/state/interaction/diagnostics/diag.go": """package diagnostics
type SetupBarState struct {
	Active bool
}
""",
                "internal/app/settings/dialog/bad_setupbar.go": """package dialog
import statediag "plume/internal/app/state/interaction/diagnostics"
func bad(bar *statediag.SetupBarState) {
	go func() {
		bar.Active = true
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .Active",
            "internal/app/settings/dialog/bad_setupbar.go:5:",
        ),
        (
            "R4bk-interaction-update-state-bg-write",
            {
                "internal/app/state/interaction/update/update.go": """package update
type UpdateState struct {
	DialogOpen bool
}
""",
                "internal/app/desktop/updater/bad_update.go": """package updater
import stateupd "plume/internal/app/state/interaction/update"
func bad(u *stateupd.UpdateState) {
	go func() {
		u.DialogOpen = true
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .DialogOpen",
            "internal/app/desktop/updater/bad_update.go:5:",
        ),
        (
            "R4bl-interaction-welcome-foxintro-bg-write",
            {
                "internal/app/state/interaction/welcome/welcome.go": """package welcome
type FoxIntroUIState struct {
	Playing bool
}
""",
                "internal/app/desktop/onboarding/bad_welcome.go": """package onboarding
import statewelcome "plume/internal/app/state/interaction/welcome"
func bad(fox *statewelcome.FoxIntroUIState) {
	go func() {
		fox.Playing = false
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .Playing",
            "internal/app/desktop/onboarding/bad_welcome.go:5:",
        ),
        (
            "R4bm-domain-host-ptr-state-field-bg-write",
            {
                "internal/app/settings/providers/bad_host_models.go": """package providers
import "github.com/egoist/mygo/ui"
type SettingsModelsState struct {
	Editing bool
	rev     *ui.Signal[uint64]
}
type Host struct {
	Models *SettingsModelsState
	OnSave func()
	Tag    string
}
func bad(h *Host) {
	go func() {
		if h.OnSave != nil {
			h.OnSave()
		}
		_ = h.Tag
		h.Models.Editing = true
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .Editing",
            "internal/app/settings/providers/bad_host_models.go:18:",
        ),
        (
            "R4bn-domain-host-value-state-field-bg-method",
            {
                "internal/app/settings/dialog/scripts/bad_host_scripts.go": """package scripts
import "github.com/egoist/mygo/ui"
type ScriptsSettingsState struct {
	Open  bool
	store *ui.Store[bool]
}
func (s *ScriptsSettingsState) SetOpen(open bool) { s.Open = open }
type Host struct {
	Scripts ScriptsSettingsState
	OnDone  func()
}
func bad(h *Host) {
	go func() {
		h.Scripts.SetOpen(true)
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外调用主线程 UI 状态方法 .SetOpen()",
            "internal/app/settings/dialog/scripts/bad_host_scripts.go:14:",
        ),
        (
            "R4bo-domain-host-value-state-addr-bg-write",
            {
                "internal/app/settings/dialog/scripts/bad_addr_scripts.go": """package scripts
import "github.com/egoist/mygo/ui"
type ScriptsSettingsState struct {
	Dirty bool
	rev   *ui.Signal[uint64]
}
type Host struct {
	Scripts ScriptsSettingsState
}
func bad(h *Host) {
	st := &h.Scripts
	go func() {
		st.Dirty = true
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .Dirty",
            "internal/app/settings/dialog/scripts/bad_addr_scripts.go:13:",
        ),
        (
            "R4bp-domain-direct-reactive-state-param-bg-write",
            {
                "internal/app/settings/providers/bad_direct_state.go": """package providers
import "github.com/egoist/mygo/ui"
type SettingsModelsState struct {
	Dirty bool
	rev   *ui.Signal[uint64]
}
func bad(st *SettingsModelsState) {
	go func() {
		st.Dirty = true
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .Dirty",
            "internal/app/settings/providers/bad_direct_state.go:9:",
        ),
        (
            "R4bq-domain-host-state-direct-go-method",
            {
                "internal/app/settings/dialog/scripts/bad_direct_go.go": """package scripts
import "github.com/egoist/mygo/ui"
type ScriptsSettingsState struct {
	Open bool
	rev  *ui.Signal[uint64]
}
func (s *ScriptsSettingsState) SetOpen(open bool) { s.Open = open }
type Host struct {
	Scripts ScriptsSettingsState
}
func bad(h *Host) {
	go h.Scripts.SetOpen(true)
}
""",
            },
            "后台协程严禁在 Dispatch 外调用主线程 UI 状态方法 .SetOpen()",
            "internal/app/settings/dialog/scripts/bad_direct_go.go:12:",
        ),
        (
            "R4br-domain-host-nested-cross-pkg-state-bg-write",
            {
                "internal/app/settings/providers/host.go": """package providers
import "github.com/egoist/mygo/ui"
type SettingsModelsState struct {
	Editing bool
	rev     *ui.Signal[uint64]
}
type Host struct {
	Models *SettingsModelsState
}
""",
                "internal/app/settings/dialog/bad_nested_host.go": """package dialog
import "plume/internal/app/settings/providers"
type Host struct {
	Providers *providers.Host
}
func bad(h *Host) {
	go func() {
		h.Providers.Models.Editing = true
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .Editing",
            "internal/app/settings/dialog/bad_nested_host.go:8:",
        ),
        (
            "R4bs-domain-host-state-method-value-bg",
            {
                "internal/app/settings/dialog/scripts/bad_method_val.go": """package scripts
import "github.com/egoist/mygo/ui"
type ScriptsSettingsState struct {
	Open bool
	rev  *ui.Signal[uint64]
}
func (s *ScriptsSettingsState) Reset() { s.Open = false }
type Host struct {
	Scripts ScriptsSettingsState
}
func bad(h *Host) {
	fn := h.Scripts.Reset
	go fn()
}
""",
            },
            "后台协程严禁在 Dispatch 外调用主线程 UI 状态方法 .Reset()",
            "internal/app/settings/dialog/scripts/bad_method_val.go:13:",
        ),
        (
            "R4bt-stateful-host-embedded-deps-nested-ui-state",
            {
                "internal/app/settings/providers/host.go": """package providers
import "github.com/egoist/mygo/ui"
type SettingsModelsState struct {
	Editing bool
	rev     *ui.Signal[uint64]
}
type Deps struct{}
type Host struct {
	Deps
	Models *SettingsModelsState
}
""",
                "internal/app/settings/dialog/bad_embedded_deps.go": """package dialog
import "plume/internal/app/settings/providers"
type Deps struct {
	Providers *providers.Host
}
type Host struct {
	Deps
}
func bad(h *Host) {
	go func() {
		h.Providers.Models.Editing = true
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .Editing",
            "internal/app/settings/dialog/bad_embedded_deps.go:11:",
        ),
        (
            "R4bu-stateful-host-dialog-ui-state-bg-write",
            {
                "internal/app/settings/dialog/bad_dialog_ui.go": """package dialog
import "github.com/egoist/mygo/ui"
type DialogUIState struct {
	SettingsScroll        *ui.ScrollState
	SettingsPluginsActive bool
}
type Deps struct {
	OnSaved func()
}
type Host struct {
	Deps
	ui *DialogUIState
}
func bad(h *Host) {
	go func() {
		if h.OnSaved != nil {
			h.OnSaved()
		}
		h.ui.SettingsPluginsActive = true
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .SettingsPluginsActive",
            "internal/app/settings/dialog/bad_dialog_ui.go:19:",
        ),
        (
            "R4bv-stateful-host-markdown-cache-bg-write",
            {
                "internal/app/chat/markdown/bad_md_cache.go": """package markdown
import uimd "plume/internal/ui/engines/markdown"
type markdownCacheState struct {
	baseMDTheme *uimd.Theme
	mdTableWrap map[string]bool
}
type Deps struct {
	OnDone func()
}
type Host struct {
	Deps
	cache markdownCacheState
}
func bad(h *Host) {
	go func() {
		if h.OnDone != nil {
			h.OnDone()
		}
		h.cache.mdTableWrap["k"] = true
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .mdTableWrap",
            "internal/app/chat/markdown/bad_md_cache.go:19:",
        ),
        (
            "R4bw-stateful-host-sidebar-projects-viewstate-bg-write",
            {
                "internal/app/sidebar/projects/bad_proj_viewstate.go": """package projects
import "github.com/egoist/mygo/ui"
type ViewState struct {
	projectSearchHandle ui.Element
	projectPickerScroll *ui.ScrollState
	projectPickerQuery  string
}
type Deps struct {
	OnRefresh func()
}
type Host struct {
	Deps
	state *ViewState
}
func (h *Host) ViewState() *ViewState { return h.state }
func bad(h *Host) {
	go func() {
		if h.OnRefresh != nil {
			h.OnRefresh()
		}
		h.ViewState().projectPickerQuery = "race"
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .projectPickerQuery",
            "internal/app/sidebar/projects/bad_proj_viewstate.go:21:",
        ),
        (
            "R4bx-stateful-host-filelink-cache-bg-method",
            {
                "internal/app/state/kit/pane/file_ref.go": """package pane
type WorkspaceFileRefCache struct{}
func (c *WorkspaceFileRefCache) ResetWhere(match func(string) bool) {}
""",
                "internal/app/chat/filelink/bad_filelink_cache.go": """package filelink
import "plume/internal/app/state/kit/pane"
type Deps struct{}
type Host struct {
	Deps
	fileRefCache pane.WorkspaceFileRefCache
}
func bad(h *Host) {
	go func() {
		h.fileRefCache.ResetWhere(nil)
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外调用主线程 UI 状态方法 .ResetWhere()",
            "internal/app/chat/filelink/bad_filelink_cache.go:10:",
        ),
        (
            "R4by-stateful-host-turnhost-extensions-hub-bg-write",
            {
                "internal/app/state/extensions/hub.go": """package extensions
import "github.com/egoist/mygo/ui"
type HubState struct {
	SkillsQuery        string
	SkillsSearchHandle ui.Element
}
""",
                "internal/app/shell/turnhost/bad_ext_hub.go": """package turnhost
import stateext "plume/internal/app/state/extensions"
type Host struct {
	extensionsHub stateext.HubState
}
func (h *Host) ExtensionsHub() *stateext.HubState { return &h.extensionsHub }
func bad(h *Host) {
	go func() {
		h.ExtensionsHub().SkillsQuery = "race"
	}()
}
""",
            },
            "后台协程严禁在 Dispatch 外直接读写主线程 UI 状态字段 .SkillsQuery",
            "internal/app/shell/turnhost/bad_ext_hub.go:9:",
        ),
        # Rule 5a (W4-17): Route B 终态锁死，严禁回流旧导出名（Draft/History/HistoryIdx）或双态名（currentID/historySig）
        (
            "R5t01-route-b-locked-currentid-forbids-private-dup",
            {
                "internal/app/state/app.go": """package state
import "plume/internal/core/session"
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct{}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct{ Id string }
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      map[string]*SessionView
	draft      *SessionView
	history    []string
	historyIdx int
	CurrentID  string
	currentID  string
}
""",
            },
            "state.App 受保护核心槽位 CurrentID 已锁定为 Route B 字段名 CurrentID，禁止回流或双轨声明 currentID",
            "internal/app/state/app.go:20:",
        ),
        (
            "R5t02-route-b-locked-draft-forbids-reexport",
            {
                "internal/app/state/app.go": """package state
import "plume/internal/core/session"
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct{}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct{ Id string }
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      map[string]*SessionView
	Draft      *SessionView
	history    []string
	historyIdx int
	CurrentID  string
}
""",
            },
            "state.App 受保护核心槽位 Draft 已锁定为 Route B 字段名 draft，禁止回流或双轨声明 Draft",
            "internal/app/state/app.go:16:",
        ),
        (
            "R5t03-route-b-locked-history-forbids-sig-alias",
            {
                "internal/app/state/app.go": """package state
import (
	"github.com/egoist/mygo/ui"
	"plume/internal/core/session"
)
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct{}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct{ Id string }
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      map[string]*SessionView
	draft      *SessionView
	history    []string
	historySig *ui.Signal[[]string]
	historyIdx int
	CurrentID  string
}
""",
            },
            "state.App 受保护核心槽位 History 已锁定为 Route B 字段名 history，禁止回流或双轨声明 historySig",
            "internal/app/state/app.go:21:",
        ),
        # Rule 5d (W4-17): 禁止导出 6 个受保护核心槽位的可写 *ui.Signal / *ui.Store
        (
            "R5t04-exported-writable-signal-currentid",
            {
                "internal/app/state/app.go": """package state
import (
	"github.com/egoist/mygo/ui"
	"plume/internal/core/session"
)
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct{}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct{ Id string }
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      map[string]*SessionView
	draft      *SessionView
	history    []string
	historyIdx int
	CurrentID  *ui.Signal[string]
}
""",
            },
            "state.App 受保护核心槽位 CurrentID 禁止导出可写响应式信号字段 CurrentID",
            "internal/app/state/app.go:22:",
        ),
        (
            "R5t05-exported-writable-store-views",
            {
                "internal/app/state/app.go": """package state
import (
	"github.com/egoist/mygo/ui"
	"plume/internal/core/session"
)
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct{}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct{ Id string }
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      *ui.Store[map[string]*SessionView]
	draft      *SessionView
	history    []string
	historyIdx int
	CurrentID  string
}
""",
            },
            "state.App 受保护核心槽位 Views 禁止导出可写响应式信号字段 Views",
            "internal/app/state/app.go:18:",
        ),
        (
            "R5t06-exported-writable-signal-via-alias-draftsig",
            {
                "internal/app/state/app.go": """package state
import (
	"github.com/egoist/mygo/ui"
	"plume/internal/core/session"
)
type draftSigAlias = *ui.Signal[*SessionView]
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct{}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct{ Id string }
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      map[string]*SessionView
	draft      *SessionView
	DraftSig   draftSigAlias
	history    []string
	historyIdx int
	CurrentID  string
}
""",
            },
            "state.App 受保护核心槽位 Draft 禁止导出可写响应式信号字段 DraftSig",
            "internal/app/state/app.go:21:",
        ),
        # Rule 5d (W4-17): 私有受保护槽位若内含响应式信号仍严禁包外/未授权写方法与方法值
        (
            "R5u01-protected-signal-external-set",
            {
                "internal/app/state/app.go": """package state
import (
	"github.com/egoist/mygo/ui"
	"plume/internal/core/session"
)
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct{}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct{ Id string }
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      map[string]*SessionView
	draft      *ui.Signal[*SessionView]
	history    []string
	historyIdx int
	CurrentID  string
}
func (a *App) DraftSignal() *ui.Signal[*SessionView] { return a.draft }
func (a *App) CommitActiveSession(id string)         { a.CurrentID = id }
""",
                "internal/app/shell/bad_sig_set.go": """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	a.DraftSignal().Set(nil)
}
""",
            },
            "state.App.Draft 禁止直接信号写方法 .Set()",
            "internal/app/shell/bad_sig_set.go:4:",
        ),
        (
            "R5u02-protected-signal-external-alias-update",
            {
                "internal/app/state/app.go": """package state
import (
	"github.com/egoist/mygo/ui"
	"plume/internal/core/session"
)
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct{}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct{ Id string }
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      map[string]*SessionView
	draft      *ui.Signal[*SessionView]
	history    []string
	historyIdx int
	CurrentID  string
}
func (a *App) DraftSignal() *ui.Signal[*SessionView] { return a.draft }
func (a *App) CommitActiveSession(id string)         { a.CurrentID = id }
""",
                "internal/app/shell/bad_sig_update.go": """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	sig := a.DraftSignal()
	sig.Update(func(v *state.SessionView) *state.SessionView { return v })
}
""",
            },
            "state.App.Draft 禁止直接信号写方法 .Update()",
            "internal/app/shell/bad_sig_update.go:5:",
        ),
        (
            "R5u03-protected-signal-external-notify",
            {
                "internal/app/state/app.go": """package state
import (
	"github.com/egoist/mygo/ui"
	"plume/internal/core/session"
)
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct{}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct{ Id string }
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      map[string]*SessionView
	draft      *SessionView
	history    *ui.Store[[]string]
	historyIdx int
	CurrentID  string
}
func (a *App) HistoryStore() *ui.Store[[]string] { return a.history }
func (a *App) CommitActiveSession(id string)     { a.CurrentID = id }
""",
                "internal/app/shell/bad_history_notify.go": """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	a.HistoryStore().Notify()
}
""",
            },
            "state.App.History 禁止直接信号写方法 .Notify()",
            "internal/app/shell/bad_history_notify.go:4:",
        ),
        (
            "R5u04-protected-signal-external-method-value",
            {
                "internal/app/state/app.go": """package state
import (
	"github.com/egoist/mygo/ui"
	"plume/internal/core/session"
)
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct{}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct{ Id string }
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      map[string]*SessionView
	draft      *ui.Signal[*SessionView]
	history    []string
	historyIdx int
	CurrentID  string
}
func (a *App) DraftSignal() *ui.Signal[*SessionView] { return a.draft }
func (a *App) CommitActiveSession(id string)         { a.CurrentID = id }
""",
                "internal/app/shell/bad_draft_method_val.go": """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	fn := a.DraftSignal().Set
	_ = fn
}
""",
            },
            "state.App.Draft 禁止直接获取信号写方法值 .Set",
            "internal/app/shell/bad_draft_method_val.go:4:",
        ),
        (
            "R5u05-protected-signal-helper-and-reader-assert",
            {
                "internal/app/state/app.go": """package state
import (
	"github.com/egoist/mygo/ui"
	"plume/internal/core/session"
)
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct{}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct{ Id string }
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      map[string]*SessionView
	draft      *ui.Signal[*SessionView]
	history    []string
	historyIdx int
	CurrentID  string
}
func (a *App) DraftReader() ui.Reader[*SessionView] { return a.draft }
func (a *App) CommitActiveSession(id string)        { a.CurrentID = id }
""",
                "internal/app/shell/bad_reader_assert.go": """package shell
import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
)
func writeViaHelper(s *ui.Signal[*state.SessionView]) {
	s.Set(nil)
}
func bad(a *state.App) {
	writeViaHelper(a.DraftReader().(*ui.Signal[*state.SessionView]))
}
""",
            },
            "state.App.Draft 禁止直接信号写方法 .Set()",
            "internal/app/shell/bad_reader_assert.go:7:",
        ),
        (
            "R5u06-protected-signal-state-unauthorized-and-closure",
            {
                "internal/app/state/app.go": """package state
import (
	"github.com/egoist/mygo/ui"
	"plume/internal/core/session"
)
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct{}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct{ Id string }
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      map[string]*SessionView
	draft      *ui.Signal[*SessionView]
	history    []string
	historyIdx int
	CurrentID  string
}
func (a *App) CreateDraftView() *SessionView {
	func() {
		a.draft.Set(nil)
	}()
	return nil
}
""",
            },
            "state.App.Draft 禁止直接信号写方法 .Set()",
            "internal/app/state/app.go:26:",
        ),
        (
            "R5u07-protected-signal-state-other-receiver",
            {
                "internal/app/state/app.go": """package state
import (
	"github.com/egoist/mygo/ui"
	"plume/internal/core/session"
)
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct{}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct{ Id string }
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      map[string]*SessionView
	draft      *ui.Signal[*SessionView]
	history    []string
	historyIdx int
	CurrentID  string
}
func (a *App) CreateDraftView(other *App) *SessionView {
	other.draft.Set(nil)
	return nil
}
""",
            },
            "state.App.Draft 禁止直接信号写方法 .Set()",
            "internal/app/state/app.go:25:",
        ),
        (
            "R5u08-private-non-signal-slot-unauthorized-write",
            {
                "internal/app/state/app.go": """package state
import "plume/internal/core/session"
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct{}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct{ Id string }
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      map[string]*SessionView
	draft      *SessionView
	history    []string
	historyIdx int
	CurrentID  string
}
func (a *App) CommitActiveSession(id string) { a.CurrentID = id }
func (a *App) BadMutateDraft() {
	a.draft = nil
}
""",
                "internal/app/state/session_collections.go": """package state
import "plume/internal/core/session"
func (a *App) CreateDraftView() *SessionView { a.draft = &SessionView{}; return a.draft }
func (a *App) DetachDraftView(expected *SessionView) bool { a.draft = nil; return true }
func (a *App) PushHistory(id string) { a.history = append(a.history, id); a.historyIdx = len(a.history) - 1 }
func (a *App) ReplaceSessionList(list []session.Summary) { a.Sessions = list }
""",
            },
            "state.App.Draft 禁止直接赋值",
            "internal/app/state/app.go:23:",
        ),
        # Rule 5m (W4-17): 持久化根（App/WindowScope/PaneScope/SessionView/panel/*.TabState）跨包可达结构体禁止持有 *ui.Memo
        (
            "R5m01-persistent-memo-direct-on-app",
            {
                "internal/app/state/app.go": """package state
import (
	"github.com/egoist/mygo/ui"
	"plume/internal/core/session"
)
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct{}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct{ Id string }
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      map[string]*SessionView
	draft      *SessionView
	history    []string
	historyIdx int
	CurrentID  string
	cachedMemo *ui.Memo[int]
}
""",
            },
            "持久化根结构体 state.App 严禁经 cachedMemo 持有 *ui.Memo/ui.Memo",
            "internal/app/state/app.go:23:",
        ),
        (
            "R5m02-persistent-memo-cross-pkg-windowscope",
            {
                "internal/app/state/envsub/box.go": """package envsub
import "github.com/egoist/mygo/ui"
type EnvBox struct {
	cardMemo *ui.Memo[string]
}
""",
                "internal/app/state/app.go": """package state
import (
	"plume/internal/app/state/envsub"
	"plume/internal/core/session"
)
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct {
	Env *envsub.EnvBox
}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct{ Id string }
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      map[string]*SessionView
	draft      *SessionView
	history    []string
	historyIdx int
	CurrentID  string
}
""",
            },
            "持久化根结构体 state.WindowScope 严禁经 Env.cardMemo 持有 *ui.Memo/ui.Memo",
            "internal/app/state/envsub/box.go:4:",
        ),
        (
            "R5m03-persistent-memo-panel-tabstate",
            {
                "internal/app/panel/git/tab.go": """package git
import "github.com/egoist/mygo/ui"
type TabState struct {
	diffMemo ui.Memo[bool]
}
""",
            },
            "持久化根结构体 panel/git.TabState 严禁经 diffMemo 持有 *ui.Memo/ui.Memo",
            "internal/app/panel/git/tab.go:4:",
        ),
        (
            "R5m04-persistent-memo-generic-alias-sessionview",
            {
                "internal/app/state/app.go": """package state
import (
	"github.com/egoist/mygo/ui"
	"plume/internal/core/session"
)
type cachedMemo[T any] = *ui.Memo[T]
type Preferences struct{ Theme string }
type HostBridgeState struct{ Focus func() }
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type WindowScope struct{}
type PaneScope struct{}
type SessionPopoutWindow struct{}
type SessionView struct {
	Id      string
	summary cachedMemo[string]
}
type App struct {
	RT         *Runtime
	Sessions   []session.Summary
	Views      map[string]*SessionView
	draft      *SessionView
	history    []string
	historyIdx int
	CurrentID  string
}
""",
            },
            "持久化根结构体 state.SessionView 严禁经 summary 持有 *ui.Memo/ui.Memo",
            "internal/app/state/app.go:17:",
        ),
        # Rule 5f: internal/app/state/** 生产代码严禁跨包类型别名与跨包导出符号/构造函数透传转导出
        (
            "R5f01-state-root-type-alias-reexport",
            {
                "internal/app/state/kit/pane/pane.go": """package pane
type Foo struct{ ID string }
""",
                "internal/app/state/bad_alias.go": """package state
import "plume/internal/app/state/kit/pane"
type Foo = pane.Foo
""",
            },
            "internal/app/state/** 生产代码禁止跨包类型别名转导出 type Foo = pane.Foo",
            "internal/app/state/bad_alias.go:3:",
        ),
        (
            "R5f02-state-root-import-alias-generic-type-alias",
            {
                "internal/app/state/kit/pane/pane.go": """package pane
type Box[T any] struct{ Val T }
""",
                "internal/app/state/bad_generic_alias.go": """package state
import statepane "plume/internal/app/state/kit/pane"
type Box[T any] = statepane.Box[T]
""",
            },
            "internal/app/state/** 生产代码禁止跨包类型别名转导出 type Box = statepane.Box",
            "internal/app/state/bad_generic_alias.go:3:",
        ),
        (
            "R5f03-state-kit-subpkg-type-alias-reexport",
            {
                "internal/app/state/kit/pane/pane.go": """package pane
type Foo struct{ ID string }
""",
                "internal/app/state/kit/bad_alias.go": """package kit
import "plume/internal/app/state/kit/pane"
type Foo = pane.Foo
""",
            },
            "internal/app/state/** 生产代码禁止跨包类型别名转导出 type Foo = pane.Foo",
            "internal/app/state/kit/bad_alias.go:3:",
        ),
        (
            "R5f04-state-root-var-constructor-reexport",
            {
                "internal/app/state/kit/pane/pane.go": """package pane
type Foo struct{}
func NewFoo() *Foo { return &Foo{} }
""",
                "internal/app/state/bad_var.go": """package state
import "plume/internal/app/state/kit/pane"
var NewFoo = pane.NewFoo
""",
            },
            "internal/app/state/** 生产代码禁止跨包符号/构造函数透传转导出 var NewFoo = pane.NewFoo",
            "internal/app/state/bad_var.go:3:",
        ),
        (
            "R5f05-state-kit-subpkg-var-reexport",
            {
                "internal/app/state/prefs/defaults.go": """package prefs
var DefaultX = 42
""",
                "internal/app/state/kit/bad_var.go": """package kit
import "plume/internal/app/state/prefs"
var DefaultX = prefs.DefaultX
""",
            },
            "internal/app/state/** 生产代码禁止跨包符号/构造函数透传转导出 var DefaultX = prefs.DefaultX",
            "internal/app/state/kit/bad_var.go:3:",
        ),
        (
            "R5f06-state-root-pkg-submodule-var-reexport",
            {
                "internal/app/state/bad_pkg_var.go": """package state
import "github.com/wJiaaa/plume/pkg/uischema"
var DefaultSpec = uischema.DefaultSpec
""",
            },
            "internal/app/state/** 生产代码禁止跨包符号/构造函数透传转导出 var DefaultSpec = uischema.DefaultSpec",
            "internal/app/state/bad_pkg_var.go:3:",
        ),
    ]
    for name, files, expect_msg, expect_loc in r5_override_neg_cases:
        tmp = tempfile.mkdtemp(prefix=f"plume-ast-{name}-")
        try:
            make_clean_fixture(tmp)
            for rel, content in files.items():
                write_file(tmp, rel, content)
            rc, out, err = run_gate(repo_root, tmp)
            if rc == 0:
                failures.append(f"[NEG {name}] 期望拦截失败却放行! stdout={out}")
            elif expect_msg not in err or expect_loc not in err:
                failures.append(
                    f"[NEG {name}] 未同时命中预期提示 {expect_msg!r} 与位置 {expect_loc!r}；实际 stderr:\n{err}"
                )
            else:
                record_pass(f"NEG {name}", f"精确拦截 ({expect_loc} {expect_msg})")
        finally:
            shutil.rmtree(tmp, ignore_errors=True)

    # --- E. Rule 5e: state.App 顶层命名字段显式封闭白名单硬守卫（allowedStateAppFields） ---
    field_cases_count = 0

    def run_field_case(name: str, fn) -> None:
        nonlocal field_cases_count
        field_cases_count += 1
        tmp = tempfile.mkdtemp(prefix=f"plume-ast-{name}-")
        try:
            detail = fn(tmp)
            record_pass(name, detail)
        except AssertionError as exc:
            failures.append(f"[{name}] {exc}")
        finally:
            shutil.rmtree(tmp, ignore_errors=True)

    def _field_subset_and_delete_allowed(tmp: str) -> str:
        make_clean_fixture(tmp)
        p = os.path.join(tmp, "internal/app/state/app.go")
        src = open(p, encoding="utf-8").read()
        src = src.replace("\tPendingToasts  []string\n\tDataDir        string", "\t// 删除 PendingToasts 后仅保留清单子集字段\n\tDataDir        string")
        write_file(tmp, "internal/app/state/app.go", src)
        rc, out, err = run_gate(repo_root, tmp)
        assert rc == 0, f"删减非受保护字段应自由通过，实得 rc={rc}, stderr={err}"
        assert "OK  check-app-concurrency" in out and err == "", f"预期洁净通过: out={out}, err={err}"
        return "仅含封闭清单子集与删减字段自由通过"

    def _field_full_allowlist_allowed(tmp: str) -> str:
        make_clean_fixture(tmp)
        full_app = """package state

import "plume/internal/core/session"

type Preferences struct{ Theme string }
func (p Preferences) Mode() string { return p.Theme }
type HostBridgeState struct{ Focus func() }
type HostRuntimeState struct{}
type WorkspaceUIState struct{}
type SettingsUIState struct{}
type ComposerUIState struct{}
type AgentRuntimeState struct{}
type SessionListState struct{}
type ChatSplitState struct{}
type AppearanceState struct{}
type PanelScope struct{}
type DraftTarget struct{}
type SessionDraft struct{}
type ProjectModelOverride struct{}
type toastOwnershipState struct{}
type CmdKUIState struct{ Open bool }
type ModelMenuUIState struct{}
func (m *ModelMenuUIState) SetOpen(bool) {}
type PopoutWindow interface{ Update(func()) }
type SessionPopoutWindow struct{ SessionID string }
type WindowScope struct {
	CmdK CmdKUIState
	Win  PopoutWindow
}
func (w *WindowScope) CloseTransientPopovers()          {}
func (w *WindowScope) EnsurePane(id string) *PaneScope { return nil }
type PaneScope struct {
	ModelMenu ModelMenuUIState
	PermOpen  bool
}
func (p *PaneScope) SyncSignals() {}
type AcItemsCacheKey struct{ CurrentID string }
type SessionView struct {
	Id       string
	Loading  bool
	Disposed bool
}
func (v *SessionView) SetGroupOpen(key string, open bool) {}

type App struct {
	RT                       *Runtime
	DataDir, errorText       string
	AgentRuntime             AgentRuntimeState
	PendingToasts            []string
	Prefs                    Preferences
	Providers                []string
	PluginProviders          []string
	ProviderRegistry         any
	ProviderHTTPClient       any
	NewProviderModel         func(string) any
	models                   []string
	modelCatalogRev          any
	ProjectModelOverrideFor  func(string) ProjectModelOverride
	modelIdx                 int
	Sessions                 []session.Summary
	projects                 []string
	Views                    map[string]*SessionView
	draft                    *SessionView
	drafts                   map[DraftTarget]SessionDraft
	CurrentID                string
	history                  []string
	historyIdx               int
	panelScope               *PanelScope
	SidebarOpen              bool
	SessionList              SessionListState
	ChatTitleMenuHandle      any
	ChatPaneHandle           any
	ChatSplit                ChatSplitState
	SplitStage               any
	Host                     HostBridgeState
	HostRuntime              HostRuntimeState
	Workspace                WorkspaceUIState
	SessionWindows           map[string]*SessionPopoutWindow
	Settings                 SettingsUIState
	Composer                 ComposerUIState
	windows                  map[string]*WindowScope
	lastChosenThinkingEffort string
	PluginSurfaces           any
	PluginRules              any
	Appearance               AppearanceState
	toastOwners              *toastOwnershipState
}

func (a *App) FindSession(id string) (string, bool) { return "", false }
func (a *App) PushToast(msg string)                 {}
func (a *App) CurrentView() *SessionView            { return a.draft }
func (a *App) DraftView() *SessionView              { return a.draft }
func (a *App) HistorySnapshot() ([]string, int)     { return append([]string(nil), a.history...), a.historyIdx }
func (a *App) SavePreferences()                     {}
func (a *App) CommitActiveSession(id string)        { a.CurrentID = id }
func (a *App) MainWindow() *WindowScope             { return nil }
func (a *App) PaneScopeFor(id string) *PaneScope    { return nil }
"""
        write_file(tmp, "internal/app/state/app.go", full_app)
        rc, out, err = run_gate(repo_root, tmp)
        assert rc == 0, f"全量 42 个登记字段应全部通过，实得 rc={rc}, stderr={err}"
        assert "OK  check-app-concurrency" in out and err == "", f"预期洁净通过: out={out}, err={err}"
        return "全量 42 个白名单顶层字段精确通过"

    def _field_single_blocked(tmp: str) -> str:
        make_clean_fixture(tmp)
        p = os.path.join(tmp, "internal/app/state/app.go")
        src = open(p, encoding="utf-8").read().replace("DataDir        string", "DataDir        string\n\tSharedFlag     bool")
        write_file(tmp, "internal/app/state/app.go", src)
        rc, out, err = run_gate(repo_root, tmp)
        assert rc != 0, f"新增未登记字段必须硬拦截，实得 rc={rc}, stdout={out}"
        assert "allowedStateAppFields" in err and "禁止新增未登记字段 SharedFlag" in err, f"stderr 缺少预期拦截文案: {err}"
        assert "internal/app/state/app.go:" in err and "状态落位决策树" in err, f"stderr 缺少文件位置或决策树指引: {err}"
        return "新增单个未登记字段触发硬拦截与决策树指引"

    def _field_multi_blocked(tmp: str) -> str:
        make_clean_fixture(tmp)
        p = os.path.join(tmp, "internal/app/state/app.go")
        src = open(p, encoding="utf-8").read().replace("DataDir        string", "DataDir        string\n\tAlphaShared, BetaShared string")
        write_file(tmp, "internal/app/state/app.go", src)
        rc, out, err = run_gate(repo_root, tmp)
        assert rc != 0, f"同行多字段必须硬拦截，实得 rc={rc}, stdout={out}"
        assert "禁止新增未登记字段 AlphaShared" in err and "禁止新增未登记字段 BetaShared" in err, f"同行多字段未逐个拦截: {err}"
        return "多字段同行声明逐个硬拦截"

    def _field_renamed_blocked(tmp: str) -> str:
        make_clean_fixture(tmp)
        p = os.path.join(tmp, "internal/app/state/app.go")
        src = open(p, encoding="utf-8").read().replace("PendingToasts  []string", "ToastQueue     []string")
        write_file(tmp, "internal/app/state/app.go", src)
        rc, out, err = run_gate(repo_root, tmp)
        assert rc != 0, f"改名为未登记字段必须硬拦截，实得 rc={rc}, stdout={out}"
        assert "禁止新增未登记字段 ToastQueue" in err, f"未拦截改名后的新字段 ToastQueue: {err}"
        assert "PendingToasts" not in err, f"已删旧字段不应报错: {err}"
        return "字段改名为未登记名精确拦截"

    def _field_unexported_blocked(tmp: str) -> str:
        make_clean_fixture(tmp)
        p = os.path.join(tmp, "internal/app/state/app.go")
        src = open(p, encoding="utf-8").read().replace("DataDir        string", "DataDir        string\n\tprivateLeak    int")
        write_file(tmp, "internal/app/state/app.go", src)
        rc, out, err = run_gate(repo_root, tmp)
        assert rc != 0, f"未导出新字段同样须硬拦截，实得 rc={rc}, stdout={out}"
        assert "禁止新增未登记字段 privateLeak" in err, f"未拦截未导出新字段 privateLeak: {err}"
        return "未导出未登记字段同样精确硬拦截"

    def _field_nonstandard_filename_blocked(tmp: str) -> str:
        make_clean_fixture(tmp, app_file="internal/app/state/app_types.go")
        p = os.path.join(tmp, "internal/app/state/app_types.go")
        src = open(p, encoding="utf-8").read().replace("DataDir        string", "DataDir        string\n\tExtraField     bool")
        write_file(tmp, "internal/app/state/app_types.go", src)
        rc, out, err = run_gate(repo_root, tmp)
        assert rc != 0, f"非 app.go 文件声明的 state.App 新增字段必须硬拦截，实得 rc={rc}, stdout={out}"
        assert "internal/app/state/app_types.go:" in err and "禁止新增未登记字段 ExtraField" in err, f"未按实际文件路径报错: {err}"
        return "非 app.go 声明的 state.App 新增字段按真实位置拦截"

    def _field_coexist_with_other_hard_error(tmp: str) -> str:
        make_clean_fixture(tmp)
        p = os.path.join(tmp, "internal/app/state/app.go")
        src = open(p, encoding="utf-8").read().replace("DataDir        string", "DataDir        string\n\tCoexistField string")
        write_file(tmp, "internal/app/state/app.go", src)
        write_file(
            tmp,
            "internal/app/shell/bad_coexist.go",
            """package shell
import "plume/internal/app/state"
func bad(a *state.App) {
	a.Views["x"] = nil
}
""",
        )
        rc, out, err = run_gate(repo_root, tmp)
        assert rc != 0, f"必须返回非零: rc={rc}, out={out}"
        assert "禁止新增未登记字段 CoexistField" in err, f"stderr 缺少 Rule 5e 拦截: {err}"
        assert "state.App.Views 禁止直接按键赋值" in err, f"stderr 缺少 Rule 5d 拦截: {err}"
        return "Rule 5e 与其他硬错误并存均完整输出互不掩盖"

    for fname, fn in [
        ("FIELD-subset-and-delete-allowed", _field_subset_and_delete_allowed),
        ("FIELD-full-allowlist-42-fields-allowed", _field_full_allowlist_allowed),
        ("FIELD-single-unregistered-blocked", _field_single_blocked),
        ("FIELD-multi-name-decl-blocked", _field_multi_blocked),
        ("FIELD-renamed-field-blocked", _field_renamed_blocked),
        ("FIELD-unexported-unregistered-blocked", _field_unexported_blocked),
        ("FIELD-nonstandard-filename-blocked", _field_nonstandard_filename_blocked),
        ("FIELD-coexist-with-other-hard-error", _field_coexist_with_other_hard_error),
    ]:
        run_field_case(fname, fn)

    elapsed = time.monotonic() - t0
    if failures:
        for f in failures:
            print(f"FAIL: {f}", file=sys.stderr)
        return 1
    total_neg = len(neg_cases) + len(r5_override_neg_cases)
    print(
        f"OK  check-app-concurrency --self-test: {len(pos_cases)} 正例 + {len(cli_cases)} 参数校验 + "
        f"1 安全缓存回退 + {len(guard_cases)} 防空扫描守卫 + {total_neg} 独立单责反例 + "
        f"{field_cases_count} state.App 字段守卫校验（共 {passed} 项）全部精确通过（{elapsed:.2f}s）！"
    )
    return 0


class TestAppConcurrencySelfTest(unittest.TestCase):
    def test_full_self_test_matrix(self) -> None:
        repo_root = os.path.abspath(os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", ".."))
        self.assertEqual(main(repo_root), 0)


if __name__ == "__main__":
    sys.exit(main())
