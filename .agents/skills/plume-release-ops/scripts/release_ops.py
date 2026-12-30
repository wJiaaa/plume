#!/usr/bin/env python3
"""Plume 分支同步、本地覆盖安装与 GitHub 发版的固定流程。

三个子命令默认只预演：只更新远程跟踪引用（git fetch）并打印现状与将要执行的命令，
不动任何本地分支、工作区、已装应用和远程；带 --apply 才执行。
  sync     让本地 dev、main 与 origin 对齐并互相包含全部提交（只快进或无冲突合并，绝不强推）
  install  在检出目标分支的工作区构建，并覆盖 /Applications/Plume.app
  release  基于 origin/main 触发 release.yml 的 workflow_dispatch 发版
退出码：0 完成；1 出错；2 有阻断项（什么都没改）；3 按设计停在半路，按输出的「下一步」继续。
"""

from __future__ import annotations

import argparse
import json
import mmap
import os
import plistlib
import re
import shlex
import shutil
import subprocess
import sys
import tempfile
import time
from dataclasses import dataclass, field
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[4]
REMOTE = "origin"
SYNC_BRANCHES = ("dev", "main")
MERGE_MESSAGE = "merge: 同步 dev 到 main"
APP_PATH = Path("/Applications/Plume.app")
RELEASE_WORKFLOW = "release.yml"
RELEASE_NOTES_FILE = "internal/app/desktop/updater/release_notes.go"
LOG_LIMIT = 10

EXIT_OK, EXIT_ERROR, EXIT_BLOCKED, EXIT_PAUSED = 0, 1, 2, 3


class OpsError(RuntimeError):
    """外部命令失败，或现场不满足继续执行的前提。"""


# ---------- 通用 ----------


def run(cmd: list[str], *, check: bool = True, stream: bool = False) -> subprocess.CompletedProcess[str]:
    # 因为 fetch/push 在凭据失效时会停在交互提示上把调用方卡死，所以关掉终端询问让它直接报错。
    env = dict(os.environ, GOWORK="off", GIT_TERMINAL_PROMPT="0")
    try:
        proc = subprocess.run(cmd, cwd=REPO_ROOT, env=env, text=True, capture_output=not stream, check=False)
    except FileNotFoundError as exc:
        raise OpsError(f"找不到命令：{cmd[0]}") from exc
    if check and proc.returncode != 0:
        detail = "" if stream else (proc.stderr or proc.stdout).strip()
        raise OpsError(f"命令失败（退出码 {proc.returncode}）：{shlex.join(cmd)}\n{detail}".rstrip())
    return proc


def execute(cmd: list[str], *, stream: bool = False) -> subprocess.CompletedProcess[str]:
    """执行一条会改动现场的命令：先回显再执行，失败即抛出。"""
    print(f"$ {shlex.join(cmd)}", flush=True)
    proc = run(cmd, stream=stream)
    if not stream:
        for text in (proc.stdout.strip(), proc.stderr.strip()):
            if text:
                print(text)
    return proc


def git(*args: str) -> str:
    return run(["git", *args]).stdout.strip()


def rev(ref: str) -> str | None:
    return run(["git", "rev-parse", "-q", "--verify", f"{ref}^{{commit}}"], check=False).stdout.strip() or None


def is_ancestor(older: str, newer: str) -> bool:
    return run(["git", "merge-base", "--is-ancestor", older, newer], check=False).returncode == 0


def count(*rev_args: str) -> int:
    return int(git("rev-list", "--count", *rev_args))


def short(sha: str | None) -> str:
    return sha[:8] if sha else "—"


def print_section(title: str, lines: list[str], mark: str = "") -> None:
    if lines:
        print(f"\n== {title} ==")
        for line in lines:
            print(f"  {mark}{line}")


def print_log(title: str, *rev_args: str) -> None:
    total = count(*rev_args)
    if total:
        more = f"（只列最近 {LOG_LIMIT} 个）" if total > LOG_LIMIT else ""
        print(f"  {title}：{total} 个提交{more}")
        for line in git("log", f"-{LOG_LIMIT}", "--format=%h %s", *rev_args).splitlines():
            print(f"    {line}")


def fetch(*branches: str) -> None:
    print(f"$ git fetch {REMOTE} {' '.join(branches)}   # 只更新远程跟踪引用", flush=True)
    git("fetch", REMOTE, *branches)


