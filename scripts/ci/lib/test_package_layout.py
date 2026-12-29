#!/usr/bin/env python3
"""scripts/ci/lib/check_package_layout.py 目录布局与精确应用域白名单门禁单元测试。"""

from __future__ import annotations

import io
import os
import shutil
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import check_package_layout as cpl


def _write_file(root: str, rel: str, content: str) -> None:
    full = os.path.join(root, *rel.split("/"))
    os.makedirs(os.path.dirname(full), exist_ok=True)
    with open(full, "w", encoding="utf-8") as f:
        f.write(content)


def _build_minimal_valid_repo(root: str) -> None:
    """构造满足 ADR-0005 全量红线的最小合法合成仓库（含 5 大域与 internal/app 精确 7 域）。"""
    _write_file(root, "main.go", "package main\n\nfunc main() {}\n")
    _write_file(root, "automation_e2e.go", "//go:build e2e\n\npackage main\n")
    _write_file(root, "resources/icon.png", "PNG")

    for dom in sorted(cpl.ALLOWED_INTERNAL_DOMAINS):
        os.makedirs(os.path.join(root, "internal", dom), exist_ok=True)

    for app_dom in sorted(cpl.ALLOWED_APP_DOMAINS):
        if app_dom == "shell":
            _write_file(root, "internal/app/shell/app.go", "package shell\n")
        else:
            os.makedirs(os.path.join(root, "internal", "app", app_dom), exist_ok=True)


