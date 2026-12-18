// knowledge_test.go 验证配置页的记忆与技能：切到配置页才读取、记忆增改删与开关即时生效，
// 技能草稿的预览与确认、开关启停、「配置 · N」提示与插件通知后的刷新。
package bots

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// dispatchMemory 是 bots.memory.* 的内存实现，语义与插件一致：修改保持原位，序号对不上时拒绝。
func (b *fakeBridge) dispatchMemory(method string, raw json.RawMessage) (json.RawMessage, error, bool) {
	if method != rpcMemory && method != rpcMemorySet {
		return nil, nil, false
	}
	var req memoryArgs
	_ = json.Unmarshal(raw, &req)
	if b.memory == nil {
		b.memory = map[string][]string{}
	}
	entries := slices.Clone(b.memory[req.ID])
	if method == rpcMemorySet {
		switch req.Op {
		case memoryAdd:
			entries = append(entries, req.Text)
		case memoryEdit, memoryDelete:
			if req.Index < 0 || req.Index >= len(entries) || entries[req.Index] != req.Old {
				return nil, errors.New("changed"), true
			}
			if req.Op == memoryEdit {
				entries[req.Index] = req.Text
			} else {
				entries = slices.Delete(entries, req.Index, req.Index+1)
			}
		}
		b.memory[req.ID] = entries
	}
	off := false
	if i := b.find(req.ID); i >= 0 {
		off = b.bots[i].MemoryOff
	}
	out, err := json.Marshal(memoryState{Enabled: !off, Entries: entries})
	return out, err, true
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

func TestConfigMemoryLoadsOnShowEditsAndToggles(t *testing.T) {
	rec := seedBot("b000000000001", "小狐", "fox", "s-1", 1)
	bridge := newFakeBridge(rec)
	bridge.memory = map[string][]string{rec.ID: {"喜欢简短的回答"}}
	e := newBotsEnv(t, bridge, newFakeHost())
	if n := bridge.count(rpcMemory); n != 0 {
		t.Fatalf("对话页不该读取记忆，got %d", n)
	}
	e.click("配置")
	if n := bridge.count(rpcMemory); n != 1 || !e.tt.HasText("喜欢简短的回答") || !e.tt.HasText("1 条") {
		t.Fatalf("切到配置页应读取一次记忆: loads=%d texts=%q", n, e.tt.Texts())
	}

	e.click("添加记忆")
	if !e.tt.Focused("记忆") {
		t.Fatal("新增记忆的输入框应自动获得焦点")
	}
	e.tt.Type("回答用中文")
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if got := bridge.memory[rec.ID]; !slices.Equal(got, []string{"喜欢简短的回答", "回答用中文"}) || !e.tt.HasText("回答用中文") {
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
	if got := bridge.memory[rec.ID]; !slices.Equal(got, []string{"回答越短越好", "回答用中文"}) {
		t.Fatalf("修改应保持原位: %v", got)
	}

	e.click("修改")
	e.tt.Key(0, ui.KeyEscape)
	e.settle()
	if got := bridge.memory[rec.ID]; len(got) != 2 || e.tt.HasText("写一条要它长期记住的事，回车保存") {
		t.Fatalf("Esc 应放弃修改: %v", got)
	}

	e.click("删除")
	if got := bridge.memory[rec.ID]; !slices.Equal(got, []string{"回答用中文"}) {
		t.Fatalf("删除失败: %v", got)
	}

	info, ok := e.tt.AccessByRole(ui.RoleSwitch, "记住聊过的事")
	if !ok {
		t.Fatal("找不到记忆开关")
	}
	e.tt.ClickAt(info.Bounds.Center())
	e.settle()
	if args := bridge.lastArgs(rpcUpdate); args["memoryOff"] != true || !bridge.bots[0].MemoryOff {
		t.Fatalf("关掉记忆应立即保存: %v", args)
	}
	if !e.tt.HasText("已关闭：它不会记住新的事，也不会用到已记住的 1 条。重新打开就能接着用。") || e.tt.HasText("回答用中文") {
		t.Fatalf("关掉后应只留一句说明: %q", e.tt.Texts())
	}
	if e.tt.HasText("添加记忆") {
		t.Fatal("关掉后不能再添加")
	}
	e.tt.ClickAt(info.Bounds.Center())
	e.settle()
	if bridge.bots[0].MemoryOff || !e.tt.HasText("回答用中文") {
		t.Fatalf("重新打开后应列出已记住的内容: %q", e.tt.Texts())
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
