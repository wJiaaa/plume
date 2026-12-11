package sessioncards

import (
	"context"
	"encoding/json"
	"math"
	"sync"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/sidebar/rail"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/sessioncards"
	"plume/internal/ui/tokens/theme"
)

type memPrefStore struct {
	mu  sync.Mutex
	raw []byte
}

func (m *memPrefStore) Load(dst any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.raw) == 0 {
		return nil
	}
	return json.Unmarshal(m.raw, dst)
}

func (m *memPrefStore) Save(src any) error {
	b, err := json.Marshal(src)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.raw = b
	m.mu.Unlock()
	return nil
}

type fakeHostCtx struct {
	prefs    *memPrefStore
	mu       sync.Mutex
	repaints int
}

func (f *fakeHostCtx) Context() context.Context                            { return context.Background() }
func (f *fakeHostCtx) PluginID() string                                    { return PluginID }
func (f *fakeHostCtx) Prefs() stateplugins.PluginPrefStore                 { return f.prefs }
func (f *fakeHostCtx) DataDir() string                                     { return "" }
func (f *fakeHostCtx) IsPluginEnabled(string) bool                         { return true }
func (f *fakeHostCtx) OpenSession(string, stateplugins.OpenSessionOptions) {}
func (f *fakeHostCtx) EmitEvent(stateplugins.SessionEvent)                 {}
func (f *fakeHostCtx) NotifyToast(string, bool)                            {}
func (f *fakeHostCtx) RegisterAgentTool(agent.Tool)                        {}
func (f *fakeHostCtx) RegisterAgentHook(agent.Hook)                        {}
func (f *fakeHostCtx) RequestRepaint() {
	f.mu.Lock()
	f.repaints++
	f.mu.Unlock()
}

