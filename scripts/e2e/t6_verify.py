#!/usr/bin/env python3
"""Plume 需求 #011 T6/T7 零干扰隔离后台 `-tags=e2e` 四大核心场景交互验收脚本。

严格遵守红线：
1. 严禁使用 CGEvent、osascript、cliclick、窗口置顶或屏幕截屏；
2. 临时 `-tags=e2e` 二进制仅构建到 `/tmp/`，绝不污染仓库与 `build/`；
3. 隔离数据目录 `PLUME_MYGO_HOME` 位于 `/tmp/`，绝不触碰用户真实 `~/.plume-mygo`；
4. 主窗与弹出副窗均以 `PLUME_E2E_HIDDEN=1` 后台隐藏启动，通过 `MYGO_AUTOMATION` Unix Socket 进程内驱动；
5. 结束或异常时确保进程完全退出并清理 `/tmp/` 临时目录与二进制。
"""

from __future__ import annotations

import hashlib
import json
import os
import shutil
import sqlite3
import struct
import subprocess
import sys
import tempfile
import time
import zlib
from pathlib import Path
from typing import Any, Callable, Optional

from bg_driver import AutomationClient, BackgroundPlumeSession


def make_gradient_png(path: Path, width: int, height: int, c0: tuple[int, int, int], c1: tuple[int, int, int]) -> None:
    """使用纯标准库生成非纯色多彩渐变 PNG（用于灯箱真实渲染校验）。"""
    path.parent.mkdir(parents=True, exist_ok=True)
    raw_rows = bytearray()
    for y in range(height):
        raw_rows.append(0)  # filter type 0
        ty = y / max(1, height - 1)
        for x in range(width):
            tx = x / max(1, width - 1)
            r = int(c0[0] * (1 - tx) + c1[0] * tx)
            g = int(c0[1] * (1 - ty) + c1[1] * ty)
            b = int((c0[2] * (1 - 0.5 * (tx + ty)) + c1[2] * 0.5 * (tx + ty)))
            raw_rows.extend((r & 0xFF, g & 0xFF, b & 0xFF, 255))

    def chunk(tag: bytes, data: bytes) -> bytes:
        crc = zlib.crc32(tag + data) & 0xFFFFFFFF
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", crc)

    ihdr = struct.pack(">IIBBBBB", width, height, 8, 6, 0, 0, 0)
    idat = zlib.compress(bytes(raw_rows), level=6)
    png = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", ihdr) + chunk(b"IDAT", idat) + chunk(b"IEND", b"")
    path.write_bytes(png)