def worktrees() -> dict[str, Path]:
    """分支名 -> 检出它的工作区。被检出的分支只能在那个工作区里快进，否则它的索引会和 HEAD 脱节。"""
    found: dict[str, Path] = {}
    path: Path | None = None
    for line in git("worktree", "list", "--porcelain").splitlines():
        if line.startswith("worktree "):
            path = Path(line.removeprefix("worktree "))
        elif line.startswith("branch refs/heads/") and path is not None:
            found[line.removeprefix("branch refs/heads/")] = path
    return found


def tracked_changes(path: Path) -> list[str]:
    out = git("-C", str(path), "status", "--porcelain", "--untracked-files=no")
    return out.splitlines() if out else []


def repo_slug() -> str:
    cfg = json.loads((REPO_ROOT / "mygo.json").read_text(encoding="utf-8"))
    return cfg["updates"]["github"]


def gh_json(*args: str):
    return json.loads(run(["gh", *args]).stdout or "null")


def remote_tag_commit(tag: str) -> str | None:
    """远程 tag 指向的提交；附注 tag 取剥离后的提交。查询失败按不存在处理。"""
    proc = run(["git", "ls-remote", REMOTE, f"refs/tags/{tag}", f"refs/tags/{tag}^{{}}"], check=False)
    rows: dict[str, str] = {}
    for line in proc.stdout.splitlines():
        sha, ref = line.split("\t", 1)
        rows[ref] = sha
    return rows.get(f"refs/tags/{tag}^{{}}") or rows.get(f"refs/tags/{tag}")


def preview_footer(blockers: list[str]) -> int:
    if blockers:
        print("\n结论：有阻断项，什么都没改。")
        return EXIT_BLOCKED
    print("\n（预演：以上命令都没执行；用户确认后加 --apply）")
    return EXIT_OK


# ---------- sync ----------


@dataclass
class Branch:
    name: str
    local: str | None
    remote: str | None
    worktree: Path | None
    tip: str | None = None  # 本分支自身对齐后的提交：本地与远程中较新的一方


@dataclass
class SyncPlan:
    branches: dict[str, Branch]
    blockers: list[str] = field(default_factory=list)
    target: str | None = None  # dev、main 最终共同指向的已有提交
    merge: tuple[str, str, str] | None = None  # 需新建合并提交时：(tree, main 端, dev 端)
    conflicts: list[str] = field(default_factory=list)

    def tips(self) -> list[str]:
        return [self.target] if self.target else [self.merge[1], self.merge[2]]

    def unpublished(self) -> int:
        """推送内容里远程任何分支都还没有的提交数（含待建的合并提交）。"""
        return count(*self.tips(), "--not", f"--remotes={REMOTE}") + (1 if self.merge else 0)


def describe(b: Branch) -> str:
    if b.local is None or b.remote is None:
        rel = "缺分支"
    elif b.local == b.remote:
        rel = "一致"
    elif is_ancestor(b.local, b.remote):
        rel = f"本地落后 {count(f'{b.local}..{b.remote}')}"
    elif is_ancestor(b.remote, b.local):
        rel = f"本地领先 {count(f'{b.remote}..{b.local}')}（未推送）"
    else:
        rel = "分叉"
    where = f"检出于 {b.worktree}" if b.worktree else "未检出"
    return f"{b.name:<5} 本地 {short(b.local)} | 远程 {short(b.remote)} | {rel} | {where}"


