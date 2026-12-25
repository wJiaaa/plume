#!/usr/bin/env python3
"""mygo_locale.py 补丁缓存发布与并发安全单元测试。"""

from __future__ import annotations

import errno
import os
from pathlib import Path
import shutil
import sys
import tempfile
import threading
import unittest
from unittest import mock
import zipfile

SCRIPT_DIR = Path(__file__).resolve().parent
if str(SCRIPT_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPT_DIR))

import mygo_locale  # noqa: E402


def _make_module_and_patch(tmp_path: Path) -> tuple[dict, list[Path]]:
    version = "v1.0.0-test"
    mod_path = mygo_locale.MYGO_MODULE
    zip_path = tmp_path / "mygo.zip"
    with zipfile.ZipFile(zip_path, "w") as zf:
        zf.writestr(f"{mod_path}@{version}/hello.txt", "before\n")

    patch_path = tmp_path / "demo.patch"
    patch_path.write_text(
        "diff --git a/hello.txt b/hello.txt\n"
        "--- a/hello.txt\n"
        "+++ b/hello.txt\n"
        "@@ -1 +1 @@\n"
        "-before\n"
        "+after\n",
        encoding="utf-8",
    )
    module = {
        "Path": mod_path,
        "Version": version,
        "Sum": "h1:test-sum",
        "Zip": str(zip_path),
    }
    return module, [patch_path]


class _FakeMsvcrt:
    LK_NBLCK = 2
    LK_UNLCK = 0

    def __init__(self) -> None:
        self._guard = threading.Lock()
        self._held_by: int | None = None
        self.acquire_calls = 0
        self.release_calls = 0
        self.contention_count = 0

    def locking(self, fd: int, mode: int, nbytes: int) -> None:
        if nbytes != 1:
            raise AssertionError(f"unexpected lock size: {nbytes}")
        with self._guard:
            if mode == self.LK_NBLCK:
                self.acquire_calls += 1
                if self._held_by is not None and self._held_by != fd:
                    self.contention_count += 1
                    raise PermissionError(errno.EACCES, "lock held")
                self._held_by = fd
            elif mode == self.LK_UNLCK:
                self.release_calls += 1
                if self._held_by == fd:
                    self._held_by = None
            else:
                raise AssertionError(f"unexpected lock mode: {mode}")


