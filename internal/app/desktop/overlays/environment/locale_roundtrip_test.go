// locale_roundtrip_test.go 验证注册制环境卡片各分节在中文→英文→中文热切换时零重建原位更新。
package registry

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/environment"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// TestRegistryLocaleRoundTrip 验证环境卡片后台任务、定时任务与项目脚本分节中英双语热切零重建原位更新。
func TestRegistryLocaleRoundTrip(t *testing.T) {
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	reg := NewDefaultRegistry()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	envSt := &environment.State{}
	rt := &environment.RuntimeState{}
	ctx := ProviderContext{
		Messages: zh,
		Now:      now,
		EnvState: envSt,
		Runtime:  rt,
		Host: environment.Host{
			ContextHost: environment.ContextHost{
				SessionID:  "s-locale-env",
				CWD:        "/repo/plume",
				HasProject: true,
				Reduced:    true,
				Prefs:      func() environment.Prefs { return environment.Prefs{Open: true} },
			},
		},
		Jobs: JobsContext{Items: []bgjobs.JobSnapshot{
			{ID: "j1", Kind: bgjobs.KindCommand, Command: "pnpm dev", Status: bgjobs.StatusRunning, StartedAt: now.Add(-time.Minute)},
		}},
		Wakeups: []wakeups.Entry{
			{ID: "w1", Kind: wakeups.KindWakeup, Reason: "health check", CreatedAt: now.Add(-time.Minute), NextAt: now.Add(2 * time.Minute)},
		},
		Subagents: []SubagentItem{
			{TaskID: "t1", Agent: "verifier", Title: "check diff", Running: true},
		},
		CompactionCount: 2,
	}

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		theme.Bind(theme.StaticReader(pal))
		secs := reg.BuildCard(ctx, 420)
		reg.BuildOverlays(ctx, secs)
	}, 480, 680)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()
	for _, want := range []string{zh.EnvRegSectionJobs(), zh.EnvRegSectionWakeups(), zh.EnvRegSectionSubagents(), zh.EnvRegCompactionCount(2), zh.EnvRegAddProjectScript()} {
		if !tt.HasText(want) {
			t.Fatalf("初始中文环境卡片缺少分节 %q，texts=%v", want, tt.Texts())
		}
	}

	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切换英文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{en.EnvRegSectionJobs(), en.EnvRegSectionWakeups(), en.EnvRegSectionSubagents(), en.EnvRegCompactionCount(2), en.EnvRegAddProjectScript()} {
		if !tt.HasText(want) {
			t.Fatalf("切换英文后环境卡片未原位更新 %q，texts=%v", want, tt.Texts())
		}
	}
	for _, stale := range []string{zh.EnvRegSectionJobs(), zh.EnvRegSectionWakeups(), zh.EnvRegSectionSubagents(), zh.EnvRegCompactionCount(2)} {
		if tt.HasText(stale) {
			t.Fatalf("切换英文后环境卡片残留中文 %q，texts=%v", stale, tt.Texts())
		}
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切回中文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{zh.EnvRegSectionJobs(), zh.EnvRegSectionWakeups(), zh.EnvRegSectionSubagents(), zh.EnvRegCompactionCount(2), zh.EnvRegAddProjectScript()} {
		if !tt.HasText(want) {
			t.Fatalf("切回中文后环境卡片未恢复 %q，texts=%v", want, tt.Texts())
		}
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}