def plan_sync() -> SyncPlan:
    fetch(*SYNC_BRANCHES)
    wts = worktrees()
    plan = SyncPlan({n: Branch(n, rev(f"refs/heads/{n}"), rev(f"refs/remotes/{REMOTE}/{n}"), wts.get(n)) for n in SYNC_BRANCHES})
    for b in plan.branches.values():
        if b.remote is None:
            plan.blockers.append(f"远程没有 {REMOTE}/{b.name}")
        elif b.local is None:
            plan.blockers.append(f"本地没有 {b.name}：先执行 git branch --track {b.name} {REMOTE}/{b.name}")
        elif is_ancestor(b.local, b.remote):
            b.tip = b.remote
        elif is_ancestor(b.remote, b.local):
            b.tip = b.local
        else:
            mine, theirs = count(f"{b.remote}..{b.local}"), count(f"{b.local}..{b.remote}")
            plan.blockers.append(f"本地 {b.name} 与 {REMOTE}/{b.name} 分叉（本地独有 {mine}、远程独有 {theirs} 个提交），要人工决定怎么合")
    if plan.blockers:
        return plan
    dev, main = plan.branches["dev"].tip, plan.branches["main"].tip
    if is_ancestor(main, dev):
        plan.target = dev
    elif is_ancestor(dev, main):
        plan.target = main
    else:
        # 因为 merge-tree 只在对象库里算合并结果，不碰任何工作区和分支，所以预演阶段也能安全判断冲突。
        proc = run(["git", "merge-tree", "--write-tree", "--name-only", "--no-messages", main, dev], check=False)
        lines = proc.stdout.splitlines()
        if proc.returncode == 0:
            plan.merge = (lines[0], main, dev)
        elif proc.returncode == 1:
            plan.conflicts = [ln for ln in lines[1:] if ln]
            plan.blockers.append(f"dev 与 main 合并有 {len(plan.conflicts)} 个文件冲突，要人工解决")
        else:
            raise OpsError(f"git merge-tree 失败：{proc.stderr.strip()}")
    for b in plan.branches.values():
        if b.worktree and b.local != plan.target and (changes := tracked_changes(b.worktree)):
            plan.blockers.append(f"{b.name} 检出在 {b.worktree}，有 {len(changes)} 个已跟踪文件没提交，不能快进；先让用户处理")
    return plan


def merge_cmd(plan: SyncPlan) -> list[str]:
    tree, main, dev = plan.merge
    return ["git", "commit-tree", tree, "-p", main, "-p", dev, "-m", MERGE_MESSAGE]


def update_cmd(b: Branch, target: str) -> list[str]:
    # git branch -f 会拒绝改动任何工作区正检出的分支，给检出判断再兜一层底。
    if b.worktree:
        return ["git", "-C", str(b.worktree), "merge", "--ff-only", "-q", target]
    return ["git", "branch", "-f", b.name, target]


def push_names(plan: SyncPlan, target: str) -> list[str]:
    return [b.name for b in plan.branches.values() if b.remote != target]


def verify_hint(plan: SyncPlan) -> str:
    wt = plan.branches["main"].worktree or plan.branches["dev"].worktree
    if wt:
        q = shlex.quote(str(wt))
        return f"make -C {q} check && make -C {q} merge-parity"
    return "git worktree add --detach <临时目录> <对齐后的提交>，在其中 make check && make merge-parity"


def print_sync_plan(plan: SyncPlan) -> None:
    print_section("分支现状", [describe(b) for b in plan.branches.values()])
    if plan.blockers:
        print_section("阻断", plan.blockers, "✗ ")
        if plan.conflicts:
            dev, main = plan.branches["dev"].tip, plan.branches["main"].tip
            print_section("冲突文件", plan.conflicts)
            print("\n== 冲突两边的提交 ==")
            print_log("dev 独有", f"{main}..{dev}")
            print_log("main 独有", f"{dev}..{main}")
        return
    dev, main = plan.branches["dev"].tip, plan.branches["main"].tip
    print("\n== dev 与 main 差异（各自对齐远程后）==")
    if dev == main:
        print(f"  相同，都是 {short(dev)}")
    print_log("dev 有而 main 没有", f"{main}..{dev}")
    print_log("main 有而 dev 没有", f"{dev}..{main}")

    print("\n== 对齐目标（dev、main 最终都指向它）==")
    if plan.target:
        print(f"  {short(plan.target)} {git('log', '-1', '--format=%s', plan.target)}")
    else:
        print(f"  新建合并提交：父 1 = main {short(main)}，父 2 = dev {short(dev)}，无冲突，提交信息「{MERGE_MESSAGE}」")

    target = plan.target or "<合并提交>"
    extra = 1 if plan.merge else 0
    steps: list[tuple[list[str], str]] = []
    if plan.merge:
        steps.append((merge_cmd(plan), "新建合并提交（只写对象库，不动分支和工作区）"))
    for b in plan.branches.values():
        if b.local != target:
            n = count(*plan.tips(), "--not", b.local) + extra
            steps.append((update_cmd(b, target), f"本地 {b.name} 快进 {n} 个提交" + ("（在检出它的工作区里）" if b.worktree else "")))
    pushes = push_names(plan, target)
    if pushes:
        steps.append((["git", "push", "--atomic", REMOTE, *pushes], "推送；不带 --force，--atomic 保证要么全成功要么全不动"))
    print("\n== 计划命令 ==")
    for i, (cmd, note) in enumerate(steps, 1):
        print(f"  {i}. {shlex.join(cmd)}\n     # {note}")
    if not steps:
        print("  无：dev、main 本地与远程已经一致。")
    elif pushes:
        print("\n== 将推送到远程的提交 ==")
        for b in plan.branches.values():
            if b.name in pushes:
                print_log(f"{REMOTE}/{b.name}", *plan.tips(), "--not", b.remote)

    print("\n== 结论 ==")
    if not steps:
        print("  已对齐，无需操作。")
    elif not plan.merge and not pushes:
        print("  只需本地快进：无合并、无推送。用户要求同步即可直接 --apply。")
    else:
        what = "、".join(w for w, on in (("合并主干", plan.merge), ("推送远程", pushes)) if on)
        print(f"  含{what}：必须先向用户确认再 --apply。")
        if pushes and (pending := plan.unpublished()):
            print(f"  推送内容含 {pending} 个远程还没有的提交：推送前要在对齐后的提交上跑 make check && make merge-parity。")
            if plan.merge:
                print("  所以第一次 --apply 只建合并提交并对齐本地，停在推送前；验证通过后再 --apply --verified 推送。")
            else:
                print("  验证通过后用 --apply --verified 执行。")


