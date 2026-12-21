package dialog_test

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/agent"
)

// 「以后不再问」管理弹窗叠在设置上、确认框又叠在它上面时的关闭顺序，以及名单在弹窗开着时变化后的样子。

const alwaysAllowSearchLabel = "搜索网站、文件或命令"

// openAlwaysAllowDialog 记下给定授权，再从设置常规页点「管理」打开管理弹窗。
func openAlwaysAllowDialog(t *testing.T, subjects ...string) *settingsHarness {
	t.Helper()
	h := newSettingsHarness(t)
	h.app.Settings.SettingsOpen = true
	h.app.Settings.SettingsSection = state.SecGeneral
	for _, subject := range subjects {
		if err := h.app.RT.Data.AlwaysAllow.Grant(agent.AlwaysAllowGrant{Subject: subject}); err != nil {
			t.Fatal(err)
		}
	}
	h.app.SyncSettingsSignals()
	h.settle()
	clickInSettingsPage(t, h, "管理")
	return h
}

func numberedCommands(n int) []string {
	subjects := make([]string, n)
	for i := range subjects {
		subjects[i] = "bash:make step-" + strconv.Itoa(i+1)
	}
	return subjects
}

func grantsLeft(h *settingsHarness) int { return len(h.app.RT.Data.AlwaysAllow.List()) }

func clickLabel(t *testing.T, h *settingsHarness, label string) {
	t.Helper()
	if err := h.tester.Click(label); err != nil {
		t.Fatalf("点「%s」失败：%v", label, err)
	}
	h.settle()
}

// 设置、管理弹窗、确认框叠着时，Escape 和点弹窗外侧每次都只关最上面一层，授权一条不动。
func TestAlwaysAllowEscapeAndOutsideClickCloseTopLayerOnly(t *testing.T) {
	h := openAlwaysAllowDialog(t, "bash:make check", "bash:go vet ./...")
	listed := func() bool { return h.tester.HasText("make check") }
	confirmShown := func() bool { return h.tester.HasText("撤销全部 2 项授权？") }
	for _, way := range []struct {
		name  string
		close func()
	}{
		{"Escape", func() { h.tester.Key(0, ui.KeyEscape) }},
		{"点弹窗外侧", func() { h.tester.ClickAt(ui.Point{X: 6, Y: 6}) }},
	} {
		if !listed() {
			clickInSettingsPage(t, h, "管理")
		}
		clickLabel(t, h, "全部撤销")
		if !confirmShown() {
			t.Fatalf("%s：点「全部撤销」应先弹确认框", way.name)
		}
		way.close()
		h.settle()
		if confirmShown() || !listed() {
			t.Fatalf("%s 应只关确认框、留着管理弹窗：确认框=%v 管理弹窗=%v", way.name, confirmShown(), listed())
		}
		way.close()
		h.settle()
		if listed() || !h.app.Settings.SettingsOpen {
			t.Fatalf("再一次%s应只关管理弹窗、留着设置：管理弹窗=%v 设置=%v", way.name, listed(), h.app.Settings.SettingsOpen)
		}
	}
	if n := grantsLeft(h); n != 2 {
		t.Fatalf("关弹窗不应撤销授权，剩余 %d 条", n)
	}
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.Settings.SettingsOpen {
		t.Fatal("子弹窗都关掉后，Escape 应关闭设置")
	}
}

// 满 6 条才给搜索框；开着弹窗撤到 5 条时搜索框留着，弹窗不收一截、「完成」不跳位；
// 关掉再开时按当时条数重新决定。
func TestAlwaysAllowSearchBoxStaysWhileDialogOpen(t *testing.T) {
	h := openAlwaysAllowDialog(t, numberedCommands(6)...)
	searchAt, ok := h.tester.Find(alwaysAllowSearchLabel)
	if !ok || searchAt.H <= 0 {
		t.Fatal("满 6 条应出现搜索框")
	}
	doneAt, _ := h.tester.Find("完成")
	if err := h.tester.Click("撤销"); err != nil {
		t.Fatal(err)
	}
	moved := func(a, b float32) bool { return a-b > 0.5 || b-a > 0.5 }
	for i := range 30 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		sr, ok := h.tester.Find(alwaysAllowSearchLabel)
		dr, _ := h.tester.Find("完成")
		if !ok || sr.H <= 0 || moved(sr.Y, searchAt.Y) || moved(dr.Y, doneAt.Y) {
			t.Fatalf("撤到 5 条后第 %d 帧：搜索框在=%v y %.1f→%.1f，完成 y %.1f→%.1f", i, ok, searchAt.Y, sr.Y, doneAt.Y, dr.Y)
		}
	}
	h.settle()
	if n := grantsLeft(h); n != 5 {
		t.Fatalf("点行内「撤销」应只撤一条，剩余 %d 条", n)
	}

	clickLabel(t, h, "完成")
	clickInSettingsPage(t, h, "管理")
	if !h.tester.HasText("make step-1") {
		t.Fatal("重开后应列出剩下的授权")
	}
	if _, ok := h.tester.Find(alwaysAllowSearchLabel); ok {
		t.Fatal("重开时不满 6 条不应出现搜索框")
	}
}

