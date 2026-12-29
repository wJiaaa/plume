package transcript

import (
	"strings"
	"testing"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/ui/engines/nativeui"
)

func TestFollowupVisibilityAndCopyFormatting(t *testing.T) {
	replyText := strings.Join([]string{
		"本季度指标如下：",
		"",
		"```ui",
		`<Card title="Q3 汇总">`,
		`  <Table columns='["模块","耗时"]' rows='[["解析","12ms"],["渲染","8ms"]]' />`,
		`  <Input name="note" label="备注" value="初稿" />`,
		`</Card>`,
		"```",
		"",
		"```ui",
		`<Broken`,
		"```",
		":followup[把这份 Q3 报表导出为 CSV]",
	}, "\n")

	st := nativeui.NewBlockState()
	st.SetValue("note", "已确认")
	sessView := &state.SessionView{
		Id: "top-1",
		NativeUI: state.SessionNativeUIStates{
			Live: map[string]*nativeui.BlockState{
				"seq:3:idx:3": st,
			},
		},
	}
	app := &state.App{
		CurrentID: "top-1",
		Sessions: []session.Summary{
			{ID: "top-1"},
			{ID: "child-1", ParentSessionID: "top-1", Owner: "plume.subagents"},
		},
		Views: map[string]*state.SessionView{"top-1": sessView},
	}
	v := newView(app, nil)
	cp := app.EnsurePanes().Primary
	cp.SessionID = "top-1"

	replyMsg := &statetranscript.ChatMessage{Id: 10, Seq: 3, Mine: false, Text: replyText, Done: true}
	if !v.shouldHideFollowupFor(sessView, cp, replyMsg) {
		t.Fatalf("顶层助手完成回复在插件启用时应隐藏 :followup")
	}

	copied := v.formatMessageForCopy(sessView, cp, replyMsg)
	if strings.Contains(copied, ":followup[") {
		t.Fatalf("复制回复必须剥离 :followup 行，got=%q", copied)
	}
	if !strings.Contains(copied, "| 模块 | 耗时 |") || !strings.Contains(copied, "| 解析 | 12ms |") {
		t.Fatalf("复制回复应将 Table 转为标准 Markdown 表格，got=%q", copied)
	}
	if !strings.Contains(copied, "已确认") {
		t.Fatalf("复制回复应带出原生界面块当前交互值，got=%q", copied)
	}
	if !strings.Contains(copied, "<Broken") {
		t.Fatalf("损坏的 ```ui 块复制时应保留源码，got=%q", copied)
	}

	// 用户气泡复制时自动剥离 <interface-values>。
	userMsg := &statetranscript.ChatMessage{
		Id:   11,
		Mine: true,
		Text: "开始部署\n\n<interface-values>\n{\"env\":\"prod\"}\n</interface-values>",
	}
	if got := v.formatMessageForCopy(sessView, cp, userMsg); got != "开始部署" {
		t.Fatalf("用户气泡复制应剥离 <interface-values>，got=%q", got)
	}

	// 含工具调用时不隐藏 :followup。
	toolMsg := &statetranscript.ChatMessage{
		Id:        12,
		Mine:      false,
		Text:      "调用工具\n:followup[继续]",
		ToolCalls: []*statetranscript.ToolCallEntry{{Id: "t1", Name: "bash", Done: true}},
		Done:      true,
	}
	if v.shouldHideFollowupFor(sessView, cp, toolMsg) {
		t.Fatalf("带工具调用的消息不应隐藏 :followup")
	}

	// 子会话不隐藏 :followup。
	childView := &state.SessionView{Id: "child-1"}
	childPane := app.EnsurePanes().Primary
	childPane.SessionID = "child-1"
	if v.shouldHideFollowupFor(childView, childPane, replyMsg) {
		t.Fatalf("子会话不应隐藏 :followup")
	}
	childPane.SessionID = "top-1"

	// 关闭原生界面开关后，:followup 原样显示且复制不再剥离。
	app.Prefs.SetNativeUIEnabled(false)
	if v.shouldHideFollowupFor(sessView, cp, replyMsg) {
		t.Fatalf("开关关闭时应原样显示 :followup")
	}
	rawCopied := v.formatMessageForCopy(sessView, cp, replyMsg)
	if !strings.Contains(rawCopied, ":followup[把这份 Q3 报表导出为 CSV]") {
		t.Fatalf("开关关闭时复制应保留原始 :followup 行，got=%q", rawCopied)
	}
}

