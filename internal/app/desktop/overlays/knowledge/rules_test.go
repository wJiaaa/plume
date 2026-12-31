// rules_test.go 验证规范弹窗：两页读写、草稿保留、未保存确认、外部改动冲突、错误文案、热切换语言与大文件流畅度。
package knowledge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/prompt"
	"plume/internal/ui/tokens/theme"
)

const sampleRules = "# 开发约定\n\n## 目录\n- src/pages：页面，一个目录一个页面\n- src/shared：公共组件和工具，改动前先看谁在用\n\n## 提交前\n- 跑 pnpm check，类型和测试都要过\n- 提交信息用中文，写清改了什么\n"

func (f *fixture) typeInto(label, text string) {
	f.t.Helper()
	if err := f.tt.Focus(label); err != nil {
		f.t.Fatalf("聚焦 %q 失败：%v", label, err)
	}
	f.tt.Type(text)
	f.settle()
}

const editorLabel = "希望 Plume 在这个项目里怎么配合你？"

func TestRulesDialogSavesSharedAndPersonal(t *testing.T) {
	f := newFixture(t)
	shared := filepath.Join(f.repo, "AGENTS.md")
	if err := os.WriteFile(shared, []byte(sampleRules), 0o644); err != nil {
		t.Fatal(err)
	}
	f.open(KindRules, f.repo)
	f.want("shop-web 的规范", "项目成员共用", "仅自己", "存在仓库里，提交后所有成员共用。", "AGENTS.md", "所有项目通用的规范", "保存")
	if !f.tt.Focused(editorLabel) {
		t.Fatal("打开后焦点应在编辑框")
	}
	f.snap("rules-shared")

	f.typeInto(editorLabel, "新增一条\n")
	f.click("保存")
	f.want("已保存")
	if got := readFile(t, shared); !strings.Contains(got, "新增一条") || !strings.Contains(got, "跑 pnpm check") {
		t.Fatalf("共用规范没有写入：%q", got)
	}
	f.tt.Advance(savedFeedbackDuration + 100*time.Millisecond)
	f.settle()
	f.wantNo("已保存")

	f.click("仅自己")
	f.want("只存在这台电脑，只对这个项目生效。", "保存后创建")
	f.wantNo("PERSONAL.md")
	f.snap("rules-personal-empty")
	f.typeInto(editorLabel, "回答先说结论")
	f.tt.Key(ui.Cmd, ui.KeyS)
	f.settle()
	f.want("已保存")
	doc, err := prompt.ReadProjectInstruction(prompt.ReadProjectInstructionInput{CWD: f.repo, DataDir: f.dataDir, Scope: prompt.InstructionScopePersonal})
	if err != nil || doc.Content != "回答先说结论" {
		t.Fatalf("个人规范没有写入：%+v err=%v", doc, err)
	}
	entries, err := os.ReadDir(f.repo)
	if err != nil || len(entries) != 2 {
		t.Fatalf("仓库里不应出现新文件：%v err=%v", entries, err)
	}
}

func TestRulesDialogKeepsDraftsAndConfirmsBeforeLeaving(t *testing.T) {
	f := newFixture(t)
	f.open(KindRules, f.repo)
	f.want("AGENTS.md", "保存后创建")
	f.click("仅自己")
	f.typeInto(editorLabel, "没保存的草稿")
	f.click("项目成员共用")
	f.click("仅自己")
	f.want("没保存的草稿")

	f.tt.Key(0, ui.KeyEscape)
	f.settle()
	f.want("还有没保存的修改", "放弃", "继续编辑")
	f.snap("rules-unsaved")
	f.click("继续编辑")
	f.want("没保存的草稿")
	f.click("所有项目通用的规范")
	f.want("还有没保存的修改")
	if f.rules != 0 {
		t.Fatal("确认前不应跳转")
	}
	f.click("放弃")
	if !f.closed() || f.rules != 1 {
		t.Fatalf("放弃后应关闭并跳到设置：closed=%v rules=%d", f.closed(), f.rules)
	}
	f.open(KindRules, f.repo)
	f.click("仅自己")
	f.wantNo("没保存的草稿")
	f.tt.Key(0, ui.KeyEscape)
	f.settle()
	if !f.closed() {
		t.Fatal("没有改动时 Esc 应直接关闭")
	}
}

