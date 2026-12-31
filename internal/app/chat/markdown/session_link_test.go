// session_link_test.go 验证助手正文内联 session://<id> 链接的解析安全、实时标题、点击/分屏跳转、热改名与失效静默退化。
package markdown

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/session"
	uimd "plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

func TestParseAndResolveSessionLinkGuards(t *testing.T) {
	if id, ok := session.ParseSessionLinkID("session://sess-abc_123:01"); !ok || id != "sess-abc_123:01" {
		t.Fatalf("合法 session:// 链接解析失败: id=%q ok=%v", id, ok)
	}
	for _, bad := range []string{
		"",
		"https://example.com",
		"session://",
		"session://../escape",
		"session://a/b",
		"session://a?x=1",
		"session://a#frag",
		"session://has space",
	} {
		if id, ok := session.ParseSessionLinkID(bad); ok {
			t.Fatalf("非法目标 %q 不得通过 session.ParseSessionLinkID，实际 id=%q", bad, id)
		}
	}

	app := &state.App{
		Sessions: []session.Summary{
			{ID: "top-1", Title: "接口改造"},
			{ID: "archived-1", Title: "旧任务", Archived: true},
			{ID: "child-1", ParentSessionID: "top-1", Owner: "plume.subagents", Title: "私有子代理"},
			{ID: "bot-1", Owner: "plume.bots", Title: "拍档小助手"},
			{ID: "ext-orchestrator-1", Owner: "com.thirdparty.orchestrator", Title: "编排器会话"},
			{ID: "other-standalone", Owner: "com.thirdparty.ext", Title: "三方独立会话"},
		},
	}
	handlesOwned := func(owner string) bool {
		return owner == "plume.bots" || owner == "com.thirdparty.orchestrator"
	}

	if title, canSplit, ok := resolveSessionLink(app, "top-1", "旧称", handlesOwned); !ok || title != "接口改造" || !canSplit {
		t.Fatalf("顶层会话解析不符: title=%q canSplit=%v ok=%v", title, canSplit, ok)
	}
	if title, canSplit, ok := resolveSessionLink(app, "bot-1", "", handlesOwned); !ok || title != "拍档小助手" || canSplit {
		t.Fatalf("拍档独立会话应允许打开且禁分屏: title=%q canSplit=%v ok=%v", title, canSplit, ok)
	}
	if title, canSplit, ok := resolveSessionLink(app, "ext-orchestrator-1", "", handlesOwned); !ok || title != "编排器会话" || canSplit {
		t.Fatalf("任意声明 handlesOwnedSessionLinks 的插件独立会话应通用路由且禁分屏: title=%q canSplit=%v ok=%v", title, canSplit, ok)
	}
	if _, _, ok := resolveSessionLink(app, "bot-1", "", func(string) bool { return false }); ok {
		t.Fatal("插件停用或未声明 handlesOwnedSessionLinks 时，其独立会话不得解析为可点击链接")
	}
	for _, rejected := range []string{"archived-1", "child-1", "other-standalone", "missing-404"} {
		if _, _, ok := resolveSessionLink(app, rejected, "fallback", handlesOwned); ok {
			t.Fatalf("归档/子会话/未知会话 %q 不得解析为可点击链接", rejected)
		}
	}
}

