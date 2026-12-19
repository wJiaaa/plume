// bots_group_tools_test.go 在真实壳里验收拍档的完整能力：群有一个工作项目时 @ 一位拍档，它在项目里开会话，脚本模型依次用
// write 写文件、bash 在项目目录跑命令、todo_write 列待办，最后带交接记录收尾；断言文件和命令都落在项目目录、项目会话有待办、
// 回复照常进群。
package shell

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
)

func TestBotsGroupMemberUsesFullToolsInProject(t *testing.T) {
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
	var created struct {
		Group botsGroupView `json:"group"`
	}
	call("bots.groups.create", map[string]any{"name": "干活群", "members": []string{fox, cat}, "owner": fox, "projects": []map[string]any{{"dir": project}}}, &created)
	g := created.Group
	if g.ID == "" || len(g.Projects) != 1 {
		t.Fatalf("建群应带上工作项目：%+v", g)
	}

	script := &botsToolScript{
		steps: []llm.Content{
			{Type: "tool_use", ID: "tc-write", Name: "write", Input: json.RawMessage(`{"path":"plan.md","content":"# 计划\n- 修登录跳转\n"}`)},
			{Type: "tool_use", ID: "tc-bash", Name: "bash", Input: json.RawMessage(`{"command":"pwd > where.txt && cat plan.md","description":"确认在项目目录里干活"}`)},
			{Type: "tool_use", ID: "tc-todo", Name: "todo_write", Input: json.RawMessage(`{"todos":[{"id":"1","content":"修登录跳转","status":"in_progress"},{"id":"2","content":"补登录测试","status":"pending"}]}`)},
		},
		final: "计划写进 plan.md 了，待办也列好了。\n\n<handoff>\n做了：写计划、列待办\n改了：plan.md、where.txt\n决定：先修登录跳转\n</handoff>",
	}
	h.app.NewModel = func(magpie.Gateway, string) agent.Model { return script }
	// 消息里没提项目，群里只有一个工作项目，小猫就在它里面开会话干活。
	call("bots.group.send", map[string]any{"id": g.ID, "text": "@小猫 把登录的活拆一下，计划写进项目里"}, nil)
	deadline := time.Now().Add(12 * time.Second)
	var reply string
	h.applyUntil("小猫干完活回复进群", func() bool {
		var msgs struct {
			Messages []struct {
				Author string `json:"author"`
				Text   string `json:"text"`
			} `json:"messages"`
		}
		call("bots.group.messages", map[string]any{"id": g.ID}, &msgs)
		for _, m := range msgs.Messages {
			if m.Author == cat && m.Text != "" {
				reply = m.Text
			}
		}
		if reply == "" && time.Now().After(deadline) {
			t.Fatalf("等不到小猫的回复进群：消息=%+v 工具结果=%+v", msgs.Messages, script.seen())
		}
		return reply != ""
	})

	// 三个工具都执行成功，文件和命令输出都在项目目录里。
	results := script.seen()
	if len(results) != len(script.steps) {
		t.Fatalf("三个工具都应执行完再收尾：%+v", results)
	}
	for _, r := range results {
		if r.IsError {
			t.Fatalf("工具 %s 不应出错：%+v", r.ToolUseID, r)
		}
	}
	if body, err := os.ReadFile(filepath.Join(project, "plan.md")); err != nil || !strings.Contains(string(body), "修登录跳转") {
		t.Fatalf("plan.md 应写进项目目录：%q %v", body, err)
	}
	where, err := os.ReadFile(filepath.Join(project, "where.txt"))
	if err != nil || !samePath(strings.TrimSpace(string(where)), project) {
		t.Fatalf("命令应在项目目录里跑：%q %v", where, err)
	}
	catSession := botsProjectSession(t, call, g.ID, cat, project)
	st := h.app.AgentRuntime.Workflow.Plans.Get(catSession)
	if st == nil || st.Plan == nil || len(st.Plan.Steps) != 2 {
		t.Fatalf("小猫的项目会话应有两条待办：%+v", st)
	}
	if !strings.Contains(reply, "plan.md") || strings.Contains(reply, "handoff") {
		t.Fatalf("回复应进群且不带交接记录：%q", reply)
	}
}

// botsToolScript 按历史里已有的工具结果数决定下一步：依次发出 steps 里的工具调用，用完后回 final；
// 每次调用都记下当时收到的工具结果，供测试断言工具都执行成功。
type botsToolScript struct {
	steps []llm.Content
	final string

	mu      sync.Mutex
	results []llm.Content
}

func (m *botsToolScript) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *botsToolScript) StreamWithOptions(_ context.Context, history []llm.Message, _ llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	var done []llm.Content
	for _, msg := range history {
		for _, c := range msg.Content {
			if c.Type == "tool_result" {
				done = append(done, c)
			}
		}
	}
	m.mu.Lock()
	m.results = done
	m.mu.Unlock()
	if n := len(done); n < len(m.steps) {
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{m.steps[n]}, StopReason: llm.StopToolUse}, nil
	}
	if cb.OnText != nil {
		cb.OnText(m.final)
	}
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: m.final}}, StopReason: llm.StopDone}, nil
}

func (m *botsToolScript) seen() []llm.Content {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]llm.Content(nil), m.results...)
}

// botsGroupView 是壳层测试从拍档插件读到的群记录里用得上的几项。
type botsGroupView struct {
	ID       string `json:"id"`
	Projects []struct {
		Dir  string `json:"dir"`
		Name string `json:"name"`
	} `json:"projects"`
	Members []struct {
		BotID     string `json:"botId"`
		SessionID string `json:"sessionId"`
		Sessions  []struct {
			Dir       string `json:"dir"`
			SessionID string `json:"sessionId"`
		} `json:"sessions"`
	} `json:"members"`
}

// botsProjectSession 读出拍档 botID 在项目 dir 里开的会话，没开过时测试失败。
func botsProjectSession(t *testing.T, call func(string, any, any), groupID, botID, dir string) string {
	t.Helper()
	var list struct {
		Groups []botsGroupView `json:"groups"`
	}
	call("bots.groups.list", map[string]any{}, &list)
	for _, g := range list.Groups {
		for _, m := range g.Members {
			for _, s := range m.Sessions {
				if g.ID == groupID && m.BotID == botID && samePath(s.Dir, dir) {
					return s.SessionID
				}
			}
		}
	}
	t.Fatalf("拍档 %s 没在 %s 里开会话：%+v", botID, dir, list.Groups)
	return ""
}