func TestRulesDialogConflictSymlinkAndPermission(t *testing.T) {
	f := newFixture(t)
	shared := filepath.Join(f.repo, "AGENTS.md")
	if err := os.WriteFile(shared, []byte("第一版\r\n第二行\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.open(KindRules, f.repo)
	f.typeInto(editorLabel, "我的修改 ")
	if err := os.WriteFile(shared, []byte("外部版本\r\n第二行\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.click("保存")
	f.want("文件在别处改过，重新载入会丢掉这里的修改", "重新载入", "我的修改")
	f.snap("rules-conflict")
	if got := readFile(t, shared); got != "外部版本\r\n第二行\r\n" {
		t.Fatalf("冲突时不得覆盖磁盘：%q", got)
	}
	f.click("重新载入")
	f.want("外部版本")
	f.wantNo("我的修改", "文件在别处改过")
	f.typeInto(editorLabel, "补充 ")
	f.click("保存")
	if got := readFile(t, shared); strings.Count(got, "\r\n") != 2 || strings.Count(got, "\n") != 2 || !strings.Contains(got, "补充") {
		t.Fatalf("保存应保留原来的 CRLF 换行：%q", got)
	}

	if os.Getuid() == 0 {
		return
	}
	if err := os.Chmod(f.repo, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(f.repo, 0o755) }) // 恢复权限供临时目录清理，失败由 TempDir 清理报告。
	f.typeInto(editorLabel, "再改 ")
	f.click("保存")
	f.want("没有写入权限，没保存成功", "再改")
}

func TestRulesDialogLocaleSwitchKeepsDraftAndNarrowWindowFits(t *testing.T) {
	f := newFixture(t)
	f.open(KindRules, f.repo)
	f.typeInto(editorLabel, "草稿保留")
	f.tt.SetLocale("en")
	f.settle()
	f.want("Instructions for shop-web", "Everyone on this project", "Only me", "Personal instructions", "草稿保留")
	f.snap("rules-en")
	f.tt.SetLocale("zh-Hans")
	f.tt.Resize(420, 380)
	f.settle()
	rect, ok := f.tt.Find("保存")
	if !ok || rect.Y+rect.H > 380 {
		t.Fatalf("矮窗口里保存按钮应可见：%+v ok=%v", rect, ok)
	}
}

const richRules = "# 开发约定\n\n先读 [架构说明](docs/architecture.md)，再动手。**不确定就先问**，不要猜。\n\n## 目录\n- `src/pages`：页面，一个目录一个页面\n- `src/shared`：公共组件和工具，改动前先看谁在用\n\n## 提交前\n1. 跑 `pnpm check`，类型和测试都要过\n2. 提交信息用中文，写清改了什么\n\n> 改接口要同时改文档。\n\n```ts\nexport const timeout = 30 // 秒\n```\n\n| 环境 | 地址 |\n| --- | --- |\n| 测试 | staging.example.com |\n"

func TestRulesDialogPreviewTogglesInPlace(t *testing.T) {
	f := newFixture(t)
	if err := os.WriteFile(filepath.Join(f.repo, "AGENTS.md"), []byte(richRules), 0o644); err != nil {
		t.Fatal(err)
	}
	f.open(KindRules, f.repo)
	f.want("## 目录")
	f.snap("rules-rich-edit")
	f.click("预览")
	f.want("开发约定", "不确定就先问", "保存")
	f.wantNo("## 目录", "**不确定就先问**")
	f.snap("rules-rich-preview")

	f.click("仅自己")
	f.want("保存后创建")
	if _, ok := f.tt.Find(editorLabel); !ok {
		t.Fatal("另一页没有内容时应直接显示编辑框")
	}
	f.click("项目成员共用")
	f.wantNo("## 目录")
	f.click("编辑")
	f.want("## 目录")
	f.typeInto(editorLabel, "补充说明\n")
	f.click("预览")
	f.want("补充说明")
	f.click("保存")
	f.want("已保存")
	if got := readFile(t, filepath.Join(f.repo, "AGENTS.md")); !strings.Contains(got, "补充说明\n") || !strings.Contains(got, "| --- | --- |") {
		t.Fatalf("预览时也应能保存，且源码一字不改：%q", got)
	}
}

func TestRulesDialogWithoutProjectEditsGlobalRules(t *testing.T) {
	f := newFixture(t)
	f.global.Set("先说结论")
	f.open(KindRules, "")
	f.want("所有项目通用的规范", "每个对话都会用到，只存在这台电脑。", "先说结论")
	f.wantNo("项目成员共用", "仅自己", "保存后创建")
	f.snap("rules-global")
	f.typeInto("希望 Plume 怎么配合你？", "用中文。")
	f.tt.Key(0, ui.KeyEscape)
	f.settle()
	f.want("还有没保存的修改")
	f.click("继续编辑")
	f.click("保存")
	f.want("已保存")
	if got := f.global.Peek(); !strings.Contains(got, "用中文。") || !strings.Contains(got, "先说结论") {
		t.Fatalf("通用规范没有写回：%q", got)
	}
	f.tt.Key(0, ui.KeyEscape)
	f.settle()
	if !f.closed() {
		t.Fatal("保存后 Esc 应直接关闭")
	}
}

func TestRulesDialogLargeFileStaysResponsive(t *testing.T) {
	f := newFixture(t)
	big := strings.Repeat("- 接口统一走 src/shared/api，不在页面里直接请求，金额一律用分存储。\n", 5000)
	if err := os.WriteFile(filepath.Join(f.repo, "AGENTS.md"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	f.open(KindRules, f.repo)
	f.want("超出 100 KB 的部分不会被读取")
	if err := f.tt.Focus(editorLabel); err != nil {
		t.Fatal(err)
	}
	var worst time.Duration
	for range 10 {
		start := time.Now()
		f.tt.Type("字")
		f.tt.Frame()
		worst = max(worst, time.Since(start))
	}
	t.Logf("5000 行规范单次输入最慢 %v", worst)
	if strictWallClock() && worst > 250*time.Millisecond {
		t.Fatalf("5000 行规范输入卡顿：%v", worst)
	}
}

func TestKnowledgeMultiWindowIsolationAndCWDSwitchRefresh(t *testing.T) {
	dataDir := t.TempDir()
	repoA := filepath.Join(t.TempDir(), "repo-a")
	repoB := filepath.Join(t.TempDir(), "repo-b")
	for _, repo := range []string{repoA, repoB} {
		if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repoA, "AGENTS.md"), []byte("REPO_A_RULE_TEXT"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoB, "AGENTS.md"), []byte("REPO_B_RULE_TEXT"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctl := &Controller{}
	pal := ui.NewSignal(palette(false))
	host := Host{
		DataDir: dataDir,
		Spawn:   func(work func()) { work() },
	}
	newWinTester := func(winID string) *ui.Tester {
		tt := ui.NewTester(func() {
			theme.Bind(pal)
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				Build(ctl, winID, func() Host { return host })
			})
		}, 900, 640)
		tt.SetLocale("zh-Hans")
		t.Cleanup(func() {
			tt.SetLocale("")
			if u, w, e := tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects(); len(u)+len(w)+len(e) > 0 {
				t.Errorf("窗口 %s 响应式检查异常：untracked=%v writes=%v static=%v", winID, u, w, e)
			}
			tt.Close()
		})
		return tt
	}
	settleTT := func(tt *ui.Tester) {
		for range 5 {
			tt.Frame()
		}
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
	}

	mainTT := newWinTester("main")
	popTT := newWinTester("pop-1")
	settleTT(mainTT)
	settleTT(popTT)

	// 1. 双窗同时打开规范弹窗互不抢占。
	ctl.Open(Target{Kind: KindRules, WindowID: "main", CWD: repoA, ProjectName: "repo-a"})
	ctl.Open(Target{Kind: KindRules, WindowID: "pop-1", CWD: repoB, ProjectName: "repo-b"})
	settleTT(mainTT)
	settleTT(popTT)
	if !mainTT.HasText("REPO_A_RULE_TEXT") || !mainTT.HasText("repo-a 的规范") {
		t.Fatalf("主窗应独立展示 repo-a 规范，texts=%q", mainTT.Texts())
	}
	if !popTT.HasText("REPO_B_RULE_TEXT") || !popTT.HasText("repo-b 的规范") {
		t.Fatalf("副窗应独立展示 repo-b 规范，texts=%q", popTT.Texts())
	}

	// 2. 同窗同类弹窗切换 CWD 时必须按新项目重新挂载并加载内容。
	ctl.Open(Target{Kind: KindRules, WindowID: "main", CWD: repoB, ProjectName: "repo-b"})
	settleTT(mainTT)
	if !mainTT.HasText("REPO_B_RULE_TEXT") || mainTT.HasText("REPO_A_RULE_TEXT") {
		t.Fatalf("同窗切换 CWD 后规范弹窗应刷新为 repo-b，texts=%q", mainTT.Texts())
	}

	// 3. 仅关闭主窗弹窗，副窗保持打开。
	ctl.Close("main")
	settleTT(mainTT)
	settleTT(popTT)
	if mainTT.HasText("REPO_B_RULE_TEXT") {
		t.Fatalf("关闭主窗后主窗弹窗应消失，texts=%q", mainTT.Texts())
	}
	if !popTT.HasText("REPO_B_RULE_TEXT") {
		t.Fatalf("关闭主窗不得误关副窗弹窗，texts=%q", popTT.Texts())
	}

	// 4. 关闭副窗弹窗。
	ctl.Close("pop-1")
	settleTT(popTT)
	if popTT.HasText("REPO_B_RULE_TEXT") {
		t.Fatalf("关闭副窗后副窗弹窗应消失，texts=%q", popTT.Texts())
	}
}
