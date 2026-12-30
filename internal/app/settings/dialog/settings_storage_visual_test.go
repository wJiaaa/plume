// settings_storage_visual_test.go 验证存储设置页区间清理行间距、日历弹层交互与 Escape 防误关，
// 并在设置 PLUME_STORAGE_SNAPSHOT_DIR 时输出浅/深色及窄窗像素核对 PNG。
package dialog

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestStorageSettingsDatePickerInteractionAndSpacing(t *testing.T) {
	app := newNarrowSettingsApp(t)
	host := newNarrowSettingsHost()
	tester, dlg := renderSettingsInLocaleWithHost(t, app, host, statenav.SecStorage, "zh-Hans", 1080, 760)
	st := host.Storage.State()
	m := locales.In("zh-Hans")

	detail, okDetail := tester.Find(m.SettingsStorageCustomRangeDetail())
	if !okDetail {
		t.Fatal("未找到按日期区间清理说明文案")
	}
	startIn, okStart := tester.AccessByRole(ui.RoleTextField, m.SettingsStorageDateStart())
	endIn, okEnd := tester.AccessByRole(ui.RoleTextField, m.SettingsStorageDateEnd())
	if !okStart || !okEnd {
		t.Fatalf("未找到起止日期输入框：okStart=%v okEnd=%v", okStart, okEnd)
	}
	assertInsideRight(t, "开始日期输入框", startIn.Bounds, dlg)
	assertInsideRight(t, "结束日期输入框", endIn.Bounds, dlg)
	if endIn.Bounds.Y-startIn.Bounds.Y > 4 || startIn.Bounds.Y-endIn.Bounds.Y > 4 {
		t.Fatalf("起止日期框应同行对齐：start=%#v end=%#v", startIn.Bounds, endIn.Bounds)
	}
	// 确认标题/说明行与日期选择器之间存在清晰呼吸间距（不再 0px 紧贴分隔线）。
	gap := startIn.Bounds.Y - (detail.Y + detail.H)
	if gap < 8 || gap > 32 {
		t.Fatalf("按日期区间清理说明与日期选择器间距异常：gap=%.1fpx detail=%#v start=%#v", gap, detail, startIn.Bounds)
	}
	// 1080px 常规窗口下，近 7 天预设应与日期框同行排布，不单独折成孤行。
	chip7, okChip := tester.Find(m.SettingsStorageDatePreset(7))
	if !okChip {
		t.Fatal("未找到近 7 天预设按钮")
	}
	if chip7.Y-startIn.Bounds.Y > 8 || startIn.Bounds.Y-chip7.Y > 8 {
		t.Fatalf("常规窗口下预设芯片应与日期框同行对齐：start=%#v chip7=%#v", startIn.Bounds, chip7)
	}
	assertInsideRight(t, "近 7 天芯片", chip7, dlg)

	// 点击日历按钮打开区间日历弹层，此时按 Escape 只能关闭日历弹层，不能误关设置弹窗。
	if err := tester.Click("打开日历：" + m.SettingsStorageDateStart()); err != nil {
		t.Fatalf("点击开始日期日历按钮失败：%v", err)
	}
	tester.Frame()
	tester.Frame()
	if !st.IsStorageDatePickerOpen() {
		t.Fatal("点击日历按钮后 StorageDatePickerOpen 应为 true")
	}
	if !HasSettingsChildOverlay(app, host) {
		t.Fatal("日历弹层打开时 HasSettingsChildOverlay 必须返回 true")
	}

	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if st.IsStorageDatePickerOpen() {
		t.Fatal("按 Escape 后日历弹层应关闭")
	}
	if !app.Settings.SettingsOpen {
		t.Fatal("日历弹层打开时按 Escape 不得误关整个设置弹窗")
	}

	// 再次打开并用鼠标点选两天（全程零手填），验证写回状态并自动收起弹层。
	now := time.Now().In(time.Local)
	d1 := time.Date(now.Year(), now.Month(), 4, 0, 0, 0, 0, time.Local).Format("2006-01-02")
	d2 := time.Date(now.Year(), now.Month(), 9, 0, 0, 0, 0, time.Local).Format("2006-01-02")
	if err := tester.Click("打开日历：" + m.SettingsStorageDateStart()); err != nil {
		t.Fatalf("再次打开日历失败：%v", err)
	}
	tester.Frame()
	tester.Frame()
	if err := tester.Click(d1); err != nil {
		t.Fatalf("点选 %s 失败：%v", d1, err)
	}
	tester.Frame()
	if err := tester.Click(d2); err != nil {
		t.Fatalf("点选 %s 失败：%v", d2, err)
	}
	tester.Frame()
	if st.StorageDateStart != d1 || st.StorageDateEnd != d2 || st.IsStorageDatePickerOpen() {
		t.Fatalf("点选起止日期后状态不符：start=%q end=%q open=%v",
			st.StorageDateStart, st.StorageDateEnd, st.IsStorageDatePickerOpen())
	}
	assertCleanDialogInternalSignals(t, tester)
}

