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
	"github.com/egoist/mygo/ui"

	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/shell/pluginui"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/atomicfile"
	"plume/internal/ui/engines/pluginsurface"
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
					p.Composer.Input, p.Composer.PendingDraft, p.Composer.PendingDraftSet = next, next, true
					cs := p.Composer.ComposerSignals()
					cs.PushDraftSync(next, false, false, false)
					cs.BumpDraft()
					drafted = true
				}
			}
			if sent || drafted {
				cp.FocusComposer(paneID)
			}
			return sent || drafted
		}
		if theme.TryCurrentUI() == nil && a.RT != nil && a.RT.HasDispatch() {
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
			sid := strings.TrimSpace(opts.SessionID)
			if sid == "" {
				sid = ensureSession(pluginID, opts.ScopeKey, opts.Title)
			} else if _, ok := a.OwnedSession(pluginID, sid); !ok {
				// 插件只能显示自己名下的会话；别人的、已归档的和子会话一律不建窗格。
				return
			}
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
		NewModelSelect: a.newTSXModelSelect,
		BuildRequests:  a.buildTSXSessionRequests,
		DeclarePanelScope: func(pluginID, surfaceID string, spec pluginui.TSXPanelScopeSpec) {
			a.declareRailPanelScope(surfaceID, tsxPanelScope(pluginID, spec))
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

// newTSXModelSelect 把应用自己的模型菜单接给外部 TSX 视图：插件只收到选中的模型 ID，看不到供应商与密钥。
func (a *app) newTSXModelSelect(pluginID, surfaceID string) func(pluginui.TSXModelSelectOptions) {
	if a.collab == nil {
		return nil
	}
	render := a.collab.ModelMenu(pluginsurface.View{PluginID: pluginID, SurfaceID: surfaceID})
	return func(o pluginui.TSXModelSelectOptions) {
		spec := pluginsurface.ModelMenuSpec{
			Key: o.Key, Selected: o.Selected, Width: o.Width, NoEngines: o.NoEngines,
			Disabled: o.Disabled, OnSelect: o.OnSelect, OnOpenChange: o.OnOpenChange,
		}
		if o.FollowLabel != "" {
			spec.FollowDefault = func() string { return o.FollowLabel }
		}
		if o.Placeholder != "" {
			spec.Placeholder = func() string { return o.Placeholder }
		}
		render(spec)
	}
}

// buildTSXSessionRequests 在外部 TSX 视图里就地渲染插件名下会话的请求卡；别的插件的会话由 collab 叶子按归属略过。
func (a *app) buildTSXSessionRequests(pluginID, surfaceID string, o pluginui.TSXSessionRequestsOptions) {
	if a.collab == nil {
		return
	}
	a.collab.Requests(pluginsurface.View{PluginID: pluginID, SurfaceID: surfaceID})(pluginsurface.RequestsSpec{
		Key: o.Key, SessionIDs: o.SessionIDs, Source: o.Source, Prefer: o.Prefer, Others: o.Others,
	})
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
