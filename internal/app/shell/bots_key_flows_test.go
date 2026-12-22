// bots_key_flows_test.go 按用户实际使用的顺序走拍档群聊的关键流程：建群、加工作项目、发第一件事、提到不在列表里的项目，
// 以及回复出错后重试、左栏归档置顶与拖拽。每步断言界面状态；设置 PLUME_DUMP_BOTS_GROUP_SHOTS=<目录> 时另存浅色截图供逐张审
// （批准、提问和计划见 bots_group_requests_e2e_test.go，右侧面板见 bots_group_panel_terminals_test.go）。
package shell

import (
	"context"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
)

// keyFlow 是关键流程测试共用的壳、拍档页 RPC 与截图目录。
type keyFlow struct {
	t     *testing.T
	h     *harness
	m     locales.Messages
	call  func(method string, args any, out any)
	model string
	dir   string
}

func openKeyFlow(t *testing.T) *keyFlow {
	t.Helper()
	h := newHarness(t)
	call, modelID := openBotsShell(t, h)
	return &keyFlow{
		t: t, h: h, m: locales.In("zh-Hans"), call: call, model: modelID,
		dir: strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS")),
	}
}

// newBot 经页面 RPC 建一个关掉记忆的拍档，返回它的 ID。
func (f *keyFlow) newBot(name, avatar string) string {
	f.t.Helper()
	var res struct {
		Bot struct {
			ID string `json:"id"`
		} `json:"bot"`
	}
	f.call("bots.create", map[string]any{"name": name, "avatar": avatar, "model": f.model, "memoryOff": true}, &res)
	if res.Bot.ID == "" {
		f.t.Fatalf("建拍档 %s 没拿到 ID", name)
	}
	return res.Bot.ID
}

// newGroup 经页面 RPC 建群，第一个成员当群主，返回群 ID。
func (f *keyFlow) newGroup(name string, members ...string) string {
	f.t.Helper()
	var res struct {
		Group botsGroupView `json:"group"`
	}
	f.call("bots.groups.create", map[string]any{"name": name, "members": members, "owner": members[0]}, &res)
	if res.Group.ID == "" {
		f.t.Fatalf("建群 %s 没拿到 ID", name)
	}
	return res.Group.ID
}

