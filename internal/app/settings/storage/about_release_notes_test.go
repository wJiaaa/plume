// about_release_notes_test.go 无头验证关于页底部常驻展示当前版本对应语言（zh-Hans / en）更新日志。
package storage

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestAboutPageAlwaysDisplaysLocalizedCurrentVersionNotes(t *testing.T) {
	a := &state.App{
		DataDir: t.TempDir(),
		Prefs:   state.DefaultPreferences(),
	}
	a.Host.Upd.Status = state.UpdateIdle // 无待安装新版本时也必须常驻展示当前版本更新日志
	host := &Host{
		AppVersionString:    func() string { return "0.1.0" },
		UpdateProgressRatio: func() float32 { return 0 },
		CheckForUpdates:     func(bool) {},
	}

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	// 1. 默认中文环境应展示当前版本中文更新日志，不混入英文段。
	zhTester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Scroll(c.Key("about-zh-scroll")).Fill().Children(func() {
			ui.Column(c).FillWidth().Padding(16).Gap(16).Children(func() {
				BuildAboutPage(a, host, c, p, locales.In("zh-Hans"))
			})
		})
	}, 920, 1400)
	zhTester.Frame()
	zhText := strings.Join(zhTester.Texts(), "\n")
	if !strings.Contains(zhText, "当前版本更新日志（v0.1.0）") || !strings.Contains(zhText, "浅色与深色主题独立配色") {
		t.Fatalf("中文关于页底部应常驻展示当前版本中文更新日志：%s", zhText)
	}
	if strings.Contains(zhText, "Native Go/MyGo desktop UI") {
		t.Fatalf("中文关于页不应混入英文更新日志：%s", zhText)
	}

	// 2. 验证英文切分纯函数返回英文段且不混入中文。
	enNotes := CurrentVersionAboutNotes("0.1.0", "en")
	if !strings.Contains(enNotes, "Native Go/MyGo desktop UI") || strings.Contains(enNotes, "浅色与深色主题独立配色") {
		t.Fatalf("英文当前版本更新日志切分异常：%q", enNotes)
	}
	bilingual := "## 中文\n- 仅中文可见\n## English\n- English only"
	if got := SelectAboutReleaseNotes(bilingual, "en-US"); got != "- English only" {
		t.Fatalf("SelectAboutReleaseNotes 英文切分失败：%q", got)
	}
	if got := SelectAboutReleaseNotes(bilingual, "zh-Hans"); got != "- 仅中文可见" {
		t.Fatalf("SelectAboutReleaseNotes 中文切分失败：%q", got)
	}
}
