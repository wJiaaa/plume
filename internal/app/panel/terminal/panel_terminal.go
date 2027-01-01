// panel_terminal.go 负责内嵌 PTY 终端的启动、重启、命令执行、工作区 OSC 7 同步及视图渲染。
package terminal

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) focusElementDeferred(st *TabState, ref *ui.Element) {
	if ref == nil {
		return
	}
	focus := func() {
		if ref.Valid() {
			ref.Focus()
		}
	}
	var uiCtx *ui.Context
	if st != nil && st.uiCtx != nil {
		uiCtx = st.uiCtx
	} else if a.app != nil {
		if mw := a.app.MainWindow(); mw != nil {
			uiCtx = mw.UICtx
		}
	}
	if uiCtx != nil {
		uiCtx.Post(focus)
		return
	}
	if a.app.RT != nil && a.app.RT.HasDispatch() {
		a.app.RT.Dispatch(focus)
		return
	}
	focus()
}

func (a *view) restartTerminalTab(st *TabState) {
	if st == nil {
		return
	}
	a.stopTerminal(st)
	a.startTerminal(st)
	a.notifyTerminalMetaAndFrame()
	if st.Term != nil {
		a.focusElementDeferred(st, &st.Handle)
	}
}

// runCommandInTerminal 打开或复用当前会话主窗空闲终端标签并执行一段 shell 命令（借助 mygo terminal.Paste 自动处理括号粘贴）。
func (a *view) runCommandInTerminal(raw string) {
	cmd := CleanShellCommand(raw)
	if cmd == "" {
		return
	}
	a.closePanelAddMenu()
	sid := a.app.PanelSessionID()
	cwd := ui.Untrack(a.app.PanelSessionCWD)
	fallback := func() {
		st := a.findReusableLiveTab(sid)
		if st != nil {
			if a.host.RevealTab != nil {
				a.host.RevealTab(sid, st.ID)
			}
		} else if a.host.OpenTerminalTab != nil {
			if ref, ok := a.host.OpenTerminalTab(sid, true, func(ref statewf.PanelTabRef) error {
				a.startTab(ref, cwd)
				return nil
			}); ok && ref.Valid() {
				st = a.host.tab(ref.ID)
			}
		}
		if st == nil || st.Term == nil {
			a.app.PushToast(ui.Toast{Title: locales.PanelTerminalNotReadyToast(), Type: "error"})
			a.notifyPanel()
			return
		}
		st.Term.Paste(cmd)
		st.Term.Send([]byte("\r"))
		a.notifyPanel()
		a.focusElementDeferred(st, &st.Handle)
	}
	if a.host.RunInTerminal != nil {
		if a.host.RunInTerminal(
			stateplugins.TerminalRunReq{
				SessionID: sid,
				CWD:       cwd,
				Command:   cmd,
			},
			fallback,
			func(err error) {
				a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				a.notifyPanel()
			},
		) {
			a.notifyPanel()
			return
		}
	}
	fallback()
}

func (a *view) startTerminal(st *TabState) {
	a.startTerminalWithEnvAndExit(st, nil, nil)
}

func (a *view) startTerminalWithEnvAndExit(st *TabState, extraEnv map[string]string, onExit func(code int)) {
	if st == nil {
		return
	}
	st.Gen++
	gen := st.Gen
	st.Title = ""
	st.ShellStatus = terminal.ShellStatus{}
	st.Exited = false
	st.ExitCode = 0
	st.InitErr = ""
	st.TermDarkMixSet = false
	st.TermCopyOnSelectSet = false

	var update func(func())
	if a.app.RT != nil {
		update = a.app.RT.DispatchFn()
	}
	factory := a.host.NewTerminal
	if factory == nil {
		factory = terminal.New
	}

	opts := a.buildTerminalStartOptions(st, gen, extraEnv, update, onExit)
	term, err := factory(opts)
	if err != nil {
		st.InitErr = err.Error()
		a.notifyTerminalMetaAndFrame()
		return
	}
	st.Term = term
	st.TermFontFamily = opts.Font.Family
	st.TermFontSize = opts.Font.Size
	st.TermCopyOnSelect = opts.CopyOnSelect
	st.TermCopyOnSelectSet = true
	a.notifyTerminalMetaAndFrame()
}