// groupID 按群名查群 ID：界面上建的群拿不到 RPC 的返回。
func (f *keyFlow) groupID(name string) string {
	f.t.Helper()
	var res struct {
		Groups []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"groups"`
	}
	f.call("bots.groups.list", map[string]any{}, &res)
	for _, g := range res.Groups {
		if g.Name == name {
			return g.ID
		}
	}
	f.t.Fatalf("找不到群 %s：%+v", name, res.Groups)
	return ""
}

// wait 每拍推一帧，直到 cond 成立。
func (f *keyFlow) wait(what string, cond func() bool) {
	f.t.Helper()
	f.h.applyUntil(what, func() bool {
		f.h.tester.Frame()
		return cond()
	})
}

// click 等界面上出现角色为 role、名字为 name 的元素并等位置稳定（避免锚定滑行途中点空），再点它的中心。
func (f *keyFlow) click(role ui.AccessRole, name string) {
	f.t.Helper()
	var info ui.AccessInfo
	var prev ui.Rect
	stable := 0
	f.wait("出现「"+name+"」并停稳", func() bool {
		var ok bool
		info, ok = f.h.tester.AccessByRole(role, name)
		if !ok {
			stable = 0
			return false
		}
		if math.Abs(float64(info.Bounds.X-prev.X)) < 0.5 && math.Abs(float64(info.Bounds.Y-prev.Y)) < 0.5 && prev.W > 0 {
			stable++
			return stable >= 2
		}
		prev = info.Bounds
		stable = 0
		return false
	})
	f.h.tester.ClickAt(info.Bounds.Center())
	f.h.settle()
}

// sidebarRow 返回左栏里名字为 name 的那一行（取最宽的节点，即整行而不是行里的文字）。
func (f *keyFlow) sidebarRow(name string) (ui.Rect, bool) {
	var best ui.Rect
	found := false
	for _, info := range f.h.tester.AccessAll() {
		if info.Name == name && info.Bounds.X < botsSidebarEdge && info.Bounds.W > best.W {
			best, found = info.Bounds, true
		}
	}
	return best, found
}

// botsSidebarEdge 是拍档页左栏的右边界（默认窗口宽度下），用来把左栏的行和群页里同名的文字分开。
const botsSidebarEdge = 240

// shot 存一张浅色截图：先让动画走完；没设截图目录时什么也不做。
func (f *keyFlow) shot(name string) {
	if f.dir == "" {
		return
	}
	f.h.settle()
	f.h.tester.Advance(time.Second)
	f.h.tester.Frame()
	dumpMenuShot(f.t, f.dir, name+"-light", f.h.tester)
}

func TestBotsKeyFlowFromNewGroupToFirstTask(t *testing.T) {
	f := openKeyFlow(t)
	h, m := f.h, f.m
	root := t.TempDir()
	shop, admin := filepath.Join(root, "shop"), filepath.Join(root, "admin")
	for _, dir := range []string{shop, admin} {
		if err := os.MkdirAll(filepath.Join(dir, "src"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# "+filepath.Base(dir)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "src", "login.ts"), []byte("export const login = () => {}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		writeProjectPermissionConfig(t, dir, "full")
	}
	h.app.Projects = []project.Project{{ID: "p-shop", Name: "shop", Path: shop}, {ID: "p-admin", Name: "admin", Path: admin}}
	h.notifyAll()
	f.newBot("小狐", "fox")
	f.newBot("小猫", "cat")
	f.wait("两位拍档出现在左栏", func() bool {
		_, fox := f.sidebarRow("小狐")
		_, cat := f.sidebarRow("小猫")
		return fox && cat
	})

	// A 新建群：左栏「群组」旁的加号打开建群弹窗，填群名、勾两位拍档，先勾的当群主。
	f.click(ui.RoleButton, m.BotsNewGroup())
	f.wait("建群弹窗打开", func() bool { return h.tester.HasText(m.BotsGroupPickMembers()) })
	h.tester.Type("开发群")
	f.click(ui.RoleCheckBox, "小狐")
	f.click(ui.RoleCheckBox, "小猫")
	f.shot("bots-flow-a1-new-group")
	f.click(ui.RoleButton, m.CommonCreate())
	f.wait("建好的群打开", func() bool {
		_, ok := h.tester.AccessByRole(ui.RoleTextField, m.BotsGroupPlaceholder("开发群"))
		return ok && !h.tester.HasText(m.BotsGroupPickMembers())
	})
	gid := f.groupID("开发群")
	f.click(ui.RoleButton, m.PanelToggleOpen())
	f.wait("右侧面板打开", h.app.panelCtrl.IsPanelOpen)
	f.shot("bots-flow-a2-group-created")

	// 在群配置里加工作项目：菜单列出 Plume 里还没加的项目，最后是「选择其他文件夹…」。
	f.click(ui.RoleButton, m.BotsTabConfig())
	f.click(ui.RoleButton, m.BotsGroupProjectAdd())
	f.wait("菜单列出 Plume 里的项目", func() bool {
		_, a := h.tester.AccessByRole(ui.RoleMenuItem, "shop")
		_, b := h.tester.AccessByRole(ui.RoleMenuItem, "admin")
		return a && b
	})
	f.shot("bots-flow-a3-add-project")
	f.click(ui.RoleMenuItem, "shop")
	f.wait("shop 加进工作项目", func() bool {
		var res struct {
			Groups []botsGroupView `json:"groups"`
		}
		f.call("bots.groups.list", map[string]any{}, &res)
		for _, g := range res.Groups {
			if g.ID == gid {
				return len(g.Projects) == 1 && samePath(g.Projects[0].Dir, shop)
			}
		}
		return false
	})
	f.shot("bots-flow-a4-project-added")
	h.tester.Key(0, ui.KeyEscape)
	f.wait("群配置关上", func() bool { return !h.tester.HasText(m.BotsGroupProjectHint()) })
	f.shot("bots-flow-a5-before-first-message")

	// B 发一件要干活的事：小猫先跑一条命令，拿到结果后先压着不收尾，看回复中的状态和输入框的停止键；放开后看回复完的工具卡片。
	bash := func(id, cmd, desc string) llm.Content {
		return llm.Content{Type: "tool_use", ID: id, Name: "bash", Input: []byte(`{"command":"` + cmd + `","description":"` + desc + `"}`)}
	}
	hold := make(chan struct{})
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model {
		return &botsTurnScript{turns: []botsTurnStep{
			{tool: bash("tc-1", "ls src", "看看 src 里有什么"), final: "登录页在 src/login.ts，入口是 login()。", hold: hold},
		}}
	}
	f.call("bots.group.send", map[string]any{"id": gid, "text": "@小猫 看看登录页在哪"}, nil)
	f.wait("命令跑完、还在回复中", func() bool {
		return h.tester.HasText("看看 src 里有什么") && h.tester.HasText(m.BotsJobRunning())
	})
	f.shot("bots-flow-b1-replying")
	close(hold)
	f.wait("小猫回复完", func() bool {
		return h.tester.HasText("登录页在 src/login.ts，入口是 login()。") && !h.tester.HasText(m.BotsJobRunning())
	})
	if !h.tester.HasText("看看 src 里有什么") {
		t.Fatalf("回复完的消息应留着这一轮的命令卡片：%q", h.tester.Texts())
	}
	f.shot("bots-flow-b2-replied")

	// E 只靠名字提到不在列表里的项目：先问要不要加进来，点「加入」后加进工作项目，挂起的那条消息照常派给小猫。
	// 小猫在 admin 里是新开的会话，换一份只有这一轮的脚本（新会话里宿主会在用户消息后补上下文，按文字认轮次不可靠）。
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model {
		return &botsTurnScript{turns: []botsTurnStep{
			{tool: bash("tc-2", "ls src", "看看 admin 的 src"), final: "admin 的登录也在 src/login.ts。"},
		}}
	}
	known := []map[string]any{{"id": "p-shop", "name": "shop", "path": shop}, {"id": "p-admin", "name": "admin", "path": admin}}
	f.call("bots.group.send", map[string]any{"id": gid, "text": "@小猫 也看看 admin 项目的登录", "knownProjects": known}, nil)
	f.wait("问要不要把 admin 加进来", func() bool { return h.tester.HasText(m.BotsNoticeProjectSuggest("admin")) })
	if h.tester.HasText(m.BotsJobRunning()) {
		t.Fatal("用户回答之前不该派活")
	}
	f.shot("bots-flow-e1-project-suggest")
	f.click(ui.RoleButton, m.BotsNoticeProjectAccept())
	deadline := time.Now().Add(8 * time.Second)
	f.wait("admin 加进来、小猫回复完", func() bool {
		if time.Now().After(deadline) {
			var msgs any
			f.call("bots.group.messages", map[string]any{"id": gid}, &msgs)
			t.Fatalf("等不到 admin 加进来、小猫回复完：群消息=%v\n界面=%q", msgs, h.tester.Texts())
		}
		return h.tester.HasText(m.BotsNoticeProjectAdded("admin")) && h.tester.HasText("admin 的登录也在 src/login.ts。") &&
			!h.tester.HasText(m.BotsJobRunning())
	})
	f.shot("bots-flow-e2-project-joined")
}

func TestBotsKeyFlowRetryAndSidebar(t *testing.T) {
	f := openKeyFlow(t)
	h, m := f.h, f.m
	fox, cat := f.newBot("小狐", "fox"), f.newBot("小猫", "cat")
	gid := f.newGroup("开发群", fox, cat)
	f.newGroup("周报群", fox, cat)
	f.newGroup("旧项目群", fox, cat)
	f.wait("三个群出现在左栏", func() bool {
		_, a := f.sidebarRow("开发群")
		_, b := f.sidebarRow("周报群")
		_, c := f.sidebarRow("旧项目群")
		return a && b && c
	})
	row, _ := f.sidebarRow("开发群")
	h.tester.ClickAt(row.Center())
	// 指针挪到群页空白处：群有了新动静会排到最上面，指针留在左栏会停到别的群上，浮出它的预览卡。
	h.tester.MoveTo(ui.Point{X: 700, Y: 560})
	f.wait("群页打开", func() bool {
		_, ok := h.tester.AccessByRole(ui.RoleTextField, m.BotsGroupPlaceholder("开发群"))
		return ok
	})

	// H 出错：小猫第一次调模型时额度用完，群里出主对话同款的失败卡片，右边有「重试」；重试成功后失败卡收成一行淡色说明。
	model := &flakyReply{when: "整理一下今天的改动", text: "好了，今天改了登录和注册两处。",
		err: llm.ClassifyHTTPFailure(http.StatusPaymentRequired, "Payment Required", nil, "")}
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return model }
	f.call("bots.group.send", map[string]any{"id": gid, "text": "@小猫 整理一下今天的改动"}, nil)
	f.wait("失败卡和重试出现", func() bool {
		_, ok := h.tester.AccessByRole(ui.RoleButton, m.CommonRetry())
		return ok && !h.tester.HasText(m.BotsJobRunning())
	})
	f.shot("bots-flow-h1-failed")
	f.click(ui.RoleButton, m.CommonRetry())
	f.wait("重试后回复进群", func() bool { return h.tester.HasText(model.text) && !h.tester.HasText(m.BotsJobRunning()) })
	if _, ok := h.tester.AccessByRole(ui.RoleButton, m.CommonRetry()); ok {
		t.Fatal("重试成功后不该还有重试按钮")
	}
	f.shot("bots-flow-h2-retried")

	// I 左栏：右键群行出菜单；归档后收进「已归档」，点开就能找回。
	row, _ = f.sidebarRow("旧项目群")
	h.tester.RightClickAt(row.Center())
	f.wait("行菜单打开", func() bool {
		_, ok := h.tester.AccessByRole(ui.RoleMenuItem, m.SessionMenuArchive())
		return ok
	})
	f.shot("bots-flow-i1-row-menu")
	f.click(ui.RoleMenuItem, m.SessionMenuArchive())
	archived := m.BotsArchivedGroups(1)
	f.wait("归档的群收进「已归档」", func() bool {
		_, still := f.sidebarRow("旧项目群")
		return h.tester.HasText(archived) && !still
	})
	f.click(ui.RoleButton, archived)
	f.wait("点开「已归档」找回", func() bool {
		_, ok := f.sidebarRow("旧项目群")
		return ok
	})
	f.shot("bots-flow-i2-archived")

	// 置顶：周报群排到最上面。
	row, _ = f.sidebarRow("周报群")
	h.tester.RightClickAt(row.Center())
	f.click(ui.RoleMenuItem, m.BotsMenuPin())
	f.wait("周报群置顶", func() bool {
		pinned, _ := f.sidebarRow("周报群")
		other, _ := f.sidebarRow("开发群")
		return pinned.Y < other.Y
	})
	f.shot("bots-flow-i3-pinned")

	// 拖拽：按住下面那位拍档往上拖，拖动中截一张，松手后换了顺序。
	upper, lower := "小狐", "小猫"
	ru, _ := f.sidebarRow(upper)
	rl, _ := f.sidebarRow(lower)
	if rl.Y < ru.Y {
		upper, lower, ru, rl = lower, upper, rl, ru
	}
	from := rl.Center()
	to := ui.Point{X: from.X, Y: ru.Y + 2}
	h.tester.MoveTo(from)
	h.tester.PressButton(from, 0, 1)
	for i := 1; i <= 8; i++ {
		h.tester.MoveTo(ui.Point{X: from.X, Y: from.Y + (to.Y-from.Y)*float32(i)/8})
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	f.shot("bots-flow-i4-dragging")
	h.tester.ReleaseButton(to, 0)
	f.wait("松手后换了顺序", func() bool {
		moved, _ := f.sidebarRow(lower)
		other, _ := f.sidebarRow(upper)
		return moved.Y < other.Y
	})
}

// flakyReply 在最后一条用户输入提到 when 时第一次报 err，之后都直接回 text。
type flakyReply struct {
	when, text string
	err        error
	mu         sync.Mutex
	failed     bool
}

func (m *flakyReply) Stream(_ context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	prompt := ""
	for _, msg := range history {
		if msg.Role == llm.RoleUser && !msg.IsToolResultOnly() {
			prompt = ""
			for _, c := range msg.Content {
				prompt += c.Text
			}
		}
	}
	m.mu.Lock()
	fail := strings.Contains(prompt, m.when) && !m.failed
	if fail {
		m.failed = true
	}
	m.mu.Unlock()
	if fail {
		return llm.Message{}, m.err
	}
	if onText != nil {
		onText(m.text)
	}
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: m.text}}, StopReason: llm.StopDone}, nil
}
