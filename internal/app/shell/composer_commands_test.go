package shell

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	deskwin "plume/internal/app/desktop/windows"
	setdialog "plume/internal/app/settings/dialog"
	sidebarproj "plume/internal/app/sidebar/projects"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func writeTestCommandFile(t *testing.T, dir, rel, content string) string {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return full
}

func TestComposerCommandTriggerBoundariesAndMenuRanking(t *testing.T) {
	// 1. 触发词与边界校验。
	if got := chatcomposer.ParseComposerTrigger("`/cl", -1); got.Kind != state.TriggerNone {
		t.Fatalf("反引号内的 / 不应触发补全：got=%+v", got)
	}
	if got := chatcomposer.ParseComposerTrigger("看看 `foo $my", -1); got.Kind != state.TriggerNone {
		t.Fatalf("未闭合反引号内的 $ 不应触发补全：got=%+v", got)
	}
	if got := chatcomposer.ParseComposerTrigger("看看 `foo` $my", -1); got.Kind != state.TriggerDollar || got.Query != "my" {
		t.Fatalf("闭合反引号后的 $ 应正常触发：got=%+v", got)
	}
	if got := chatcomposer.ParseComposerTrigger("/clear", 3); got.Kind != state.TriggerNone {
		t.Fatalf("光标紧贴后续非空白字符时不应触发补全：got=%+v", got)
	}
	if got := chatcomposer.ParseComposerTrigger("/cl foo", 3); got.Kind != state.TriggerSlash || got.Query != "cl" {
		t.Fatalf("光标后为空白时应正常触发 / 补全：got=%+v", got)
	}
	if got := chatcomposer.ParseComposerTrigger("/a/b", -1); got.Kind != state.TriggerNone {
		t.Fatalf("含路径斜杠时不应触发命令补全：got=%+v", got)
	}
	if got := chatcomposer.ParseComposerTrigger("/中文", -1); got.Kind != state.TriggerNone {
		t.Fatalf("含中文字符时不应触发命令补全：got=%+v", got)
	}
	if got := chatcomposer.ParseComposerTrigger("/git:commit-v2_a", -1); got.Kind != state.TriggerSlash || got.Query != "git:commit-v2_a" {
		t.Fatalf("合法命名空间命令词应触发 / 补全：got=%+v", got)
	}

	// 条件空格插入校验。
	if next, cur := chatcomposer.ApplyCompletionInsert("/rev", 0, 4, "/review"); next != "/review " || cur != len([]rune("/review ")) {
		t.Fatalf("末尾插入应补空格：next=%q cur=%d", next, cur)
	}
	if next, cur := chatcomposer.ApplyCompletionInsert("/rev foo", 0, 4, "/review"); next != "/review foo" || cur != len([]rune("/review")) {
		t.Fatalf("后方已有空格时不应重复加空格：next=%q cur=%d", next, cur)
	}

	// 2. 四种来源标签 + 5 档相关性排序 + 空匹配不弹框 + 打开 / 强制现读磁盘。
	claudeHome := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claudeHome)

	h := newHarness(t)
	h.app.setGateway(testGateway)
	workDir := t.TempDir()
	sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, workDir)

	writeTestCommandFile(t, filepath.Join(workDir, ".plume", "commands"), "rev.md", "---\ndescription: 精确匹配\n---\nExact\n")
	writeTestCommandFile(t, filepath.Join(h.app.DataDir, "commands"), "review.md", "---\ndescription: 前缀匹配\nargument-hint: <file>\n---\nPrefix\n")
	writeTestCommandFile(t, filepath.Join(workDir, ".claude", "commands"), "git/revise.md", "---\ndescription: 分段前缀\n---\nSegPrefix\n")
	writeTestCommandFile(t, filepath.Join(claudeHome, "commands"), "myrev.md", "---\ndescription: 名称包含\n---\nContains\n")
	writeTestCommandFile(t, filepath.Join(workDir, ".plume", "commands"), "audit.md", "---\ndescription: 执行 rev 复核\n---\nDescMatch\n")

	h.tester.Frame()
	if err := h.tester.Focus("消息"); err != nil {
		t.Fatal(err)
	}
	h.tester.Type("/")
	h.tester.Frame()
	h.applyUntil("加载四来源命令", func() bool { return !h.app.Composer.Ac.ExtCacheLoading && len(h.app.Composer.Ac.Commands) == 5 })
	h.tester.Frame()

	m := locales.In("zh")
	if !h.app.Composer.Ac.Open {
		t.Fatalf("输入 / 应弹出命令菜单")
	}
	for _, want := range []string{"/clear", "/commands", m.CmdSourceProject(), m.CmdSourcePersonal(), m.CmdSourceClaudeProject(), m.CmdSourceClaudePersonal()} {
		if !h.tester.HasText(want) {
			t.Fatalf("命令菜单应展示 %q，画面上是 %q", want, h.tester.Texts())
		}
	}
	if h.tester.HasText(m.CmdGroupCustom()) {
		t.Fatalf("极简命令菜单不应再渲染冗余分组标题 %q", m.CmdGroupCustom())
	}

	// 验证 5 档相关性排序：rev (0) > review (1) > git:revise (2) > myrev (3) > audit (4)。
	h.tester.Type("rev")
	h.tester.Frame()
	gotTitles := make([]string, len(h.app.Composer.Ac.Items))
	for i, it := range h.app.Composer.Ac.Items {
		gotTitles[i] = it.Title
	}
	wantTitles := []string{"/rev", "/review", "/git:revise", "/myrev", "/audit"}
	if strings.Join(gotTitles, ",") != strings.Join(wantTitles, ",") {
		t.Fatalf("5 档排序顺序错误：got=%v want=%v", gotTitles, wantTitles)
	}
	if h.tester.HasText(m.CmdGroupCustom()) {
		t.Fatalf("有筛选词时不应渲染分组标题 %q", m.CmdGroupCustom())
	}

	// 无匹配时不弹空菜单。
	h.tester.Type("zzzznotfound")
	h.tester.Frame()
	if h.app.Composer.Ac.Open {
		t.Fatalf("无匹配命令时不应弹出空菜单：items=%+v", h.app.Composer.Ac.Items)
	}

	// 8s TTL 内在磁盘新建命令，清空并重新敲 / 应立即强制刷新。
	writeTestCommandFile(t, filepath.Join(workDir, ".plume", "commands"), "fresh-now.md", "---\ndescription: 新建命令\n---\nFresh\n")
	h.app.Composer.PendingDraft = ""
	h.app.Composer.PendingDraftSet = true
	h.app.Composer.Input = ""
	h.notifyAll()
	h.tester.Frame()
	h.tester.Type("/")
	h.tester.Frame()
	h.applyUntil("重开 / 立即现读新命令", func() bool {
		if h.app.Composer.Ac.ExtCacheLoading {
			return false
		}
		for _, c := range h.app.Composer.Ac.Commands {
			if c.Name == "fresh-now" {
				return true
			}
		}
		return false
	})
}