func TestSessionCardsDecoratesApprovalAndCompletedRows(t *testing.T) {
	a := &state.App{Views: map[string]*state.SessionView{}}
	p := New(a)
	hc := &fakeHostCtx{prefs: &memPrefStore{}}
	if err := p.Activate(hc); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer p.Deactivate(context.Background())

	_ = kit.PlumePalette(true, state.AccentPresets[0].Color, 0.5)
	msg := locales.In("zh-Hans")
	t0 := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)

	// 1. 运行中、失败、空闲保持 Plume 原生样式，不触发卡片装饰。
	p.OnSessionEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventTurnStarted,
		SessionID: "s-run",
		Timestamp: t0,
	})
	for _, st := range []stateplugins.SidebarRowStatus{
		stateplugins.SidebarRowIdle,
		stateplugins.SidebarRowRunning,
		stateplugins.SidebarRowFailed,
	} {
		if dec := p.DecorateSidebarRow(stateplugins.SidebarRowStyleReq{
			SessionID: "s-run",
			Status:    st,
			Now:       t0.Add(45 * time.Second),
		}, msg); dec.Active {
			t.Fatalf("状态 %q 不应触发卡片装饰: %+v", st, dec)
		}
	}

	// 2. 待审批会话：琥珀色描边卡片 + 定格等宽计时胶囊（01:43）+ 右侧问号图标，且等待期间计时保持冻结。
	waitAt := t0.Add(time.Minute + 43*time.Second)
	waitDec := p.DecorateSidebarRow(stateplugins.SidebarRowStyleReq{
		SessionID:    "s-run",
		Status:       stateplugins.SidebarRowApproval,
		WaitingCount: 1,
		Now:          waitAt,
	}, msg)
	if !waitDec.Active || !waitDec.HasBackground || waitDec.BorderWidth <= 0 || !waitDec.HideLeadingStatus || !waitDec.HideUpdatedAt {
		t.Fatalf("待审批态装饰字段异常: %+v", waitDec)
	}
	if waitDec.Pill == nil || waitDec.Pill.Text != "01:43" || waitDec.Pill.Icon != nil || !waitDec.Pill.Mono {
		t.Fatalf("待审批态应展示无内置图标的等宽 01:43 胶囊，实际=%+v", waitDec.Pill)
	}
	if waitDec.TrailingWidget == nil || waitDec.RefreshAfter != 0 {
		t.Fatalf("待审批态应提供右侧问号图标且不开启秒级空转刷新: widget=%v refresh=%v", waitDec.TrailingWidget != nil, waitDec.RefreshAfter)
	}
	waitLater := p.DecorateSidebarRow(stateplugins.SidebarRowStyleReq{
		SessionID:    "s-run",
		Status:       stateplugins.SidebarRowApproval,
		WaitingCount: 1,
		Now:          waitAt.Add(50 * time.Second),
	}, msg)
	if waitLater.Pill == nil || waitLater.Pill.Text != "01:43" {
		t.Fatalf("待审批持续期间计时应冻结在 01:43，实际=%+v", waitLater.Pill)
	}

	// 批准恢复运行后再遇审批，计时应重新按新耗时定格。
	_ = p.DecorateSidebarRow(stateplugins.SidebarRowStyleReq{
		SessionID: "s-run",
		Status:    stateplugins.SidebarRowRunning,
		Now:       waitAt.Add(60 * time.Second),
	}, msg)
	waitSecond := p.DecorateSidebarRow(stateplugins.SidebarRowStyleReq{
		SessionID:    "s-run",
		Status:       stateplugins.SidebarRowApproval,
		WaitingCount: 1,
		Now:          t0.Add(2*time.Minute + 10*time.Second),
	}, msg)
	if waitSecond.Pill == nil || waitSecond.Pill.Text != "02:10" {
		t.Fatalf("二次审批应重新定格为 02:10，实际=%+v", waitSecond.Pill)
	}

	// 3. 完成未读会话：绿底绿框 + ✓ 02:27 定格胶囊。
	p.OnSessionEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventTurnFinished,
		SessionID: "s-run",
		Outcome:   "completed",
		Timestamp: t0.Add(2*time.Minute + 27*time.Second),
	})
	doneDec := p.DecorateSidebarRow(stateplugins.SidebarRowStyleReq{
		SessionID: "s-run",
		Status:    stateplugins.SidebarRowDone,
		Now:       t0.Add(3 * time.Minute),
	}, msg)
	if !doneDec.Active || !doneDec.HasBackground || doneDec.BorderWidth <= 0 || !doneDec.HideLeadingStatus || !doneDec.HideUpdatedAt {
		t.Fatalf("完成态装饰字段异常: %+v", doneDec)
	}
	if doneDec.Pill == nil || doneDec.Pill.Text != "02:27" || doneDec.Pill.Icon == nil || !doneDec.Pill.Mono {
		t.Fatalf("完成态应展示带勾选图标的等宽 02:27 胶囊，实际=%+v", doneDec.Pill)
	}
	if doneDec.TrailingWidget != nil || doneDec.RefreshAfter != 0 {
		t.Fatalf("完成态不应保留运行动画或秒级刷新: widget=%v refresh=%v", doneDec.TrailingWidget != nil, doneDec.RefreshAfter)
	}

	// 4. 热停用后立即恢复默认无装饰状态（待审批与已完成均不再装饰）。
	if err := p.Deactivate(context.Background()); err != nil {
		t.Fatalf("Deactivate failed: %v", err)
	}
	for _, st := range []stateplugins.SidebarRowStatus{stateplugins.SidebarRowApproval, stateplugins.SidebarRowDone} {
		if off := p.DecorateSidebarRow(stateplugins.SidebarRowStyleReq{
			SessionID: "s-run",
			Status:    st,
			Now:       t0.Add(4 * time.Minute),
		}, msg); off.Active {
			t.Fatalf("停用后状态 %q 不应再装饰侧栏行", st)
		}
	}
}

