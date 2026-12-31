// memory_test.go 验证记忆弹窗：分组列表、查看、编辑、删除与撤销、未保存确认、空状态与跳转设置。
package knowledge

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	corememory "plume/internal/core/commands/memory"
)

func (f *fixture) learn(texts ...string) {
	f.t.Helper()
	for _, text := range texts {
		f.now = f.now.Add(time.Second)
		if _, err := f.store.Learn(corememory.LearnInput{ProjectCWD: f.repo, Entry: text}); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *fixture) contents() []string {
	f.t.Helper()
	snap, err := readMemorySnapshot(f.store, f.repo)
	if err != nil {
		f.t.Fatal(err)
	}
	out := make([]string, 0, len(snap.items))
	for _, it := range snap.items {
		out = append(out, it.Content)
	}
	return out
}

const apiErrorDetail = "\n\n以前每个页面自己接错误，同一个 500 会弹两次，用户不知道看哪个。\n\n- 401、409 由页面处理，其余交给全局提示\n- 新接口不要在组件里写 `catch`，除非要改跳转\n\n**例外：** 上传进度条自己显示失败原因。"

func seedMemories(f *fixture) {
	f.learn("发布分支从 release 拉，不从 main 拉", "订单列表的分页从 1 开始，后端返回的 `total` 是字符串，用之前先转成数字",
		"跑端到端测试前先启动本地 mock 服务", "接口错误统一由 `api/client.ts` 抛出，页面不再各自弹提示")
	snap, err := readMemorySnapshot(f.store, f.repo)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.store.UpdateEntryContent(context.Background(), corememory.UpdateEntryInput{
		Scope: corememory.ScopeProject, ProjectCWD: f.repo, ID: snap.items[0].ID, Content: snap.items[0].Content + apiErrorDetail,
	}); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.store.AddUserEntry("回答用中文，先说结论"); err != nil {
		f.t.Fatal(err)
	}
}

func TestMemoryDialogBrowseEditAndReopen(t *testing.T) {
	f := newFixture(t)
	seedMemories(f)
	f.open(KindMemory, f.repo)
	f.want("记忆", "这个项目", "所有项目", "接口错误统一由 api/client.ts 抛出，页面不再各自弹提示", "项目记忆 · ", "编辑", "删除", "自动记忆已开启。", "去设置更改")
	f.snap("memory-view")

	f.tt.Key(0, ui.KeyDown)
	f.settle()
	f.click("编辑")
	if !f.tt.Focused("编辑") {
		t.Fatal("进入编辑后焦点应在输入框")
	}
	f.snap("memory-edit")
	multi := "先启动 mock\n\n**原因：** 不启动会连到线上。\n\n- 命令：pnpm mock"
	f.tt.Key(ui.Cmd, ui.KeyA)
	f.tt.Type(multi)
	f.settle()
	f.click("保存")
	f.want("先启动 mock", "删除")
	f.wantNo("取消")
	f.ctl.Close("main")
	f.settle()
	f.open(KindMemory, f.repo)
	f.click("先启动 mock")
	f.want("不启动会连到线上。")
	got := f.contents()
	if len(got) != 5 || got[1] != multi {
		t.Fatalf("多行编辑应原样保存且仍是一条、位置不变：%q", got)
	}
}

func TestMemoryDialogDeleteUndoAndConsecutiveDeletes(t *testing.T) {
	f := newFixture(t)
	seedMemories(f)
	before := f.contents()
	f.open(KindMemory, f.repo)
	f.tt.Key(0, ui.KeyDown)
	f.settle()
	f.click("删除")
	f.want("已删除，之后的对话不再使用", "撤销", "用之前先转成数字")
	f.wantNo("跑端到端测试前先启动本地 mock 服务")
	f.snap("memory-deleted")
	f.click("撤销")
	f.want("已恢复", "跑端到端测试前先启动本地 mock 服务")
	if got := f.contents(); strings.Join(got, "|") != strings.Join(before, "|") {
		t.Fatalf("撤销后顺序和内容应与删除前一致：%q", got)
	}
	f.tt.Advance(savedFeedbackDuration + 100*time.Millisecond)
	f.settle()
	f.wantNo("已恢复")

	f.click("删除")
	f.click("删除")
	f.click("撤销")
	if got := f.contents(); len(got) != len(before)-1 {
		t.Fatalf("连删两条后撤销应只恢复后一条：%q", got)
	}
}

func TestMemoryDialogGuardsUnsavedEditAndLastItemDelete(t *testing.T) {
	f := newFixture(t)
	f.learn("只有这一条", "另一条")
	f.open(KindMemory, f.repo)
	f.click("编辑")
	f.tt.Type("改了")
	f.settle()
	f.click("只有这一条")
	f.want("还有没保存的修改")
	f.snap("memory-unsaved")
	f.click("继续编辑")
	f.want("改了")
	f.tt.Key(0, ui.KeyEscape)
	f.settle()
	f.want("还有没保存的修改")
	f.click("放弃")
	if f.closed() {
		t.Fatal("编辑中按 Esc 只退出编辑，不关弹窗")
	}
	f.wantNo("改了", "取消")

	f.click("删除")
	f.click("删除")
	f.want("还没有记忆", "撤销")
	f.click("撤销")
	f.wantNo("还没有记忆")
	f.click("去设置更改")
	if !f.closed() || f.settings != 1 {
		t.Fatalf("应关闭弹窗并跳到设置：closed=%v settings=%d", f.closed(), f.settings)
	}
}

func TestMemoryDialogEmptyNoProjectAndTooLong(t *testing.T) {
	f := newFixture(t)
	f.open(KindMemory, f.repo)
	f.want("还没有记忆", "对话里学到的约定会出现在这里")
	f.wantNo("编辑", "删除")
	f.snap("memory-empty")
	f.ctl.Close("main")
	f.settle()

	seedMemories(f)
	if err := f.store.SaveSettings(corememory.Settings{}); err != nil {
		t.Fatal(err)
	}
	f.open(KindMemory, "")
	f.want("所有项目", "回答用中文，先说结论", "个人记忆 · ", "自动记忆已关闭。")
	f.wantNo("这个项目")
	f.click("编辑")
	f.tt.Type(strings.Repeat("长", corememory.MaxLearnEntryRunes+1))
	f.settle()
	f.click("保存")
	f.want(fmt.Sprintf("太长了，一条最多 %d 字", corememory.MaxLearnEntryRunes), "取消")
	f.tt.SetLocale("en")
	f.settle()
	f.want("Memory", "All projects", "Auto memory is off.", "Too long.")
}

func TestMemoryDialogHundredEntriesOpenAndMoveQuickly(t *testing.T) {
	f := newFixture(t)
	for i := range corememory.MaxLearnEntries {
		f.learn(fmt.Sprintf("第 %d 条约定：改动前先看谁在用", i))
	}
	f.open(KindMemory, f.repo)
	var worst time.Duration
	for range 40 {
		start := time.Now()
		f.tt.Key(0, ui.KeyDown)
		f.tt.Frame()
		worst = max(worst, time.Since(start))
	}
	f.settle()
	t.Logf("100 条记忆切换选中最慢 %v", worst)
	if strictWallClock() && worst > 250*time.Millisecond {
		t.Fatalf("切换选中卡顿：%v", worst)
	}
	if rect, ok := f.tt.Find("第 59 条约定：改动前先看谁在用"); !ok || rect.Y < 0 || rect.Y > 640 {
		t.Fatalf("方向键选中的条目应滚到可见处：%+v ok=%v", rect, ok)
	}
}
