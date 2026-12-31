// nativeui_redraw_flow_test.go 用真内核、真界面加假模型，走完「画错 → 同一回合自动重画 → 原位换上」，内置对话与外部引擎各一遍。
package shell

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	turnengine "plume/internal/plugin/engine"
	"plume/internal/plugin/runtime/extproviders"
)

const (
	redrawAsk   = "刚才那部分没画出来，重新画一下"
	redrawIntro = "先给你看一个交互式的李萨如曲线。"
	redrawBad   = redrawIntro + "\n\n```ui\n<State a={3} b={4}/>\n<Card title=\"李萨如曲线 · Lissajous\">\n<Figure label=\"双向简谐振动合成\" x={[-1.3,1.3]} y={[-1.3,1.3]}>\n<Each items={range(0,720)} as=\"i\"><Line from={[sin(rad(a*i)),sin(rad(b*i))]} to={[sin(rad(a*(i+1))),sin(rad(b*(i+1)))]}/></Each>\n</Figure>\n<Slider name=\"a\" label=\"水平振动频率\" min={1} max={8}/>\n</Card>\n```"
	redrawGood  = "```ui\n<State a={3} b={4}/>\n<Card title=\"重写好的曲线\">\n<Figure label=\"图\" x={[-1.3,1.3]} y={[-1.3,1.3]}><Curve points={map(range(0,360),i,[sin(rad(a*i)),sin(rad(b*i))])} color=\"blue\"/></Figure>\n<Slider name=\"a\" label=\"频率\" min={1} max={8}/>\n</Card>\n```"
)

// redrawScript 按顺序给出每次回复；release 每收到一个值才放出下一条，方便停在中间看界面。
type redrawScript struct {
	mu      sync.Mutex
	replies []string
	asked   []string
	release chan struct{}
}

func (m *redrawScript) next(ctx context.Context, prompt string) string {
	m.mu.Lock()
	m.asked = append(m.asked, prompt)
	at := min(len(m.asked), len(m.replies)) - 1
	m.mu.Unlock()
	select {
	case <-m.release:
	case <-ctx.Done():
	}
	return m.replies[at]
}

func (m *redrawScript) prompts() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.asked...)
}

func (m *redrawScript) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	// 诊断等提示是单独的一条，所以看上一条回复之后的全部内容。
	last := ""
	for _, msg := range history {
		if msg.Role == llm.RoleUser {
			last += msg.Text() + "\n"
		} else {
			last = ""
		}
	}
	// 起标题、刷新标题也走同一个模型，不算在画图的次数里。
	text := "测试标题"
	if strings.Contains(last, "做一个可视化") && !strings.Contains(last, "标题") || strings.Contains(last, redrawAsk) || strings.Contains(last, "corrected ```ui block") {
		text = m.next(ctx, last)
	}
	if onText != nil {
		onText(text)
	}
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: text}}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli()}, nil
}

type redrawEngine struct {
	*recordingEngineBackend
	script *redrawScript
}

func (e *redrawEngine) RunEngineTurn(ctx context.Context, _ string, in pluginapi.EngineTurnRequest, onEv func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
	if in.Action == "title" {
		return pluginapi.EngineTurnResult{StopReason: "done"}, nil
	}
	onEv(pluginapi.EngineTurnEvent{Kind: "text", Text: e.script.next(ctx, in.Text)})
	return pluginapi.EngineTurnResult{StopReason: "done"}, nil
}

func redrawExternalModel() pane.ComposerModel {
	return pane.ComposerModel{
		Id: "ext-panel/m1", ProviderID: "ext-panel", ModelID: "m1", Name: "外部引擎", Provider: "External", ContextTokens: 128000,
		AgentID: "ext-panel", PluginID: "plug.ext-panel", ManagedBy: "plug.ext-panel",
		EngineModelMode: pluginapi.EngineModelModeOwnModels, EngineCaps: pluginapi.EngineCapabilities{MCPBridge: true},
	}
}

func (e *redrawEngine) AgentRegistry() *extproviders.AgentRegistry { return e.reg }

