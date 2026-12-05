// app.go 定义主应用状态结构体 app 与初始化/收尾入口 newApp / close。
package shell

import (
	"context"
	"encoding/json"
	"log"
	"plume/internal/app/state"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	deskupdater "plume/internal/app/desktop/updater"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/tools"
	"plume/internal/core/llm"
	"plume/internal/core/llm/anthropic"
	"plume/internal/core/llm/ops"
	"plume/internal/core/providers/magpie"
	"plume/internal/core/session"
	"plume/internal/core/skinstudio"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/prefs"
	"plume/internal/ui/engines/pluginsurface"

	deskwin "plume/internal/app/desktop/windows"
	panelskinstudio "plume/internal/app/panel/skinstudio"
	setproviders "plume/internal/app/settings/providers"
	shellbuiltin "plume/internal/app/shell/builtin"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"

	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
)

// app 值嵌入共享状态内核 state.App，零值安全且可直接把 &a.App 传入任意垂直原子业务包。
type app struct {
	state.App
}

// newApp 给出停在新对话上的 app，并启动后台顺序写盘。store 为 nil 时只能看不能用，原因在 errorText。
func newApp(dataDir string, store *session.Store, pref state.Preferences, update func(fn func())) *app {
	pref.SidebarWidth = state.NormalizeSidebarWidth(pref.SidebarWidth)
	pref.PanelWidth = state.NormalizePanelWidth(pref.PanelWidth)
	a := &app{App: state.App{
		DataDir:     dataDir,
		Store:       store,
		NewModel:    anthropicModel,
		Prefs:       pref,
		Views:       map[string]*state.SessionView{},
		Drafts:      map[string]state.SessionDraft{},
		History:     []string{""},
		SidebarOpen: true,
		SessionList: sidebarsess.NewSessionListState(),
		HostBridgeState: state.HostBridgeState{
			Update:             update,
			ApplyThemeSource:   mygo.Theme.SetSource,
			Updater:            deskupdater.MygoUpdaterAdapter{},
			NewPopoutWindow:    deskwin.DefaultPopoutWindowFactory,
			OpenFileDialog:     mygo.Dialog.Open,
			OpenDirDialog:      mygo.Dialog.Open,
			SaveFileDialog:     mygo.Dialog.Save,
			ReadClipboardImage: mygo.Clipboard.ReadImage,
			ReadClipboardFiles: mygo.Clipboard.ReadFiles,
			WriteClipboardText: mygo.Clipboard.WriteText,
			ProjectDone:        make(chan struct{}),
			QueueDBDone:        make(chan struct{}),
		},
		WorkspaceUIState: state.WorkspaceUIState{
			WorkspaceCache: map[string]*state.WorkspaceCacheEntry{},
		},
		PanelHostState: state.PanelHostState{
			NewTerminal:    terminal.New,
			SessionPanels:  map[string]*state.SessionPanelState{},
			SessionWindows: map[string]*state.SessionPopoutWindow{},
		},
		SettingsUIState: state.SettingsUIState{
			SettingsSection:  state.SecGeneral,
			ArchivedSelected: map[string]bool{},
		},
		ComposerUIState: state.ComposerUIState{
			InputHistoryCursor: -1,
			Ac:                 state.ComposerAutocompleteState{PendingCursor: -1},
			SessionUIStore:     map[string]*state.SessionUIEntry{},
		},
		OverlayUIState: state.OverlayUIState{
			ModelMenuPick:    state.RailPickAll,
			ModelMenuLastPtr: ui.Point{X: -1, Y: -1},
		},
		PluginSurfaces: pluginsurface.NewState(nil),
	}}
	if pref.PreMagpieModel != "" {
		a.MagpieFallback.Restore(setproviders.ParseModelRefString(pref.PreMagpieModel))
	}
	a.LifeCtx, a.LifeCancel = context.WithCancel(context.Background())
	a.ProjectWritesCond = sync.NewCond(&a.ProjectWritesMu)
	a.QueueDBCond = sync.NewCond(&a.QueueDBMu)
	a.PrefsWriter = prefs.NewWriter(dataDir, func(err error) {
		message := locales.ErrorPrefsSaveFailed(err.Error())
		if update != nil {
			update(func() { a.ErrorText = message })
		}
	})
	a.AlwaysAllow = agent.NewAlwaysAllowStore(dataDir)
	if update != nil {
		a.AlwaysAllow.SetOnChange(func() {
			update(func() {})
		})
	}
	a.SyncRetryPolicySnapshot()
	a.AgentRuntime.PromptPresets = prompt.NewPresetStore(dataDir, mygo.Shell.TrashItem)
	a.AgentRuntime.ScratchMgr = scratch.NewManager(dataDir)
	a.AgentRuntime.Workflow.EnsureInit()
	a.AgentRuntime.Workflow.FileChanges = filechanges.NewManager(dataDir)
	a.AgentRuntime.EnsureCollabRuntime()
	a.wireBus()
	panelskinstudio.InitSkinStudio(&a.App)
	if store != nil {
		reg := agent.NewRegistry()
		tools.RegisterBuiltins(reg)
		skinstudio.RegisterTool(reg, a.SkinStudio.Store)
		a.Agent = agent.NewWithRegistry(store, reg)
		a.Agent.SetAlwaysAllowStore(a.AlwaysAllow)
		a.Agent.SetPresetStore(a.AgentRuntime.PromptPresets)
		a.Agent.SetScratchManager(a.AgentRuntime.ScratchMgr)
		a.Agent.SetFileChangesManager(a.AgentRuntime.Workflow.FileChanges)
		turnhost.InitPhase5Runtime(&a.App, reg, func(sid, payload string) {
			if a.Update != nil && sid != "" && payload != "" {
				a.Update(func() {
					if v := a.Views[sid]; v != nil && !v.Disposed {
						a.deliverBackgroundMessageToView(v, payload)
					}
				})
			}
		})
		turnhost.InitPhase6Runtime(&a.App, reg)
		fcStore := a.AgentRuntime.Workflow.FileChanges.Store
		lifeCtx := a.LifeCtx
		a.TurnWG.Add(1)
		go func() {
			defer a.TurnWG.Done()
			if lifeCtx != nil && lifeCtx.Err() != nil {
				return
			}
			list, err := store.List(context.Background())
			if err != nil {
				return
			}
			alive := make([]string, 0, len(list))
			for _, s := range list {
				if s.ID != "" {
					alive = append(alive, s.ID)
				}
			}
			_ = fcStore.Prune(alive)
			turnhost.PruneOrphanDiagnostics(&a.App, alive)
		}()
	}
	go sidebarproj.WriteProjectsInOrder(&a.App)
	go a.runQueueDBLoop()
	if update != nil {
		go sandbox.PrimeLoginEnv(false)
	}
	return a
}

