// panel_terminal.go 负责内嵌 PTY 终端的启动、重启、命令执行、工作区同步与视图渲染。
package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/platform"
)

func (a *app) restartTerminalTab(c *ui.Context, tab *panelTab) {
	a.stopTerminal(tab)
	a.startTerminal(tab)
	if tab.term != nil {
		tab.handle.Focus(c)
	}
	c.Invalidate()
}

// cleanShellCommand 去掉代码块里常见的交互提示符（如 `$ `）和纯注释行，整理为可直接在终端执行的命令。
func cleanShellCommand(raw string) string {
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
func (a *app) runCommandInTerminal(c *ui.Context, raw string) {
	cmd := cleanShellCommand(raw)
	if cmd == "" {
		return
	}
	a.closePanelAddMenu()
	a.panelOpen = true
	var tab *panelTab
	if cur := a.activePanelTab(); cur != nil && cur.kind == panelTerminal && !cur.exited && cur.term != nil {
		tab = cur
	} else {
		for _, t := range a.panelTabs {
			if t.kind == panelTerminal && !t.exited && t.term != nil {
				tab = t
				a.dropActiveStartTab()
				a.activePanelTabID = t.id
				break
			}
		}
	}
	if tab == nil {
		tab = a.newTerminalTab()
	}
	if tab == nil || tab.term == nil {
		a.pushToast(ui.Toast{Title: locales.PanelTerminalNotReadyToast(), Type: "error"})
		return
	}
	tab.term.Paste(cmd)
	tab.term.Send([]byte("\r"))
	tab.handle.Focus(c)
	c.Invalidate()
}

func (a *app) startTerminal(tab *panelTab) {
	tab.gen++
	gen := tab.gen
	tab.title = ""
	tab.exited = false
	tab.exitCode = 0
	tab.initErr = ""
	tab.termDarkMixSet = false

	update := a.update
	factory := a.newTerminal
	if factory == nil {
		factory = terminal.New
	}
	dir := tab.dir
	if dir == "" {
		dir = a.currentSessionCWD()
		tab.dir = dir
	}
	initTheme := plumeTerminalLightTheme
	if a.prefs.Theme == string(mygo.ThemeDark) {
		initTheme = plumeTerminalDarkTheme
	}
	initFontFamily := a.resolvedCodeFont()
	initFontSize := a.prefs.codeFontSizeValue()
	term, err := factory(terminal.Options{
		Dir:              dir,
		Env:              platform.FreshTerminalEnv(),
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
				if tab.gen != gen {
					return
				}
				tab.title = title
				a.notifyPopoutWindows()
			})
		},
		OnSearch: func(s terminal.SearchStatus) {
			if update == nil {
				return
			}
			update(func() {
				if tab.gen != gen {
					return
				}
				tab.searchStatus = s
				a.notifyPopoutWindows()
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
				return
			}
			update(func() {
				if tab.gen != gen {
					return
				}
				tab.exited = true
				tab.exitCode = code
				a.notifyPopoutWindows()
			})
		},
	})
	if err != nil {
		tab.initErr = err.Error()
		return
	}
	tab.term = term
	tab.termFontFamily = initFontFamily
	tab.termFontSize = initFontSize
}

func (a *app) stopTerminal(tab *panelTab) {
	tab.gen++
	if tab.term != nil {
		_ = tab.term.Close()
		tab.term = nil
	}
}

func (a *app) closeAllTerminals() {
	for _, tab := range a.panelTabs {
		a.cleanupPanelTab(tab)
	}
}

