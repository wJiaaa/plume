// group_team_test.go 验证群绑定项目目录与团队协作：成员会话在项目目录里启动且工具与私聊一样全，换目录时重开成员会话，
// 设定或记忆变了下一轮补上，接力时后一位拿到前一位的交接记录（改动的文件与定下的事），交接记录不进群消息。
package bots

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func createGroupIn(t *testing.T, env *groupEnv, name, dir string, members ...string) Group {
	t.Helper()
	ids := make([]string, 0, len(members))
	for _, m := range members {
		ids = append(ids, env.bots[m].ID)
	}
	var res struct{ Group Group }
	if err := callRPC(t, env.h, "s1", RPCGroupCreate, map[string]any{"name": name, "members": ids, "projectDir": dir, "projectId": "p1"}, &res); err != nil {
		t.Fatalf("create group in %s: %v", dir, err)
	}
	return res.Group
}

func lastPrompt(env *groupEnv, sid string) string {
	env.fake.mu.Lock()
	defer env.fake.mu.Unlock()
	ps := env.fake.prompts[sid]
	return ps[len(ps)-1]
}

func TestGroupProjectDirLaunchesMembersInProject(t *testing.T) {
	env := newGroupEnv(t, "A", "B")
	dir := t.TempDir()
	g := createGroupIn(t, env, "攻关", dir, "A", "B")
	if g.ProjectDir != dir || g.ProjectID != "p1" {
		t.Fatalf("群应记下项目目录：%+v", g)
	}
	launches := env.fake.launches[2:] // 前两次是私聊会话
	if len(launches) != 2 {
		t.Fatalf("两位成员各开一个会话：%+v", launches)
	}
	for i, name := range []string{"A", "B"} {
		l := launches[i]
		if l.CWD != dir || l.ProjectID != "p1" {
			t.Fatalf("成员会话应在项目目录里启动：%+v", l)
		}
		// 和私聊一样只禁 learn：读写文件、跑命令、浏览器、计划与待办都能用。
		if !slices.Equal(l.ToolDenylist, []string{learnToolName}) || l.ReadOnly || l.ToolAllowlist != nil || l.Role != "" {
			t.Fatalf("成员会话的工具应和私聊一样全：%+v", l)
		}
		if !strings.Contains(l.SystemPromptAppend, name) || !strings.Contains(l.SystemPromptAppend, "remember") {
			t.Fatalf("项目目录里读不到拍档目录的 PLUME.md，身份与记忆应放进系统提示：%q", l.SystemPromptAppend)
		}
	}
	for _, bad := range []string{"relative/dir", filepath.Join(dir, "missing")} {
		args := map[string]any{"name": "坏", "members": []string{env.bots["A"].ID, env.bots["B"].ID}, "projectDir": bad}
		if err := callRPC(t, env.h, "s1", RPCGroupCreate, args, nil); errCode(err) != pluginapi.CodeInvalidArgument {
			t.Fatalf("项目目录 %q 应被拒绝，got %v", bad, err)
		}
	}
	if len(env.fake.launches) != 4 {
		t.Fatalf("目录不合格时不应建会话：%d", len(env.fake.launches))
	}
}

func TestGroupProjectDirSwitchRelaunchesMembers(t *testing.T) {
	env := newGroupEnv(t, "A", "B")
	g := env.createGroup("攻关", "A", "B")
	oldA, oldB := env.member(g, "A"), env.member(g, "B")
	env.send(g, "@A 先看看")
	env.fake.finish(env.fake.awaitStart(t), "好")
	env.messages(g, 2)

	dir := t.TempDir()
	update := func(args map[string]any) Group {
		t.Helper()
		args["id"] = g.ID
		var res struct{ Group Group }
		if err := callRPC(t, env.h, "s1", RPCGroupUpdate, args, &res); err != nil {
			t.Fatalf("update %v: %v", args, err)
		}
		return res.Group
	}
	ng := update(map[string]any{"projectDir": dir})
	if ng.ProjectDir != dir || env.member(ng, "A") == oldA || env.member(ng, "B") == oldB {
		t.Fatalf("换到项目目录应给成员重开会话：%+v", ng)
	}
	for _, m := range ng.Members {
		if m.Seen != 0 || m.Brief == "" {
			t.Fatalf("重开的会话要重新带上群聊记录，并记下已给的身份与记忆：%+v", m)
		}
	}
	if !slices.Contains(env.fake.archived, oldA) || !slices.Contains(env.fake.archived, oldB) {
		t.Fatalf("旧的成员会话应归档：%v", env.fake.archived)
	}
	for _, l := range env.fake.launches[len(env.fake.launches)-2:] {
		if l.CWD != dir {
			t.Fatalf("新会话应在项目目录里：%+v", l)
		}
	}

	// 换会话后第一次回复要带上之前的群聊记录。
	env.send(ng, "@A 接着看")
	sa := env.fake.awaitStart(t)
	if p := lastPrompt(env, sa); !strings.Contains(p, "【用户】@A 先看看") {
		t.Fatalf("重开的会话应补上之前的群聊：\n%s", p)
	}
	env.fake.finish(sa, "收到")
	env.messages(ng, 4)

	before := len(env.fake.launches)
	if g2 := update(map[string]any{"projectId": "p2"}); g2.ProjectID != "p2" || env.member(g2, "A") != env.member(ng, "A") || len(env.fake.launches) != before {
		t.Fatalf("目录没变只改项目 ID 时不应重开会话：%+v", g2)
	}
	g3 := update(map[string]any{"projectDir": ""})
	if g3.ProjectDir != "" || g3.ProjectID != "" || !strings.HasSuffix(env.fake.launches[len(env.fake.launches)-1].CWD, env.bots["B"].ID) {
		t.Fatalf("解除绑定后成员回到各自目录：%+v", g3)
	}
}

