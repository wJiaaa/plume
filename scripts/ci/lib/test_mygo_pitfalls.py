#!/usr/bin/env python3
"""独立正反例夹具自测矩阵：验证 scripts/ci/check-mygo-pitfalls.sh（Go AST 门禁 P1–P28）。"""

from __future__ import annotations

import os
import subprocess
import sys
import tempfile
import unittest


def _repo_root() -> str:
    if len(sys.argv) >= 2 and os.path.isdir(sys.argv[1]):
        return os.path.abspath(sys.argv[1])
    return os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "..", ".."))


REPO_ROOT = _repo_root()
CHECK_SCRIPT = os.path.join(REPO_ROOT, "scripts", "ci", "check-mygo-pitfalls.sh")


def _write_file(root: str, rel: str, content: str) -> None:
    full = os.path.join(root, *rel.split("/"))
    os.makedirs(os.path.dirname(full), exist_ok=True)
    with open(full, "w", encoding="utf-8") as f:
        f.write(content)


def _run_gate(files: dict[str, str]) -> tuple[int, list[str], str]:
    with tempfile.TemporaryDirectory(prefix="plume-pitfalls-ast-") as root:
        for rel, content in files.items():
            _write_file(root, rel, content)
        env = os.environ.copy()
        env["PLUME_CHECK_ROOT"] = root
        proc = subprocess.run(
            ["bash", CHECK_SCRIPT],
            cwd=REPO_ROOT,
            env=env,
            capture_output=True,
            text=True,
            check=False,
        )
        fails = [
            line[len("FAIL: ") :]
            for line in proc.stderr.splitlines()
            if line.startswith("FAIL: ")
        ]
        return proc.returncode, fails, proc.stdout + proc.stderr