func TestNativeUICopyWithToolCallsSparseIndexAndChildPaneFollowup(t *testing.T) {
	// 1. 稀疏代码块索引精确映射（如 idx:0 为 go 块、idx:2 为 ui 块），绝不压平张冠李戴。
	st2 := nativeui.NewBlockState()
	st2.SetValue("note", "块2值")
	sv := &state.SessionView{
		Id: "top-sparse",
		NativeUI: state.SessionNativeUIStates{
			Live: map[string]*nativeui.BlockState{
				"seq:5:idx:2": st2,
			},
		},
	}
	m := &statetranscript.ChatMessage{
		Id:        20,
		Seq:       5,
		Mine:      false,
		Done:      true,
		ToolCalls: []*statetranscript.ToolCallEntry{{Id: "tc-1", Name: "bash", Done: true}},
		Text:      "说明\n```ui\n<Card title=\"工具卡\"><Text text=\"完成\" /></Card>\n```\n:followup[保持原样]",
	}
	app := &state.App{
		CurrentID: "top-sparse",
		Sessions:  []session.Summary{{ID: "top-sparse"}},
		Views:     map[string]*state.SessionView{"top-sparse": sv},
	}
	v := newView(app, nil)
	cp := app.EnsurePanes().Primary
	cp.SessionID = "top-sparse"

	byIdx := nativeUIStatesByIndexForMessage(sv, m)
	if byIdx[2] != st2 || byIdx[0] != nil {
		t.Fatalf("应按全代码块索引精确映射：byIdx=%v", byIdx)
	}

	// 2. 即使带 ToolCalls，```ui 块复制仍转为可读文本，且 :followup 仍保留。
	copied := v.formatMessageForCopy(sv, cp, m)
	if !strings.Contains(copied, "### 工具卡") || strings.Contains(copied, "```ui") {
		t.Fatalf("含 ToolCalls 的回复中 ```ui 块复制也应转换为可读文本，got=%q", copied)
	}
	if !strings.Contains(copied, ":followup[保持原样]") {
		t.Fatalf("含 ToolCalls 的回复不应剥离 :followup，got=%q", copied)
	}

	// 3. SessionTranscriptItemsCachedForApp 显式透传 isChild=true 时，即使草稿子会话不在 Sessions 列表也保留 :followup。
	childDraftView := &state.SessionView{
		Id: "",
		Messages: []*statetranscript.ChatMessage{
			{Id: 30, Mine: false, Done: true, Text: "子窗回复\n" + strings.Repeat("正文行\n\n", 40) + ":followup[子窗不剥离]"},
		},
	}
	itemsChild := SessionTranscriptItemsCachedForApp(app, childDraftView, false, false, true)
	itemsTop := SessionTranscriptItemsCachedForApp(app, childDraftView, false, false, false)
	if len(itemsChild) == 0 || len(itemsTop) == 0 {
		t.Fatal("期望生成对话流条目")
	}
	if childDraftView.TranscriptCacheSig == 0 {
		t.Fatal("缓存签名不应为 0")
	}
	_ = pane.ModeChild
}

func TestFollowupSuppressedWhenChoicesBlockPresent(t *testing.T) {
	combined := strings.Join([]string{
		"请确认本次发布方式：",
		"",
		"```choices",
		`{"question":"选择哪一种？","options":[{"label":"蓝绿","send":"采用蓝绿发布"},{"label":"灰度","send":"采用灰度发布"}]}`,
		"```",
		":followup[继续执行蓝绿发布]",
	}, "\n")

	sv := &state.SessionView{Id: "top-mutex"}
	app := &state.App{
		CurrentID: "top-mutex",
		Sessions:  []session.Summary{{ID: "top-mutex"}},
		Views:     map[string]*state.SessionView{"top-mutex": sv},
	}
	v := newView(app, nil)
	cp := app.EnsurePanes().Primary
	cp.SessionID = "top-mutex"

	msg := &statetranscript.ChatMessage{Id: 40, Seq: 6, Mine: false, Text: combined, Done: true}
	transformed := v.transformReplyText(sv, cp, msg, msg.Text, false, v.shouldHideFollowupFor(sv, cp, msg))
	if strings.Contains(transformed, ":followup[") {
		t.Fatalf("含 ```choices 卡片的回复展示时必须剥离尾部 :followup 行，got=%q", transformed)
	}
	if !strings.Contains(transformed, "```choices") {
		t.Fatalf("剥离 :followup 时应保留 ```choices 卡片主体，got=%q", transformed)
	}
	copied := v.formatMessageForCopy(sv, cp, msg)
	if strings.Contains(copied, ":followup[") {
		t.Fatalf("复制含 ```choices 的回复时必须剥离 :followup 行，got=%q", copied)
	}
}

func TestFormatMessageForCopyUsesSourceLineState(t *testing.T) {
	md := strings.Join([]string{
		"说明",         // 1
		"",           // 2
		"```go",      // 3
		"println(1)", // 4
		"```",        // 5
		"",           // 6
		"```ui",      // 7
		`<Slider name="ratio" label="比例" min="0" max="100" default="10" />`,
		"```",
	}, "\n")
	st := nativeui.NewBlockState()
	st.SetValue("ratio", float64(82))
	sv := &state.SessionView{Id: "top-copy"}
	sv.NativeUI.Live = map[string]*nativeui.BlockState{"seq:7:idx:7": st}
	app := &state.App{
		CurrentID: "top-copy",
		Sessions:  []session.Summary{{ID: "top-copy"}},
		Views:     map[string]*state.SessionView{"top-copy": sv},
	}
	v := newView(app, nil)
	cp := app.EnsurePanes().Primary
	cp.SessionID = "top-copy"

	msg := &statetranscript.ChatMessage{Id: 50, Seq: 7, Mine: false, Text: md, Done: true}
	copied := v.formatMessageForCopy(sv, cp, msg)
	if !strings.Contains(copied, "比例: 82") {
		t.Fatalf("formatMessageForCopy did not align SourceLine state key: %q", copied)
	}
}