func (a *view) buildTerminalStartOptions(
	st *TabState,
	gen int,
	extraEnv map[string]string,
	update func(func()),
	onExit func(code int),
) terminal.Options {
	dir, cleanHome := a.resolveTerminalInitialDir(st)
	initTheme := plumeTerminalLightTheme
	if ui.Untrack(a.app.Prefs.Theme) == string(mygo.ThemeDark) {
		initTheme = plumeTerminalDarkTheme
	}
	env := mergeTerminalEnv(platform.FreshTerminalEnv(), extraEnv)
	resolved := resolveTerminalShell(ui.Untrack(a.app.Prefs.TerminalShell), runtime.GOOS, env)
	st.Dialect = resolved.Dialect

	stID := st.ID
	statusHookPtr := &a.host.shellStatusHook

	return terminal.Options{
		Command:          resolved.Command,
		Dir:              dir,
		Env:              env,
		Font:             terminal.Font{Family: ui.Untrack(a.app.ResolvedCodeFont), Size: ui.Untrack(a.app.Prefs.CodeFontSizeValue), LineHeight: 1.2},
		Theme:            initTheme,
		DarkTheme:        plumeTerminalDarkTheme,
		Cursor:           terminalCursorStyleFromPref(ui.Untrack(a.app.Prefs.ResolvedTerminalCursorStyle)),
		NoBlink:          !ui.Untrack(a.app.Prefs.TerminalCursorBlinkEnabled),
		OptionAsAlt:      ui.Untrack(a.app.Prefs.TerminalOptionAsAlt),
		CopyOnSelect:     terminalCopyOnSelectFromPref(ui.Untrack(a.app.Prefs.TerminalCopyOnSelect)),
		Padding:          terminal.Padding{X: 10, Y: 8},
		PaddingColor:     terminal.PaddingExtend,
		CopyVisibleOnly:  true,
		ShellIntegration: true,
		NoExitMessage:    true,
		OnTitle: func(title string) {
			if update == nil {
				return
			}
			update(func() { a.applyTerminalTitleOnUI(st, gen, title) })
		},
		OnDirChange: func(nextDir string) {
			if update == nil {
				return
			}
			update(func() { a.applyTerminalDirChangeOnUI(st, gen, nextDir, cleanHome) })
		},
		OnShellStatus: func(status terminal.ShellStatus) {
			// 先在读协程立即通知托管执行器，确保极速 Running->Idle 切换与哨兵唤醒绝不丢失。
			if fnPtr := statusHookPtr.Load(); fnPtr != nil && *fnPtr != nil {
				(*fnPtr)(stID, status)
			}
			if update == nil {
				return
			}
			update(func() { a.applyTerminalShellStatusOnUI(st, gen, status) })
		},
		OnSearch: func(status terminal.SearchStatus) {
			if update == nil {
				return
			}
			update(func() { a.applyTerminalSearchStatusOnUI(st, gen, status) })
		},
		// OpenLink / LinkAt 始终注册并在回调执行期动态判定家目录守卫，
		// 解决草稿转正（AdoptDraft）或 openInDir / OSC 7 切目录后已有终端链接永久失效问题。
		OpenLink: func(link string) bool {
			return a.handleTerminalOpenLinkState(st, link)
		},
		LinkAt: func(screen terminal.LinkScreen, col, row int) (terminal.Link, bool) {
			if !a.allowTerminalFileLinks(st) {
				return terminal.Link{}, false
			}
			return detectTerminalLinkAt(screen, col, row)
		},
		OnKey: func(mods ui.Modifiers, key ui.Key) bool {
			return a.handleTerminalOnKey(st, mods, key)
		},
		OnExit: func(code int) {
			// 无主线程调度器时绝不从读协程无锁写 TabState 或触发 UI 信号。
			if update == nil {
				return
			}
			update(func() { a.applyTerminalExitOnUI(st, gen, code, onExit) })
		},
	}
}

func (a *view) applyTerminalTitleOnUI(st *TabState, gen int, title string) {
	if st.Gen != gen || st.Title == title {
		return
	}
	st.Title = title
	a.notifyTerminalMetaAndFrame()
	a.notifyPopoutWindows()
}