func TestInlineSessionLinkRenderClickSplitLiveRenameAndInertDegrade(t *testing.T) {
	var opened []string
	var splitOpened []string

	app := &state.App{
		CurrentID: "sess-main",
		Sessions: []session.Summary{
			{ID: "sess-main", Title: "主会话"},
			{ID: "sess-peer", Title: "后端联调会话"},
			{ID: "sess-archived", Title: "已归档会话", Archived: true},
			{ID: "sess-child", ParentSessionID: "sess-main", Owner: "plume.subagents", Title: "子代理"},
		},
	}
	host := &Host{Deps: Deps{
		OpenSession: func(sid string) { opened = append(opened, sid) },
		OpenSplitSession: func(sid string) bool {
			splitOpened = append(splitOpened, sid)
			return true
		},
	},
	}
	cp := app.EnsurePanes().Primary
	cp.SessionID = "sess-main"
	pal := theme.Compute(false, s.RGB(37, 99, 235), 0.5)

	md := "已向 [旧标题占位](session://sess-peer) 发送纠偏；无效目标 [幽灵会话](session://missing-404) 与 [已归档](session://sess-archived) 和 [子任务](session://sess-child) 保持纯文本。"

	var opts *uimd.Options
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		opts = OptionsForPane(app, host, cp, pal, "", 1, KindReply)
		ui.Column().Style(s.Width(520)).Children(func() {
			uimd.View(md, opts).Key("reply-session-link")
		})
	}, 560, 320)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	// 1. 有效会话展示实时真实标题而非 Markdown 占位词，且绝不泄露 session:// 原始 URI。
	if !tt.HasText("后端联调会话") {
		t.Fatalf("有效 session:// 链接应展示实时真实标题，texts=%q", tt.Texts())
	}
	if tt.HasText("旧标题占位") || tt.HasText("session://") {
		t.Fatalf("不应展示旧占位词或原始 session:// URI，texts=%q", tt.Texts())
	}
	if _, ok := opts.LinkIcon("session://sess-peer", 14); !ok {
		t.Fatal("有效 session:// 链接应返回 MessagesSquare 前置图标")
	}
	if fl, ok := opts.FileLink("session://sess-peer", "旧标题占位"); !ok || !fl.SuppressTooltip || fl.Tooltip != "" || fl.Inert || fl.Label != "后端联调会话" {
		t.Fatalf("有效 session:// FileLink 属性不符: %+v ok=%v", fl, ok)
	}

	// 2. 失效/归档/子会话无图标且退化为 Inert 纯文本，保留正文可读文字，点击无副作用。
	for _, badDest := range []string{"session://missing-404", "session://sess-archived", "session://sess-child"} {
		if _, ok := opts.LinkIcon(badDest, 14); ok {
			t.Fatalf("无效目标 %q 不得返回前置图标", badDest)
		}
		if fl, ok := opts.FileLink(badDest, "纯文本"); !ok || !fl.Inert || !fl.SuppressTooltip {
			t.Fatalf("无效目标 %q 必须退化为 Inert+SuppressTooltip，got=%+v ok=%v", badDest, fl, ok)
		}
		opts.OnLink(badDest)
	}
	if !tt.HasText("幽灵会话") || !tt.HasText("已归档") || !tt.HasText("子任务") {
		t.Fatalf("失效 session:// 链接应保留正文可读文字，texts=%q", tt.Texts())
	}
	for _, inertLabel := range []string{"幽灵会话", "已归档", "子任务"} {
		if _, found := tt.AccessByRole(ui.RoleLink, inertLabel); found {
			t.Fatalf("失效会话 %q 不得保留 RoleLink 可点击语义", inertLabel)
		}
	}
	if len(opened) != 0 || len(splitOpened) != 0 {
		t.Fatalf("点击失效链接不得触发打开或分屏：opened=%v split=%v", opened, splitOpened)
	}

	// 3. 左键点击原地打开会话；按住 Cmd/Ctrl 点击触发右侧分屏打开；右键菜单提供打开与右侧分屏。
	link, ok := tt.AccessByRole(ui.RoleLink, "后端联调会话")
	if !ok {
		t.Fatalf("未在可访问树中找到有效会话链接 RoleLink：%+v", tt.AccessAll())
	}
	tt.ClickAt(link.Bounds.Center())
	tt.Frame()
	if len(opened) != 1 || opened[0] != "sess-peer" || len(splitOpened) != 0 {
		t.Fatalf("左键点击应原地打开 sess-peer，got opened=%v split=%v", opened, splitOpened)
	}

	tt.HoldModifiers(ui.Cmd)
	tt.ClickAt(link.Bounds.Center())
	tt.Frame()
	tt.HoldModifiers(0)
	if len(splitOpened) != 1 || splitOpened[0] != "sess-peer" {
		t.Fatalf("Cmd+Click 应在右侧分屏打开 sess-peer，got opened=%v split=%v", opened, splitOpened)
	}

	tt.RightClickAt(link.Bounds.Center())
	tt.Frame()
	if _, hasOpen := tt.AccessByRole(ui.RoleMenuItem, "打开会话"); !hasOpen {
		t.Fatalf("右键菜单缺少「打开会话」，menu=%v texts=%q", tt.Menu(), tt.Texts())
	}
	splitItem, hasSplit := tt.AccessByRole(ui.RoleMenuItem, "在右侧分屏打开")
	if !hasSplit {
		t.Fatalf("右键菜单缺少「在右侧分屏打开」，menu=%v texts=%q", tt.Menu(), tt.Texts())
	}
	tt.ClickAt(splitItem.Bounds.Center())
	tt.Frame()
	if len(splitOpened) != 2 || splitOpened[1] != "sess-peer" {
		t.Fatalf("右键菜单点击「在右侧分屏打开」未生效，splitOpened=%v", splitOpened)
	}

	// 4. 实时改名自动刷新正文链接标题；随后归档自动退化为不可点击纯文本。
	app.PatchSessionSummary("sess-peer", func(sum *session.Summary) {
		sum.Title = "后端架构重构"
	})
	tt.Frame()
	tt.Frame()
	if _, found := tt.AccessByRole(ui.RoleLink, "后端架构重构"); !found {
		t.Fatalf("会话改名后正文链接应实时刷新为新标题，texts=%q access=%+v", tt.Texts(), tt.AccessAll())
	}

	app.PatchSessionSummary("sess-peer", func(sum *session.Summary) {
		sum.Archived = true
	})
	tt.Frame()
	tt.Frame()
	if _, found := tt.AccessByRole(ui.RoleLink, "后端架构重构"); found {
		t.Fatal("归档后 session:// 链接必须实时退化为非链接纯文本")
	}
	if _, ok := opts.LinkIcon("session://sess-peer", 14); ok {
		t.Fatal("归档后 session:// 链接不得再返回图标")
	}
	beforeOpen := len(opened)
	opts.OnLink("session://sess-peer")
	if len(opened) != beforeOpen {
		t.Fatal("归档后点击 session:// 链接不得再触发跳转")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现 Untracked 信号读取: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现 OwnedWrites 信号写入: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现 StaticEffects: %v", se)
	}
}