class TestMygoPitfallsASTGate(unittest.TestCase):
    def test_clean_fixture_and_retired_oneoff_blacklists_allowed(self):
        """合规写法、已删僵尸规则 4/7 与已清退的泛用词黑名单/启发式命名均放行。"""
        rc, fails, out = _run_gate(
            {
                "internal/app/chat/clean.go": """package chat

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"plume/internal/infra/locales"
)

type gestureLike interface {
	Dragged() bool
	DragEnded() bool
}

// 验证已清退的一次性旧符号黑名单（如泛用词）不再误伤业务模块。
type DialogSpec struct {
	ClosePolicy  int
	EnterOffset  float32
	ExitOffset   float32
	CustomMotion bool
}

func RegisterModal(spec DialogSpec) { _ = spec }

func RenderClean(g gestureLike, winCtx *ui.Context, dx, dy float32) ui.Element {
	if g.Dragged() {
		_ = dx*dx + dy*dy
	}
	_ = g.DragEnded()
	_ = winCtx.Size().Get().Width
	_ = ui.Current().Size().Get().Height

	panel := ui.Box().Style(
		s.Top(-6),
		s.Left(s.Offset(-4)),
		s.Background(s.RGB(20, 30, 40)),
	)
	sz := panel.Size()
	_ = sz.Get().Width

	_ = ui.Animation{Duration: 0, Spring: ui.SpringOptions{}}
	_ = ui.Transition{Animation: ui.Animation{Duration: -1}, ExitDuration: -1}
	_ = mygo.TrayOptions{Title: "Plume"}
	_ = locales.CommonCopy
	_ = func() string { return locales.FilesConflictDetail("a.txt") }
	ui.Overlay(func() { ui.Box() })
	return panel
}
""",
                "internal/app/state/kit/diff_wrap.go": """package kit

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func DiffView(st *editor.DiffState) ui.Element {
	return editor.DiffView(st)
}
""",
                "internal/app/panel/files/clean_state.go": """package files

func okLocalHeuristicsRemoved() {
	syncingExpanded := true
	syncingSel := false
	_, _ = syncingExpanded, syncingSel
}
""",
                "internal/app/panel/git/clean_state.go": """package git

func okStatusRevAllowed() {
	statusRev := uint64(1)
	_ = statusRev
}
""",
                "internal/app/settings/appearance/clean_helper.go": """package appearance

import "plume/internal/infra/locales"

func BuildHelperTitle(m locales.Messages) string { return m.SettingsTitle() }
""",
                "internal/app/sidebar/extensions/market/market_signals.go": """package market

func SyncSignalOnRev(rev uint64) uint64 { return rev + 1 }
""",
            }
        )
        self.assertEqual(rc, 0, f"期望合规夹具返回 0，实际 rc={rc} out={out}")
        self.assertEqual(fails, [], f"期望 0 违规，实际: {fails}")

    def test_p2_and_p18_animation_zero_and_negative_duration(self):
        """P2 拦零值/无 Spring 0 时长/AnimOrInstant；P18 拦传给 Animated/Animate 或由 Animation 工厂返回的负时长。"""
        rc, fails, _ = _run_gate(
            {
                "internal/ui/atoms/bad_anim.go": """package atoms

import "github.com/egoist/mygo/ui"

func BadFactory() ui.Animation {
	return ui.Animation{Duration: -1}
}

func BadCalls(a *ui.Animated, st *ui.ScrollState) {
	_ = ui.AnimateTo(func() float32 { return 1 }, ui.Animation{})
	_ = ui.NewAnimated(0, ui.Animation{})
	_ = ui.NewAnimated(0, ui.Animation{Duration: -1})
	a.Animate(1, ui.Animation{})
	a.Animate(1, ui.Animation{Duration: -2})
	st.ScrollTo(0, 10, ui.Animation{})
	_ = ui.Animation{Duration: 0}
	_ = animOrInstant(true)
}
"""
            }
        )
        self.assertNotEqual(rc, 0)
        joined = "\n".join(fails)
        self.assertEqual(len(fails), 9, f"期望 6 处 P2 + 3 处 P18 共 9 处违规，实际: {fails}")
        self.assertIn("Smooth", joined)
        self.assertIn("P18", joined)
        self.assertNotIn("animated.go:144", joined)

    def test_p1_p3_p5_p6_p8_p9_p10_p12_p13_p14_p15_p16_p17_core_rules(self):
        """验证核心 MyGo 运行时/布局契约规则（含 P14 精确豁免嵌套 Post 回调）。"""
        rc, fails, _ = _run_gate(
            {
                "internal/app/desktop/bad_rules.go": """package desktop

import (
	"net/http"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"plume/internal/ui/tokens/theme"
)

type fakeApp struct {
	openSig *ui.Signal[bool]
	w       interface{ Invalidate() }
}

func BadRules(a *fakeApp, c *ui.Context, m *mygo.Menu, p struct{ Reduced bool }, palRes *ui.Signal[int], term interface{ UseTheme(int) }) {
	term.UseTheme(1)
	tr := mygo.NewTray(mygo.TrayOptions{Menu: m})
	tr.OnClick(func() {})

	backdrop := ui.Box()
	_ = backdrop
	ui.Column().OnPressOutside(func() {})

	_ = s.Color{R: 255, G: 0, B: 0, A: 255}
	_ = s.Color{}
	_ = s.Top(s.Px(-6))
	_ = s.InsetStart(s.Px(-4))
	_ = s.Bottom(s.Offset(-6))
	c.SetTheme(nil)
	_ = theme.DynamicPalette
	ui.DynamicOn(palRes.Get, func(int) {})
	ui.Box().OnShortcut(0, ui.KeyEscape, func() {})

	hdr := http.Header{}
	ui.Effect(func() {
		a.openSig.Set(true)
		hdr.Set("X-Plume", "ok")
		c.Post(func() {
			a.openSig.Set(false)
		})
	})

	ProjRects := map[string]int{}
	ui.Box().Draw(func() {
		ProjRects["x"] = 1
	})
	a.w.Invalidate()
	_ = p.Reduced
}
""",
                "internal/ui/atoms/feedback/toast_card.go": """package feedback

import "github.com/egoist/mygo/ui"

func badToast(el ui.Element) {
	el.Tooltip("nested")
}
""",
            }
        )
        self.assertNotEqual(rc, 0)
        joined = "\n".join(fails)
        for tag in ("P1", "P3", "P5", "P6", "P8", "P9", "P10", "P12", "P13", "P14", "P15", "P16", "P17"):
            self.assertIn(tag, joined, f"期望命中 {tag}，实际: {fails}")
        p14_hits = [f for f in fails if "P14" in f]
        self.assertEqual(len(p14_hits), 1, f"P14 应放行 c.Post 内异步写与 http.Header.Set，实际: {p14_hits}")

    def test_p11_context_type_resolution_positive_and_negative(self):
        """P11 跨文件精确识别 *ui.Context，放行任意变量名/结构体字段/辅助函数返回，拦截非 *ui.Context。"""
        rc_ok, fails_ok, out_ok = _run_gate(
            {
                "internal/app/desktop/stage/entry.go": """package stage

import myui "github.com/egoist/mygo/ui"

func tryCurrentUI() (win *myui.Context) {
	return myui.Current()
}

type host struct {
	u *myui.Context
}
""",
                "internal/app/desktop/stage/view.go": """package stage

import myui "github.com/egoist/mygo/ui"

func Render(winCtx *myui.Context, h *host) float32 {
	if w := tryCurrentUI(); w != nil {
		_ = w.Size().Get().Width
	}
	if w := tryCurrentUI(); w != nil && w.Size().Get().Width > 0 {
		_ = h.u.Size().Get().Height
	}
	u := myui.Current()
	_ = u.Size().Get().Width
	return winCtx.Size().Get().Height
}
""",
            }
        )
        self.assertEqual(rc_ok, 0, f"P11 正例应通过，实际: {out_ok}")
        self.assertEqual(fails_ok, [])

        rc_bad, fails_bad, _ = _run_gate(
            {
                "internal/app/chat/bad_size.go": """package chat

import "github.com/egoist/mygo/ui"

type badHolder struct {
	ctx ui.Element
}

func (b *badHolder) Bad(c ui.Element, outer *ui.Context) {
	_ = c.Size().Get().Width
	_ = b.ctx.Size().Get().Height
	ctx := ui.Box()
	_ = ctx.Size().Get().Width
	_ = ui.Box().Size().Get().Width
	if outer != nil {
		outer := ui.Column()
		_ = outer.Size().Get().Height
	}
}
"""
            }
        )
        self.assertNotEqual(rc_bad, 0)
        self.assertEqual(len(fails_bad), 5, f"P11 应拦截全部 5 处非 *ui.Context，实际: {fails_bad}")

    def test_p14_reactive_signal_effect_writes_positive_and_negative(self):
        """P14 剥离泛型 IndexExpr 精准识别 *ui.Signal/Store/Set/Animated 同步写，放行 http.Header.Set 与 c.Post 嵌套回调。"""
        rc_ok, fails_ok, out_ok = _run_gate(
            {
                "internal/app/desktop/good_effect.go": """package desktop

import (
	"net/http"

	"github.com/egoist/mygo/ui"
)

type boxState struct {
	sig *ui.Signal[int]
	st  *ui.Store[map[string]int]
}

func GoodEffect(c *ui.Context, b *boxState) {
	hdr := http.Header{}
	localSig := ui.NewSignal[int](0)
	ui.Effect(func() {
		hdr.Set("Content-Type", "application/json")
		c.Post(func() {
			b.sig.Set(1)
			b.st.Notify()
			localSig.Update(func(v int) int { return v + 1 })
		})
	})
}
""",
            }
        )
        self.assertEqual(rc_ok, 0, f"P14 合法正例（http.Header.Set + c.Post 异步写）应通过，实际: {out_ok}")
        self.assertEqual(fails_ok, [])

        rc_bad, fails_bad, _ = _run_gate(
            {
                "internal/app/desktop/bad_effect.go": """package desktop

import "github.com/egoist/mygo/ui"

type boxState struct {
	sig *ui.Signal[int]
	st  *ui.Store[map[string]int]
	set *ui.Set[string]
}

func BadEffect(b *boxState, anim *ui.Animated) {
	localSig := ui.NewSignal[int](0)
	ui.Effect(func() {
		b.sig.Set(1)
		b.st.Update(func(m map[string]int) map[string]int { return m })
		b.st.Notify()
		b.set.Set("a")
		localSig.Set(2)
		anim.Set(1.0)
		func() {
			b.sig.Set(3)
		}()
		(func(s *ui.Signal[int]) {
			s.Set(4)
		})(localSig)
	})
}
""",
            }
        )
        self.assertNotEqual(rc_bad, 0)
        p14_hits = [f for f in fails_bad if "P14" in f]
        self.assertEqual(len(p14_hits), 8, f"P14 应精确命中全部 8 处同步信号写（含 IIFE 与括号包裹 IIFE），实际: {p14_hits}")

    def test_p19_p20_p21_runtime_structural_rules(self):
        """验证 P19 空 Overlay、P20 跨包 editor.DiffView 与 P21 无参多语冗余闭包。"""
        rc, fails, _ = _run_gate(
            {
                "internal/app/chat/bad_runtime.go": """package chat

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"plume/internal/infra/locales"
)

func BadRuntime(ds *editor.DiffState) {
	ui.Overlay(func() {})
	_ = editor.DiffView(ds)
	_ = func() string { return locales.CommonCopy() }
}
""",
            }
        )
        self.assertNotEqual(rc, 0)
        joined = "\n".join(fails)
        self.assertEqual(len(fails), 3, f"期望 P19/P20/P21 共 3 处违规，实际: {fails}")
        self.assertIn("P19", joined)
        self.assertIn("P20", joined)
        self.assertIn("P21", joined)
        self.assertIn("locales.CommonCopy", joined)

    def test_p22_p23_p24_tokens_map_dimming_fps_and_single_writers(self):
        """验证 P22 tokens 全局上下文锁表、P23 DisableAutoDimming/AnimationFrameRate<=0 与 P24 SetThemes/SetMotion 单写口。"""
        rc_ok, fails_ok, out_ok = _run_gate(
            {
                "internal/ui/tokens/theme/context.go": """package theme

import "github.com/egoist/mygo/ui"

func bindOk(c *ui.Context, lt, dt *ui.Theme) {
	c.SetThemes(lt, dt)
	localCtxMap := map[*ui.Context]bool{c: true}
	var localThemeMap map[*ui.Theme]int
	_, _ = localCtxMap, localThemeMap
}
""",
                "internal/app/state/settings_reactive.go": """package state

import "github.com/egoist/mygo/ui"

func bindMotionOk(c *ui.Context) {
	c.SetMotion(ui.MotionSystem)
}
""",
                "internal/app/chat/filelink/ok_waiters.go": """package filelink

import "github.com/egoist/mygo/ui"

type okStore struct {
	waiters map[*ui.Context]struct{}
}

func okFrameRate(p *ui.Painter) {
	p.AnimationFrameRate(30)
	_ = ui.Theme{DisableAutoDimming: false}
}
""",
            }
        )
        self.assertEqual(rc_ok, 0, f"P22–P24 合法正例应通过，实际: {out_ok}")
        self.assertEqual(fails_ok, [])

        rc_bad, fails_bad, _ = _run_gate(
            {
                "internal/ui/tokens/motion/bad_registry.go": """package motion

import "github.com/egoist/mygo/ui"

var badCtxMap = map[*ui.Context]int{}
var badThemeMap = map[*ui.Theme]int{}
""",
                "internal/app/chat/bad_p23.go": """package chat

import "github.com/egoist/mygo/ui"

func BadP23(p *ui.Painter, th *ui.Theme) {
	_ = ui.Theme{DisableAutoDimming: true}
	th.DisableAutoDimming = true
	p.AnimationFrameRate(0)
	p.AnimationFrameRate(-15)
}
""",
                "internal/app/shell/bad_writers.go": """package shell

import "github.com/egoist/mygo/ui"

func BadWriters(c *ui.Context, lt, dt *ui.Theme) {
	c.SetThemes(lt, dt)
	c.SetMotion(ui.MotionReduced)
}
""",
            }
        )
        self.assertNotEqual(rc_bad, 0)
        p22_hits = [f for f in fails_bad if "P22" in f]
        p23_hits = [f for f in fails_bad if "P23" in f]
        p24_hits = [f for f in fails_bad if "P24" in f]
        self.assertEqual(len(p22_hits), 2, f"P22 应命中 map[*ui.Context] 与 map[*ui.Theme] 共 2 处，实际: {p22_hits}")
        self.assertEqual(len(p23_hits), 4, f"P23 应命中 2 处 DisableAutoDimming=true + 2 处 AnimationFrameRate<=0 共 4 处，实际: {p23_hits}")
        self.assertEqual(len(p24_hits), 2, f"P24 应命中跨文件 SetThemes 与 SetMotion 共 2 处，实际: {p24_hits}")

    def test_p25_core_arch_anti_backflow_rules(self):
        """验证 P25 仅封杀 3 条核心架构防回流禁忌（UISignals/UIDomain、activePopoverHost、liquidglass 导入）。"""
        rc_bad, fails_bad, _ = _run_gate(
            {
                "internal/app/desktop/bad_bus.go": """package desktop

type badRef struct {
	s UISignals
	d UIDomain
}

func badHost() {
	_ = activePopoverHost
}
""",
                "internal/app/desktop/onboarding/bad_glass.go": """package onboarding

import (
	_ "plume/internal/ui/engines/backdrop/liquidglass"
	_ "plume/internal/app/desktop/onboarding/liquidglass"
)
""",
            }
        )
        self.assertNotEqual(rc_bad, 0)
        p25_hits = [f for f in fails_bad if "P25" in f]
        self.assertEqual(len(p25_hits), 5, f"P25 应精确命中全部 5 处核心架构回流违规，实际: {p25_hits}")

    def test_p26_platform_win11_and_webview_rules(self):
        """验证 P26 跨平台/Win11/WebView 长期红线正反例。"""
        rc_ok, fails_ok, out_ok = _run_gate(
            {
                "internal/app/desktop/bridge/vibrancy.go": """package bridge

import "github.com/egoist/mygo"

func material(goos string) mygo.Vibrancy {
	switch goos {
	case "darwin":
		return mygo.VibrancyHUD
	case "windows":
		return mygo.VibrancyTabbed
	default:
		return mygo.VibrancyNone
	}
}
""",
                "internal/app/shell/screenhost/pin_window.go": """package screenhost

import "github.com/egoist/mygo"

func pinOpts() mygo.WindowOptions {
	return mygo.WindowOptions{Frameless: true}
}
""",
                "internal/app/desktop/bridge/web/panelctrl/viewport_stack.go": """package panelctrl

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func buildStack(inactive func() bool) {
	ui.Column().Style(s.Opacity(0.004)).IgnoreInput(inactive).AccessHidden(inactive)
}
""",
            }
        )
        self.assertEqual(rc_ok, 0, f"P26 合法跨平台材质/副窗/无障碍配对正例应通过，实际: {out_ok}")
        self.assertEqual(fails_ok, [])

        rc_bad, fails_bad, _ = _run_gate(
            {
                "internal/app/shell/run.go": """package shell

import "github.com/egoist/mygo"

func badMainWin(w *mygo.Window) {
	opts := mygo.WindowOptions{Frameless: true}
	opts.Frameless = true
	w.SetVibrancyTint(0)
}
""",
                "internal/app/desktop/bridge/vibrancy.go": """package bridge

import "github.com/egoist/mygo"

func badWinMaterial(goos string) mygo.Vibrancy {
	switch goos {
	case "windows":
		return mygo.VibrancyHUD
	default:
		return mygo.VibrancyNone
	}
}
""",
                "internal/app/desktop/bridge/vibrancy_windows.go": """package bridge

import "github.com/egoist/mygo"

func badWinFile() mygo.Vibrancy { return mygo.VibrancyHUD }
""",
                "internal/app/settings/appearance/settings_appearance_theme.go": """package appearance

import "runtime"

func badGate() bool { return runtime.GOOS == "darwin" }
""",
                "internal/app/desktop/bridge/web/panelctrl/viewport_stack.go": """package panelctrl

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func badStack(inactive func() bool) {
	// 其他无关元素的 AccessHidden 不得为后台微透明度槽位兜底。
	ui.Box().AccessHidden(true)
	ui.Column().Style(s.Opacity(0.004)).IgnoreInput(inactive).Children(func() {
		ui.Box().AccessHidden(true)
	})
	ui.Column().Style(s.Opacity(0.004)).AccessHidden(false)
	ui.Column().Style(s.Opacity(0.004)).AccessHidden((false))
}
""",
            }
        )
        self.assertNotEqual(rc_bad, 0)
        p26_hits = [f for f in fails_bad if "P26" in f]
        self.assertEqual(len(p26_hits), 9, f"P26 应精确命中全部 9 处 Win11/WebView 违规（含非同链 AccessHidden 与字面量 false），实际: {p26_hits}")

    def test_p27_chat_reparent_and_settings_locale_dynamic_on(self):
        """验证 P27：chat/** 禁 ReparentTo；settings/** 禁 Locale 驱动 ui.DynamicOn（精确豁免关于页两处只读发布说明）。"""
        rc_ok, fails_ok, out_ok = _run_gate(
            {
                "internal/app/settings/dialog/settings.go": """package dialog

import "github.com/egoist/mygo/ui"

func buildRightPane(watchSec func() int) {
	ui.DynamicOn(watchSec, func(sec int) {})
}
""",
                "internal/app/settings/storage/about_release_notes.go": """package storage

import "github.com/egoist/mygo/ui"

func buildCurrentNotes() {
	c := ui.Current()
	ui.DynamicOn(c.Locale, func(loc string) {})
}
""",
                "internal/app/settings/storage/settings_about_update.go": """package storage

import "github.com/egoist/mygo/ui"

func buildPendingNotes() {
	c := ui.Current()
	ui.DynamicOn(func() string { return c.Locale() }, func(loc string) {})
}
""",
                "internal/app/desktop/ok_reparent.go": """package desktop

func okOutsideChat(el interface{ ReparentTo(any) }) {
	el.ReparentTo(nil)
}
""",
            }
        )
        self.assertEqual(rc_ok, 0, f"P27 合法正例与两处只读发布说明豁免应通过，实际: {out_ok}")
        self.assertEqual(fails_ok, [])

        rc_bad, fails_bad, _ = _run_gate(
            {
                "internal/app/chat/transcript/bad_chat.go": """package transcript

func badChat(el interface{ ReparentTo(any) }) {
	el.ReparentTo(nil)
}
""",
                "internal/app/settings/dialog/settings.go": """package dialog

import "github.com/egoist/mygo/ui"

func badDialogLocale() {
	c := ui.Current()
	ui.DynamicOn(func() string { return c.Locale() }, func(loc string) {})
}
""",
                "internal/app/settings/appearance/bad_locale.go": """package appearance

import "github.com/egoist/mygo/ui"

func badAppearanceLocale() {
	c := ui.Current()
	ui.DynamicOn(c.Locale, func(loc string) {})
}
""",
                "internal/app/settings/models/bad_locale.go": """package models

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/infra/locales"
)

func badModelsLocale() {
	ui.DynamicOn(locales.ActiveLocale, func(loc string) {})
}
""",
                "internal/app/settings/storage/other_storage.go": """package storage

import "github.com/egoist/mygo/ui"

func badOtherStorageLocale(WatchLocale func() string) {
	ui.DynamicOn(WatchLocale, func(loc string) {})
}
""",
            }
        )
        self.assertNotEqual(rc_bad, 0)
        p27_hits = [f for f in fails_bad if "P27" in f]
        self.assertEqual(len(p27_hits), 5, f"P27 应精确命中 chat ReparentTo + 4 处 settings Locale DynamicOn 共 5 处，实际: {p27_hits}")

    def test_p28_element_nil_event_handlers_positive_and_negative(self):
        """验证 P28：全仓 internal/{ui,app}/** 拦截 ui.Element 链上的 7 个 On*(nil)，不误伤非元素类型与合法非 nil 回调。"""
        rc_ok, fails_ok, out_ok = _run_gate(
            {
                "internal/app/chat/ok_handlers.go": """package chat

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type customService struct{}

func (*customService) OnFocus(func(bool))                  {}
func (*customService) OnHover(func(bool))                  {}
func (*customService) OnPress(func(bool))                  {}
func (*customService) OnPointerMove(func(float32, float32)) {}
func (*customService) OnClick(func()) *customService       { return nil }
func (*customService) Style(any) *customService            { return nil }
func (*customService) OnKey(func(ui.KeyEvent) bool)        {}
func (*customService) OnPointer(func(ui.PointerEvent))     {}

type pointerGate struct{}

func (*pointerGate) OnPointerMove(ui.Element, float32, float32) bool { return false }

func OkHandlers(
	el ui.Element,
	win *mygo.Window,
	tr *mygo.Tray,
	notif *mygo.Notification,
	menu *ui.Menu,
	svc *customService,
	gate *pointerGate,
	onFocus func(bool),
) {
	// 合法非 nil 回调全部放行。
	el.OnFocus(onFocus)
	el.OnHover(func(bool) {})
	el.OnPress(func(bool) {})
	el.OnPointerMove(func(float32, float32) {})
	el.OnClick(func() {})
	el.OnKey(func(ui.KeyEvent) bool { return false })
	el.OnPointer(func(ui.PointerEvent) {})
	ui.Box().Style(s.Padding(4)).OnClick(func() {})

	// 非 ui.Element 的 MyGo 类型与自定义业务类型同名方法放行。
	win.OnFocus(nil)
	tr.OnClick(nil)
	notif.OnClick(nil)
	menu.Item("Copy").ID("copy").OnClick(nil)
	svc.OnFocus(nil)
	svc.OnHover(nil)
	svc.OnPress(nil)
	svc.OnPointerMove(nil)
	svc.OnClick(nil).Style(nil)
	svc.OnKey(nil)
	svc.OnPointer(nil)
	_ = gate.OnPointerMove(el, 0, 0)

	// 内层作用域非元素同名遮蔽不误报。
	if svc != nil {
		el := svc
		el.OnClick(nil)
	}
}
""",
                "internal/core/demo/ok_outside_ui.go": """package demo

type dummy interface{ OnClick(func()) }

func OutsideScope(d dummy) {
	d.OnClick(nil)
}
""",
            }
        )
        self.assertEqual(rc_ok, 0, f"P28 正例（非 nil 回调、非 ui.Element 类型与非 UI 包）应通过，实际: {out_ok}")
        self.assertEqual(fails_ok, [])

        rc_bad, fails_bad, _ = _run_gate(
            {
                "internal/ui/atoms/demo/bad_nil_handlers.go": """package demo

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"plume/internal/ui/atoms/primitive"
)

type cardHolder struct {
	root ui.Element
}

type embeddedElem struct {
	ui.Element
}

func makeCard() ui.Element {
	return ui.Box()
}

func BadUIHandlers(
	el ui.Element,
	ta *ui.TextAreaElement,
	inp *ui.TextInputElement,
	h *cardHolder,
	emb *embeddedElem,
	extCard func() any,
) {
	el.OnFocus(nil)
	el.OnHover(nil)
	el.OnPress(nil)
	el.OnPointerMove(nil)
	el.OnClick(nil)
	el.OnKey(nil)
	el.OnPointer(nil)
	ui.Box().Style(s.Padding(4)).OnHover(nil)
	ta.FocusBind(nil, "a").OnFocus(nil)
	inp.OnKey((nil))
	(el.OnPointer)(nil)
	h.root.OnPointerMove(nil)
	makeCard().OnClick(nil)
	emb.OnFocus(nil)
	primitive.ClickableBox(primitive.ClickableBoxSpec{}).OnPress(nil)
	ui.Row().OnHover(nil).OnClick(nil)
	extCard().(interface {
		OnClick(func()) interface{ Style(...s.Attr) }
	}).OnClick(nil).Style(s.Padding(2))
}
""",
            }
        )
        self.assertNotEqual(rc_bad, 0)
        p28_hits = [f for f in fails_bad if "P28" in f]
        self.assertEqual(len(p28_hits), 18, f"P28 应精确命中全部 18 处 ui.Element On*(nil) 违规，实际: {p28_hits}")


def main() -> int:
    suite = unittest.defaultTestLoader.loadTestsFromTestCase(TestMygoPitfallsASTGate)
    runner = unittest.TextTestRunner(verbosity=0)
    result = runner.run(suite)
    if not result.wasSuccessful():
        return 1
    print(f"OK  check-mygo-pitfalls --self-test: {result.testsRun} 组 Go AST 门禁正反例测试全部通过。")
    return 0


if __name__ == "__main__":
    sys.exit(main())