func TestGroupMemberGetsFreshBriefAfterMemoryChange(t *testing.T) {
	env := newGroupEnv(t, "A", "B")
	g := createGroupIn(t, env, "攻关", t.TempDir(), "A", "B")
	env.send(g, "@A 你好")
	sa := env.fake.awaitStart(t)
	if p := lastPrompt(env, sa); strings.Contains(p, "你的设定或记忆有更新") {
		t.Fatalf("启动时已经带上身份与记忆，第一轮不用再补：\n%s", p)
	}
	env.fake.finish(sa, "你好")
	env.messages(g, 2)

	args := map[string]any{"id": env.bots["A"].ID, "op": "add", "text": "用户喜欢简短的回答。"}
	if err := callRPC(t, env.h, "s1", RPCMemorySet, args, nil); err != nil {
		t.Fatal(err)
	}
	env.send(g, "@A 再说一句")
	env.fake.awaitStart(t)
	if p := lastPrompt(env, sa); !strings.Contains(p, "你的设定或记忆有更新") || !strings.Contains(p, "用户喜欢简短的回答。") {
		t.Fatalf("记忆变了，下一轮应补上最新的：\n%s", p)
	}
	env.fake.finish(sa, "好")
	env.messages(g, 4)
	env.send(g, "@A 第三句")
	env.fake.awaitStart(t)
	if p := lastPrompt(env, sa); strings.Contains(p, "你的设定或记忆有更新") {
		t.Fatalf("补过一次后不再重复：\n%s", p)
	}
	env.fake.finish(sa, "嗯")
}

func TestGroupRelayCarriesTeamContext(t *testing.T) {
	env := newGroupEnv(t, "A", "B")
	dir := t.TempDir()
	g := createGroupIn(t, env, "攻关", dir, "A", "B")
	env.send(g, "@A 修好登录页，再让 B 补测试")
	sa := env.fake.awaitStart(t)
	pa := lastPrompt(env, sa)
	for _, want := range []string{"这一轮用户要做的事：@A 修好登录页，再让 B 补测试", "项目目录：" + dir, handoffOpen, "改了："} {
		if !strings.Contains(pa, want) {
			t.Fatalf("A 的输入缺少 %q：\n%s", want, pa)
		}
	}
	env.fake.finish(sa, "改好了，@B 补一下测试。\n\n"+handoffOpen+"\n做了：修了登录页的跳转\n改了：web/login.go、web/login_test.go\n决定：登录失败统一回 401\n"+handoffClose)

	sb := env.fake.awaitStart(t)
	if sb != env.member(g, "B") {
		t.Fatalf("A 的回复 @B 后应由 B 接力：%s", sb)
	}
	msgs := env.messages(g, 2)
	if reply := msgs[1]; reply.Text != "改好了，@B 补一下测试。" || !strings.Contains(reply.Handoff, "web/login.go") {
		t.Fatalf("交接记录应收走存起来，不进群消息正文：%+v", reply)
	}
	pb := lastPrompt(env, sb)
	for _, want := range []string{
		"【A】做了：修了登录页的跳转；改了：web/login.go、web/login_test.go；决定：登录失败统一回 401",
		"已经定下的：\n  · 登录失败统一回 401",
		"这一轮用户要做的事：@A 修好登录页",
	} {
		if !strings.Contains(pb, want) {
			t.Fatalf("B 接力时应知道 A 改了什么、定了什么，缺少 %q：\n%s", want, pb)
		}
	}
	if strings.Contains(pb, "【A】改好了，@B 补一下测试。\n"+handoffOpen) {
		t.Fatalf("群聊记录里不应出现交接记录原文：\n%s", pb)
	}
	// 交接记录里的 @ 不算点名，不会再叫醒别人。
	env.fake.finish(sb, "测试补好了\n"+handoffOpen+"\n做了：补了测试，@A 可以看看\n改了：web/login_test.go\n决定：无\n"+handoffClose)
	env.fake.noMoreStarts(t)
	if msgs := env.messages(g, 3); msgs[2].Text != "测试补好了" {
		t.Fatalf("B 的回复正文不应带交接记录：%+v", msgs[2])
	}
}

func TestSplitHandoff(t *testing.T) {
	cases := []struct{ in, text, note string }{
		{"只说一句", "只说一句", ""},
		{"正文\n<handoff>\n做了：x\n</handoff>", "正文", "做了：x"},
		{"正文\n<handoff>\n做了：没写结束标记", "正文", "做了：没写结束标记"},
		{"<handoff>做了：只有记录</handoff>", "做了：只有记录", "做了：只有记录"},
		{"前\n<handoff>决定：a</handoff>\n后", "前\n\n后", "决定：a"},
	}
	for _, c := range cases {
		if text, note := splitHandoff(c.in); text != c.text || note != c.note {
			t.Fatalf("splitHandoff(%q) = %q, %q; want %q, %q", c.in, text, note, c.text, c.note)
		}
	}
	if got := handoffDecisions("做了：x\n决定：无\n- 决定: 统一用 401\nDecided: none\nDecided: ship it"); !slices.Equal(got, []string{"统一用 401", "ship it"}) {
		t.Fatalf("handoffDecisions = %v", got)
	}
}