func TestSessionBumpSkipsMarkdownWithoutSessionLinks(t *testing.T) {
	app := &state.App{
		CurrentID: "sess-main",
		Sessions: []session.Summary{
			{ID: "sess-main", Title: "主会话"},
			{ID: "sess-bg", Title: "后台会话"},
		},
	}
	cp := app.EnsurePanes().Primary
	cp.SessionID = "sess-main"
	pal := theme.Compute(false, s.RGB(37, 99, 235), 0.5)

	md := "| Item | Note |\n| --- | --- |\n| StableCellText | 普通表格内容 |\n"
	var opts *uimd.Options
	var linkIconChecks int
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		opts = OptionsForPane(app, &Host{}, cp, pal, "", 1, KindReply)
		origIcon := opts.LinkIcon
		opts.LinkIcon = func(dest string, size float32) (uimd.InlineObject, bool) {
			linkIconChecks++
			return origIcon(dest, size)
		}
		ui.Column().Style(s.Width(520)).Selectable().Children(func() {
			uimd.View(md, opts).Key("reply-no-session-link")
		})
	}, 560, 260)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	cellRect, ok := tt.Find("StableCellText")
	if !ok {
		t.Fatalf("未找到表格单元格文本，texts=%q", tt.Texts())
	}
	tt.Drag(
		ui.Point{X: cellRect.X + 1, Y: cellRect.Y + cellRect.H/2},
		ui.Point{X: cellRect.X + cellRect.W - 1, Y: cellRect.Y + cellRect.H/2},
	)
	tt.Frame()
	tt.Command("copy")
	if got := tt.Clipboard(); got != "StableCellText" {
		t.Fatalf("前置表格划词选区应生效，got=%q", got)
	}

	checksBefore := linkIconChecks
	for range 5 {
		app.SidebarSignals().BumpSessions()
		tt.Frame()
	}
	if linkIconChecks != checksBefore {
		t.Fatalf("不含 session:// 链接的视图不应被全局 BumpSessions 唤醒：before=%d after=%d", checksBefore, linkIconChecks)
	}
	tt.Command("copy")
	if got := tt.Clipboard(); got != "StableCellText" {
		t.Fatalf("后台 BumpSessions 不应清空无 session:// 表格中的划词选区，got=%q", got)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现 Untracked 信号读取: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现 OwnedWrites 信号写入: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现 StaticEffects: %v", se)
	}
}

