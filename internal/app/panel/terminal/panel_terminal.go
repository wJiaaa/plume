// panel_terminal.go 负责内嵌 PTY 终端的启动、重启、命令执行、工作区同步与视图渲染。
package terminal

import (
	"fmt"
	"os"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) restartTerminalTab(c *ui.Context, tab *state.PanelTab) {
	a.stopTerminal(tab)
	a.startTerminal(tab)
	if tab.Term != nil {
		tab.Handle.Focus(c)
	}
	c.Invalidate()
}

// cleanShellCommand 去掉代码块里常见的交互提示符（如 `$ `）和纯注释行，整理为可直接在终端执行的命令。
func CleanShellCommand(raw string) string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "$ ") {
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "$ "))
		}
		if trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	return strings.Join(cleaned, "\n")
}

// runCommandInTerminal 打开或复用当前终端标签并执行一段 shell 命令（借助 mygo terminal.Paste 自动处理括号粘贴）。
func (a *view) runCommandInTerminal(c *ui.Context, raw string) {
	cmd := CleanShellCommand(raw)
	if cmd == "" {
		return
	}
	a.ClosePanelAddMenu()
	if a.RT != nil && a.RT.Plugins != nil {
		handled, err := a.RT.Plugins.RunInTerminal(stateplugins.TerminalRunReq{
			SessionID: a.CurrentID,
			CWD:       a.CurrentSessionCWD(),
			Command:   cmd,
		})
		if handled {
			if err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
			if c != nil {
				c.Invalidate()
			}
			return
		}
	}
	a.Panels.PanelOpen = true
	var tab *state.PanelTab
	if cur := a.ActivePanelTab(); cur != nil && cur.Kind == state.PanelTerminal && !cur.Exited && cur.Term != nil {
		tab = cur
	} else {
		for _, t := range a.Panels.PanelTabs {
			if t.Kind == state.PanelTerminal && !t.Exited && t.Term != nil {
				tab = t
				a.DropActiveStartTab()
				a.Panels.ActivePanelTabID = t.Id
				break
			}
		}
	}
	if tab == nil {
		tab = a.host.NewTerminalTab()
	}
	if tab == nil || tab.Term == nil {
		a.PushToast(ui.Toast{Title: locales.PanelTerminalNotReadyToast(), Type: "error"})
		return
	}
	tab.Term.Paste(cmd)
	tab.Term.Send([]byte("\r"))
	tab.Handle.Focus(c)
	c.Invalidate()
}

func (a *view) startTerminal(tab *state.PanelTab) {
	a.startTerminalWithEnv(tab, nil)
}

func (a *view) startTerminalWithEnv(tab *state.PanelTab, extraEnv map[string]string) {
	a.startTerminalWithEnvAndExit(tab, extraEnv, nil)
}

func (a *view) startTerminalWithEnvAndExit(tab *state.PanelTab, extraEnv map[string]string, onExit func(code int)) {
	tab.Gen++
	gen := tab.Gen
	tab.Title = ""
	tab.Exited = false
	tab.ExitCode = 0
	tab.InitErr = ""
	tab.TermDarkMixSet = false

	update := a.RT.DispatchFn()
	factory := a.Panels.NewTerminal
	if factory == nil {
		factory = terminal.New
	}
	dir := tab.Dir
	if dir == "" {
		dir = a.CurrentSessionCWD()
		if dir == "" {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				dir = home
			}
		}
		tab.Dir = dir
	}
	initTheme := plumeTerminalLightTheme
	if a.Prefs.Theme == string(mygo.ThemeDark) {
		initTheme = plumeTerminalDarkTheme
	}
	initFontFamily := a.ResolvedCodeFont()
	initFontSize := a.Prefs.CodeFontSizeValue()
	env := mergeTerminalEnv(platform.FreshTerminalEnv(), extraEnv)
	term, err := factory(terminal.Options{
		Dir:              dir,
		Env:              env,
		Font:             terminal.Font{Family: initFontFamily, Size: initFontSize, LineHeight: 1.2},
		Theme:            initTheme,
		DarkTheme:        plumeTerminalDarkTheme,
		Padding:          terminal.Padding{X: 10, Y: 8},
		PaddingColor:     terminal.PaddingExtend,
		ShellIntegration: true,
		NoExitMessage:    true,
		OnTitle: func(title string) {
			if update == nil {
				return
			}
			update(func() {
				if tab.Gen != gen {
					return
				}
				tab.Title = title
				a.host.NotifyPopoutWindows()
			})
		},
		OnSearch: func(s terminal.SearchStatus) {
			if update == nil {
				return
			}
			update(func() {
				if tab.Gen != gen {
					return
				}
				tab.SearchStatus = s
				a.host.NotifyPopoutWindows()
			})
		},
		OpenLink: func(link string) bool {
			return a.handleTerminalOpenLink(tab, link)
		},
		OnKey: func(mods ui.Modifiers, key ui.Key) bool {
			return a.handleTerminalOnKey(tab, mods, key)
		},
		OnExit: func(code int) {
			if update == nil {
				if tab.Gen == gen {
					tab.Exited = true
					tab.ExitCode = code
					if onExit != nil {
						onExit(code)
					}
				}
				return
			}
			update(func() {
				if tab.Gen != gen {
					return
				}
				tab.Exited = true
				tab.ExitCode = code
				a.host.NotifyPopoutWindows()
				if onExit != nil {
					onExit(code)
				}
			})
		},
	})
	if err != nil {
		tab.InitErr = err.Error()
		return
	}
	tab.Term = term
	tab.TermFontFamily = initFontFamily
	tab.TermFontSize = initFontSize
}

