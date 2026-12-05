// panel_harness_test.go 为 panel/frame 单域真渲染测试提供轻量面板测试桩，无需引入整壳 shell.view。
package frame_test

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	panelfiles "plume/internal/app/panel/files"
	panelframe "plume/internal/app/panel/frame"
	panelgit "plume/internal/app/panel/git"
	panelpreview "plume/internal/app/panel/preview"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/providers/magpie"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/theme"
)

var testGateway = magpie.Gateway{
	Connected:    true,
	BaseURL:      "http://127.0.0.1:19999",
	APIKey:       "test-key",
	DefaultModel: "company/a",
	Models: []magpie.Model{
		{ID: "company/a", Name: "模型 A", Context: 200000},
		{ID: "company/b", Name: "模型 B", Context: 128000},
	},
}

type panelTestApp struct {
	state.App
	filesHost   panelfiles.Host
	gitHost     panelgit.Host
	previewHost panelpreview.Host
	frameHost   panelframe.Host
}

type panelHarness struct {
	t       *testing.T
	app     *panelTestApp
	tester  *ui.Tester
	updates chan func()
}

func (a *panelTestApp) setGateway(gw magpie.Gateway) {
	a.Gateway = gw
}

func (a *panelTestApp) setThemeSource(src mygo.ThemeSource) {
	a.Prefs.Theme = string(src)
	a.SavePreferences()
	if a.Host.ApplyThemeSource != nil {
		a.Host.ApplyThemeSource(src)
	}
}

func newPanelHarness(t *testing.T) *panelHarness {
	t.Helper()
	h := &panelHarness{
		t:       t,
		updates: make(chan func(), 256),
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
			Prefs:   state.DefaultPreferences(),
			Views:   map[string]*state.SessionView{},
			Drafts:  map[string]state.SessionDraft{},
			Panels: state.PanelHostState{
				SessionPanels:  map[string]*state.SessionPanelState{},
				SessionWindows: map[string]*state.SessionPopoutWindow{},
			},
		},
	}
	h.app = a

	plumeEditorTheme := func(p theme.Palette, bg ui.Color) *editor.Theme {
		et := editor.DefaultTheme(&ui.Theme{Dark: p.Dark})
		ct := codetheme.SyntaxColors(p, bg, a.Prefs.CodeLightThemeID(), a.Prefs.CodeDarkThemeID())
		et.Background = ct.Background
		et.Text = ct.Text
		return et
	}
	a.filesHost = panelfiles.Host{
		NotifyPopoutWindows: func() {},
		OpenFilePreview: func(c *ui.Context, filePath string) {
			panelpreview.OpenFilePreview(&a.App, &a.previewHost, c, filePath)
		},
		SyncCurrentSessionPanelPersistence: func() {},
	}
	a.gitHost = panelgit.Host{
		NotifyPopoutWindows: func() {},
		OpenFilePreview: func(c *ui.Context, filePath string) {
			panelpreview.OpenFilePreview(&a.App, &a.previewHost, c, filePath)
		},
		PlumeEditorTheme:                   plumeEditorTheme,
		RefreshGitStatusFor:                func(string, bool) {},
		LoadBranchesFor:                    func(string) {},
		SyncCurrentSessionPanelPersistence: func() {},
	}
	a.previewHost = panelpreview.Host{
		BuildPreviewFileTree: func(c *ui.Context, keyPrefix string, st *state.FilesPanelState, openPath string, onPick func(path string), p theme.Palette) {
			panelfiles.BuildPreviewFileTree(&a.App, &a.filesHost, c, keyPrefix, st, openPath, onPick, p)
		},
		ConfigureDocumentMarkdownOptions: func(_ *ui.Context, _ *markdown.Options, _ theme.Palette, _ string) {},
		NotifyPopoutWindows:              func() {},
		OpenFilesPanel:                   func(c *ui.Context) { panelfiles.OpenFilesPanel(&a.App, &a.filesHost, c) },
		PlumeEditorTheme:                 plumeEditorTheme,
		PreparePreviewFileTree: func(st *state.FilesPanelState, cwd string, extra []string, openPath string) {
			panelfiles.PreparePreviewFileTree(&a.App, &a.filesHost, st, cwd, extra, openPath)
		},
		ReplyMarkdownTheme: func(p theme.Palette) *markdown.Theme {
			return markdown.DefaultTheme(&ui.Theme{Dark: p.Dark})
		},
		SyncCurrentSessionPanelPersistence: func() {},
	}
	a.frameHost = panelframe.Host{
		Files:                              &a.filesHost,
		Git:                                &a.gitHost,
		Preview:                            &a.previewHost,
		PopoutPanelTab:                     func(*ui.Context, int) {},
		SessionTitleByID:                   func(string) string { return "" },
		StopSession:                        func(string) {},
		SyncCurrentSessionPanelPersistence: func() {},
	}

	h.tester = ui.NewTester(func(c *ui.Context) {
		if len(a.PendingToasts) > 0 {
			for _, toast := range a.PendingToasts {
				c.AddToast(toast)
			}
			a.PendingToasts = a.PendingToasts[:0]
		}
		dark := c.Theme().Dark
		if a.Prefs.Theme == string(mygo.ThemeDark) {
			dark = true
		} else if a.Prefs.Theme == string(mygo.ThemeLight) {
			dark = false
		}
		p := kit.PlumePalette(dark, state.AccentPresets[0].Color, 0.5)
		p.Reduced = a.ReduceMotion(c)
		panelW := a.Prefs.PanelWidth
		if panelW <= 0 {
			panelW = 520
		}
		ui.Row(c).Fill().Background(p.Shell).Children(func() {
			if a.Panels.PanelOpen {
				panelframe.BuildPanel(&a.App, &a.frameHost, c, p, panelW, 1, false, false, false, 0)
			}
		})
	}, 1200, 760)
	h.tester.SetLocale("zh-Hans")
	a.Host.ApplyThemeSource = func(source mygo.ThemeSource) {
		switch source {
		case mygo.ThemeLight:
			h.tester.SetDark(false)
		case mygo.ThemeDark:
			h.tester.SetDark(true)
		}
	}
	return h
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
			h.t.Fatalf("等待超时：%s", what)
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
