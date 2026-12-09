package cards

import (
	"encoding/json"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/ui/tokens/theme"
)

func TestBuildToolMediaStripExcludesPluginHandledImages(t *testing.T) {
	genDetails, _ := json.Marshal(map[string]any{
		"records": []map[string]any{{"mediaPath": "gen-abc123.png"}},
		"paths":   []string{"gen-abc123.png"},
	})
	handledCall := &state.ToolCallEntry{
		Id:      "call-img-gen",
		Name:    "image_generate",
		Done:    true,
		Details: genDetails,
	}
	normalCall := &state.ToolCallEntry{
		Id:   "call-read",
		Name: "read",
		Done: true,
	}
	view := &state.SessionView{
		Messages: []*state.ChatMessage{{
			ToolCalls: []*state.ToolCallEntry{normalCall, handledCall},
			ToolImages: []llm.Content{
				{Type: "image", Name: "gen-abc123.png", Path: "gen-abc123.png", MediaType: "image/png"},
				{Type: "image", Name: "screenshot-other.png", Path: "screenshot-other.png", MediaType: "image/png"},
			},
		}},
	}
	app := &state.App{}
	pal := theme.Compute(false, s.RGB(59, 130, 246), 0.6)

	tester := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Column().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				BuildToolMediaStripForGroupExcluding(
					app,
					nil,
					view,
					nil,
					"s1",
					"grp-1",
					[]state.ToolGroupMember{{Call: normalCall}},
					[]state.ToolGroupMember{{Call: handledCall}},
				)
			})
		})
	}, 480, 240)
	tester.Frame()

	_, handledRendered := tester.Find("gen-abc123.png")
	_, nonHandledRendered := tester.Find("screenshot-other.png")
	if handledRendered {
		t.Fatalf("plugin-handled image_generate result must not render duplicate 76x76 thumbnail strip; texts=%q", tester.Texts())
	}
	if !nonHandledRendered {
		t.Fatalf("non-plugin tool image should still render in tool media strip; texts=%q", tester.Texts())
	}
	assertCleanReactive(t, tester)
}