def apply_sync(plan: SyncPlan, verified: bool) -> int:
    target = plan.target
    if plan.merge:
        target = execute(merge_cmd(plan)).stdout.strip()
    for b in plan.branches.values():
        if b.local != target:
            execute(update_cmd(b, target))
    pushes = push_names(plan, target)
    if not pushes:
        print(f"\n完成：dev、main 本地与远程都指向 {short(target)}。")
        return EXIT_OK
    # 因为合并提交刚建出来不可能验证过，所以即使带了 --verified 也要先停下，等验证通过再推。
    if plan.merge or (plan.unpublished() and not verified):
        print(f"\n本地已对齐到 {short(target)}，远程未动。下一步：")
        print(f"  1. 验证：{verify_hint(plan)}")
        print("  2. 通过后：python3 .agents/skills/plume-release-ops/scripts/release_ops.py sync --apply --verified")
        return EXIT_PAUSED
    execute(["git", "push", "--atomic", REMOTE, *pushes])
    fetch(*SYNC_BRANCHES)
    final = {n: (rev(f"refs/heads/{n}"), rev(f"refs/remotes/{REMOTE}/{n}")) for n in SYNC_BRANCHES}
    if any(local != target or remote != target for local, remote in final.values()):
        detail = "；".join(f"{n} 本地 {short(local)} 远程 {short(remote)}" for n, (local, remote) in final.items())
        raise OpsError(f"推送后回读和目标 {short(target)} 不一致：{detail}")
    print(f"\n完成：dev、main 本地与远程都指向 {short(target)}。")
    return EXIT_OK


def cmd_sync(args: argparse.Namespace) -> int:
    plan = plan_sync()
    print_sync_plan(plan)
    if plan.blockers or not args.apply:
        return preview_footer(plan.blockers)
    print("\n== 执行 ==")
    return apply_sync(plan, args.verified)


# ---------- install ----------


@dataclass
class AppInfo:
    version: str
    revision: str | None  # 构建时嵌入的 vcs.revision
    ota: bool  # 是否嵌入了 GitHub 在线更新源


def inspect_app(app: Path, repo: str) -> AppInfo | None:
    plist = app / "Contents" / "Info.plist"
    if not plist.is_file():
        return None
    with plist.open("rb") as fh:
        info = plistlib.load(fh)
    version = str(info.get("CFBundleShortVersionString", "?"))
    exe = app / "Contents" / "MacOS" / str(info.get("CFBundleExecutable", "Plume"))
    if not exe.is_file():
        return AppInfo(version, None, False)
    meta = run(["go", "version", "-m", str(exe)], check=False).stdout if shutil.which("go") else ""
    found = re.search(r"vcs\.revision=([0-9a-f]{40})", meta)
    # 因为源码里本就有 "/releases/latest/download/" 片段，只有 build_desktop.sh 经 ldflags 注入的
    # 完整更新源才带仓库名，所以用带仓库名的完整前缀判断是否支持在线更新。
    marker = f"https://github.com/{repo}/releases/latest/download/update-".encode()
    with exe.open("rb") as fh, mmap.mmap(fh.fileno(), 0, access=mmap.ACCESS_READ) as mm:
        ota = mm.find(marker) != -1
    return AppInfo(version, found.group(1) if found else None, ota)


