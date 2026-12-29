package cards

import (
	"encoding/json"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/llm"
	"plume/internal/ui/tokens/theme"
)

func TestBuildToolMediaStripExcludesPluginHandledImages(t *testing.T) {
	genDetails, _ := json.Marshal(map[string]any{
		"mediaRefs": []string{"media://_imagegen/gen-v2-ref.png"},
		"items":     []map[string]any{{"mediaRef": "media://_imagegen/gen-v2-item.png"}},
	})
	handledCall := &statetranscript.ToolCallEntry{
		Id:      "call-img-gen",
		Name:    "plume.image/image_generate",
		Done:    true,
		Details: genDetails,
	}
	normalCall := &statetranscript.ToolCallEntry{
		Id:   "call-read",
		Name: "read",
		Done: true,
	}
	view := &state.SessionView{
		Messages: []*statetranscript.ChatMessage{{
			ToolCalls: []*statetranscript.ToolCallEntry{normalCall, handledCall},
			ToolImages: []llm.Content{
				{Type: "image", Name: "gen-v2-ref.png", Path: "gen-v2-ref.png", MediaType: "image/png"},
				{Type: "image", Name: "gen-v2-item.png", Path: "gen-v2-item.png", MediaType: "image/png"},
				{Type: "image", Name: "screenshot-other.png", Path: "screenshot-other.png", MediaType: "image/png"},
			},
		}},
	}
	app := &state.App{}
	pal := theme.Compute(false, s.RGB(59, 130, 246), 0.6)

	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildToolMediaStripForGroupExcluding(
				app,
				nil,
				view,
				nil,
				"s1",
				"grp-1",
				[]statetranscript.ToolGroupMember{{Call: normalCall}},
				[]statetranscript.ToolGroupMember{{Call: handledCall}},
			)
		})
	}, 480, 240)
	tester.Frame()

	_, v2RefRendered := tester.Find("gen-v2-ref.png")
	_, v2ItemRendered := tester.Find("gen-v2-item.png")
	_, nonHandledRendered := tester.Find("screenshot-other.png")
	if v2RefRendered || v2ItemRendered {
		t.Fatalf("plugin-handled image_generate result must not render duplicate 76x76 thumbnail strip; texts=%q", tester.Texts())
	}
	if !nonHandledRendered {
		t.Fatalf("non-plugin tool image should still render in tool media strip; texts=%q", tester.Texts())
	}
	assertCleanReactive(t, tester)
}