func (a *view) stopTerminal(tab *state.PanelTab) {
	tab.Gen++
	if tab.Term != nil {
		_ = tab.Term.Close()
		tab.Term = nil
	}
}

// plumeTerminalTheme 返回对齐 Plume 浅/深色板的终端主题，底色直接取 shell 与对话卡片一致，
// 16 色 ANSI 槽沿用旧 Plume look.ts，不随强调色偏移。
func plumeTerminalTheme(dark bool) *terminal.Theme {
	if dark {
		bg := ui.Hex("#191919")
		fg := ui.Hex("#eeeeee")
		return &terminal.Theme{
			Background: bg,
			Foreground: fg,
			Cursor:     fg,
			CursorText: bg,
			Selection:  ui.RGBA(255, 255, 255, 0.16),
			Palette: [16]ui.Color{
				ui.Hex("#3b3b3b"), ui.Hex("#f07171"), ui.Hex("#7fc98a"), ui.Hex("#e3c07b"),
				ui.Hex("#79b8ff"), ui.Hex("#c39ac9"), ui.Hex("#6fd2c8"), ui.Hex("#d6d6d6"),
				ui.Hex("#6b6b6b"), ui.Hex("#ff8f8f"), ui.Hex("#98e3a3"), ui.Hex("#f2d69a"),
				ui.Hex("#9ecbff"), ui.Hex("#d6b3db"), ui.Hex("#8fe4db"), ui.Hex("#ffffff"),
			},
		}
	}
	bg := ui.Hex("#ffffff")
	fg := ui.Hex("#262626")
	return &terminal.Theme{
		Background: bg,
		Foreground: fg,
		Cursor:     fg,
		CursorText: bg,
		Selection:  ui.RGBA(0, 0, 0, 0.12),
		Palette: [16]ui.Color{
			ui.Hex("#2c2c2c"), ui.Hex("#c8402f"), ui.Hex("#33803f"), ui.Hex("#9a6a00"),
			ui.Hex("#2b62c6"), ui.Hex("#8a45a5"), ui.Hex("#0f7d78"), ui.Hex("#5f5f5f"),
			ui.Hex("#8a8a8a"), ui.Hex("#d94f3d"), ui.Hex("#3d9950"), ui.Hex("#b07d0d"),
			ui.Hex("#3a76dd"), ui.Hex("#9d59b8"), ui.Hex("#12938d"), ui.Hex("#2c2c2c"),
		},
	}
}

var (
	plumeTerminalLightTheme = plumeTerminalTheme(false)
	plumeTerminalDarkTheme  = plumeTerminalTheme(true)
)

// mixTerminalTheme 按连续 darkMix∈[0,1] 对终端背景、前景、光标与 16 色 ANSI 槽做 Oklab 平滑插值，
// 避免主题明暗过渡期间终端区域提前硬切为深黑/纯白。
func MixTerminalTheme(darkMix float32) *terminal.Theme {
	if darkMix <= 0.002 {
		return plumeTerminalLightTheme
	}
	if darkMix >= 0.998 {
		return plumeTerminalDarkTheme
	}
	l, d := plumeTerminalLightTheme, plumeTerminalDarkTheme
	out := &terminal.Theme{
		Background: l.Background.MixOklab(d.Background, darkMix),
		Foreground: l.Foreground.MixOklab(d.Foreground, darkMix),
		Cursor:     l.Cursor.MixOklab(d.Cursor, darkMix),
		CursorText: l.CursorText.MixOklab(d.CursorText, darkMix),
		Selection:  l.Selection.MixOklab(d.Selection, darkMix),
	}
	for i := range out.Palette {
		out.Palette[i] = l.Palette[i].MixOklab(d.Palette[i], darkMix)
	}
	return out
}

