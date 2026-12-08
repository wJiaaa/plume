// panel_terminal.go 负责内嵌 PTY 终端的启动、重启、命令执行、工作区同步与视图渲染。
package terminal

import (
	"fmt"
	"os"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) restartTerminalTab(tab *state.PanelTab) {
	a.stopTerminal(tab)
	a.startTerminal(tab)
	a.Signals.Notify(kit.DomainPanel)
	if tab.Term != nil && tab.Handle.Valid() {
		tab.Handle.Focus()
	}
}

// CleanShellCommand 去掉代码块里常见的交互提示符（如 `$ `）和纯注释行，整理为可直接在终端执行的命令。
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
func (a *view) runCommandInTerminal(raw string) {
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
			a.Signals.Notify(kit.DomainPanel)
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
	if tab == nil && a.host.NewTerminalTab != nil {
		tab = a.host.NewTerminalTab()
	}
	if tab == nil || tab.Term == nil {
		a.PushToast(ui.Toast{Title: locales.PanelTerminalNotReadyToast(), Type: "error"})
		a.Signals.Notify(kit.DomainPanel)
		return
	}
	tab.Term.Paste(cmd)
	tab.Term.Send([]byte("\r"))
	a.Signals.Notify(kit.DomainPanel)
	if tab.Handle.Valid() {
		tab.Handle.Focus()
	}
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

	var update func(func())
	if a.RT != nil {
		update = a.RT.DispatchFn()
	}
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
				a.Signals.Notify(kit.DomainPanel)
				if a.host.NotifyPopoutWindows != nil {
					a.host.NotifyPopoutWindows()
				}
			})
		},
		OnSearch: func(st terminal.SearchStatus) {
			if update == nil {
				return
			}
			update(func() {
				if tab.Gen != gen {
					return
				}
				tab.SearchStatus = st
				a.Signals.Notify(kit.DomainPanel)
				if a.host.NotifyPopoutWindows != nil {
					a.host.NotifyPopoutWindows()
				}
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
					a.Signals.Notify(kit.DomainPanel)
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
				a.Signals.Notify(kit.DomainPanel)
				if a.host.NotifyPopoutWindows != nil {
					a.host.NotifyPopoutWindows()
				}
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

type termPaneMode struct {
	gen     int
	initErr string
	hasTerm bool
}

func (a *view) buildTerminalPane(tab *state.PanelTab, p theme.Palette, frozenW func() float32) {
	if tab == nil {
		return
	}
	m := locales.In(ui.Current().Locale())
	panelRev := a.Signals.Signal(kit.DomainPanel)
	layoutRev := a.Signals.Signal(kit.DomainLayout)
	a.syncTerminalAppearance(tab, p)

	modeKey := func() termPaneMode {
		_ = panelRev.Get()
		return termPaneMode{
			gen:     tab.Gen,
			initErr: tab.InitErr,
			hasTerm: tab.Term != nil,
		}
	}

	ui.DynamicOn(modeKey, func(mode termPaneMode) {
		if mode.initErr != "" {
			kit.PanelPlaceholder(p, kit.PlaceholderSpec{
				Key:       fmt.Sprintf("panel-err-%d", tab.Id),
				Icon:      icons.SquareTerminal,
				Title:     m.PanelTerminalStartFailed(),
				Subtitle:  mode.initErr,
				PadBottom: 20,
				Actions: func() {
					kit.PanelActionButton(fmt.Sprintf("panel-retry-%d", tab.Id), m.CommonRetry(), p, func() {
						a.restartTerminalTab(tab)
					})
				},
			})
			return
		}
		if !mode.hasTerm || tab.Term == nil {
			return
		}
		a.syncTerminalAppearance(tab, p)

		ui.Column().Key(fmt.Sprintf("panel-pane-%d", tab.Id)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Show(func() bool {
				_ = panelRev.Get()
				return tab.SearchOpen && tab.Term != nil
			}, func() {
				a.buildTerminalSearchBar(tab, panelRev, p)
			})

			// 拖拽面板或侧栏分界线期间固定终端视口宽度并由外层裁切，避免每帧触发 SIGWINCH 清空提示符闪烁，松手后一次性重排。
			ui.Row().Key(fmt.Sprintf("panel-term-clip-%d", tab.Id)).Style(
				s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch), s.Overflow(s.Clip),
			).Children(func() {
				terminal.View(tab.Term).
					Key(fmt.Sprintf("panel-term-%d-%d", tab.Id, tab.Gen)).
					Style(
						s.Height(s.Fill),
						s.Dynamic(func() s.Attr {
							_ = layoutRev.Get()
							_ = panelRev.Get()
							dragging := a.Panels.PanelResizer.IsDragging() || a.SidebarResizer.IsDragging()
							w := frozenW()
							if w <= 0 && dragging {
								w = a.Panels.PanelLastBodyW
							}
							if w > 0 {
								return s.Of(s.Width(w), s.NoShrink(true))
							}
							return s.Of(s.Grow(1), s.MinWidth(0))
						}),
					).
					Ref(&tab.Handle)
			})

			ui.Show(func() bool {
				_ = panelRev.Get()
				return tab.Exited
			}, func() {
				ui.Row().Key(fmt.Sprintf("panel-exited-%d", tab.Id)).Style(
					s.NoShrink(true), s.Width(s.Fill), s.Align(s.Center),
					s.Padding(8, 12), s.Gap(10),
					s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft),
				).Children(func() {
					ui.Text(func() string {
						_ = panelRev.Get()
						return m.PanelTerminalExited(tab.ExitCode)
					}).Style(s.FontSize(12.5), s.TextColor(p.InkFaint), s.Grow(1), s.MinWidth(0))
					kit.PanelActionButton(fmt.Sprintf("panel-restart-%d", tab.Id), m.PanelTerminalNew(), p, func() {
						a.restartTerminalTab(tab)
					})
				})
			})
		})
	})
}