func TestSessionCardsFallbackFinishedDurationAndSettingsToggle(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 19, 0, 0, 0, time.UTC)
	a := &state.App{
		Views: map[string]*state.SessionView{
			"s-done": {
				Id: "s-done",
				Messages: []*state.ChatMessage{
					{RunStartedAt: t0, FinishedAt: t0.Add(4*time.Minute + 16*time.Second), Done: true},
				},
			},
			"s-wait": {
				Id:      "s-wait",
				TurnRun: state.TurnRunMetrics{StartedAt: t0},
			},
		},
	}
	p := New(a)
	hc := &fakeHostCtx{prefs: &memPrefStore{}}
	if err := p.Activate(hc); err != nil {
		t.Fatal(err)
	}
	defer p.Deactivate(context.Background())

	_ = kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	msg := locales.In("zh-Hans")

	// 热启用后已完成会话回退读取 View.Messages[].RunStartedAt/FinishedAt 得到 04:16。
	dec := p.DecorateSidebarRow(stateplugins.SidebarRowStyleReq{
		SessionID: "s-done",
		Status:    stateplugins.SidebarRowDone,
		Now:       t0.Add(5 * time.Minute),
	}, msg)
	if !dec.Active || dec.Pill == nil || dec.Pill.Text != "04:16" {
		t.Fatalf("回退读取完成耗时应得 04:16，实际=%+v", dec.Pill)
	}

	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			p.BuildSettingsBody(msg)
		})
	}, 640, 480)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	if !tester.HasText(msg.SessionCardsShowTimerTitle()) || !tester.HasText(msg.SessionCardsClearOnViewTitle()) {
		t.Fatalf("设置页应展示两项开关文案，实际文本=%q", tester.Texts())
	}

	// 关闭 ClearDoneOnView 后，已打开（Status=Idle）的刚完成会话也保留绿色完成态。
	p.OnSessionEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventTurnStarted,
		SessionID: "s-done",
		Timestamp: t0,
	})
	p.OnSessionEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventTurnFinished,
		SessionID: "s-done",
		Outcome:   "completed",
		Timestamp: t0.Add(5 * time.Minute),
	})
	p.updateSettings(func(s *domain.Settings) {
		s.ClearDoneOnView = domain.BoolPtr(false)
	})
	kept := p.DecorateSidebarRow(stateplugins.SidebarRowStyleReq{
		SessionID: "s-done",
		Status:    stateplugins.SidebarRowIdle,
		Selected:  true,
		Visible:   true,
		Now:       t0.Add(6 * time.Minute),
	}, msg)
	if !kept.Active || kept.Pill == nil || kept.Pill.Text != "05:00" {
		t.Fatalf("关闭查看清除后应保留绿色完成卡片 05:00，实际=%+v", kept)
	}

	// 热启用后待审批会话回退读取 View.RunMetrics.StartedAt 得到 01:43。
	waitDec := p.DecorateSidebarRow(stateplugins.SidebarRowStyleReq{
		SessionID:    "s-wait",
		Status:       stateplugins.SidebarRowApproval,
		WaitingCount: 1,
		Now:          t0.Add(time.Minute + 43*time.Second),
	}, msg)
	if !waitDec.Active || waitDec.Pill == nil || waitDec.Pill.Text != "01:43" || waitDec.TrailingWidget == nil {
		t.Fatalf("热启用待审批会话应回退读取 01:43 并提供问号图标，实际=%+v", waitDec)
	}

	// 关闭显示耗时后，完成态保留绿色勾选图标胶囊且不显示数字；待审批态隐藏数字胶囊但保留琥珀色卡片与问号图标。
	p.updateSettings(func(s *domain.Settings) {
		s.ShowTimer = domain.BoolPtr(false)
	})
	noTimer := p.DecorateSidebarRow(stateplugins.SidebarRowStyleReq{
		SessionID: "s-done",
		Status:    stateplugins.SidebarRowDone,
		Now:       t0.Add(6 * time.Minute),
	}, msg)
	if !noTimer.Active || noTimer.Pill == nil || noTimer.Pill.Text != "" || noTimer.Pill.Icon == nil {
		t.Fatalf("关闭耗时后应保留纯勾选绿色胶囊，实际=%+v", noTimer)
	}
	noTimerWait := p.DecorateSidebarRow(stateplugins.SidebarRowStyleReq{
		SessionID:    "s-wait",
		Status:       stateplugins.SidebarRowApproval,
		WaitingCount: 1,
		Now:          t0.Add(6 * time.Minute),
	}, msg)
	if !noTimerWait.Active || noTimerWait.Pill != nil || noTimerWait.TrailingWidget == nil {
		t.Fatalf("关闭耗时后待审批行应隐藏计时胶囊但保留问号图标，实际=%+v", noTimerWait)
	}
}

func TestSessionCardsConcurrentEventAndDecorateRaceSafety(t *testing.T) {
	a := &state.App{}
	p := New(a)
	hc := &fakeHostCtx{prefs: &memPrefStore{}}
	if err := p.Activate(hc); err != nil {
		t.Fatal(err)
	}
	defer p.Deactivate(context.Background())

	_ = kit.PlumePalette(true, state.AccentPresets[0].Color, 0.5)
	msg := locales.In("en")
	base := time.Now()

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				p.OnSessionEvent(stateplugins.SessionEvent{
					Kind:      stateplugins.EventTurnStarted,
					SessionID: "s-race",
					Timestamp: base.Add(time.Duration(i) * time.Second),
				})
				p.OnSessionEvent(stateplugins.SessionEvent{
					Kind:      stateplugins.EventTurnFinished,
					SessionID: "s-race",
					Outcome:   "completed",
					Timestamp: base.Add(time.Duration(i+5) * time.Second),
				})
				if i%7 == 0 {
					p.OnSessionEvent(stateplugins.SessionEvent{
						Kind:      stateplugins.EventSessionOpened,
						SessionID: "s-race",
					})
				}
			}
		}()
	}
	for i := 0; i < 60; i++ {
		st := stateplugins.SidebarRowDone
		if i%2 == 0 {
			st = stateplugins.SidebarRowApproval
		}
		_ = p.DecorateSidebarRow(stateplugins.SidebarRowStyleReq{
			SessionID: "s-race",
			Status:    st,
			Now:       base.Add(time.Duration(i+10) * time.Second),
		}, msg)
	}
	wg.Wait()
}