def version_key(v: str) -> tuple:
    core, _, pre = v.removeprefix("v").partition("-")
    nums = tuple(int(p) if p.isdigit() else 0 for p in core.split("."))
    return (*nums, 1) if not pre else (*nums, 0, pre)  # 同号正式版高于预发布版


def commits_between(base: str | None, head: str) -> int | None:
    if not base or run(["git", "cat-file", "-e", f"{base}^{{commit}}"], check=False).returncode != 0:
        return None
    return count(f"{base}..{head}")


def latest_release(repo: str) -> tuple[str, str | None] | None:
    """GitHub 最新正式版（stable 渠道在线更新只会到它）；查不到时返回 None，只影响建议不影响安装。"""
    try:
        proc = run(["gh", "release", "view", "--repo", repo, "--json", "tagName"], check=False)
    except OpsError:
        return None
    if proc.returncode != 0:
        return None
    tag = json.loads(proc.stdout)["tagName"]
    return tag, remote_tag_commit(tag)


def ota_advice(installed: AppInfo | None, release: tuple[str, str | None] | None, ref: str, head: str) -> str:
    if installed is None:
        return "本机没装 Plume，只能本地安装。"
    have = f"已装 {installed.version}（{short(installed.revision)}）"
    if installed.revision == head:
        return f"{have}就是 {ref} 当前提交构建的，不用重装。"
    if not installed.ota:
        return f"{have}没嵌入在线更新源，只能本地覆盖。"
    if release is None:
        return f"{have}支持在线更新，但没查到 GitHub 最新正式版（gh 不可用或网络问题）。"
    tag, tag_sha = release
    if version_key(tag) <= version_key(installed.version):
        return f"{have}支持在线更新，但 GitHub 最新正式版 {tag} 不比它新；要装 {ref} 上的新代码只能本地覆盖。"
    extra = commits_between(tag_sha, head)
    if extra == 0:
        return f"{have}支持在线更新，GitHub 最新正式版 {tag} 已包含 {ref} 当前全部代码：建议在 Plume 顶栏更新胶囊或「设置 › 关于」里在线更新，不必本地覆盖。"
    gap = f"但 {ref} 比 {tag} 还多 {extra} 个提交" if extra else f"但查不清 {tag} 与 {ref} 的差距"
    return f"{have}可在线更新到 {tag}；{gap}，要装这些新代码才需要本地覆盖。"


def memory_pressure() -> int | None:
    out = run(["sysctl", "-n", "kern.memorystatus_vm_pressure_level"], check=False).stdout.strip()
    return int(out) if out.isdigit() else None


def build_checks(ref: str, head: str | None, remote: str | None, wt: Path | None) -> tuple[list[str], list[str]]:
    blockers: list[str] = []
    notes: list[str] = []
    if wt and (changes := tracked_changes(wt)):
        blockers.append(f"{wt} 有 {len(changes)} 个已跟踪文件没提交，会混进构建；先让用户处理")
    if head and remote and head != remote:
        if is_ancestor(head, remote):
            blockers.append(f"本地 {ref} 落后 {REMOTE} {count(f'{head}..{remote}')} 个提交：先跑 sync")
        elif is_ancestor(remote, head):
            notes.append(f"本地 {ref} 有 {count(f'{remote}..{head}')} 个未推送提交，也会装进去")
        else:
            blockers.append(f"本地 {ref} 与 {REMOTE}/{ref} 分叉：先处理")
    level = memory_pressure()
    if level is not None and level >= 4:
        blockers.append("内存压力严重（4）：现在构建会拖垮系统，等压力降下来再装")
    elif level == 2:
        notes.append("内存压力警告（2）：构建会更慢，先关掉其他重任务")
    return blockers, notes


def app_running() -> bool:
    # pgrep -f 匹配完整命令行：bundle 里的主程序、plume-plugin、rg 和 tools 子进程都算在用。
    return run(["pgrep", "-f", f"{APP_PATH}/Contents/"], check=False).returncode == 0


def backup_path(old: AppInfo | None) -> Path:
    stamp = time.strftime("%Y%m%d-%H%M%S")
    return Path(tempfile.gettempdir()) / "plume-app-backup" / f"Plume-{old.version if old else 'unknown'}-{stamp}.app"


