// test_harness_test.go 提供原生内置浏览器叶子面板的无头测试夹具，直连 Host 与 StartPageHost 回调。
package browser

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/browserdata"
	statewf "plume/internal/app/state/workflow"
)

type recordedOmniboxCall struct {
	tabID     int
	sessionID string
	cwd       string
	input     string
	newTab    bool
}

type recordedInspectSend struct {
	tabID             int
	sessionID         string
	webTabID          string
	captureScreenshot bool
}

type recordedApproval struct {
	sessionID  string
	approvalID string
	approved   bool
	always     bool
}

type recordedAuthSubmit struct {
	sessionID string
	webTabID  string
	username  string
	password  string
}

type recordedToast struct {
	text  string
	isErr bool
}

type panelTestHarness struct {
	snap     PanelSnapshot
	settings browserdata.BrowserSettings

	localListeners    []func()
	settingsListeners []func()

	mounts         []MountInfo
	visibilities   []bool
	navOps         [][2]string // [webTabID, op]
	omniboxCalls   []recordedOmniboxCall
	switchCalls    []string
	closeCalls     []string
	wakeCalls      []string
	viewportCalls  []browserdata.ViewportSpec
	devToolsCalls  []string
	externalCalls  []string
	crashRecovers  []string
	inspectToggles []bool
	inspectSends   []recordedInspectSend
	inspectDismiss int
	approvals      []recordedApproval
	stopTakeovers  int
	trustCerts     []string
	dismissCerts   []string
	authSubmits    []recordedAuthSubmit
	authDismisses  []string
	permGrants     []bool // reload flag
	permDenies     []string
	reorderCalls   [][2]string
	toasts         []recordedToast

	// 可选写盘错误注入，用于验证起始页与工具栏不吞错。
	saveAppErr      error
	deleteAppErr    error
	reorderAppsErr  error
	toggleFavErr    error
	updateBgErr     error
	resetBgErr      error
	setEngineErr    error
	addEngineErr    error
	removeEngineErr error
}

func newPanelTestHarness(initSnap PanelSnapshot) *panelTestHarness {
	return &panelTestHarness{
		snap:     initSnap,
		settings: browserdata.DefaultBrowserSettings(),
	}
}

func (h *panelTestHarness) notifyLocal() {
	for _, fn := range h.localListeners {
		if fn != nil {
			fn()
		}
	}
}

func (h *panelTestHarness) notifySettings() {
	for _, fn := range h.settingsListeners {
		if fn != nil {
			fn()
		}
	}
}