// mixTerminalThemeFor 按 darkMix 插值 16 色 ANSI 槽，并将背景/前景同步为当前主界面 shell/ink（兼容自定义 4 色与皮肤）。
func mixTerminalThemeFor(bg, fg ui.Color, darkMix float32) *terminal.Theme {
	base := MixTerminalTheme(darkMix)
	out := *base
	if bg.A > 0 {
		out.Background = bg
		out.CursorText = bg
	}
	if fg.A > 0 {
		out.Foreground = fg
		out.Cursor = fg
		out.Selection = fg.Alpha(kit.LerpFloat32(0.12, 0.16, darkMix))
	}
	return &out
}

func (a *view) buildTerminalPane(c *ui.Context, tab *state.PanelTab, p theme.Palette, frozenW float32) {
	m := locales.In(c.Locale())
	if tab.InitErr != "" {
		kit.PanelPlaceholder(c, p, kit.PlaceholderSpec{
			Key:       fmt.Sprintf("panel-err-%d", tab.Id),
			Icon:      icons.SquareTerminal,
			Title:     m.PanelTerminalStartFailed(),
			Subtitle:  tab.InitErr,
			PadBottom: 20,
			Actions: func() {
				kit.PanelActionButton(c, fmt.Sprintf("panel-retry-%d", tab.Id), m.CommonRetry(), p, func() { a.restartTerminalTab(c, tab) })
			},
		})
		return
	}
	if tab.Term == nil {
		return
	}
	// 终端配色必须调用 SetTheme(th, th)（UseTheme 仅对无 View 服务端终端生效），
	// 并按 (darkMix, shell, ink) 缓存同步：兼顾明暗过渡、自定义基底色与换肤工坊皮肤。
	targetMix := kit.QuantizedDarkMix(p.DarkMix)
	if !tab.TermDarkMixSet || tab.TermDarkMix != targetMix || tab.TermThemeBg != p.Shell || tab.TermThemeFg != p.Ink {
		tab.TermDarkMix = targetMix
		tab.TermThemeBg = p.Shell
		tab.TermThemeFg = p.Ink
		tab.TermDarkMixSet = true
		th := mixTerminalThemeFor(p.Shell, p.Ink, targetMix)
		tab.Term.SetTheme(th, th)
	}
	wantFontFamily := a.ResolvedCodeFont()
	wantFontSize := a.Prefs.CodeFontSizeValue()
	if tab.TermFontFamily != wantFontFamily || tab.TermFontSize != wantFontSize {
		tab.TermFontFamily = wantFontFamily
		tab.TermFontSize = wantFontSize
		tab.Term.SetFont(terminal.Font{Family: wantFontFamily, Size: wantFontSize, LineHeight: 1.2})
	}
	ui.Column(c.Key(fmt.Sprintf("panel-pane-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		a.buildTerminalSearchBar(c, tab, p)
		// 拖拽面板或侧栏分界线期间固定终端视口宽度并由外层裁切，避免每帧触发 SIGWINCH 清空提示符闪烁，松手后一次性重排。
		ui.Row(c.Key(fmt.Sprintf("panel-term-clip-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch).Clip().Children(func() {
			termView := terminal.View(c.Key(fmt.Sprintf("panel-term-%d-%d", tab.Id, tab.Gen)), tab.Term).
				FillHeight().Bind(&tab.Handle)
			if frozenW > 0 {
				termView.Width(frozenW).Shrink(0)
			} else {
				termView.Grow(1).MinWidth(0)
			}
		})
		if tab.Exited {
			ui.Row(c.Key(fmt.Sprintf("panel-exited-%d", tab.Id))).Shrink(0).FillWidth().AlignItems(ui.Center).
				Padding(8, 12).Gap(10).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Text(c, m.PanelTerminalExited(tab.ExitCode)).FontSize(12.5).TextColor(p.InkFaint).Grow(1).MinWidth(0)
				kit.PanelActionButton(c, fmt.Sprintf("panel-restart-%d", tab.Id), m.PanelTerminalNew(), p, func() { a.restartTerminalTab(c, tab) })
			})
		}
	})
}
