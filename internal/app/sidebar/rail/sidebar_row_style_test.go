package rail

import (
	"context"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type stubRowStylePlugin struct {
	enabled      bool
	trailingHits int
}

func (p *stubRowStylePlugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             "plume.test-row-style",
		Version:        "1.0.0",
		DefaultEnabled: true,
		CanDisable:     true,
	}
}
func (p *stubRowStylePlugin) Activate(stateplugins.HostContext) error { p.enabled = true; return nil }
func (p *stubRowStylePlugin) Deactivate(context.Context) error        { p.enabled = false; return nil }

func (p *stubRowStylePlugin) DecorateSidebarRow(req stateplugins.SidebarRowStyleReq, _ locales.Messages) stateplugins.SidebarRowDecoration {
	if !p.enabled {
		return stateplugins.SidebarRowDecoration{}
	}
	pal := theme.Peek()
	switch req.Status {
	case stateplugins.SidebarRowRunning:
		return stateplugins.SidebarRowDecoration{
			Active:            true,
			HasBackground:     true,
			Background:        pal.Accent.Alpha(0.14),
			BorderColor:       pal.Accent.Alpha(0.45),
			BorderWidth:       1,
			Radius:            pal.RBtn,
			HideLeadingStatus: true,
			HideUpdatedAt:     true,
			Pill: &stateplugins.SidebarRowPill{
				Text:        "00:45",
				TextColor:   pal.Accent,
				BgColor:     pal.Accent.Alpha(0.16),
				BorderColor: pal.Accent.Alpha(0.48),
				Mono:        true,
			},
			TrailingWidget: func(_ bool) {
				p.trailingHits++
				ui.Box().Key("test-trailing-"+req.SessionID).Style(s.Width(14), s.Height(14), s.NoShrink(true))
			},
			RefreshAfter: time.Second,
		}
	case stateplugins.SidebarRowDone:
		return stateplugins.SidebarRowDecoration{
			Active:            true,
			HasBackground:     true,
			Background:        pal.Ok.Alpha(0.14),
			BorderColor:       pal.Ok.Alpha(0.45),
			BorderWidth:       1,
			Radius:            pal.RBtn,
			HideLeadingStatus: true,
			HideUpdatedAt:     true,
			Pill: &stateplugins.SidebarRowPill{
				Text:        "02:27",
				Icon:        icons.Check,
				TextColor:   pal.Ok,
				BgColor:     pal.Ok.Alpha(0.16),
				BorderColor: pal.Ok.Alpha(0.50),
				Mono:        true,
			},
		}
	default:
		return stateplugins.SidebarRowDecoration{}
	}
}

func TestSidebarRowStyleDecoratorRenderHoverAndHotDisable(t *testing.T) {
	reg := stateplugins.NewRegistry()
	stub := &stubRowStylePlugin{enabled: true}
	if err := reg.Register(stub); err != nil {
		t.Fatal(err)
	}
	reg.ConfigureEnabled(func(string, bool) bool { return true })

	now := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)
	a := &state.App{
		Sessions: []session.Summary{
			{ID: "s-run", Title: "运行中任务", MessageCount: 1, UpdatedAt: now.Add(-5 * time.Minute).UnixMilli()},
			{ID: "s-done", Title: "已完成任务", MessageCount: 1, UpdatedAt: now.Add(-10 * time.Minute).UnixMilli()},
			{ID: "s-idle", Title: "普通空闲会话", MessageCount: 1, UpdatedAt: now.Add(-20 * time.Minute).UnixMilli()},
		},
		Views: map[string]*state.SessionView{
			"s-run": {Id: "s-run", Cancel: func() {}},
		},
		CurrentID:   "s-idle",
		SessionList: sidebarsess.NewSessionListState(),
		RT:          &state.Runtime{Ext: &state.ExtensionHub{Plugins: reg}},
	}
	a.SessionList.Activity["s-done"] = state.ActivityDone

	h := &Host{
		Sessions: &sidebarsess.Host{
			HasPendingApprovalForSession: func(string) bool { return false },
			HasAnyOverlayOpen:            func() bool { return false },
		},
		IsSessionHighlightedInSidebar: func(sid string) bool { return sid == a.CurrentID },
	}
	nodes := []state.SessionTreeNode{
		{Summary: a.Sessions[0]},
		{Summary: a.Sessions[1]},
		{Summary: a.Sessions[2]},
	}
	pal := kit.PlumePalette(true, state.AccentPresets[0].Color, 0.5)
	tester := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Box().Style(s.Width(280), s.Height(320), s.Padding(8)).Children(func() {
				BuildSessionTreeNodes(a, h, "sess-", "", nodes, []string{"s-run", "s-done", "s-idle"}, false, now)
			})
		})
	}, 320, 360)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	// 1. 运行中与已完成行渲染插件计时胶囊及尾部组件，普通空闲行保留相对时间。
	if !tester.HasText("00:45") || !tester.HasText("02:27") {
		t.Fatalf("应渲染插件提供的 00:45 与 02:27 胶囊，实际文本=%q", tester.Texts())
	}
	if stub.trailingHits == 0 {
		t.Fatal("运行中行应调用 TrailingWidget 绘制尾部四点组件")
	}

	// 2. 悬停在运行中会话行上时，胶囊自动隐藏让位给原生操作按钮，移开后恢复。
	runRect, ok := tester.Find("运行中任务")
	if !ok {
		t.Fatal("未找到运行中任务行")
	}
	tester.MoveTo(ui.Point{X: runRect.X + runRect.W/2, Y: runRect.Y + runRect.H/2})
	tester.Frame()
	if tester.HasText("00:45") {
		t.Fatalf("悬停展示三按钮时应隐藏运行胶囊避免叠字，实际文本=%q", tester.Texts())
	}
	tester.MoveTo(ui.Point{X: 310, Y: 350})
	tester.Frame()
	if !tester.HasText("00:45") {
		t.Fatalf("移开悬停后应恢复显示运行胶囊 00:45，实际文本=%q", tester.Texts())
	}

	// 3. 热停用插件后立即回退原生样式，零残留胶囊。
	if err := reg.SetEnabled("plume.test-row-style", false, nil); err != nil {
		t.Fatalf("停用插件失败: %v", err)
	}
	a.Signals.Notify(kit.DomainPlugins)
	tester.Frame()
	if tester.HasText("00:45") || tester.HasText("02:27") {
		t.Fatalf("热停用后不应再渲染插件胶囊，实际文本=%q", tester.Texts())
	}
	assertCleanRailSignals(t, tester)
}