func TestComposerCommandKeyboardTabEnterEscapeAndArgHint(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())

	h := newHarness(t)
	h.app.setGateway(testGateway)
	workDir := t.TempDir()
	sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, workDir)

	writeTestCommandFile(t, filepath.Join(workDir, ".plume", "commands"), "review.md", "---\ndescription: 审查文件\nargument-hint: <file>\n---\n审查目标：$1\n")
	writeTestCommandFile(t, filepath.Join(workDir, ".plume", "commands"), "git/commit.md", "---\ndescription: 生成提交\n---\n生成提交信息\n")

	chatcomposer.EnsureLocalExtensionsLoaded(&h.app.App, &h.app.chat.composer)
	h.applyUntil("预加载命令", func() bool { return !h.app.Composer.Ac.ExtCacheLoading && len(h.app.Composer.Ac.Commands) == 2 })

	// 1. Tab 仅补全填词（含条件空格），Escape 关闭菜单。
	h.tester.Frame()
	if err := h.tester.Focus("消息"); err != nil {
		t.Fatal(err)
	}
	h.tester.Type("/rev")
	h.tester.Frame()
	if !h.app.Composer.Ac.Open {
		t.Fatal("输入 /rev 应打开补全菜单")
	}
	h.tester.Key(0, ui.KeyEscape)
	h.tester.Frame()
	if h.app.Composer.Ac.Open {
		t.Fatal("按 Escape 应关闭补全菜单")
	}

	// 重新输入 /rev 按 Tab 补全成 "/review "，且输入框内不再渲染多余灰色参数提示行（需求 #007）。
	h.app.Composer.PendingDraft = ""
	h.app.Composer.PendingDraftSet = true
	h.app.Composer.Input = ""
	h.notifyAll()
	h.tester.Frame()
	h.tester.Type("/rev")
	h.tester.Frame()
	h.tester.Key(0, ui.KeyTab)
	h.tester.Frame()
	if h.app.Composer.Input != "/review " {
		t.Fatalf("Tab 应补全为 \"/review \"，实际 %q", h.app.Composer.Input)
	}
	if h.tester.HasText("/review <file>") {
		t.Fatalf("需求 #007 移除输入框内冗余参数提示行后，不应再渲染 /review <file>，画面上是 %q", h.tester.Texts())
	}
	if name, hint, ok := chatcomposer.ActiveCommandArgHint(&h.app.App, &h.app.chat.composer, locales.In("zh")); !ok || name != "review" || hint != "<file>" {
		t.Fatalf("纯逻辑 ActiveCommandArgHint 应仍可解析 /review <file>：ok=%v name=%q hint=%q", ok, name, hint)
	}

	// 输入参数后，ActiveCommandArgHint 立即清空。
	h.tester.Type("main.go")
	h.tester.Frame()
	if _, _, ok := chatcomposer.ActiveCommandArgHint(&h.app.App, &h.app.chat.composer, locales.In("zh")); ok {
		t.Fatalf("输入参数后 ActiveCommandArgHint 应清空")
	}

	// 2. 未打全（/rev）按 Enter 仅补全为 "/review " 不发送。
	h.app.Composer.PendingDraft = ""
	h.app.Composer.PendingDraftSet = true
	h.app.Composer.Input = ""
	h.notifyAll()
	h.tester.Frame()
	h.tester.Type("/rev")
	h.tester.Frame()
	h.tester.Key(0, ui.KeyEnter)
	h.tester.Frame()
	if h.app.Composer.Input != "/review " || h.app.CurrentView() != nil {
		t.Fatalf("未打全按 Enter 应仅补全不发送：input=%q view=%v", h.app.Composer.Input, h.app.CurrentView())
	}

	// 3. 打全唯一末段 /commit（命中 git:commit）按 Enter 直接提交展开。
	h.app.Composer.PendingDraft = ""
	h.app.Composer.PendingDraftSet = true
	h.app.Composer.Input = ""
	h.notifyAll()
	h.tester.Frame()
	h.tester.Type("/commit")
	h.tester.Frame()
	if !h.app.Composer.Ac.Open || len(h.app.Composer.Ac.Items) == 0 || h.app.Composer.Ac.Items[0].Title != "/git:commit" {
		t.Fatalf("输入 /commit 应高亮 /git:commit：open=%v items=%+v", h.app.Composer.Ac.Open, h.app.Composer.Ac.Items)
	}
	h.tester.Key(0, ui.KeyEnter)
	go func() {
		h.model.next <- "完成"
		close(h.model.next)
	}()
	h.applyUntil("唯一末段 /commit 直接提交并展开", func() bool {
		v := h.app.CurrentView()
		return v != nil && len(v.Messages) >= 2 && v.Messages[0].Text == "生成提交信息" && v.Messages[1].Done
	})
}

func TestComposerBuiltinClearAndCommandsValidation(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())

	h := newHarness(t)
	// 故意不连 Magpie（无模型），验证内置命令不受模型缺失阻塞。
	s1 := seedTestSession(t, h, "已有会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hello"}}, Timestamp: time.Now().UnixMilli() - 2000},
	})
	h.app.sessions.OpenSession(s1.ID)
	h.applyUntil("加载会话", func() bool { return !h.app.CurrentView().Loading })
	h.settle()

	m := locales.In("zh")

	// 1. /clear 带参数：弹 warning Toast，保留输入且不切换会话。
	if err := h.tester.Focus("消息"); err != nil {
		t.Fatal(err)
	}
	h.tester.Type("/clear extra")
	h.tester.Frame()
	h.tester.Key(0, ui.KeyEnter)
	if h.app.CurrentID != s1.ID || h.app.Composer.Input != "/clear extra" {
		t.Fatalf("/clear 带参数应保留输入与当前会话：id=%q input=%q", h.app.CurrentID, h.app.Composer.Input)
	}
	if !h.tester.HasText(m.CmdNoArgs()) {
		t.Fatalf("/clear 带参数应渲染警告 Toast %q，画面上是 %q", m.CmdNoArgs(), h.tester.Texts())
	}
	// 同时直接核对 Toast 语义类型为 warning。
	h.app.PendingToasts = nil
	h.app.turns.SendFromComposer("/clear extra")
	if len(h.app.PendingToasts) == 0 || h.app.PendingToasts[0].Type != "warning" || h.app.PendingToasts[0].Title != m.CmdNoArgs() {
		t.Fatalf("/clear 带参数应产生 warning Toast：toasts=%+v", h.app.PendingToasts)
	}
	h.app.PendingToasts = nil

	// 2. /clear 带附件：未打全 /cl 按 Enter 先补全为 "/clear "，再按 Enter 执行校验弹 warning Toast 并保留输入与附件。
	h.app.Composer.PendingDraft = ""
	h.app.Composer.PendingDraftSet = true
	h.app.Composer.Input = ""
	h.app.Composer.Attachments = []state.PendingAttachment{{Id: "att-1", Name: "a.txt", TextBody: "abc"}}
	h.notifyAll()
	h.tester.Frame()
	h.tester.Type("/cl")
	h.tester.Frame()
	h.tester.Key(0, ui.KeyEnter)
	h.tester.Frame()
	if h.app.CurrentID != s1.ID || h.app.Composer.Input != "/clear " || len(h.app.Composer.Attachments) != 1 {
		t.Fatalf("未打全 /cl 按 Enter 应仅补全为 \"/clear \"：id=%q input=%q atts=%d", h.app.CurrentID, h.app.Composer.Input, len(h.app.Composer.Attachments))
	}
	h.tester.Key(0, ui.KeyEnter)
	h.tester.Frame()
	if h.app.CurrentID != s1.ID || h.app.Composer.Input != "/clear " || len(h.app.Composer.Attachments) != 1 {
		t.Fatalf("/clear 带附件应保留输入与附件且不切会话：id=%q input=%q atts=%d", h.app.CurrentID, h.app.Composer.Input, len(h.app.Composer.Attachments))
	}
	if !h.tester.HasText(m.CmdNoFiles()) {
		t.Fatalf("/clear 带附件应渲染警告 Toast %q，画面上是 %q", m.CmdNoFiles(), h.tester.Texts())
	}
	h.app.PendingToasts = nil
	h.app.turns.SendFromComposer("/clear")
	if len(h.app.PendingToasts) == 0 || h.app.PendingToasts[0].Type != "warning" || h.app.PendingToasts[0].Title != m.CmdNoFiles() {
		t.Fatalf("/clear 带附件应产生 warning Toast：toasts=%+v", h.app.PendingToasts)
	}
	h.app.PendingToasts = nil
	h.app.Composer.Attachments = nil

	// 3. /commands 带参数：弹 error Toast，保留输入且不打开设置页。
	h.app.Composer.PendingDraft = ""
	h.app.Composer.PendingDraftSet = true
	h.app.Composer.Input = ""
	h.notifyAll()
	h.tester.Frame()
	h.tester.Type("/commands extra")
	h.tester.Frame()
	h.tester.Key(0, ui.KeyEnter)
	if h.app.Settings.SettingsOpen || h.app.Composer.Input != "/commands extra" {
		t.Fatalf("/commands 带参数不应打开设置页并应保留输入：open=%v input=%q", h.app.Settings.SettingsOpen, h.app.Composer.Input)
	}
	h.app.PendingToasts = nil
	h.app.turns.SendFromComposer("/commands extra")
	if len(h.app.PendingToasts) == 0 || h.app.PendingToasts[0].Type != "error" || h.app.PendingToasts[0].Title != m.CmdNoArgs() {
		t.Fatalf("/commands 带参数应产生 error Toast：toasts=%+v", h.app.PendingToasts)
	}
	h.app.PendingToasts = nil

	// 4. /commands 无参数（无模型也可执行）：清空输入框并打开设置页 commands 章节。
	h.app.Composer.PendingDraft = ""
	h.app.Composer.PendingDraftSet = true
	h.app.Composer.Input = ""
	h.notifyAll()
	h.tester.Frame()
	h.tester.Type("/commands")
	h.tester.Frame()
	h.tester.Key(0, ui.KeyEnter)
	if !h.app.Settings.SettingsOpen || h.app.Settings.SettingsSection != state.SettingsSectionID("commands") || h.app.Composer.Input != "" {
		t.Fatalf("/commands 应清空输入并打开 commands 设置页：open=%v sec=%q input=%q", h.app.Settings.SettingsOpen, h.app.Settings.SettingsSection, h.app.Composer.Input)
	}
}

