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
        self.assertIn("internal/app/state/diagnostics", cpl.RETIRED_FORBIDDEN_DIRS)
        self.assertIn("internal/app/state/common", cpl.RETIRED_FORBIDDEN_DIRS)
        self.assertIn("internal/app/state/shared", cpl.RETIRED_FORBIDDEN_DIRS)
        self.assertIn("internal/app/state/misc", cpl.RETIRED_FORBIDDEN_DIRS)
        self.assertIn("internal/app/shell/builtin", cpl.RETIRED_FORBIDDEN_DIRS)
        self.assertIn("internal/app/pluginviews", cpl.RETIRED_FORBIDDEN_DIRS)
        self.assertIn("internal/plugin/builtin", cpl.RETIRED_FORBIDDEN_DIRS)
        self.assertIn("internal/plugin/builtin/ops", cpl.RETIRED_FORBIDDEN_DIRS)
        self.assertIn("internal/app/state/interaction", cpl.FORBIDDEN_FLAT_GO_DIRS)
        self.assertEqual(cpl.MAX_PKG_PROD_FILES, 20)
        self.assertEqual(cpl.MAX_PLUGINAPI_PROD_FILES, 17)
        self.assertLessEqual(cpl.MAX_PLUGINAPI_PROD_FILES, cpl.MAX_PKG_PROD_FILES)
        self.assertFalse(
            hasattr(cpl, "EXACT_RELAXED_PKG_FILES"),
            "EXACT_RELAXED_PKG_FILES 特批表必须彻底物理删除，全仓统一执行 MAX_PKG_PROD_FILES = 20",
        )
        self.assertEqual(
            cpl.ALLOWED_STATE_ROOT_FILES,
            frozenset({
                "app.go",
                "agent_runtime.go",
                "agent_runtime_hubs.go",
                "agent_runtime_ui.go",
                "window_host.go",
                "notifications.go",
                "scopes.go",
                "window_overlays.go",
                "panes.go",
                "split_stage.go",
                "session.go",
                "session_collections.go",
                "session_drafts.go",
                "session_models.go",
                "workspace.go",
                "navigation.go",
                "settings_reactive.go",
                "nativeui_host.go",
            }),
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
            ("internal/app/state/diagnostics", "internal/app/state/diagnostics/legacy.go"),
            ("internal/app/state/common", "internal/app/state/common/bucket.go"),
            ("internal/app/state/shared", "internal/app/state/shared/bucket.go"),
            ("internal/app/state/misc", "internal/app/state/misc/bucket.go"),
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

    def test_uniform_20_pkg_files_cap_without_exceptions(self):
        """全仓统一执行 MAX_PKG_PROD_FILES = 20（零特批包），internal/app/state 及任意包超 20 均严格拦截。"""
        with tempfile.TemporaryDirectory(prefix="plume-layout-cap-ok-") as root:
            _build_minimal_valid_repo(root)
            for name in sorted(cpl.ALLOWED_STATE_ROOT_FILES):
                _write_file(root, f"internal/app/state/{name}", "package state\n")
            for idx in range(20):
                _write_file(root, f"internal/app/chat/demo/f{idx}.go", "package demo\n")
            errors, stats = cpl.check_layout(root)
            self.assertEqual(errors, [], f"期望 18 文件 state 根包与 20 文件普通包通过，但报错: {errors}")
            self.assertEqual(stats["max_pkg_files"], 20)

        cases = (
            ("internal/app/state", "state", 21),
            ("internal/app/sidebar/demo", "demo", 21),
            ("internal/app/state/sub", "sub", 21),
            ("internal/app/chat/demo", "demo", 21),
        )
        for rel_dir, pkg_name, count in cases:
            with self.subTest(rel_dir=rel_dir, count=count):
                with tempfile.TemporaryDirectory(prefix="plume-layout-cap-fail-") as root:
                    _build_minimal_valid_repo(root)
                    for idx in range(count):
                        _write_file(root, f"{rel_dir}/f{idx}.go", f"package {pkg_name}\n")
                    errors, _ = cpl.check_layout(root)
                    self.assertTrue(errors, f"期望 {rel_dir} 含 {count} 个生产文件时报错")
                    joined = "\n".join(errors)
                    self.assertIn(rel_dir, joined)
                    self.assertIn("硬上限 20", joined)

    def test_state_root_closed_file_allowlist(self):
        """ALLOWED_STATE_ROOT_FILES 放行全集/删减子集/测试文件/生成文件，严格阻断未登记新生产文件。"""
        with tempfile.TemporaryDirectory(prefix="plume-layout-state-subset-") as root:
            _build_minimal_valid_repo(root)
            # 删除已有文件自由通过（仅留子集）
            for name in ("app.go", "scopes.go", "session.go"):
                _write_file(root, f"internal/app/state/{name}", "package state\n")
            _write_file(root, "internal/app/state/custom_extra_test.go", "package state\n")
            _write_file(
                root,
                "internal/app/state/zz_generated.go",
                "// Code generated by testgen. DO NOT EDIT.\n\npackage state\n",
            )
            errors, _ = cpl.check_layout(root)
            self.assertEqual(errors, [], f"期望删减子集、测试文件与生成文件自由通过，但报错: {errors}")

        with tempfile.TemporaryDirectory(prefix="plume-layout-state-extra-") as root:
            _build_minimal_valid_repo(root)
            _write_file(root, "internal/app/state/app.go", "package state\n")
            _write_file(root, "internal/app/state/unregistered_state.go", "package state\n")
            errors, _ = cpl.check_layout(root)
            self.assertTrue(errors, "期望拦截 internal/app/state 下未登记的新生产 .go 文件")
            joined = "\n".join(errors)
            self.assertIn("ALLOWED_STATE_ROOT_FILES", joined)
            self.assertIn("unregistered_state.go", joined)
            self.assertIn("状态落位决策树", joined)

    def test_interaction_container_forbids_flat_go_files(self):
        """internal/app/state/interaction 仅作纯容器目录，允许子包 .go，禁止直接平铺任何 .go 文件。"""
        with tempfile.TemporaryDirectory(prefix="plume-layout-interaction-ok-") as root:
            _build_minimal_valid_repo(root)
            _write_file(root, "internal/app/state/interaction/overlay/cmdk.go", "package overlay\n")
            _write_file(root, "internal/app/state/interaction/diagnostics/jobs.go", "package diagnostics\n")
            errors, _ = cpl.check_layout(root)
            self.assertEqual(errors, [], f"期望 interaction 子包文件通过，但报错: {errors}")

        for flat_file in (
            "internal/app/state/interaction/flat.go",
            "internal/app/state/interaction/flat_test.go",
        ):
            with self.subTest(flat_file=flat_file):
                with tempfile.TemporaryDirectory(prefix="plume-layout-interaction-flat-") as root:
                    _build_minimal_valid_repo(root)
                    _write_file(root, flat_file, "package interaction\n")
                    errors, _ = cpl.check_layout(root)
                    self.assertTrue(errors, f"期望拦截 {flat_file} 平铺在纯容器目录")
                    joined = "\n".join(errors)
                    self.assertIn("internal/app/state/interaction/", joined)
                    self.assertIn("禁止平铺 .go 文件", joined)

    def test_pluginapi_frozen_17_files_cap(self):
        """pkg/pluginapi 公共契约包生产文件数冻结上限 ≤ 17（只降不升），超限硬阻断并提示 ≥ 2 插件复用门槛。"""
        with tempfile.TemporaryDirectory(prefix="plume-layout-pluginapi-ok-") as root:
            _build_minimal_valid_repo(root)
            for idx in range(17):
                _write_file(root, f"pkg/pluginapi/f{idx}.go", "package pluginapi\n")
            _write_file(root, "pkg/pluginapi/extra_test.go", "package pluginapi\n")
            _write_file(
                root,
                "pkg/pluginapi/zz_generated.go",
                "// Code generated by testgen. DO NOT EDIT.\n\npackage pluginapi\n",
            )
            errors, _ = cpl.check_layout(root)
            self.assertEqual(errors, [], f"期望 pkg/pluginapi 17 个生产文件（含测试与生成文件）通过，但报错: {errors}")

        with tempfile.TemporaryDirectory(prefix="plume-layout-pluginapi-fail-") as root:
            _build_minimal_valid_repo(root)
            for idx in range(18):
                _write_file(root, f"pkg/pluginapi/f{idx}.go", "package pluginapi\n")
            errors, _ = cpl.check_layout(root)
            self.assertTrue(errors, "期望拦截 pkg/pluginapi 超过 17 个生产文件")
            joined = "\n".join(errors)
            self.assertIn("pkg/pluginapi", joined)
            self.assertIn("冻结上限 17", joined)
            self.assertIn("≥ 2 个独立外部插件", joined)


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
