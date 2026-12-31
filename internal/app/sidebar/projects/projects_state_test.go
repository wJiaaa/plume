// projects_state_test.go 验证侧栏项目域告警去重签名与私有视图状态在 Host 重接线前后保活。
package projects

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
)

func TestHostNoticeSigsAndViewStatePreserveAcrossRewire(t *testing.T) {
	a := &state.App{}
	host := &Host{}
	host.ViewState().SetShownCount("p1", 25)
	pickerScroll := host.ViewState().ProjectPickerScroll()
	branchScroll := host.ViewState().BranchMenuScroll()
	host.ViewState().SetProjectEditName("demo-edit")
	prevView := host.ViewState()

	cfg := project.ProjectConfig{Refused: []string{"permission_mode"}}
	newView(a, host).emitProjectConfigNoticeIfChanged("/repo/a", cfg)
	if len(a.PendingToasts) != 1 {
		t.Fatalf("首次命中告警配置应弹出 1 条 warning Toast，实际=%d", len(a.PendingToasts))
	}

	gitOpened := ""
	host.Deps = Deps{OpenGitPanel: func(cwd string) { gitOpened = cwd }}
	if host.ViewState() != prevView {
		t.Fatalf("重接线后 ViewState 应复用原指针：want=%p got=%p", prevView, host.ViewState())
	}
	if got := host.ViewState().ShownCount("p1", 5); got != 25 {
		t.Fatalf("重接线后项目分页计数不应丢失：want=25 got=%d", got)
	}
	if got := host.ViewState().ProjectPickerScroll(); got != pickerScroll {
		t.Fatalf("重接线后项目选择器滚动状态实例不应丢失：want=%p got=%p", pickerScroll, host.ViewState().ProjectPickerScroll())
	}
	if got := host.ViewState().ProjectEditName(); got != "demo-edit" {
		t.Fatalf("重接线后项目编辑名草稿不应丢失：want=demo-edit got=%q", got)
	}
	if got := host.ViewState().BranchMenuScroll(); got != branchScroll {
		t.Fatalf("重接线后分支弹层滚动状态实例不应丢失：want=%p got=%p", branchScroll, got)
	}
	host.OpenGitPanel("/repo/b")
	if gitOpened != "/repo/b" {
		t.Fatalf("替换 Deps 后新依赖未生效：got=%q", gitOpened)
	}

	// 重接线后相同配置不得重复刷屏，ResetNoticeSigs 后应恢复首进提醒。
	newView(a, host).emitProjectConfigNoticeIfChanged("/repo/a", cfg)
	if len(a.PendingToasts) != 1 {
		t.Fatalf("重接线后相同告警签名不应重复弹 Toast，实际=%d", len(a.PendingToasts))
	}
	host.ViewState().ResetNoticeSigs()
	newView(a, host).emitProjectConfigNoticeIfChanged("/repo/a", cfg)
	if len(a.PendingToasts) != 2 {
		t.Fatalf("ResetNoticeSigs 后应重新提醒，实际=%d", len(a.PendingToasts))
	}
}

func TestSaveProjectsBlockedAfterUnquarantinedLoadError(t *testing.T) {
	dataDir := t.TempDir()
	wsDir := t.TempDir()
	projPath := filepath.Join(dataDir, "projects.json")
	const originalRaw = `{"projects":[{"id":"orig","name":"Orig","path":"/repo/orig"}]}`
	if err := os.WriteFile(projPath, []byte(originalRaw), 0o600); err != nil {
		t.Fatal(err)
	}
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir})
	defer rt.Close(time.Second, nil, nil)
	rt.Data.BlockProjectSave(errors.New("permission denied"))

	a := &state.App{
		RT:      rt,
		DataDir: dataDir,
	}
	// 1. 入口层拦截 CreateProject：不改内存、不落盘、只弹 1 条错误 Toast（无矛盾成功提示）。
	if created := CreateProject(a, nil, "Blocked", []string{wsDir}); created != nil {
		t.Fatalf("写盘阻断期间 CreateProject 必须返回 nil，got=%+v", created)
	}
	if len(a.Projects()) != 0 {
		t.Fatalf("写盘阻断期间不得修改内存 Projects，got=%+v", a.Projects())
	}
	if len(a.PendingToasts) != 1 || a.PendingToasts[0].Type != "error" {
		t.Fatalf("CreateProject 阻断时应仅弹出 1 条 error Toast，got=%+v", a.PendingToasts)
	}

	// 2. 直接 SaveProjects 同样被拦截且不覆写磁盘原文件。
	a.PendingToasts = nil
	a.ReplaceProjects([]project.Project{{ID: "new", Name: "New", Path: "/repo/new"}})
	SaveProjects(a)
	rt.Data.ProjectWriter.Flush()

	afterRaw, err := os.ReadFile(projPath)
	if err != nil || string(afterRaw) != originalRaw {
		t.Fatalf("写盘阻断期间不得覆写 projects.json: got=%q err=%v", afterRaw, err)
	}
	if len(a.PendingToasts) != 1 || a.PendingToasts[0].Type != "error" {
		t.Fatalf("写盘阻断时应弹出错误提示 Toast，got=%+v", a.PendingToasts)
	}
}

func TestPromoteChatWorkspaceLocalizedMessages(t *testing.T) {
	tt := ui.NewTester(func() {}, 10, 10)
	defer tt.Close()
	defer tt.SetLocale("")

	a := &state.App{}
	tt.SetLocale("en")
	if _, _, err := PromoteChatWorkspaceToDir(a, nil, "s1", "", "   "); err == nil || err.Error() != locales.In("en").ProjectsPromoteEmptyDirErr() {
		t.Fatalf("英文态空目录错误未本地化：got=%v", err)
	}

	gotTitle := make(chan string, 1)
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir:  t.TempDir(),
		Dispatch: func(fn func()) { fn() },
	})
	defer rt.Close(time.Second, nil, nil)
	a.RT = rt
	a.Host.OpenDirDialog = func(opts mygo.OpenDialogOptions) ([]string, error) {
		gotTitle <- opts.Title
		return nil, nil
	}
	PromoteChatWorkspace(a, nil, "s1", "")
	select {
	case title := <-gotTitle:
		if title != locales.In("en").ProjectsPromoteSelectDirTitle() {
			t.Fatalf("英文态目录选择框标题未本地化：got=%q", title)
		}
		for _, r := range title {
			if unicode.Is(unicode.Han, r) {
				t.Fatalf("英文态目录选择框标题残留中文：%q", title)
			}
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待 OpenDirDialog 调用超时")
	}
}
