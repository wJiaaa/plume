// panel_harness_test.go 为 panel/frame 单域真渲染测试提供轻量面板测试桩，无需引入整壳 shell.view。
package frame_test

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	panelfiles "plume/internal/app/panel/files"
	panelframe "plume/internal/app/panel/frame"
	panelgit "plume/internal/app/panel/git"
	panelplan "plume/internal/app/panel/plan"
	panelpreview "plume/internal/app/panel/preview"
	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/theme"
)

func assertNoReactiveIssues(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现未追踪信号读取 Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现绑定/视图内非法写信号 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现静态无依赖副作用 StaticEffects: %v", se)
	}
}

type panelTestApp struct {
	state.App
	filesHost   panelfiles.Host
	gitHost     panelgit.Host
	planHost    panelplan.Host
	previewHost panelpreview.Host
	frameHost   panelframe.Host
}

type panelHarness struct {
	t       *testing.T
	app     *panelTestApp
	tester  *ui.Tester
	ctx     *ui.Context
	updates chan func()
	darkSig *ui.Signal[bool]
}

func (a *panelTestApp) setThemeSource(src mygo.ThemeSource) {
	a.Prefs.SetTheme(string(src))
	a.SavePreferences()
	if a.Host.ApplyThemeSource != nil {
		a.Host.ApplyThemeSource(src)
	}
}

func (h *panelHarness) ctrl() *panelframe.Controller {
	return h.app.frameHost.Ctrl
}

