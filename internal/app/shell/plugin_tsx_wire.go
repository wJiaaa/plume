// plugin_tsx_wire.go 集中装配外部 TSX 宿主所需的跨层窄回调（剪贴板、文件/目录选择器与拖放文件核验），
// 并在后台执行系统对话框 I/O 与非软链常规路径安全校验，避免污染 plugin_runtime_wire.go 或破坏单包行数上限。
package shell

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/infra/redact"
	"plume/internal/infra/storage/atomicfile"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/tokens/theme"
)

const (
	maxTSXPathsPerResult = 64
	maxTSXPathBytes      = 4096
)

func (a *app) bindTSXInteraction(extUI *pluginui.ExternalUIAdapter, addCleanup func(func())) {
	if a == nil || extUI == nil {
		return
	}
	extUI.BindTSXInteraction(pluginui.TSXInteractionHooks{
		CopyText: func(ctx context.Context, _ string, text string) error {
			if len(text) > pluginui.MaxTSXClipboardCopyBytes {
				return errors.New("clipboard text exceeds size limit")
			}
			if a.screenHost != nil {
				return a.screenHost.WriteClipboardText(ctx, text)
			}
			if a.RT != nil && a.RT.HasDispatch() {
				done := make(chan struct{})
				a.RT.Dispatch(func() {
					defer close(done)
					if a.Host.WriteClipboardText != nil {
						a.Host.WriteClipboardText(text)
						return
					}
					mygo.Clipboard.WriteText(text)
				})
				select {
				case <-done:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if a.Host.WriteClipboardText != nil {
				a.Host.WriteClipboardText(text)
				return nil
			}
			mygo.Clipboard.WriteText(text)
			return nil
		},
		PickPaths: func(owner, generation, surfaceID string, opts pluginui.TSXPathPickOptions, deliver func(pluginui.TSXPathPickResult)) {
			if deliver == nil {
				return
			}
			// 因为系统对话框回调挂载在主线程 *state.App 上，所以先在调用线程取函数指针再把弹窗 I/O 放进后台协程。
			var dlg func(mygo.OpenDialogOptions) ([]string, error)
			if opts.Directory {
				dlg = a.Host.OpenDirDialog
			} else {
				dlg = a.Host.OpenFileDialog
			}
			if dlg == nil {
				deliver(pluginui.TSXPathPickResult{Status: "error", Error: "system file dialog unavailable"})
				return
			}
			dlgOpts := mygo.OpenDialogOptions{
				Title:     strings.TrimSpace(opts.Title),
				Directory: opts.Directory,
				Multiple:  !opts.Directory && opts.Multiple,
			}
			if !opts.Directory && len(opts.Extensions) > 0 {
				name := strings.TrimSpace(opts.FilterName)
				if name == "" {
					name = "Files"
				}
				dlgOpts.Filters = []mygo.FileFilter{{Name: name, Extensions: opts.Extensions}}
			}
			runBG := func(fn func()) {
				if a.RT != nil {
					a.RT.Spawn(fn)
					return
				}
				go fn()
			}
			runBG(func() {
				paths, err := dlg(dlgOpts)
				if !extUI.IsAnyPluginSurfaceAlive(owner, generation, surfaceID) {
					return
				}
				if err != nil {
					deliver(pluginui.TSXPathPickResult{Status: "error", Error: err.Error()})
					return
				}
				if len(paths) == 0 {
					deliver(pluginui.TSXPathPickResult{Status: "canceled"})
					return
				}
				verified, vErr := validateTSXSelectedPaths(paths, opts.Directory)
				if vErr != nil {
					deliver(pluginui.TSXPathPickResult{Status: "error", Error: vErr.Error()})
					return
				}
				// 因为 TSX 插件通过系统目录选择器显式取得用户授权，所以同步写入 files.export 白名单以对齐 HostActionPickDirectory。
				if opts.Directory && a.screenHost != nil {
					for _, dir := range verified {
						if err := a.screenHost.AllowExportDir(owner, dir); err != nil {
							deliver(pluginui.TSXPathPickResult{Status: "error", Error: err.Error()})
							return
						}
					}
				}
				deliver(pluginui.TSXPathPickResult{Status: "ok", Paths: verified})
			})
		},
		AuthorizeDroppedFiles: func(owner, generation, surfaceID string, paths []string, deliver func(pluginui.TSXPathPickResult)) {
			if deliver == nil {
				return
			}
			if !extUI.IsAnyPluginSurfaceAlive(owner, generation, surfaceID) {
				return
			}
			verified, err := validateTSXSelectedPaths(paths, false)
			if err != nil {
				deliver(pluginui.TSXPathPickResult{Status: "error", Error: err.Error()})
				return
			}
			deliver(pluginui.TSXPathPickResult{Status: "ok", Paths: verified})
		},
		CloseSidebarDrawer: a.closeCompactSidebarDrawer,
	})
	if addCleanup != nil {
		addCleanup(func() {
			extUI.BindTSXInteraction(pluginui.TSXInteractionHooks{})
		})
	}
}

const pluginChatPanesFileName = "plugin-chat-panes.json"

var pluginChatPaneSeq atomic.Uint64

func (a *app) bindTSXChatPane(extUI *pluginui.ExternalUIAdapter, addCleanup func(func())) pluginui.TSXChatPaneHooks {
	if a == nil || extUI == nil {
		return pluginui.TSXChatPaneHooks{}
	}
	var panes sync.Map // "pluginID\x00surfaceID" -> *chattranscript.ChildPane
	var scopeMap sync.Map
	// 仅在 UI 主线程或无头初始化期载入既有插件聊天窗格会话映射；所有命中项仍会二次核验 Owner == pluginID。
	loadPluginChatPaneMap(a.DataDir, &scopeMap)

	paneKey := func(pluginID, surfaceID string) string {
		return strings.TrimSpace(pluginID) + "\x00" + strings.TrimSpace(surfaceID)
	}
	scopeKeyFor := func(pluginID, scopeKey string) string {
		return strings.TrimSpace(pluginID) + "\x00" + strings.TrimSpace(scopeKey)
	}
	paneIDFor := func(pluginID, scopeKey string) string {
		return "plugin-chat-" + strings.TrimSpace(pluginID) + "-" + strings.TrimSpace(scopeKey)
	}
	getOrCreateChild := func(pluginID, surfaceID string) *chattranscript.ChildPane {
		key := paneKey(pluginID, surfaceID)
		if existing, ok := panes.Load(key); ok {
			return existing.(*chattranscript.ChildPane)
		}
		cp := chattranscript.NewChildPane(&a.chat.transcript)
		actual, _ := panes.LoadOrStore(key, cp)
		return actual.(*chattranscript.ChildPane)
	}
	ensureSession := func(pluginID, scopeKey, title string) string {
		pid := strings.TrimSpace(pluginID)
		sk := strings.TrimSpace(scopeKey)
		if pid == "" || sk == "" {
			return ""
		}
		if mapped, ok := scopeMap.Load(scopeKeyFor(pid, sk)); ok {
			if sid, valid := mapped.(string); valid && sid != "" {
				if sum, found := a.FindSession(sid); found && !sum.Archived && !a.SessionList.PendingDeletes[sid] &&
					strings.EqualFold(strings.TrimSpace(sum.Owner), pid) {
					if v := a.Views[sid]; v != nil && v.Disposed {
						// 已释放视图不复用。
					} else if v != nil {
						return sid
					} else if a.sessions != nil && a.hasPersistentSessionStore() {
						a.sessions.ShowSession(sid)
						return sid
					} else if nv, _ := a.EnsureSessionView(sid); nv != nil {
						return sid
					}
				}
			}
		}
		if sk == "default" {
			for _, sum := range a.Sessions {
				if !strings.EqualFold(strings.TrimSpace(sum.Owner), pid) || sum.Archived || a.SessionList.PendingDeletes[sum.ID] {
					continue
				}
				if v := a.Views[sum.ID]; v != nil && v.Disposed {
					continue
				}
				scopeMap.Store(scopeKeyFor(pid, sk), sum.ID)
				savePluginChatPaneMap(a.DataDir, &scopeMap)
				if a.Views[sum.ID] == nil && a.sessions != nil && a.hasPersistentSessionStore() {
					a.sessions.ShowSession(sum.ID)
				} else if a.Views[sum.ID] == nil {
					_, _ = a.EnsureSessionView(sum.ID)
				}
				return sum.ID
			}
		}
		modelID := ""
		if m, ok := a.ActiveModel(); ok {
			modelID = m.Id
		}
		if title == "" {
			title = pid
		}
		var created session.Summary
		if a.hasPersistentSessionStore() {
			sum, err := a.RT.Data.Store.CreateWithOptions(a.RT.LifeCtx, session.CreateOptions{
				Owner: pid,
				Model: modelID,
				Title: title,
			})
			if err != nil {
				log.Printf("plume: create plugin chat session (%s/%s) failed: %v", pid, sk, err)
				a.PushToast(ui.Toast{Title: locales.AppHistoryUpdateFailedToast(err.Error()), Type: "error"})
				return ""
			}
			created = sum
		} else {
			now := time.Now().UnixMilli()
			created = session.Summary{
				ID:        fmt.Sprintf("plugin-chat-%d-%d", now, pluginChatPaneSeq.Add(1)),
				Owner:     pid,
				Model:     modelID,
				Title:     title,
				CreatedAt: now,
				UpdatedAt: now,
			}
		}
		view, createdView := a.EnsureSessionView(created.ID)
		if view == nil {
			return ""
		}
		if !a.InsertSessionSummary(created, len(a.Sessions)) {
			if _, exists := a.FindSession(created.ID); !exists {
				if createdView {
					a.DiscardNewSessionView(created.ID, view)
				}
				return ""
			}
		}
		scopeMap.Store(scopeKeyFor(pid, sk), created.ID)
		savePluginChatPaneMap(a.DataDir, &scopeMap)
		return created.ID
	}

	deliverChatPane := func(pluginID, surfaceID, scopeKey, text string, autoSend bool) bool {
		if strings.TrimSpace(text) == "" {
			return false
		}
		runOnUI := func() bool {
			sid := ensureSession(pluginID, scopeKey, "")
			if sid == "" {
				return false
			}
			sent := false
			// 仅 autoSend 且会话非后台 Loading 期间直发，其余统一落入草稿框避免历史乱序或未确认误发。
			if autoSend {
				view := a.Views[sid]
				if view == nil && !a.hasPersistentSessionStore() {
					view, _ = a.EnsureSessionView(sid)
				}
				if view != nil && !view.Loading && !view.Disposed && a.turns != nil {
					sent = a.turns.SendMessageToViewWithDelivery(view, false, text, nil, nil, commands.DeliveryDefault, false)
				}
			}
			cp := getOrCreateChild(pluginID, surfaceID)
			paneID := paneIDFor(pluginID, scopeKey)
			drafted := false
			if !sent {
				if p := cp.Pane(paneID); p != nil && p.Composer != nil {
					next := text
					if existing := strings.TrimSpace(p.Composer.Input); existing != "" {
						if existing == strings.TrimSpace(text) {
							next = p.Composer.Input
						} else {
							next = strings.TrimRight(p.Composer.Input, "\n") + "\n\n" + text
						}
					}
					p.Composer.Input = next
					p.Composer.PendingDraft = next
					p.Composer.PendingDraftSet = true
					a.Signals.Notify(kit.DomainComposer)
					drafted = true
				}
			}
			if sent || drafted {
				cp.FocusComposer(paneID)
			}
			return sent || drafted
		}
		if currentUIContext() == nil && a.RT != nil && a.RT.HasDispatch() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			ok := false
			if !a.RT.CallUI(ctx, func() { ok = runOnUI() }) {
				return false
			}
			return ok
		}
		return runOnUI()
	}

	hooks := pluginui.TSXChatPaneHooks{
		Build: func(pluginID, surfaceID string, opts pluginui.TSXChatPaneOptions) {
			sid := ensureSession(pluginID, opts.ScopeKey, opts.Title)
			if sid == "" {
				return
			}
			cp := getOrCreateChild(pluginID, surfaceID)
			cp.Build(&a.App, chattranscript.ChildPaneOptions{
				PaneID:         paneIDFor(pluginID, opts.ScopeKey),
				SessionID:      sid,
				Placeholder:    opts.Placeholder,
				ReadOnly:       opts.ReadOnly,
				HidePermission: opts.HidePermission,
				ClaimApprovals: opts.ClaimApprovals,
				Visible:        opts.Visible,
			})
		},
		SendPrompt: func(pluginID, surfaceID, scopeKey, text string) bool {
			return deliverChatPane(pluginID, surfaceID, scopeKey, text, true)
		},
		DraftPrompt: func(pluginID, surfaceID, scopeKey, text string) bool {
			return deliverChatPane(pluginID, surfaceID, scopeKey, text, false)
		},
		ReleaseSurface: func(pluginID, surfaceID string) {
			key := paneKey(pluginID, surfaceID)
			if val, ok := panes.LoadAndDelete(key); ok {
				val.(*chattranscript.ChildPane).ReleaseAll()
			}
		},
	}
	extUI.BindTSXChatPane(hooks)
	if addCleanup != nil {
		addCleanup(func() {
			extUI.BindTSXChatPane(pluginui.TSXChatPaneHooks{})
			panes.Range(func(key, val any) bool {
				val.(*chattranscript.ChildPane).ReleaseAll()
				panes.Delete(key)
				return true
			})
		})
	}
	return hooks
}

func (a *app) hasPersistentSessionStore() bool {
	return a != nil && a.RT != nil && a.RT.Data != nil && a.RT.Data.Store != nil
}

func loadPluginChatPaneMap(dataDir string, dst *sync.Map) {
	dir := strings.TrimSpace(dataDir)
	if dir == "" || dst == nil {
		return
	}
	raw, err := os.ReadFile(filepath.Join(dir, pluginChatPanesFileName))
	if err != nil {
		return
	}
	var m map[string]string
	if json.Unmarshal(raw, &m) != nil {
		return
	}
	for k, v := range m {
		if k != "" && strings.TrimSpace(v) != "" {
			dst.Store(k, strings.TrimSpace(v))
		}
	}
}

func savePluginChatPaneMap(dataDir string, src *sync.Map) {
	dir := strings.TrimSpace(dataDir)
	if dir == "" || src == nil {
		return
	}
	m := make(map[string]string)
	src.Range(func(k, v any) bool {
		ks, ok1 := k.(string)
		vs, ok2 := v.(string)
		if ok1 && ok2 && ks != "" && vs != "" {
			m[ks] = vs
		}
		return true
	})
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return
	}
	if err := atomicfile.WritePrivate(filepath.Join(dir, pluginChatPanesFileName), raw); err != nil {
		log.Printf("plume: persist plugin chat pane map failed: %v", err)
	}
}