func TestComposerFreshExpandPlaceholdersConflictAndUnreadable(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())

	h := newHarness(t)
	h.app.setGateway(testGateway)
	workDir := t.TempDir()
	sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, workDir)

	// 1. 先预热空缓存，随后在磁盘新建多个命令，验证发送时现读生效。
	chatcomposer.EnsureLocalExtensionsLoaded(&h.app.App, &h.app.chat.composer)
	h.applyUntil("预热空命令缓存", func() bool { return !h.app.Composer.Ac.ExtCacheLoading && !h.app.Composer.Ac.ExtCacheAt.IsZero() })

	cmdDir := filepath.Join(workDir, ".plume", "commands")
	writeTestCommandFile(t, cmdDir, "tpl.md", "---\ndescription: 占位符测试\n---\nA=$1 B=$2 ALL=$ARGUMENTS AT=$@\n")
	writeTestCommandFile(t, cmdDir, "append.md", "请分析下面的内容")
	writeTestCommandFile(t, cmdDir, "git/commit.md", "git 提交模板：$ARGUMENTS")

	// 单遍防重替换：$1 包含 "$2" 字面量不被二次替换。
	gotTpl, handled := chatcomposer.ExpandComposerText(&h.app.App, &h.app.chat.composer, `/tpl "$2" second`)
	if handled || gotTpl != "A=$2 B=second ALL=\"$2\" second AT=\"$2\" second" {
		t.Fatalf("单遍占位符替换结果不符：handled=%v got=%q", handled, gotTpl)
	}

	// 无占位符模板末尾追加参数。
	gotAppend, handled := chatcomposer.ExpandComposerText(&h.app.App, &h.app.chat.composer, "/append 这段改动")
	if handled || gotAppend != "请分析下面的内容\n\n这段改动" {
		t.Fatalf("无占位符模板应末尾追加参数：handled=%v got=%q", handled, gotAppend)
	}

	// 唯一末段 /commit 命中 git:commit。
	gotUnique, handled := chatcomposer.ExpandComposerText(&h.app.App, &h.app.chat.composer, "/commit 修复竞态")
	if handled || gotUnique != "git 提交模板：修复竞态" {
		t.Fatalf("唯一末段 /commit 应展开 git:commit：handled=%v got=%q", handled, gotUnique)
	}

	// 双末段冲突（新增 svn/commit.md）原文照发。
	writeTestCommandFile(t, cmdDir, "svn/commit.md", "svn 提交模板：$ARGUMENTS")
	gotConflict, handled := chatcomposer.ExpandComposerText(&h.app.App, &h.app.chat.composer, "/commit 修复竞态")
	if handled || gotConflict != "/commit 修复竞态" {
		t.Fatalf("双末段冲突应原文照发：handled=%v got=%q", handled, gotConflict)
	}

	// 2. 不可读命令文件：通过 sendFromComposer 异步现读报错并恢复保留用户输入、附件与引文。
	if os.Geteuid() != 0 {
		brokenPath := writeTestCommandFile(t, cmdDir, "broken.md", "secret")
		if err := os.Chmod(brokenPath, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(brokenPath, 0o600) })

		h.app.Composer.Input = "/broken arg"
		h.app.Composer.Attachments = []state.PendingAttachment{{Id: "att-1", Name: "x.txt", TextBody: "hi"}}
		h.app.Composer.Quotes = []state.DraftQuote{{Id: "q-1", Text: "引文"}}
		h.app.PendingToasts = nil
		h.app.turns.SendFromComposer("/broken arg")
		var gotToast ui.Toast
		h.applyUntil("等待不可读命令报错并恢复草稿", func() bool {
			if !h.app.Composer.Ac.Expanding && len(h.app.PendingToasts) > 0 {
				gotToast = h.app.PendingToasts[0]
				return true
			}
			return false
		})
		if gotToast.Type != "error" || gotToast.Title == "" {
			t.Fatalf("不可读命令应弹 error Toast：got=%+v", gotToast)
		}
		if h.app.Composer.Input != "/broken arg" || len(h.app.Composer.Attachments) != 1 || len(h.app.Composer.Quotes) != 1 {
			t.Fatalf("不可读命令失败后应完整恢复用户输入/附件/引文：input=%q atts=%d quotes=%d", h.app.Composer.Input, len(h.app.Composer.Attachments), len(h.app.Composer.Quotes))
		}
	}
}

type blockingMultiTurnModel struct {
	mu      sync.Mutex
	turns   int
	started chan int
	release chan struct{}
}

func (m *blockingMultiTurnModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	m.mu.Lock()
	m.turns++
	turn := m.turns
	m.mu.Unlock()
	m.started <- turn

	select {
	case <-ctx.Done():
		return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopAborted, Timestamp: time.Now().UnixMilli()}, nil
	case <-m.release:
		onText("ok")
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "ok"}}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli()}, nil
	}
}

func TestComposerBusyDeliverySteerVsFollowUpAndCmdEnter(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())

	h := newHarness(t)
	bm := &blockingMultiTurnModel{
		started: make(chan int, 8),
		release: make(chan struct{}),
	}
	t.Cleanup(func() { close(bm.release) })
	h.app.NewModel = func(gateway magpie.Gateway, modelID string) agent.Model {
		return bm
	}
	h.app.setGateway(testGateway)

	workDir := t.TempDir()
	sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, workDir)
	cmdDir := filepath.Join(workDir, ".plume", "commands")
	writeTestCommandFile(t, cmdDir, "nudge.md", "---\ndeliver: steer\n---\n立即纠偏：$ARGUMENTS\n")
	writeTestCommandFile(t, cmdDir, "later.md", "---\ndeliver: followUp\n---\n延后跟进：$ARGUMENTS\n")
	writeTestCommandFile(t, cmdDir, "plain.md", "默认投递：$ARGUMENTS\n")

	// 开启第 1 轮并停在运行中。
	h.app.turns.SendFromComposer("第 1 轮普通消息")
	select {
	case <-bm.started:
	case <-time.After(3 * time.Second):
		t.Fatal("第 1 轮未启动")
	}
	view := h.app.CurrentView()
	if view == nil || view.Cancel == nil {
		t.Fatal("第 1 轮应处于运行态")
	}

	// 1. deliver: followUp 排进队列，不打断当前轮。
	h.app.turns.SendFromComposerWithMode("/later 任务A", false)
	h.applyUntil("followUp 入队", func() bool { return !h.app.Composer.Ac.Expanding && len(view.Queue) == 1 })
	if view.Queue[0].Text != "延后跟进：任务A" || view.PendingSendNow != nil {
		t.Fatalf("followUp 应入队不打断：queue=%+v pendingSendNow=%+v", view.Queue, view.PendingSendNow)
	}

	// 2. 默认无 deliver 且普通 Enter（later=false）：对齐 Electron 走步骤边界插话（Steered=true 排在 followUp 之前，不强停当前步）。
	h.app.turns.SendFromComposerWithMode("/plain 任务B", false)
	h.applyUntil("默认命令步骤边界插话入队", func() bool { return !h.app.Composer.Ac.Expanding && len(view.Queue) == 2 })
	if view.Queue[0].Text != "默认投递：任务B" || !view.Queue[0].Steered || view.PendingSendNow != nil {
		t.Fatalf("默认 Enter 应走步骤边界插话且不强停：queue=%+v pendingSendNow=%+v", view.Queue, view.PendingSendNow)
	}

	// 3. deliver: steer 但按 ⌘+Enter（later=true）：仍排进普通队尾（Steered=false），不打断当前轮。
	h.app.turns.SendFromComposerWithMode("/nudge 稍后处理", true)
	h.applyUntil("⌘+Enter steer 强制入队", func() bool { return !h.app.Composer.Ac.Expanding && len(view.Queue) == 3 })
	if view.Queue[2].Text != "立即纠偏：稍后处理" || view.Queue[2].Steered || view.PendingSendNow != nil {
		t.Fatalf("⌘+Enter 下 steer 应强制排队：queue=%+v pendingSendNow=%+v", view.Queue, view.PendingSendNow)
	}

	// 4. deliver: steer 且普通提交（later=false）：对齐 Electron 走步骤边界插话（Steered=true，紧跟在已有插话后、followUp 前，不强制 Cancel 当前步）。
	h.app.turns.SendFromComposerWithMode("/nudge 立刻改方向", false)
	h.applyUntil("steer 写入步骤边界插话队列", func() bool { return !h.app.Composer.Ac.Expanding && len(view.Queue) == 4 })
	if view.Queue[1].Text != "立即纠偏：立刻改方向" || !view.Queue[1].Steered || view.PendingSendNow != nil {
		t.Fatalf("deliver: steer 应以步骤边界插话排队且不强停：queue=%+v pendingSendNow=%+v", view.Queue, view.PendingSendNow)
	}
	if view.Cancel == nil {
		t.Fatal("步骤边界插话不应强制取消正在执行的第 1 轮当前步")
	}
}

