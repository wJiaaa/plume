#!/usr/bin/env python3
"""trim_go_cache.py 的无头单元测试：覆盖 LRU 裁剪、热缓存保护、孤立临时目录清理与节流。"""

from __future__ import annotations

import os
import tempfile
import unittest
from unittest import mock

import trim_go_cache


def _write_sized_file(path: str, size: int, mtime: float) -> None:
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "wb") as f:
        f.write(b"x" * size)
    os.utime(path, (mtime, mtime))


class TrimGoCacheTest(unittest.TestCase):
    def test_lru_evicts_oldest_and_protects_recent_and_metadata(self) -> None:
        now = 1_700_000_000.0
        with tempfile.TemporaryDirectory() as tmp:
            cache_dir = os.path.join(tmp, "go-build")
            os.makedirs(os.path.join(cache_dir, "00"), exist_ok=True)
            os.makedirs(os.path.join(cache_dir, "ff"), exist_ok=True)

            # 非 -a/-d 元数据文件绝不删除
            trim_txt = os.path.join(cache_dir, "00", "trim.txt")
            _write_sized_file(trim_txt, 100, now - 10 * 3600)

            # 3 个过保护期条目（从旧到新），每个 1000B
            old1 = os.path.join(cache_dir, "00", "aaaa-d")
            old2 = os.path.join(cache_dir, "ff", "bbbb-d")
            old3 = os.path.join(cache_dir, "ff", "cccc-a")
            _write_sized_file(old1, 1000, now - 6 * 3600)
            _write_sized_file(old2, 1000, now - 5 * 3600)
            _write_sized_file(old3, 1000, now - 4 * 3600)

            # 2 个近 2 小时内的热条目，即使超上限也绝不删除
            hot_file = os.path.join(cache_dir, "00", "dddd-d")
            _write_sized_file(hot_file, 1000, now - 30 * 60)

            # 目录形态的可执行缓存条目（如 go tool mygo）
            hot_dir_bin = os.path.join(cache_dir, "00", "eeee-d", "mygo")
            _write_sized_file(hot_dir_bin, 1000, now - 10 * 60)

            # 总计 5000B，上限 4000B，目标 2500B，保护窗口 2h -> 应删 old1、old2、old3（保留 2000B 热缓存）
            before, after, removed = trim_go_cache.trim_gocache(
                cache_dir,
                max_bytes=4000,
                target_bytes=2500,
                protect_sec=2 * 3600,
                now=now,
                allow_sample_skip=False,
            )

            self.assertEqual(before, 5000)
            self.assertEqual(after, 2000)
            self.assertEqual(removed, 3)
            self.assertFalse(os.path.exists(old1))
            self.assertFalse(os.path.exists(old2))
            self.assertFalse(os.path.exists(old3))
            self.assertTrue(os.path.exists(hot_file))
            self.assertTrue(os.path.exists(hot_dir_bin))
            self.assertTrue(os.path.exists(trim_txt))

    def test_below_limit_keeps_all_entries(self) -> None:
        now = 1_700_000_000.0
        with tempfile.TemporaryDirectory() as tmp:
            cache_dir = os.path.join(tmp, "go-build")
            f1 = os.path.join(cache_dir, "00", "1111-d")
            _write_sized_file(f1, 1024, now - 24 * 3600)

            before, after, removed = trim_go_cache.trim_gocache(
                cache_dir,
                max_bytes=2048,
                target_bytes=1024,
                protect_sec=7200,
                now=now,
                allow_sample_skip=False,
            )

            self.assertEqual((before, after, removed), (1024, 1024, 0))
            self.assertTrue(os.path.exists(f1))

    def test_orphan_tmp_gobuild_cleanup_protects_recent_and_unrelated(self) -> None:
        now = 1_700_000_000.0
        with tempfile.TemporaryDirectory() as tmp:
            # 1. 真正过期的孤立目录
            stale_dir = os.path.join(tmp, "go-build111")
            _write_sized_file(os.path.join(stale_dir, "b001", "_pkg_.a"), 512, now - 8 * 3600)
            os.utime(os.path.join(stale_dir, "b001"), (now - 8 * 3600, now - 8 * 3600))
            os.utime(stale_dir, (now - 8 * 3600, now - 8 * 3600))

            # 2. 顶层旧但内部刚写入的目录，必须保留
            active_dir = os.path.join(tmp, "go-build222")
            _write_sized_file(os.path.join(active_dir, "b001", "_pkg_.a"), 512, now - 60)
            os.utime(active_dir, (now - 8 * 3600, now - 8 * 3600))

            # 3. 非 go-build* 前缀的旧目录，绝不能碰
            other_dir = os.path.join(tmp, "plume-keep")
            _write_sized_file(os.path.join(other_dir, "note.txt"), 128, now - 10 * 3600)
            os.utime(other_dir, (now - 10 * 3600, now - 10 * 3600))

            removed_dirs, freed = trim_go_cache.trim_orphan_tmp_gobuild(tmp, min_age_sec=6 * 3600, now=now)

            self.assertEqual(removed_dirs, 1)
            self.assertEqual(freed, 512)
            self.assertFalse(os.path.exists(stale_dir))
            self.assertTrue(os.path.exists(active_dir))
            self.assertTrue(os.path.exists(other_dir))

    def test_auto_mode_skips_in_ci_or_disabled_and_respects_throttle(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            cache_dir = os.path.join(tmp, "go-build")
            stamp_dir = os.path.join(tmp, "stamps")
            os.makedirs(stamp_dir, exist_ok=True)
            stale = os.path.join(cache_dir, "00", "old-d")
            _write_sized_file(stale, 4096, 1_000.0)

            with mock.patch.dict(os.environ, {"CI": "true"}, clear=False):
                rc = trim_go_cache.run([
                    "--auto",
                    "--max-gb", "0.000001",
                    "--target-gb", "0",
                    "--gocache", cache_dir,
                    "--tmpdir", tmp,
                    "--stamp-dir", stamp_dir,
                ])
                self.assertEqual(rc, 0)
                self.assertTrue(os.path.exists(stale))

            with mock.patch.dict(os.environ, {"CI": ""}, clear=False):
                # max-gb=0 关闭自动裁剪
                rc = trim_go_cache.run([
                    "--auto",
                    "--max-gb", "0",
                    "--gocache", cache_dir,
                    "--tmpdir", tmp,
                    "--stamp-dir", stamp_dir,
                ])
                self.assertEqual(rc, 0)
                self.assertTrue(os.path.exists(stale))

                # 首次正常触发裁剪并写 stamp
                rc = trim_go_cache.run([
                    "--auto",
                    "--max-gb", "0.000001",
                    "--target-gb", "0",
                    "--gocache", cache_dir,
                    "--tmpdir", tmp,
                    "--stamp-dir", stamp_dir,
                ])
                self.assertEqual(rc, 0)
                self.assertFalse(os.path.exists(stale))

                # 节流窗口内新增旧文件不会被立即重扫
                stale2 = os.path.join(cache_dir, "00", "old2-d")
                _write_sized_file(stale2, 4096, 1_000.0)
                rc = trim_go_cache.run([
                    "--auto",
                    "--interval-min", "60",
                    "--max-gb", "0.000001",
                    "--target-gb", "0",
                    "--gocache", cache_dir,
                    "--tmpdir", tmp,
                    "--stamp-dir", stamp_dir,
                ])
                self.assertEqual(rc, 0)
                self.assertTrue(os.path.exists(stale2))

                # --force 绕过节流立即清理
                rc = trim_go_cache.run([
                    "--force",
                    "--max-gb", "0.000001",
                    "--target-gb", "0",
                    "--gocache", cache_dir,
                    "--tmpdir", tmp,
                    "--stamp-dir", stamp_dir,
                ])
                self.assertEqual(rc, 0)
                self.assertFalse(os.path.exists(stale2))


if __name__ == "__main__":
    unittest.main()
