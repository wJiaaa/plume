#!/usr/bin/env python3
"""mygo_locale.py 补丁缓存发布与并发安全单元测试。"""

from __future__ import annotations

import errno
import json
import os
from pathlib import Path
import shutil
import subprocess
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
            real_probe = mygo_locale._probe_cache_once

            def stale_initial_probe(t_dir: Path, s_dir: Path, k: str):
                if not entered_extract and t_dir == target_dir:
                    # 仅在进入打补丁前返回 invalid，模拟冷启动时与进程 A 并发跨过检查。
                    return mygo_locale._CACHE_INVALID, None
                return real_probe(t_dir, s_dir, k)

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
                mock.patch.object(mygo_locale, "_probe_cache_once", side_effect=stale_initial_probe),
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

    def test_permission_error_on_ready_preserves_live_target_and_propagates(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            cache_root = tmp_path / "cache"
            cache_root.mkdir()
            module, patches = _make_module_and_patch(tmp_path)

            with mock.patch.object(mygo_locale, "_resolve_patch_cache_root", return_value=cache_root):
                source_live = mygo_locale._ensure_patched_source(module, patches)

            key = mygo_locale._compute_cache_key(module["Version"], module["Sum"], patches)
            target_dir = cache_root / key
            ready_marker = target_dir / ".ready"
            live_file = source_live / "hello.txt"
            target_ino = target_dir.stat().st_ino
            file_ino = live_file.stat().st_ino

            real_read_bytes = Path.read_bytes
            real_rename = os.rename
            real_rmtree = shutil.rmtree
            touched_target: list[str] = []

            def denied_ready_read(self_path: Path) -> bytes:
                if self_path == ready_marker:
                    raise PermissionError(errno.EACCES, "sharing violation on .ready")
                return real_read_bytes(self_path)

            def spy_rename(src, dst, *args, **kwargs):
                if Path(src).resolve() == target_dir.resolve() or Path(dst).resolve() == target_dir.resolve():
                    touched_target.append(f"rename:{src}->{dst}")
                return real_rename(src, dst, *args, **kwargs)

            def spy_rmtree(path, *args, **kwargs):
                if Path(path).resolve() == target_dir.resolve():
                    touched_target.append(f"rmtree:{path}")
                return real_rmtree(path, *args, **kwargs)

            with (
                mock.patch.object(mygo_locale, "_resolve_patch_cache_root", return_value=cache_root),
                mock.patch.object(Path, "read_bytes", denied_ready_read),
                mock.patch.object(mygo_locale.os, "rename", side_effect=spy_rename),
                mock.patch.object(mygo_locale.shutil, "rmtree", side_effect=spy_rmtree),
            ):
                with self.assertRaises(PermissionError):
                    mygo_locale._ensure_patched_source(module, patches)

                # 直接调用持锁发布路径同样绝不可移离或删除活跃 target_dir。
                stage_dir = cache_root / f".stage-{key}-direct"
                stage_dir.mkdir()
                (stage_dir / ".ready").write_text(key + "\n", encoding="utf-8")
                with self.assertRaises(PermissionError):
                    mygo_locale._publish_stage_dir(stage_dir, target_dir, source_live, key, locked=True)

            self.assertEqual(touched_target, [], f".ready 遇 PermissionError 时绝不可重命名或删除活跃目录: {touched_target}")
            self.assertEqual(target_dir.stat().st_ino, target_ino)
            self.assertEqual(live_file.stat().st_ino, file_ino)
            self.assertEqual(live_file.read_text(encoding="utf-8"), "after\n")
            leftovers = [p.name for p in cache_root.iterdir() if p.name.startswith((".stage-", ".broken-"))]
            self.assertEqual(leftovers, [])

    def test_invalid_utf8_ready_marker_recovers_cleanly_under_lock(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            cache_root = tmp_path / "cache"
            cache_root.mkdir()
            module, patches = _make_module_and_patch(tmp_path)

            key = mygo_locale._compute_cache_key(module["Version"], module["Sum"], patches)
            corrupt_dir = cache_root / key
            corrupt_source = corrupt_dir / f"{module['Path']}@{module['Version']}"
            corrupt_source.mkdir(parents=True)
            (corrupt_source / "stale.txt").write_text("bad", encoding="utf-8")
            (corrupt_dir / ".ready").write_bytes(b"\xff\xfe\x00corrupt-utf8")

            with mock.patch.object(mygo_locale, "_resolve_patch_cache_root", return_value=cache_root):
                source = mygo_locale._ensure_patched_source(module, patches)

            self.assertEqual((source / "hello.txt").read_text(encoding="utf-8"), "after\n")
            self.assertFalse((source / "stale.txt").exists())
            self.assertEqual((corrupt_dir / ".ready").read_text(encoding="utf-8").strip(), key)
            leftovers = [p.name for p in cache_root.iterdir() if p.name.startswith((".stage-", ".broken-"))]
            self.assertEqual(leftovers, [])

    def test_second_rename_failure_cleans_safely_without_touching_unrelated_live_dir(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            cache_root = tmp_path / "cache"
            cache_root.mkdir()
            module, patches = _make_module_and_patch(tmp_path)

            key = mygo_locale._compute_cache_key(module["Version"], module["Sum"], patches)
            target_dir = cache_root / key
            target_dir.mkdir()
            (target_dir / "partial.tmp").write_text("corrupt", encoding="utf-8")

            unrelated_dir = cache_root / "v1.0.0-other-live"
            unrelated_dir.mkdir()
            unrelated_sentinel = unrelated_dir / "alive.txt"
            unrelated_sentinel.write_text("keep-alive", encoding="utf-8")
            unrelated_ino = unrelated_dir.stat().st_ino

            real_rename = os.rename
            rename_calls: list[tuple[Path, Path]] = []

            def fail_second_publish(src, dst, *args, **kwargs):
                src_p, dst_p = Path(src), Path(dst)
                rename_calls.append((src_p, dst_p))
                # 第 1 次 stage->target 命中真实 ENOTEMPTY/EEXIST；第 2 次 target->broken 正常隔离；
                # 第 3 次（第二次发布 stage->target）模拟并发出现新目录或权限失败，验证只清理 stage/broken 且不碰无关目录。
                if dst_p == target_dir and src_p.name.startswith(".stage-") and len(rename_calls) >= 3:
                    raise PermissionError(errno.EACCES, "simulated second rename failure")
                return real_rename(src, dst, *args, **kwargs)

            with (
                mock.patch.object(mygo_locale, "_resolve_patch_cache_root", return_value=cache_root),
                mock.patch.object(mygo_locale.os, "rename", side_effect=fail_second_publish),
            ):
                with self.assertRaises(PermissionError):
                    mygo_locale._ensure_patched_source(module, patches)

            self.assertGreaterEqual(len(rename_calls), 3)
            self.assertEqual(unrelated_dir.stat().st_ino, unrelated_ino)
            self.assertEqual(unrelated_sentinel.read_text(encoding="utf-8"), "keep-alive")
            leftovers = [p.name for p in cache_root.iterdir() if p.name.startswith((".stage-", ".broken-"))]
            self.assertEqual(leftovers, [], f"第二次重命名失败后不应残留临时目录: {leftovers}")

    def test_patch_toctou_single_read_keeps_cache_key_and_applied_content_consistent(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            cache_root = tmp_path / "cache"
            cache_root.mkdir()
            module, patches = _make_module_and_patch(tmp_path)
            patch_path = patches[0]

            expected_first_bytes = mygo_locale._read_patch_lf(patch_path)
            expected_key = mygo_locale._compute_cache_key_from_snapshots(
                module["Version"],
                module["Sum"],
                ((patch_path.name, expected_first_bytes),),
            )

            mutated_patch = (
                "diff --git a/hello.txt b/hello.txt\n"
                "--- a/hello.txt\n"
                "+++ b/hello.txt\n"
                "@@ -1 +1 @@\n"
                "-before\n"
                "+mutated-after\n"
            )
            real_read_patch_lf = mygo_locale._read_patch_lf
            read_count = 0

            def mutate_after_first_read(p: Path) -> bytes:
                nonlocal read_count
                data = real_read_patch_lf(p)
                if p == patch_path:
                    read_count += 1
                    if read_count == 1:
                        # 首次读取后立即篡改磁盘上的 patch，验证不会二次读盘导致缓存键与实际应用补丁漂移。
                        p.write_text(mutated_patch, encoding="utf-8")
                return data

            with (
                mock.patch.object(mygo_locale, "_resolve_patch_cache_root", return_value=cache_root),
                mock.patch.object(mygo_locale, "_read_patch_lf", side_effect=mutate_after_first_read),
            ):
                source = mygo_locale._ensure_patched_source(module, patches)

            expected_target = cache_root / expected_key
            self.assertEqual(read_count, 1, "每个补丁文件在 _ensure_patched_source 中只能读取一次")
            self.assertEqual(source, expected_target / f"{module['Path']}@{module['Version']}")
            self.assertEqual((source / "hello.txt").read_text(encoding="utf-8"), "after\n")
            self.assertEqual((expected_target / ".ready").read_text(encoding="utf-8").strip(), expected_key)

    def test_shader_masked_glyph_patch_rewrites_add_masked_effect_to_kind_2(self) -> None:
        # 校验补丁已挂入生产构建清单，并在真实锁定 MyGo 源码上将 addMaskedEffect 的 kind=6 改写为 kind=2。
        self.assertIn("mygo-shader-masked-glyph.patch", mygo_locale.PATCH_FILENAMES)
        repo_root = SCRIPT_DIR.parent.parent
        env = dict(os.environ, GOWORK="off")
        raw_mod = subprocess.check_output(
            ["go", "mod", "download", "-json", mygo_locale.MYGO_MODULE],
            cwd=str(repo_root),
            env=env,
        )
        module = json.loads(raw_mod)
        self.assertEqual(module["Version"], mygo_locale.EXPECTED_VERSION)

        def extract_add_masked_effect(go_src: str) -> str:
            marker = "func (b *Builder) addMaskedEffect("
            start = go_src.find(marker)
            self.assertNotEqual(start, -1, "未在 internal/gpu/gpu.go 中找到 addMaskedEffect")
            nxt = go_src.find("\nfunc ", start + len(marker))
            return go_src[start:] if nxt == -1 else go_src[start:nxt]

        gpu_rel = f"{module['Path']}@{module['Version']}/internal/gpu/gpu.go"
        with zipfile.ZipFile(module["Zip"], "r") as zf:
            unpatched_fn = extract_add_masked_effect(zf.read(gpu_rel).decode("utf-8"))
        self.assertIn(
            "Params: [4]float32{6, 1, 0, opacity(op.Opacity)},",
            unpatched_fn,
            "上游 MyGo addMaskedEffect 已不再是 kind=6，请复核并退役 mygo-shader-masked-glyph.patch",
        )

        patches = [SCRIPT_DIR / name for name in mygo_locale.PATCH_FILENAMES]
        with tempfile.TemporaryDirectory() as tmp:
            cache_root = Path(tmp) / "cache"
            cache_root.mkdir()
            with mock.patch.object(mygo_locale, "_resolve_patch_cache_root", return_value=cache_root):
                patched_src = mygo_locale._ensure_patched_source(module, patches)
            patched_fn = extract_add_masked_effect((patched_src / "internal/gpu/gpu.go").read_text(encoding="utf-8"))

        self.assertNotIn(
            "Params: [4]float32{6, 1, 0, opacity(op.Opacity)},",
            patched_fn,
            "打补丁后 addMaskedEffect 仍残留外扩 1px 的 kind=6 参数",
        )
        self.assertIn(
            "Params: [4]float32{2, 1, 0, opacity(op.Opacity)},",
            patched_fn,
            "打补丁后 addMaskedEffect 必须改写为无外扩的 kind=2 参数",
        )


if __name__ == "__main__":
    unittest.main()
