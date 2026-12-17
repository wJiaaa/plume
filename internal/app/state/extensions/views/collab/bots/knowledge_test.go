// knowledge_test.go 验证配置页的记忆与技能：切到配置页才读取、记忆增改删、项目记忆关闭时只读，
// 技能草稿的预览与确认、开关启停、「配置 · N」提示与插件通知后的刷新。
package bots

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// applyMemory 是 Deps.Memory 的内存实现，语义与宿主一致：修改是先删旧条再追加新条。
func (h *fakeHost) applyMemory(sid string, op MemoryOp, done func(MemoryState, error)) {
	h.memOps = append(h.memOps, op)
	entries := h.memory[sid]
	var err error
	switch op.Kind {
	case MemoryAdd:
		entries = append(entries, op.Text)
	case MemoryEdit, MemoryDelete:
		if op.Index < 0 || op.Index >= len(entries) || entries[op.Index] != op.Old {
			err = errors.New("changed")
			break
		}
		entries = slices.Delete(slices.Clone(entries), op.Index, op.Index+1)
		if op.Kind == MemoryEdit {
			entries = append(entries, op.Text)
		}
	}
	h.memory[sid] = entries
	done(MemoryState{Enabled: !h.memOff, Entries: slices.Clone(entries)}, err)
}

func (b *fakeBridge) dispatchSkills(method string, raw json.RawMessage) (json.RawMessage, error, bool) {
	if method != rpcSkills && method != rpcSkillSet && method != rpcSkillDraft {
		return nil, nil, false
	}
	var req skillArgs
	_ = json.Unmarshal(raw, &req)
	res := b.skills[req.ID]
	if res == nil {
		res = &skillsResult{}
		if b.skills == nil {
			b.skills = map[string]*skillsResult{}
		}
		b.skills[req.ID] = res
	}
	switch method {
	case rpcSkillSet:
		for i := range res.Skills {
			if res.Skills[i].Name == req.Name {
				res.Skills[i].Enabled = req.Enabled
			}
		}
	case rpcSkillDraft:
		i := slices.IndexFunc(res.Drafts, func(d skillDraft) bool { return d.Name == req.Name })
		if i < 0 {
			return nil, errors.New("not found"), true
		}
		d := res.Drafts[i]
		res.Drafts = slices.Delete(res.Drafts, i, i+1)
		if req.Accept {
			res.Skills = append(res.Skills, skillItem{Name: d.Name, Description: d.Description, Enabled: true})
		}
	}
	out, err := json.Marshal(res)
	return out, err, true
}

func (e *botsEnv) memoryLoads() int {
	n := 0
	for _, op := range e.host.memOps {
		if op.Kind == MemoryLoad {
			n++
		}
	}
	return n
}

func TestConfigMemoryLoadsOnShowAndEdits(t *testing.T) {
	bridge := newFakeBridge(seedBot("b000000000001", "小狐", "fox", "s-1", 1))
	host := newFakeHost()
	host.memory["s-1"] = []string{"喜欢简短的回答"}
	e := newBotsEnv(t, bridge, host)
	if n := e.memoryLoads(); n != 0 {
		t.Fatalf("对话页不该读取记忆，got %d", n)
	}
	e.click("配置")
	if n := e.memoryLoads(); n != 1 || !e.tt.HasText("喜欢简短的回答") || !e.tt.HasText("1 条") {
		t.Fatalf("切到配置页应读取一次记忆: loads=%d texts=%q", n, e.tt.Texts())
	}

	e.click("添加记忆")
	if !e.tt.Focused("记忆") {
		t.Fatal("新增记忆的输入框应自动获得焦点")
	}
	e.tt.Type("回答用中文")
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if got := host.memory["s-1"]; !slices.Equal(got, []string{"喜欢简短的回答", "回答用中文"}) || !e.tt.HasText("回答用中文") {
		t.Fatalf("新增失败: %v", got)
	}

	e.click("修改")
	if !e.tt.Focused("记忆") {
		t.Fatal("修改记忆的输入框应自动获得焦点")
	}
	e.tt.Key(ui.Cmd, ui.KeyA)
	e.tt.Type("回答越短越好")
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if got := host.memory["s-1"]; !slices.Equal(got, []string{"回答用中文", "回答越短越好"}) {
		t.Fatalf("修改应先删旧条再追加新条: %v", got)
	}

	e.click("修改")
	e.tt.Key(0, ui.KeyEscape)
	e.settle()
	if got := host.memory["s-1"]; len(got) != 2 || e.tt.HasText("写一条要它长期记住的事，回车保存") {
		t.Fatalf("Esc 应放弃修改: %v", got)
	}

	e.click("删除")
	if got := host.memory["s-1"]; !slices.Equal(got, []string{"回答越短越好"}) {
		t.Fatalf("删除失败: %v", got)
	}

	host.memOff = true
	e.click("对话")
	e.click("配置")
	if !e.tt.HasText("项目记忆已在「设置 › 记忆」里关闭，它现在不会读写这些记忆。") {
		t.Fatalf("项目记忆关闭时应提示: %q", e.tt.Texts())
	}
	if err := e.tt.Click("添加记忆"); err == nil {
		e.settle()
		if e.tt.Focused("记忆") {
			t.Fatal("项目记忆关闭时不能添加")
		}
	}
	e.assertClean()
}