func (h *panelTestHarness) host(inlineHeaderTabs bool) *Host {
	return &Host{
		Deps: Deps{
			InlineHeaderTabs: inlineHeaderTabs,
			WatchLocal: func(c *ui.Context, fn func()) func() {
				wrapped := func() {
					if c != nil {
						c.Post(fn)
						return
					}
					fn()
				}
				h.localListeners = append(h.localListeners, wrapped)
				return func() {}
			},
			Snapshot: func(_ int, _ string) PanelSnapshot {
				return h.snap
			},
			WebViewAvailable: func() bool { return true },
			Focused:          func(_ int) bool { return !h.snap.Blurred },
			SyncMount: func(info MountInfo) (bool, error) {
				h.mounts = append(h.mounts, info)
				return false, nil
			},
			OnVisibilityChange: func(_ int, shown bool) {
				h.visibilities = append(h.visibilities, shown)
			},
			Navigate: func(_ int, _, webTabID, op string, done func(error)) {
				h.navOps = append(h.navOps, [2]string{webTabID, op})
				if op == "reload" {
					h.snap.RedirectLoopBlocked = false
				}
				if done != nil {
					done(nil)
				}
			},
			OpenFromOmnibox: func(tabID int, sessionID, cwd, input string, newTab bool, done func(error)) {
				h.omniboxCalls = append(h.omniboxCalls, recordedOmniboxCall{
					tabID: tabID, sessionID: sessionID, cwd: cwd, input: input, newTab: newTab,
				})
				if done != nil {
					done(nil)
				}
			},
			SwitchTab: func(_ int, _, webTabID string) error {
				h.switchCalls = append(h.switchCalls, webTabID)
				h.snap.ActiveTabID = webTabID
				for i := range h.snap.Tabs {
					h.snap.Tabs[i].ActiveForUser = h.snap.Tabs[i].ID == webTabID
				}
				return nil
			},
			CloseTab: func(_ int, _, webTabID string) error {
				h.closeCalls = append(h.closeCalls, webTabID)
				next := make([]WebTab, 0, len(h.snap.Tabs))
				for _, t := range h.snap.Tabs {
					if t.ID != webTabID {
						next = append(next, t)
					}
				}
				h.snap.Tabs = next
				return nil
			},
			WakeTab: func(_ int, _, webTabID string, done func(error)) {
				h.wakeCalls = append(h.wakeCalls, webTabID)
				for i := range h.snap.Tabs {
					if h.snap.Tabs[i].ID == webTabID {
						h.snap.Tabs[i].Sleeping = false
						h.snap.Tabs[i].Loaded = true
					}
				}
				if done != nil {
					done(nil)
				}
			},
			SetViewport: func(_ int, _, webTabID string, vp browserdata.ViewportSpec, done func(error)) {
				h.viewportCalls = append(h.viewportCalls, vp)
				for i := range h.snap.Tabs {
					if h.snap.Tabs[i].ID == webTabID {
						h.snap.Tabs[i].Viewport = vp
					}
				}
				if done != nil {
					done(nil)
				}
			},
			OpenDevTools: func(_ int, _, webTabID string) error {
				h.devToolsCalls = append(h.devToolsCalls, webTabID)
				return nil
			},
			OpenExternal: func(rawURL string) error {
				h.externalCalls = append(h.externalCalls, rawURL)
				return nil
			},
			RecoverCrash: func(_ int, _, webTabID string) error {
				h.crashRecovers = append(h.crashRecovers, webTabID)
				h.snap.Crashed = false
				return nil
			},
			ToggleInspect: func(_ int, _, _ string, active bool) error {
				h.inspectToggles = append(h.inspectToggles, active)
				h.snap.InspectActive = active
				if !active {
					h.snap.Inspect = nil
				}
				return nil
			},
			SendInspect: func(tabID int, sessionID, webTabID string, captureScreenshot bool) error {
				h.inspectSends = append(h.inspectSends, recordedInspectSend{
					tabID: tabID, sessionID: sessionID, webTabID: webTabID, captureScreenshot: captureScreenshot,
				})
				h.snap.Inspect = nil
				h.snap.InspectActive = false
				return nil
			},
			DismissInspect: func(_ int, _, _ string) error {
				h.inspectDismiss++
				h.snap.Inspect = nil
				h.snap.InspectActive = false
				return nil
			},
			ResolveApproval: func(sessionID, approvalID string, approved, always bool) error {
				h.approvals = append(h.approvals, recordedApproval{
					sessionID: sessionID, approvalID: approvalID, approved: approved, always: always,
				})
				next := make([]Approval, 0, len(h.snap.Approvals))
				for _, a := range h.snap.Approvals {
					if a.ID != approvalID {
						next = append(next, a)
					}
				}
				h.snap.Approvals = next
				return nil
			},
			StopTakeover: func(_ string) error {
				h.stopTakeovers++
				h.snap.AgentLock = browserdata.AgentLockState{}
				h.snap.ActiveTabLock = browserdata.AgentLockState{}
				return nil
			},
			TrustCert: func(_, webTabID string) error {
				h.trustCerts = append(h.trustCerts, webTabID)
				h.snap.CertErr = nil
				h.snap.LoadErr = ""
				h.notifyLocal()
				return nil
			},
			DismissCertErr: func(_, webTabID string) {
				h.dismissCerts = append(h.dismissCerts, webTabID)
				h.snap.CertErr = nil
				h.notifyLocal()
			},
			SubmitAuth: func(sessionID, webTabID, username, password string) error {
				h.authSubmits = append(h.authSubmits, recordedAuthSubmit{
					sessionID: sessionID, webTabID: webTabID, username: username, password: password,
				})
				h.snap.AuthPrompt = nil
				h.notifyLocal()
				return nil
			},
			DismissAuth: func(_, webTabID string) {
				h.authDismisses = append(h.authDismisses, webTabID)
				h.snap.AuthPrompt = nil
				h.notifyLocal()
			},
			GrantPermission: func(_, _ string, reload bool) error {
				h.permGrants = append(h.permGrants, reload)
				h.snap.PermPrompt = nil
				h.notifyLocal()
				return nil
			},
			DenyPermission: func(_, webTabID string) {
				h.permDenies = append(h.permDenies, webTabID)
				h.snap.PermPrompt = nil
				h.notifyLocal()
			},
			StartPage: h.startPageHost(),
		},
	}
}

