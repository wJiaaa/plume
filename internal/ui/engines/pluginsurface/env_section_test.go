package pluginsurface

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func TestEnvSectionScopesAndMeta(t *testing.T) {
	st := NewState(nil)
	st.SetSurfaces([]Surface{
		{
			Owner: "plugin.global", Generation: "g1", SurfaceID: "global-1", Revision: 1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion, Slot: uischema.SlotEnvSection, ID: "global-1",
				Title: "全局状态", Subtitle: "ready", Priority: 5,
			},
		},
		{
			Owner: "plume.spawn-session", Generation: "g1", SurfaceID: "session:sess-a:started-sessions", SessionID: "sess-a", Revision: 1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion, Slot: uischema.SlotEnvSection, ID: "started-sessions",
				Title: "关联会话", Badge: "2", Priority: 40, Icon: "message-square-plus",
				Nodes: []uischema.Node{{
					Kind: uischema.NodeStack, Gap: 2,
					Children: []uischema.Node{
						{
							Kind: uischema.NodeRow, Gap: 6, Align: "center",
							Children: []uischema.Node{
								{Kind: uischema.NodeText, Text: "任务 A"},
								{Kind: uischema.NodeBadge, Text: "进行中", Tone: uischema.ToneInfo},
								{Kind: uischema.NodeButton, ID: "open_session_0", Label: "打开会话", Style: uischema.StyleGhost, RequiresGesture: true},
							},
						},
						{
							Kind: uischema.NodeRow, Gap: 6, Align: "center",
							Children: []uischema.Node{
								{Kind: uischema.NodeText, Text: "任务 B"},
								{Kind: uischema.NodeBadge, Text: "已开始", Tone: uischema.ToneNeutral},
								{Kind: uischema.NodeButton, ID: "open_session_1", Label: "打开会话", Style: uischema.StyleGhost, RequiresGesture: true},
							},
						},
					},
				}},
			},
		},
		{
			Owner: "plume.spawn-session", Generation: "g1", SurfaceID: "session:sess-b:started-sessions", SessionID: "sess-b", Revision: 1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion, Slot: uischema.SlotEnvSection, ID: "started-sessions",
				Title: "关联会话", Priority: 40, Icon: "message-square-plus", Disabled: true,
			},
		},
	})

	globals, bySession := st.EnvSectionScopes()
	if len(globals) != 1 || globals[0].Document.ID != "global-1" {
		t.Fatalf("unexpected global env sections: %+v", globals)
	}
	if len(bySession["sess-a"]) != 2 || bySession["sess-a"][1].SessionID != "sess-a" {
		t.Fatalf("unexpected sess-a scoped env sections: %+v", bySession["sess-a"])
	}
	if len(bySession["sess-b"]) != 2 || bySession["sess-b"][1].SessionID != "sess-b" {
		t.Fatalf("unexpected sess-b scoped env sections: %+v", bySession["sess-b"])
	}

	countA, runningA, hasA := EnvSectionMeta(bySession["sess-a"][1].Document)
	if countA != 2 || !runningA || !hasA {
		t.Fatalf("EnvSectionMeta(sess-a) = (%d, %v, %v), want (2, true, true)", countA, runningA, hasA)
	}
	countB, runningB, hasB := EnvSectionMeta(bySession["sess-b"][1].Document)
	if countB != 0 || runningB || hasB {
		t.Fatalf("EnvSectionMeta(disabled empty) = (%d, %v, %v), want (0, false, false)", countB, runningB, hasB)
	}
}

func TestBuildEnvSectionBodyCompactRowInteractionAndGenericFallback(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			var submitted []recordedSubmission
			st := NewState(func(owner, generation, surfaceID, sessionID string, ev uischema.ActionEvent) error {
				submitted = append(submitted, recordedSubmission{
					owner: owner, gen: generation, surfaceID: surfaceID, sessionID: sessionID, ev: ev,
				})
				return nil
			})
			attachTestGestureIssuer(st)

			compactSurf := Surface{
				Owner: "plume.spawn-session", OwnerName: "开新会话与移交", Generation: "g1",
				SurfaceID: "session:sess-parent:started-sessions", SessionID: "sess-parent", Revision: 1,
				Document: uischema.Document{
					SchemaVersion: uischema.SchemaVersion, Slot: uischema.SlotEnvSection, ID: "started-sessions",
					Title: "关联会话", Badge: "1", Position: uischema.EnvPositionAfterTools, Priority: 40,
					Icon: "message-square-plus",
					Nodes: []uischema.Node{{
						Kind: uischema.NodeStack, Gap: 2,
						Children: []uischema.Node{{
							Kind: uischema.NodeRow, Gap: 6, Align: "center",
							Children: []uischema.Node{
								{Kind: uischema.NodeText, Text: "Run R3 technical review", Tooltip: "Run R3 technical review · feat/routing"},
								{Kind: uischema.NodeBadge, Text: "已开始", Tone: uischema.ToneNeutral},
								{Kind: uischema.NodeButton, ID: "open_session_0", Label: "打开会话", Icon: "arrow-up-right", Style: uischema.StyleGhost, RequiresGesture: true},
							},
						}},
					}},
				},
			}
			genericSurf := Surface{
				Owner: "com.acme.diag", OwnerName: "诊断插件", Generation: "g1",
				SurfaceID: "diag-env", Revision: 1,
				Document: uischema.Document{
					SchemaVersion: uischema.SchemaVersion, Slot: uischema.SlotEnvSection, ID: "diag-env",
					Title: "运行状态", Subtitle: "实时连接正常",
					Nodes: []uischema.Node{
						{Kind: uischema.NodeText, Text: "延迟 12ms"},
					},
				},
			}
			st.SetSurfaces([]Surface{compactSurf, genericSurf})

			tt := ui.NewTester(func() {
				theme.Bind(theme.StaticReader(testPalette(dark)))
				ui.Column().Style(s.Width(280), s.Padding(theme.Space6), s.Gap(theme.Space8)).Children(func() {
					st.BuildEnvSectionBody(compactSurf)
					st.BuildEnvSectionBody(genericSurf)
				})
			}, 320, 260)
			tt.Frame()

			// 紧凑行不应出现二级插件来源头、重复分区标题或独立「打开会话」按钮文字。
			for _, forbidden := range []string{"Plugin · 开新会话与移交", "Plugin · 诊断插件", "关联会话", "打开会话", "运行状态"} {
				if tt.HasText(forbidden) {
					t.Fatalf("borderless env section body must not render nested card chrome %q, texts=%q", forbidden, tt.Texts())
				}
			}
			for _, want := range []string{"Run R3 technical review", "已开始", "实时连接正常", "延迟 12ms"} {
				if !tt.HasText(want) {
					t.Fatalf("missing expected compact env text %q, texts=%q", want, tt.Texts())
				}
			}

			// 整行点击直接触发 open_session_0 并携带真实手势令牌与父会话作用域。
			if err := tt.Click("Run R3 technical review"); err != nil {
				t.Fatalf("click compact env row failed: %v", err)
			}
			if len(submitted) != 1 {
				t.Fatalf("expected 1 submitted action, got %d", len(submitted))
			}
			got := submitted[0]
			if got.owner != "plume.spawn-session" || got.sessionID != "sess-parent" ||
				got.surfaceID != "session:sess-parent:started-sessions" ||
				got.ev.ActionID != "open_session_0" || got.ev.GestureToken != "host-gesture-open_session_0" {
				t.Fatalf("unexpected compact env row submission: %+v", got)
			}
			assertCleanReactive(t, tt)
		})
	}
}