def verify_png(path: Path) -> dict[str, Any]:
    """校验 PNG 魔数头、解析 IHDR 分辨率并解压采样核验非纯黑非纯白真实像素。"""
    data = path.read_bytes()
    if not data.startswith(b"\x89PNG\r\n\x1a\n"):
        raise AssertionError(f"{path.name}: invalid PNG signature")
    pos = 8
    width = height = bit_depth = color_type = 0
    idat_parts: list[bytes] = []
    while pos + 8 <= len(data):
        length, tag = struct.unpack(">I4s", data[pos : pos + 8])
        chunk_data = data[pos + 8 : pos + 8 + length]
        pos += 12 + length
        if tag == b"IHDR":
            width, height, bit_depth, color_type = struct.unpack(">IIBB", chunk_data[:10])
        elif tag == b"IDAT":
            idat_parts.append(chunk_data)
        elif tag == b"IEND":
            break
    if width <= 0 or height <= 0:
        raise AssertionError(f"{path.name}: invalid PNG dimensions {width}x{height}")
    bpp = {2: 3, 6: 4, 0: 1, 4: 2}.get(color_type, 4)
    if bit_depth != 8:
        raise AssertionError(f"{path.name}: unsupported bit depth {bit_depth}")
    raw = zlib.decompress(b"".join(idat_parts))
    stride = width * bpp
    # 完整按 PNG 规范还原行滤波以采样真实 RGB 亮度分布
    prev = bytearray(stride)
    lumas: list[int] = []
    distinct_buckets: set[tuple[int, int, int]] = set()
    step_y = max(1, height // 64)
    step_x = max(1, width // 64)
    offset = 0
    for y in range(height):
        flt = raw[offset]
        offset += 1
        row = bytearray(raw[offset : offset + stride])
        offset += stride
        if flt == 1:  # Sub
            for i in range(bpp, stride):
                row[i] = (row[i] + row[i - bpp]) & 0xFF
        elif flt == 2:  # Up
            for i in range(stride):
                row[i] = (row[i] + prev[i]) & 0xFF
        elif flt == 3:  # Average
            for i in range(stride):
                a = row[i - bpp] if i >= bpp else 0
                row[i] = (row[i] + ((a + prev[i]) >> 1)) & 0xFF
        elif flt == 4:  # Paeth
            for i in range(stride):
                a = row[i - bpp] if i >= bpp else 0
                b = prev[i]
                c = prev[i - bpp] if i >= bpp else 0
                p = a + b - c
                pa, pb, pc = abs(p - a), abs(p - b), abs(p - c)
                pr = a if (pa <= pb and pa <= pc) else (b if pb <= pc else c)
                row[i] = (row[i] + pr) & 0xFF
        prev = row
        if y % step_y == 0:
            for x in range(0, width, step_x):
                idx = x * bpp
                r = row[idx]
                g = row[idx + 1] if bpp >= 3 else r
                b = row[idx + 2] if bpp >= 3 else r
                luma = (77 * r + 150 * g + 29 * b) >> 8
                lumas.append(luma)
                distinct_buckets.add((r >> 4, g >> 4, b >> 4))

    min_luma = min(lumas) if lumas else 0
    max_luma = max(lumas) if lumas else 0
    mean_luma = round(sum(lumas) / max(1, len(lumas)), 1)
    if max_luma <= 2:
        raise AssertionError(f"{path.name}: frame appears solid black (max_luma={max_luma})")
    if min_luma >= 253:
        raise AssertionError(f"{path.name}: frame appears solid white (min_luma={min_luma})")
    if len(distinct_buckets) < 2:
        raise AssertionError(f"{path.name}: frame appears uniform single color (buckets={len(distinct_buckets)})")

    return {
        "file": path.name,
        "width": width,
        "height": height,
        "bytes": len(data),
        "sha256": hashlib.sha256(data).hexdigest()[:16],
        "luma_range": [min_luma, max_luma],
        "mean_luma": mean_luma,
        "color_buckets": len(distinct_buckets),
    }


def wait_for(desc: str, timeout_s: float, fn: Callable[[], Any], interval: float = 0.08) -> Any:
    deadline = time.monotonic() + timeout_s
    last_val = None
    while time.monotonic() < deadline:
        last_val = fn()
        if last_val:
            return last_val
        time.sleep(interval)
    raise AssertionError(f"timeout waiting for {desc} (last={last_val!r})")


def visible_labels(cli: AutomationClient, window: int) -> list[str]:
    nodes = cli.tree(window).get("nodes") or []
    out: list[str] = []
    for n in nodes:
        lbl = (n.get("label") or "").strip()
        if lbl:
            out.append(lbl)
    return out


def click_node(cli: AutomationClient, window: int, node: dict[str, Any]) -> None:
    """优先走中心坐标点击（对带自定义 OnClick/OnPress 的节点最稳定），回退 act press。"""
    b = node.get("bounds") or {}
    if float(b.get("width", 0)) > 0 and float(b.get("height", 0)) > 0:
        cx, cy = cli.center(node)
        cli.move(cx, cy, window=window)
        cli.click(cx, cy, window=window)
    else:
        cli.act("press", window=window, node_id=str(node["id"]))
    cli.idle(timeout_ms=1500, window=window)


def find_node_any(
    cli: AutomationClient,
    window: int,
    *,
    keys: tuple[str, ...] = (),
    labels: tuple[str, ...] = (),
    contains: tuple[str, ...] = (),
    role: Optional[str] = None,
    prefer_roles: tuple[str, ...] = (),
) -> Optional[dict[str, Any]]:
    nodes = cli.tree(window).get("nodes") or []
    matches: list[dict[str, Any]] = []
    for n in nodes:
        if role is not None and n.get("role") != role:
            continue
        k = n.get("key") or ""
        lbl = (n.get("label") or "").strip()
        if keys and k in keys:
            matches.append(n)
            continue
        if labels and lbl in labels:
            matches.append(n)
            continue
        if contains and any(sub in lbl for sub in contains):
            matches.append(n)
    if not matches:
        return None
    # 优先选精确 key/label 命中、期望角色，以及面积最小的最内层具体控件，避免误点外层 RoleGroup 容器。
    def _rank(n: dict[str, Any]) -> tuple[int, int, int, float]:
        k = n.get("key") or ""
        lbl = (n.get("label") or "").strip()
        r = n.get("role") or ""
        b = n.get("bounds") or {}
        area = float(b.get("width", 0)) * float(b.get("height", 0))
        exact_k = 0 if (keys and k in keys) else 1
        exact_l = 0 if (labels and lbl in labels) else 1
        pref_r = 0 if (prefer_roles and r in prefer_roles) else (1 if r != "group" else 2)
        return (exact_k, exact_l, pref_r, area if area > 0 else 1e12)
    matches.sort(key=_rank)
    return matches[0]


def build_temp_e2e_binary(repo_root: Path, out_dir: Path) -> Path:
    res_dir = repo_root / "build" / "darwin-arm64" / "Plume.app" / "Contents" / "Resources"
    dylibs = sorted(res_dir.glob("lib*.dylib")) if res_dir.is_dir() else []
    env = os.environ.copy()
    env["GOWORK"] = "off"
    out_bin = out_dir / "plume-e2e"
    subprocess.run(
        [sys.executable, "scripts/build/mygo_locale.py", "go", "build", "-tags=e2e", "-o", str(out_bin), "."],
        cwd=str(repo_root),
        env=env,
        check=True,
    )
    for lib in dylibs:
        dst = out_dir / lib.name
        if not dst.exists():
            os.symlink(lib, dst)
    return out_bin


def seed_session_with_images(home_dir: Path, ws_dir: Path) -> tuple[str, str]:
    """向 Plume 已初始化的 schema v5 sessions.db 预置一条含本地生成 PNG 图片的会话。"""
    img1 = ws_dir / "e2e-sample.png"
    img2 = ws_dir / "e2e-second.png"
    make_gradient_png(img1, 320, 200, (48, 128, 240), (240, 120, 64))
    make_gradient_png(img2, 240, 180, (40, 190, 130), (140, 90, 230))

    db_path = home_dir / "sessions" / "sessions.db"
    if not db_path.is_file():
        raise FileNotFoundError(f"expected Plume to initialize {db_path}")

    sid = "e2e-t6-sess-001"
    title = "T6 E2E 隔离验收会话"
    now_ms = int(time.time() * 1000)
    summary = {
        "id": sid,
        "title": title,
        "titleEdited": True,
        "cwd": str(ws_dir),
        "messageCount": 2,
        "createdAt": now_ms - 60_000,
        "updatedAt": now_ms - 10_000,
    }
    rec0 = {
        "role": "user",
        "content": [{"type": "text", "text": "请展示本轮隔离测试图片附件"}],
        "timestamp": now_ms - 50_000,
    }
    rec1 = {
        "role": "assistant",
        "content": [
            {
                "type": "text",
                "text": "测试结果如下：\n\n![E2E测试样图甲](e2e-sample.png)\n\n![E2E测试样图乙](e2e-second.png)",
            }
        ],
        "stopReason": "done",
        "timestamp": now_ms - 40_000,
    }
    con = sqlite3.connect(str(db_path))
    try:
        con.execute("PRAGMA foreign_keys = ON")
        con.execute(
            "INSERT OR REPLACE INTO sessions (id, updated_at, summary, context, parent_id) VALUES (?, ?, ?, NULL, '')",
            (sid, now_ms - 10_000, json.dumps(summary, ensure_ascii=False)),
        )
        con.execute("DELETE FROM records WHERE session_id = ?", (sid,))
        con.execute(
            "INSERT INTO records (session_id, seq, body) VALUES (?, 0, ?)",
            (sid, json.dumps(rec0, ensure_ascii=False)),
        )
        con.execute(
            "INSERT INTO records (session_id, seq, body) VALUES (?, 1, ?)",
            (sid, json.dumps(rec1, ensure_ascii=False)),
        )
        con.commit()
    finally:
        con.close()
    return sid, title


def run_all_scenarios(binary: Optional[Path] = None) -> dict[str, Any]:
    repo_root = Path(__file__).resolve().parents[2]
    root_tmp = Path(tempfile.mkdtemp(prefix="plume-e2e-t6-", dir="/tmp"))
    bin_dir = root_tmp / "bin"
    home_dir = root_tmp / "home"
    ws_dir = root_tmp / "ws"
    shots_dir = root_tmp / "shots"
    for d in (bin_dir, home_dir, ws_dir, shots_dir):
        d.mkdir(parents=True, exist_ok=True)

    report: dict[str, Any] = {"tmp_root": str(root_tmp), "scenarios": {}, "frames": []}

    def snap(cli: AutomationClient, wid: int, name: str) -> dict[str, Any]:
        p = shots_dir / f"{name}.png"
        cli.capture(p, window=wid)
        st = verify_png(p)
        st["window_id"] = wid
        report["frames"].append(st)
        print(f"  [frame] {name}.png win={wid} {st['width']}x{st['height']} sha={st['sha256']} luma={st['luma_range']} mean={st['mean_luma']} buckets={st['color_buckets']}", flush=True)
        return st

    try:
        if binary is not None and binary.is_file():
            exe = binary.resolve()
            print(f"[setup] reusing -tags=e2e binary: {exe}", flush=True)
        else:
            print(f"[setup] building temp -tags=e2e binary into {bin_dir}", flush=True)
            exe = build_temp_e2e_binary(repo_root, bin_dir)

        # 写初始隔离偏好（跳过欢迎引导，显式浅色）
        (home_dir / "preferences.json").write_text(
            json.dumps({"onboardingCompleted": True, "onboardingVersion": 99, "theme": "light"}, indent=2),
            encoding="utf-8",
        )

        # 首次静默隐藏启动 1 次以初始化 schema v5 sessions.db
        print(f"[setup] initializing schema v5 DB under {home_dir}", flush=True)
        with BackgroundPlumeSession(repo_root, binary=exe, home_dir=home_dir, hidden=True) as init_sess:
            assert init_sess.client is not None
            init_sess.client.idle(timeout_ms=2000, window=init_sess.window_id)
        sid, sess_title = seed_session_with_images(home_dir, ws_dir)
        print(f"[setup] seeded session {sid} ({sess_title}) with 2 gradient PNGs", flush=True)

        # === 主交互会话（覆盖场景 1、2、3 与场景 4 写入）===
        with BackgroundPlumeSession(repo_root, binary=exe, home_dir=home_dir, hidden=True) as sess:
            assert sess.client is not None
            cli = sess.client
            wins0 = cli.windows()
            main_wid = sess.window_id
            print(f"[run1] windows={wins0}", flush=True)
            assert len(wins0) == 1, f"expected 1 main window, got {wins0}"
            assert not wins0[0].get("visible", True), f"main window must be hidden, got {wins0[0]}"

            f_init = snap(cli, main_wid, "01_main_initial")

            # 点击预置会话进入对话
            sess_node = wait_for(
                "seeded session row in sidebar",
                6.0,
                lambda: find_node_any(cli, main_wid, contains=(sess_title,)),
            )
            click_node(cli, main_wid, sess_node)
            wait_for(
                "seeded message text visible",
                6.0,
                lambda: find_node_any(cli, main_wid, contains=("请展示本轮隔离测试图片附件",)),
            )

            # ---- 场景 1：主窗 + 弹出窗 & Toast ----
            print("[S1] 主窗 + 独立会话弹出窗 & Toast 实测", flush=True)
            s1: dict[str, Any] = {"main_window_id": main_wid}

            # 1a. 主窗打开顶栏「会话操作」菜单触发 Toast（复制会话 ID）
            before_toast_labels = visible_labels(cli, main_wid)
            act_btn = wait_for(
                "main session actions button",
                5.0,
                lambda: find_node_any(cli, main_wid, labels=("会话操作", "Session actions")),
            )
            click_node(cli, main_wid, act_btn)
            copy_id_item = wait_for(
                "copy session id menu item",
                5.0,
                lambda: find_node_any(cli, main_wid, keys=("smenu-copy-id",), labels=("复制会话 ID", "Copy session ID")),
            )
            click_node(cli, main_wid, copy_id_item)
            main_toast_node = wait_for(
                "main window copy-id toast visible",
                5.0,
                lambda: find_node_any(cli, main_wid, contains=("已复制会话 ID", "Session ID copied")),
            )
            s1["main_toast_before_present"] = any("已复制会话 ID" in x or "Session ID copied" in x for x in before_toast_labels)
            s1["main_toast_text"] = main_toast_node.get("label")
            snap(cli, main_wid, "02_main_toast")

            # 再触发第二条 Toast（复制工作目录）验证 Toast 更新，然后关闭 Toast 验证消失
            act_btn = wait_for(
                "main session actions button (2nd toast)",
                5.0,
                lambda: find_node_any(cli, main_wid, labels=("会话操作", "Session actions")),
            )
            click_node(cli, main_wid, act_btn)
            copy_cwd_item = wait_for(
                "copy cwd menu item",
                5.0,
                lambda: find_node_any(cli, main_wid, keys=("smenu-copy-cwd",), labels=("复制工作目录", "Copy working directory", "复制目录")),
            )
            click_node(cli, main_wid, copy_cwd_item)
            toast2_node = wait_for(
                "second toast visible",
                5.0,
                lambda: find_node_any(cli, main_wid, contains=("已复制工作目录", "Working directory copied", "已复制目录")),
            )
            s1["main_toast_updated_text"] = toast2_node.get("label")
            # 尝试点击 Toast 关闭按钮验证消失，或等待自动消失
            close_toast_btns = [
                n for n in (cli.tree(main_wid).get("nodes") or [])
                if (n.get("label") or "").strip() in ("关闭提示", "Dismiss", "关闭") and float((n.get("bounds") or {}).get("y", 999)) < 180
            ]
            for btn in close_toast_btns:
                click_node(cli, main_wid, btn)
            wait_for(
                "main toast dismissed",
                8.0,
                lambda: find_node_any(cli, main_wid, contains=("已复制工作目录", "Working directory copied", "已复制目录")) is None,
                interval=0.15,
            )
            s1["main_toast_dismissed"] = True

            # 1b. 通过顶栏「会话操作」→「打开方式」→「在新窗口中打开」打开独立会话弹出窗（隐藏）
            act_btn = wait_for(
                "main session actions button for popout",
                5.0,
                lambda: find_node_any(cli, main_wid, labels=("会话操作", "Session actions")),
            )
            click_node(cli, main_wid, act_btn)
            open_in_item = wait_for(
                "open-in submenu trigger",
                5.0,
                lambda: find_node_any(cli, main_wid, contains=("打开方式", "Open in")),
            )
            cx, cy = cli.center(open_in_item)
            cli.move(cx, cy, window=main_wid)
            cli.click(cx, cy, window=main_wid)
            cli.idle(timeout_ms=1500, window=main_wid)
            new_win_item = wait_for(
                "open in new window menu item",
                5.0,
                lambda: find_node_any(cli, main_wid, keys=("smenu-open-window",), contains=("新窗口", "New window")),
            )
            click_node(cli, main_wid, new_win_item)

            def _poll_two_windows() -> Optional[list[dict[str, Any]]]:
                ws = cli.windows()
                return ws if len(ws) >= 2 else None

            wins_after_pop = wait_for("popout window opened", 6.0, _poll_two_windows)
            pop_wins = [w for w in wins_after_pop if int(w["id"]) != main_wid]
            pop_wid = int(pop_wins[0]["id"])
            assert not pop_wins[0].get("visible", True), f"popout window must also stay hidden! got {pop_wins[0]}"
            s1["popout_window_id"] = pop_wid
            s1["popout_visible"] = pop_wins[0].get("visible")
            cli.idle(timeout_ms=2000, window=pop_wid)

            pop_msg = wait_for(
                "popout window seeded message visible",
                6.0,
                lambda: find_node_any(cli, pop_wid, contains=("请展示本轮隔离测试图片附件",)),
            )
            s1["popout_message_text"] = pop_msg.get("label")
            snap(cli, pop_wid, "03_popout_window")

            # 在弹出副窗按副窗 ID 触发 Toast（复制会话 ID 或关闭副窗测试）
            pop_act_btn = find_node_any(cli, pop_wid, labels=("会话操作", "Session actions"))
            if pop_act_btn is not None:
                click_node(cli, pop_wid, pop_act_btn)
                pop_copy_id = wait_for(
                    "popout copy-id menu item",
                    5.0,
                    lambda: find_node_any(cli, pop_wid, keys=("smenu-copy-id",), labels=("复制会话 ID", "Copy session ID")),
                )
                click_node(cli, pop_wid, pop_copy_id)
                # 注意：在隐藏模式下副窗未获 OS 焦点，PushToast 可能按聚焦状态投递到副窗或主窗，两者都实测记录！
                pop_toast = wait_for(
                    "toast after popout copy-id",
                    5.0,
                    lambda: (
                        ("popout", n) if (n := find_node_any(cli, pop_wid, contains=("已复制会话 ID", "Session ID copied"))) else
                        (("main", n) if (n := find_node_any(cli, main_wid, contains=("已复制会话 ID", "Session ID copied"))) else None)
                    ),
                )
                s1["popout_action_toast_target_window"] = pop_toast[0]
                s1["popout_action_toast_text"] = pop_toast[1].get("label")
                snap(cli, pop_wid if pop_toast[0] == "popout" else main_wid, "04_popout_toast")
            else:
                s1["popout_action_note"] = "popout window has no top-bar session actions button; inspecting popout nodes"
                s1["popout_sample_labels"] = visible_labels(cli, pop_wid)[:20]

            report["scenarios"]["S1_main_popout_toast"] = s1
            print(f"  [S1 OK] {json.dumps(s1, ensure_ascii=False)}", flush=True)

            # ---- 场景 2：灯箱交互（打开 → 断言节点/抓帧 → Escape 关闭 → 断言卸载）----
            print("[S2] 图片灯箱打开与 Escape 关闭实测", flush=True)
            s2: dict[str, Any] = {"window_id": main_wid}
            assert find_node_any(cli, main_wid, keys=("lightbox-dialog",)) is None, "lightbox must not be open before click"
            f_before_lb = snap(cli, main_wid, "05a_before_lightbox")

            img_node = wait_for(
                "markdown image button E2E测试样图甲",
                8.0,
                lambda: find_node_any(
                    cli, main_wid,
                    labels=("E2E测试样图甲",),
                    contains=("E2E测试样图甲",),
                    prefer_roles=("button", "image"),
                ),
            )
            s2["image_trigger_node"] = {
                "id": img_node.get("id"),
                "key": img_node.get("key"),
                "role": img_node.get("role"),
                "label": img_node.get("label"),
                "bounds": img_node.get("bounds"),
            }
            print(f"  [S2] clicking image node: {s2['image_trigger_node']}", flush=True)
            click_node(cli, main_wid, img_node)

            lb_dialog = wait_for(
                "lightbox dialog visible",
                5.0,
                lambda: find_node_any(cli, main_wid, keys=("lightbox-dialog",), role="dialog"),
            )
            # 等待 260ms 灯箱开场动画稳态完成，再抓取稳态 Metal 帧
            time.sleep(0.35)
            cli.idle(timeout_ms=1500, window=main_wid)
            s2["lightbox_open_label"] = lb_dialog.get("label")
            s2["lightbox_open_role"] = lb_dialog.get("role")
            f_lb_open = snap(cli, main_wid, "05_lightbox_open")
            assert f_lb_open["sha256"] != f_before_lb["sha256"], "lightbox open frame must differ from before frame"

            cli.key("Escape", window=main_wid)
            wait_for(
                "lightbox unmounted after Escape",
                5.0,
                lambda: find_node_any(cli, main_wid, keys=("lightbox-dialog",)) is None,
            )
            # 等待退场暗幕淡出完成，确认恢复原明亮画面
            time.sleep(0.35)
            cli.idle(timeout_ms=1500, window=main_wid)
            f_lb_closed = snap(cli, main_wid, "06_lightbox_closed")
            assert f_lb_closed["sha256"] != f_lb_open["sha256"], "lightbox closed frame must differ from open frame"
            s2["lightbox_closed_by_escape"] = True
            report["scenarios"]["S2_lightbox"] = s2
            print(f"  [S2 OK] {json.dumps(s2, ensure_ascii=False)}", flush=True)

            # ---- 场景 3：中文 → 英文 → 中文 双向切语言 ----
            print("[S3] 中文 → 英文 → 中文 双向切语言实测", flush=True)
            s3: dict[str, Any] = {"window_id": main_wid}
            settings_btn = wait_for(
                "settings button in rail",
                5.0,
                lambda: find_node_any(cli, main_wid, labels=("设置", "Settings"), contains=("设置", "Settings")),
            )
            click_node(cli, main_wid, settings_btn)
            wait_for(
                "settings dialog language section visible",
                5.0,
                lambda: find_node_any(cli, main_wid, labels=("简体中文",)) or find_node_any(cli, main_wid, labels=("English",)),
            )

            # 记录初始选中项，以便测试收尾恢复不污染宿主环境
            init_labels = visible_labels(cli, main_wid)
            started_in_en = ("General" in init_labels and "常规" not in init_labels)
            s3["initial_was_en"] = started_in_en

            # 1) 切至「简体中文」作为明确中文起点
            zh_btn = wait_for("简体中文 button", 5.0, lambda: find_node_any(cli, main_wid, labels=("简体中文",)))
            click_node(cli, main_wid, zh_btn)
            wait_for(
                "zh-Hans UI labels rendered",
                5.0,
                lambda: find_node_any(cli, main_wid, labels=("外观",)) and find_node_any(cli, main_wid, labels=("常规",)),
            )
            zh_labels_before = [x for x in visible_labels(cli, main_wid) if x in ("常规", "外观", "存储", "模型", "语言", "界面语言")]
            s3["zh_before_labels"] = sorted(set(zh_labels_before))
            f_zh1 = snap(cli, main_wid, "07_locale_zh_before")

            # 2) 切至「English」
            en_btn = wait_for("English button", 5.0, lambda: find_node_any(cli, main_wid, labels=("English",)))
            click_node(cli, main_wid, en_btn)
            wait_for(
                "English UI labels rendered",
                5.0,
                lambda: find_node_any(cli, main_wid, labels=("Appearance",)) and find_node_any(cli, main_wid, labels=("General",)),
            )
            en_labels = [x for x in visible_labels(cli, main_wid) if x in ("General", "Appearance", "Storage", "Models", "Language", "Interface language")]
            s3["en_labels"] = sorted(set(en_labels))
            assert "General" in s3["en_labels"] and "Appearance" in s3["en_labels"], f"English labels missing: {s3['en_labels']}"
            f_en = snap(cli, main_wid, "08_locale_en")
            assert f_en["sha256"] != f_zh1["sha256"], "English frame must differ from Chinese frame"

            # 3) 切回「简体中文」
            zh_btn2 = wait_for("简体中文 button (return)", 5.0, lambda: find_node_any(cli, main_wid, labels=("简体中文",)))
            click_node(cli, main_wid, zh_btn2)
            wait_for(
                "zh-Hans UI labels restored",
                5.0,
                lambda: find_node_any(cli, main_wid, labels=("外观",)) and find_node_any(cli, main_wid, labels=("常规",)),
            )
            zh_labels_after = [x for x in visible_labels(cli, main_wid) if x in ("常规", "外观", "存储", "模型", "语言", "界面语言")]
            s3["zh_after_labels"] = sorted(set(zh_labels_after))
            assert "常规" in s3["zh_after_labels"] and "外观" in s3["zh_after_labels"], f"Chinese labels not restored: {s3['zh_after_labels']}"
            f_zh2 = snap(cli, main_wid, "09_locale_zh_after")
            assert f_zh2["sha256"] != f_en["sha256"], "Restored Chinese frame must differ from English frame"

            # 恢复「跟随系统」避免修改宿主系统级语言选项
            sys_lang_btn = find_node_any(cli, main_wid, labels=("跟随系统", "System"))
            if sys_lang_btn is not None:
                click_node(cli, main_wid, sys_lang_btn)
                s3["restored_system_locale"] = True

            report["scenarios"]["S3_locale_roundtrip"] = s3
            print(f"  [S3 OK] {json.dumps(s3, ensure_ascii=False)}", flush=True)

            # ---- 场景 4（前半段）：在隔离实例写入可持久化偏好与会话置顶 ----
            print("[S4] 写入持久化偏好（深色主题）与会话置顶，随后关闭重开校验读回", flush=True)
            s4: dict[str, Any] = {}
            app_nav = wait_for("外观 nav item", 5.0, lambda: find_node_any(cli, main_wid, labels=("外观", "Appearance")))
            click_node(cli, main_wid, app_nav)
            dark_btn = wait_for("深色 theme option", 5.0, lambda: find_node_any(cli, main_wid, labels=("深色", "Dark")))
            click_node(cli, main_wid, dark_btn)

            # 等待 preferences.json 落盘 theme=dark
            wait_for(
                "preferences.json persisted theme=dark",
                5.0,
                lambda: json.loads((home_dir / "preferences.json").read_text(encoding="utf-8")).get("theme") == "dark",
            )
            # 关闭设置弹窗
            cli.key("Escape", window=main_wid)
            cli.idle(timeout_ms=1500, window=main_wid)

            # 在主窗顶栏「会话操作」菜单里把该会话置顶，持久化到 SQLite
            act_btn = wait_for(
                "main session actions button for pin",
                5.0,
                lambda: find_node_any(cli, main_wid, labels=("会话操作", "Session actions")),
            )
            click_node(cli, main_wid, act_btn)
            pin_item = wait_for(
                "pin session menu item",
                5.0,
                lambda: find_node_any(cli, main_wid, labels=("置顶", "Pin"), contains=("置顶", "Pin")),
            )
            click_node(cli, main_wid, pin_item)
            wait_for(
                "pinned section visible before restart",
                5.0,
                lambda: find_node_any(cli, main_wid, labels=("置顶", "Pinned")),
            )
            # 确认 SQLite 已落盘 pinned=true
            wait_for(
                "sqlite persisted pinned=true",
                5.0,
                lambda: _db_session_pinned(home_dir / "sessions" / "sessions.db", sid),
            )
            # 等待 190ms 浅→深主题渐变动画落地
            time.sleep(0.30)
            cli.idle(timeout_ms=1500, window=main_wid)
            f_dark_before = snap(cli, main_wid, "10a_before_restart_dark_pinned")
            s4["persisted_prefs_theme"] = json.loads((home_dir / "preferences.json").read_text(encoding="utf-8")).get("theme")
            s4["persisted_db_pinned"] = True
            s4["before_restart_mean_luma"] = f_dark_before["mean_luma"]
            first_pid = sess.proc.pid if sess.proc else 0
            s4["first_run_pid"] = first_pid

        # 确认第一次进程已彻底退出
        if first_pid:
            wait_for("first process exited", 5.0, lambda: not _pid_alive(first_pid))

        # === 场景 4（后半段）：使用同一个 PLUME_MYGO_HOME 重新隐藏启动并断言数据读回 ===
        print(f"[S4] 使用同一个 PLUME_MYGO_HOME={home_dir} 重新隐藏启动校验读回", flush=True)
        with BackgroundPlumeSession(repo_root, binary=exe, home_dir=home_dir, hidden=True) as sess2:
            assert sess2.client is not None
            cli2 = sess2.client
            wid2 = sess2.window_id
            wins2 = cli2.windows()
            assert not wins2[0].get("visible", True), f"restarted main window must be hidden, got {wins2[0]}"
            s4["reopen_window_id"] = wid2
            s4["reopen_pid"] = sess2.proc.pid if sess2.proc else 0

            pinned_hdr = wait_for(
                "pinned section restored after restart",
                6.0,
                lambda: find_node_any(cli2, wid2, labels=("置顶", "Pinned")),
            )
            restored_sess = wait_for(
                "seeded session restored after restart",
                6.0,
                lambda: find_node_any(cli2, wid2, contains=(sess_title,)),
            )
            f_reopen = snap(cli2, wid2, "10_reopen_dark_pinned")
            # 校验深色模式已真实恢复（重开帧平均亮度明显低于初始浅色帧）
            assert f_reopen["mean_luma"] < f_init["mean_luma"] - 60, (
                f"expected dark theme persisted on reopen: init_luma={f_init['mean_luma']} reopen_luma={f_reopen['mean_luma']}"
            )
            s4["reopen_pinned_label"] = pinned_hdr.get("label")
            s4["reopen_session_label"] = restored_sess.get("label")
            s4["reopen_mean_luma"] = f_reopen["mean_luma"]
            s4["init_light_mean_luma"] = f_init["mean_luma"]
            second_pid = sess2.proc.pid if sess2.proc else 0

        if second_pid:
            wait_for("second process exited", 5.0, lambda: not _pid_alive(second_pid))
        s4["processes_cleaned"] = True
        report["scenarios"]["S4_restart_persistence"] = s4
        print(f"  [S4 OK] {json.dumps(s4, ensure_ascii=False)}", flush=True)
        report["status"] = "PASS"
        return report
    finally:
        shutil.rmtree(root_tmp, ignore_errors=True)
        # 确认零残留临时目录
        assert not root_tmp.exists(), f"failed to clean up {root_tmp}"


def _db_session_pinned(db_path: Path, sid: str) -> bool:
    con = sqlite3.connect(str(db_path))
    try:
        row = con.execute("SELECT summary FROM sessions WHERE id = ?", (sid,)).fetchone()
        if not row:
            return False
        return bool(json.loads(row[0]).get("pinned"))
    finally:
        con.close()


def _pid_alive(pid: int) -> bool:
    try:
        os.kill(pid, 0)
        return True
    except OSError:
        return False


if __name__ == "__main__":
    import argparse

    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--binary", default="", help="可选：复用已构建的 -tags=e2e 二进制")
    cli_args = ap.parse_args()
    bin_path = Path(cli_args.binary).resolve() if cli_args.binary else None
    rep = run_all_scenarios(binary=bin_path)
    print("\n=== T6 BACKGROUND E2E REPORT ===")
    print(json.dumps(rep, ensure_ascii=False, indent=2))
