#!/usr/bin/env python3
"""独立正反例夹具自测矩阵：验证 scripts/ci/check-mygo-pitfalls.sh（Go AST 门禁 P1–P22）。"""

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
    def test_clean_fixture_and_deleted_zombie_rules_4_and_7(self):
        """合规写法与已删僵尸规则 4/7、合法 Transition 负时长短路、带参多语闭包与 kit 内 DiffView 全放行。"""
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
                "internal/ui/tokens/motion/value_readers.go": """package motion

import "github.com/egoist/mygo/ui"

func BoolValueReader[V ui.BoolValue](v V) func() bool {
	switch x := any(v).(type) {
	case *ui.Signal[bool]:
		return x.Get
	default:
		return nil
	}
}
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

    def test_p5_p6_p8_p9_p13_p14_p15_p16_p17_core_rules(self):
        """验证核心 MyGo 契约规则（含 P14 精确豁免嵌套 Post 回调）。"""
        rc, fails, _ = _run_gate(
            {
                "internal/app/desktop/bad_rules.go": """package desktop

import (
	"net/http"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type fakeApp struct {
	openSig *ui.Signal[bool]
	w       interface{ Invalidate() }
}

func BadRules(a *fakeApp, c *ui.Context, m *mygo.Menu, p struct{ Reduced bool }) {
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
"""
            }
        )
        self.assertNotEqual(rc, 0)
        joined = "\n".join(fails)
        for tag in ("P5", "P6", "P8", "P9", "P10", "P13", "P14", "P15", "P16", "P17"):
            self.assertIn(tag, joined, f"期望命中 {tag}，实际: {fails}")
        # P14 应仅命中同步体信号写 1 次，c.Post 嵌套闭包与 http.Header.Set 均不误报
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
        self.assertNotIn("重复分配测量信号", "\n".join(fails_bad))

    def test_p19_p20_p21_p22_wave1_ratchet_rules(self):
        """验证 Wave 1 新增防回流规则：P19 空 Overlay、P20 跨包 editor.DiffView、P21 无参多语闭包、P22 旧符号与手写 BoolValue switch。"""
        rc, fails, _ = _run_gate(
            {
                "internal/app/chat/bad_wave1.go": """package chat

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"plume/internal/infra/locales"
)

func BadWave1(ds *editor.DiffState, v any) {
	ui.Overlay(func() {})
	_ = editor.DiffView(ds)
	_ = func() string { return locales.CommonCopy() }
	_ = SetSignalIfChanged
	switch x := v.(type) {
	case *ui.Signal[bool]:
		_ = x
	}
}
""",
                "internal/ui/molecules/agentplan/bad_draft.go": """package agentplan

type BadOpts struct {
	DraftMode bool
}
""",
                "internal/app/shell/pluginui/bad_adapter.go": """package pluginui

type ExternalUIAdapter struct{}

func (a *ExternalUIAdapter) BuildSettingsBody() {}
""",
            }
        )
        self.assertNotEqual(rc, 0)
        joined = "\n".join(fails)
        self.assertIn("P19", joined, f"期望命中 P19 空 Overlay，实际: {fails}")
        self.assertIn("P20", joined, f"期望命中 P20 直调 editor.DiffView，实际: {fails}")
        self.assertIn("P21", joined, f"期望命中 P21 零参多语冗余闭包，实际: {fails}")
        self.assertIn("locales.CommonCopy", joined)
        p22_hits = [f for f in fails if "P22" in f]
        self.assertEqual(len(p22_hits), 4, f"P22 应命中旧符号 + 手写 switch + DraftMode + ExternalUIAdapter.BuildSettingsBody 共 4 处，实际: {p22_hits}")

    def test_p23_p24_wave2a_ratchet_rules(self):
        """验证 Wave 2A 新增防回流规则：P23 tokens 全局上下文表与旧主题符号、P24 DisableAutoDimming:true 与 AnimationFrameRate<=0。"""
        rc, fails, _ = _run_gate(
            {
                "internal/ui/tokens/motion/bad_registry.go": """package motion

import "github.com/egoist/mygo/ui"

var badCtxMap = map[*ui.Context]int{}
""",
                "internal/app/chat/bad_wave2a.go": """package chat

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/ui/tokens/theme"
)