func (a *view) applyTerminalDirChangeOnUI(st *TabState, gen int, nextDir, cleanHome string) {
	if st.Gen != gen {
		return
	}
	trimmed := strings.TrimSpace(nextDir)
	if trimmed == "" {
		return
	}
	clean := filepath.Clean(trimmed)
	if st.Dir == clean {
		return
	}
	st.Dir = clean
	// 保护无会话默认家目录回退态：仅当已归属会话或切离家目录时才解除 DirIsFallbackHome。
	if a.ownerSessionForTab(st) != "" || cleanHome == "" || clean != cleanHome {
		st.DirIsFallbackHome = false
	}
	a.notifyPersist(st.ID)
	a.notifyTerminalMetaAndFrame()
	a.notifyPopoutWindows()
}

func (a *view) applyTerminalShellStatusOnUI(st *TabState, gen int, status terminal.ShellStatus) {
	if st.Gen != gen {
		return
	}
	// 因为 OnShellStatus 在终端读协程无锁触发且回调可能重叠到达，
	// 回到主线程后优先读取 st.Term.ShellStatus() 最新权威状态，避免陈旧快照覆盖。
	latest := status
	if st.Term != nil {
		latest = st.Term.ShellStatus()
	}
	if st.ShellStatus == latest {
		return
	}
	st.ShellStatus = latest
	a.notifyTerminalMetaAndFrame()
	a.notifyPopoutWindows()
}

func (a *view) applyTerminalSearchStatusOnUI(st *TabState, gen int, status terminal.SearchStatus) {
	if st.Gen != gen {
		return
	}
	st.SearchStatus = status
	a.notifyPanel()
	a.notifyPopoutWindows()
}

func (a *view) applyTerminalExitOnUI(st *TabState, gen, code int, onExit func(code int)) {
	if st.Gen != gen {
		return
	}
	st.Exited = true
	st.ExitCode = code
	a.notifyTerminalMetaAndFrame()
	a.notifyPopoutWindows()
	if onExit != nil {
		onExit(code)
	}
}

func (a *view) resolveTerminalInitialDir(st *TabState) (dir string, cleanHome string) {
	dir = st.Dir
	ownerSID := a.ownerSessionForTab(st)
	homeDir, _ := os.UserHomeDir()
	if homeDir != "" {
		cleanHome = filepath.Clean(homeDir)
	}
	if dir == "" {
		if ownerSID != "" {
			dir = ui.Untrack(func() string { return a.app.SessionCWD(ownerSID) })
		} else {
			dir = ui.Untrack(a.app.PanelSessionCWD)
		}
		if dir == "" && homeDir != "" {
			dir = homeDir
			st.DirIsFallbackHome = true
		}
		st.Dir = dir
	} else if ownerSID == "" && cleanHome != "" && filepath.Clean(dir) == cleanHome {
		st.DirIsFallbackHome = true
	}
	return dir, cleanHome
}

func (a *view) stopTerminal(st *TabState) {
	if st == nil {
		return
	}
	cancelLinkSearch(st)
	st.Gen++
	st.ShellStatus = terminal.ShellStatus{}
	if st.Term != nil {
		// 主动停止终端时忽略已关闭 PTY 句柄的重复关闭错误。
		_ = st.Term.Close()
		st.Term = nil
		a.notifyTerminalMetaAndFrame()
	}
	// 无条件回收托管执行器中仍指向该 tabID 的死句柄映射（即使 st.Term 已提前置 nil），cleanupManagedByPanelID 幂等。
	a.host.notifyDisposed(st.ID)
}

type termPaneMode struct {
	gen     int
	initErr string
	hasTerm bool
}

type termAppearKey struct {
	fontFamily   string
	fontSize     float32
	copyOnSelect bool
	darkMix      float32
	animating    bool
	shell        s.Color
	ink          s.Color
}

