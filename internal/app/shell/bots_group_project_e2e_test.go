// bots_group_project_e2e_test.go 在真实壳里验收群的工作项目：建群时带上项目，成员先在自己的目录里开会话；
// @ 拍档问项目情况时它才在项目目录里开项目会话干活，回复照常进群并记下在哪个项目里干的；项目会话按拍档自己设的权限与全局取更严的。
package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
)

func TestBotsGroupProjectSessionOpensInProject(t *testing.T) {
	h := newHarness(t)
	call, modelID := openBotsShell(t, h)
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "README.md"), []byte("# demo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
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
	call("bots.update", map[string]any{"id": cat, "permission": "ask"}, nil)
	var created struct {
		Group botsGroupView `json:"group"`
	}
	call("bots.groups.create", map[string]any{"name": "项目群", "members": []string{fox, cat}, "owner": fox, "projects": []map[string]any{{"dir": project}}}, &created)
	g := created.Group
	if g.ID == "" || len(g.Projects) != 1 || !samePath(g.Projects[0].Dir, project) || len(g.Members) != 2 {
		t.Fatalf("建群应带上工作项目并给两位成员开会话：%+v", g)
	}
	for _, mem := range g.Members {
		sum, ok := h.app.FindSession(mem.SessionID)
		if !ok || samePath(sum.CWD, project) {
			t.Fatalf("成员 %s 应先在自己的目录里开会话：cwd=%q ok=%v", mem.BotID, sum.CWD, ok)
		}
	}

	// @ 小猫问项目情况：群里只有这一个项目，它在项目里开会话；脚本模型回一句带交接记录的话，回复进群，交接记录不进正文。
	h.model = &scriptedModel{next: make(chan string, 1)}
	h.model.next <- "看过了，README 写着 demo。\n\n<handoff>看了 README.md</handoff>"
	close(h.model.next)
	call("bots.group.send", map[string]any{"id": g.ID, "text": "@小猫 看看项目情况"}, nil)
	deadline := time.Now().Add(8 * time.Second)
	var reply, replyProject string
	h.applyUntil("小猫的回复进群", func() bool {
		h.tester.Frame()
		var msgs struct {
			Messages []struct {
				Author  string `json:"author"`
				Text    string `json:"text"`
				Project string `json:"project"`
			} `json:"messages"`
		}
		call("bots.group.messages", map[string]any{"id": g.ID}, &msgs)
		for _, m := range msgs.Messages {
			if m.Author == cat && m.Text != "" {
				reply, replyProject = m.Text, m.Project
			}
		}
		if reply == "" && time.Now().After(deadline) {
			t.Fatalf("等不到小猫的回复进群：%+v", msgs.Messages)
		}
		return reply != ""
	})
	if !strings.Contains(reply, "demo") || strings.Contains(reply, "handoff") || !samePath(replyProject, project) {
		t.Fatalf("回复应进群、不带交接记录并记下项目：%q %q", reply, replyProject)
	}
	sum, ok := h.app.FindSession(botsProjectSession(t, call, g.ID, cat, project))
	if !ok || !samePath(sum.CWD, project) {
		t.Fatalf("小猫的项目会话应在项目目录里启动：cwd=%q ok=%v", sum.CWD, ok)
	}
	// 小猫自己设的是「请求批准」，全局是默认的「帮我批准」：它的项目会话按更严的那档干活。
	if got := sessionops.ResolveSessionBasePermission(&h.app.App, sum.ID); got != agent.PermissionAsk {
		t.Fatalf("小猫的项目会话应按它自己设的 ask 干活，got=%q", got)
	}
}

// openBotsShell 让拍档插件就绪、测试网关给出文本模型并挂上拍档页，返回调用页面 RPC 的函数与可用的模型 ID。
func openBotsShell(t *testing.T, h *harness) (func(method string, args any, out any), string) {
	t.Helper()
	// 界面按中文跑，截图和用户在中文系统上看到的一致（开始页等按窗口语言出字的地方也是中文）。
	h.tester.SetLocale("zh-Hans")
	pluginRT := attachContractPluginsForCollabE2E(t, h)
	h.applyUntil("拍档插件就绪", func() bool {
		for _, e := range pluginRT.CatalogSnapshot() {
			if e.ID == botsPluginID {
				return e.Phase == "ready"
			}
		}
		return false
	})
	setproviders.SetGateway(&h.app.App, &h.app.settings.providers, testGateway)
	h.settle()
	active, ok := h.app.ActiveModel()
	if !ok {
		t.Fatal("测试网关没给出可用的文本模型")
	}
	h.app.actions.OpenRailPage(botsPageSurface)
	h.notifyAll()
	env := &roundTripEnv{t: t, h: h, pluginRT: pluginRT}
	var instGen string
	var mountSeq uint64
	if err := env.runPumped("拍档页挂载", func(ctx context.Context) error {
		var wErr error
		instGen, mountSeq, _, wErr = h.app.pluginUIMgr.WaitSurfaceIdentity(ctx, botsPluginID, botsPageSurface)
		return wErr
	}); err != nil {
		t.Fatalf("拍档页没挂上：%v", err)
	}
	call := func(method string, args any, out any) {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		res, err := env.invokeMountedRPC(botsPluginID, instGen, mountSeq, pluginapi.UIRPCRequest{SurfaceID: botsPageSurface, Method: method, Args: raw})
		if err != nil {
			t.Fatalf("%s 失败：%v", method, err)
		}
		if out != nil {
			if err := json.Unmarshal(res, out); err != nil {
				t.Fatalf("%s 返回解析失败：%v %s", method, err, res)
			}
		}
	}
	return call, active.Id
}

