// bots_group_panel_terminals_test.go 真渲染验证群面板的「后台任务」把各拍档会话开着的终端也汇总进来：标「拍档 · 项目」，
// 前台跑着进程的默认展开并内嵌这个终端；项目跟着面板顶部的项目切换（含「全部项目」），筛选只按拍档。
// 选「全部项目」时文件页和 Git 页只给一句去顶部选项目的提示。
// 设置 PLUME_DUMP_BOTS_GROUP_SHOTS=<目录> 时另存右侧面板的浅深色截图，并在两个项目间来回切，各存一张文件页与 git 页；
// 选「全部项目」时文件页和 git 页各存一张提示去顶部选项目的图。
package shell

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	panelfiles "plume/internal/app/panel/files"
	panelframe "plume/internal/app/panel/frame"
	panelgit "plume/internal/app/panel/git"
	"plume/internal/app/panel/terminal"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
)

func TestBotsGroupPanelAggregatesMemberTerminals(t *testing.T) {
	m := locales.In("zh-Hans")
	h := newHarness(t)
	call, modelID := openBotsShell(t, h)
	root := t.TempDir()
	alpha, beta := filepath.Join(root, "alpha"), filepath.Join(root, "beta")
	for _, dir := range []string{alpha, beta} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# demo\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(beta, "notes.md"), []byte("# beta notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	newBot := func(name, avatar string) string {
		var res struct {
			Bot struct {
				ID string `json:"id"`
			} `json:"bot"`
		}
		call("bots.create", map[string]any{"name": name, "avatar": avatar, "model": modelID, "memoryOff": true}, &res)
		if res.Bot.ID == "" {
			t.Fatalf("建拍档 %s 没拿到 ID", name)
		}
		return res.Bot.ID
	}
	fox, cat := newBot("小狐", "fox"), newBot("小猫", "cat")
	var created struct {
		Group botsGroupView `json:"group"`
	}
	call("bots.groups.create", map[string]any{
		"name": "面板群", "members": []string{fox, cat}, "owner": fox,
		"projects": []map[string]any{{"dir": alpha}, {"dir": beta}},
	}, &created)
	g := created.Group
	if g.ID == "" || len(g.Projects) != 2 {
		t.Fatalf("建群应带两个项目：%+v", g)
	}
	h.applyUntil("群出现在左栏", func() bool {
		h.tester.Frame()
		return h.tester.HasText("面板群")
	})
	if err := h.tester.Click("面板群"); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("群页借用右侧面板", func() bool {
		h.tester.Frame()
		return h.app.PanelSessionID() != h.app.CurrentID
	})

	// 小猫在 alpha、小狐在 beta 各回一句，开出它们在这两个项目里的会话。
	say := func(bot, text, reply string) {
		t.Helper()
		h.model = &scriptedModel{next: make(chan string, 1)}
		h.model.next <- reply
		close(h.model.next)
		call("bots.group.send", map[string]any{"id": g.ID, "text": text}, nil)
		deadline := time.Now().Add(8 * time.Second)
		h.applyUntil(text+" 有了回复", func() bool {
			h.tester.Frame()
			var msgs struct {
				Messages []struct{ Author, Text string }
			}
			call("bots.group.messages", map[string]any{"id": g.ID}, &msgs)
			for _, msg := range msgs.Messages {
				if msg.Author == bot && msg.Text != "" {
					return true
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("等不到回复进群：%+v", msgs.Messages)
			}
			return false
		})
	}
	say(cat, "@小猫 看看 alpha 项目", "看过了。")
	say(fox, "@小狐 看看 beta 项目", "beta 也看过了，初始化脚本跑完了。")
	catSID := botsProjectSession(t, call, g.ID, cat, alpha)
	foxSID := botsProjectSession(t, call, g.ID, fox, beta)

	// 两位拍档的会话各开一个终端：小猫在 alpha 里跑着 dev（脚本把终端标题设成前台程序，像真的 shell 那样），
	// 小狐在 beta 里留一个跑完的初始化脚本。测试替身的终端都从数据目录起步，脚本放那里。
	devScript := "printf '\\033]0;npm run dev\\007'\necho '  VITE ready in 312 ms'\necho '  Local: http://localhost:5173/'\nsleep 60\n"
	if err := os.WriteFile(filepath.Join(h.app.DataDir, "dev.sh"), []byte(devScript), 0o600); err != nil {
		t.Fatal(err)
	}
	runner, ok := h.app.RT.Ext.TermExec.(interface {
		RunFromUIWithExit(ctx context.Context, opts bgjobs.TerminalRunOptions, onExit func(tabID string, exitCode int)) (bgjobs.TerminalRunResult, error)
	})
	if !ok {
		t.Fatal("托管终端执行器应能在 UI 线程直接派发")
	}
	for _, opts := range []bgjobs.TerminalRunOptions{
		{SessionID: catSID, CWD: alpha, Title: "dev", Command: "sh dev.sh"},
		{SessionID: foxSID, CWD: beta, Title: "init", Command: "echo ready"},
	} {
		if _, err := runner.RunFromUIWithExit(context.Background(), opts, nil); err != nil {
			t.Fatalf("给 %s 开终端失败：%v", opts.SessionID, err)
		}
	}
	var catTab, foxTab int
	h.applyUntil("两个终端开好", func() bool {
		if ids := h.app.panels.terminal.SessionTerminalTabIDs(catSID); len(ids) == 1 {
			catTab = ids[0]
		}
		if ids := h.app.panels.terminal.SessionTerminalTabIDs(foxSID); len(ids) == 1 {
			foxTab = ids[0]
		}
		return catTab > 0 && foxTab > 0
	})
	job, err := h.app.RT.Ext.BgJobs.Launch(bgjobs.LaunchRequest{
		SessionID: catSID, Kind: bgjobs.KindCommand, Command: "sleep 60", Description: "监听构建", CWD: alpha,
	})
	if err != nil {
		t.Fatalf("给小猫起后台任务失败：%v", err)
	}
	t.Cleanup(func() { _ = h.app.RT.Ext.BgJobs.Kill(job.ID, true) })

	panelframe.OpenTasksPanel(&h.app.App, &h.app.panels.frame, "")
	for range 40 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	// 面板顶部的项目切换管整个面板：选某个项目时只汇总那个项目里的会话，选「全部项目」时汇总全部。
	pickProject := func(name string) {
		t.Helper()
		if _, open := h.tester.AccessByRole(ui.RoleMenuItem, name); !open {
			p, ok := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
			if !ok {
				t.Fatalf("群面板顶部应有项目切换：%v", h.tester.Texts())
			}
			h.tester.ClickAt(p.Bounds.Center())
		}
		var item ui.AccessInfo
		h.applyUntil("项目菜单里有 "+name, func() bool {
			h.tester.Frame()
			var ok bool
			item, ok = h.tester.AccessByRole(ui.RoleMenuItem, name)
			return ok
		})
		h.tester.ClickAt(item.Bounds.Center())
		h.settle()
	}
	pickProject(m.PanelScopeAllProjects())
	h.applyUntil("全部项目下列出两位拍档的终端，各标拍档和项目", func() bool {
		h.tester.Frame()
		return h.tester.HasText(m.PanelTerminalTitle()) && h.tester.HasText("小猫 · alpha") && h.tester.HasText("小狐 · beta")
	})
	if !h.tester.HasText("监听构建") {
		t.Fatalf("后台任务照样汇总：%v", h.tester.Texts())
	}
	// 小猫的 dev 跑着进程：标题带上前台程序名，默认展开，终端就画在卡片里；小狐的初始化脚本已跑完，收着。
	shown := func(tabID int) bool {
		handle := terminal.TabHandle(&h.app.panels.terminal, tabID)
		return handle != nil && handle.Valid()
	}
	h.applyUntil("跑着进程的终端默认展开", func() bool {
		h.tester.Frame()
		return h.tester.HasText("dev · npm") && shown(catTab)
	})
	if shown(foxTab) {
		t.Fatal("空闲的终端默认应收着，不内嵌")
	}

	if dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS")); dir != "" {
		dumpBotsLightDark(t, h, dir, "bots-panel-tasks")
		picker, ok := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
		if !ok {
			t.Fatalf("群面板顶部应有项目切换：%v", h.tester.Texts())
		}
		h.tester.ClickAt(picker.Bounds.Center())
		h.applyUntil("项目菜单列出全部项目、两个项目和添加工作项目", func() bool {
			h.tester.Frame()
			_, all := h.tester.AccessByRole(ui.RoleMenuItem, m.PanelScopeAllProjects())
			_, a := h.tester.AccessByRole(ui.RoleMenuItem, "alpha")
			_, b := h.tester.AccessByRole(ui.RoleMenuItem, "beta")
			_, add := h.tester.AccessByRole(ui.RoleMenuItem, m.PanelScopeAddProject())
			return all && a && b && add
		})
		dumpBotsLightDark(t, h, dir, "bots-panel-projects")
		// 来回切项目：先切到 beta 看文件，再切回 alpha 看 git 改动（alpha 这时才建成仓库，留一处改动和一个新文件）。
		pickProject("beta")
		panelfiles.OpenFilesPanel(&h.app.App, &h.app.panels.files)
		h.applyUntil("文件页列出 beta 的文件", func() bool {
			h.tester.Frame()
			return h.tester.HasText("notes.md")
		})
		dumpBotsLightDark(t, h, dir, "bots-panel-files")
		runEnvTestGit(t, alpha, "init", "-b", "main")
		runEnvTestGit(t, alpha, "config", "user.name", "Plume Smoke")
		runEnvTestGit(t, alpha, "config", "user.email", "smoke@plume.local")
		runEnvTestGit(t, alpha, "add", "README.md")
		runEnvTestGit(t, alpha, "commit", "-m", "chore: init")
		if err := os.WriteFile(filepath.Join(alpha, "README.md"), []byte("# demo\n\n登录页改版说明\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(alpha, "login.ts"), []byte("export const login = () => {}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		pickProject("alpha")
		panelgit.OpenGitPanel(&h.app.App, &h.app.panels.git)
		h.applyUntil("git 页列出 alpha 的改动", func() bool {
			h.tester.Frame()
			return h.tester.HasText("login.ts")
		})
		dumpBotsLightDark(t, h, dir, "bots-panel-git")
		panelframe.OpenTasksPanel(&h.app.App, &h.app.panels.frame, "")
		h.settle()
	}

	// 选 alpha 时只汇总 alpha 里的：小猫的终端和任务在，小狐在 beta 的初始化脚本不在。
	pickProject("alpha")
	h.applyUntil("选 alpha 后只剩 alpha 里的终端", func() bool {
		h.tester.Frame()
		return h.tester.HasText("小猫 · alpha") && h.tester.HasText("监听构建") && !h.tester.HasText("小狐 · beta")
	})

	// 回到全部项目，再按拍档筛：选「小狐」只剩它的终端。
	pickProject(m.PanelScopeAllProjects())
	filter, ok := h.tester.AccessByRole(ui.RoleButton, m.DiagFilter())
	if !ok {
		t.Fatalf("汇总时顶部应有来源筛选：%v", h.tester.Texts())
	}
	h.tester.ClickAt(filter.Bounds.Center())
	h.tester.Frame()
	item, ok := h.tester.AccessByRole(ui.RoleMenuItem, "小狐")
	if !ok {
		t.Fatalf("来源菜单应列出小狐：%v", h.tester.Texts())
	}
	h.tester.ClickAt(item.Bounds.Center())
	h.applyUntil("按拍档筛后只剩小狐的终端", func() bool {
		h.tester.Frame()
		return h.tester.HasText("小狐 · beta") && !h.tester.HasText("小猫 · alpha")
	})

	// 「全部项目」下文件页和 Git 页没有目录可看，各给一句去顶部选项目的提示；选了项目换成文件树，
	// 再切回全部项目时提示盖过上一个项目留下的文件树。
	panelfiles.OpenFilesPanel(&h.app.App, &h.app.panels.files)
	h.applyUntil("全部项目下文件页提示去顶部选项目", func() bool {
		h.tester.Frame()
		return h.tester.HasText(m.PanelScopePickProjectFiles())
	})
	shots := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
	if shots != "" {
		dumpBotsLightDark(t, h, shots, "bots-panel-files-all-projects")
	}
	pickProject("beta")
	h.applyUntil("选 beta 后文件页列出 beta 的文件", func() bool {
		h.tester.Frame()
		return h.tester.HasText("notes.md") && !h.tester.HasText(m.PanelScopePickProjectFiles())
	})
	pickProject(m.PanelScopeAllProjects())
	h.applyUntil("切回全部项目后文件页又只剩提示", func() bool {
		h.tester.Frame()
		return h.tester.HasText(m.PanelScopePickProjectFiles()) && !h.tester.HasText("notes.md")
	})
	panelgit.OpenGitPanel(&h.app.App, &h.app.panels.git)
	h.applyUntil("全部项目下 Git 页提示去顶部选项目", func() bool {
		h.tester.Frame()
		return h.tester.HasText(m.PanelScopePickProjectGit())
	})
	if shots != "" {
		dumpBotsLightDark(t, h, shots, "bots-panel-git-all-projects")
	}
}