def replace_app(src: Path, old: AppInfo | None) -> Path | None:
    """同目录暂存后改名，任一步失败都保证 /Applications 下留着一个完整可启动的 Plume.app。"""
    staging = APP_PATH.with_name(".Plume.app.installing")
    if staging.exists():
        # 因为这是本脚本上次中断留下的固定命名暂存副本，不承载用户数据，所以直接清掉重来。
        execute(["rm", "-rf", str(staging)])
    execute(["ditto", str(src), str(staging)])
    backup = None
    if APP_PATH.exists():
        backup = backup_path(old)
        backup.parent.mkdir(exist_ok=True)
        execute(["mv", str(APP_PATH), str(backup)])
        print(f"旧版已备份到 {backup}")
    if APP_PATH.exists():
        raise OpsError(f"{APP_PATH} 仍然存在，停止以免把新包挪进旧包目录")
    try:
        execute(["mv", str(staging), str(APP_PATH)])
    except OpsError:
        if backup is not None:
            execute(["mv", str(backup), str(APP_PATH)])
        raise
    return backup


def cmd_install(args: argparse.Namespace) -> int:
    repo, ref = repo_slug(), args.ref
    if ref.startswith("-") or not re.fullmatch(r"[A-Za-z0-9._/-]+", ref):
        raise OpsError(f"分支名不合法：{ref!r}")
    print(f"$ git fetch {REMOTE} {ref}   # 只更新远程跟踪引用", flush=True)
    fetched = run(["git", "fetch", REMOTE, ref], check=False).returncode == 0
    head = rev(f"refs/heads/{ref}")
    remote = rev(f"refs/remotes/{REMOTE}/{ref}") if fetched else None
    wt = worktrees().get(ref)
    blockers: list[str] = []
    notes: list[str] = [] if fetched else [f"{REMOTE} 上没有 {ref}（或 fetch 失败），按本地分支构建"]
    if head is None:
        blockers.append(f"本地没有 {ref} 分支")
    if wt is None:
        blockers.append(f"没有工作区检出 {ref}：先在主工作区切到 {ref}，或 git worktree add <目录> {ref}")
    if not args.no_build:
        more_blockers, more_notes = build_checks(ref, head, remote, wt)
        blockers += more_blockers
        notes += more_notes
    if app_running():
        notes.append(
            "Plume 正在运行：直接覆盖，不结束进程，重开 Plume 后才是新版"
            if args.while_running
            else "Plume 正在运行：覆盖前要请用户先退出（脚本不会结束进程，可以先构建）"
        )

    goarch = run(["go", "env", "GOARCH"]).stdout.strip()
    artifact = (wt or Path("<工作区>")) / "build" / f"darwin-{goarch}" / "Plume.app"
    installed = inspect_app(APP_PATH, repo)
    release = latest_release(repo)
    built = inspect_app(artifact, repo) if wt else None
    ref_version = json.loads(git("show", f"{head}:mygo.json"))["version"] if head else "?"

    print("\n== 现状 ==")
    print(f"  目标       {ref} @ {short(head)}（mygo.json {ref_version}）")
    print(f"  构建工作区 {wt or '无'}")
    if installed:
        print(f"  已装       {installed.version}（{short(installed.revision)}），在线更新：{'支持' if installed.ota else '不支持'}")
    else:
        print("  已装       无")
    print(f"  GitHub     最新正式版 {release[0]}（{short(release[1])}）" if release else "  GitHub     查不到最新正式版")
    if built:
        print(f"  已有产物   {built.version}（{short(built.revision)}）{'，可直接 --no-build 安装' if built.revision == head else '，不是目标提交'}")
    print_section("建议", [ota_advice(installed, release, ref, head)] if head else [])
    print_section("提示", notes)
    print_section("阻断", blockers, "✗ ")

    staging = APP_PATH.with_name(".Plume.app.installing")
    steps = [] if args.no_build else [f"make -C {shlex.quote(str(wt or '<工作区>'))} build   # 产物 {artifact}"]
    steps.append(f"（核对产物 vcs.revision = {short(head)}{'' if args.while_running else '，并确认 Plume 已退出'}）")
    if staging.exists():
        steps.append(f"rm -rf {staging}   # 清掉上次中断留下的暂存副本")
    steps.append(shlex.join(["ditto", str(artifact), str(staging)]))
    if APP_PATH.exists():
        steps.append(f"{shlex.join(['mv', str(APP_PATH), str(backup_path(installed))])}   # 旧版备份，可移回")
    steps.append(shlex.join(["mv", str(staging), str(APP_PATH)]))
    steps.append(shlex.join(["codesign", "--verify", "--deep", "--strict", str(APP_PATH)]))
    print("\n== 计划命令 ==")
    for i, step in enumerate(steps, 1):
        print(f"  {i}. {step}")
    if blockers or not args.apply:
        return preview_footer(blockers)

    print("\n== 执行 ==")
    if not args.no_build:
        execute(["make", "-C", str(wt), "build"], stream=True)
        if changes := tracked_changes(wt):
            print(f"注意：构建改动了 {len(changes)} 个已跟踪文件（多半是 optimize-assets），装完让用户决定是否提交：")
            print("\n".join(f"  {line}" for line in changes[:LOG_LIMIT]))
    built = inspect_app(artifact, repo)
    if built is None:
        raise OpsError(f"没找到构建产物 {artifact}")
    if built.revision != head:
        raise OpsError(f"产物来自 {short(built.revision)}，不是 {ref} 的 {short(head)}：去掉 --no-build 重新构建")
    # 因为替换走的是改名，运行中的进程仍持有旧文件，用户同意后可以不等退出；新版要重开才生效。
    running = app_running()
    if running and not args.while_running:
        print("\nPlume 正在运行（含它的插件进程），不擅自结束。下一步：")
        print("  请用户退出 Plume 后执行 python3 .agents/skills/plume-release-ops/scripts/release_ops.py install --apply --no-build" + ("" if ref == "main" else f" --ref {ref}"))
        return EXIT_PAUSED
    backup = replace_app(artifact, installed)
    execute(["codesign", "--verify", "--deep", "--strict", str(APP_PATH)])
    after = inspect_app(APP_PATH, repo)
    print(f"\n完成：{APP_PATH} 现为 {after.version}（{short(after.revision)}）。")
    if running:
        print("Plume 还开着，跑的仍是旧版：重开后生效。")
    if backup:
        print(f"旧版在 {backup}（临时目录，系统会定期清理）；要回滚就把新版移走再把它移回来。")
    return EXIT_OK


