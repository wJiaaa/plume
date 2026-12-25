#!/usr/bin/env python3
"""为 MyGo beta.16 应用语言统计、安装器、虚拟列表像素对齐、CoreText 中文标点、多 span 链接悬停、Shader.Fill 遮罩字形防渗色与划选边缘滚动补丁，并复用内容哈希缓存避免击穿 GOCACHE。

设计原则：
1. 按 MyGo 版本、module Sum 与各份 patch 的 SHA-256 生成确定性缓存目录
   （~/.cache/plume-mygo-patched/<ver>-<hash>/），用 OS 文件锁 + 原子替换只解压打补丁一次；
2. 保证 `-replace=github.com/egoist/mygo=<固定路径>` 跨会话、跨 worktree 恒定不变，
   配合项目强制要求的 `-trimpath=false` 彻底恢复 Go 编译与测试缓存命中；
3. 每次调用仍只把轻量的 plume.mod/plume.sum 写在进程隔离临时目录中，互不干扰。
"""

from __future__ import annotations

from contextlib import contextmanager
import errno
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time
import uuid
import zipfile

try:
    import fcntl
except ImportError:
    fcntl = None

try:
    import msvcrt
except ImportError:
    msvcrt = None

MYGO_MODULE = "github.com/egoist/mygo"
EXPECTED_VERSION = "v1.0.0-beta.16.0.20261225005710-61858ef9b5ef"


def _resolve_patch_cache_root() -> Path:
    xdg = os.environ.get("XDG_CACHE_HOME", "").strip()
    if xdg:
        candidate = Path(xdg) / "plume-mygo-patched"
    else:
        home = os.environ.get("HOME", "").strip()
        if home and os.path.isdir(home) and os.access(home, os.W_OK):
            candidate = Path(home) / ".cache" / "plume-mygo-patched"
        else:
            uid = os.getuid() if hasattr(os, "getuid") else 0
            candidate = Path(tempfile.gettempdir()) / f"plume-mygo-patched-{uid}"
    try:
        candidate.mkdir(mode=0o700, parents=True, exist_ok=True)
        return candidate
    except OSError:
        uid = os.getuid() if hasattr(os, "getuid") else 0
        fallback = Path(tempfile.gettempdir()) / f"plume-mygo-patched-{uid}"
        fallback.mkdir(mode=0o700, parents=True, exist_ok=True)
        return fallback


def _read_patch_lf(path: Path) -> bytes:
    # Windows 默认 core.autocrlf=true 会将 .patch 检出为 CRLF，而 Go 模块 zip 内源码为 LF，
    # 统一归一化为 LF 保证三端缓存键一致且 git apply 恒定成功。
    return path.read_bytes().replace(b"\r\n", b"\n")


def _compute_cache_key(version: str, mod_sum: str, patches: list[Path]) -> str:
    h = hashlib.sha256()
    h.update(version.encode("utf-8"))
    h.update(b"\0")
    h.update(mod_sum.encode("utf-8"))
    for p in patches:
        h.update(b"\0")
        h.update(p.name.encode("utf-8"))
        h.update(b"\0")
        h.update(_read_patch_lf(p))
    return f"{version}-{h.hexdigest()[:16]}"


def _is_cache_ready(target_dir: Path, source_dir: Path, key: str) -> bool:
    ready_marker = target_dir / ".ready"
    if not (ready_marker.is_file() and source_dir.is_dir()):
        return False
    try:
        return ready_marker.read_text(encoding="utf-8").strip() == key
    except OSError:
        return False


def _remove_path_quietly(path: Path) -> None:
    if path.is_dir() and not path.is_symlink():
        shutil.rmtree(path, ignore_errors=True)
    else:
        path.unlink(missing_ok=True)


