// knowledge_test.go 验证配置页的记忆与技能：切到配置页才读取、记忆增改删与开关即时生效，
// 技能草稿的预览与确认、开关启停、「配置 · N」提示与插件通知后的刷新。
package bots

import (
	"cmp"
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
	if !slices.Contains([]string{rpcSkills, rpcSkillSet, rpcSkillDraft, rpcSkillSave, rpcSkillDelete}, method) {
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
			res.Skills = append(res.Skills, skillItem{Name: d.Name, Description: d.Description, Content: d.Content, Enabled: true})
		}
	case rpcSkillSave:
		item := skillItem{Name: req.Name, Description: req.Description, Content: req.Content, Enabled: true}
		at := slices.IndexFunc(res.Skills, func(x skillItem) bool { return x.Name == cmp.Or(req.Original, req.Name) })
		switch {
		case req.Original == "" && at >= 0:
			return nil, errors.New("exists"), true
		case req.Original != "" && at < 0:
			return nil, errors.New("not found"), true
		case at >= 0:
			item.Enabled = res.Skills[at].Enabled
			res.Skills[at] = item
		default:
			res.Skills = append(res.Skills, item)
		}
	case rpcSkillDelete:
		res.Skills = slices.DeleteFunc(res.Skills, func(x skillItem) bool { return x.Name == req.Name })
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
	e.tt.Resize(1100, 1600) // 配置弹窗跟窗口一样高，加高窗口让记忆区不用滚动就能点到
	e.settle()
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
	if !e.tt.HasText("配置 · 1") || !e.tt.HasText("等你确认") || !e.tt.HasText("小狐 想记下一个技能：weekly-report") {
		t.Fatalf("有待确认草稿时标签、左栏和对话里都应提示: %q", e.tt.Texts())
	}
	before := bridge.count(rpcSkills)
	e.click("配置 · 1")
	if bridge.count(rpcSkills) != before+1 || !e.tt.HasText("待确认 · 1") || !e.tt.HasText("translate") {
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

	// 拍档在对话里提了新草稿：插件通知后列表与技能区都刷新。
	res := bridge.skills[rec.ID]
	res.Drafts = append(res.Drafts, skillDraft{Name: "code-review", Description: "按清单审代码", Content: "1. 先看测试"})
	bridge.bots[0].PendingSkills = 1
	before = bridge.count(rpcSkills)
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

func TestChatDraftCardEnablesWithoutLeavingChat(t *testing.T) {
	rec := seedBot("b000000000001", "小狐", "fox", "s-1", 1)
	rec.PendingSkills = 2
	bridge := newFakeBridge(rec)
	bridge.skills = map[string]*skillsResult{rec.ID: {Drafts: []skillDraft{
		{Name: "weekly-report", Description: "整理周报", Content: "先列出本周完成的事", ProposedAt: 3},
		{Name: "code-review", Description: "按清单审代码", Content: "1. 先看测试", ProposedAt: 2},
	}}}
	e := newBotsEnv(t, bridge, newFakeHost())
	if !e.tt.HasText("小狐 想记下一个技能：weekly-report") || !e.tt.HasText("整理周报") || !e.tt.HasText("还有 1 份待确认") {
		t.Fatalf("对话里应提示最新的一份草稿和剩余数量: %q", e.tt.Texts())
	}
	e.click("查看内容")
	if !e.tt.HasText("先列出本周完成的事") {
		t.Fatalf("展开后应显示草稿内容: %q", e.tt.Texts())
	}
	e.click("启用")
	if args := bridge.lastArgs(rpcSkillDraft); args["name"] != "weekly-report" || args["accept"] != true {
		t.Fatalf("启用草稿的参数异常: %v", args)
	}
	if !e.tt.HasText("小狐 想记下一个技能：code-review") || e.tt.HasText("还有 1 份待确认") || e.tt.HasText("1. 先看测试") {
		t.Fatalf("处理完一份后应换成下一份、收起内容: %q", e.tt.Texts())
	}
	e.click("丢弃")
	ws := e.workspace()
	if e.tt.HasText("想记下一个技能") || ws.tab.Peek() != tabChat || e.tt.HasText("配置 · 1") {
		t.Fatalf("草稿处理完卡片应消失，且一直留在对话里: %q", e.tt.Texts())
	}
	e.assertClean()
}

func TestConfigSkillsAddEditAndDelete(t *testing.T) {
	rec := seedBot("b000000000001", "小狐", "fox", "s-1", 1)
	bridge := newFakeBridge(rec)
	bridge.skills = map[string]*skillsResult{rec.ID: {Skills: []skillItem{{Name: "translate", Description: "中英互译", Content: "保留术语", Enabled: true}}}}
	e := newBotsEnv(t, bridge, newFakeHost())
	e.tt.Resize(1100, 1600)
	e.settle()
	e.click("配置")
	e.click("添加技能")
	e.tt.Type("Weekly")
	e.settle()
	e.click("保存")
	if bridge.count(rpcSkillSave) != 0 {
		t.Fatal("名字不合规时不能保存")
	}
	e.focusField("技能名称")
	for range len("Weekly") {
		e.tt.Key(0, ui.KeyBackspace)
	}
	e.tt.Type("translate")
	e.settle()
	if !e.tt.HasText("已经有叫 translate 的技能了") {
		t.Fatalf("重名时应直接说出来: %q", e.tt.Texts())
	}
	for range len("translate") {
		e.tt.Key(0, ui.KeyBackspace)
	}
	e.tt.Type("weekly-report")
	e.focusField("什么时候用")
	e.tt.Type("整理每周进展")
	e.focusField("做法")
	e.tt.Type("1. 列出完成的事")
	e.settle()
	e.click("保存")
	args := bridge.lastArgs(rpcSkillSave)
	if args["name"] != "weekly-report" || args["description"] != "整理每周进展" || args["content"] != "1. 列出完成的事" || args["original"] != nil {
		t.Fatalf("添加技能的参数异常: %v", args)
	}
	if e.tt.HasText("什么时候用") || !e.tt.HasText("weekly-report") {
		t.Fatalf("保存后应关闭弹窗并列出新技能: %q", e.tt.Texts())
	}

	info, ok := e.tt.AccessByRole(ui.RoleButton, "修改技能")
	if !ok {
		t.Fatal("找不到「修改技能」")
	}
	e.tt.ClickAt(info.Bounds.Center())
	e.settle()
	e.focusField("什么时候用")
	e.tt.Type("，周五用")
	e.settle()
	e.click("保存")
	if args := bridge.lastArgs(rpcSkillSave); args["original"] != "translate" || args["description"] != "中英互译，周五用" || args["content"] != "保留术语" {
		t.Fatalf("修改技能应带上原名和原内容: %v", args)
	}

	info, ok = e.tt.AccessByRole(ui.RoleButton, "删除")
	if !ok {
		t.Fatal("找不到删除按钮")
	}
	e.tt.ClickAt(info.Bounds.Center())
	e.settle()
	if !e.tt.HasText("它以后不会再用这个技能，内容也一起删掉。") {
		t.Fatalf("删除前应确认并说清后果: %q", e.tt.Texts())
	}
	e.click("删除")
	if args := bridge.lastArgs(rpcSkillDelete); args["name"] != "translate" {
		t.Fatalf("删除技能的参数异常: %v", args)
	}
	if e.tt.HasText("中英互译，周五用") || e.tt.HasText("它以后不会再用这个技能，内容也一起删掉。") {
		t.Fatalf("删除后弹窗关闭、技能消失: %q", e.tt.Texts())
	}
	e.assertClean()
}