# ---------- release ----------


def cmd_release(args: argparse.Namespace) -> int:
    repo = repo_slug()
    fetch("main")
    head, local = rev(f"refs/remotes/{REMOTE}/main"), rev("refs/heads/main")
    if head is None:
        raise OpsError(f"没有 {REMOTE}/main")
    version = json.loads(git("show", f"{head}:mygo.json"))["version"]
    tag = f"v{version}"
    blockers: list[str] = []
    notes: list[str] = []
    if local and local != head:
        if is_ancestor(head, local):
            notes.append(f"本地 main 有 {count(f'{head}..{local}')} 个未推送提交，不在这次发版里；要带上先跑 sync")
        elif not is_ancestor(local, head):
            notes.append(f"本地 main 与 {REMOTE}/main 分叉；发版只用 {REMOTE}/main")
    published = run(["gh", "release", "view", tag, "--repo", repo, "--json", "url"], check=False)
    if published.returncode == 0:
        blockers.append(f"{tag} 已经发布（{json.loads(published.stdout)['url']}）：发新版要先在 main 上升 mygo.json 版本并补更新日志")
    elif "not found" not in published.stderr.lower():
        blockers.append(f"查不了 GitHub Release：{published.stderr.strip()}")
    elif tag_sha := remote_tag_commit(tag):
        # 因为 dispatch 发布时会直接复用已存在的同名 tag，指向别的提交就会让 Release 和构建代码对不上。
        if tag_sha != head:
            blockers.append(f"远程已有 {tag}，但指向 {short(tag_sha)} 而不是 {REMOTE}/main {short(head)}：要人工处理")
        else:
            notes.append(f"远程已有 {tag} 且指向 {REMOTE}/main（多半是之前推 tag 的发版没发出来），这次复用它补发")
    if run(["git", "grep", "-q", "-F", f'"{version}":', head, "--", RELEASE_NOTES_FILE], check=False).returncode != 0:
        notes.append(f"{RELEASE_NOTES_FILE} 里没有 {version} 的更新日志，Release 说明会退化成提交列表")
    runs = gh_json("run", "list", "--repo", repo, "--workflow", RELEASE_WORKFLOW, "--limit", "10", "--json", "status,url")
    if active := [r["url"] for r in runs if r["status"] != "completed"]:
        blockers.append(f"已有发版在跑：{active[0]}")
    ci = gh_json("run", "list", "--repo", repo, "--commit", head, "--limit", "10", "--json", "workflowName,status,conclusion")

    print("\n== 现状 ==")
    print(f"  发版提交 {REMOTE}/main @ {short(head)} {git('log', '-1', '--format=%s', head)}")
    print(f"  版本     {tag}（来自 mygo.json）")
    for r in ci:
        print(f"  Actions  {r['workflowName']}：{r['conclusion'] or r['status']}")
    if not ci:
        print("  Actions  这个提交上没有运行记录")
    if args.skip_verify and not any(r["workflowName"] == "CI" and r["conclusion"] == "success" for r in ci):
        notes.append("要跳过 CI 全量 verify，但这个提交没有成功的 CI 记录：确认前务必告诉用户")
    print_section("提示", notes)
    print_section("阻断", blockers, "✗ ")

    cmd = ["gh", "workflow", "run", RELEASE_WORKFLOW, "--repo", repo, "--ref", "main",
           "-f", f"version={tag}",
           "-f", f"platforms={args.platforms}",
           "-f", f"skip_verify={'true' if args.skip_verify else 'false'}",
           "-f", "publish_release=true",
           "-f", f"stable_release={'false' if args.preview else 'true'}"]
    kind = "预发布 Pre-release" if args.preview else "正式版 Latest"
    verify = "跳过 CI 全量 verify" if args.skip_verify else "跑 CI 全量 verify（失败就不发布）"
    print("\n== 计划命令 ==")
    print(f"  {shlex.join(cmd)}")
    print(f"  # {kind}；{verify}；平台 {args.platforms}")
    if blockers or not args.apply:
        return preview_footer(blockers)

    print("\n== 执行 ==")
    proc = execute(cmd)
    found = re.search(r"/actions/runs/(\d+)", proc.stdout + proc.stderr)
    if not found:
        print(f"\n已触发，但没拿到运行链接：gh run list --repo {repo} --workflow {RELEASE_WORKFLOW} --limit 3")
        return EXIT_OK
    run_id = found.group(1)
    info = gh_json("run", "view", run_id, "--repo", repo, "--json", "headSha,url")
    if info["headSha"] != head:
        print(f"注意：这次发版跑在 {short(info['headSha'])}，不是预检时的 {short(head)}（期间 main 有新推送）")
    print(f"\n已触发：{info['url']}")
    print(f"等结果（一条命令挂着，别反复查）：gh run watch {run_id} --repo {repo} --exit-status --compact --interval 60")
    print(f"发完核对：gh release view {tag} --repo {repo}")
    return EXIT_OK


