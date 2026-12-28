package mentions

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/infra/locales"
)

func TestAggregatorNativeFirstAndExternalCatalogOrder(t *testing.T) {
	updated := make(chan struct{}, 4)
	agg := NewAggregator(Config{
		Debounce:     10 * time.Millisecond,
		QueryTimeout: time.Second,
		OnUpdate: func() {
			select {
			case updated <- struct{}{}:
			default:
			}
		},
		NativeRoles: func(string) []subagent.RoleSpec {
			return []subagent.RoleSpec{
				{RoleDraft: subagent.RoleDraft{Name: "explore", Label: "Explore", Description: "Search code"}, Source: subagent.RoleBuiltin},
				{RoleDraft: subagent.RoleDraft{Name: "plan", Label: "Plan", Description: "Plan changes"}, Source: subagent.RoleBuiltin},
			}
		},
		Files: func(string, string) []FileCandidate {
			return []FileCandidate{
				{Rel: "internal/app/main.go", Abs: "/repo/internal/app/main.go", Touched: true},
				{Rel: "docs", Abs: "/repo/docs", IsDir: true},
			}
		},
		Providers: func() []ExternalProvider {
			return []ExternalProvider{
				{
					PluginID: "com.acme.zeta",
					Title:    "Zeta",
					Order:    20,
					Query: func(_ context.Context, _ Query) ([]stateplugins.MentionItem, error) {
						return []stateplugins.MentionItem{{ID: "z1", Title: "@zeta-doc", InsertText: "@zeta-doc"}}, nil
					},
				},
				{
					PluginID: "com.acme.alpha",
					Title:    "Alpha",
					Order:    5,
					Query: func(_ context.Context, _ Query) ([]stateplugins.MentionItem, error) {
						return []stateplugins.MentionItem{{ID: "a1", Title: "@alpha-issue", InsertText: "@alpha-issue"}}, nil
					},
				},
				{
					PluginID: "com.acme.broken",
					Title:    "Broken",
					Order:    1,
					Query: func(_ context.Context, _ Query) ([]stateplugins.MentionItem, error) {
						return nil, errors.New("provider timeout")
					},
				},
			}
		},
	})
	defer agg.Close()

	m := locales.In("zh-Hans")
	first := agg.Query(Query{SessionID: "s1", CWD: "/repo", Query: ""}, m)
	if !first.ExternalPending {
		t.Fatalf("expected ExternalPending=true on cold cache")
	}
	if len(first.Sections) != 2 || first.Sections[0].Kind != SectionSubagents || first.Sections[1].Kind != SectionFiles {
		t.Fatalf("expected native subagents then files on first query, got %+v", first.Sections)
	}
	// Disabled role "review" must be excluded.
	if len(first.Sections[0].Items) != 2 || first.Sections[0].Items[0].Insert != "@explore" || first.Sections[0].Items[1].Insert != "@plan" {
		t.Fatalf("unexpected native roles: %+v", first.Sections[0].Items)
	}
	if first.Sections[1].Items[0].Insert != "@internal/app/main.go" || first.Sections[1].Items[1].Insert != "@docs/" {
		t.Fatalf("unexpected file items ordering: %+v", first.Sections[1].Items)
	}

	select {
	case <-updated:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for debounced external mention update")
	}
	if agg.Revision() == 0 {
		t.Fatal("expected Revision to increment after external mention hydration")
	}

	second := agg.Query(Query{SessionID: "s1", CWD: "/repo", Query: ""}, m)
	if second.ExternalPending {
		t.Fatal("expected ExternalPending=false on warm cache")
	}
	if len(second.Sections) != 4 {
		t.Fatalf("expected 4 sections (subagents, files, alpha, zeta), got %d: %+v", len(second.Sections), second.Sections)
	}
	if second.Sections[0].Kind != SectionSubagents || second.Sections[1].Kind != SectionFiles {
		t.Fatalf("native sections must come first: %+v", second.Sections)
	}
	if second.Sections[2].PluginID != "com.acme.alpha" || second.Sections[3].PluginID != "com.acme.zeta" {
		t.Fatalf("external sections must follow catalog order (5 < 20), got %q then %q",
			second.Sections[2].PluginID, second.Sections[3].PluginID)
	}
}