class TestPackageLayoutGate(unittest.TestCase):
    def test_app_domain_whitelist_constants(self):
        expected = {
            "chat",
            "desktop",
            "panel",
            "settings",
            "shell",
            "sidebar",
            "state",
        }
        self.assertEqual(cpl.ALLOWED_APP_DOMAINS, expected)
        self.assertNotIn("internal/app", cpl.EXACT_RELAXED_FANOUT_DIRS)
        self.assertNotIn("internal/plugin/builtin/collab", cpl.EXACT_RELAXED_FANOUT_DIRS)
        self.assertNotIn("internal/plugin/builtin/ops", cpl.EXACT_RELAXED_FANOUT_DIRS)
        self.assertNotIn("internal/plugin/builtin", cpl.EXACT_RELAXED_FANOUT_DIRS)
        self.assertIn("internal/app/state/extensions/views", cpl.RETIRED_FORBIDDEN_DIRS)
        self.assertIn("internal/app/shell/builtin", cpl.RETIRED_FORBIDDEN_DIRS)
        self.assertIn("internal/app/pluginviews", cpl.RETIRED_FORBIDDEN_DIRS)
        self.assertIn("internal/plugin/builtin", cpl.RETIRED_FORBIDDEN_DIRS)
        self.assertIn("internal/plugin/builtin/ops", cpl.RETIRED_FORBIDDEN_DIRS)
        self.assertEqual(cpl.MAX_PKG_PROD_FILES, 20)
        self.assertEqual(
            cpl.EXACT_RELAXED_PKG_FILES,
            {
                "internal/app/state": 30,
            },
        )

    def test_valid_seven_app_domains_pass(self):
        with tempfile.TemporaryDirectory(prefix="plume-layout-ok-") as root:
            _build_minimal_valid_repo(root)
            errors, stats = cpl.check_layout(root)
            self.assertEqual(errors, [], f"期望最小合法 7 应用域仓库通过，但报错: {errors}")
            self.assertEqual(stats["pkg_count"], 1)

    def test_rejects_unknown_eighth_app_domain(self):
        with tempfile.TemporaryDirectory(prefix="plume-layout-extra-") as root:
            _build_minimal_valid_repo(root)
            os.makedirs(os.path.join(root, "internal", "app", "foo"), exist_ok=True)
            errors, _ = cpl.check_layout(root)
            self.assertTrue(errors, "期望拒绝第 8 个未登记目录 internal/app/foo")
            joined = "\n".join(errors)
            self.assertIn("foo", joined)
            self.assertIn("internal/app/", joined)

    def test_rejects_missing_app_domain(self):
        with tempfile.TemporaryDirectory(prefix="plume-layout-missing-") as root:
            _build_minimal_valid_repo(root)
            shutil.rmtree(os.path.join(root, "internal", "app", "sidebar"))
            errors, _ = cpl.check_layout(root)
            self.assertTrue(errors, "期望拒绝缺失必需应用域 internal/app/sidebar")
            self.assertIn("sidebar", "\n".join(errors))

    def test_rejects_retired_dirs_and_files(self):
        for rel_dir, sample_go in (
            ("internal/app/state/extensions/views", "internal/app/state/extensions/views/ops/ssh/legacy.go"),
            ("internal/app/pluginviews", "internal/app/pluginviews/ops/image/view.go"),
            ("internal/plugin/builtin", "internal/plugin/builtin/documents/legacy.go"),
            ("internal/plugin/builtin/ops", "internal/plugin/builtin/ops/image/server.go"),
        ):
            with self.subTest(retired_empty=rel_dir):
                with tempfile.TemporaryDirectory(prefix="plume-layout-retired-empty-") as root:
                    _build_minimal_valid_repo(root)
                    os.makedirs(os.path.join(root, *rel_dir.split("/")), exist_ok=True)
                    errors, _ = cpl.check_layout(root)
                    self.assertTrue(errors, f"期望拒绝已退役空目录 {rel_dir}")
                    self.assertIn(rel_dir, "\n".join(errors))
            with self.subTest(retired_go=sample_go):
                with tempfile.TemporaryDirectory(prefix="plume-layout-retired-go-") as root:
                    _build_minimal_valid_repo(root)
                    _write_file(root, sample_go, "package legacy\n")
                    errors, _ = cpl.check_layout(root)
                    self.assertTrue(errors, f"期望拒绝已退役目录及 Go 文件回添 {sample_go}")
                    joined = "\n".join(errors)
                    self.assertIn(rel_dir, joined)
                    self.assertIn(os.path.basename(sample_go), joined)

    def test_enforces_fanout_limit_on_non_relaxed_subdirs(self):
        with tempfile.TemporaryDirectory(prefix="plume-layout-fanout-") as root:
            _build_minimal_valid_repo(root)
            for idx in range(8):
                os.makedirs(os.path.join(root, "internal", "app", "chat", f"g{idx}"), exist_ok=True)
            errors, _ = cpl.check_layout(root)
            self.assertTrue(errors, "期望拒绝非放宽目录 internal/app/chat/ 扇出超 7")
            self.assertIn("扇出宽度", "\n".join(errors))

    def test_rejects_retired_phase2_deleted_files(self):
        samples = (
            ("internal/ui/engines/pluginsurface/toolline.go", "package pluginsurface\n"),
            ("internal/plugin/runtime/capext/device_web_ops.go", "package capext\n"),
            ("internal/plugin/runtime/capext/worktree_collab_subsessions.go", "package capext\n"),
            ("internal/app/desktop/bridge/web/browser_chrome_sync.go", "package web\n"),
        )
        for rel_path, content in samples:
            with self.subTest(retired_file=rel_path):
                with tempfile.TemporaryDirectory(prefix="plume-layout-retired-file-") as root:
                    _build_minimal_valid_repo(root)
                    _write_file(root, rel_path, content)
                    errors, _ = cpl.check_layout(root)
                    self.assertTrue(errors, f"期望拒绝已退役旧文件回添: {rel_path}")
                    self.assertIn(rel_path, "\n".join(errors))

    def test_exact_relaxed_pkg_files_and_default_20_cap(self):
        """特批 1 包（internal/app/state）放宽至 30 且不递归，越界与其余任意包超 20 仍严格拦截。"""
        with tempfile.TemporaryDirectory(prefix="plume-layout-relaxed-ok-") as root:
            _build_minimal_valid_repo(root)
            for idx in range(30):
                _write_file(root, f"internal/app/state/f{idx}.go", "package state\n")
            for idx in range(20):
                _write_file(root, f"internal/app/chat/demo/f{idx}.go", "package demo\n")
            errors, stats = cpl.check_layout(root)
            self.assertEqual(errors, [], f"期望特批 1 包 30 文件与普通包 20 文件通过，但报错: {errors}")
            self.assertEqual(stats["max_default_pkg_files"], 20)
            self.assertEqual(stats["max_pkg_files"], 30)

        cases = (
            ("internal/app/state", "state", 31, "30"),
            ("internal/app/sidebar/demo", "demo", 21, "20"),
            ("internal/app/state/sub", "sub", 21, "20"),
            ("internal/app/chat/demo", "demo", 21, "20"),
        )
        for rel_dir, pkg_name, count, limit_str in cases:
            with self.subTest(rel_dir=rel_dir, count=count):
                with tempfile.TemporaryDirectory(prefix="plume-layout-cap-fail-") as root:
                    _build_minimal_valid_repo(root)
                    for idx in range(count):
                        _write_file(root, f"{rel_dir}/f{idx}.go", f"package {pkg_name}\n")
                    errors, _ = cpl.check_layout(root)
                    self.assertTrue(errors, f"期望 {rel_dir} 含 {count} 个生产文件时报错")
                    joined = "\n".join(errors)
                    self.assertIn(rel_dir, joined)
                    self.assertIn(f"硬上限 {limit_str}", joined)


def run_cli() -> int:
    suite = unittest.defaultTestLoader.loadTestsFromModule(sys.modules[__name__])
    result = unittest.TextTestRunner(verbosity=0, stream=io.StringIO()).run(suite)
    if not result.wasSuccessful():
        for test, tb in result.failures + result.errors:
            print(f"FAIL: {test}\n{tb}", file=sys.stderr)
        return 1
    print(f"OK  check-package-layout 单元测试通过（{result.testsRun} 个测试项）")
    return 0


if __name__ == "__main__":
    sys.exit(run_cli())
