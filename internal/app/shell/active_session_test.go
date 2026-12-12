package shell

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
)

func TestActiveSessionFollowsSplitFocus(t *testing.T) {
	fixture := newSplitE2EHarness(t)
	app := fixture.app
	left := seedTestSession(t, fixture, "左会话", nil)
	right := seedTestSession(t, fixture, "右会话", nil)
	var changes []string
	app.Host.OnSessionChanged = func(sessionID string) {
		if app.RT.CurrentSessionID() != sessionID || app.CurrentID != sessionID || app.ActiveSessionID() != sessionID {
			t.Error("会话变更通知早于运行时或主窗口更新")
		}
		changes = append(changes, sessionID)
	}
	check := func(expected ...string) {
		t.Helper()
		current := expected[len(expected)-1]
		if app.CurrentID != current || app.ActiveSessionID() != current || app.RT.CurrentSessionID() != current || !slices.Equal(changes, expected) {
			t.Fatalf("主窗口、窗格、运行时、插件通知不一致：main=%t pane=%t runtime=%t notifications=%d want=%d",
				app.CurrentID == current, app.ActiveSessionID() == current, app.RT.CurrentSessionID() == current, len(changes), len(expected))
		}
	}
	app.sessions.OpenSession(left.ID)
	waitSessionLoaded(t, fixture, left.ID)
	check(left.ID)
	openSplitViaSidebarMenu(t, fixture, locales.In("zh-Hans"), right.ID)
	check(left.ID, right.ID)
	app.sessions.OpenSession(right.ID)
	app.sessions.ApplyComposerDraft(left.ID, "后台草稿", false, nil)
	fixture.settle()
	check(left.ID, right.ID)
	if app.Composer.Panes.Primary.Composer.Input != "后台草稿" || app.Composer.Panes.Secondary.Composer.Input != "" {
		t.Fatal("定向写入必须只更新左屏")
	}
	app.Composer.Panes.Secondary.Composer.Input = "右屏原文"
	app.panels.git.AppendComposerPrompt("面板提示")
	if app.Composer.Panes.Primary.Composer.Input != "后台草稿" || app.Composer.Panes.Secondary.Composer.Input != "右屏原文\n\n面板提示" {
		t.Fatal("面板提示应追加到当前窗格，不得覆盖另一屏草稿")
	}
	check(left.ID, right.ID)
	bounds := app.Composer.Panes.Primary.PaneRect
	fixture.tester.ClickAt(ui.Point{X: bounds.X + bounds.W/2, Y: bounds.Y + bounds.H/2})
	fixture.settle()
	check(left.ID, right.ID, left.ID)
	app.sessions.OpenSession("")
	check(left.ID, right.ID, left.ID, "")
}
