// lsp_visual_test.go 验证「设置 › 语言服务（LSP）」在浅色/深色、宽窄窗与展开 LSP 安装抽屉下的真渲染几何边界，
// 并在设置 PLUME_LSP_SNAPSHOT_DIR 时输出视觉核对 PNG。
package searchindex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	corelsp "plume/internal/core/agent/runtime/lsp"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func sampleLSPVisualState() (*LSPState, LSPHost) {
	st := NewLSPState()
	st.SelectedWorkspace = "/workspace/plume"
	st.LSPLoaded = true
	st.ExpandedLSP = map[corelsp.Language]bool{
		corelsp.LangTypeScript: true,
	}
	st.LSPStatuses = []LSPProbeStatus{
		{Language: corelsp.LangTypeScript, DisplayName: "TypeScript / JavaScript", Found: false},
		{Language: corelsp.LangPython, DisplayName: "Python", Found: false},
		{
			Language:    corelsp.LangGo,
			DisplayName: "Go",
			Found:       true,
			ServerName:  "gopls",
			BinaryPath:  "/usr/local/bin/gopls",
			RunningPID:  41820,
		},
		{Language: corelsp.LangRust, DisplayName: "Rust", Found: false},
		{
			Language:    corelsp.LangCPP,
			DisplayName: "C / C++",
			Found:       true,
			ServerName:  "clangd",
			BinaryPath:  "/usr/bin/clangd",
		},
	}
	host := LSPHost{
		WorkspaceRoot: st.SelectedWorkspace,
		Projects: []ProjectChoice{
			{ID: "p1", Name: "plume", RootPath: st.SelectedWorkspace},
			{ID: "p2", Name: "satin-mygo", RootPath: "/workspace/satin-mygo"},
		},
		Reduced:             true,
		OnCopyTextWithToast: func(string, string) {},
	}
	return st, host
}

func TestLSPLayoutNoOverflowAcrossWidthsAndThemes(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
		w, h int
	}{
		{"light_normal", false, 780, 900},
		{"dark_normal", true, 780, 900},
		{"dark_narrow", true, 480, 1100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, host := sampleLSPVisualState()
			p := theme.Compute(tc.dark, theme.AccentBlue, 0.5)
			p.Reduced = true

			tester := ui.NewTester(func() {
				c := ui.Current()
				c.Root().Style(s.Background(p.SettingsBg))
				theme.With(p, func() {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(20, 16, 24, 16)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(720)).Children(func() {
							BuildLSPPage(st, host)
						})
					})
				})
			}, float32(tc.w), float32(tc.h))
			defer tester.Close()
			tester.SetDark(tc.dark)
			tester.Frame()
			tester.Frame()

			for _, info := range tester.AccessAll() {
				if info.Bounds.W <= 0 || info.Bounds.H <= 0 {
					continue
				}
				if info.Bounds.X < -1 || info.Bounds.X+info.Bounds.W > float32(tc.w)+1 {
					t.Fatalf("%s 控件 %q 越出水平边界：bounds=%#v width=%d", tc.name, info.Name, info.Bounds, tc.w)
				}
			}

			if _, ok := tester.AccessByRole(ui.RoleButton, locales.SidxWorkspaceLabel()); !ok {
				t.Fatalf("%s 未找到工作区选择下拉按钮", tc.name)
			}
			assertNoReactiveIssues(t, tester)
		})
	}
}

func TestLSPVisualSnapshots(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("PLUME_LSP_SNAPSHOT_DIR"))
	if outDir == "" {
		t.Skip("仅在设置 PLUME_LSP_SNAPSHOT_DIR 时输出语言服务设置页快照")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("创建快照目录失败：%v", err)
	}

	renderScene := func(name string, dark bool, w, h int) {
		t.Helper()
		st, host := sampleLSPVisualState()
		p := theme.Compute(dark, theme.AccentBlue, 0.5)
		p.Reduced = true
		tester := ui.NewTester(func() {
			c := ui.Current()
			c.Root().Style(s.Background(p.SettingsBg))
			theme.With(p, func() {
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(24, 28, 32, 28)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(720)).Children(func() {
						BuildLSPPage(st, host)
					})
				})
			})
		}, float32(w), float32(h))
		defer tester.Close()
		tester.SetDark(dark)
		tester.Frame()
		tester.Frame()

		if err := saveTestPNG(filepath.Join(outDir, name+".png"), tester.Image()); err != nil {
			t.Fatalf("写出 %s.png 失败：%v", name, err)
		}
	}

	renderScene("01_light", false, 780, 900)
	renderScene("02_dark", true, 780, 900)
	renderScene("03_dark_narrow", true, 480, 1080)
}