// syncOpenPanelsWorkspace 在项目或工作目录变化、或工具修改工作区后刷新已打开的文件树与 Git 标签。
func (a *app) syncOpenPanelsWorkspace(force bool) {
	cwd := a.currentSessionCWD()
	var extra []string
	if proj := a.currentProject(); proj != nil {
		extra = proj.ExtraFolders()
	}
	syncTab := func(tab *panelTab) {
		if tab == nil {
			return
		}
		switch tab.kind {
		case panelFiles:
			if tab.files != nil && cwd != "" {
				a.rebindFilesPanel(tab.files, cwd, extra, force)
			}
		case panelGit:
			if tab.git != nil && cwd != "" {
				if force || tab.git.cwd != cwd {
					tab.git.cwd = cwd
					a.refreshGitPanel(tab.git)
				}
			}
		}
	}
	for _, tab := range a.panelTabs {
		syncTab(tab)
	}
	for _, pw := range a.panelWindows {
		if pw != nil && pw.ownerSessionID == a.currentID {
			syncTab(pw.tab)
		}
	}
}

func (a *app) buildTerminalPane(c *ui.Context, tab *panelTab, p palette, frozenW float32) {
	m := locales.In(c.Locale())
	if tab.initErr != "" {
		panelPlaceholder(c, p, placeholderSpec{
			key:       fmt.Sprintf("panel-err-%d", tab.id),
			icon:      iconSquareTerminal,
			title:     m.PanelTerminalStartFailed(),
			subtitle:  tab.initErr,
			padBottom: 20,
			actions: func() {
				a.panelActionButton(c, fmt.Sprintf("panel-retry-%d", tab.id), m.CommonRetry(), p, func() { a.restartTerminalTab(c, tab) })
			},
		})
		return
	}
	if tab.term == nil {
		return
	}
	// 终端配色必须调用 SetTheme(th, th)（UseTheme 仅对无 View 服务端终端生效），
	// 并按 (darkMix, shell, ink) 缓存同步：兼顾明暗过渡、自定义基底色与换肤工坊皮肤。
	targetMix := quantizedDarkMix(p.darkMix)
	if !tab.termDarkMixSet || tab.termDarkMix != targetMix || tab.termThemeBg != p.shell || tab.termThemeFg != p.ink {
		tab.termDarkMix = targetMix
		tab.termThemeBg = p.shell
		tab.termThemeFg = p.ink
		tab.termDarkMixSet = true
		th := mixTerminalThemeFor(p.shell, p.ink, targetMix)
		tab.term.SetTheme(th, th)
	}
	wantFontFamily := a.resolvedCodeFont()
	wantFontSize := a.prefs.codeFontSizeValue()
	if tab.termFontFamily != wantFontFamily || tab.termFontSize != wantFontSize {
		tab.termFontFamily = wantFontFamily
		tab.termFontSize = wantFontSize
		tab.term.SetFont(terminal.Font{Family: wantFontFamily, Size: wantFontSize, LineHeight: 1.2})
	}
	ui.Column(c.Key(fmt.Sprintf("panel-pane-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		a.buildTerminalSearchBar(c, tab, p)
		// 拖拽面板或侧栏分界线期间固定终端视口宽度并由外层裁切，避免每帧触发 SIGWINCH 清空提示符闪烁，松手后一次性重排。
		ui.Row(c.Key(fmt.Sprintf("panel-term-clip-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch).Clip().Children(func() {
			termView := terminal.View(c.Key(fmt.Sprintf("panel-term-%d-%d", tab.id, tab.gen)), tab.term).
				FillHeight().Bind(&tab.handle)
			if frozenW > 0 {
				termView.Width(frozenW).Shrink(0)
			} else {
				termView.Grow(1).MinWidth(0)
			}
		})
		if tab.exited {
			ui.Row(c.Key(fmt.Sprintf("panel-exited-%d", tab.id))).Shrink(0).FillWidth().AlignItems(ui.Center).
				Padding(8, 12).Gap(10).BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft).Children(func() {
				ui.Text(c, m.PanelTerminalExited(tab.exitCode)).FontSize(12.5).TextColor(p.inkFaint).Grow(1).MinWidth(0)
				a.panelActionButton(c, fmt.Sprintf("panel-restart-%d", tab.id), m.PanelTerminalNew(), p, func() { a.restartTerminalTab(c, tab) })
			})
		}
	})
}