func TestComposerBuiltinPopupPreservesTrailingArgs(t *testing.T) {
	h := newHarness(t)
	h.app.Composer.Input = "/commands 多余的话"
	h.app.Composer.Ac.Open = true
	h.app.Composer.Ac.Trigger = state.ComposerTrigger{Kind: state.TriggerSlash, StartRune: 0, EndRune: len([]rune("/commands")), Query: "commands"}
	chatcomposer.ApplyAutocompleteFromClick(&h.app.App, &h.app.chat.composer, state.AcItem{Id: "cmd-commands", Kind: state.AcKindManage, Title: "/commands"})
	if h.app.Settings.SettingsOpen || h.app.Composer.Input != "/commands 多余的话" {
		t.Fatalf("点击 /commands 应仅填词而不打开设置并保留输入：open=%v input=%q", h.app.Settings.SettingsOpen, h.app.Composer.Input)
	}
	h.app.turns.SubmitComposer(h.app.Composer.Input, false, nil)
	if h.app.Settings.SettingsOpen || h.app.Composer.Input != "/commands 多余的话" {
		t.Fatalf("带尾部参数提交 /commands 应拒绝打开设置并保留输入：open=%v input=%q", h.app.Settings.SettingsOpen, h.app.Composer.Input)
	}
}

func TestComposerAutocompleteNoReopenBlurEscapeAndClickFocus(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())

	h := newHarness(t)
	h.app.setGateway(testGateway)
	workDir := t.TempDir()
	proj := sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, workDir)
	writeTestCommandFile(t, filepath.Join(workDir, ".plume", "commands"), "review.md", "---\ndescription: 代码审查\nargument-hint: <file>\n---\nReview: $ARGUMENTS\n")

	s1, err := h.store.CreateInProject(context.Background(), proj.ID, proj.Path)
	if err != nil {
		t.Fatal(err)
	}
	list, err := h.store.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h.app.Sessions = list
	h.app.sessions.OpenSession(s1.ID)
	h.applyUntil("加载会话", func() bool { return !h.app.CurrentView().Loading })
	chatcomposer.EnsureLocalExtensionsLoaded(&h.app.App, &h.app.chat.composer)
	h.applyUntil("加载命令", func() bool { return !h.app.Composer.Ac.ExtCacheLoading && len(h.app.Composer.Ac.Commands) == 1 })
	h.settle()

	// 1. Finding #4：光标后已有空白时按 Tab 填词，下一帧菜单不得复弹。
	h.app.Composer.PendingDraft = "/rev foo"
	h.app.Composer.PendingDraftSet = true
	h.app.Composer.Ac.PendingCursor = len([]rune("/rev"))
	h.app.Composer.PendingFocus = true
	h.notifyAll()
	h.tester.Frame()
	if !h.app.Composer.Ac.Open || h.app.Composer.Ac.Trigger.Query != "rev" {
		t.Fatalf("光标在 /rev| foo 时应打开补全菜单：open=%v trig=%+v", h.app.Composer.Ac.Open, h.app.Composer.Ac.Trigger)
	}
	h.tester.Key(0, ui.KeyTab)
	h.tester.Frame()
	if h.app.Composer.Input != "/review foo" || h.app.Composer.Ac.Open {
		t.Fatalf("Tab 补全后不应复弹菜单：input=%q open=%v", h.app.Composer.Input, h.app.Composer.Ac.Open)
	}
	h.tester.Frame()
	if h.app.Composer.Ac.Open {
		t.Fatalf("Tab 补全后的再下一帧也不应复弹菜单：open=%v trig=%+v", h.app.Composer.Ac.Open, h.app.Composer.Ac.Trigger)
	}

	// 2. Finding #4：光标后已有空白时鼠标点击补全，下一帧菜单同样不得复弹，且输入框保持聚焦。
	h.app.Composer.PendingDraft = "/rev bar"
	h.app.Composer.PendingDraftSet = true
	h.app.Composer.Ac.PendingCursor = len([]rune("/rev"))
	h.app.Composer.PendingFocus = true
	h.notifyAll()
	h.tester.Frame()
	if !h.app.Composer.Ac.Open || !h.tester.HasText("/review") {
		t.Fatalf("光标在 /rev| bar 时应列出 /review：open=%v texts=%q", h.app.Composer.Ac.Open, h.tester.Texts())
	}
	if err := h.tester.Click("/review"); err != nil {
		t.Fatalf("点击 /review 失败：%v", err)
	}
	h.tester.Frame()
	if h.app.Composer.Input != "/review bar" || h.app.Composer.Ac.Open || !h.tester.Focused("消息") {
		t.Fatalf("点击 /review 后应填词、关闭菜单且保持聚焦：input=%q open=%v focused=%v", h.app.Composer.Input, h.app.Composer.Ac.Open, h.tester.Focused("消息"))
	}
	h.tester.Frame()
	if h.app.Composer.Ac.Open {
		t.Fatalf("点击补全后的再下一帧不应复弹菜单")
	}

	// 3. Finding #5 & #17：点击 /clear 与 /commands 仅填词不立即执行，且输入框不丢焦点；打全再按 Enter 才执行。
	h.app.Composer.PendingDraft = "/cl"
	h.app.Composer.PendingDraftSet = true
	h.app.Composer.Ac.PendingCursor = len([]rune("/cl"))
	h.app.Composer.PendingFocus = true
	h.notifyAll()
	h.tester.Frame()
	if err := h.tester.Click("/clear"); err != nil {
		t.Fatalf("点击 /clear 失败：%v", err)
	}
	h.tester.Frame()
	if h.app.Composer.Input != "/clear " || h.app.CurrentID != s1.ID || !h.tester.Focused("消息") {
		t.Fatalf("点击 /clear 应仅填词不切会话且保持聚焦：input=%q id=%q focused=%v", h.app.Composer.Input, h.app.CurrentID, h.tester.Focused("消息"))
	}

	h.app.Composer.PendingDraft = "/co"
	h.app.Composer.PendingDraftSet = true
	h.app.Composer.Ac.PendingCursor = len([]rune("/co"))
	h.app.Composer.PendingFocus = true
	h.notifyAll()
	h.tester.Frame()
	if err := h.tester.Click("/commands"); err != nil {
		t.Fatalf("点击 /commands 失败：%v", err)
	}
	h.tester.Frame()
	if h.app.Composer.Input != "/commands " || h.app.Settings.SettingsOpen || !h.tester.Focused("消息") {
		t.Fatalf("点击 /commands 应仅填词不打开设置且保持聚焦：input=%q settingsOpen=%v focused=%v", h.app.Composer.Input, h.app.Settings.SettingsOpen, h.tester.Focused("消息"))
	}

	// 未打全 /co 按 Enter 仅填词为 "/commands "，再次按 Enter 才打开命令设置。
	h.app.Composer.PendingDraft = "/co"
	h.app.Composer.PendingDraftSet = true
	h.app.Composer.Ac.PendingCursor = len([]rune("/co"))
	h.app.Composer.PendingFocus = true
	h.notifyAll()
	h.tester.Frame()
	h.tester.Key(0, ui.KeyEnter)
	h.tester.Frame()
	if h.app.Composer.Input != "/commands " || h.app.Settings.SettingsOpen {
		t.Fatalf("未打全 /co 按 Enter 应仅填词：input=%q open=%v", h.app.Composer.Input, h.app.Settings.SettingsOpen)
	}
	h.tester.Key(0, ui.KeyEnter)
	h.tester.Frame()
	if !h.app.Settings.SettingsOpen || h.app.Settings.SettingsSection != state.SecCommands {
		t.Fatalf("补全为 /commands 后再按 Enter 应打开命令设置：open=%v sec=%q", h.app.Settings.SettingsOpen, h.app.Settings.SettingsSection)
	}
	h.app.Settings.SettingsOpen = false
	h.notifyAll()
	h.settle()

	// 打全 /clear（浮层打开、无尾随空格）按 Enter 直接执行。
	h.app.Composer.PendingDraft = "/clear"
	h.app.Composer.PendingDraftSet = true
	h.app.Composer.Ac.PendingCursor = len([]rune("/clear"))
	h.app.Composer.PendingFocus = true
	h.notifyAll()
	h.tester.Frame()
	if !h.app.Composer.Ac.Open {
		t.Fatal("输入打全的 /clear 仍应打开菜单")
	}
	h.tester.Key(0, ui.KeyEnter)
	h.settle()
	if h.app.CurrentID != "" {
		t.Fatalf("打全 /clear 按 Enter 应直接开启新对话：currentID=%q", h.app.CurrentID)
	}

	// 4. Finding #8：弹层打开时点击弹层标题使输入框失焦后，按 Escape 仍可关闭弹层。
	h.app.Composer.PendingDraft = "/rev"
	h.app.Composer.PendingDraftSet = true
	h.app.Composer.Ac.PendingCursor = len([]rune("/rev"))
	h.app.Composer.PendingFocus = true
	h.notifyAll()
	h.tester.Frame()
	h.applyUntil("等待 /clear 后重新扫描命令", func() bool { return !h.app.Composer.Ac.ExtCacheLoading && len(h.app.Composer.Ac.Commands) == 1 })
	h.tester.Frame()
	if !h.app.Composer.Ac.Open {
		t.Fatal("应打开 /rev 补全弹层")
	}
	m := locales.In("zh")
	menu, ok := h.tester.AccessByRole(ui.RoleMenu, m.AcGroupCommands())
	if !ok {
		t.Fatalf("找不到命令菜单 RoleMenu，texts=%q", h.tester.Texts())
	}
	// 点击极简菜单卡片顶部 5px 呼吸留白区（非条目区）使输入框失焦但弹层保持打开。
	h.tester.ClickAt(ui.Point{X: menu.Bounds.X + 12, Y: menu.Bounds.Y + 2})
	h.tester.Frame()
	if h.tester.Focused("消息") || !h.app.Composer.Ac.Open {
		t.Fatalf("点击弹层留白区后输入框应失焦且弹层仍保持打开：focused=%v open=%v", h.tester.Focused("消息"), h.app.Composer.Ac.Open)
	}
	h.tester.Key(0, ui.KeyEscape)
	h.tester.Frame()
	if h.app.Composer.Ac.Open {
		t.Fatal("输入框失焦状态下按 Escape 应关闭补全弹层")
	}
}

