// ext_chat_widgets_test.go 无头测试对话区扩展原生交互组件：
// MCP Elicitation 三出口表单校验与 FocusBind 真失焦、以及上下文记忆文件只读预览弹窗。
package extensions

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/core/commands/memory"
)

func TestElicitationCardValidationFocusBindAndThreeExits(t *testing.T) {
	p := testPalette()
	minVal := float64(1)
	maxVal := float64(50)
	req := mcp.ElicitContext{
		ServerID:   "srv-pg",
		ServerName: "Postgres",
		SessionID:  "s1",
		Request: content.FormRequest{
			Message: "请确认查询目标环境与返回行数上限",
			Fields: []content.FormField{
				{Name: "env", Label: "环境", Type: "string", Required: true, Options: []content.FormOption{{Value: "staging", Label: "预发"}, {Value: "prod", Label: "生产"}}},
				{Name: "limit", Label: "行数上限", Type: "integer", Required: true, Minimum: &minVal, Maximum: &maxVal},
				{Name: "table", Label: "表名", Type: "string", Required: true},
				{Name: "dryRun", Label: "仅演练", Type: "boolean", Default: true},
			},
		},
	}

	var gotAnswers []mcp.ElicitAnswer
	st := &stateext.ElicitationState{}
	st.Open(req, 1, nil)

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildElicitationCard(st, ElicitationHost{
			Reduced: true,
			OnAnswer: func(_ mcp.ElicitContext, ans mcp.ElicitAnswer) error {
				gotAnswers = append(gotAnswers, ans)
				return nil
			},
		})
	}, 640, 720)

	// 1. 首个文本输入框经 FocusBind 自动聚焦，按 Esc 真正释放焦点。
	tester.Frame()
	if !st.HandleFor("limit").Focused() {
		t.Fatal("首个数字输入框应经 FocusBind 获焦")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if st.FocusField != "" || st.HandleFor("limit").Focused() {
		t.Fatalf("按 Esc 后 Elicitation 输入框必须真正失焦：focus=%q focused=%v", st.FocusField, st.HandleFor("limit").Focused())
	}

	// 2. 必填项为空直接点「提交」应被校验拦截并展示内联红字，不触发 OnAnswer。
	if err := tester.Click("提交"); err != nil {
		t.Fatalf("点击提交按钮失败：%v", err)
	}
	tester.Frame()
	if len(gotAnswers) != 0 || st.Active == nil {
		t.Fatalf("必填项缺失时不应放行提交：answers=%+v", gotAnswers)
	}
	if _, ok := tester.Find("此项为必填项。"); !ok {
		t.Fatalf("校验失败应内联展示必填错误文案，texts=%v", tester.Texts())
	}

	// 3. 选中枚举项 + 填入合法数值和表名 -> 点击「提交」触发 accept。
	if err := tester.Click("预发"); err != nil {
		t.Fatalf("选择枚举芯片失败：%v", err)
	}
	st.SetTextDraft("limit", "20")
	st.SetTextDraft("table", "orders")
	SyncElicitationState(st)
	tester.Frame()
	if err := tester.Click("提交"); err != nil {
		t.Fatalf("填完合法值后点击提交失败：%v", err)
	}
	tester.Frame()
	if len(gotAnswers) != 1 || gotAnswers[0].Action != mcp.ElicitAccept {
		t.Fatalf("合法提交应回调 accept，got=%+v", gotAnswers)
	}
	if gotAnswers[0].Content["env"] != "staging" || gotAnswers[0].Content["limit"] != int64(20) || gotAnswers[0].Content["dryRun"] != true {
		t.Fatalf("提交载荷不符合预期：%+v", gotAnswers[0].Content)
	}

	// 4. 重新打开分别验证「拒绝提供(decline)」与「取消(cancel)」两个协议出口。
	st.Open(req, 0, nil)
	SyncElicitationState(st)
	tester.Frame()
	if err := tester.Click("拒绝提供"); err != nil {
		t.Fatalf("点击拒绝提供失败：%v", err)
	}
	tester.Frame()
	if len(gotAnswers) != 2 || gotAnswers[1].Action != mcp.ElicitDecline {
		t.Fatalf("点击拒绝提供应回调 decline，got=%+v", gotAnswers)
	}

	st.Open(req, 0, nil)
	SyncElicitationState(st)
	tester.Frame()
	if err := tester.Click("取消"); err != nil {
		t.Fatalf("点击取消失败：%v", err)
	}
	tester.Frame()
	if len(gotAnswers) != 3 || gotAnswers[2].Action != mcp.ElicitCancel {
		t.Fatalf("点击取消应回调 cancel，got=%+v", gotAnswers)
	}
	assertCleanExtSignals(t, tester)
}

func TestMemoryReadOnlyModal(t *testing.T) {
	p := testPalette()

	// 验证上下文记忆文件只读预览弹窗：展示路径、最后进入提示词时间、正文及外部打开回调。
	memState := &stateext.MemoryPreviewState{}
	promptTS := time.Date(2026, 12, 4, 9, 30, 0, 0, time.UTC).UnixMilli()
	memState.Show(memory.MemoryFileRef{
		Kind:           "learned",
		Path:           "/repo/.plume/memory/learned.md",
		Chars:          42,
		LastPromptedAt: promptTS,
	}, "项目经验（learned.md）", "# 核心约定\n始终使用 GOWORK=off 执行测试。")

	var openedPath string
	memTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildMemoryFileModal(memState, MemoryModalHost{
			OnOpenPath: func(path string) error {
				openedPath = path
				return nil
			},
		})
	}, 860, 720)

	memTester.Frame()
	if _, ok := memTester.Find("只读"); !ok {
		t.Fatal("记忆预览弹窗应标明只读徽标")
	}
	if _, ok := memTester.Find("文件路径：/repo/.plume/memory/learned.md"); !ok {
		t.Fatalf("记忆预览弹窗应展示完整文件路径，texts=%v", memTester.Texts())
	}
	if _, ok := memTester.Find("核心约定"); !ok {
		t.Fatalf("记忆预览弹窗应渲染只读正文内容，texts=%v", memTester.Texts())
	}
	if err := memTester.Click("在外部打开"); err != nil {
		t.Fatalf("点击在外部打开失败：%v", err)
	}
	if openedPath != "/repo/.plume/memory/learned.md" {
		t.Fatalf("点击在外部打开应回调目标路径，got=%q", openedPath)
	}
	assertCleanExtSignals(t, memTester)
}