func (a *view) buildTerminalPane(ref statewf.PanelTabRef, frozenW func() float32) {
	st := a.host.tab(ref.ID)
	if st == nil {
		return
	}
	uiCtx := ui.Current()
	st.uiCtx = uiCtx
	ui.OnCleanup(func() {
		if st.uiCtx == uiCtx {
			st.uiCtx = nil
		}
	})
	pal := theme.Reader()
	panelRev := a.app.PanelSignals().TerminalRev
	a.syncTerminalAppearance(st, pal)

	appearFirst := true
	ui.Watch(func() termAppearKey {
		cur := pal.Peek()
		if theme.IsBound() {
			cur = pal.Get()
		}
		key := termAppearKey{
			fontFamily:   a.app.ResolvedCodeFont(),
			fontSize:     a.app.Prefs.CodeFontSizeValue(),
			copyOnSelect: a.app.Prefs.TerminalCopyOnSelect(),
			darkMix:      theme.QuantizedDarkMix(cur.DarkMix),
			animating:    cur.Animating,
		}
		// 主题过渡动画期间仅按量化 DarkMix 步进比较，避免每帧触发终端 SetTheme 重绘；动画结束后恢复精确比对。
		if !cur.Animating {
			key.shell = cur.Shell
			key.ink = cur.Ink
		}
		return key
	}, func(_, _ termAppearKey) {
		if appearFirst {
			appearFirst = false
			return
		}
		a.syncTerminalAppearance(st, pal)
	})

	modeKey := func() termPaneMode {
		_ = panelRev.Get()
		return termPaneMode{
			gen:     st.Gen,
			initErr: st.InitErr,
			hasTerm: st.Term != nil,
		}
	}

	ui.DynamicOn(modeKey, func(mode termPaneMode) {
		if mode.initErr != "" {
			feedback.EmptyState(feedback.EmptySpec{
				Key:       fmt.Sprintf("panel-err-%d", st.ID),
				Icon:      icons.SquareTerminal,
				Title:     locales.PanelTerminalStartFailed,
				Subtitle:  func() string { return mode.initErr },
				PadBottom: 20,
				Actions: func() {
					kit.PanelActionButton(fmt.Sprintf("panel-retry-%d", st.ID), locales.CommonRetry, func() {
						a.restartTerminalTab(st)
					})
				},
			})
			return
		}
		if !mode.hasTerm || st.Term == nil {
			return
		}
		a.syncTerminalAppearance(st, pal)

		ui.Column().Key(fmt.Sprintf("panel-pane-%d", st.ID)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).OnFileDrop(func(files []string) {
			if len(files) == 0 {
				return
			}
			PasteExternalDropPaths(a.host, st.ID, files)
		}).Children(func() {
			ui.Show(func() bool {
				_ = panelRev.Get()
				return st.SearchOpen && st.Term != nil
			}, func() {
				a.buildTerminalSearchBar(st, panelRev)
			})

			// 仅在主窗停靠态拖拽分界线期间冻结终端视口宽度防 SIGWINCH 闪烁，独立弹出副窗绝不误冻为主窗宽度。
			ui.Row().Key(fmt.Sprintf("panel-term-clip-%d", st.ID)).Style(
				s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch), s.Overflow(s.Clip),
			).Children(func() {
				terminal.View(st.Term).
					Key(fmt.Sprintf("panel-term-%d-%d", st.ID, st.Gen)).
					Style(
						s.Height(s.Fill),
						s.Dynamic(func() s.Attr {
							_ = a.app.WatchPanelGeomRev()
							_ = a.app.WatchSidebarWidthRev()
							_ = a.app.WatchStageNav()
							_ = panelRev.Get()
							if !isPopoutOwner(st.Owner) {
								dragging := (a.host.IsDraggingResizer != nil && a.host.IsDraggingResizer()) ||
									a.app.IsSidebarResizerDragging()
								w := frozenW()
								if w <= 0 && dragging && a.host.LastPanelBodyWidth != nil {
									w = a.host.LastPanelBodyWidth()
								}
								if w > 0 {
									return s.Of(s.Width(w), s.NoShrink(true))
								}
							}
							return s.Of(s.Grow(1), s.MinWidth(0))
						}),
					).
					Ref(&st.Handle)
			})

			ui.Show(func() bool {
				_ = panelRev.Get()
				return st.Exited
			}, func() {
				ui.Row().Key(fmt.Sprintf("panel-exited-%d", st.ID)).Style(
					s.NoShrink(true), s.Width(s.Fill), s.Align(s.Center),
					s.Padding(8, 12), s.Gap(10), s.BorderWidth(1, 0, 0, 0),
					s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
				).Children(func() {
					ui.Text(func() string {
						_ = panelRev.Get()
						return locales.PanelTerminalExited(st.ExitCode)
					}).Style(
						s.FontSize(12.5), s.Grow(1), s.MinWidth(0),
						s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
					)
					kit.PanelActionButton(fmt.Sprintf("panel-restart-%d", st.ID), locales.PanelTerminalNew, func() {
						a.restartTerminalTab(st)
					})
				})
			})
		})
	})
}