// samePath 比较两个目录是否同一处（macOS 的临时目录经过 /private 软链接）。
func samePath(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

// TestBotsGroupProjectSessionFollowsPartnerPermission 验收拍档改了权限后，开着的项目会话下一轮就按新档位和全局取更严的：
// 从 auto 收紧成 ask，下一轮是 ask；改回跟随（全局 auto）跟着放回 auto；拍档 auto、全局 ask 时仍是 ask。
func TestBotsGroupProjectSessionFollowsPartnerPermission(t *testing.T) {
	h := newHarness(t)
	call, modelID := openBotsShell(t, h)
	project := t.TempDir()
	newBot := func(name, avatar string) string {
		var res struct {
			Bot struct {
				ID string `json:"id"`
			} `json:"bot"`
		}
		call("bots.create", map[string]any{"name": name, "avatar": avatar, "model": modelID, "memoryOff": true, "permission": "auto"}, &res)
		if res.Bot.ID == "" {
			t.Fatalf("建拍档 %s 没拿到 ID", name)
		}
		return res.Bot.ID
	}
	fox, cat := newBot("小狐", "fox"), newBot("小猫", "cat")
	var created struct {
		Group botsGroupView `json:"group"`
	}
	call("bots.groups.create", map[string]any{"name": "项目群", "members": []string{fox, cat}, "owner": fox, "projects": []map[string]any{{"dir": project}}}, &created)
	g := created.Group
	// 脚本模型的 next 关掉后只会空答，所以多轮都换成每次都答一句的模型。
	model := &countedReply{}
	h.app.NewModel = func(magpie.Gateway, string) agent.Model { return model }
	// round 让小猫在项目里干一轮，等它第 n 条回复进群，返回它项目会话此刻的基础权限档位。
	round := func(n int) agent.PermissionMode {
		t.Helper()
		call("bots.group.send", map[string]any{"id": g.ID, "text": "@小猫 看看项目情况"}, nil)
		deadline := time.Now().Add(8 * time.Second)
		h.applyUntil("小猫的回复进群", func() bool {
			h.tester.Frame()
			var msgs struct {
				Messages []struct {
					Author string `json:"author"`
					Text   string `json:"text"`
					Status string `json:"status"`
					Reason string `json:"reason"`
					Error  string `json:"error"`
				} `json:"messages"`
			}
			call("bots.group.messages", map[string]any{"id": g.ID}, &msgs)
			got := 0
			for _, m := range msgs.Messages {
				if m.Author == cat && m.Text != "" {
					got++
				}
			}
			if got < n && time.Now().After(deadline) {
				t.Fatalf("等不到小猫的第 %d 条回复：%+v", n, msgs.Messages)
			}
			return got >= n
		})
		return sessionops.ResolveSessionBasePermission(&h.app.App, botsProjectSession(t, call, g.ID, cat, project))
	}
	if got := round(1); got != agent.PermissionAuto {
		t.Fatalf("拍档和全局都是 auto 时应为 auto，got=%q", got)
	}
	call("bots.update", map[string]any{"id": cat, "permission": "ask"}, nil)
	if got := round(2); got != agent.PermissionAsk {
		t.Fatalf("拍档收紧成 ask 后，下一轮应为 ask，got=%q", got)
	}
	call("bots.update", map[string]any{"id": cat, "permission": ""}, nil)
	if got := round(3); got != agent.PermissionAuto {
		t.Fatalf("拍档改回跟随、全局 auto 时下一轮应放回 auto，got=%q", got)
	}
	call("bots.update", map[string]any{"id": cat, "permission": "auto"}, nil)
	h.app.Prefs.PermissionMode = string(agent.PermissionAsk)
	if got := round(4); got != agent.PermissionAsk {
		t.Fatalf("拍档 auto、全局 ask 时仍应为 ask，got=%q", got)
	}
}

// countedReply 是每次调用答一句带序号的话就收尾的假模型，给要跑好几轮的测试用；
// 因为拍档这一轮的回复和上一轮一字不差时按没写出新回复算，所以每次的话都不一样。
type countedReply struct{ n atomic.Int32 }

func (m *countedReply) Stream(_ context.Context, _ []llm.Message, onText func(string)) (llm.Message, error) {
	text := fmt.Sprintf("看过了（第 %d 次）。", m.n.Add(1))
	onText(text)
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: text}}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli()}, nil
}