// close 幂等回收全部运行中会话、更新任务、面板终端及后台写盘协程，有界等待在途落盘后再返回。
func (a *app) close() {
	a.CloseOnce.Do(func() {
		if a.LifeCancel != nil {
			a.LifeCancel()
		}
		for _, view := range a.Views {
			if view != nil && view.Cancel != nil {
				view.Cancel()
			}
		}
		if a.Draft != nil && a.Draft.Cancel != nil {
			a.Draft.Cancel()
		}
		if a.Upd.Cancel != nil {
			a.Upd.Cancel()
		}
		a.SessionList.HoverCard.CancelLoad()
		// 有界等待已取消的在途对话完成最后一次落盘，避免随后的 store.Close() 截断中断内容。
		turnsDone := make(chan struct{})
		go func() {
			a.TurnWG.Wait()
			close(turnsDone)
		}()
		select {
		case <-turnsDone:
		case <-time.After(2 * time.Second):
		}
		if a.AgentRuntime.Plugins != nil {
			shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
			if err := shellbuiltin.Shutdown(shutCtx, &a.App); err != nil {
				log.Printf("builtin plugins shutdown warning: %v", err)
			}
			shutCancel()
		}
		deskwin.CloseAllSessionTerminals(&a.App)
		if a.AgentRuntime.CollabHub != nil {
			a.AgentRuntime.CollabHub.Close()
		}
		turnhost.ClosePhase5Runtime(&a.App)
		turnhost.ClosePhase6Runtime(&a.App)
		sessionops.CleanupApp(&a.App)
		a.closeQueueDBWriter()
		a.PrefsWriter.Close()
		sidebarproj.CloseProjectWriter(&a.App)
	})
}