func newPanelHarness(t *testing.T) *panelHarness {
	t.Helper()
	h := &panelHarness{
		t:       t,
		updates: make(chan func(), 256),
		darkSig: ui.NewSignal(false),
	}
	dir := t.TempDir()
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir:  dir,
		Dispatch: func(fn func()) { h.updates <- fn },
	})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &panelTestApp{
		App: state.App{
			RT:      rt,
			DataDir: dir,
			Prefs:   prefs.NewStore(prefs.DefaultPreferences()),
			Views:   map[string]*state.SessionView{},
		},
	}
	h.app = a

	plumeEditorTheme := func(p theme.Palette, bg s.Color) *editor.Theme {
		et := editor.DefaultTheme(&ui.Theme{Dark: p.Dark})
		ct := codetheme.SyntaxColors(p, bg, a.Prefs.CodeLightThemeID(), a.Prefs.CodeDarkThemeID())
		et.Background = ct.Background
		et.Text = ct.Text
		return et
	}
	a.filesHost = panelfiles.Host{
		Deps: panelfiles.Deps{
			OpenFilePreview: func(filePath string) {
				panelpreview.OpenFilePreview(&a.App, &a.previewHost, filePath)
			},
		},
	}
	a.gitHost = panelgit.Host{
		Deps: panelgit.Deps{
			OpenFilePreview: func(filePath string) {
				panelpreview.OpenFilePreview(&a.App, &a.previewHost, filePath)
			},
			PlumeEditorTheme:    plumeEditorTheme,
			RefreshGitStatusFor: func(string, bool) {},
			LoadBranchesFor:     func(string) {},
		},
	}
	a.previewHost = panelpreview.Host{
		Deps: panelpreview.Deps{
			ConfigureDocumentMarkdownOptions: func(_ *markdown.Options, _, _ string) {},
			OpenFilesPanel:                   func() { panelfiles.OpenFilesPanel(&a.App, &a.filesHost) },
			PlumeEditorTheme:                 plumeEditorTheme,
			ReplyMarkdownTheme: func(p theme.Palette) *markdown.Theme {
				return markdown.DefaultTheme(&ui.Theme{Dark: p.Dark})
			},
		},
	}
	a.frameHost = panelframe.Host{
		Files:          &a.filesHost,
		Git:            &a.gitHost,
		Plan:           &a.planHost,
		Preview:        &a.previewHost,
		PopoutPanelTab: func(int) {},
		OpenSession:    func(string) {},
		StopSession:    func(string) {},
		WorkspaceNav: harnessWorkspaceNav{
			openFile: func(filePath string) {
				panelpreview.OpenFilePreview(&a.App, &a.previewHost, filePath)
			},
			openPlan: func(sid, reqID, title, filePath, md string) {
				panelplan.OpenPlanPanel(&a.App, &a.planHost, sid, reqID, title, filePath, md)
			},
		},
	}
	ctrl := panelframe.NewController(&a.App, &a.frameHost)
	a.Host.ClosePanelAddMenu = ctrl.CloseAddMenu

	type rootKey struct {
		open   bool
		dark   bool
		panelW float32
	}
	localeReady := ui.NewSignal(false)
	h.tester = ui.NewTester(func() {
		c := ui.Current()
		h.ctx = c
		ui.Show(localeReady, func() {
			ui.DynamicOn(func() rootKey {
				_ = a.PanelSignals().WatchFrame()
				_ = a.WatchStageNav()
				_ = a.WatchPanelGeomRev()
				_ = a.Appearance.SkinRev()
				dark := h.darkSig.Get()
				if a.Prefs.Theme() == string(mygo.ThemeDark) {
					dark = true
				} else if a.Prefs.Theme() == string(mygo.ThemeLight) {
					dark = false
				}
				panelW := a.Prefs.PanelWidth()
				if snapW := ctrl.LayoutSnapshot(ctrl.CurrentScope().SessionID).Width; snapW > 0 {
					panelW = snapW
				}
				if panelW <= 0 {
					panelW = 520
				}
				return rootKey{open: ctrl.IsPanelOpen(), dark: dark, panelW: panelW}
			}, func(rk rootKey) {
				if len(a.PendingToasts) > 0 && c != nil {
					for _, toast := range a.PendingToasts {
						c.AddToast(toast)
					}
					a.PendingToasts = a.PendingToasts[:0]
				}
				p := theme.Compute(rk.dark, prefs.AccentPresets[0].Color, 0.5)
				p.Reduced = a.ReduceMotion()
				ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
					if rk.open {
						panelframe.BuildPanelLive(&a.frameHost, panelframe.PanelLiveLayout{
							InnerPanelW: func() float32 { return rk.panelW }, PanelProgress: func() float32 { return 1 },
							MaxProgress: func() float32 { return 0 }, ToggleRightPad: func() float32 { return 0 },
						})
					}
				})
			})
		})
	}, 1200, 760)
	h.tester.SetLocale("zh-Hans")
	localeReady.Set(true)
	a.Host.ApplyThemeSource = func(source mygo.ThemeSource) {
		switch source {
		case mygo.ThemeLight:
			h.tester.SetDark(false)
			h.darkSig.Set(false)
		case mygo.ThemeDark:
			h.tester.SetDark(true)
			h.darkSig.Set(true)
		}
		a.Appearance.BumpSkin()
	}
	t.Cleanup(func() { assertNoReactiveIssues(t, h.tester) })
	return h
}

func (h *panelHarness) setDark(dark bool) {
	h.tester.SetDark(dark)
	h.darkSig.Set(dark)
	if dark {
		h.app.Prefs.SetTheme(string(mygo.ThemeDark))
	} else {
		h.app.Prefs.SetTheme(string(mygo.ThemeLight))
	}
	h.app.Appearance.BumpSkin()
}

func (h *panelHarness) runInWindow(fn func()) {
	h.t.Helper()
	if h.ctx == nil {
		h.tester.Frame()
	}
	h.ctx.Post(fn)
	h.tester.Frame()
}

func (h *panelHarness) drain() {
	for {
		select {
		case fn := <-h.updates:
			fn()
		default:
			return
		}
	}
}

func (h *panelHarness) settle() {
	h.drain()
	h.tester.Frame()
	h.tester.Advance(400 * time.Millisecond)
	h.drain()
	h.tester.Frame()
}

