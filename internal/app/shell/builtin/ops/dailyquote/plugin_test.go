package dailyquote

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	domain "plume/internal/plugin/builtin/ops/dailyquote"
)

func TestDailyQuotePluginLifecycleAndWelcomeContributor(t *testing.T) {
	var repaints atomic.Int32
	repainted := make(chan struct{}, 2)
	app := &state.App{
		RT: state.NewRuntime(state.RuntimeOptions{
			Dispatch: func(fn func()) {
				repaints.Add(1)
				if fn != nil {
					fn()
				}
				select {
				case repainted <- struct{}{}:
				default:
				}
			},
		}),
	}
	t.Cleanup(func() { app.RT.Close(0, nil, nil) })
	plg := New(app)
	plg.SetOptionsForTest(domain.Options{
		Fetcher: func(context.Context, string) (string, error) {
			return "Simplicity is craft.", nil
		},
	})

	reg := stateplugins.NewRegistry()
	if err := reg.Register(plg); err != nil {
		t.Fatalf("register plugin: %v", err)
	}
	if err := reg.ActivateAll(nil); err != nil {
		t.Fatalf("activate plugin: %v", err)
	}
	wc := reg.ActiveWelcomeLineContributor()
	if wc == nil {
		t.Fatal("expected ActiveWelcomeLineContributor non-nil")
	}
	if txt, ready := wc.CurrentWelcomeLine("en"); ready || txt != "" {
		t.Fatalf("expected initial placeholder before refresh, got ready=%v txt=%q", ready, txt)
	}

	wc.RefreshWelcomeLine(context.Background(), "en")
	select {
	case <-repainted:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for quote repaint")
	}
	if txt, ready := wc.CurrentWelcomeLine("en"); !ready || txt != "Simplicity is craft." {
		t.Fatalf("unexpected quote ready=%v txt=%q", ready, txt)
	}
	if repaints.Load() == 0 {
		t.Fatal("expected repaint requested after quote refresh")
	}

	// 热停用后不再接管欢迎页副标题
	if err := reg.SetEnabled(domain.PluginID, false, nil); err != nil {
		t.Fatalf("disable plugin: %v", err)
	}
	if reg.ActiveWelcomeLineContributor() != nil {
		t.Fatal("expected nil ActiveWelcomeLineContributor after disable")
	}
}