func TestAggregatorDebounceAndStaleDiscardOnInvalidate(t *testing.T) {
	var calls atomic.Int32
	gate := make(chan struct{})
	done := make(chan struct{}, 4)

	agg := NewAggregator(Config{
		Debounce:     25 * time.Millisecond,
		QueryTimeout: time.Second,
		OnUpdate: func() {
			select {
			case done <- struct{}{}:
			default:
			}
		},
		Providers: func() []ExternalProvider {
			return []ExternalProvider{{
				PluginID: "com.acme.ext",
				Title:    "Ext",
				Order:    10,
				Query: func(_ context.Context, q Query) ([]stateplugins.MentionItem, error) {
					calls.Add(1)
					if q.Query == "stale" {
						<-gate
					}
					return []stateplugins.MentionItem{{ID: q.Query, Title: "@" + q.Query, InsertText: "@" + q.Query}}, nil
				},
			}}
		},
	})
	defer agg.Close()

	m := locales.In("en")
	// Rapid typing within debounce window should only invoke the final query.
	agg.Query(Query{SessionID: "s1", Query: "a"}, m)
	agg.Query(Query{SessionID: "s1", Query: "ab"}, m)
	agg.Query(Query{SessionID: "s1", Query: "abc"}, m)

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("expected debounced query completion")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected rapid queries to debounce into 1 provider call, got %d", got)
	}
	res := agg.Query(Query{SessionID: "s1", Query: "abc"}, m)
	if len(res.Items) != 1 || res.Items[0].Insert != "@abc" {
		t.Fatalf("expected final debounced item @abc, got %+v", res.Items)
	}

	// Start a slow query and invalidate before it completes; stale response must be discarded.
	agg.Query(Query{SessionID: "s1", Query: "stale"}, m)
	time.Sleep(40 * time.Millisecond)
	revBefore := agg.Revision()
	agg.Invalidate()
	close(gate)
	time.Sleep(30 * time.Millisecond)

	if agg.Revision() != revBefore+1 {
		t.Fatalf("stale external reply must not bump revision past Invalidate (%d vs %d)", agg.Revision(), revBefore+1)
	}
	after := agg.Query(Query{SessionID: "s1", Query: "stale"}, m)
	if len(after.Items) != 0 {
		t.Fatalf("expected invalidated stale cache to be empty before new fetch, got %+v", after.Items)
	}
}

func TestNavigatorCrossSectionKeyboardAndIMEYield(t *testing.T) {
	agg := NewAggregator(Config{
		NativeRoles: func(string) []subagent.RoleSpec {
			return []subagent.RoleSpec{{RoleDraft: subagent.RoleDraft{Name: "explore", Label: "Explore"}, Source: subagent.RoleBuiltin}}
		},
		Files: func(string, string) []FileCandidate {
			return []FileCandidate{{Rel: "README.md"}}
		},
		ExternalSnapshot: func(_ stateplugins.MentionQuery, _ locales.Messages) []stateplugins.MentionItem {
			return []stateplugins.MentionItem{{ID: "ext-1", Title: "@linear-123", InsertText: "@linear-123", Category: "Linear"}}
		},
	})
	defer agg.Close()

	res := agg.Query(Query{SessionID: "s1"}, locales.In("en"))
	if len(res.Items) != 3 {
		t.Fatalf("expected 3 items across native role + file + external, got %d", len(res.Items))
	}

	nav := NewNavigator()
	nav.Sync(res.Items, true, true)
	if nav.Active() != 0 || nav.Selected().Insert != "@explore" {
		t.Fatalf("expected initial selection on native role @explore, got %+v", nav.Selected())
	}

	// IME composing must yield all keys.
	if act := nav.HandleKey(ui.KeyEnter, 0, true); act.Handled || act.Accepted != nil {
		t.Fatalf("IME composing must not handle Enter: %+v", act)
	}

	// Traverse down across subagent -> file -> external -> wrap back to subagent.
	nav.HandleKey(ui.KeyDown, 0, false)
	if nav.Selected().Insert != "@README.md" {
		t.Fatalf("expected file item at index 1, got %+v", nav.Selected())
	}
	nav.HandleKey(ui.KeyDown, 0, false)
	if nav.Selected().Insert != "@linear-123" {
		t.Fatalf("expected external item at index 2, got %+v", nav.Selected())
	}
	nav.HandleKey(ui.KeyDown, 0, false)
	if nav.Active() != 0 {
		t.Fatalf("expected wrap around to 0, got %d", nav.Active())
	}
	nav.HandleKey(ui.KeyUp, 0, false)
	if nav.Active() != 2 {
		t.Fatalf("expected Up from 0 to wrap to 2, got %d", nav.Active())
	}

	act := nav.HandleKey(ui.KeyTab, 0, false)
	if !act.Handled || act.Accepted == nil || act.Accepted.Insert != "@linear-123" || nav.Open() {
		t.Fatalf("expected Tab to accept @linear-123 and close nav, got %+v", act)
	}

	nav.Sync(res.Items, true, false)
	esc := nav.HandleKey(ui.KeyEscape, 0, false)
	if !esc.Handled || !esc.Dismissed || nav.Open() {
		t.Fatalf("expected Escape to dismiss nav, got %+v", esc)
	}
}