# ---------- 入口 ----------


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="Plume 分支同步、本地覆盖安装与 GitHub 发版（默认只预演）")
    sub = parser.add_subparsers(dest="command", required=True)
    sync = sub.add_parser("sync", help="本地 dev、main 与 origin 对齐并互相包含全部提交")
    sync.add_argument("--apply", action="store_true", help="执行计划（本地快进、无冲突合并、推送）")
    sync.add_argument("--verified", action="store_true", help="推送内容已在对齐后的提交上跑过 make check 与 make merge-parity")
    install = sub.add_parser("install", help="构建并覆盖 /Applications/Plume.app")
    install.add_argument("--ref", default="main", help="要构建的分支（默认 main）")
    install.add_argument("--apply", action="store_true", help="执行构建与覆盖安装")
    install.add_argument("--no-build", action="store_true", help="跳过构建，安装已有产物（会核对产物提交）")
    install.add_argument("--while-running", action="store_true", help="Plume 开着也直接覆盖，不结束进程，重开后生效（须用户明确同意）")
    release = sub.add_parser("release", help="基于 origin/main 触发 GitHub 发版")
    release.add_argument("--apply", action="store_true", help="触发 release.yml")
    release.add_argument("--preview", action="store_true", help="发预发布（默认正式版 Latest）")
    release.add_argument("--skip-verify", action="store_true", help="跳过 CI 全量 verify（须用户明确同意）")
    release.add_argument("--platforms", default="all", help="release.yml 的 platforms 选项（默认 all）")
    return parser


def main() -> int:
    args = build_parser().parse_args()
    handler = {"sync": cmd_sync, "install": cmd_install, "release": cmd_release}[args.command]
    try:
        return handler(args)
    except OpsError as exc:
        print(f"\n出错：{exc}", file=sys.stderr)
        return EXIT_ERROR


if __name__ == "__main__":
    sys.exit(main())