func TestStorageSettingsVisualSnapshots(t *testing.T) {
	outDir := os.Getenv("PLUME_STORAGE_SNAPSHOT_DIR")
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(time.Local)
	dStart := time.Date(now.Year(), now.Month(), 3, 0, 0, 0, 0, time.Local).Format("2006-01-02")
	dEnd := time.Date(now.Year(), now.Month(), 11, 0, 0, 0, 0, time.Local).Format("2006-01-02")

	renderScene := func(name string, dark bool, w, h int, setup func(*state.App, *Host), after func(*ui.Tester)) {
		t.Helper()
		app := newNarrowSettingsApp(t)
		app.Settings.SetOpen(true)
		app.Settings.SetSection(statenav.SecStorage)
		host := newNarrowSettingsHost()
		if setup != nil {
			setup(app, host)
		}
		p := theme.Compute(dark, theme.AccentBlue, 0.5)
		p.Reduced = true
		tester := ui.NewTesterWith(func() {
			ui.Current().Root().Style(s.Background(p.Shell))
			BuildSettingsOverlay(app, host)
		}, float32(w), float32(h), ui.TesterOptions{Now: now})
		tester.SetDark(dark)
		tester.SetLocale("zh-Hans")
		tester.Frame()
		tester.Frame()
		if after != nil {
			after(tester)
			tester.Frame()
			tester.Advance(400 * time.Millisecond)
			tester.Frame()
		}
		if err := saveStoragePNG(filepath.Join(outDir, name+".png"), tester.Image()); err != nil {
			t.Fatalf("保存 %s.png 失败：%v", name, err)
		}
	}

	renderScene("01_dark_default", true, 1080, 760, nil, nil)
	renderScene("02_dark_calendar_open", true, 1080, 760, func(_ *state.App, host *Host) {
		st := host.Storage.State()
		st.StorageDateStart = dStart
		st.StorageDateEnd = dEnd
	}, func(tester *ui.Tester) {
		_ = tester.Click("打开日历：" + locales.In("zh-Hans").SettingsStorageDateStart())
	})
	renderScene("03_light_calendar_open", false, 1080, 760, func(_ *state.App, host *Host) {
		st := host.Storage.State()
		st.StorageDateStart = dStart
		st.StorageDateEnd = dEnd
	}, func(tester *ui.Tester) {
		_ = tester.Click("打开日历：" + locales.In("zh-Hans").SettingsStorageDateStart())
	})
	renderScene("04_dark_narrow_760", true, 760, 640, func(_ *state.App, host *Host) {
		st := host.Storage.State()
		st.StorageDateStart = dStart
		st.StorageDateEnd = dEnd
	}, nil)
	renderScene("05_dark_month_grid", true, 1080, 760, func(_ *state.App, host *Host) {
		st := host.Storage.State()
		st.StorageDateStart = dStart
		st.StorageDateEnd = dEnd
	}, func(tester *ui.Tester) {
		_ = tester.Click("打开日历：" + locales.In("zh-Hans").SettingsStorageDateStart())
		tester.Frame()
		tester.Advance(400 * time.Millisecond)
		tester.Frame()
		monthTitle := now.Format("2006年1月")
		_ = tester.Click(monthTitle)
	})
}

func saveStoragePNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	encErr := png.Encode(f, img)
	closeErr := f.Close()
	if encErr != nil {
		return encErr
	}
	return closeErr
}