func TestComposerCacheIsolationLoadingHideAndPastedArgHint(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())

	h := newHarness(t)
	h.app.setGateway(testGateway)

	dirA := t.TempDir()
	dirB := t.TempDir()
	writeTestCommandFile(t, filepath.Join(dirA, ".plume", "commands"), "only-a.md", "Cmd A\n")
	writeTestCommandFile(t, filepath.Join(dirB, ".plume", "commands"), "review.md", "---\ndescription: 审查\nargument-hint: <file>\n---\nReview $ARGUMENTS\n")
	if err := os.WriteFile(filepath.Join(dirA, "file_a.go"), []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	projA := sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, dirA)
	projB := sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, dirB)
	sidebarproj.SelectWorkspaceProject(&h.app.App, &h.app.sidebar.projects, projA.ID)

	chatcomposer.EnsureLocalExtensionsLoaded(&h.app.App, &h.app.chat.composer)
	chatcomposer.EnsureWorkspaceFilesLoaded(&h.app.App, &h.app.chat.composer)
	h.applyUntil("加载项目 A 缓存", func() bool {
		return !h.app.Composer.Ac.ExtCacheLoading && !h.app.Composer.Ac.FileCacheLoading &&
			len(h.app.Composer.Ac.Commands) == 1 && len(h.app.Composer.Ac.Files) >= 1
	})
	keyA := dirA + "\x00" + h.app.DataDir
	cmdsA := append([]commands.DiskCommand(nil), h.app.Composer.Ac.Commands...)

	// 1. Finding #6：切到项目 B 立即清空 A 的 commands/skills/files 并递增代数，迟到的 A 扫描结果绝不污染 B。
	sidebarproj.SelectWorkspaceProject(&h.app.App, &h.app.sidebar.projects, projB.ID)
	if len(h.app.Composer.Ac.Commands) != 0 || len(h.app.Composer.Ac.Skills) != 0 || len(h.app.Composer.Ac.Files) != 0 ||
		h.app.Composer.Ac.ExtCacheLoading || h.app.Composer.Ac.FileCacheLoading || !h.app.Composer.Ac.ExtCacheAt.IsZero() {
		t.Fatalf("切项目后应彻底清空旧项目补全缓存与加载态：cmds=%d files=%d extLoading=%v", len(h.app.Composer.Ac.Commands), len(h.app.Composer.Ac.Files), h.app.Composer.Ac.ExtCacheLoading)
	}
	chatcomposer.ApplyScannedLocalExtensions(&h.app.App, keyA, cmdsA, nil)
	if len(h.app.Composer.Ac.Commands) != 0 || h.app.Composer.Ac.ExtCacheKey != "" {
		t.Fatalf("旧项目迟到扩展结果不应写入当前项目缓存：cmds=%+v key=%q", h.app.Composer.Ac.Commands, h.app.Composer.Ac.ExtCacheKey)
	}

	// 2. Finding #12：扫盘中（extCacheLoading=true）无匹配命令时不得闪现空弹层。
	h.app.Composer.Ac.ExtCacheLoading = true
	h.app.Composer.Ac.ExtCacheKey = dirB + "\x00" + h.app.DataDir
	h.app.Composer.PendingDraft = "/zzzznotfound"
	h.app.Composer.PendingDraftSet = true
	h.app.Composer.Ac.PendingCursor = len([]rune("/zzzznotfound"))
	h.app.Composer.PendingFocus = true
	h.notifyAll()
	h.tester.Frame()
	if h.app.Composer.Ac.Open {
		t.Fatalf("扫盘中无匹配命令时不应闪现空弹层：items=%+v", h.app.Composer.Ac.Items)
	}
	h.app.Composer.Ac.ExtCacheLoading = false

	// 3. Finding #13：未触发 / 菜单时直接粘贴/回溯 "/review "，自动拉取命令清单（需求 #007 不再在输入框内渲染多余参数提示行）。
	chatcomposer.InvalidateAutocompleteCaches(&h.app.App)
	h.app.Composer.PendingDraft = "/review "
	h.app.Composer.PendingDraftSet = true
	h.app.Composer.Ac.PendingCursor = len([]rune("/review "))
	h.app.Composer.PendingFocus = true
	h.notifyAll()
	h.tester.Frame()
	h.applyUntil("粘贴 /review 后自动加载扩展清单", func() bool {
		return !h.app.Composer.Ac.ExtCacheLoading && !h.app.Composer.Ac.ExtCacheAt.IsZero()
	})
	h.tester.Frame()
	if h.tester.HasText("/review <file>") {
		t.Fatalf("需求 #007 移除输入框内多余提示行后不应渲染 /review <file>，画面上是 %q", h.tester.Texts())
	}
	if name, hint, ok := chatcomposer.ActiveCommandArgHint(&h.app.App, &h.app.chat.composer, locales.In("zh")); !ok || name != "review" || hint != "<file>" {
		t.Fatalf("粘贴 /review 后应已自动加载扩展清单并可解析参数提示：ok=%v name=%q hint=%q", ok, name, hint)
	}
}

