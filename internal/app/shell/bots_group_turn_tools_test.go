// bots_group_turn_tools_test.go 在真实壳里验收群里回复中和回复完的消息都照主对话列出那一轮的工具卡片：小猫先后接两件事，
// 每轮先跑一条命令再回复。第一件是小猫头一回在项目里干活，开工时会话还没开，回复中的那一行要跟到新开的会话上列出命令卡片；
// 两条回复完的消息各自只列自己那一轮的命令（卡片上显示命令的说明）。再把小猫的会话从内存里卸掉（相当于重启后还没载入），换个群再回来，
// 宿主在后台载入会话历史，两条回复的工具卡片照样回来。
package shell

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
)

func TestBotsGroupFinishedRepliesKeepTurnTools(t *testing.T) {
	h := newHarness(t)
	call, modelID := openBotsShell(t, h)
	project := t.TempDir()
	writeProjectPermissionConfig(t, project, "full")
	newBot := func(name, avatar string) string {
		var res struct {
			Bot struct {
				ID string `json:"id"`
			} `json:"bot"`
		}
		call("bots.create", map[string]any{"name": name, "avatar": avatar, "model": modelID, "memoryOff": true}, &res)
		if res.Bot.ID == "" {
			t.Fatalf("建拍档 %s 没拿到 ID", name)
		}
		return res.Bot.ID
	}
	fox, cat := newBot("小狐", "fox"), newBot("小猫", "cat")
	newGroup := func(name string, projects []map[string]any) string {
		var res struct {
			Group botsGroupView `json:"group"`
		}
		call("bots.groups.create", map[string]any{"name": name, "members": []string{fox, cat}, "owner": fox, "projects": projects}, &res)
		if res.Group.ID == "" {
			t.Fatalf("建群 %s 没拿到 ID", name)
		}
		return res.Group.ID
	}
	gid := newGroup("工具群", []map[string]any{{"dir": project}})
	newGroup("闲聊群", nil)

	bash := func(id, cmd, desc string) llm.Content {
		return llm.Content{Type: "tool_use", ID: id, Name: "bash", Input: json.RawMessage(`{"command":"` + cmd + `","description":"` + desc + `"}`)}
	}
	hold := make(chan struct{})
	h.app.NewModel = func(magpie.Gateway, string) agent.Model {
		return &botsTurnScript{turns: []botsTurnStep{
			{when: "第一件事", tool: bash("tc-1", "echo first-turn", "第一轮的命令"), final: "第一件做完了", hold: hold},
			{when: "第二件事", tool: bash("tc-2", "echo second-turn", "第二轮的命令"), final: "第二件做完了"},
		}}
	}
	// 只数整段文字一样的节点：回复进群时的通知提示也会带上回复正文，不能算进来。
	count := func(want string) int {
		n := 0
		for _, text := range h.tester.Texts() {
			if text == want {
				n++
			}
		}
		return n
	}
	replied := func(text string) bool {
		var msgs struct {
			Messages []struct {
				Author string `json:"author"`
				Text   string `json:"text"`
			} `json:"messages"`
		}
		call("bots.group.messages", map[string]any{"id": gid}, &msgs)
		for _, m := range msgs.Messages {
			if m.Author == cat && strings.Contains(m.Text, text) {
				return true
			}
		}
		return false
	}
	waitUI := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(12 * time.Second)
		h.applyUntil(what, func() bool {
			h.tester.Frame()
			if time.Now().After(deadline) {
				t.Fatalf("等不到%s，界面文字=%q", what, h.tester.Texts())
			}
			return cond()
		})
	}
	waitUI("群出现在侧栏", func() bool { return h.tester.HasText("工具群") })
	if err := h.tester.Click("工具群"); err != nil {
		t.Fatal(err)
	}

	call("bots.group.send", map[string]any{"id": gid, "text": "@小猫 第一件事"}, nil)
	waitUI("回复中的那一行跟到新开的会话上，列出这一轮的命令卡片", func() bool { return count("第一轮的命令") == 1 })
	if replied("第一件做完了") {
		t.Fatal("命令卡片应出现在回复中的那一行，这时回复还没进群")
	}
	close(hold)
	waitUI("第一条回复进群", func() bool { return replied("第一件做完了") })
	waitUI("第一条回复连同那一轮的命令卡片显示出来", func() bool {
		return count("第一件做完了") == 1 && count("第一轮的命令") == 1
	})

	call("bots.group.send", map[string]any{"id": gid, "text": "@小猫 第二件事"}, nil)
	waitUI("第二条回复进群", func() bool { return replied("第二件做完了") })
	waitUI("第二条回复连同那一轮的命令卡片显示出来", func() bool {
		return count("第二件做完了") == 1 && count("第二轮的命令") == 1
	})
	if n := count("第一轮的命令"); n != 1 {
		t.Fatalf("第一条回复只列第一轮的命令，第二轮不该带出它：出现 %d 次，界面文字=%q", n, h.tester.Texts())
	}

	sid := botsProjectSession(t, call, gid, cat, project)
	if v := h.app.Views[sid]; v == nil || !h.app.DetachSessionView(sid, v) {
		t.Fatalf("小猫的会话应已载入：%v", h.app.Views[sid])
	}
	if err := h.tester.Click("闲聊群"); err != nil {
		t.Fatal(err)
	}
	waitUI("换到闲聊群", func() bool { return count("第一件做完了") == 0 })
	if err := h.tester.Click("工具群"); err != nil {
		t.Fatal(err)
	}
	waitUI("会话重新载入后两条回复的命令卡片都回来", func() bool {
		return count("第一轮的命令") == 1 && count("第二轮的命令") == 1
	})
	if v := h.app.Views[sid]; v == nil || v.Loading {
		t.Fatalf("回到群里时宿主应已在后台载入小猫的会话：%+v", v)
	}

	// 交付截图：消息流里的工具卡片；再置顶一个群、归档一个群、置顶小猫，悬停群组行出主对话同款的悬停卡片，拍左栏。
	dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
	if dir == "" {
		return
	}
	h.tester.Advance(2 * time.Second)
	dumpBotsLightDark(t, h, dir, "bots-tools")
	archived := newGroup("旧项目群", nil)
	call("bots.groups.update", map[string]any{"id": archived, "archived": true}, nil)
	call("bots.groups.update", map[string]any{"id": gid, "pinned": true}, nil)
	call("bots.update", map[string]any{"id": cat, "pinned": true}, nil)
	waitUI("归档的群收进折叠区", func() bool { return !h.tester.HasText("旧项目群") })
	if err := h.tester.Hover("工具群"); err != nil {
		t.Fatal(err)
	}
	h.tester.Advance(600 * time.Millisecond)
	dumpBotsLightDark(t, h, dir, "bots-sidebar")
}

