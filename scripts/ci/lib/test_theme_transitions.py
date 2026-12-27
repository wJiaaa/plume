#!/usr/bin/env python3
"""独立正反例夹具自测矩阵：验证 scripts/ci/check-theme-transitions.sh（Go AST 门禁 T1–T5）。"""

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
CHECK_SCRIPT = os.path.join(REPO_ROOT, "scripts", "ci", "check-theme-transitions.sh")


def _write_file(root: str, rel: str, content: str) -> None:
    full = os.path.join(root, *rel.split("/"))
    os.makedirs(os.path.dirname(full), exist_ok=True)
    with open(full, "w", encoding="utf-8") as f:
        f.write(content)


def _run_gate(files: dict[str, str]) -> tuple[int, list[str], str]:
    with tempfile.TemporaryDirectory(prefix="plume-theme-ast-") as root:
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


class TestThemeTransitionsASTGate(unittest.TestCase):
    def test_clean_fixture_allows_nil_pose_opacity_and_exempt_files(self):
        """放行 ui.Animate(nil)、纯 Pose/Opacity 字面量、theme.AnimateColorTo、ClickableBox PressScale 与 tokens/theme 内部。"""
        rc, fails, out = _run_gate(
            {
                "internal/app/chat/clean.go": """package chat

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"plume/internal/ui/tokens/theme"
)

func Clean(r ui.Reader[theme.Palette], p theme.Palette) s.Attr {
	_ = theme.AnimateColorTo(r, func() s.Color { return p.Ink }, ui.Animation{Duration: 120 * time.Millisecond})
	return s.Of(
		ui.Animate(nil),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 150 * time.Millisecond}, Pose: true}),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 150 * time.Millisecond}, Opacity: true, Pose: true}),
		s.Pressed(s.Opacity(0.8)),
	)
}
""",
                "internal/ui/engines/markdown/view_inline.go": """package markdown

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type inlineOpts struct{ LinkTransition *ui.Transition }
type inlineState struct{ o *inlineOpts }

func (st *inlineState) okLinkTransition() s.Attr {
	return ui.Animate(st.o.LinkTransition)
}
""",
                "internal/ui/atoms/primitive/clickable_box.go": """package primitive

import s "github.com/egoist/mygo/style"

func BoxPress() s.Attr {
	return s.Pressed(s.Scale(0.96))
}
""",
                "internal/ui/tokens/theme/internal_allowed.go": """package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func Internal(p Palette) {
	_ = p.Dark
	_ = ui.Animate(&ui.Transition{Colors: true})
	_ = ui.AnimateColorTo(func() s.Color { return p.Ink }, ui.Animation{})
	_ = ui.NewAnimatedColor(p.Ink, ui.Animation{})
}
""",
                "internal/ui/tokens/motion/spec.go": """package motion

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func Attr(tr ui.Transition) s.Attr {
	return ui.Animate(&tr)
}
""",
            }
        )
        self.assertEqual(rc, 0, f"合规夹具应返回 0，实际 rc={rc} out={out}")
        self.assertEqual(fails, [], f"期望 0 违规，实际: {fails}")

    def test_t1_blocks_all_zero_colors_shadow_and_variable_ui_animate(self):
        """T1 拦截全零 ui.Transition{}、Colors:true、Shadow:true、非常量变量传 ui.Animate 及旧 .Transition()。"""
        rc, fails, _ = _run_gate(
            {
                "internal/app/chat/bad_t1.go": """package chat

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func BadT1(tr *ui.Transition) {
	_ = ui.Animate(&ui.Transition{})
	_ = ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}})
	_ = ui.Animate(&ui.Transition{Colors: true, Pose: true})
	_ = ui.Animate(&ui.Transition{Shadow: true, Opacity: true})
	_ = ui.Animate(tr)
	_ = s.Transition(120 * time.Millisecond)
}
"""
            }
        )
        self.assertNotEqual(rc, 0)
        self.assertEqual(len(fails), 6, f"期望 T1 拦截全部 6 处违规，实际: {fails}")
        for line in fails:
            self.assertIn("T1", line)

    def test_t1_narrows_markdown_view_inline_exemption_to_link_transition(self):
        """view_inline.go 仅精准放行 st.o.LinkTransition，同文件其他变量/非法字面量与他文件同名表达式一律拦截。"""
        rc, fails, _ = _run_gate(
            {
                "internal/ui/engines/markdown/view_inline.go": """package markdown

import "github.com/egoist/mygo/ui"

type inlineOpts struct {
	LinkTransition  *ui.Transition
	OtherTransition *ui.Transition
}
type inlineState struct{ o *inlineOpts }

func (st *inlineState) badInline(tr *ui.Transition) {
	_ = ui.Animate(st.o.LinkTransition)
	_ = ui.Animate(st.o.OtherTransition)
	_ = ui.Animate(tr)
	_ = ui.Animate(&ui.Transition{Colors: true})
}
""",
                "internal/app/chat/bad_other_file_link_tr.go": """package chat

import "github.com/egoist/mygo/ui"

type opts struct{ LinkTransition *ui.Transition }
type holder struct{ o *opts }

func badOutside(st *holder) {
	_ = ui.Animate(st.o.LinkTransition)
}
""",
            }
        )
        self.assertNotEqual(rc, 0)
        self.assertEqual(len(fails), 4, f"期望仅放行 view_inline.go 的 st.o.LinkTransition 并拦截其余 4 处，实际: {fails}")
        for line in fails:
            self.assertIn("T1", line)

    def test_t2_t3_t4_t5_violations(self):
        """验证 T2 Cache、T3 ui.AnimateColorTo/ui.NewAnimatedColor/任意 AnimateColor（含已删 Palette 白名单）、T4 p.Dark 与 T5。"""
        rc, fails, _ = _run_gate(
            {
                "internal/app/settings/bad_rest.go": """package settings

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"plume/internal/ui/tokens/theme"
)

func BadRest(p theme.Palette, el interface{ Cache(); AnimateColor(int) }) {
	el.Cache()
	el.AnimateColor(1)
	_ = p.AnimateColor(s.RGB(1, 2, 3), s.RGB(4, 5, 6))
	_ = ui.AnimateColorTo(func() s.Color { return p.Ink }, ui.Animation{Duration: 120 * time.Millisecond})
	_ = ui.NewAnimatedColor(p.Ink, ui.Animation{Duration: 120 * time.Millisecond})
	if p.Dark {
		_ = s.Pressed(s.Scale(0.97))
	}
	_ = s.GroupPressed(s.Of(s.Scale(0.95)))
	LivePressMotion()
}
"""
            }
        )
        self.assertNotEqual(rc, 0)
        joined = "\n".join(fails)
        for tag in ("T2", "T3", "T4", "T5"):
            self.assertIn(tag, joined, f"期望命中 {tag}，实际: {fails}")
        self.assertEqual(len(fails), 9, f"期望共命中 9 处 T2–T5 违规，实际: {fails}")

    def test_parenthesized_calls_cannot_bypass_t1_t3_t5(self):
        """括号包裹被调函数表达式（如 (ui.Animate)(...)、(ui.NewAnimatedColor)(...)）不得绕过 T1/T3/T5。"""
        rc, fails, _ = _run_gate(
            {
                "internal/app/chat/bad_paren.go": """package chat

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"plume/internal/ui/tokens/theme"
)

func BadParen(p theme.Palette, tr *ui.Transition) {
	_ = (ui.Animate)(&ui.Transition{Colors: true})
	_ = ((ui.Animate))(tr)
	_ = (ui.NewAnimatedColor)(p.Ink, ui.Animation{Duration: 120 * time.Millisecond})
	_ = (ui.AnimateColorTo)(func() s.Color { return p.Ink }, ui.Animation{Duration: 120 * time.Millisecond})
	_ = (s.Transition)(120 * time.Millisecond)
	_ = (s.Pressed)((s.Scale)(0.95))
}
"""
            }
        )
        self.assertNotEqual(rc, 0)
        joined = "\n".join(fails)
        for tag in ("T1", "T3", "T5"):
            self.assertIn(tag, joined, f"期望括号包裹写法命中 {tag}，实际: {fails}")
        self.assertEqual(len(fails), 6, f"期望拦截全部 6 处括号绕过调用，实际: {fails}")


def main() -> int:
    suite = unittest.defaultTestLoader.loadTestsFromTestCase(TestThemeTransitionsASTGate)
    runner = unittest.TextTestRunner(verbosity=0)
    result = runner.run(suite)
    if not result.wasSuccessful():
        return 1
    print(f"OK  check-theme-transitions --self-test: {result.testsRun} 组 Go AST 主题过渡门禁正反例测试全部通过。")
    return 0


if __name__ == "__main__":
    sys.exit(main())