func TestComposerClearInheritsProjectManagePreservesAttachmentsAndAsyncAbort(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())

	h := newHarness(t)
	h.app.setGateway(testGateway)
	dirA := t.TempDir()
	dirB := t.TempDir()
	projA := sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, dirA)
	projB := sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, dirB)
	writeTestCommandFile(t, filepath.Join(dirB, ".plume", "commands"), "review.md", "Review $ARGUMENTS\n")

	ctx := context.Background()
	sB, err := h.store.CreateInProject(ctx, projB.ID, projB.Path)
	if err != nil {
		t.Fatal(err)
	}
	sLoose, err := h.store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	list, err := h.store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.app.Sessions = list

	// 1. Finding #10：/commands 仅清空文本，保留附件与引文，并清理残留设置子弹窗。
	h.app.sessions.OpenSession(sB.ID)
	h.applyUntil("加载 sB", func() bool { return !h.app.CurrentView().Loading })
	h.app.Composer.Input = "/commands"
	h.app.Composer.Attachments = []state.PendingAttachment{{Id: "att-1", Name: "note.txt", TextBody: "hello"}}
	h.app.Composer.Quotes = []state.DraftQuote{{Id: "q-1", Text: "引文片段"}}
	setdialog.CommandsState(&h.app.App).Creating = true
	setdialog.CommandsState(&h.app.App).CreateBusy = true
	setdialog.CommandsState(&h.app.App).CreateName = "dirty"
	setdialog.CommandsState(&h.app.App).CreateError = "dirty err"
	setdialog.CommandsState(&h.app.App).ScopeMenuOpen = true
	setdialog.CommandsState(&h.app.App).DeleteTarget = &commands.DiskCommand{Name: "x"}

	h.app.turns.SubmitComposer("/commands", false, nil)
	if !h.app.Settings.SettingsOpen || h.app.Settings.SettingsSection != state.SecCommands || h.app.Composer.Input != "" {
		t.Fatalf("/commands 应清空文本并打开命令设置：open=%v sec=%q input=%q", h.app.Settings.SettingsOpen, h.app.Settings.SettingsSection, h.app.Composer.Input)
	}
	if len(h.app.Composer.Attachments) != 1 || len(h.app.Composer.Quotes) != 1 {
		t.Fatalf("/commands 不应丢弃附件或引文：atts=%d quotes=%d", len(h.app.Composer.Attachments), len(h.app.Composer.Quotes))
	}
	if d, ok := h.app.Drafts[sB.ID]; !ok || d.Text != "" || len(d.Attachments) != 1 || len(d.Quotes) != 1 {
		t.Fatalf("/commands 后草稿应置空文本并保留附件引文：ok=%v draft=%+v", ok, d)
	}
	if setdialog.CommandsState(&h.app.App).HasChildOverlay() || setdialog.CommandsState(&h.app.App).CreateBusy || setdialog.CommandsState(&h.app.App).CreateName != "" || setdialog.CommandsState(&h.app.App).CreateError != "" {
		t.Fatalf("openCommandsSettings 应清零命令设置页子弹窗状态：%+v", setdialog.CommandsState(&h.app.App))
	}
	h.app.Settings.SettingsOpen = false
	h.app.Composer.Attachments = nil
	h.app.Composer.Quotes = nil

	// 2. Finding #9：在非默认项目会话 sB 执行 /clear，新对话继承 projB；在无项目会话 sLoose 执行 /clear，新对话无项目归属。
	h.app.Prefs.SelectedProjectID = projA.ID
	h.app.turns.SubmitComposer("/clear", false, nil)
	if h.app.CurrentID != "" || h.app.Prefs.SelectedProjectID != projB.ID || h.app.CurrentSessionCWD() != projB.Path {
		t.Fatalf("sB 执行 /clear 应继承 projB：cur=%q selected=%q cwd=%q", h.app.CurrentID, h.app.Prefs.SelectedProjectID, h.app.CurrentSessionCWD())
	}

	h.app.sessions.OpenSession(sLoose.ID)
	h.applyUntil("加载 sLoose", func() bool { return !h.app.CurrentView().Loading })
	h.app.Prefs.SelectedProjectID = projB.ID
	h.app.turns.SubmitComposer("/clear", false, nil)
	if h.app.CurrentID != "" || h.app.Prefs.SelectedProjectID != "" || h.app.CurrentSessionCWD() != "" {
		t.Fatalf("无项目会话执行 /clear 应回到无项目态：cur=%q selected=%q cwd=%q", h.app.CurrentID, h.app.Prefs.SelectedProjectID, h.app.CurrentSessionCWD())
	}

	// 3. Finding #11：异步展开期间不提前清空草稿；若期间切会话或修改草稿则作废不误发。
	h.app.sessions.OpenSession(sB.ID)
	h.applyUntil("重开 sB", func() bool { return !h.app.CurrentView().Loading })
	h.app.Composer.Input = "/review orig"
	h.app.Composer.Attachments = []state.PendingAttachment{{Id: "att-2", Name: "keep.txt", TextBody: "keep"}}
	h.app.turns.SendFromComposer("/review orig")
	if !h.app.Composer.Ac.Expanding || h.app.Composer.Input != "/review orig" || len(h.app.Composer.Attachments) != 1 {
		t.Fatalf("异步展开启动时不得提前清空草稿：expanding=%v input=%q atts=%d", h.app.Composer.Ac.Expanding, h.app.Composer.Input, len(h.app.Composer.Attachments))
	}
	// 异步完成前用户修改了草稿 -> 作废本次发送，保留新草稿。
	h.app.Composer.Input = "/review edited"
	h.applyUntil("等待异步展开收敛（改草稿作废）", func() bool { return !h.app.Composer.Ac.Expanding })
	if h.app.Composer.Input != "/review edited" || len(h.app.Views[sB.ID].Messages) != 0 {
		t.Fatalf("异步期间修改草稿应作废发送并保留新草稿：input=%q msgs=%d", h.app.Composer.Input, len(h.app.Views[sB.ID].Messages))
	}

	// 异步完成前用户切换了会话 -> 作废本次发送，不向旧会话发消息也不污染新会话草稿。
	h.app.Composer.Input = "/review orig2"
	h.app.turns.SendFromComposer("/review orig2")
	h.app.sessions.OpenSession(sLoose.ID)
	h.applyUntil("加载 sLoose 并等待异步展开作废", func() bool {
		return !h.app.Composer.Ac.Expanding && !h.app.Views[sLoose.ID].Loading
	})
	if len(h.app.Views[sB.ID].Messages) != 0 || len(h.app.Views[sLoose.ID].Messages) != 0 || h.app.Composer.Input != "" {
		t.Fatalf("切会话后异步展开应作废：sBMsgs=%d sLMsgs=%d input=%q",
			len(h.app.Views[sB.ID].Messages), len(h.app.Views[sLoose.ID].Messages), h.app.Composer.Input)
	}
}

type orderedTurnModel struct {
	mu      sync.Mutex
	prompts []string
	release chan struct{}
	notify  func()
}

func (m *orderedTurnModel) promptsCopy() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.prompts))
	copy(out, m.prompts)
	return out
}

