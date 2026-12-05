// spawnsession_race_test.go 回归验证带真实异步 UI 调度器时后台工具写偏好与卡片启动回写零数据竞态。
package spawnsession

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	domain "plume/internal/plugin/builtin/collab/spawnsession"
)

type raceUnlockedPrefs struct {
	app      *state.App
	pluginID string
}

func (s *raceUnlockedPrefs) Load(dst any) error {
	return s.app.Prefs.LoadPluginSettings(s.pluginID, dst)
}

func (s *raceUnlockedPrefs) Save(src any) error {
	if err := s.app.Prefs.SavePluginSettings(s.pluginID, src); err != nil {
		return err
	}
	s.app.SavePreferences()
	return nil
}

type raceHostCtx struct {
	app      *state.App
	pluginID string
}

func (h *raceHostCtx) Context() context.Context { return h.app.RT.LifeCtx }
func (h *raceHostCtx) PluginID() string         { return h.pluginID }
func (h *raceHostCtx) Prefs() stateplugins.PluginPrefStore {
	return &raceUnlockedPrefs{app: h.app, pluginID: h.pluginID}
}
func (h *raceHostCtx) DataDir() string                                     { return h.app.DataDir }
func (h *raceHostCtx) IsPluginEnabled(string) bool                         { return true }
func (h *raceHostCtx) OpenSession(string, stateplugins.OpenSessionOptions) {}
func (h *raceHostCtx) EmitEvent(stateplugins.SessionEvent)                 {}
func (h *raceHostCtx) NotifyToast(string, bool)                            {}
func (h *raceHostCtx) RequestRepaint()                                     {}
func (h *raceHostCtx) RegisterAgentTool(agent.Tool)                        {}
func (h *raceHostCtx) RegisterAgentHook(agent.Hook)                        {}

func TestBackgroundToolPrefsAndCardStartDispatchRaceFree(t *testing.T) {
	dir := t.TempDir()
	store, err := session.Open(context.Background(), filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	uiCh := make(chan func(), 128)
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		for fn := range uiCh {
			fn()
		}
	}()

	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir: dir,
		Store:   store,
		Dispatch: func(fn func()) {
			defer func() { _ = recover() }()
			uiCh <- fn
		},
	})
	t.Cleanup(func() {
		rt.Close(time.Second, nil, nil)
		close(uiCh)
		<-pumpDone
	})

	origin, err := store.CreateInProject(context.Background(), "", dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &state.App{
		RT:       rt,
		DataDir:  dir,
		Prefs:    state.DefaultPreferences(),
		Sessions: []session.Summary{origin},
		Views:    map[string]*state.SessionView{origin.ID: {Id: origin.ID}},
	}
	p := New(a, &Host{})
	if err := p.Activate(&raceHostCtx{app: a, pluginID: domain.PluginID}); err != nil {
		t.Fatal(err)
	}

	// 1. 后台协程并发触发 SetOffersEnabled、Dismissed.Add 与 AllowToolForSession，同时主线程并发读 a.Prefs 与 a.Sessions。
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			p.SetOffersEnabled(i%2 == 0)
			p.Service().Dismissed().Add("prop-race-" + string(rune('a'+(i%5))))
			_ = p.AllowToolForSession(origin.ID, domain.ToolSpawnSession)
		}
	}()
	for i := 0; i < 20; i++ {
		rt.Dispatch(func() {
			var saved pluginPrefs
			_ = a.Prefs.LoadPluginSettings(domain.PluginID, &saved)
			a.Sessions = append(a.Sessions[:1], session.Summary{ID: "extra"})
		})
	}
	wg.Wait()

	// 2. startProposalFromCard 在有 Dispatch 时后台执行 StartProposal，失败回写 draft 必须经 dispatchUI 无竞态。
	var draft *cardDraftState
	rt.CallUI(context.Background(), func() {
		draft = p.ensureCardDraft(origin.ID+":tc-1", origin.ID, false)
		prop := domain.Proposal{
			ID:         "prop-fail",
			ToolCallID: "tc-1",
			Title:      "测试卡片竞态",
			Prompt:     "run",
			Context:    domain.ContextFork,
			Status:     domain.ProposalPending,
		}
		p.startProposalFromCard("non-existent-origin", prop, draft)
		if !draft.starting {
			t.Errorf("startProposalFromCard 启动后应立即将 starting 置为 true")
		}
	})
	// 等待后台 Spawn 完成，再借 CallUI 屏障排空主线程调度队列（零 sleep 确定性同步）。
	rt.WaitTurns()
	var finalStarting bool
	var finalErr string
	rt.CallUI(context.Background(), func() {
		finalStarting = draft.starting
		finalErr = draft.errText
		_, _ = json.Marshal(a.Prefs)
	})
	if finalStarting || finalErr == "" {
		t.Fatalf("期望失败卡片在主线程收尾清零 starting 并写入 errText，got starting=%v err=%q", finalStarting, finalErr)
	}
}

func TestConcurrentDismissAndOffersToggleNeverOverwriteNewerSnapshot(t *testing.T) {
	dir := t.TempDir()
	uiCh := make(chan func(), 256)
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		for fn := range uiCh {
			fn()
		}
	}()

	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir: dir,
		Dispatch: func(fn func()) {
			defer func() { _ = recover() }()
			uiCh <- fn
		},
	})
	t.Cleanup(func() {
		rt.Close(time.Second, nil, nil)
		close(uiCh)
		<-pumpDone
	})

	a := &state.App{
		RT:      rt,
		DataDir: dir,
		Prefs:   state.DefaultPreferences(),
	}
	p := New(a, &Host{})
	if err := p.Activate(&raceHostCtx{app: a, pluginID: domain.PluginID}); err != nil {
		t.Fatal(err)
	}

	const total = 24
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			p.Service().Dismissed().Add(fmt.Sprintf("prop-concurrent-%02d", idx))
			if idx%3 == 0 {
				p.SetOffersEnabled(idx%2 == 0)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	// 屏障排空主线程保存队列，确保所有 persistPrefs 落入 a.Prefs。
	var saved pluginPrefs
	rt.CallUI(context.Background(), func() {
		_ = a.Prefs.LoadPluginSettings(domain.PluginID, &saved)
	})

	if saved.Offers == nil || *saved.Offers != p.OffersEnabled() {
		t.Fatalf("持久化 Offers 状态与最新内存状态不一致：saved=%v want=%v", saved.Offers, p.OffersEnabled())
	}
	if len(saved.Dismissed) != total {
		t.Fatalf("并发忽略 %d 条建议后持久化快照丢失条目：got=%d (%v)", total, len(saved.Dismissed), saved.Dismissed)
	}
	gotSet := make(map[string]bool, len(saved.Dismissed))
	for _, id := range saved.Dismissed {
		gotSet[id] = true
	}
	for i := 0; i < total; i++ {
		want := fmt.Sprintf("prop-concurrent-%02d", i)
		if !gotSet[want] {
			t.Fatalf("并发忽略的建议 %q 被旧快照覆盖丢失，saved=%v", want, saved.Dismissed)
		}
	}
}