class MyGoLocaleCachePublishTest(unittest.TestCase):
    def test_concurrent_cold_publish_without_fcntl_never_deletes_live_cache(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            cache_root = tmp_path / "cache"
            cache_root.mkdir()
            module, patches = _make_module_and_patch(tmp_path)

            key = mygo_locale._compute_cache_key(module["Version"], module["Sum"], patches)
            target_dir = cache_root / key
            real_rmtree = shutil.rmtree
            deleted_targets: list[Path] = []

            def spy_rmtree(path, *args, **kwargs):
                if Path(path).resolve() == target_dir.resolve():
                    deleted_targets.append(Path(path))
                return real_rmtree(path, *args, **kwargs)

            barrier = threading.Barrier(4)
            real_run = mygo_locale.subprocess.run

            def synced_run(*args, **kwargs):
                res = real_run(*args, **kwargs)
                # 让 4 个并发构建方全部完成打补丁后再同时竞争发布，最大化暴露无锁覆盖竞态。
                barrier.wait(timeout=5)
                return res

            results: list[Path] = []
            errors: list[BaseException] = []
            lock = threading.Lock()

            def worker() -> None:
                try:
                    src = mygo_locale._ensure_patched_source(module, patches)
                    with lock:
                        results.append(src)
                except BaseException as exc:
                    with lock:
                        errors.append(exc)

            with (
                mock.patch.object(mygo_locale, "_resolve_patch_cache_root", return_value=cache_root),
                mock.patch.object(mygo_locale, "fcntl", None),
                mock.patch.object(mygo_locale, "msvcrt", None, create=True),
                mock.patch.object(mygo_locale.shutil, "rmtree", side_effect=spy_rmtree),
                mock.patch.object(mygo_locale.subprocess, "run", side_effect=synced_run),
            ):
                threads = [threading.Thread(target=worker) for _ in range(4)]
                for t in threads:
                    t.start()
                for t in threads:
                    t.join(timeout=10)

            self.assertEqual(errors, [])
            self.assertEqual(len(results), 4)
            self.assertEqual(deleted_targets, [], "已发布活跃缓存目录严禁被并发构建删除")

            expected_source = target_dir / f"{module['Path']}@{module['Version']}"
            for src in results:
                self.assertEqual(src, expected_source)
            self.assertEqual((expected_source / "hello.txt").read_text(encoding="utf-8"), "after\n")
            self.assertEqual((target_dir / ".ready").read_text(encoding="utf-8").strip(), key)

            leftovers = [p.name for p in cache_root.iterdir() if p.name.startswith((".stage-", ".broken-"))]
            self.assertEqual(leftovers, [], f"并发竞争结束后不应残留临时目录: {leftovers}")

    def test_late_lockless_publisher_preserves_published_target_inode(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            cache_root = tmp_path / "cache"
            cache_root.mkdir()
            module, patches = _make_module_and_patch(tmp_path)

            key = mygo_locale._compute_cache_key(module["Version"], module["Sum"], patches)
            target_dir = cache_root / key

            # 先由进程 A 冷启动完成发布并记录活跃目录与文件 inode。
            with (
                mock.patch.object(mygo_locale, "_resolve_patch_cache_root", return_value=cache_root),
                mock.patch.object(mygo_locale, "fcntl", None),
                mock.patch.object(mygo_locale, "msvcrt", None, create=True),
            ):
                source_a = mygo_locale._ensure_patched_source(module, patches)

            live_file = source_a / "hello.txt"
            target_ino_before = target_dir.stat().st_ino
            file_ino_before = live_file.stat().st_ino

            # 模拟进程 B 在缓存发布前已通过初检，进入打补丁阶段并滞后尝试发布。
            entered_extract = False
            real_is_file = Path.is_file

            def stale_initial_check(self_path: Path) -> bool:
                nonlocal entered_extract
                if not entered_extract and self_path == target_dir / ".ready":
                    # 仅对前两次入口检查返回 False，模拟冷启动时与进程 A 并发跨过检查。
                    return False
                return real_is_file(self_path)

            real_run = mygo_locale.subprocess.run

            def mark_after_patch(*args, **kwargs):
                nonlocal entered_extract
                res = real_run(*args, **kwargs)
                entered_extract = True
                return res

            with (
                mock.patch.object(mygo_locale, "_resolve_patch_cache_root", return_value=cache_root),
                mock.patch.object(mygo_locale, "fcntl", None),
                mock.patch.object(mygo_locale, "msvcrt", None, create=True),
                mock.patch.object(Path, "is_file", stale_initial_check),
                mock.patch.object(mygo_locale.subprocess, "run", side_effect=mark_after_patch),
            ):
                source_b = mygo_locale._ensure_patched_source(module, patches)

            self.assertEqual(source_b, source_a)
            self.assertEqual(target_dir.stat().st_ino, target_ino_before, "滞后发布方不得替换已有活跃目标目录")
            self.assertEqual(live_file.stat().st_ino, file_ino_before, "活跃缓存内源码文件 inode 必须保持不变")
            leftovers = [p.name for p in cache_root.iterdir() if p.name.startswith(".stage-")]
            self.assertEqual(leftovers, [])

    def test_windows_msvcrt_lock_serializes_and_reuses_published_cache(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            cache_root = tmp_path / "cache"
            cache_root.mkdir()
            module, patches = _make_module_and_patch(tmp_path)
            fake_msvcrt = _FakeMsvcrt()

            patch_entered = threading.Event()
            release_first = threading.Event()
            apply_calls = 0
            apply_guard = threading.Lock()
            real_run = mygo_locale.subprocess.run

            def gated_run(*args, **kwargs):
                nonlocal apply_calls
                with apply_guard:
                    apply_calls += 1
                patch_entered.set()
                release_first.wait(timeout=5)
                return real_run(*args, **kwargs)

            results: list[Path] = []
            errors: list[BaseException] = []

            def run_worker() -> None:
                try:
                    results.append(mygo_locale._ensure_patched_source(module, patches))
                except BaseException as exc:
                    errors.append(exc)

            with (
                mock.patch.object(mygo_locale, "_resolve_patch_cache_root", return_value=cache_root),
                mock.patch.object(mygo_locale, "fcntl", None),
                mock.patch.object(mygo_locale, "msvcrt", fake_msvcrt, create=True),
                mock.patch.object(mygo_locale.subprocess, "run", side_effect=gated_run),
            ):
                t1 = threading.Thread(target=run_worker)
                t1.start()
                self.assertTrue(patch_entered.wait(timeout=5))

                t2 = threading.Thread(target=run_worker)
                t2.start()
                # 等待第二个构建方撞到 Windows 文件锁并进入等待轮询。
                deadline = threading.Event()
                for _ in range(100):
                    if fake_msvcrt.contention_count > 0:
                        break
                    deadline.wait(0.01)
                self.assertGreater(fake_msvcrt.contention_count, 0, "Windows 路径应通过 msvcrt.locking 串行化并发构建")

                release_first.set()
                t1.join(timeout=10)
                t2.join(timeout=10)

            self.assertEqual(errors, [])
            self.assertEqual(len(results), 2)
            self.assertEqual(apply_calls, 1, "获锁者发布完成后，等待方应直接复用缓存不再重复打补丁")
            self.assertEqual(fake_msvcrt.release_calls, 1)

    def test_locked_publish_recovers_corrupt_target_without_ready_marker(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            cache_root = tmp_path / "cache"
            cache_root.mkdir()
            module, patches = _make_module_and_patch(tmp_path)

            key = mygo_locale._compute_cache_key(module["Version"], module["Sum"], patches)
            corrupt_dir = cache_root / key
            corrupt_dir.mkdir()
            (corrupt_dir / "partial.tmp").write_text("corrupt", encoding="utf-8")

            with mock.patch.object(mygo_locale, "_resolve_patch_cache_root", return_value=cache_root):
                source = mygo_locale._ensure_patched_source(module, patches)

            self.assertEqual((source / "hello.txt").read_text(encoding="utf-8"), "after\n")
            self.assertEqual((corrupt_dir / ".ready").read_text(encoding="utf-8").strip(), key)
            self.assertFalse((corrupt_dir / "partial.tmp").exists())
            leftovers = [p.name for p in cache_root.iterdir() if p.name.startswith((".stage-", ".broken-"))]
            self.assertEqual(leftovers, [])

    def test_lockless_publish_never_deletes_corrupt_target_dir(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            cache_root = tmp_path / "cache"
            cache_root.mkdir()
            module, patches = _make_module_and_patch(tmp_path)

            key = mygo_locale._compute_cache_key(module["Version"], module["Sum"], patches)
            corrupt_dir = cache_root / key
            corrupt_dir.mkdir()
            sentinel = corrupt_dir / "keep.txt"
            sentinel.write_text("must-not-delete", encoding="utf-8")

            with (
                mock.patch.object(mygo_locale, "_resolve_patch_cache_root", return_value=cache_root),
                mock.patch.object(mygo_locale, "fcntl", None),
                mock.patch.object(mygo_locale, "msvcrt", None, create=True),
            ):
                with self.assertRaises(OSError):
                    mygo_locale._ensure_patched_source(module, patches)

            self.assertTrue(sentinel.is_file(), "无锁路径下严禁删除已有目标目录")
            self.assertEqual(sentinel.read_text(encoding="utf-8"), "must-not-delete")
            leftovers = [p.name for p in cache_root.iterdir() if p.name.startswith((".stage-", ".broken-"))]
            self.assertEqual(leftovers, [])


if __name__ == "__main__":
    unittest.main()