func (m *orderedTurnModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	prompt := ""
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == llm.RoleUser {
			prompt = history[i].Text()
			break
		}
	}
	m.mu.Lock()
	m.prompts = append(m.prompts, prompt)
	m.mu.Unlock()
	if m.notify != nil {
		m.notify()
	}
	select {
	case <-ctx.Done():
		return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopAborted, Timestamp: time.Now().UnixMilli()}, nil
	case <-m.release:
		onText("ok")
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "ok"}}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli()}, nil
	}
}

func TestComposerQueueOrderStoppedConsecutiveSteerAndResend(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())

	h := newHarness(t)
	om := &orderedTurnModel{
		release: make(chan struct{}),
		notify:  func() { h.app.RT.Dispatch(func() {}) },
	}
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(om.release) }) }
	t.Cleanup(releaseAll)
	h.app.NewModel = func(gateway magpie.Gateway, modelID string) agent.Model { return om }
	h.app.setGateway(testGateway)

	s1 := seedTestSession(t, h, "队列顺序会话", nil)
	h.app.sessions.OpenSession(s1.ID)
	h.applyUntil("加载 s1", func() bool { return !h.app.CurrentView().Loading })
	view := h.app.CurrentView()
	ctx := context.Background()

	// 1. Finding #18：停机状态队列非空时，新消息必须排到队尾并从队首启动，保持内存与 SQLite 顺序一致。
	q1, err := h.store.Enqueue(ctx, s1.ID, session.QueueItem{ID: "q-1", Text: "停机队列一", CreatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	q2, err := h.store.Enqueue(ctx, s1.ID, session.QueueItem{ID: "q-2", Text: "停机队列二", CreatedAt: 2})
	if err != nil {
		t.Fatal(err)
	}
	view.Queue = []session.QueueItem{q1, q2}

	h.app.turns.SendFromComposerWithMode("后来普通消息", false)
	h.applyUntil("停机队列首项启动", func() bool { return len(om.promptsCopy()) >= 1 })
	if got := om.promptsCopy()[0]; got != "停机队列一" {
		t.Fatalf("停机队列非空时应先推起队首 \"停机队列一\"，实际=%q", got)
	}
	if len(view.Queue) != 2 || view.Queue[0].Text != "停机队列二" || view.Queue[1].Text != "后来普通消息" {
		t.Fatalf("停机队列出队后顺序错误：%+v", view.Queue)
	}
	h.applyUntil("等待停机队列 SQLite 同步", func() bool {
		rows, lerr := h.store.ListQueue(ctx, s1.ID)
		return lerr == nil && len(rows) == 2 && rows[0].Text == "停机队列二" && rows[1].Text == "后来普通消息"
	})

	// 2. Finding #18：运行中连续两条 steer 走步骤边界插话队列（Steered=true），按序插在所有 followUp 之前且不强停当前步。
	h.app.turns.SendMessageToViewWithDelivery(view, false, "插队纠偏一", nil, nil, commands.DeliverySteer, false)
	h.app.turns.SendMessageToViewWithDelivery(view, false, "插队纠偏二", nil, nil, commands.DeliverySteer, false)
	if view.PendingSendNow != nil {
		t.Fatalf("步骤边界 steer 不应占据强停槽 pendingSendNow：%+v", view.PendingSendNow)
	}
	if len(view.Queue) != 4 || view.Queue[0].Text != "插队纠偏一" || !view.Queue[0].Steered ||
		view.Queue[1].Text != "插队纠偏二" || !view.Queue[1].Steered ||
		view.Queue[2].Text != "停机队列二" || view.Queue[3].Text != "后来普通消息" {
		t.Fatalf("连续两条 steer 应按序插到所有 followUp 之前：%+v", view.Queue)
	}
	h.applyUntil("等待 steer 写库排至队首", func() bool {
		rows, lerr := h.store.ListQueue(ctx, s1.ID)
		return lerr == nil && len(rows) == 4 && rows[0].Text == "插队纠偏一" && rows[1].Text == "插队纠偏二"
	})

	// 放行执行全部队列并确认执行先后顺序。
	releaseAll()
	h.applyUntil("等待全部队列跑完", func() bool { return view.Cancel == nil && len(view.Queue) == 0 && len(om.promptsCopy()) == 5 })
	gotPrompts := make([]string, 0, len(om.promptsCopy()))
	for _, p := range om.promptsCopy() {
		gotPrompts = append(gotPrompts, strings.TrimPrefix(p, delivery.SteerNoteText))
	}
	gotJoined := strings.Join(gotPrompts, " -> ")
	wantPrompts := "停机队列一 -> 插队纠偏一 -> 插队纠偏二 -> 停机队列二 -> 后来普通消息"
	if gotJoined != wantPrompts {
		t.Fatalf("队列执行顺序错误：\ngot:  %s\nwant: %s", gotJoined, wantPrompts)
	}

	// 3. Finding #18：pendingResend 活跃期间挂着 pendingSendNow，finishReply 必须清空 pendingSendNow 并移至队首防锁死。
	om2 := &orderedTurnModel{
		release: make(chan struct{}),
		notify:  func() { h.app.RT.Dispatch(func() {}) },
	}
	var release2Once sync.Once
	release2 := func() { release2Once.Do(func() { close(om2.release) }) }
	t.Cleanup(release2)
	h.app.NewModel = func(gateway magpie.Gateway, modelID string) agent.Model { return om2 }

	h.app.turns.SendFromComposer("待重发原始消息")
	h.applyUntil("原始轮次启动", func() bool { return len(om2.promptsCopy()) == 1 })
	view.PendingResend = &state.PendingModelResend{ModelID: h.app.Models[0].Id, Text: "重发替换消息"}
	view.PendingSendNow = &session.QueueItem{ID: "steer-during-resend", Text: "重发期纠偏"}
	view.Cancel()

	h.applyUntil("等待模型重发启动", func() bool { return len(om2.promptsCopy()) == 2 })
	if got := om2.promptsCopy()[1]; got != "重发替换消息" {
		t.Fatalf("应先执行模型重发，实际=%q", got)
	}
	if view.PendingSendNow != nil || len(view.Queue) != 1 || view.Queue[0].Text != "重发期纠偏" {
		t.Fatalf("pendingResend 期间应清零 pendingSendNow 并把待发 steer 挪至队首：pending=%+v queue=%+v", view.PendingSendNow, view.Queue)
	}
	release2()
	h.applyUntil("等待重发及纠偏收敛", func() bool { return view.Cancel == nil && len(view.Queue) == 0 && len(om2.promptsCopy()) == 3 })
	if got := om2.promptsCopy()[2]; got != "重发期纠偏" {
		t.Fatalf("重发完成后应接着执行队首 steer：got=%q", got)
	}
}

func TestPopoutSessionWindowSlashCommands(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())

	h := newHarness(t)
	om := &orderedTurnModel{
		release: make(chan struct{}),
		notify:  func() { h.app.RT.Dispatch(func() {}) },
	}
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(om.release) }) }
	t.Cleanup(releaseAll)
	h.app.NewModel = func(gateway magpie.Gateway, modelID string) agent.Model { return om }

	dirA := t.TempDir()
	dirB := t.TempDir()
	projA := sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, dirA)
	projB := sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, dirB)
	cmdDirB := filepath.Join(dirB, ".plume", "commands")
	writeTestCommandFile(t, cmdDirB, "review.md", "---\ndescription: 独立窗审查\nargument-hint: <file>\n---\n审查目标：$ARGUMENTS\n")
	writeTestCommandFile(t, cmdDirB, "nudge.md", "---\ndeliver: steer\n---\n独立窗纠偏：$ARGUMENTS\n")

	ctx := context.Background()
	sA, err := h.store.CreateInProject(ctx, projA.ID, projA.Path)
	if err != nil {
		t.Fatal(err)
	}
	sB, err := h.store.CreateInProject(ctx, projB.ID, projB.Path)
	if err != nil {
		t.Fatal(err)
	}
	list, err := h.store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.app.Sessions = list

	mainFocused := 0
	h.app.Host.FocusMainWindow = func() { mainFocused++ }
	h.app.Host.NewPopoutWindow = func(opts mygo.WindowOptions) state.PopoutWindow { return &fakePopoutWindow{opts: opts} }

	// 主窗停留在 projA 的 sA；独立窗打开 projB 的 sB。
	h.app.sessions.OpenSession(sA.ID)
	h.applyUntil("加载 sA", func() bool { return !h.app.Views[sA.ID].Loading })
	deskwin.OpenSessionWindow(&h.app.App, &h.app.desktop.windows, sB.ID)
	h.applyUntil("加载 sB", func() bool { return h.app.Views[sB.ID] != nil && !h.app.Views[sB.ID].Loading })
	sw := h.app.Panels.SessionWindows[sB.ID]
	swTester := ui.NewTester(func() { deskwin.BuildSessionWindowView(&h.app.App, &h.app.desktop.windows, sw) }, 780, 640)
	swTester.Frame()

	// 1. 无模型时 /commands 与 /clear 均免模型校验放行，带参拒收并弹 Toast 保留输入。
	m := locales.In("zh")
	swDraft := &sw.EnsurePane().Composer
	swDraft.Input = "/commands extra"
	deskwin.SubmitSessionWindowComposer(&h.app.App, &h.app.desktop.windows, sw, swDraft.Input, false, nil)
	if h.app.Settings.SettingsOpen || swDraft.Input != "/commands extra" || len(sw.PendingToasts) == 0 || sw.PendingToasts[0].Type != "error" || sw.PendingToasts[0].Title != m.CmdNoArgs() {
		t.Fatalf("独立窗 /commands 带参应弹 error Toast 并保留输入：settings=%v input=%q toasts=%+v", h.app.Settings.SettingsOpen, swDraft.Input, sw.PendingToasts)
	}
	sw.PendingToasts = nil

	swDraft.Input = "/commands"
	deskwin.SubmitSessionWindowComposer(&h.app.App, &h.app.desktop.windows, sw, swDraft.Input, false, nil)
	if !h.app.Settings.SettingsOpen || h.app.Settings.SettingsSection != state.SecCommands || swDraft.Input != "" || mainFocused == 0 {
		t.Fatalf("独立窗 /commands 无参（无模型）应清输入、打开命令设置并聚焦主窗：open=%v sec=%q input=%q focused=%d", h.app.Settings.SettingsOpen, h.app.Settings.SettingsSection, swDraft.Input, mainFocused)
	}
	h.app.Settings.SettingsOpen = false

	swDraft.Input = "/clear extra"
	deskwin.SubmitSessionWindowComposer(&h.app.App, &h.app.desktop.windows, sw, swDraft.Input, false, nil)
	if h.app.CurrentID != sA.ID || swDraft.Input != "/clear extra" || len(sw.PendingToasts) == 0 || sw.PendingToasts[0].Type != "warning" || sw.PendingToasts[0].Title != m.CmdNoArgs() {
		t.Fatalf("独立窗 /clear 带参应弹 warning Toast 并保留输入：cur=%q input=%q toasts=%+v", h.app.CurrentID, swDraft.Input, sw.PendingToasts)
	}
	sw.PendingToasts = nil

	prevFocus := mainFocused
	swDraft.Input = "/clear"
	h.app.Prefs.SelectedProjectID = projA.ID
	deskwin.SubmitSessionWindowComposer(&h.app.App, &h.app.desktop.windows, sw, swDraft.Input, false, nil)
	if h.app.CurrentID != "" || h.app.Prefs.SelectedProjectID != projB.ID || h.app.CurrentSessionCWD() != projB.Path || swDraft.Input != "" || mainFocused <= prevFocus {
		t.Fatalf("独立窗 /clear 应清输入、继承 sB 项目归属并聚焦主窗开新对话：cur=%q selected=%q cwd=%q input=%q", h.app.CurrentID, h.app.Prefs.SelectedProjectID, h.app.CurrentSessionCWD(), swDraft.Input)
	}

	// 2. 独立窗按 sB 工作区自动加载命令缓存，且输入框内不渲染多余灰色参数提示行。
	swDraft.PendingDraft = "/review "
	swDraft.PendingDraftSet = true
	swTester.Frame()
	h.applyUntil("独立窗加载 sB 命令缓存", func() bool {
		return !swDraft.Ac.ExtCacheLoading && !swDraft.Ac.ExtCacheAt.IsZero()
	})
	swTester.Frame()
	if swTester.HasText("/review <file>") {
		t.Fatalf("独立窗输入框内不应渲染多余灰色参数提示 /review <file>，画面上是 %q", swTester.Texts())
	}
	hasReview := false
	for _, c := range swDraft.Ac.Commands {
		if c.Name == "review" {
			hasReview = true
			break
		}
	}
	if !hasReview {
		t.Fatalf("独立窗应已加载 sB 工作区 review 命令，got=%+v", swDraft.Ac.Commands)
	}

	// 3. 接上网关后：不可读命令失败保原稿；自定义命令展开发送；忙时支持 steer 与 ⌘+Enter 排队。
	h.app.setGateway(testGateway)
	if os.Geteuid() != 0 {
		brokenPath := writeTestCommandFile(t, cmdDirB, "broken.md", "secret")
		if err := os.Chmod(brokenPath, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(brokenPath, 0o600) })
		swDraft.Input = "/broken arg"
		sw.PendingToasts = nil
		deskwin.SubmitSessionWindowComposer(&h.app.App, &h.app.desktop.windows, sw, swDraft.Input, false, nil)
		h.applyUntil("等待独立窗不可读命令报错", func() bool { return !sw.Expanding && len(sw.PendingToasts) > 0 })
		if sw.PendingToasts[0].Type != "error" || swDraft.Input != "/broken arg" {
			t.Fatalf("独立窗不可读命令应弹 error Toast 并保留输入：input=%q toasts=%+v", swDraft.Input, sw.PendingToasts)
		}
		sw.PendingToasts = nil
	}

	swDraft.Input = "/review main.go"
	deskwin.SubmitSessionWindowComposer(&h.app.App, &h.app.desktop.windows, sw, swDraft.Input, false, nil)
	h.applyUntil("独立窗自定义命令展开并启动", func() bool { return !sw.Expanding && len(om.promptsCopy()) == 1 })
	if got := om.promptsCopy()[0]; got != "审查目标：main.go" {
		t.Fatalf("独立窗自定义命令展开错误：got=%q", got)
	}
	if swDraft.Input != "" {
		t.Fatalf("独立窗成功发送后应清空输入：input=%q", swDraft.Input)
	}

	// 忙时 ⌘+Enter（later=true）排普通队尾，普通 Enter（later=false）进入步骤边界插话队列排在普通队前。
	swDraft.Input = "/nudge 稍后再说"
	deskwin.SubmitSessionWindowComposer(&h.app.App, &h.app.desktop.windows, sw, swDraft.Input, true, nil)
	h.applyUntil("独立窗 ⌘+Enter steer 排队", func() bool { return !sw.Expanding && len(h.app.Views[sB.ID].Queue) == 1 })

	swDraft.Input = "/nudge 立刻纠偏"
	deskwin.SubmitSessionWindowComposer(&h.app.App, &h.app.desktop.windows, sw, swDraft.Input, false, nil)
	h.applyUntil("独立窗 steer 插到队首", func() bool {
		q := h.app.Views[sB.ID].Queue
		return !sw.Expanding && len(q) == 2 && q[0].Steered && q[0].Text == "独立窗纠偏：立刻纠偏"
	})
	releaseAll()
	h.applyUntil("等待独立窗全部轮次收敛", func() bool {
		return h.app.Views[sB.ID].Cancel == nil && len(h.app.Views[sB.ID].Queue) == 0 && len(om.promptsCopy()) == 3
	})
	if got := strings.TrimPrefix(om.promptsCopy()[1], delivery.SteerNoteText); got != "独立窗纠偏：立刻纠偏" {
		t.Fatalf("步骤边界 steer 应先于普通排队项执行：got=%q", got)
	}
	if got := om.promptsCopy()[2]; got != "独立窗纠偏：稍后再说" {
		t.Fatalf("排队命令应在纠偏后继续执行：got=%q", got)
	}
}