func BadWave2A(p *ui.Painter, th *ui.Theme) {
	_ = ui.Theme{DisableAutoDimming: true}
	th.DisableAutoDimming = true
	p.AnimationFrameRate(0)
	p.AnimationFrameRate(-15)
	theme.With(theme.Palette{}, func() {})
	_ = ApplyFocusRing
}
""",
            }
        )
        self.assertNotEqual(rc, 0)
        p23_hits = [f for f in fails if "P23" in f]
        p24_hits = [f for f in fails if "P24" in f]
        self.assertEqual(len(p23_hits), 3, f"P23 应命中 tokens map[*ui.Context] + theme.With + ApplyFocusRing 共 3 处，实际: {p23_hits}")
        self.assertEqual(len(p24_hits), 4, f"P24 应命中 2 处 DisableAutoDimming=true + 2 处 AnimationFrameRate<=0 共 4 处，实际: {p24_hits}")

    def test_p25_single_writer_and_core_window_bind_guard(self):
        """验证 P25 单写口锁定（SetThemes 仅限 theme/context.go，SetMotion 仅限 state/settings_reactive.go）及核心分散 Bind 拦截。"""
        rc_ok, fails_ok, out_ok = _run_gate(
            {
                "internal/ui/tokens/theme/context.go": """package theme

import "github.com/egoist/mygo/ui"

func bindOk(c *ui.Context, lt, dt *ui.Theme) {
	c.SetThemes(lt, dt)
}
""",
                "internal/app/state/settings_reactive.go": """package state

import "github.com/egoist/mygo/ui"

func bindMotionOk(c *ui.Context) {
	c.SetMotion(ui.MotionSystem)
}
""",
            }
        )
        self.assertEqual(rc_ok, 0, f"P25 唯一写口白名单应通过，实际: {out_ok}")
        self.assertEqual(fails_ok, [])

        rc_bad, fails_bad, _ = _run_gate(
            {
                "internal/ui/tokens/motion/bad_bind.go": """package motion

import "github.com/egoist/mygo/ui"

func Bind(c *ui.Context, lt, dt *ui.Theme) {
	c.SetThemes(lt, dt)
}
""",
                "internal/app/shell/bad_motion_writer.go": """package shell

import "github.com/egoist/mygo/ui"

func badWriter(c *ui.Context) {
	c.SetMotion(ui.MotionReduced)
	_ = AttachWindowTheme
	_ = BindPointerCursor
}
""",
            }
        )
        self.assertNotEqual(rc_bad, 0)
        p23_hits = [f for f in fails_bad if "P23" in f]
        p25_hits = [f for f in fails_bad if "P25" in f]
        self.assertEqual(len(p23_hits), 3, f"P23 应命中 motion.Bind、AttachWindowTheme 与 BindPointerCursor 共 3 处，实际: {p23_hits}")
        self.assertEqual(len(p25_hits), 2, f"P25 应命中跨文件 SetThemes 与 SetMotion 共 2 处，实际: {p25_hits}")

    def test_p26_wave2b_ratchet_rules(self):
        """验证 Wave 2B 防回流规则 P26：放行新入口，精确拦截已删旧符号、liquidglass 导入、overlay OnHover(nil) 与旧结构体字段。"""
        rc_ok, fails_ok, out_ok = _run_gate(
            {
                "internal/ui/engines/nativeui/ok_copy.go": """package nativeui

func RenderMarkdownForCopyAtLine(md string) string { return md }
""",
                "internal/ui/engines/pluginsurface/ok_draft.go": """package pluginsurface

func setFieldErrorKey(k string) { _ = k }
""",
                "internal/ui/engines/annotate/ok_canvas.go": """package annotate

func BuildCanvasWithOptions() {}
""",
                "internal/ui/molecules/form/ok_color.go": """package form

type ColorFieldSpec struct {
	OnChange func(string)
}
""",
                "internal/ui/molecules/overlay/ok_menu.go": """package overlay

import "github.com/egoist/mygo/ui"

func bindOk(el ui.Element) {
	el.OnHover(func(bool) {})
}
""",
            }
        )
        self.assertEqual(rc_ok, 0, f"P26 合法新入口应放行，实际: {out_ok}")
        self.assertEqual(fails_ok, [])

        rc_bad, fails_bad, _ = _run_gate(
            {
                "internal/ui/molecules/overlay/bad_overlay.go": """package overlay

import "github.com/egoist/mygo/ui"

func badOverlay(el ui.Element) {
	motionWrap := ui.Box()
	_ = motionWrap
	_ = activePopoverHost
	el.OnHover(nil)
}
""",
                "internal/ui/molecules/form/bad_slider.go": """package form