// startRedrawTurn 用指定引擎开一个会话并发出第一条消息。
func startRedrawTurn(t *testing.T, external bool, replies ...string) (*harness, *redrawScript, *state.SessionView) {
	t.Helper()
	h := newSplitE2EHarness(t)
	script := &redrawScript{replies: replies, release: make(chan struct{})}
	h.app.NewProviderModel = func(pane.ComposerModel) agent.Model { return script }
	opts := session.CreateOptions{Title: "可视化"}
	if external {
		h.app.turns.EngineRunner = turnengine.NewRuntimeRunnerFromBackend(&redrawEngine{recordingEngineBackend: newRecordingEngineBackend(), script: script})
		model := redrawExternalModel()
		h.app.ReplaceModels(append([]pane.ComposerModel{model}, h.app.Models()...))
		h.app.SetModelIdx(0)
		opts.Model, opts.HarnessID = model.Id, model.EngineMeta().HarnessID()
	}
	sum, err := h.store.CreateWithOptions(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	refreshHarnessSessions(t, h)
	h.app.sessions.OpenSession(sum.ID)
	waitSessionLoaded(t, h, sum.ID)
	view := h.app.Views[sum.ID]
	mdl, ok := h.app.ModelForSession(sum.ID)
	if !ok || mdl.EngineMeta().IsExternalEngine() != external {
		t.Fatalf("会话模型不对：ok=%v external=%v", ok, mdl.EngineMeta().IsExternalEngine())
	}
	if !h.app.turns.StartTurn(view, "做一个可视化给我看看", nil, false, mdl) {
		t.Fatal("没能发出消息")
	}
	return h, script, view
}

// waitAsked 等模型收到第 n 次请求，期间每一帧都检查画面没有露出失败提示。
func waitAsked(t *testing.T, h *harness, script *redrawScript, n int) {
	t.Helper()
	h.applyUntil("模型收到请求", func() bool {
		h.tester.Frame()
		if h.tester.HasText("这部分没画出来") || h.tester.HasText("双向简谐振动合成") {
			t.Fatalf("重画期间不应露出失败提示或散字：%q", h.tester.Texts())
		}
		return len(script.prompts()) >= n
	})
	h.settle()
}

// hasButton 按整段文字找按钮；用户说的话里也含「重新画」，不能只看是否包含。
func hasButton(h *harness, label string) bool { return slices.Contains(h.tester.Texts(), label) }

func finishTurn(t *testing.T, h *harness, view *state.SessionView) {
	t.Helper()
	h.applyUntil("回合结束", func() bool { return view.Cancel == nil })
	h.settle()
}

func TestBrokenVisualIsRedrawnWithoutTheUserNoticing(t *testing.T) {
	for name, external := range map[string]bool{"内置对话": false, "外部引擎": true} {
		t.Run(name, func(t *testing.T) {
			h, script, view := startRedrawTurn(t, external, redrawBad, redrawGood)
			waitAsked(t, h, script, 1)
			script.release <- struct{}{}
			waitAsked(t, h, script, 2)
			if redo := script.prompts()[1]; !strings.Contains(redo, "limit_range") {
				t.Fatalf("重画请求应说明错在哪：%q", redo)
			}
			if !h.tester.HasText(redrawIntro) || view.Cancel == nil {
				t.Fatalf("重画时正文应留着、回合仍在进行：%q", h.tester.Texts())
			}
			script.release <- struct{}{}
			finishTurn(t, h, view)

			texts := h.tester.Texts()
			if !h.tester.HasText("重写好的曲线") || !h.tester.HasText(redrawIntro) || h.tester.HasText("这部分没画出来") {
				t.Fatalf("应在原位置换成重写稿：%q", texts)
			}
			if got := strings.Count(strings.Join(texts, "\n"), "重写好的曲线"); got != 1 {
				t.Fatalf("重写稿只应出现一次，实际 %d 次：%q", got, texts)
			}
			for _, leak := range []string{"limit_range", "corrected", "cannot be shown"} {
				if strings.Contains(strings.Join(texts, "\n"), leak) {
					t.Fatalf("不应让用户看到内部提示 %q：%q", leak, texts)
				}
			}

			// 重新打开会话后仍是重写稿，历史里也只有用户自己说的那句话。
			msgs, err := h.store.Messages(context.Background(), view.Id)
			if err != nil {
				t.Fatal(err)
			}
			users := 0
			for _, m := range msgs {
				if m.Role == llm.RoleUser && !m.Synthetic {
					users++
				}
			}
			if users != 1 || len(script.prompts()) != 2 {
				t.Fatalf("应只有一条用户消息、只重画一次：用户消息=%d 请求=%d", users, len(script.prompts()))
			}
		})
	}
}

// 一直画不对时最多再试两次，然后只留一行提示；点「重新画」等于用户再说一句，画好后显示在新回复里。
func TestVisualThatKeepsFailingEndsWithOneLineAndRedrawButton(t *testing.T) {
	for name, external := range map[string]bool{"内置对话": false, "外部引擎": true} {
		t.Run(name, func(t *testing.T) {
			h, script, view := startRedrawTurn(t, external, redrawBad, redrawBad, redrawBad, redrawGood)
			for i := 1; i <= 3; i++ {
				waitAsked(t, h, script, i)
				script.release <- struct{}{}
			}
			finishTurn(t, h, view)
			texts := strings.Join(h.tester.Texts(), "\n")
			if strings.Count(texts, "这部分没画出来") != 1 || !hasButton(h, "重新画") || strings.Contains(texts, "水平振动频率") {
				t.Fatalf("应只剩一行提示和按钮：%q", h.tester.Texts())
			}
			if len(script.prompts()) != 3 {
				t.Fatalf("自动重画最多两次，实际共请求 %d 次", len(script.prompts()))
			}

			if err := h.tester.Click("重新画"); err != nil {
				t.Fatal(err)
			}
			h.applyUntil("重新画的请求发出", func() bool { return len(script.prompts()) >= 4 })
			h.settle()
			if hasButton(h, "重新画") || !h.tester.HasText(redrawAsk) {
				t.Fatalf("点过以后按钮应收起，并显示用户说的那句话：%q", h.tester.Texts())
			}
			script.release <- struct{}{}
			finishTurn(t, h, view)
			if !h.tester.HasText("重写好的曲线") {
				t.Fatalf("新回复里应画出来：%q", h.tester.Texts())
			}
		})
	}
}

// 以前留下的失败内容也按新样子显示，不再散出一串控件名。
func TestOldBrokenVisualReadsCleanly(t *testing.T) {
	h := newSplitE2EHarness(t)
	openReply(t, h, "以前的对话", redrawBad)
	if !h.tester.HasText(redrawIntro) || !h.tester.HasText("这部分没画出来") || !hasButton(h, "重新画") || h.tester.HasText("水平振动频率") {
		t.Fatalf("应只留正文、一行提示和按钮：%q", h.tester.Texts())
	}
}