func (h *panelHarness) applyUntil(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.After(8 * time.Second)
	for {
		h.drain()
		if cond() {
			return
		}
		select {
		case fn := <-h.updates:
			fn()
		case <-deadline:
			h.t.Fatalf("等待超时：%s（texts=%q access=%d）", what, h.tester.Texts(), len(h.tester.AccessAll()))
		}
	}
}

func writeCenterBoxTransparentPNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	x0, x1 := w/4, w*3/4
	y0, y1 := h/4, h*3/4
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 32, G: 132, B: 232, A: 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func runTempGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=PlumeTest",
		"GIT_AUTHOR_EMAIL=test@plume.local",
		"GIT_COMMITTER_NAME=PlumeTest",
		"GIT_COMMITTER_EMAIL=test@plume.local",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return string(out)
}

func TestPanelHarnessCloseAddMenuViaAppHost(t *testing.T) {
	h := newPanelHarness(t)
	root := t.TempDir()
	samplePath := filepath.Join(root, "readme.md")
	if err := os.WriteFile(samplePath, []byte("# Hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.app.ReplaceProjects([]project.Project{{ID: "p-pop", Name: "demo", Path: root}})
	h.app.ReplaceSessionList([]session.Summary{{ID: "s-pop", ProjectID: "p-pop", CWD: root, Title: "popover-test"}})
	h.app.CommitActiveSession("s-pop")
	h.app.SyncStageNav()
	h.ctrl().ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "s-pop"})

	panelpreview.OpenFilePreview(&h.app.App, &h.app.previewHost, samplePath)
	prevRef, ok := h.ctrl().ActiveTab()
	if !ok || prevRef.Kind != string(statewf.PanelPreview) {
		t.Fatalf("打开预览后应激活预览标签：ref=%+v ok=%v", prevRef, ok)
	}
	h.settle()

	treeBtnLabel := locales.In("zh-Hans").MenuProjectFiles()
	if err := h.tester.Click(treeBtnLabel); err != nil {
		t.Fatalf("点击预览顶栏快捷文件树按钮 %q 失败：%v", treeBtnLabel, err)
	}
	h.tester.Frame()

	h.ctrl().StartPane().CustomizeMenuOpen = true
	h.ctrl().StartPane().PluginsMenuOpen = true
	if !h.ctrl().HasStartPaneMenuOpen() || !panelpreview.HasOpenTreePopover(&h.app.previewHost, prevRef.ID) {
		t.Fatalf("前置条件未满足：startMenu=%v treePopover=%v",
			h.ctrl().HasStartPaneMenuOpen(), panelpreview.HasOpenTreePopover(&h.app.previewHost, prevRef.ID))
	}

	// 叶子面板经由 app.Host.ClosePanelAddMenu 触发 CloseAddMenu，应同步关闭开始页浮层与预览文件树浮层。
	panelfiles.OpenFilesPanel(&h.app.App, &h.app.filesHost)
	if h.ctrl().HasStartPaneMenuOpen() || panelpreview.HasOpenTreePopover(&h.app.previewHost, prevRef.ID) {
		t.Fatalf("经 app.Host.ClosePanelAddMenu 触发后浮层仍未关闭：startMenu=%v treePopover=%v",
			h.ctrl().HasStartPaneMenuOpen(), panelpreview.HasOpenTreePopover(&h.app.previewHost, prevRef.ID))
	}
}

type harnessWorkspaceNav struct {
	openFile func(string)
	openPlan func(string, string, string, string, string)
}

func (n harnessWorkspaceNav) OpenFilePreview(p string) {
	if n.openFile != nil {
		n.openFile(p)
	}
}

func (n harnessWorkspaceNav) OpenPlanPanel(sid, reqID, title, filePath, md string) {
	if n.openPlan != nil {
		n.openPlan(sid, reqID, title, filePath, md)
	}
}

func (harnessWorkspaceNav) OpenURL(string, string, bool) error { return nil }
