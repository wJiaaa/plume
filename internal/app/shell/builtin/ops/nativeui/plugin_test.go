package nativeui

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/nativeui"
	"plume/internal/ui/tokens/theme"
)

func TestNativeUIPluginLifecycleToolFilterAndSessionCleanup(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	mainSum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create main: %v", err)
	}
	childSum, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: mainSum.ID,
		Owner:    "plume.subagents",
		Title:    "子会话",
	})
	if err != nil {
		t.Fatalf("create child: %v", err)
	}
	if err := store.SaveNativeUIState(ctx, mainSum.ID, "seq:1:idx:0", json.RawMessage(`{"values":{"a":"1"}}`)); err != nil {
		t.Fatalf("save state: %v", err)
	}

	app := &state.App{RT: state.NewRuntime(state.RuntimeOptions{Store: store})}
	t.Cleanup(func() { app.RT.Close(0, nil, nil) })
	plug := New(app)
	reg := stateplugins.NewRegistry()
	if err := reg.Register(plug); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := reg.ActivateAll(func(string) stateplugins.HostContext { return nil }); err != nil {
		t.Fatalf("activate: %v", err)
	}

	// 1. 顶层会话允许 ui_help，子会话隐藏 ui_help。
	if !plug.AllowToolForSession(mainSum.ID, domain.HelpToolName) {
		t.Fatalf("顶层会话应暴露 ui_help")
	}
	if plug.AllowToolForSession(childSum.ID, domain.HelpToolName) {
		t.Fatalf("子会话应隐藏 ui_help")
	}

	// 2. 坏块诊断经 RecordDiagnostic 显式入口写入。
	plug.RecordDiagnostic(mainSum.ID, "seq:1:idx:0", "unknown tag <Foo>")
	if got := plug.Diagnostics().PeekCount(mainSum.ID); got != 1 {
		t.Fatalf("应记录 1 条诊断，实际=%d", got)
	}

	// 3. 删除会话事件应同步清空诊断并异步删除 SQLite 原生界面块状态。
	plug.OnSessionEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventSessionDeleted,
		SessionID: mainSum.ID,
	})
	if got := plug.Diagnostics().PeekCount(mainSum.ID); got != 0 {
		t.Fatalf("删除会话后诊断应清空，实际=%d", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		states, err := store.LoadNativeUIStates(ctx, mainSum.ID)
		if err == nil && len(states) == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if states, err := store.LoadNativeUIStates(ctx, mainSum.ID); err != nil || len(states) != 0 {
		t.Fatalf("删除会话后应清空 SQLite 原生界面块状态，len=%d err=%v", len(states), err)
	}

	// 4. 热停用后拒绝 ui_help 并清空诊断，停用态写诊断应被忽略，重启用后恢复。
	plug.RecordDiagnostic(mainSum.ID, "seq:2:idx:0", "limit exceeded")
	if err := reg.SetEnabled(domain.PluginID, false, func(string) stateplugins.HostContext { return nil }); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	if plug.AllowToolForSession(mainSum.ID, domain.HelpToolName) {
		t.Fatalf("插件停用后应拒绝 ui_help")
	}
	if got := plug.Diagnostics().PeekCount(mainSum.ID); got != 0 {
		t.Fatalf("插件停用后应清空全部诊断，实际=%d", got)
	}
	plug.RecordDiagnostic(mainSum.ID, "seq:3:idx:0", "should ignore when disabled")
	if got := plug.Diagnostics().PeekCount(mainSum.ID); got != 0 {
		t.Fatalf("插件停用后写入诊断应被忽略，实际=%d", got)
	}
	if err := reg.SetEnabled(domain.PluginID, true, func(string) stateplugins.HostContext { return nil }); err != nil {
		t.Fatalf("reactivate: %v", err)
	}
	if !plug.AllowToolForSession(mainSum.ID, domain.HelpToolName) {
		t.Fatalf("插件重新启用后应恢复暴露 ui_help")
	}
}

func TestNativeUISettingsZeroRebuildThemeAndLocaleSwitch(t *testing.T) {
	plug := New(&state.App{})
	darkSig := ui.NewSignal(false)
	mounts := 0
	mZH := locales.In("zh-Hans")

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: theme.AccentBlue, Contrast: 0.5}
		})
		theme.Bind(res)
		mounts++
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			plug.BuildSettingsBody(mZH)
		})
	}, 640, 240)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	if !tt.HasText(mZH.RichUiSettingsSummary()) {
		t.Fatalf("expected Chinese summary, texts=%v", tt.Texts())
	}
	darkSig.Set(true)
	tt.Advance(60 * time.Millisecond)
	tt.Advance(240 * time.Millisecond)
	tt.SetLocale("en")
	tt.Frame()

	if mounts != 1 {
		t.Fatalf("expected zero rebuild on theme/locale switch, mounts=%d", mounts)
	}
	if !tt.HasText(locales.In("en").RichUiSettingsSummary()) {
		t.Fatalf("expected English summary after locale switch, texts=%v", tt.Texts())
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
