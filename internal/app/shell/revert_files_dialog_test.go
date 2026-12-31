package shell

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"plume/internal/app/shell/turnhost"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func TestRevertExplainsCommandChangesOutsideGit(t *testing.T) {
	h := newHarness(t)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	sid, view, absPath, _ := seedSessionWithFileChange(t, h, t.TempDir(), "notes.md", "第一版\n", "第二版\n")
	command := &statetranscript.ToolCallEntry{Id: "call-2", Name: "bash", Done: true, Changes: &llm.FileChangeRef{NoGit: true}}
	reply := view.Messages[1]
	hint := locales.RevertNoGitHint()

	// 只跑过命令：没有文件可退，照常撤回，只提示一句。
	edited := reply.ToolCalls
	reply.ToolCalls = []*statetranscript.ToolCallEntry{command}
	reverted := false
	turnhost.RequestRevertWithFilesFor(&h.app.App, sid, view.Messages[0], true,
		func(string, *statetranscript.ChatMessage, bool) { reverted = true })
	h.settle()
	if !reverted || h.app.AgentRuntime.Workflow.RevertModal != nil {
		t.Fatalf("没有文件可退时不该多弹一个确认框，已撤回=%v", reverted)
	}
	if !h.tester.HasText(hint) {
		t.Fatalf("应提示命令改过的文件不会撤回，画面=%q", h.tester.Texts())
	}

	// 同时改过文件：确认框里带上这句话，但仍可以连文件一起撤回。
	reply.ToolCalls = append(edited, command)
	turnhost.RequestRevertWithFilesFor(&h.app.App, sid, view.Messages[0], true, nil)
	h.applyUntil("预演完成", func() bool {
		st := h.app.AgentRuntime.Workflow.RevertModal
		return st != nil && !st.Checking
	})
	h.settle()
	if !h.tester.HasText(hint) || !h.tester.HasText(locales.RevertWithFilesButton()) {
		t.Fatalf("确认框应说明命令的改动，并保留连文件撤回，画面=%q", h.tester.Texts())
	}
	outDir := strings.TrimSpace(os.Getenv("PLUME_DELIVERY_VISUAL_DIR"))
	saveTopbarCropPNG(t, outDir, "revert_no_git_light", h.tester.Image())
	h.app.Prefs.SetTheme(string(mygo.ThemeDark))
	h.notifyAll()
	h.tester.SetDark(true)
	h.settle()
	saveTopbarCropPNG(t, outDir, "revert_no_git_dark", h.tester.Image())

	turnhost.ExecuteRevertWithFiles(&h.app.App, &h.app.turnHost, true, nil)
	h.applyUntil("连文件撤回完成", func() bool { return h.app.AgentRuntime.Workflow.RevertModal == nil })
	if got, err := os.ReadFile(absPath); err != nil || string(got) != "第一版\n" {
		t.Fatalf("工具改过的文件应退回，实际=%q err=%v", got, err)
	}
}