func TestSessionCardsSettingsAndTrailingWidgetZeroRebuildReactive(t *testing.T) {
	a := &state.App{Views: map[string]*state.SessionView{}}
	p := New(a)
	hc := &fakeHostCtx{prefs: &memPrefStore{}}
	if err := p.Activate(hc); err != nil {
		t.Fatal(err)
	}
	defer p.Deactivate(context.Background())

	darkSig := ui.NewSignal(false)
	reducedSig := ui.NewSignal(false)
	mounts := 0
	mZH := locales.In("zh-Hans")
	dec := p.DecorateSidebarRow(stateplugins.SidebarRowStyleReq{
		SessionID:    "s-wait",
		Status:       stateplugins.SidebarRowApproval,
		WaitingCount: 1,
		Now:          time.Now(),
	}, mZH)
	if dec.TrailingWidget == nil {
		t.Fatal("expected approval TrailingWidget")
	}

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				Reduced:  reducedSig.Get(),
			}
		})
		theme.Bind(res)
		mounts++
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			p.BuildSettingsBody(mZH)
			dec.TrailingWidget(false)
		})
	}, 640, 400)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	if !tt.HasText(mZH.SessionCardsShowTimerTitle()) {
		t.Fatalf("expected Chinese switch title, texts=%v", tt.Texts())
	}
	darkSig.Set(true)
	tt.Advance(60 * time.Millisecond)
	tt.Advance(240 * time.Millisecond)
	reducedSig.Set(true)
	tt.SetLocale("en")
	tt.Frame()

	if mounts != 1 {
		t.Fatalf("expected zero rebuild on theme/reduced/locale switch, mounts=%d", mounts)
	}
	if !tt.HasText(locales.In("en").SessionCardsShowTimerTitle()) {
		t.Fatalf("expected English switch title after locale switch, texts=%v", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected Untracked=%v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected StaticEffects=%v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("unexpected OwnedWrites=%v", ow)
	}
}