func TestConfigSkillsDraftAcceptToggleAndRefresh(t *testing.T) {
	rec := seedBot("b000000000001", "小狐", "fox", "s-1", 1)
	rec.PendingSkills = 1
	bridge := newFakeBridge(rec)
	bridge.skills = map[string]*skillsResult{rec.ID: {
		Skills: []skillItem{{Name: "translate", Description: "中英互译", Enabled: true}},
		Drafts: []skillDraft{{Name: "weekly-report", Description: "整理周报", Content: "## 步骤\n\n先列出本周完成的事", ProposedAt: 2}},
	}}
	e := newBotsEnv(t, bridge, newFakeHost())
	e.tt.Resize(1100, 1600) // 配置页很长，加高窗口让技能区不用滚动就能点到
	e.settle()
	if !e.tt.HasText("配置 · 1") || !e.tt.HasText("等你确认") || bridge.count(rpcSkills) != 0 {
		t.Fatalf("有待确认草稿时标签和左栏都应提示，且对话页不读技能: %q", e.tt.Texts())
	}
	e.click("配置 · 1")
	if bridge.count(rpcSkills) != 1 || !e.tt.HasText("待确认 · 1") || !e.tt.HasText("weekly-report") || !e.tt.HasText("translate") {
		t.Fatalf("配置页应列出草稿与技能: %q", e.tt.Texts())
	}

	e.click("查看内容")
	if !e.tt.HasText("先列出本周完成的事") {
		t.Fatalf("展开后应显示草稿内容: %q", e.tt.Texts())
	}
	e.click("启用")
	if args := bridge.lastArgs(rpcSkillDraft); args["name"] != "weekly-report" || args["accept"] != true {
		t.Fatalf("确认草稿的参数异常: %v", args)
	}
	if e.tt.HasText("待确认 · 1") || e.tt.HasText("配置 · 1") || e.tt.HasText("等你确认") || !e.tt.HasText("配置") {
		t.Fatalf("确认后草稿、标签和左栏的提示都应消失: %q", e.tt.Texts())
	}

	info, ok := e.tt.AccessByRole(ui.RoleSwitch, "启用「translate」")
	if !ok {
		t.Fatal("找不到 translate 的开关")
	}
	e.tt.ClickAt(info.Bounds.Center())
	e.settle()
	if args := bridge.lastArgs(rpcSkillSet); args["name"] != "translate" || args["enabled"] == true {
		t.Fatalf("停用技能的参数异常: %v", args)
	}

	// 智能体在对话里提了新草稿：插件通知后列表与技能区都刷新。
	res := bridge.skills[rec.ID]
	res.Drafts = append(res.Drafts, skillDraft{Name: "code-review", Description: "按清单审代码", Content: "1. 先看测试"})
	bridge.bots[0].PendingSkills = 1
	before := bridge.count(rpcSkills)
	bridge.emitChanged()
	e.settle()
	if bridge.count(rpcSkills) <= before || !e.tt.HasText("code-review") || !e.tt.HasText("配置 · 1") {
		t.Fatalf("插件通知后应重新读取: %q", e.tt.Texts())
	}
	e.click("丢弃")
	if args := bridge.lastArgs(rpcSkillDraft); args["name"] != "code-review" || args["accept"] == true {
		t.Fatalf("丢弃草稿的参数异常: %v", args)
	}
	e.assertClean()
}