func buildTSXTerminalTheme(r ui.Reader[theme.Palette], customJSON string) *terminal.Theme {
	var cur theme.Palette
	if r != nil {
		cur = r.Peek()
	} else {
		cur = theme.Peek()
	}
	c := pluginui.ApplyTSXTerminalThemeJSON(theme.ResolveTerminalColors(cur), customJSON)
	return &terminal.Theme{
		Background: c.Background,
		Foreground: c.Foreground,
		Cursor:     c.Cursor,
		CursorText: c.CursorText,
		Selection:  c.Selection,
		Palette:    c.Palette,
	}
}

func resolveTSXTerminalFont(a *app, fontSize float32) terminal.Font {
	fam := strings.TrimSpace(a.ResolvedCodeFont())
	if fam == "" {
		fam = "monospace"
	}
	sz := fontSize
	if sz <= 0 {
		sz = a.Prefs.CodeFontSizeValue()
	}
	if sz <= 0 {
		sz = 13
	}
	return terminal.Font{Family: fam, Size: sz, LineHeight: 1.2}
}

func (a *app) bindTSXTerminal(extUI *pluginui.ExternalUIAdapter, pluginRT *pluginruntime.Runtime, addCleanup func(func())) {
	if a == nil || extUI == nil || pluginRT == nil {
		return
	}
	var streamThemes sync.Map
	themeKey := func(pluginID, streamID string) string { return pluginID + "\x00" + streamID }
	loadThemeJSON := func(pluginID, streamID string) string {
		if v, ok := streamThemes.Load(themeKey(pluginID, streamID)); ok {
			return v.(string)
		}
		return ""
	}
	pluginRT.SetOnTerminalStreamClosedCallback(func(pluginID, streamID string) {
		streamThemes.Delete(themeKey(pluginID, streamID))
		if a.pluginUIMgr != nil {
			a.pluginUIMgr.ReleaseTerminalRelay(pluginID, streamID)
		}
	})
	extUI.BindTSXTerminal(pluginui.TSXTerminalHooks{
		Build: func(pluginID, surfaceID, streamID string, fontSize float32) {
			mgr := a.pluginUIMgr
			tsMgr := pluginRT.TerminalStreams()
			if mgr == nil || tsMgr == nil {
				return
			}
			r := theme.Reader()
			fontSpec := resolveTSXTerminalFont(a, fontSize)
			th := buildTSXTerminalTheme(r, loadThemeJSON(pluginID, streamID))

			curTerm := mgr.GetHostedTerminal(pluginID, streamID)
			if curTerm == nil {
				conn, ok := tsMgr.LookupStream(pluginID, streamID)
				if !ok || conn == nil {
					ui.Text(locales.TsxTerminalDisconnected).Key("tsx-term-disc-"+streamID).Style(
						s.Padding(theme.Space12),
						s.FontSize(theme.FontCaption),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
					)
					return
				}
				relay := mgr.BorrowTerminalRelay(pluginID, streamID, conn)
				nextTerm, err := terminal.New(terminal.Options{
					Conn:          relay,
					Font:          fontSpec,
					Theme:         th,
					DarkTheme:     th,
					Padding:       terminal.Padding{X: 8, Y: 6},
					PaddingColor:  terminal.PaddingExtend,
					NoExitMessage: true,
					OnExit: func(_ int) {
						mgr.ReleaseTerminalRelay(pluginID, streamID)
					},
				})
				if err != nil {
					_ = relay.Close() // 构造终端失败时关闭借用读端防止读泵阻塞
					ui.Text(err.Error()).Key("tsx-term-err-"+streamID).Style(
						s.Padding(theme.Space12),
						s.FontSize(theme.FontCaption),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
					)
					return
				}
				if !mgr.BindHostedTerminal(pluginID, streamID, nextTerm, nil) {
					_ = nextTerm.Close()
					return
				}
				curTerm = nextTerm
			} else {
				curTerm.SetTheme(th, th)
				curTerm.SetFont(fontSpec)
			}

			firstTheme := true
			ui.Watch(r.Get, func(_, _ theme.Palette) {
				if firstTheme {
					firstTheme = false
					return
				}
				nextTh := buildTSXTerminalTheme(r, loadThemeJSON(pluginID, streamID))
				curTerm.SetTheme(nextTh, nextTh)
			})
			termEl := terminal.View(curTerm).Key("tsx-term-native-"+pluginID+"-"+streamID).Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0),
			)
			mgr.TrackTerminalFocus(surfaceID, termEl)
		},
		SetFont: func(pluginID, streamID string, fontSize float32) {
			if a.pluginUIMgr == nil {
				return
			}
			if curTerm := a.pluginUIMgr.GetHostedTerminal(pluginID, streamID); curTerm != nil {
				curTerm.SetFont(resolveTSXTerminalFont(a, fontSize))
			}
		},
		SetTheme: func(pluginID, streamID, themeJSON string) {
			trimmed := strings.TrimSpace(themeJSON)
			if trimmed == "" {
				streamThemes.Delete(themeKey(pluginID, streamID))
			} else {
				streamThemes.Store(themeKey(pluginID, streamID), trimmed)
			}
			if a.pluginUIMgr == nil {
				return
			}
			if curTerm := a.pluginUIMgr.GetHostedTerminal(pluginID, streamID); curTerm != nil {
				nextTh := buildTSXTerminalTheme(theme.Reader(), trimmed)
				curTerm.SetTheme(nextTh, nextTh)
			}
		},
		CaptureTail: func(pluginID, streamID string, maxLines int) (string, error) {
			tsMgr := pluginRT.TerminalStreams()
			if tsMgr == nil {
				return "", errors.New("terminal stream manager unavailable")
			}
			// 强制验证 streamID 归属当前 pluginID，严禁跨插件读取其它终端输出。
			if _, ok := tsMgr.LookupStream(pluginID, streamID); !ok {
				return "", errors.New("terminal stream not found or access denied")
			}
			mgr := a.pluginUIMgr
			if mgr == nil {
				return "", errors.New("terminal manager unavailable")
			}
			curTerm := mgr.GetHostedTerminal(pluginID, streamID)
			if curTerm == nil {
				return "", nil
			}
			return redact.Text(trimTerminalTailLines(curTerm.Text(), maxLines)), nil
		},
	})
	if addCleanup != nil {
		addCleanup(func() {
			pluginRT.SetOnTerminalStreamClosedCallback(nil)
			extUI.BindTSXTerminal(pluginui.TSXTerminalHooks{})
		})
	}
}