func TestSessionCardsBorderedRowVerticalCentering(t *testing.T) {
	t0 := time.Date(2026, 12, 11, 9, 55, 0, 0, time.UTC)
	now := t0.Add(5*time.Minute + 3*time.Second)

	a := &state.App{
		Sessions: []session.Summary{
			{ID: "s-plain", Title: "普通空闲会话", MessageCount: 1, UpdatedAt: now.Add(-2 * time.Minute).UnixMilli()},
			{ID: "s-wait", Title: "待审批装饰卡片", MessageCount: 1, UpdatedAt: now.Add(-5 * time.Minute).UnixMilli()},
			{ID: "s-done", Title: "完成态装饰卡片", MessageCount: 1, UpdatedAt: now.Add(-8 * time.Minute).UnixMilli()},
		},
		Views: map[string]*state.SessionView{
			"s-wait": {Id: "s-wait", TurnRun: state.TurnRunMetrics{StartedAt: t0}},
			"s-done": {
				Id: "s-done",
				Messages: []*state.ChatMessage{
					{RunStartedAt: t0, FinishedAt: t0.Add(2*time.Minute + 27*time.Second), Done: true},
				},
			},
		},
		SessionList: sidebarsess.NewSessionListState(),
	}
	a.SessionList.Activity["s-done"] = state.ActivityDone

	reg := stateplugins.NewRegistry()
	plug := New(a)
	if err := reg.Register(plug); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if err := reg.SetEnabled(PluginID, true, func(string) stateplugins.HostContext {
		return &fakeHostCtx{prefs: &memPrefStore{}}
	}); err != nil {
		t.Fatalf("SetEnabled failed: %v", err)
	}
	defer reg.SetEnabled(PluginID, false, nil)
	a.RT = &state.Runtime{Ext: &state.ExtensionHub{Plugins: reg}}

	sessHost := &sidebarsess.Host{
		HasPendingApprovalForSession: func(sid string) bool { return sid == "s-wait" },
		HasAnyOverlayOpen:            func() bool { return false },
	}
	h := &rail.Host{
		Sessions:                      sessHost,
		IsSessionHighlightedInSidebar: func(string) bool { return false },
	}

	var plainWrap, waitWrap, doneWrap ui.Element
	pal := kit.PlumePalette(true, state.AccentPresets[0].Color, 0.5)
	pal.Reduced = true
	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Column().Style(s.Width(260), s.Padding(8), s.Gap(6)).Children(func() {
				ui.Box().Key("sc-plain").Style(s.Width(s.Fill)).Ref(&plainWrap).Children(func() {
					rail.BuildSessionTreeNodes(a, h, "sc-", "", []state.SessionTreeNode{{Summary: a.Sessions[0]}}, []string{"s-plain"}, false, now)
				})
				ui.Box().Key("sc-wait").Style(s.Width(s.Fill)).Ref(&waitWrap).Children(func() {
					rail.BuildSessionTreeNodes(a, h, "sc-", "", []state.SessionTreeNode{{Summary: a.Sessions[1]}}, []string{"s-wait"}, false, now)
				})
				ui.Box().Key("sc-done").Style(s.Width(s.Fill)).Ref(&doneWrap).Children(func() {
					rail.BuildSessionTreeNodes(a, h, "sc-", "", []state.SessionTreeNode{{Summary: a.Sessions[2]}}, []string{"s-done"}, false, now)
				})
			})
		})
	}, 300, 220)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	midY := func(r ui.Rect) float32 { return r.Y + r.H/2 }
	assertZeroShift := func(name string, shell, part ui.Rect) {
		t.Helper()
		if d := math.Abs(float64(midY(part) - midY(shell))); d > 0.05 {
			t.Errorf("%s 与外框中轴偏差过大: shell=[Y=%.2f H=%.2f mid=%.2f] part=[Y=%.2f H=%.2f mid=%.2f] delta=%.3f",
				name, shell.Y, shell.H, midY(shell), part.Y, part.H, midY(part), d)
		}
	}

	plainBtn, ok := tt.AccessByRole(ui.RoleButton, "普通空闲会话")
	if !ok {
		t.Fatal("missing plain row button")
	}
	waitBtn, ok := tt.AccessByRole(ui.RoleButton, "待审批装饰卡片")
	if !ok {
		t.Fatal("missing wait row button")
	}
	doneBtn, ok := tt.AccessByRole(ui.RoleButton, "完成态装饰卡片")
	if !ok {
		t.Fatal("missing done row button")
	}
	assertZeroShift("普通行按钮", plainWrap.Bounds(), plainBtn.Bounds)
	assertZeroShift("待审批 BorderWidth(1) 按钮", waitWrap.Bounds(), waitBtn.Bounds)
	assertZeroShift("完成态 BorderWidth(1) 按钮", doneWrap.Bounds(), doneBtn.Bounds)

	waitPill, ok := tt.Find("05:03")
	if !ok {
		t.Fatalf("missing approval timer pill 05:03, texts=%q", tt.Texts())
	}
	assertZeroShift("待审批倒计时胶囊", waitWrap.Bounds(), waitPill)
	helpIcon, ok := tt.Find(locales.In("zh-Hans").SidebarStatusApproval())
	if !ok {
		t.Fatalf("missing approval help icon, texts=%q", tt.Texts())
	}
	assertZeroShift("待审批问号图标", waitWrap.Bounds(), helpIcon)

	donePill, ok := tt.Find("02:27")
	if !ok {
		t.Fatalf("missing done timer pill 02:27, texts=%q", tt.Texts())
	}
	assertZeroShift("完成态耗时胶囊", doneWrap.Bounds(), donePill)

	// 悬停在真实待审批 BorderWidth(1) 卡片上，验证操作按钮同样 0.0 DIP 偏移。
	tt.MoveTo(ui.Point{X: waitWrap.Bounds().X + 40, Y: midY(waitWrap.Bounds())})
	tt.Frame()
	for _, lbl := range []string{
		locales.SidebarPinSessionLabel("待审批装饰卡片"),
		locales.SidebarArchiveSessionLabel("待审批装饰卡片"),
		locales.SidebarSessionActionsLabel("待审批装饰卡片"),
	} {
		btn, ok := tt.AccessByRole(ui.RoleButton, lbl)
		if !ok {
			t.Fatalf("missing hover action %q", lbl)
		}
		assertZeroShift("待审批悬停/"+lbl, waitWrap.Bounds(), btn.Bounds)
	}
}
