#!/usr/bin/env python3
"""为 MyGo beta.16 应用语言统计、安装器、虚拟列表像素对齐、CoreText 中文标点、多 span 链接悬停、Shader.Fill 遮罩字形防渗色、划选边缘滚动与 WebView covers 遮挡补丁，并复用内容哈希缓存避免击穿 GOCACHE。

设计原则：
1. 按 MyGo 版本、module Sum 与各份 patch 内存快照的 SHA-256 生成确定性缓存目录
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
import stat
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

_CACHE_READY = "ready"
_CACHE_INVALID = "invalid"
_CACHE_ERROR = "error"
_DEFINITE_MISSING_ERRNOS = frozenset(
    code
    for code in (
        errno.ENOENT,
        errno.ENOTDIR,
        errno.EISDIR,
        getattr(errno, "ELOOP", None),
    )
    if code is not None
)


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


def _snapshot_patches(patches: list[Path]) -> tuple[tuple[str, bytes], ...]:
    # 一次性把所有补丁读入不可变内存快照并归一化为 LF，确保缓存键哈希与实际落盘 git apply
    # 使用同一份字节流，彻底消除双次读盘的 TOCTOU 竞态。
    return tuple((p.name, _read_patch_lf(p)) for p in patches)


def _compute_cache_key_from_snapshots(
    version: str,
    mod_sum: str,
    patch_snapshots: tuple[tuple[str, bytes], ...],
) -> str:
    h = hashlib.sha256()
    h.update(version.encode("utf-8"))
    h.update(b"\0")
    h.update(mod_sum.encode("utf-8"))
    for name, data in patch_snapshots:
        h.update(b"\0")
        h.update(name.encode("utf-8"))
        h.update(b"\0")
        h.update(data)
    return f"{version}-{h.hexdigest()[:16]}"


def _compute_cache_key(version: str, mod_sum: str, patches: list[Path]) -> str:
    return _compute_cache_key_from_snapshots(version, mod_sum, _snapshot_patches(patches))


def _is_definite_missing_error(exc: OSError) -> bool:
    if isinstance(exc, (FileNotFoundError, NotADirectoryError, IsADirectoryError)):
        return True
    return exc.errno in _DEFINITE_MISSING_ERRNOS


def _probe_cache_once(target_dir: Path, source_dir: Path, key: str) -> tuple[str, OSError | None]:
    # 显式区分「明确缺失/损坏/不匹配（invalid）」与「权限不足/文件占用等不确定 IO 错误（error）」，
    # 避免在杀毒软件短暂占用或权限受限时误判已有活跃缓存损坏并执行移离/删除。
    try:
        target_st = os.stat(target_dir)
    except OSError as exc:
        if _is_definite_missing_error(exc):
            return _CACHE_INVALID, None
        return _CACHE_ERROR, exc
    if not stat.S_ISDIR(target_st.st_mode):
        return _CACHE_INVALID, None

    try:
        source_st = os.stat(source_dir)
    except OSError as exc:
        if _is_definite_missing_error(exc):
            return _CACHE_INVALID, None
        return _CACHE_ERROR, exc
    if not stat.S_ISDIR(source_st.st_mode):
        return _CACHE_INVALID, None

    ready_marker = target_dir / ".ready"
    try:
        marker_st = os.stat(ready_marker)
    except OSError as exc:
        if _is_definite_missing_error(exc):
            return _CACHE_INVALID, None
        return _CACHE_ERROR, exc
    if not stat.S_ISREG(marker_st.st_mode):
        return _CACHE_INVALID, None

    try:
        raw = ready_marker.read_bytes()
    except OSError as exc:
        if _is_definite_missing_error(exc):
            return _CACHE_INVALID, None
        return _CACHE_ERROR, exc

    try:
        marker_key = raw.decode("utf-8").strip()
    except UnicodeDecodeError:
        return _CACHE_INVALID, None

    if marker_key == key:
        return _CACHE_READY, None
    return _CACHE_INVALID, None


def _check_cache_state(
    target_dir: Path,
    source_dir: Path,
    key: str,
    *,
    retries: int = 3,
    retry_delay: float = 0.02,
) -> tuple[str, OSError | None]:
    last_err: OSError | None = None
    attempts = max(1, retries)
    for attempt in range(attempts):
        state, err = _probe_cache_once(target_dir, source_dir, key)
        if state != _CACHE_ERROR:
            return state, None
        last_err = err
        if attempt + 1 < attempts:
            time.sleep(retry_delay)
    return _CACHE_ERROR, last_err


def _is_cache_ready(target_dir: Path, source_dir: Path, key: str) -> bool:
    state, err = _check_cache_state(target_dir, source_dir, key)
    if state == _CACHE_ERROR:
        assert err is not None
        raise err
    return state == _CACHE_READY


def _remove_path_quietly(path: Path) -> None:
    if path.is_dir() and not path.is_symlink():
        shutil.rmtree(path, ignore_errors=True)
    else:
        path.unlink(missing_ok=True)


def _acquire_win_lock(lock_fd: int, target_dir: Path, source_dir: Path, key: str) -> bool:
    # Windows msvcrt.LK_LOCK 仅重试 10 秒后会抛 EDEADLK，改用非阻塞轮询并随时复检目标就绪态，
    # 避免慢盘或安全软件扫描触发超时误报，同时允许等待方在发布完成后立即复用缓存。
    while True:
        state, _ = _check_cache_state(target_dir, source_dir, key, retries=1)
        if state == _CACHE_READY:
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
    try:
        # 目标目录按内容哈希不可变：只要已有有效 .ready，绝不删除或覆写，仅回收本次冗余暂存目录；
        # 若探测遇权限/占用等不确定错误，保留 target_dir 原样并立即向上报错。
        state, err = _check_cache_state(target_dir, source_dir, key)
        if state == _CACHE_READY:
            shutil.rmtree(stage_dir, ignore_errors=True)
            return
        if state == _CACHE_ERROR:
            assert err is not None
            raise err

        try:
            os.rename(stage_dir, target_dir)
            return
        except OSError:
            state, err = _check_cache_state(target_dir, source_dir, key)
            if state == _CACHE_READY:
                shutil.rmtree(stage_dir, ignore_errors=True)
                return
            if state == _CACHE_ERROR:
                assert err is not None
                raise err
            if not locked:
                # 无锁路径下严禁清理已有 target_dir；短等并发发布方完成目录可见性同步后再复核。
                for _ in range(10):
                    time.sleep(0.01)
                    state, err = _check_cache_state(target_dir, source_dir, key, retries=1)
                    if state == _CACHE_READY:
                        shutil.rmtree(stage_dir, ignore_errors=True)
                        return
                    if state == _CACHE_ERROR:
                        assert err is not None
                        raise err
                raise

        # 仅在持有跨进程独占锁且明确确认 target_dir 缺少有效 .ready（缺失/非目录/内容不匹配/UTF-8 损坏）时，
        # 将残缺目录原子移离目标路径再发布；遇不确定 IO/权限错误绝不触碰 target_dir。
        state, err = _check_cache_state(target_dir, source_dir, key)
        if state == _CACHE_READY:
            shutil.rmtree(stage_dir, ignore_errors=True)
            return
        if state == _CACHE_ERROR:
            assert err is not None
            raise err

        broken_dir = target_dir.parent / f".broken-{key}-{os.getpid()}-{uuid.uuid4().hex[:8]}"
        try:
            os.rename(target_dir, broken_dir)
        except OSError:
            state, err = _check_cache_state(target_dir, source_dir, key)
            if state == _CACHE_READY:
                shutil.rmtree(stage_dir, ignore_errors=True)
                return
            if state == _CACHE_ERROR:
                assert err is not None
                raise err
            raise
        try:
            os.rename(stage_dir, target_dir)
        finally:
            # 无论第二次重命名成功或失败，都只清理已确认残缺并隔离到唯一路径的 broken_dir，
            # 绝不回滚或触碰 target_dir 及缓存根下其他无关活跃目录。
            _remove_path_quietly(broken_dir)
    except BaseException:
        shutil.rmtree(stage_dir, ignore_errors=True)
        raise


def _ensure_patched_source(module: dict, patches: list[Path]) -> Path:
    version = module["Version"]
    cache_root = _resolve_patch_cache_root()
    patch_snapshots = _snapshot_patches(patches)
    key = _compute_cache_key_from_snapshots(version, str(module.get("Sum", "")), patch_snapshots)
    target_dir = cache_root / key
    source_dir = target_dir / (module["Path"] + "@" + version)

    state, _ = _check_cache_state(target_dir, source_dir, key)
    if state == _CACHE_READY:
        return source_dir

    lock_path = cache_root / f"{key}.lock"
    with _cache_lock(lock_path, target_dir, source_dir, key) as locked:
        # 双重检查：等待期间其它并发会话可能已完成准备；若遇权限/占用等不确定错误直接报错，
        # 绝不把不确定错误当成缓存失效去覆盖 target_dir。
        state, err = _check_cache_state(target_dir, source_dir, key)
        if state == _CACHE_READY:
            return source_dir
        if state == _CACHE_ERROR:
            assert err is not None
            raise err

        stage_dir = Path(tempfile.mkdtemp(prefix=f".stage-{key}-", dir=str(cache_root)))
        try:
            # 使用 go.sum 验证过的原始归档。保留模块版本目录供 MyGo 发现其原生依赖清单。
            with zipfile.ZipFile(module["Zip"]) as archive:
                archive.extractall(stage_dir)
            stage_source = stage_dir / (module["Path"] + "@" + version)
            lf_patches: list[str] = []
            for idx, (name, data) in enumerate(patch_snapshots):
                lf_patch = stage_dir / f".patch-{idx}-{name}"
                lf_patch.write_bytes(data)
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
        raise SystemExit("MyGo 依赖已变化，请复核跨线程语言、虚拟列表绘制、CoreText 中文标点、Shader.Fill 遮罩字形与 WebView covers 回归并移除或更新 scripts/build/mygo-*.patch")

    script_dir = Path(__file__).resolve().parent
    patches = [
        script_dir / "mygo-locale.patch",
        script_dir / "mygo-windows.patch",
        script_dir / "mygo-virtual-paint.patch",
        script_dir / "mygo-coretext-cjk-punct.patch",
        script_dir / "mygo-richtext-hover.patch",
        script_dir / "mygo-shader-masked-glyph.patch",
        script_dir / "mygo-textselect-scroll.patch",
        script_dir / "mygo-webview-covers.patch",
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