// validateTSXSelectedPaths 校验由系统文件框或 OS 拖放传入的路径集合：
// 拒绝相对路径、过长/超量路径与符号链接，文件模式仅放行常规文件，目录模式仅放行目录。
func validateTSXSelectedPaths(rawPaths []string, expectDir bool) ([]string, error) {
	if len(rawPaths) == 0 {
		return nil, errors.New("no paths selected")
	}
	if len(rawPaths) > maxTSXPathsPerResult {
		return nil, errors.New("too many paths selected")
	}
	out := make([]string, 0, len(rawPaths))
	seen := make(map[string]struct{}, len(rawPaths))
	for _, raw := range rawPaths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if len(p) > maxTSXPathBytes {
			return nil, errors.New("path exceeds maximum length")
		}
		if strings.ContainsRune(p, 0) || !filepath.IsAbs(p) {
			return nil, errors.New("path must be a valid absolute path")
		}
		clean := filepath.Clean(p)
		info, err := os.Lstat(clean)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("symlink paths are not allowed")
		}
		if expectDir {
			if !info.IsDir() {
				return nil, errors.New("selected path is not a directory")
			}
		} else if !info.Mode().IsRegular() {
			return nil, errors.New("only regular files are allowed")
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	if len(out) == 0 {
		return nil, errors.New("no valid paths selected")
	}
	return out, nil
}
