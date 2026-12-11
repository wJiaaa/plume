#!/usr/bin/env python3
"""Plume 云舟任务收尾辅助脚本。

将云舟任务收尾串成确定性闭环（不在云舟登记 Git 提交）：
1. 读取目标任务详情，防误关（存在未完成子任务 / 已完成任务拦截）；
2. 按需勾选任务下全部未完成 Todo（--complete-all-todos）；
3. 通过 stdin 发布简短人话完成评论；
4. 停止运行态并使用 --confirm-completion 标记任务完成（除非指定 --no-close）；
5. 回读任务详情校验写入结果并输出简洁摘要。
"""

from __future__ import annotations

import argparse
import json
import os
import subprocess
import sys
from pathlib import Path
from typing import Any

FLOWS_PROFILE = "plume"


def run_flows(
    args: list[str],
    *,
    input_text: str | None = None,
) -> dict[str, Any]:
    env = os.environ.copy()
    env["FLOWS_CLI_PROFILE"] = FLOWS_PROFILE
    proc = subprocess.run(
        ["flows-cli", *args, "--json"],
        input=input_text,
        text=True,
        capture_output=True,
        env=env,
        check=False,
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


def load_comment(args: argparse.Namespace) -> str:
    if args.comment_file:
        text = Path(args.comment_file).read_text(encoding="utf-8")
    elif args.comment_stdin:
        text = sys.stdin.read()
    else:
        raise RuntimeError("必须通过 --comment-file 或 --comment-stdin 提供完成评论正文")
    text = text.strip()
    if len(text) < 10:
        raise RuntimeError("完成评论正文过短（少于 10 个字符），请用 1–3 句人话简短说清怎么解决的")
    return text


def ship_single_task(
    task_id: int,
    comment_text: str,
    args: argparse.Namespace,
) -> dict[str, Any]:
    detail = run_flows(["task", "get", "--task-id", str(task_id)])["data"]
    task = detail["task"]
    title = task.get("title", "")
    already_completed = bool(task.get("completedAt"))

    if already_completed and not args.allow_already_completed:
        raise RuntimeError(
            f"任务 #{task_id}（{title}）已处于完成状态；如确需补评，请附加 --allow-already-completed"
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
    plan.append(f"发布完成评论（{len(comment_text)} 字符）")
    if will_close:
        plan.append("停止运行态并标记已完成（--confirm-completion）")
    elif task.get("runningById") and args.stop_running:
        plan.append("停止运行态（保留任务未完成）")

    if args.dry_run:
        return {
            "taskId": task_id,
            "title": title,
            "dryRun": True,
            "openTodos": len(open_todos),
            "openSubtasks": len(open_subtasks),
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

    # 2. 发布完成评论
    comment_cmd = ["task", "comment", "add", "--task-id", str(task_id), "--stdin"]
    for uid in args.mention_user_id or []:
        comment_cmd.extend(["--mention-user-id", uid])
    comment_res = run_flows(comment_cmd, input_text=comment_text)
    comment_id = (comment_res.get("data") or {}).get("comment", {}).get("id")
    executed.append(f"comment={comment_id or 'added'}")

    # 3. 停止运行态并按需关闭任务
    if will_close:
        run_flows([
            "task", "update",
            "--task-id", str(task_id),
            "--running", "false",
            "--completed", "true",
            "--confirm-completion",
        ])
        executed.append("closed=true")
    elif args.stop_running and task.get("runningById"):
        run_flows(["task", "update", "--task-id", str(task_id), "--running", "false"])
        executed.append("running=false")

    # 4. 回读核验最终线上状态
    verified = run_flows(["task", "get", "--task-id", str(task_id)])["data"]
    v_task = verified["task"]
    v_normal_comments = [c for c in (verified.get("comments") or []) if c.get("kind") == "comment"]

    close_verified = (not will_close) or bool(v_task.get("completedAt"))
    comment_verified = bool(v_normal_comments) and (
        comment_id is None or any(c.get("id") == comment_id for c in v_normal_comments)
    )

    if not (close_verified and comment_verified):
        raise RuntimeError(
            f"任务 #{task_id} 回读核验未完全通过: comment={comment_verified}, closed={close_verified}"
        )

    return {
        "taskId": task_id,
        "title": v_task.get("title", title),
        "completed": bool(v_task.get("completedAt")),
        "running": bool(v_task.get("runningById")),
        "todoDone": v_task.get("todoDone", 0),
        "todoTotal": v_task.get("todoTotal", 0),
        "commentCount": len(v_normal_comments),
        "executedSteps": executed,
    }


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Plume 云舟任务收尾脚本：勾选 Todo、发布短人话完成评论、关闭任务并回读核验。"
    )
    parser.add_argument(
        "--task-id",
        type=int,
        action="append",
        required=True,
        help="目标云舟任务 ID（可重复传入多个）",
    )
    comment_group = parser.add_mutually_exclusive_group(required=True)
    comment_group.add_argument("--comment-file", help="完成评论文本文件路径")
    comment_group.add_argument("--comment-stdin", action="store_true", help="从标准输入读取完成评论正文")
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
        help="仅发布评论（与按需勾 Todo），不关闭任务",
    )
    parser.add_argument(
        "--stop-running",
        action="store_true",
        help="配合 --no-close 使用时停止运行态",
    )
    parser.add_argument(
        "--allow-already-completed",
        action="store_true",
        help="允许对已完成的任务追加评论",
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
        results = [ship_single_task(tid, comment_text, args) for tid in args.task_id]
        print(json.dumps({"ok": True, "results": results}, ensure_ascii=False, indent=2))
        return 0
    except Exception as exc:  # noqa: BLE001
        print(json.dumps({"ok": False, "error": str(exc)}, ensure_ascii=False, indent=2), file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