// 确认框开着时名单在别处被清空（如审批卡上撤销了最后一条），确认框自己收起，不显示「撤销全部 0 项」，
// 管理弹窗也不再被它拦着关不掉。
func TestAlwaysAllowConfirmFollowsExternalClear(t *testing.T) {
	h := openAlwaysAllowDialog(t, "bash:make check", "bash:go vet ./...")
	clickLabel(t, h, "全部撤销")
	if !h.tester.HasText("撤销全部 2 项授权？") {
		t.Fatal("点「全部撤销」应先弹确认框")
	}
	if err := h.app.RT.Data.AlwaysAllow.Clear(); err != nil {
		t.Fatal(err)
	}
	h.app.SyncSettingsSignals()
	h.settle()
	for _, stale := range []string{"撤销全部 2 项授权？", "撤销全部 0 项授权？"} {
		if h.tester.HasText(stale) {
			t.Fatalf("名单清空后不应再显示确认框 %q", stale)
		}
	}
	if !h.tester.HasText("已没有记住的授权") {
		t.Fatal("名单清空后管理弹窗应显示空状态")
	}
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.tester.HasText("已没有记住的授权") || !h.app.Settings.SettingsOpen {
		t.Fatal("确认框收起后，Escape 应能关掉管理弹窗且不关设置")
	}
}

// 写盘失败时名单还在：只收起确认框，管理弹窗留着让用户看到并重试，设置也不关。
func TestAlwaysAllowClearFailureKeepsDialog(t *testing.T) {
	h := openAlwaysAllowDialog(t, "bash:make check", "bash:go vet ./...")
	// 因为原子写的最后一步是把临时文件改名成目标文件，目标位置换成目录后这一步必然失败，各平台都不用改权限。
	target := filepath.Join(h.app.DataDir, "always_allow.json")
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	clickLabel(t, h, "全部撤销")
	clickLabel(t, h, "全部撤销")
	if n := grantsLeft(h); n != 2 {
		t.Fatalf("写盘失败不应改动名单，剩余 %d 条", n)
	}
	if h.tester.HasText("撤销全部 2 项授权？") {
		t.Fatal("写盘失败后应收起确认框")
	}
	if !h.tester.HasText("make check") || !h.app.Settings.SettingsOpen {
		t.Fatal("写盘失败时管理弹窗和设置都应留着")
	}
}

// 搜索时保住的列表高度在窗口缩小后作废：窗口拉矮再搜不到时，空状态仍在列表可见区域里，「完成」也在窗口内。
func TestAlwaysAllowEmptyStateFitsAfterWindowShrinks(t *testing.T) {
	h := openAlwaysAllowDialog(t, numberedCommands(8)...)
	if err := h.tester.Focus(alwaysAllowSearchLabel); err != nil {
		t.Fatal(err)
	}
	h.tester.Type("step")
	h.settle()
	const shortWindow = 430
	h.tester.Resize(1240, shortWindow)
	h.settle()
	clickLabel(t, h, "清空搜索")
	if err := h.tester.Focus(alwaysAllowSearchLabel); err != nil {
		t.Fatal(err)
	}
	h.tester.Type("zzz")
	h.settle()
	empty, ok := h.tester.Find("没有匹配的授权")
	if !ok {
		t.Fatal("搜不到时应提示没有匹配的授权")
	}
	search, _ := h.tester.Find(alwaysAllowSearchLabel)
	done, _ := h.tester.Find("完成")
	if done.Y+done.H > shortWindow {
		t.Fatalf("窗口拉矮后「完成」应仍在窗口内：bottom=%.1f", done.Y+done.H)
	}
	if mid := empty.Y + empty.H/2; mid < search.Y+search.H || mid > done.Y {
		t.Fatalf("窗口拉矮后空状态应在列表可见区域里：空状态中线 %.1f，搜索框底 %.1f，完成顶 %.1f", mid, search.Y+search.H, done.Y)
	}
}

// 滚到列表底部再搜索，唯一的匹配项要出现在列表可见区域里，不能停在视口上方。
func TestAlwaysAllowSearchAfterScrollShowsMatch(t *testing.T) {
	h := openAlwaysAllowDialog(t, numberedCommands(24)...)
	first, ok := h.tester.Find("make step-24")
	if !ok {
		t.Fatal("应列出最新记住的授权")
	}
	for range 6 {
		h.tester.Scroll(ui.Point{X: first.X + 40, Y: first.Y + first.H/2}, 0, 600)
		h.settle()
	}
	if top, _ := h.tester.Find("make step-24"); top.Y >= first.Y-1 {
		t.Fatalf("列表应已滚动：最新一条 y %.1f→%.1f", first.Y, top.Y)
	}
	if err := h.tester.Focus(alwaysAllowSearchLabel); err != nil {
		t.Fatal(err)
	}
	h.tester.Type("step-24")
	h.settle()
	match, ok := h.tester.Find("make step-24")
	search, _ := h.tester.Find(alwaysAllowSearchLabel)
	done, _ := h.tester.Find("完成")
	if !ok || match.Y < search.Y+search.H || match.Y+match.H > done.Y {
		t.Fatalf("滚动后再搜索，匹配项应在可见区域里：匹配 y %.1f，搜索框底 %.1f，完成顶 %.1f", match.Y, search.Y+search.H, done.Y)
	}
}
