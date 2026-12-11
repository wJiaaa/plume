#!/usr/bin/env python3
"""Plume 云舟任务收尾辅助脚本。

将本地 Git 提交与云舟任务收尾串成确定性闭环：
1. 读取目标任务详情，防误关（存在未完成子任务 / 已完成任务拦截）；
2. 按需勾选任务下全部未完成 Todo（--complete-all-todos）；
3. 自动从 git show 与 origin remote 推导提交元信息并登记到云舟（幂等）；
4. 通过 stdin 发布面向协作者的验收评论；
5. 关闭运行态并标记任务完成（除非指定 --no-close）；
6. 回读任务详情校验写入结果并输出简洁摘要。
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
from pathlib import Path
from typing import Any

FLOWS_PROFILE = "plume"


def run_cmd(
    args: list[str],
    *,
    input_text: str | None = None,
    env_override: dict[str, str] | None = None,
) -> subprocess.CompletedProcess[str]:
    env = os.environ.copy()
    if env_override:
        env.update(env_override)
    return subprocess.run(
        args,
        input=input_text,
        text=True,
        capture_output=True,
        env=env,
        check=False,
    )


def run_flows(
    args: list[str],
    *,
    input_text: str | None = None,
) -> dict[str, Any]:
    cmd = ["flows-cli", *args, "--json"]
    proc = run_cmd(
        cmd,
        input_text=input_text,
        env_override={"FLOWS_CLI_PROFILE": FLOWS_PROFILE},
    )
    stdout = proc.stdout.strip()
    stderr = proc.stderr.strip()
    if proc.returncode != 0:
        detail = stdout or stderr or f"exit code {proc.returncode}"
        raise RuntimeError(f"flows-cli 执行失败 ({' '.join(args)}): {detail}")
    try:
        payload = json.loads(stdout)
    except json.JSONDecodeError as exc:
        raise RuntimeError(f"flows-cli 返回非合法 JSON ({' '.join(args)}): {stdout[:300]}") from exc
    if not isinstance(payload, dict) or not payload.get("ok"):
        err = payload.get("error") if isinstance(payload, dict) else payload
        raise RuntimeError(f"flows-cli 返回失败 ({' '.join(args)}): {err}")
    return payload


def remote_to_web_repo_url(remote_url: str) -> str:
    url = remote_url.strip()
    if url.endswith(".git"):
        url = url[:-4]
    ssh_match = re.match(r"^git@([^:]+):(.+)$", url)
    if ssh_match:
        host, path = ssh_match.group(1), ssh_match.group(2).lstrip("/")
        return f"https://{host}/{path}"
    ssh_proto = re.match(r"^ssh://git@([^/]+)/(.+)$", url)
    if ssh_proto:
        host, path = ssh_proto.group(1), ssh_proto.group(2).lstrip("/")
        return f"https://{host}/{path}"
    if url.startswith("http://") or url.startswith("https://"):
        return url.rstrip("/")
    raise RuntimeError(f"无法从 origin remote 推导提交网页链接: {remote_url}")


def read_git_commit(rev: str) -> dict[str, str]:
    fmt = "%H%x1f%s%x1f%an%x1f%aI"
    proc = run_cmd(["git", "show", "-s", f"--format={fmt}", rev])
    if proc.returncode != 0:
        raise RuntimeError(f"读取 Git 提交失败 ({rev}): {proc.stderr.strip()}")
    parts = proc.stdout.strip().split("\x1f")
    if len(parts) != 4:
        raise RuntimeError(f"解析 Git 提交信息失败 ({rev}): {proc.stdout!r}")
    sha, subject, author, committed_at = parts

    remote_proc = run_cmd(["git", "remote", "get-url", "origin"])
    if remote_proc.returncode != 0:
        raise RuntimeError(f"获取 origin remote 失败: {remote_proc.stderr.strip()}")
    repo_web_url = remote_to_web_repo_url(remote_proc.stdout)
    return {
        "sha": sha,
        "subject": subject,
        "author": author,
        "committed_at": committed_at,
        "url": f"{repo_web_url}/commit/{sha}",
    }


def load_comment(args: argparse.Namespace) -> str:
    if args.comment_file:
        text = Path(args.comment_file).read_text(encoding="utf-8")
    elif args.comment_stdin:
        text = sys.stdin.read()
    else:
        raise RuntimeError("必须通过 --comment-file 或 --comment-stdin 提供验收评论正文")
    text = text.strip()
    if len(text) < 10:
        raise RuntimeError("验收评论正文过短（少于 10 个字符），请写清解决结果、改动范围与验证方式")
    return text


def ship_single_task(
    task_id: int,
    commit_info: dict[str, str] | None,
    comment_text: str,
    args: argparse.Namespace,
) -> dict[str, Any]:
    detail = run_flows(["task", "get", "--task-id", str(task_id)])["data"]
    task = detail["task"]
    title = task.get("title", "")
    already_completed = bool(task.get("completedAt"))

    if already_completed and not args.allow_already_completed:
        raise RuntimeError(
            f"任务 #{task_id}（{title}）已处于完成状态；如确需补评或补登记提交，请附加 --allow-already-completed"
        )

    subtasks = detail.get("subtasks") or []
    open_subtasks = [s for s in subtasks if not s.get("completedAt")]
    will_close = not args.no_close and not already_completed
    if will_close and open_subtasks:
        open_desc = ", ".join(f"#{s['id']} {s.get('title', '')}" for s in open_subtasks[:5])
        raise RuntimeError(
            f"任务 #{task_id} 仍有 {len(open_subtasks)} 个未完成子任务（{open_desc}），拒绝误关父任务；请先关闭子任务或使用 --no-close"
        )

    todos = detail.get("todos") or []
    open_todos = [td for td in todos if not td.get("completed")]

    plan: list[str] = []
    if args.complete_all_todos and open_todos:
        plan.append(f"勾选 {len(open_todos)} 条未完成 Todo")
    if commit_info is not None:
        plan.append(f"登记 Commit {commit_info['sha'][:8]} ({commit_info['subject']})")
    plan.append(f"发布验收评论（{len(comment_text)} 字符）")
    if will_close:
        close_note = "停运行态并标记已完成"
        if args.no_commit and args.confirm_completion:
            close_note += "（无代码提交，带 --confirm-completion）"
        plan.append(close_note)
    elif task.get("runningById") and args.stop_running:
        plan.append("停止运行态（保留任务未完成）")

    if args.dry_run:
        return {
            "taskId": task_id,
            "title": title,
            "dryRun": True,
            "openTodos": len(open_todos),
            "openSubtasks": len(open_subtasks),
            "commit": commit_info,
            "plannedSteps": plan,
        }

    executed: list[str] = []

    # 1. 按需勾选未完成 Todo
    if args.complete_all_todos and open_todos:
        for td in open_todos:
            run_flows([
                "task", "todo", "update",
                "--task-id", str(task_id),
                "--todo-id", str(td["id"]),
                "--completed", "true",
            ])
        executed.append(f"completed_todos={len(open_todos)}")

    # 2. 登记代码提交（幂等）
    if commit_info is not None:
        run_flows([
            "task", "commit", "add",
            "--task-id", str(task_id),
            "--sha", commit_info["sha"],
            "--subject", commit_info["subject"],
            "--url", commit_info["url"],
            "--author", commit_info["author"],
            "--committed-at", commit_info["committed_at"],
        ])
        executed.append(f"commit={commit_info['sha'][:8]}")

    # 3. 发布验收评论
    comment_cmd = ["task", "comment", "add", "--task-id", str(task_id), "--stdin"]
    for uid in args.mention_user_id or []:
        comment_cmd.extend(["--mention-user-id", uid])
    comment_res = run_flows(comment_cmd, input_text=comment_text)
    comment_id = (comment_res.get("data") or {}).get("comment", {}).get("id")
    executed.append(f"comment={comment_id or 'added'}")

    # 4. 停止运行态并按需关闭任务
    if will_close:
        close_cmd = [
            "task", "update",
            "--task-id", str(task_id),
            "--running", "false",
            "--completed", "true",
        ]
        if args.no_commit:
            if not args.confirm_completion:
                raise RuntimeError("使用 --no-commit 关闭任务时必须同时显式传入 --confirm-completion")
            close_cmd.append("--confirm-completion")
        run_flows(close_cmd)
        executed.append("closed=true")
    elif args.stop_running and task.get("runningById"):
        run_flows(["task", "update", "--task-id", str(task_id), "--running", "false"])
        executed.append("running=false")

    # 5. 回读核验最终线上状态
    verified = run_flows(["task", "get", "--task-id", str(task_id)])["data"]
    v_task = verified["task"]
    v_commits = verified.get("commits") or []
    v_normal_comments = [c for c in (verified.get("comments") or []) if c.get("kind") == "comment"]

    commit_verified = True
    if commit_info is not None:
        commit_verified = any(c.get("commitSha") == commit_info["sha"] for c in v_commits)
    close_verified = (not will_close) or bool(v_task.get("completedAt"))
    comment_verified = bool(v_normal_comments) and (
        comment_id is None or any(c.get("id") == comment_id for c in v_normal_comments)
    )

    if not (commit_verified and close_verified and comment_verified):
        raise RuntimeError(
            f"任务 #{task_id} 回读核验未完全通过: "
            f"commit={commit_verified}, comment={comment_verified}, closed={close_verified}"
        )

    return {
        "taskId": task_id,
        "title": v_task.get("title", title),
        "completed": bool(v_task.get("completedAt")),
        "running": bool(v_task.get("runningById")),
        "todoDone": v_task.get("todoDone", 0),
        "todoTotal": v_task.get("todoTotal", 0),
        "commitCount": len(v_commits),
        "commentCount": len(v_normal_comments),
        "executedSteps": executed,
    }


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Plume 云舟任务收尾脚本：自动登记提交、发布验收评论、勾选 Todo、关闭任务并回读核验。"
    )
    parser.add_argument(
        "--task-id",
        type=int,
        action="append",
        required=True,
        help="目标云舟任务 ID（可重复传入多个）",
    )
    parser.add_argument(
        "--commit",
        default="HEAD",
        help="要关联登记的 Git 提交引用（默认 HEAD）",
    )
    parser.add_argument(
        "--no-commit",
        action="store_true",
        help="本次任务无代码提交，跳过 task commit add（关闭时需配合 --confirm-completion）",
    )
    parser.add_argument(
        "--confirm-completion",
        action="store_true",
        help="无代码提交时显式确认关闭任务（传给 flows-cli --confirm-completion）",
    )
    comment_group = parser.add_mutually_exclusive_group(required=True)
    comment_group.add_argument("--comment-file", help="验收评论 Markdown 文件路径")
    comment_group.add_argument("--comment-stdin", action="store_true", help="从标准输入读取验收评论正文")
    parser.add_argument(
        "--mention-user-id",
        action="append",
        help="重名时显式指定评论提及成员 ID（可重复）",
    )
    parser.add_argument(
        "--complete-all-todos",
        action="store_true",
        help="自动勾选任务下全部未完成 Todo",
    )
    parser.add_argument(
        "--no-close",
        action="store_true",
        help="仅同步提交与评论，不关闭任务",
    )
    parser.add_argument(
        "--stop-running",
        action="store_true",
        help="配合 --no-close 使用时停止运行态",
    )
    parser.add_argument(
        "--allow-already-completed",
        action="store_true",
        help="允许对已完成的任务补充登记 Commit 或追加评论",
    )
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="仅读取状态并预览执行计划，不执行任何写入",
    )
    return parser.parse_args(argv)


def main(argv: list[str]) -> int:
    args = parse_args(argv)
    try:
        comment_text = load_comment(args)
        commit_info = None if args.no_commit else read_git_commit(args.commit)
        results = []
        for tid in args.task_id:
            results.append(ship_single_task(tid, commit_info, comment_text, args))
        print(json.dumps({"ok": True, "results": results}, ensure_ascii=False, indent=2))
        return 0
    except Exception as exc:  # noqa: BLE001
        print(json.dumps({"ok": False, "error": str(exc)}, ensure_ascii=False, indent=2), file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