func anthropicModel(gateway magpie.Gateway, modelID string) agent.Model {
	api := llm.APIFormat(gateway.API)
	if api == llm.APIOpenAIResponses || api == llm.APIOpenAIChat {
		return ops.NewProviderClient(llm.ProviderConfig{
			ID:      "magpie",
			Name:    "Magpie",
			API:     api,
			BaseURL: gateway.BaseURL,
			APIKey:  gateway.APIKey,
			Enabled: true,
		}, modelID, llm.DefaultMaxOutputTokens, nil)
	}
	// Magpie 的网关替 Chat Completions、Responses、Anthropic Messages 都做翻译，默认走 Messages 协议。
	return anthropic.NewAnthropic(anthropic.AnthropicConfig{BaseURL: gateway.BaseURL, APIKey: gateway.APIKey, Model: modelID, Provider: "magpie"})
}

func (a *app) recordTouchedFile(view *state.SessionView, cwd, toolName string, input json.RawMessage, diffPath string) {
	sessionops.RecordTouchedFile(view, cwd, toolName, input, diffPath)
}

func (a *app) newMessage(mine bool, text string, at time.Time) *state.ChatMessage {
	a.NextMsgID++
	return &state.ChatMessage{Id: a.NextMsgID, Seq: -1, Mine: mine, Text: text, CreatedAt: at, ThinkingPinned: true}
}

func (a *app) storedMessage(rec session.Record) *state.ChatMessage {
	return sessionops.StoredMessage(&a.App, rec)
}

// reloadSessions 重读侧栏的会话列表：新建会话、一轮结束后标题和顺序会变。
func (a *app) reloadSessions() {
	sessionops.ReloadSessions(&a.App)
}

func bind0(s *state.App, fn func(*state.App)) func()             { return func() { fn(s) } }
func bind0R[R any](s *state.App, fn func(*state.App) R) func() R { return func() R { return fn(s) } }
func bind0R2[R1, R2 any](s *state.App, fn func(*state.App) (R1, R2)) func() (R1, R2) {
	return func() (R1, R2) { return fn(s) }
}
func bind0R3[R1, R2, R3 any](s *state.App, fn func(*state.App) (R1, R2, R3)) func() (R1, R2, R3) {
	return func() (R1, R2, R3) { return fn(s) }
}
func bind1[A any](s *state.App, fn func(*state.App, A)) func(A) { return func(x A) { fn(s, x) } }
func bind1R[A, R any](s *state.App, fn func(*state.App, A) R) func(A) R {
	return func(x A) R { return fn(s, x) }
}
func bind1R2[A, R1, R2 any](s *state.App, fn func(*state.App, A) (R1, R2)) func(A) (R1, R2) {
	return func(x A) (R1, R2) { return fn(s, x) }
}
func bind2[A, B any](s *state.App, fn func(*state.App, A, B)) func(A, B) {
	return func(x A, y B) { fn(s, x, y) }
}
func bind2R[A, B, R any](s *state.App, fn func(*state.App, A, B) R) func(A, B) R {
	return func(x A, y B) R { return fn(s, x, y) }
}
func bind2R2[A, B, R1, R2 any](s *state.App, fn func(*state.App, A, B) (R1, R2)) func(A, B) (R1, R2) {
	return func(x A, y B) (R1, R2) { return fn(s, x, y) }
}
func bind3[A, B, C any](s *state.App, fn func(*state.App, A, B, C)) func(A, B, C) {
	return func(x A, y B, z C) { fn(s, x, y, z) }
}
func bind4[A, B, C, D any](s *state.App, fn func(*state.App, A, B, C, D)) func(A, B, C, D) {
	return func(x A, y B, z C, w D) { fn(s, x, y, z, w) }
}
func bindVar1[A any](s *state.App, fn func(*state.App, ...A)) func(...A) {
	return func(xs ...A) { fn(s, xs...) }
}