func TestScanSessionMessagesForFindHardBreaksAndFileLinks(t *testing.T) {
	app := &state.App{
		CurrentID: "sess-main",
		Sessions: []session.Summary{
			{ID: "sess-main", Title: "主会话"},
			{ID: "sess-live", Title: "实时会话标题"},
			{ID: "sess-arch", Title: "已归档不应展开", Archived: true},
		},
	}
	fileLink := SearchFileLinkFor(app, &Host{}, "", "sess-main")

	userMsg := &statetranscript.ChatMessage{
		Id:   1,
		Mine: true,
		Text: "line1\nline2",
	}
	replySrc := "查看 [旧文案](session://sess-live) 与 [归档原文](session://sess-arch)。"
	replyMsg := &statetranscript.ChatMessage{
		Id:   2,
		Done: true,
		Text: replySrc,
	}

	// HardBreaks=true：软换行不跨行拼接为 "line1 line2"。
	if hits := ScanSessionMessagesForFind(FindScanSpec{
		Messages: []*statetranscript.ChatMessage{userMsg},
		Query:    "line1 line2",
		FileLink: fileLink,
	}); len(hits) != 0 {
		t.Fatalf("对话查找启用 HardBreaks，软换行不应跨行命中，got=%+v", hits)
	}

	// 活跃 session:// 展开为实时标题，归档 session:// 为 Inert 保留原链接文本。
	spec := func(q string) FindScanSpec {
		return FindScanSpec{
			Messages: []*statetranscript.ChatMessage{replyMsg},
			Query:    q,
			FileLink: fileLink,
		}
	}
	if hits := ScanSessionMessagesForFind(spec("实时会话标题")); len(hits) != 1 || hits[0].MsgID != 2 {
		t.Fatalf("应命中活跃 session:// 实时标题，got=%+v", hits)
	}
	if hits := ScanSessionMessagesForFind(spec("旧文案")); len(hits) != 0 {
		t.Fatalf("活跃 session:// 被实时标题替换后不应再命中旧文案，got=%+v", hits)
	}
	if hits := ScanSessionMessagesForFind(spec("归档原文")); len(hits) != 1 {
		t.Fatalf("Inert 归档链接应保留原链接文本，got=%+v", hits)
	}
	if hits := ScanSessionMessagesForFind(spec("已归档不应展开")); len(hits) != 0 {
		t.Fatalf("Inert 归档链接不得展开归档标题，got=%+v", hits)
	}

	// 超过分块阈值时走真实 PreparedDocument 路径，同样展开 FileLink 并产出分块键。
	var longBuf strings.Builder
	longBuf.WriteString(replySrc)
	longBuf.WriteString("\n\n")
	for range 20 {
		longBuf.WriteString(strings.Repeat("填充段落用于触发长回复分块缓存。", 12))
		longBuf.WriteString("\n\n")
	}
	chunkedMsg := &statetranscript.ChatMessage{
		Id:   3,
		Done: true,
		Text: longBuf.String(),
	}
	if chunkedMsg.SettledReplyDocFor(chunkedMsg.Text) == nil {
		t.Fatal("前置条件未触发 SettledReplyDocFor 分块文档")
	}
	if hits := ScanSessionMessagesForFind(FindScanSpec{
		Messages: []*statetranscript.ChatMessage{chunkedMsg},
		Query:    "实时会话标题",
		FileLink: fileLink,
	}); len(hits) != 1 || hits[0].ItemKey != "reply-3-c0" {
		t.Fatalf("PreparedDocument 路径应同样展开 FileLink 并产出分块键，got=%+v", hits)
	}
}