def _acquire_win_lock(lock_fd: int, target_dir: Path, source_dir: Path, key: str) -> bool:
    # Windows msvcrt.LK_LOCK 仅重试 10 秒后会抛 EDEADLK，改用非阻塞轮询并随时复检目标就绪态，
    # 避免慢盘或安全软件扫描触发超时误报，同时允许等待方在发布完成后立即复用缓存。
    while True:
        if _is_cache_ready(target_dir, source_dir, key):
            return False
        try:
            os.lseek(lock_fd, 0, os.SEEK_SET)
            msvcrt.locking(lock_fd, msvcrt.LK_NBLCK, 1)
            return True
        except OSError as exc:
            if exc.errno not in (errno.EACCES, errno.EAGAIN, errno.EDEADLK):
                raise
            time.sleep(0.05)


@contextmanager
def _cache_lock(lock_path: Path, target_dir: Path, source_dir: Path, key: str):
    lock_fd = None
    locked = False
    try:
        if fcntl is not None:
            lock_fd = os.open(str(lock_path), os.O_CREAT | os.O_RDWR, 0o600)
            fcntl.flock(lock_fd, fcntl.LOCK_EX)
            locked = True
        elif msvcrt is not None:
            lock_fd = os.open(str(lock_path), os.O_CREAT | os.O_RDWR, 0o600)
            locked = _acquire_win_lock(lock_fd, target_dir, source_dir, key)
        yield locked
    finally:
        if lock_fd is not None:
            if locked:
                try:
                    if fcntl is not None:
                        fcntl.flock(lock_fd, fcntl.LOCK_UN)
                    elif msvcrt is not None:
                        os.lseek(lock_fd, 0, os.SEEK_SET)
                        msvcrt.locking(lock_fd, msvcrt.LK_UNLCK, 1)
                except OSError:
                    pass
            try:
                os.close(lock_fd)
            except OSError:
                pass


def _publish_stage_dir(
    stage_dir: Path,
    target_dir: Path,
    source_dir: Path,
    key: str,
    locked: bool,
) -> None:
    # 目标目录按内容哈希不可变：只要已有有效 .ready，绝不删除或覆写，仅回收本次冗余暂存目录。
    if _is_cache_ready(target_dir, source_dir, key):
        shutil.rmtree(stage_dir, ignore_errors=True)
        return

    try:
        os.rename(stage_dir, target_dir)
        return
    except OSError:
        if _is_cache_ready(target_dir, source_dir, key):
            shutil.rmtree(stage_dir, ignore_errors=True)
            return
        if not locked:
            # 无锁路径下严禁清理已有 target_dir；短等并发发布方完成目录可见性同步后再复核。
            for _ in range(10):
                time.sleep(0.01)
                if _is_cache_ready(target_dir, source_dir, key):
                    shutil.rmtree(stage_dir, ignore_errors=True)
                    return
            raise

    # 仅在持有跨进程独占锁且确认 target_dir 缺少有效 .ready（历史异常中断残留）时，
    # 将残缺目录原子移离目标路径再发布，全程不对已发布活跃缓存执行删除覆写。
    if _is_cache_ready(target_dir, source_dir, key):
        shutil.rmtree(stage_dir, ignore_errors=True)
        return

    broken_dir = target_dir.parent / f".broken-{key}-{os.getpid()}-{uuid.uuid4().hex[:8]}"
    try:
        os.rename(target_dir, broken_dir)
    except OSError:
        if _is_cache_ready(target_dir, source_dir, key):
            shutil.rmtree(stage_dir, ignore_errors=True)
            return
        raise
    try:
        os.rename(stage_dir, target_dir)
    except BaseException:
        _remove_path_quietly(broken_dir)
        raise
    _remove_path_quietly(broken_dir)