// dumpBotsLightDark 把当前界面按浅色、深色各存一张 <name>-light.png、<name>-dark.png，存完回到浅色。
func dumpBotsLightDark(t *testing.T, h *harness, dir, name string) {
	t.Helper()
	setTheme := func(theme string) {
		h.app.Prefs.Theme = theme
		h.tester.SetDark(theme == "dark")
		h.notifyAll()
		h.settle()
		h.tester.Advance(time.Second)
		h.tester.Frame()
	}
	for _, theme := range []string{"light", "dark"} {
		setTheme(theme)
		dumpMenuShot(t, dir, name+"-"+theme, h.tester)
	}
	setTheme("light")
}

// botsTurnScript 每轮先发这一轮的工具调用，拿到结果后回这一轮的正文；按最后一条用户输入（不含工具结果）里提到的事认轮次，
// 不数用户消息的条数，因为发给模型的历史里还夹着宿主补的上下文。
type botsTurnScript struct {
	turns []botsTurnStep
}

// botsTurnStep 是用户输入里提到 when 时这一轮先调的工具和收尾的正文；hold 不为空时拿到工具结果后先等它关上再收尾。
type botsTurnStep struct {
	when  string
	tool  llm.Content
	final string
	hold  chan struct{}
}

func (m *botsTurnScript) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *botsTurnScript) StreamWithOptions(ctx context.Context, history []llm.Message, _ llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	prompt, answered := "", false
	for _, msg := range history {
		switch {
		case msg.Role != llm.RoleUser:
		case msg.IsToolResultOnly():
			answered = true
		default:
			prompt, answered = "", false
			for _, c := range msg.Content {
				prompt += c.Text
			}
		}
	}
	step := m.turns[0]
	for _, st := range m.turns {
		if strings.Contains(prompt, st.when) {
			step = st
		}
	}
	if !answered {
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{step.tool}, StopReason: llm.StopToolUse}, nil
	}
	if step.hold != nil {
		select {
		case <-step.hold:
		case <-ctx.Done():
			return llm.Message{}, ctx.Err()
		}
	}
	if cb.OnText != nil {
		cb.OnText(step.final)
	}
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: step.final}}, StopReason: llm.StopDone}, nil
}