type SliderSpec struct {
	OnChange func(float64)
}
""",
                "internal/ui/molecules/table/bad_header.go": """package table

type PageHeaderSpec struct {
	NoBorder bool
}
""",
                "internal/app/desktop/onboarding/bad_glass.go": """package onboarding

import _ "plume/internal/ui/engines/backdrop/liquidglass"
""",
                "internal/ui/engines/annotate/bad_canvas.go": """package annotate

func BuildCanvas() {}
""",
                "internal/ui/engines/pluginsurface/bad_surface.go": """package pluginsurface

func badSurface() {
	_ = keyedNodesEqual
	_ = setFieldError
	_ = textSignal
}
""",
                "internal/ui/engines/nativeui/bad_nativeui.go": """package nativeui

func badNativeUI() {
	_ = inactiveDefaults
	_ = RenderMarkdownForCopy
}
""",
            }
        )
        self.assertNotEqual(rc_bad, 0)
        p26_hits = [f for f in fails_bad if "P26" in f]
        self.assertEqual(len(p26_hits), 13, f"P26 应精确命中全部 13 处 Wave 2B 回流违规，实际: {p26_hits}")

    def test_p27_wave3_ratchet_rules(self):
        """验证 Wave 3 防回流规则 P27：放行 macOS VibrancyHUD/副窗 Frameless/带 AccessHidden 的 0.004 槽位，拦截 T15/T16 违规。"""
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
                "internal/app/shell/pluginops/web/viewport_stack.go": """package web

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
        self.assertEqual(rc_ok, 0, f"P27 合法跨平台材质/副窗/无障碍配对正例应通过，实际: {out_ok}")
        self.assertEqual(fails_ok, [])

        rc_bad, fails_bad, _ = _run_gate(
            {
                "internal/app/shell/pluginui/bad_wv.go": """package pluginui

import "github.com/egoist/mygo/ui"

func renderHTMLSurfaceBranch() {
	ui.Box().Key("ext-wv-occ-demo")
	_ = SetModalOccluded
}
""",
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
                "internal/app/settings/appearance/settings_appearance_theme.go": """package appearance

import "runtime"

func badGate() bool { return runtime.GOOS == "darwin" }
""",
                "internal/app/shell/pluginops/web/viewport_stack.go": """package web

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func badStack(inactive func() bool) {
	ui.Column().Style(s.Opacity(0.004)).IgnoreInput(inactive)
}
""",
            }
        )
        self.assertNotEqual(rc_bad, 0)
        p27_hits = [f for f in fails_bad if "P27" in f]
        self.assertEqual(len(p27_hits), 9, f"P27 应精确命中全部 9 处 Wave 3 违规，实际: {p27_hits}")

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
	})
}
""",
            }
        )
        self.assertNotEqual(rc_bad, 0)
        p14_hits = [f for f in fails_bad if "P14" in f]
        self.assertEqual(len(p14_hits), 6, f"P14 应精确命中全部 6 处同步信号写，实际: {p14_hits}")

    def test_p28_wave4_exact_banned_symbols_and_no_sync_wildcard_false_positive(self):
        """P28 精确封杀 Wave 4 旧符号回流，同时放行 market_signals.go 的 SyncSignalOnRev。"""
        rc_ok, fails_ok, out_ok = _run_gate(
            {
                "internal/app/sidebar/extensions/market/market_signals.go": """package market

func SyncSignalOnRev(rev uint64) uint64 { return rev + 1 }
""",
            }
        )
        self.assertEqual(rc_ok, 0, f"P28 严禁通配误伤 SyncSignalOnRev，实际: {out_ok}")
        self.assertEqual(fails_ok, [])

        rc_bad, fails_bad, _ = _run_gate(
            {
                "internal/app/desktop/bad_wave4.go": """package desktop

type badRef struct {
	s  UISignals
	d  UIDomain
	ov OverlayReactiveSignals
}

func badCalls() {
	_ = DomainOverlays
	_ = BindOverlaysDomainBridge
	_ = SyncCmdKSignals
	_ = SyncAnyPanePopoverSignal
	_ = SyncSettingsSignals
}
""",
            }
        )
        self.assertNotEqual(rc_bad, 0)
        p28_hits = [f for f in fails_bad if "P28" in f]
        self.assertEqual(len(p28_hits), 8, f"P28 应精确命中全部 8 处 Wave 4 旧符号回流，实际: {p28_hits}")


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