func (h *panelTestHarness) startPageHost() *StartPageHost {
	return &StartPageHost{
		Settings: func() browserdata.BrowserSettings {
			return h.settings.Clone()
		},
		WatchSettings: func(c *ui.Context, fn func()) func() {
			wrapped := func() {
				if c != nil {
					c.Post(fn)
					return
				}
				fn()
			}
			h.settingsListeners = append(h.settingsListeners, wrapped)
			return func() {}
		},
		SaveApp: func(app browserdata.StartPageApp) error {
			if h.saveAppErr != nil {
				return h.saveAppErr
			}
			if _, err := h.settings.SaveStartPageApp(app); err != nil {
				return err
			}
			return nil
		},
		DeleteApp: func(id string) error {
			if h.deleteAppErr != nil {
				return h.deleteAppErr
			}
			h.settings.DeleteStartPageApp(id)
			return nil
		},
		ReorderApps: func(fromID, toID string) error {
			h.reorderCalls = append(h.reorderCalls, [2]string{fromID, toID})
			if h.reorderAppsErr != nil {
				return h.reorderAppsErr
			}
			h.settings.ReorderStartPageApps(fromID, toID)
			return nil
		},
		ToggleFavorite: func(title, rawURL string) (bool, error) {
			if h.toggleFavErr != nil {
				return false, h.toggleFavErr
			}
			added, _, err := h.settings.ToggleBookmark(title, rawURL)
			return added, err
		},
		UpdateBackground: func(mode, preset, customFile string, blur *bool, blurLevel int) error {
			if h.updateBgErr != nil {
				return h.updateBgErr
			}
			if mode != "" {
				h.settings.StartPage.Background.Mode = mode
			}
			if preset != "" {
				h.settings.StartPage.Background.Preset = preset
			}
			if customFile != "" {
				h.settings.StartPage.Background.CustomFile = customFile
			}
			if blur != nil {
				v := *blur
				h.settings.StartPage.Background.Blur = &v
			}
			if blurLevel > 0 {
				h.settings.StartPage.Background.BlurLevel = blurLevel
			}
			h.settings.StartPage.Background = h.settings.StartPage.Background.Normalize()
			return nil
		},
		ResetBackground: func() error {
			if h.resetBgErr != nil {
				return h.resetBgErr
			}
			h.settings.StartPage.Background = browserdata.DefaultStartPageBackground()
			return nil
		},
		SetSearchEngine: func(id string) error {
			if h.setEngineErr != nil {
				return h.setEngineErr
			}
			h.settings.SearchEngine = id
			h.settings = h.settings.Normalize()
			return nil
		},
		AddSearchEngine: func(name, tmpl string) error {
			if h.addEngineErr != nil {
				return h.addEngineErr
			}
			_, err := h.settings.AddCustomSearchEngine(name, tmpl, true)
			return err
		},
		RemoveSearchEngine: func(id string) error {
			if h.removeEngineErr != nil {
				return h.removeEngineErr
			}
			h.settings.RemoveCustomSearchEngine(id)
			return nil
		},
		PickAndSaveImage: func(_, _ string, onSaved func(string), _ func(string)) {
			if onSaved != nil {
				onSaved("custom_wall.png")
			}
		},
		NotifyToast: func(text string, isErr bool) {
			h.toasts = append(h.toasts, recordedToast{text: text, isErr: isErr})
		},
	}
}

func makePanelRef(tabID int, sessionID string) statewf.PanelTabRef {
	return statewf.PanelTabRef{
		ID:   tabID,
		Kind: PanelKind,
		Owner: statewf.PanelOwnerKey{
			WindowID:  "main",
			SessionID: sessionID,
		},
	}
}

func assertCleanSignals(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected Untracked signal reads: %+v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected StaticEffects: %+v", se)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Fatalf("unexpected OwnedWrites: %+v", writes)
	}
}
