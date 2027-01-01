package mentions

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/infra/locales"
)

func TestAggregatorNativeFirstExternalOrderAndOverflowClip(t *testing.T) {
	extItems := make([]stateplugins.MentionItem, 0, 32)
	extItems = append(extItems, stateplugins.MentionItem{
		ID: "z1", Title: "@zeta-doc", InsertText: "@zeta-doc", Category: "Zeta", Priority: 20,
	})
	for i := range 30 {
		extItems = append(extItems, stateplugins.MentionItem{
			ID:         fmt.Sprintf("a-%02d", i),
			Title:      fmt.Sprintf("@alpha-issue-%02d", i),
			InsertText: fmt.Sprintf("@alpha-issue-%02d", i),
			Category:   "Alpha",
			Priority:   5,
		})
	}

	agg := NewAggregator(Config{
		NativeRoles: func(string) []subagent.RoleSpec {
			return []subagent.RoleSpec{
				{RoleDraft: subagent.RoleDraft{Name: "explore", Label: "Explore", Description: "Search code"}, Source: subagent.RoleBuiltin},
				{RoleDraft: subagent.RoleDraft{Name: "plan", Label: "Plan", Description: "Plan changes"}, Source: subagent.RoleBuiltin},
			}
		},
		ExternalSnapshot: func(_ stateplugins.MentionQuery, _ locales.Messages) []stateplugins.MentionItem {
			return extItems
		},
	})
	defer agg.Close()

	res := agg.Query(Query{SessionID: "s1", CWD: "/repo", Query: ""}, locales.In("zh-Hans"))
	if len(res.Sections) != 3 {
		t.Fatalf("expected 3 sections (subagents, alpha, zeta), got %d: %+v", len(res.Sections), res.Sections)
	}
	if res.Sections[0].Kind != SectionSubagents {
		t.Fatalf("native section must come first: %+v", res.Sections)
	}
	if len(res.Sections[0].Items) != 2 || res.Sections[0].Items[0].Insert != "@explore" || res.Sections[0].Items[1].Insert != "@plan" {
		t.Fatalf("unexpected native roles: %+v", res.Sections[0].Items)
	}
	if res.Sections[1].Title != "Alpha" || res.Sections[2].Title != "Zeta" {
		t.Fatalf("external sections must follow priority order (5 < 20), got %q then %q",
			res.Sections[1].Title, res.Sections[2].Title)
	}
	if len(res.Sections[1].Items) != defaultMaxExtItems {
		t.Fatalf("external section overflow must clip to %d items, got %d", defaultMaxExtItems, len(res.Sections[1].Items))
	}
	if len(res.Sections[2].Items) != 1 || res.Sections[2].Items[0].Insert != "@zeta-doc" {
		t.Fatalf("unexpected zeta items: %+v", res.Sections[2].Items)
	}
}

func TestAggregatorInvalidateBumpsRevisionAndCloseSilencesQuery(t *testing.T) {
	agg := NewAggregator(Config{
		NativeRoles: func(string) []subagent.RoleSpec {
			return []subagent.RoleSpec{{RoleDraft: subagent.RoleDraft{Name: "explore"}, Source: subagent.RoleBuiltin}}
		},
	})
	if rev := agg.Revision(); rev != 0 {
		t.Fatalf("expected initial revision 0, got %d", rev)
	}
	agg.Invalidate()
	if rev := agg.Revision(); rev != 1 {
		t.Fatalf("expected revision 1 after Invalidate, got %d", rev)
	}
	agg.Close()
	if res := agg.Query(Query{SessionID: "s1"}, locales.In("en")); len(res.Sections) != 0 || len(res.Items) != 0 {
		t.Fatalf("closed aggregator must return empty result, got %+v", res)
	}
}

func TestNavigatorCrossSectionKeyboardAndIMEYield(t *testing.T) {
	agg := NewAggregator(Config{
		NativeRoles: func(string) []subagent.RoleSpec {
			return []subagent.RoleSpec{
				{RoleDraft: subagent.RoleDraft{Name: "explore", Label: "Explore"}, Source: subagent.RoleBuiltin},
				{RoleDraft: subagent.RoleDraft{Name: "plan", Label: "Plan"}, Source: subagent.RoleBuiltin},
			}
		},
		ExternalSnapshot: func(_ stateplugins.MentionQuery, _ locales.Messages) []stateplugins.MentionItem {
			return []stateplugins.MentionItem{{ID: "ext-1", Title: "@linear-123", InsertText: "@linear-123", Category: "Linear"}}
		},
	})
	defer agg.Close()

	res := agg.Query(Query{SessionID: "s1"}, locales.In("en"))
	if len(res.Items) != 3 {
		t.Fatalf("expected 3 items across native roles + external, got %d", len(res.Items))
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

	// Traverse down across subagent -> subagent -> external -> wrap back to subagent.
	nav.HandleKey(ui.KeyDown, 0, false)
	if nav.Selected().Insert != "@plan" {
		t.Fatalf("expected second native role at index 1, got %+v", nav.Selected())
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
