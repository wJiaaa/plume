// ext_chat_widgets_test.go 无头测试对话区 4 个扩展原生交互组件：
// MCP Elicitation 三出口表单校验与 FocusBind 真失焦、待审核项目钩子横幅与按工作树独立批准、
// 500 条钩子运行记录弹窗筛选与展开明细、以及上下文记忆文件只读预览弹窗。
package extensions

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/hooks"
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

func TestPendingHooksBannerAndWorktreeIsolatedApproval(t *testing.T) {
	p := testPalette()
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	wtA := filepath.Join(tmp, "wt-a")
	wtB := filepath.Join(tmp, "wt-b")

	// 在两个独立工作树分别写入相同的项目钩子配置。
	hookJSON := `{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "bash",
        "hooks": [
          {"type": "command", "command": "echo check-a", "timeoutSeconds": 30},
          {"type": "command", "command": "echo check-b", "timeoutSeconds": 30}
        ]
      }
    ]
  }
}`
	for _, dir := range []string{wtA, wtB} {
		cfgDir := filepath.Join(dir, ".plume")
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			t.Fatalf("创建 .plume 目录失败：%v", err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(hookJSON), 0o600); err != nil {
			t.Fatalf("写入项目钩子配置失败：%v", err)
		}
	}

	store := hooks.NewStore(dataDir)
	inspA := store.InspectWorkspace(wtA)
	if len(inspA.Pending) != 2 {
		t.Fatalf("工作树 A 应有 2 条待审核钩子，got=%d err=%q", len(inspA.Pending), inspA.LoadError)
	}

	st := &stateext.PendingHooksState{}
	st.SyncInspection(inspA)

	host := PendingHooksHost{
		OnApprove: func(workspaceDir, fp string) error {
			return store.Approve(workspaceDir, fp)
		},
		OnReject: func(workspaceDir, fp string) error {
			return store.Reject(workspaceDir, fp)
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(12)).Children(func() {
			BuildPendingHooksBanner(st, host)
		})
		BuildPendingHooksDialog(st, host)
	}, 840, 760)

	// 1. 输入框上方横幅准确显示「该项目有 2 条待审核钩子」，点击「逐条审查」弹出审查框。
	tester.Frame()
	if _, ok := tester.Find("该项目有 2 条待审核钩子"); !ok {
		t.Fatalf("待审核钩子横幅标题缺失，texts=%v", tester.Texts())
	}
	if err := tester.Click("逐条审查"); err != nil {
		t.Fatalf("点击逐条审查按钮失败：%v", err)
	}
	tester.Frame()
	if !st.DialogOpen {
		t.Fatal("点击逐条审查应打开弹窗")
	}

	// 2. 批准第一条钩子，拒绝第二条钩子（仅作用于工作树 A）。
	fp0 := inspA.Pending[0].Fingerprint
	fp1 := inspA.Pending[1].Fingerprint
	if err := tester.Click("批准信任"); err != nil {
		t.Fatalf("点击批准信任失败：%v", err)
	}
	tester.Frame()
	if st.PendingCount() != 1 {
		t.Fatalf("批准第一条后剩余待审核数应为 1，got=%d", st.PendingCount())
	}
	if err := tester.Click("拒绝"); err != nil {
		t.Fatalf("点击拒绝失败：%v", err)
	}
	tester.Frame()
	if st.PendingCount() != 0 || st.DialogOpen {
		t.Fatalf("全部审核完毕后待审核数应清零且弹窗关闭：cnt=%d open=%v", st.PendingCount(), st.DialogOpen)
	}

	// 3. 验证持久化信任状态：工作树 A 中 fp0=Approved, fp1=Rejected；工作树 B 仍全部保持 Pending（独立隔离）。
	stA0, _ := store.TrustStatusOf(wtA, fp0)
	stA1, _ := store.TrustStatusOf(wtA, fp1)
	stB0, _ := store.TrustStatusOf(wtB, fp0)
	stB1, _ := store.TrustStatusOf(wtB, fp1)
	if stA0 != hooks.TrustApproved || stA1 != hooks.TrustRejected {
		t.Fatalf("工作树 A 审核结果未正确持久化：fp0=%q fp1=%q", stA0, stA1)
	}
	if stB0 != hooks.TrustPending || stB1 != hooks.TrustPending {
		t.Fatalf("工作树 B 必须独立保持待审核态，绝不共享工作树 A 信任：fp0=%q fp1=%q", stB0, stB1)
	}
	assertCleanExtSignals(t, tester)
}

func TestHookRuns500ModalAndMemoryReadOnlyModal(t *testing.T) {
	p := testPalette()

	// 构造 520 条运行记录，验证仅展示最新 500 条并支持按状态筛选与展开详情。
	records := make([]hooks.RunRecord, 520)
	baseTS := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC).UnixMilli()
	for i := range records {
		status := hooks.RunStatusOK
		summary := "通过检查"
		if i == 519 {
			status = hooks.RunStatusBlocked
			summary = "禁止向生产库写入"
		}
		records[i] = hooks.RunRecord{
			ID:         fmt.Sprintf("hk-%03d", i),
			Timestamp:  baseTS + int64(i*1000),
			SessionID:  "s1",
			Event:      hooks.EventPreToolUse,
			Scope:      hooks.ScopeProject,
			Command:    fmt.Sprintf("guard-cmd --token=[REDACTED] #%03d", i),
			Status:     status,
			ExitCode:   2,
			DurationMs: 145,
			Summary:    summary,
		}
	}

	runsState := &stateext.HookRunsModalState{}
	runsState.Show("s1")
	var copied string

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildHookRunsModal(runsState, HookRunsHost{
			Records:    func() []hooks.RunRecord { return records },
			OnCopyText: func(text string) { copied = text },
		})
	}, 900, 760)

	tester.Frame()
	if _, ok := tester.Find("500 / 500"); !ok {
		t.Fatalf("超过 500 条记录应裁剪为 500 / 500，texts=%v", tester.Texts())
	}
	if err := tester.Click("已阻断"); err != nil {
		t.Fatalf("点击已阻断状态筛选失败：%v", err)
	}
	tester.Frame()
	if _, ok := tester.Find("1 / 500"); !ok {
		t.Fatalf("筛选已阻断后应显示 1 / 500，texts=%v", tester.Texts())
	}
	if err := tester.Click("hk-519"); err != nil {
		t.Fatalf("展开运行记录明细失败：%v", err)
	}
	tester.Frame()
	if _, ok := tester.Find("结果摘要：禁止向生产库写入"); !ok {
		t.Fatalf("展开运行记录后应展示脱敏结果摘要，texts=%v", tester.Texts())
	}
	if err := tester.Click("复制"); err != nil {
		t.Fatalf("点击复制脱敏命令失败：%v", err)
	}
	if copied != "guard-cmd --token=[REDACTED] #519" {
		t.Fatalf("复制内容应为脱敏命令，got=%q", copied)
	}
	assertCleanExtSignals(t, tester)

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