def _ensure_patched_source(module: dict, patches: list[Path]) -> Path:
    version = module["Version"]
    cache_root = _resolve_patch_cache_root()
    key = _compute_cache_key(version, str(module.get("Sum", "")), patches)
    target_dir = cache_root / key
    source_dir = target_dir / (module["Path"] + "@" + version)

    if _is_cache_ready(target_dir, source_dir, key):
        return source_dir

    lock_path = cache_root / f"{key}.lock"
    with _cache_lock(lock_path, target_dir, source_dir, key) as locked:
        # 双重检查：等待期间其它并发会话可能已完成准备。
        if _is_cache_ready(target_dir, source_dir, key):
            return source_dir

        stage_dir = Path(tempfile.mkdtemp(prefix=f".stage-{key}-", dir=str(cache_root)))
        try:
            # 使用 go.sum 验证过的原始归档。保留模块版本目录供 MyGo 发现其原生依赖清单。
            with zipfile.ZipFile(module["Zip"]) as archive:
                archive.extractall(stage_dir)
            stage_source = stage_dir / (module["Path"] + "@" + version)
            lf_patches: list[str] = []
            for idx, p in enumerate(patches):
                lf_patch = stage_dir / f".patch-{idx}-{p.name}"
                lf_patch.write_bytes(_read_patch_lf(p))
                lf_patches.append(str(lf_patch))
            subprocess.run(
                ["git", "apply", "--whitespace=nowarn", *lf_patches],
                cwd=stage_source,
                check=True,
            )
            for lp in lf_patches:
                Path(lp).unlink(missing_ok=True)
            (stage_dir / ".ready").write_text(key + "\n", encoding="utf-8")

            _publish_stage_dir(stage_dir, target_dir, source_dir, key, locked)
        except BaseException:
            shutil.rmtree(stage_dir, ignore_errors=True)
            raise

    return source_dir


def prepare_module(root: Path) -> Path:
    env = dict(os.environ, GOWORK="off")
    module = json.loads(subprocess.check_output(["go", "mod", "download", "-json", MYGO_MODULE], env=env))
    # 只放行精确版本，MyGo 再次变动时强制复核全部补丁。
    if (module["Path"], module["Version"]) != (MYGO_MODULE, EXPECTED_VERSION) or "Replace" in module:
        raise SystemExit("MyGo 依赖已变化，请复核跨线程语言、虚拟列表绘制、CoreText 中文标点与 Shader.Fill 遮罩字形回归并移除或更新 scripts/build/mygo-*.patch")

    script_dir = Path(__file__).resolve().parent
    patches = [
        script_dir / "mygo-locale.patch",
        script_dir / "mygo-windows.patch",
        script_dir / "mygo-virtual-paint.patch",
        script_dir / "mygo-coretext-cjk-punct.patch",
        script_dir / "mygo-richtext-hover.patch",
        script_dir / "mygo-shader-masked-glyph.patch",
        script_dir / "mygo-textselect-scroll.patch",
    ]
    source = _ensure_patched_source(module, patches)

    modfile = root / "plume.mod"
    shutil.copyfile("go.mod", modfile)
    shutil.copyfile("go.sum", modfile.with_suffix(".sum"))
    subprocess.run(
        ["go", "mod", "edit", f"-modfile={modfile}", f"-replace={MYGO_MODULE}={source}"],
        env=env,
        check=True,
    )
    return modfile


def main() -> int:
    env = dict(os.environ, GOWORK="off")
    with tempfile.TemporaryDirectory(prefix="plume-mygo-") as tmp:
        modfile = prepare_module(Path(tmp).resolve())
        command = sys.argv[1:]
        if command[:2] in (["go", "test"], ["go", "build"]):
            # 测试还会编译独立的插件模块，不能让它继承 Plume 的 go.mod。
            command.insert(2, f"-modfile={modfile}")
        else:
            # MyGo CLI 内部还会启动子 go 命令。
            env["GOFLAGS"] = f'{env.get("GOFLAGS", "")} "-modfile={modfile}"'.strip()
        return subprocess.run(command, env=env).returncode


if __name__ == "__main__":
    sys.exit(main())
